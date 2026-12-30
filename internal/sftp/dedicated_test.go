// Exercise dedicated SFTP transports over loopback with an ephemeral host key.
// 注意事项：遵循 AGENTS.md > skills/ > 文件头注释。
package sftp

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"net"
	"path/filepath"
	"testing"
	"time"

	psftp "github.com/pkg/sftp"
	xssh "golang.org/x/crypto/ssh"
	"termdeck/internal/session"
	sshhub "termdeck/internal/ssh"
	"termdeck/internal/store"
)

type dedicatedRepo struct{ s session.Session }

func (r dedicatedRepo) Get(context.Context, string) (session.Session, error) { return r.s, nil }
func (r dedicatedRepo) Credentials(context.Context, string) (session.Credential, error) {
	p := rand.Text()
	return session.Credential{Password: &p}, nil
}

func TestDedicatedDial(t *testing.T) {
	_, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	signer, err := xssh.NewSignerFromKey(key)
	if err != nil {
		t.Fatal(err)
	}
	cfg := &xssh.ServerConfig{NoClientAuth: true}
	cfg.AddHostKey(signer)
	st, err := store.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	for _, mode := range []string{"success", "reject", "cancel"} {
		t.Run(mode, func(t *testing.T) {
			ln, err := net.Listen("tcp", "127.0.0.1:0")
			if err != nil {
				t.Fatal(err)
			}
			defer ln.Close()
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			closed := make(chan struct{})
			go func() {
				defer close(closed)
				raw, err := ln.Accept()
				if err != nil {
					return
				}
				defer raw.Close()
				_ = raw.SetDeadline(time.Now().Add(10 * time.Second))
				conn, chans, reqs, err := xssh.NewServerConn(raw, cfg)
				if err != nil {
					return
				}
				defer conn.Close()
				go xssh.DiscardRequests(reqs)
				for ch := range chans {
					if mode == "reject" {
						_ = ch.Reject(xssh.Prohibited, "disabled")
						continue
					}
					c, requests, err := ch.Accept()
					if err != nil {
						return
					}
					req := <-requests
					if req == nil || req.Type != "subsystem" {
						return
					}
					if mode == "cancel" {
						cancel()
						continue
					}
					_ = req.Reply(true, nil)
					go xssh.DiscardRequests(requests)
					server := psftp.NewRequestServer(c, psftp.InMemHandler())
					_ = server.Serve()
					_ = server.Close()
				}
			}()
			s := session.Session{ID: "worker", Host: "127.0.0.1", Port: ln.Addr().(*net.TCPAddr).Port, User: "u", AuthType: session.AuthPassword}
			pub := signer.PublicKey()
			known := store.KnownHost{Host: s.Host, Port: s.Port, KeyType: pub.Type(), Fingerprint: xssh.FingerprintSHA256(pub), PublicKey: pub.Marshal()}
			if err := st.SaveKnownHost(ctx, known, false, store.Audit{Action: "test.trust"}); err != nil {
				t.Fatal(err)
			}
			h := sshhub.New(dedicatedRepo{s}, st)
			defer h.CloseAll()
			m := New(h)
			defer m.Close()
			d, err := m.Dial(ctx, s.ID)
			if mode == "success" {
				if err != nil {
					t.Fatal(err)
				}
				if h.Status(s.ID).Connected || len(m.clients) != 0 {
					t.Error("dedicated transport entered the shared cache")
				}
				if _, err := d.Stat("/"); err != nil {
					t.Error(err)
				}
				if err := d.Close(); err != nil {
					t.Error(err)
				}
			} else if err == nil || d != nil {
				t.Fatal("unexpected dedicated client")
			} else if mode == "cancel" && !errors.Is(err, context.Canceled) {
				t.Fatal(err)
			}
			select {
			case <-closed:
			case <-time.After(2 * time.Second):
				t.Fatal("SSH transport still open")
			}
		})
	}
}
