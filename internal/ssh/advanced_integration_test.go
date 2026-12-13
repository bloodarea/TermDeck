// Advanced integration tests consume an explicitly selected live protocol-target state, never cached credentials.
// 注意事项：遵循 AGENTS.md > skills/ > 文件头注释。
// Opt in with TERMDECK_R5_TARGET; secret file contents are never printed in test evidence.
package ssh

import (
	"context"
	"encoding/json"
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

func TestAdvancedLiveTarget(t *testing.T) {
	dir := os.Getenv("TERMDECK_R5_TARGET")
	if dir == "" {
		t.Skip("TERMDECK_R5_TARGET not selected")
	}
	raw, e := os.ReadFile(filepath.Join(dir, "endpoints.json"))
	if e != nil {
		t.Fatal(e)
	}
	var ep struct {
		Host       string
		SSHPort    int
		TelnetPort int
		Username   string
	}
	if e = json.Unmarshal(raw, &ep); e != nil {
		t.Fatal(e)
	}
	password, e := os.ReadFile(filepath.Join(dir, "password.txt"))
	if e != nil {
		t.Fatal("target credential unavailable")
	}
	passwordText := strings.TrimSpace(string(password))
	keyBytes, e := os.ReadFile(filepath.Join(dir, "client.key"))
	if e != nil {
		t.Fatal("target key unavailable")
	}
	keyText := string(keyBytes)
	st, repo, _ := testRepo(t)
	h := New(repo, st)
	defer h.CloseAll()
	raw, e = os.ReadFile(filepath.Join(dir, "known_hosts"))
	if e != nil {
		t.Fatal(e)
	}
	_, _, pub, _, _, e := xssh.ParseKnownHosts(raw)
	if e != nil {
		t.Fatal(e)
	}
	if e = st.SaveKnownHost(context.Background(), store.KnownHost{Host: ep.Host, Port: ep.SSHPort, KeyType: pub.Type(), Fingerprint: xssh.FingerprintSHA256(pub), PublicKey: pub.Marshal()}, false, store.Audit{Action: "integration.trust"}); e != nil {
		t.Fatal(e)
	}
	base := session.Session{Name: "r5-target", Host: ep.Host, Port: ep.SSHPort, User: ep.Username, AuthType: session.AuthPassword}
	bad := base
	bad.Options = map[string]any{"jump": map[string]any{"host": ep.Host, "port": ep.SSHPort, "username": ep.Username}}
	badSaved := create(t, repo, bad, session.Credential{Password: &passwordText, JumpPassword: str("incorrect-tdfx7Km2Q")})
	_, badErr := h.Connect(context.Background(), badSaved.ID)
	if public := PublicError(badErr); public.Code != "jump_failed" || strings.Contains(public.Message, "incorrect-tdfx7Km2Q") {
		t.Fatal("jump failure not safely mapped")
	}
	t.Log("incorrect jump credential => jump_failed (no secret in message)")
	for _, kind := range []string{"direct", "jump", "http", "socks5", "http+jump", "socks5+jump", "jump-key"} {
		t.Run(kind, func(t *testing.T) {
			s := base
			s.Options = map[string]any{}
			cred := session.Credential{Password: &passwordText}
			var proxyCount interface{ Load() int32 }
			if strings.Contains(kind, "http") || strings.Contains(kind, "socks5") {
				typ := strings.Split(kind, "+")[0]
				proxy, count := startProxy(t, typ, true)
				proxyCount = count
				s.Options["proxy"] = map[string]any{"type": typ, "host": proxy.Host, "port": proxy.Port, "username": proxy.Username}
				cred.ProxyPassword = str("tdfx7Km2Q")
			}
			if strings.Contains(kind, "jump") {
				s.Options["jump"] = map[string]any{"host": ep.Host, "port": ep.SSHPort, "username": ep.Username}
				cred.JumpPassword = &passwordText
				if kind == "jump-key" {
					cred.JumpPassword = nil
					cred.JumpPrivateKey = &keyText
				}
			}
			saved := create(t, repo, s, cred)
			c, e := h.Connect(context.Background(), saved.ID)
			if e != nil {
				t.Fatal(PublicError(e))
			}
			defer h.Release(saved.ID, c)
			out, e := Exec(context.Background(), c, "ping")
			if e != nil || !strings.Contains(out, "TERMDECK-PONG") {
				t.Fatal("live ping failed", PublicError(e))
			}
			if proxyCount != nil && proxyCount.Load() != 1 {
				t.Fatal("proxy not exercised")
			}
			t.Logf("route=%s target=%s:%d ping => TERMDECK-PONG", kind, ep.Host, ep.SSHPort)
			if kind != "jump" {
				return
			}
			m := NewForwards(h)
			defer m.Close()
			for _, port := range []int{ep.TelnetPort, 2323} {
				f, e := m.Open(context.Background(), Forward{SessionID: saved.ID, Type: "local", ListenHost: "127.0.0.1", ListenPort: 0, TargetHost: "127.0.0.1", TargetPort: port})
				if e != nil {
					t.Fatal(e)
				}
				addr := net.JoinHostPort(f.ListenHost, strconv.Itoa(f.ListenPort))
				tcp, e := net.DialTimeout("tcp", addr, time.Second)
				if e != nil {
					t.Fatal(e)
				}
				_ = tcp.SetDeadline(time.Now().Add(5 * time.Second))
				_, _ = io.WriteString(tcp, "ping\r\n")
				buf := make([]byte, 4096)
				var result strings.Builder
				for !strings.Contains(result.String(), "TERMDECK-PONG") {
					n, e := tcp.Read(buf)
					result.Write(buf[:n])
					if e != nil {
						t.Fatalf("forward target%d ping failed", port)
					}
				}
				if e = m.Delete(f.ID); e != nil {
					t.Fatal(e)
				}
				_ = tcp.Close()
				if c, e := net.DialTimeout("tcp", addr, 100*time.Millisecond); e == nil {
					_ = c.Close()
					t.Fatal("deleted forward still listening")
				}
				t.Logf("local %s -> SSH jump -> 127.0.0.1:%d ping => TERMDECK-PONG; deleted listener released", addr, port)
			}
			f, e := m.Open(context.Background(), Forward{SessionID: saved.ID, Type: "local", ListenHost: "127.0.0.1", TargetHost: "127.0.0.1", TargetPort: ep.TelnetPort})
			if e != nil {
				t.Fatal(e)
			}
			_ = h.Close(saved.ID)
			deadline := time.Now().Add(time.Second)
			for len(m.List()) != 0 && time.Now().Before(deadline) {
				time.Sleep(time.Millisecond)
			}
			if len(m.List()) != 0 {
				t.Fatal("disconnect retained listener")
			}
			if tcp, e := net.DialTimeout("tcp", net.JoinHostPort(f.ListenHost, strconv.Itoa(f.ListenPort)), 100*time.Millisecond); e == nil {
				tcp.Close()
				t.Fatal("disconnected forward still listening")
			}
			t.Log("SSH disconnect released listener")
		})
	}
}
