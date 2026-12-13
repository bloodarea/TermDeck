// Forward lifecycle unit tests exercise listener release without requiring an external fixture.
// 注意事项：遵循 AGENTS.md > skills/ > 文件头注释。
package ssh

import (
	"context"
	"io"
	"net"
	"strings"

	xssh "golang.org/x/crypto/ssh"
	"strconv"
	"termdeck/internal/session"
	"termdeck/internal/store"
	"testing"
	"time"
)

func TestForwardRelease(t *testing.T) {
	_, signer := key(t)
	cfg := &xssh.ServerConfig{NoClientAuth: true}
	cfg.AddHostKey(signer)
	forwardRequests := make(chan []byte, 8)
	ln, e := net.Listen("tcp", "127.0.0.1:0")
	if e != nil {
		t.Fatal(e)
	}
	defer ln.Close()
	go func() {
		for {
			c, e := ln.Accept()
			if e != nil {
				return
			}
			go func() {
				defer c.Close()
				cc, ch, req, e := xssh.NewServerConn(c, cfg)
				if e != nil {
					return
				}
				defer cc.Close()
				go func() {
					for request := range req {
						if request.Type == "tcpip-forward" {
							forwardRequests <- append([]byte(nil), request.Payload...)
						}
						_ = request.Reply(false, nil)
					}
				}()
				for nc := range ch {
					_ = nc.Reject(xssh.Prohibited, "disabled")
				}
			}()
		}
	}()
	host, p, _ := net.SplitHostPort(ln.Addr().String())
	port, _ := strconv.Atoi(p)
	st, r, _ := testRepo(t)
	if e = st.SaveKnownHost(context.Background(), store.KnownHost{Host: host, Port: port, KeyType: signer.PublicKey().Type(), Fingerprint: xssh.FingerprintSHA256(signer.PublicKey()), PublicKey: signer.PublicKey().Marshal()}, false, store.Audit{Action: "test.trust"}); e != nil {
		t.Fatal(e)
	}
	saved := create(t, r, session.Session{Name: "forward", Host: host, Port: port, User: "u", AuthType: session.AuthPassword}, session.Credential{})
	h := New(r, st)
	defer h.CloseAll()
	m := NewForwards(h)
	defer m.Close()
	for _, kind := range []string{"invalid", ""} {
		if _, e = m.Open(context.Background(), Forward{SessionID: saved.ID, Type: kind, ListenHost: host, TargetHost: host, TargetPort: 23}); e == nil {
			t.Fatal("unsupported forward accepted")
		}
	}
	_, e = m.Open(context.Background(), Forward{SessionID: saved.ID, Type: "remote", RemoteHost: "127.0.0.1", RemotePort: 0, LocalHost: "127.0.0.1", LocalPort: 22})
	if public := PublicError(e); public.Code != "forward_failed" || !strings.Contains(public.Message, "tcpip-forward") {
		t.Fatalf("remote refusal should be readable forward_failed, got %#v", public)
	}
	select {
	case payload := <-forwardRequests:
		var request struct {
			Addr string
			Port uint32
		}
		if err := xssh.Unmarshal(payload, &request); err != nil || request.Addr != "127.0.0.1" || request.Port != 0 {
			t.Fatalf("remote tcpip-forward request = %#v, decode error %v", request, err)
		}
	case <-time.After(time.Second):
		t.Fatal("remote tcpip-forward request was not sent")
	}
	dynamic, e := m.Open(context.Background(), Forward{SessionID: saved.ID, Type: "dynamic", ListenHost: host})
	if e != nil || dynamic.ListenPort == 0 {
		t.Fatalf("dynamic listener failed: %#v %v", dynamic, e)
	}
	proxy, e := net.DialTimeout("tcp", net.JoinHostPort(host, strconv.Itoa(dynamic.ListenPort)), time.Second)
	if e != nil {
		t.Fatal(e)
	}
	_ = proxy.SetDeadline(time.Now().Add(time.Second))
	_, _ = proxy.Write([]byte{5, 1, 0})
	var method [2]byte
	if _, e = io.ReadFull(proxy, method[:]); e != nil || method != [2]byte{5, 0} {
		t.Fatalf("SOCKS5 method negotiation failed: %v %v", method, e)
	}
	_, _ = proxy.Write([]byte{5, 1, 0, 1, 127, 0, 0, 1, 0, 22})
	var reply [10]byte
	if _, e = io.ReadFull(proxy, reply[:]); e != nil || reply[0] != 5 || reply[1] == 0 {
		t.Fatalf("SSH server's direct-tcpip rejection was not returned: %v %v", reply, e)
	}
	_ = proxy.Close()
	if e = m.Delete(dynamic.ID); e != nil {
		t.Fatal(e)
	}
	authenticated, e := m.Open(context.Background(), Forward{SessionID: saved.ID, Type: "dynamic", ListenHost: host, SocksUsername: "proxy-user", SocksPassword: "proxy-pass"})
	if e != nil || authenticated.SocksUsername != "" || authenticated.SocksPassword != "" {
		t.Fatalf("SOCKS credentials leaked in response: %#v %v", authenticated, e)
	}
	if e = m.Delete(authenticated.ID); e != nil {
		t.Fatal(e)
	}
	open := func() Forward {
		f, e := m.Open(context.Background(), Forward{SessionID: saved.ID, Type: "local", ListenHost: host, TargetHost: host, TargetPort: 23})
		if e != nil {
			t.Fatal(e)
		}
		if f.ListenPort == 0 {
			t.Fatal("port not assigned")
		}
		return f
	}
	released := func(f Forward) {
		t.Helper()
		addr := net.JoinHostPort(host, strconv.Itoa(f.ListenPort))
		replacement, e := net.Listen("tcp", addr)
		if e != nil {
			t.Fatal("listener not released", e)
		}
		replacement.Close()
	}
	f := open()
	if e = m.Delete(f.ID); e != nil {
		t.Fatal(e)
	}
	released(f)
	f = open()
	m.CloseSession(saved.ID)
	released(f)
	f = open()
	_ = h.Close(saved.ID)
	deadline := time.Now().Add(time.Second)
	for len(m.List()) != 0 && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	released(f)
	if len(m.List()) != 0 {
		t.Fatal("disconnect left forward")
	}
	f = open()
	m.Close()
	released(f)
}

func TestForwardRejectsNonLoopbackListener(t *testing.T) {
	for _, in := range []Forward{
		{SessionID: "s", Type: "local", ListenHost: "0.0.0.0", ListenPort: 0, TargetHost: "127.0.0.1", TargetPort: 22},
		{SessionID: "s", Type: "dynamic", ListenHost: "192.0.2.10", ListenPort: 0},
	} {
		if _, err := normalizeForward(in); err != session.ErrInvalid {
			t.Fatalf("%s %s: expected ErrInvalid, got %v", in.Type, in.ListenHost, err)
		}
	}
	for _, in := range []Forward{
		{SessionID: "s", Type: "local", ListenHost: "127.0.0.1", ListenPort: 0, TargetHost: "127.0.0.1", TargetPort: 22},
		{SessionID: "s", Type: "dynamic", ListenHost: "::1", ListenPort: 0},
	} {
		if _, err := normalizeForward(in); err != nil {
			t.Fatalf("%s %s: expected ok, got %v", in.Type, in.ListenHost, err)
		}
	}
}
