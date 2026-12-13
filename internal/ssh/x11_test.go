// X11 tests use an in-process SSH peer and plain local TCP, never a real X server.
// 注意事项：遵循 AGENTS.md > skills/ > 文件头注释。
// Assert wire fields without logging generated cookies; cleanup joins the forwarding workers.
package ssh

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"io"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	xssh "golang.org/x/crypto/ssh"
	"termdeck/internal/session"
	"termdeck/internal/store"
)

type x11Peer struct {
	hub      *Hub
	client   *xssh.Client
	server   *xssh.ServerConn
	requests chan x11Request
	id       string
}

func x11TestPeer(t *testing.T, accept bool) *x11Peer {
	t.Helper()
	_, signer := key(t)
	cfg := &xssh.ServerConfig{NoClientAuth: true}
	cfg.AddHostKey(signer)
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = listener.Close() })
	serverReady := make(chan *xssh.ServerConn, 1)
	requests := make(chan x11Request, 20)
	go func() {
		tcp, e := listener.Accept()
		if e != nil {
			return
		}
		conn, chans, reqs, e := xssh.NewServerConn(tcp, cfg)
		if e != nil {
			_ = tcp.Close()
			return
		}
		serverReady <- conn
		go xssh.DiscardRequests(reqs)
		for incoming := range chans {
			ch, reqs, e := incoming.Accept()
			if e != nil {
				continue
			}
			go func() {
				defer ch.Close()
				go func() {
					for req := range reqs {
						if req.Type == "x11-req" {
							var payload x11Request
							if xssh.Unmarshal(req.Payload, &payload) == nil {
								requests <- payload
							}
							_ = req.Reply(accept, nil)
						} else {
							_ = req.Reply(true, nil)
						}
					}
				}()
				_, _ = io.Copy(ch, ch)
			}()
		}
	}()
	st, repo, _ := testRepo(t)
	host, portText, _ := net.SplitHostPort(listener.Addr().String())
	port, _ := strconv.Atoi(portText)
	if err = st.SaveKnownHost(context.Background(), store.KnownHost{Host: host, Port: port, KeyType: signer.PublicKey().Type(), Fingerprint: xssh.FingerprintSHA256(signer.PublicKey()), PublicKey: signer.PublicKey().Marshal()}, false, store.Audit{Action: "test.trust"}); err != nil {
		t.Fatal(err)
	}
	saved := create(t, repo, session.Session{Name: "X11 test", Host: host, Port: port, User: "u", AuthType: session.AuthPassword, Options: map[string]any{"x11": true}}, session.Credential{Password: str("tdfx7Km2Q")})
	hub := New(repo, st)
	client, err := hub.Connect(context.Background(), saved.ID)
	if err != nil {
		t.Fatal(err)
	}
	var server *xssh.ServerConn
	select {
	case server = <-serverReady:
	case <-time.After(time.Second):
		t.Fatal("SSH server did not connect")
	}
	t.Cleanup(func() { _ = hub.CloseAll(); _ = server.Close() })
	return &x11Peer{hub, client, server, requests, saved.ID}
}
func receiveX11Request(t *testing.T, p *x11Peer) x11Request {
	t.Helper()
	select {
	case r := <-p.requests:
		return r
	case <-time.After(time.Second):
		t.Fatal("missing x11-req")
		return x11Request{}
	}
}
func echoX11Session(t *testing.T, ch xssh.Channel) {
	t.Helper()
	done := make(chan error, 1)
	go func() {
		_, err := ch.Write([]byte("terminal alive"))
		if err == nil {
			buf := make([]byte, 14)
			_, err = io.ReadFull(ch, buf)
			if err == nil && string(buf) != "terminal alive" {
				err = errors.New("bad echo")
			}
		}
		done <- err
	}()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(time.Second):
		t.Fatal("other session channel blocked")
	}
}
func TestX11RequestAndFailureIsolation(t *testing.T) {
	// Port zero is replaced by a reserved-and-closed ephemeral port; no X server is needed.
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	address := ln.Addr().String()
	_ = ln.Close()
	t.Setenv("TERMDECK_X11_DISPLAY", address)
	p := x11TestPeer(t, true)
	ch, reqs, err := p.client.OpenChannel("session", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer ch.Close()
	go xssh.DiscardRequests(reqs)
	r := receiveX11Request(t, p)
	decoded, err := hex.DecodeString(r.AuthCookie)
	if err != nil || len(decoded) != 16 || len(r.AuthCookie) != 32 || r.SingleConnection || r.AuthProtocol != x11Protocol || r.Screen != 0 {
		t.Fatal("invalid x11-req wire fields")
	}
	t.Log("x11-req: single-connection=false, MIT-MAGIC-COOKIE-1, 32 hex characters / 16 random bytes, screen=0 (cookie redacted)")
	remote, _, err := p.server.OpenChannel("x11", xssh.Marshal(struct {
		Address string
		Port    uint32
	}{"127.0.0.1", 1234}))
	if remote != nil {
		_ = remote.Close()
	}
	var rejected *xssh.OpenChannelError
	if !errors.As(err, &rejected) || rejected.Reason != xssh.ConnectionFailed || !strings.Contains(rejected.Message, "无法连接本机 X server") {
		t.Fatalf("expected readable local failure, got %v", err)
	}
	if p.hub.Status(p.id).Warning != x11LocalFailed {
		t.Fatal("warning not recorded")
	}
	echoX11Session(t, ch)
	// A second session must receive its own request before shell/exec, without losing the first.
	other, in, err := p.client.OpenChannel("session", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer other.Close()
	go xssh.DiscardRequests(in)
	receiveX11Request(t, p)
	echoX11Session(t, other)
	audits, err := p.hub.st.Audits(context.Background(), 20)
	if err != nil {
		t.Fatal(err)
	}
	enabled, failed := false, false
	for _, a := range audits {
		if a.Action == "session.x11.enabled" {
			enabled = true
		}
		if a.Action == "session.x11.failed" {
			failed = true
		}
	}
	if !enabled || !failed {
		t.Fatal("missing X11 audit events")
	}
	t.Log("local X11 connection refused with fixed readable error; both session channels still echo")
}
func TestX11ActualNewSessionRequestsForwarding(t *testing.T) {
	t.Setenv("TERMDECK_X11_DISPLAY", ":0")
	p := x11TestPeer(t, true)
	remote, err := p.client.NewSession()
	if err != nil {
		t.Fatal(err)
	}
	defer remote.Close()
	r := receiveX11Request(t, p)
	if r.AuthProtocol != x11Protocol {
		t.Fatal("actual NewSession omitted forwarding request")
	}
}

func TestX11RefusalKeepsTerminal(t *testing.T) {
	t.Setenv("TERMDECK_X11_DISPLAY", ":0")
	p := x11TestPeer(t, false)
	ch, in, err := p.client.OpenChannel("session", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer ch.Close()
	go xssh.DiscardRequests(in)
	receiveX11Request(t, p)
	if !p.hub.Status(p.id).Connected || p.hub.Status(p.id).Warning != x11Rejected {
		t.Fatal("server refusal blocked connection or warning absent")
	}
	echoX11Session(t, ch)
	t.Log("server refusal => 服务端拒绝 X11 转发; terminal remains usable")
}
func setupPacket(order binary.ByteOrder, cookie []byte) []byte {
	header := make([]byte, 12)
	header[0] = 'B'
	if order == binary.LittleEndian {
		header[0] = 'l'
	}
	order.PutUint16(header[2:4], 11)
	order.PutUint16(header[6:8], uint16(len(x11Protocol)))
	order.PutUint16(header[8:10], uint16(len(cookie)))
	body := make([]byte, 20+16)
	copy(body, x11Protocol)
	copy(body[20:], cookie)
	return append(header, body...)
}
func TestX11CookieSetup(t *testing.T) {
	t.Setenv("TERMDECK_X11_DISPLAY", ":0")
	f, err := newX11Forwarder(context.Background(), func(string, string) {})
	if err != nil {
		t.Fatal(err)
	}
	defer f.close()
	for _, order := range []binary.ByteOrder{binary.LittleEndian, binary.BigEndian} {
		f.localCookie = bytes.Repeat([]byte{7}, 16)
		packet := setupPacket(order, f.cookie)
		out, err := f.setup(bytes.NewReader(packet))
		if err != nil || !bytes.Equal(out[32:], f.localCookie) {
			t.Fatal("local cookie replacement failed", err)
		}
		packet[32] ^= 1
		if _, err = f.setup(bytes.NewReader(packet)); err == nil {
			t.Fatal("untrusted fake cookie accepted")
		}
		f.localCookie = nil
		out, err = f.setup(bytes.NewReader(setupPacket(order, f.cookie)))
		if err != nil || len(out) != 12 || order.Uint16(out[6:8]) != 0 || order.Uint16(out[8:10]) != 0 {
			t.Fatal("unauthenticated local setup invalid")
		}
	}
	for _, packet := range [][]byte{{}, make([]byte, 12), append([]byte{'l'}, make([]byte, 11)...)} {
		if _, err = f.setup(bytes.NewReader(packet)); err == nil {
			t.Fatal("bad setup accepted")
		}
	}
}
func TestX11RelayAndCancellationJoinsWorkers(t *testing.T) {
	local, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer local.Close()
	t.Setenv("TERMDECK_X11_DISPLAY", local.Addr().String())
	t.Setenv("XAUTHORITY", filepath.Join(t.TempDir(), "absent"))
	localClosed := make(chan struct{})
	go func() {
		conn, e := local.Accept()
		if e != nil {
			return
		}
		defer conn.Close()
		defer close(localClosed)
		header := make([]byte, 12)
		if _, e = io.ReadFull(conn, header); e != nil {
			return
		}
		_, _ = io.Copy(conn, conn)
	}()
	p := x11TestPeer(t, true)
	ch, in, err := p.client.OpenChannel("session", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer ch.Close()
	go xssh.DiscardRequests(in)
	request := receiveX11Request(t, p)
	cookie, _ := hex.DecodeString(request.AuthCookie)
	remote, requests, err := p.server.OpenChannel("x11", xssh.Marshal(struct {
		Address string
		Port    uint32
	}{"127.0.0.1", 1234}))
	if err != nil {
		t.Fatal(err)
	}
	defer remote.Close()
	go xssh.DiscardRequests(requests)
	if _, err = remote.Write(setupPacket(binary.LittleEndian, cookie)); err != nil {
		t.Fatal(err)
	}
	echoX11Session(t, remote)
	forward := p.client.Conn.(*x11Conn).forward
	forward.cancel()
	select {
	case <-forward.done:
	case <-time.After(time.Second):
		t.Fatal("X11 cancellation leaked worker")
	}
	forward.mu.Lock()
	count := len(forward.active)
	forward.mu.Unlock()
	if count != 0 {
		t.Fatalf("retained %d X11 connections", count)
	}
	select {
	case <-localClosed:
	case <-time.After(time.Second):
		t.Fatal("local socket retained")
	}
	echoX11Session(t, ch)
	t.Log("bidirectional relay over synthetic local TCP; cancellation joined workers and released all sockets, session still usable")
}
func TestX11TransportCloseStopsForwarder(t *testing.T) {
	t.Setenv("TERMDECK_X11_DISPLAY", ":0")
	p := x11TestPeer(t, true)
	forward := p.client.Conn.(*x11Conn).forward
	p.hub.Release(p.id, p.client)
	select {
	case <-forward.done:
	case <-time.After(time.Second):
		t.Fatal("transport close retained X11 listener")
	}
}
func TestX11DisplayResolution(t *testing.T) {
	for _, tc := range []struct{ display, override, want string }{{"", "", "127.0.0.1:6000"}, {":2.1", "", "127.0.0.1:6002"}, {"localhost:3", "", "localhost:6003"}, {"unix:4", "", "127.0.0.1:6004"}, {":0", ":5", "127.0.0.1:6005"}, {":0", "127.0.0.1:6010", "127.0.0.1:6010"}, {"", "[::1]:6000", "[::1]:6000"}} {
		got, _, err := x11Address(tc.display, tc.override)
		if err != nil || got != tc.want {
			t.Errorf("display resolution got %s, %v", got, err)
		}
	}
	for _, override := range []string{"bad", "host:0", "host:65536", ":-1", ":59536"} {
		if _, _, err := x11Address("", override); err == nil {
			t.Errorf("accepted %s", override)
		}
	}
}
func TestX11Xauthority(t *testing.T) {
	hostname, _ := os.Hostname()
	record := make([]byte, 2)
	binary.BigEndian.PutUint16(record, 256)
	cookie := bytes.Repeat([]byte{9}, 16)
	for _, field := range [][]byte{[]byte(hostname), []byte("2"), []byte(x11Protocol), cookie} {
		var size [2]byte
		binary.BigEndian.PutUint16(size[:], uint16(len(field)))
		record = append(record, size[:]...)
		record = append(record, field...)
	}
	path := filepath.Join(t.TempDir(), "authority")
	if err := os.WriteFile(path, record, 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("XAUTHORITY", path)
	if !bytes.Equal(localX11Cookie("2"), cookie) {
		t.Fatal("Xauthority cookie missing")
	}
	if localX11Cookie("3") != nil {
		t.Fatal("wrong display cookie used")
	}
	if err := os.WriteFile(path, record[:7], 0600); err != nil {
		t.Fatal(err)
	}
	if localX11Cookie("2") != nil {
		t.Fatal("truncated authority accepted")
	}
}
