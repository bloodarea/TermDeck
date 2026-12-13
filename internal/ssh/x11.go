// X11 negotiates session-scoped forwarding and relays authenticated X11 channels to the local display.
// 注意事项：遵循 AGENTS.md > skills/ > 文件头注释。
// Cookies stay in memory only; fixed warnings never disclose display addresses or authentication material.
package ssh

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"io"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	xssh "golang.org/x/crypto/ssh"
	"termdeck/internal/auth"
	"termdeck/internal/session"
	"termdeck/internal/store"
)

const x11Protocol = "MIT-MAGIC-COOKIE-1"
const x11LocalFailed = "无法连接本机 X server，X11 转发不可用；终端连接不受影响"
const x11Rejected = "服务端拒绝 X11 转发"

type x11Request struct {
	SingleConnection bool
	AuthProtocol     string
	AuthCookie       string
	Screen           uint32
}

type x11Forwarder struct {
	ctx         context.Context
	cancel      context.CancelFunc
	request     x11Request
	cookie      []byte
	localCookie []byte
	address     string
	report      func(string, string)
	mu          sync.Mutex
	active      map[io.Closer]struct{}
	wg          sync.WaitGroup
	done        chan struct{}
	slots       chan struct{}
}

// x11Address accepts DISPLAY (:N[.screen], host:N[.screen]) or an explicit override host:port.
func x11Address(display, override string) (string, string, error) {
	value := strings.TrimSpace(display)
	if value == "" {
		value = ":0"
	}
	if override != "" {
		value = strings.TrimSpace(override)
		if !strings.HasPrefix(value, ":") {
			host, p, err := net.SplitHostPort(value)
			port, e := strconv.Atoi(p)
			if err != nil || e != nil || host == "" || port < 1 || port > 65535 {
				return "", "", errors.New("invalid X11 display")
			}
			displayNumber := "0"
			if port >= 6000 {
				displayNumber = strconv.Itoa(port - 6000)
			}
			return net.JoinHostPort(host, p), displayNumber, nil
		}
	}
	i := strings.LastIndex(value, ":")
	if i < 0 {
		return "", "", errors.New("invalid X11 display")
	}
	host, number := value[:i], strings.SplitN(value[i+1:], ".", 2)[0]
	n, err := strconv.Atoi(number)
	if err != nil || n < 0 || n > 59535 {
		return "", "", errors.New("invalid X11 display")
	}
	if host == "" || host == "unix" || strings.HasSuffix(host, "/unix") {
		host = "127.0.0.1"
	}
	host = strings.TrimPrefix(host, "tcp/")
	return net.JoinHostPort(host, strconv.Itoa(6000+n)), strconv.Itoa(n), nil
}

// localX11Cookie reads bounded Xauthority records, never invoking a shell or logging their contents.
// No matching cookie means an access-controlled/trusted local X server is required.
func localX11Cookie(display string) []byte {
	path := os.Getenv("XAUTHORITY")
	if path == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return nil
		}
		path = filepath.Join(home, ".Xauthority")
	}
	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, (1<<20)+1))
	if err != nil || len(data) > 1<<20 {
		return nil
	}
	hostname, _ := os.Hostname()
	for len(data) >= 2 {
		family := binary.BigEndian.Uint16(data)
		data = data[2:]
		fields := make([][]byte, 4)
		for i := range fields {
			if len(data) < 2 {
				return nil
			}
			n := int(binary.BigEndian.Uint16(data))
			data = data[2:]
			if n > len(data) {
				return nil
			}
			fields[i], data = data[:n], data[n:]
		}
		local := family == 65535 || (family == 256 && (string(fields[0]) == hostname || len(fields[0]) == 0)) || (family == 0 && net.IP(fields[0]).IsLoopback()) || (family == 6 && net.IP(fields[0]).IsLoopback())
		if local && string(fields[1]) == display && string(fields[2]) == x11Protocol && len(fields[3]) == 16 {
			return append([]byte(nil), fields[3]...)
		}
	}
	return nil
}

func newX11Forwarder(parent context.Context, report func(string, string)) (*x11Forwarder, error) {
	address, display, err := x11Address(os.Getenv("DISPLAY"), os.Getenv("TERMDECK_X11_DISPLAY"))
	if err != nil {
		return nil, err
	}
	cookie := make([]byte, 16)
	if _, err = rand.Read(cookie); err != nil {
		return nil, err
	}
	ctx, cancel := context.WithCancel(parent)
	return &x11Forwarder{ctx: ctx, cancel: cancel, request: x11Request{AuthProtocol: x11Protocol, AuthCookie: hex.EncodeToString(cookie)}, cookie: cookie, localCookie: localX11Cookie(display), address: address, report: report, active: map[io.Closer]struct{}{}, done: make(chan struct{}), slots: make(chan struct{}, 64)}, nil
}

func (f *x11Forwarder) track(c io.Closer) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.ctx.Err() != nil {
		_ = c.Close()
		return false
	}
	f.active[c] = struct{}{}
	return true
}
func (f *x11Forwarder) untrack(c io.Closer) {
	f.mu.Lock()
	delete(f.active, c)
	f.mu.Unlock()
	_ = c.Close()
}
func (f *x11Forwarder) close() {
	f.cancel()
	f.mu.Lock()
	defer f.mu.Unlock()
	for c := range f.active {
		_ = c.Close()
	}
}
func (f *x11Forwarder) serve(in <-chan xssh.NewChannel) {
	defer close(f.done)
	stop := context.AfterFunc(f.ctx, f.close)
	defer stop()
	defer f.wg.Wait()
	defer f.close()
	for {
		select {
		case <-f.ctx.Done():
			return
		case incoming, ok := <-in:
			if !ok {
				return
			}
			if f.ctx.Err() != nil {
				_ = incoming.Reject(xssh.Prohibited, "X11 forwarding closed")
				continue
			}
			select {
			case f.slots <- struct{}{}:
				f.wg.Add(1)
				go func(ch xssh.NewChannel) { defer f.wg.Done(); defer func() { <-f.slots }(); f.relay(ch) }(incoming)
			default:
				_ = incoming.Reject(xssh.ResourceShortage, "X11 channel limit reached")
			}
		}
	}
}
func (f *x11Forwarder) relay(incoming xssh.NewChannel) {
	var origin struct {
		Address string
		Port    uint32
	}
	if err := xssh.Unmarshal(incoming.ExtraData(), &origin); err != nil {
		_ = incoming.Reject(xssh.Prohibited, "Invalid X11 channel")
		f.report("failed", "无效的 X11 通道")
		return
	}
	dialCtx, cancel := context.WithTimeout(f.ctx, 3*time.Second)
	local, err := (&net.Dialer{}).DialContext(dialCtx, "tcp", f.address)
	cancel()
	if err != nil {
		if f.ctx.Err() == nil {
			f.report("failed", x11LocalFailed)
		}
		_ = incoming.Reject(xssh.ConnectionFailed, x11LocalFailed)
		return
	}
	if !f.track(local) {
		return
	}
	defer f.untrack(local)
	remote, requests, err := incoming.Accept()
	if err != nil {
		return
	}
	if !f.track(remote) {
		return
	}
	defer f.untrack(remote)
	go xssh.DiscardRequests(requests)
	// A bounded setup read prevents an idle remote client from retaining a goroutine indefinitely.
	timer := time.AfterFunc(5*time.Second, func() { _ = remote.Close(); _ = local.Close() })
	setup, err := f.setup(remote)
	if !timer.Stop() || err != nil {
		if f.ctx.Err() == nil {
			f.report("failed", "X11 身份验证失败")
		}
		return
	}
	_ = local.SetWriteDeadline(time.Now().Add(5 * time.Second))
	if _, err = local.Write(setup); err != nil {
		return
	}
	_ = local.SetWriteDeadline(time.Time{})
	copied := make(chan struct{}, 2)
	go func() { _, _ = io.Copy(local, remote); copied <- struct{}{} }()
	go func() { _, _ = io.Copy(remote, local); copied <- struct{}{} }()
	remaining := 2
	select {
	case <-copied:
		remaining--
	case <-f.ctx.Done():
	}
	_ = local.Close()
	_ = remote.Close()
	// Both copies are joined before this relay worker exits.
	for ; remaining > 0; remaining-- {
		<-copied
	}
}

func (f *x11Forwarder) setup(remote io.Reader) ([]byte, error) {
	header := make([]byte, 12)
	if _, err := io.ReadFull(remote, header); err != nil {
		return nil, err
	}
	var order binary.ByteOrder
	switch header[0] {
	case 'l':
		order = binary.LittleEndian
	case 'B':
		order = binary.BigEndian
	default:
		return nil, errors.New("invalid X11 byte order")
	}
	n, m := int(order.Uint16(header[6:8])), int(order.Uint16(header[8:10]))
	if n != len(x11Protocol) || m != len(f.cookie) {
		return nil, errors.New("invalid X11 authentication")
	}
	pad := func(n int) int { return (n + 3) &^ 3 }
	body := make([]byte, pad(n)+pad(m))
	if _, err := io.ReadFull(remote, body); err != nil {
		return nil, err
	}
	if string(body[:n]) != x11Protocol || subtle.ConstantTimeCompare(body[pad(n):pad(n)+m], f.cookie) != 1 {
		return nil, errors.New("invalid X11 authentication")
	}
	if len(f.localCookie) > 0 {
		copy(body[pad(n):], f.localCookie)
	} else {
		// Do not send the synthetic SSH cookie to a local server with no Xauthority entry.
		order.PutUint16(header[6:8], 0)
		order.PutUint16(header[8:10], 0)
		body = nil
	}
	return append(header, body...), nil
}

// OpenChannel is the one choke point shared by terminal.NewSession and exec.NewSession.
// x11-req must be sent on the actual session before pty/shell/exec, not as a global request.
type x11Conn struct {
	xssh.Conn
	forward *x11Forwarder
}

func (c *x11Conn) OpenChannel(kind string, data []byte) (xssh.Channel, <-chan *xssh.Request, error) {
	ch, requests, err := c.Conn.OpenChannel(kind, data)
	if err != nil || kind != "session" {
		return ch, requests, err
	}
	ok, err := ch.SendRequest("x11-req", true, xssh.Marshal(c.forward.request))
	if err != nil {
		c.forward.report("failed", "X11 转发请求失败")
	} else if !ok {
		c.forward.report("failed", x11Rejected)
	} else {
		c.forward.report("enabled", "")
	}
	return ch, requests, nil
}
func (c *x11Conn) Close() error { c.forward.close(); return c.Conn.Close() }
func (c *x11Conn) Wait() error  { err := c.Conn.Wait(); c.forward.close(); return err }

func (h *Hub) x11Client(ctx context.Context, s session.Session, conn xssh.Conn, chans <-chan xssh.NewChannel, reqs <-chan *xssh.Request) *xssh.Client {
	if enabled, _ := s.Options["x11"].(bool); !enabled {
		return xssh.NewClient(conn, chans, reqs)
	}
	p, _ := auth.FromContext(ctx)
	report := func(result, message string) {
		if message != "" {
			h.mu.Lock()
			if c := h.conns[s.ID]; c != nil {
				c.status.Warning = message
			}
			h.mu.Unlock()
		}
		if h.st == nil {
			return
		}
		auditCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = h.st.Audit(auditCtx, store.Audit{Actor: p.ID, Role: p.Role, Action: "session.x11." + result, Target: s.ID, Result: result, Detail: map[string]any{"message": message}})
	}
	// The caller's dial timeout is not the forwarding lifetime; Close/Wait owns cancellation.
	forward, err := newX11Forwarder(context.Background(), report)
	if err != nil {
		report("failed", "X11 显示地址或随机认证初始化失败")
		return xssh.NewClient(conn, chans, reqs)
	}
	client := xssh.NewClient(&x11Conn{Conn: conn, forward: forward}, chans, reqs)
	go forward.serve(client.HandleChannelOpen("x11"))
	return client
}
