// SSH forwards own local, remote and SOCKS5 listeners and streams on a verified transport.
// 注意事项：遵循 AGENTS.md > skills/ > 文件头注释。
// Closing a forward closes accepted streams too; disconnected SSH transports release listeners.
package ssh

import (
	"context"
	"io"
	"net"
	"strconv"
	"strings"
	"sync"

	xssh "golang.org/x/crypto/ssh"
	"termdeck/internal/session"
	"termdeck/internal/store"
)

type Forward struct {
	ID            string `json:"id"`
	SessionID     string `json:"sessionId"`
	Type          string `json:"type"`
	ListenHost    string `json:"listenHost"`
	ListenPort    int    `json:"listenPort"`
	TargetHost    string `json:"targetHost"`
	TargetPort    int    `json:"targetPort"`
	State         string `json:"state"`
	RemoteHost    string `json:"remoteHost,omitempty"`
	RemotePort    int    `json:"remotePort,omitempty"`
	LocalHost     string `json:"localHost,omitempty"`
	LocalPort     int    `json:"localPort,omitempty"`
	SocksUsername string `json:"socksUsername,omitempty"`
	SocksPassword string `json:"socksPassword,omitempty"`
}
type liveForward struct {
	item          Forward
	listener      net.Listener
	client        *xssh.Client
	cancel        context.CancelFunc
	mu            sync.Mutex
	streams       map[net.Conn]bool
	closed        bool
	socksUsername string
	socksPassword string
}
type Forwards struct {
	onClose func(Forward)
	hub     *Hub
	mu      sync.Mutex
	items   map[string]*liveForward
	closed  bool
}

func NewForwards(h *Hub, onClose ...func(Forward)) *Forwards {
	m := &Forwards{hub: h, items: map[string]*liveForward{}}
	if len(onClose) > 0 {
		m.onClose = onClose[0]
	}
	return m
}
func normalizeForward(in Forward) (Forward, error) {
	if in.Type == "remote" {
		if in.RemoteHost == "" {
			in.RemoteHost = "127.0.0.1"
		}
		if in.LocalHost == "" {
			in.LocalHost = "127.0.0.1"
		}
		in.ListenHost, in.ListenPort = in.RemoteHost, in.RemotePort
		in.TargetHost, in.TargetPort = in.LocalHost, in.LocalPort
	}
	if in.Type != "local" && in.Type != "remote" && in.Type != "dynamic" {
		return Forward{}, session.ErrInvalid
	}
	if in.Type == "dynamic" {
		if in.ListenHost == "" {
			in.ListenHost = "127.0.0.1"
		}
		in.TargetHost, in.TargetPort = "", 0
	}
	if in.Type == "local" || in.Type == "dynamic" {
		if !isLoopbackHost(in.ListenHost) {
			return Forward{}, session.ErrInvalid
		}
	}
	if strings.TrimSpace(in.SessionID) == "" || strings.TrimSpace(in.ListenHost) == "" || strings.ContainsAny(in.ListenHost+in.TargetHost, "\r\n\x00") || in.ListenPort < 0 || in.ListenPort > 65535 || (in.Type != "dynamic" && (strings.TrimSpace(in.TargetHost) == "" || in.TargetPort < 1 || in.TargetPort > 65535)) {
		return Forward{}, session.ErrInvalid
	}
	if (in.SocksUsername != "" || in.SocksPassword != "") && (in.Type != "dynamic" || in.SocksUsername == "" || in.SocksPassword == "" || len(in.SocksUsername) > 255 || len(in.SocksPassword) > 255 || strings.ContainsAny(in.SocksUsername+in.SocksPassword, "\r\n\x00")) {
		return Forward{}, session.ErrInvalid
	}
	return in, nil
}

func (m *Forwards) Open(ctx context.Context, in Forward) (Forward, error) {
	in, e := normalizeForward(in)
	if e != nil {
		return Forward{}, e
	}
	socksUsername, socksPassword := in.SocksUsername, in.SocksPassword
	in.SocksUsername, in.SocksPassword = "", ""
	c, e := m.hub.Connect(ctx, in.SessionID)
	if e != nil {
		return Forward{}, e
	}
	var ln net.Listener
	if in.Type == "remote" {
		// ListenTCP preserves the requested host spelling and SSH's allocated port.
		addr := &net.TCPAddr{IP: net.ParseIP(in.ListenHost), Port: in.ListenPort}
		if addr.IP == nil {
			addr, e = net.ResolveTCPAddr("tcp", net.JoinHostPort(in.ListenHost, strconv.Itoa(in.ListenPort)))
		}
		if e == nil {
			ln, e = c.ListenTCP(addr)
		}
	} else {
		ln, e = net.Listen("tcp", net.JoinHostPort(in.ListenHost, strconv.Itoa(in.ListenPort)))
	}
	if e != nil {
		m.hub.Release(in.SessionID, c)
		message := "本地端口监听失败"
		if in.Type == "remote" {
			message = "远端端口监听失败：SSH 服务端拒绝 tcpip-forward 或监听地址不可用"
		}
		return Forward{}, &Error{Code: "forward_failed", Message: message}
	}
	life, cancel := context.WithCancel(context.Background())
	in.ID = store.ID()
	in.ListenPort = ln.Addr().(*net.TCPAddr).Port
	if in.Type == "remote" {
		in.RemotePort = in.ListenPort
	}
	in.State = "listening"
	f := &liveForward{item: in, listener: ln, client: c, cancel: cancel, streams: map[net.Conn]bool{}, socksUsername: socksUsername, socksPassword: socksPassword}
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		cancel()
		_ = ln.Close()
		m.hub.Release(in.SessionID, c)
		return Forward{}, ErrNotConnected
	}
	m.items[in.ID] = f
	m.mu.Unlock()
	disconnected := m.hub.Disconnected(in.SessionID, c)
	go func() {
		select {
		case <-disconnected:
			_ = m.Delete(in.ID)
		case <-life.Done():
		}
	}()
	go func() {
		for {
			local, e := ln.Accept()
			if e != nil {
				return
			}
			f.mu.Lock()
			if f.closed {
				f.mu.Unlock()
				_ = local.Close()
				return
			}
			f.streams[local] = true
			f.mu.Unlock()
			go m.copy(life, f, local)
		}
	}()
	return in, nil
}
func (m *Forwards) copy(ctx context.Context, f *liveForward, local net.Conn) {
	defer func() { _ = local.Close(); f.mu.Lock(); delete(f.streams, local); f.mu.Unlock() }()
	target := net.JoinHostPort(f.item.TargetHost, strconv.Itoa(f.item.TargetPort))
	if f.item.Type == "dynamic" {
		var e error
		target, e = socks5Target(local, f.socksUsername, f.socksPassword)
		if e != nil {
			return
		}
	}
	var remote net.Conn
	var e error
	if f.item.Type == "remote" {
		remote, e = (&net.Dialer{}).DialContext(ctx, "tcp", target)
	} else {
		remote, e = f.client.DialContext(ctx, "tcp", target)
	}
	if e != nil {
		if f.item.Type == "dynamic" {
			_ = socks5Reply(local, 5)
		}
		return
	}
	f.mu.Lock()
	if f.closed {
		f.mu.Unlock()
		_ = remote.Close()
		return
	}
	f.streams[remote] = true
	f.mu.Unlock()
	defer func() { _ = remote.Close(); f.mu.Lock(); delete(f.streams, remote); f.mu.Unlock() }()
	if f.item.Type == "dynamic" {
		if e = socks5Reply(local, 0); e != nil {
			return
		}
	}
	relayForward(local, remote)
}

func relayForward(local, remote net.Conn) {
	done := make(chan struct{})
	go func() {
		_, _ = io.Copy(remote, local)
		if w, ok := remote.(interface{ CloseWrite() error }); ok {
			_ = w.CloseWrite()
		}
		close(done)
	}()
	_, _ = io.Copy(local, remote)
	_ = local.Close()
	_ = remote.Close()
	<-done
}
func (m *Forwards) List() []Forward {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := []Forward{}
	for _, f := range m.items {
		out = append(out, f.item)
	}
	return out
}
func (m *Forwards) Get(id string) (Forward, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if f := m.items[id]; f != nil {
		return f.item, nil
	}
	return Forward{}, session.ErrNotFound
}
func (m *Forwards) Delete(id string) error {
	m.mu.Lock()
	f := m.items[id]
	delete(m.items, id)
	m.mu.Unlock()
	if f == nil {
		return session.ErrNotFound
	}
	f.cancel()
	_ = f.listener.Close()
	f.mu.Lock()
	f.closed = true
	for c := range f.streams {
		_ = c.Close()
	}
	f.mu.Unlock()
	m.hub.Release(f.item.SessionID, f.client)
	if m.onClose != nil {
		m.onClose(f.item)
	}
	return nil
}
func (m *Forwards) CloseSession(id string) {
	for _, f := range m.List() {
		if f.SessionID == id {
			_ = m.Delete(f.ID)
		}
	}
}
func (m *Forwards) Close() {
	m.mu.Lock()
	m.closed = true
	m.mu.Unlock()
	for _, f := range m.List() {
		_ = m.Delete(f.ID)
	}
}

func isLoopbackHost(host string) bool {
	h := strings.TrimSpace(strings.ToLower(host))
	if h == "localhost" {
		return true
	}
	ip := net.ParseIP(h)
	return ip != nil && ip.IsLoopback()
}
