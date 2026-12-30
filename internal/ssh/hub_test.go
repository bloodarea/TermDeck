// SSH tests generate keys at runtime and verify refusal happens before authentication.
// 注意事项：遵循 AGENTS.md > skills/ > 文件头注释。
package ssh

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"errors"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	xssh "golang.org/x/crypto/ssh"
	"termdeck/internal/auth"
	"termdeck/internal/session"
	"termdeck/internal/store"
	"termdeck/internal/vault"
)

func str(s string) *string { return &s }
func key(t *testing.T) (ed25519.PrivateKey, xssh.Signer) {
	t.Helper()
	_, p, e := ed25519.GenerateKey(rand.Reader)
	if e != nil {
		t.Fatal(e)
	}
	s, e := xssh.NewSignerFromKey(p)
	if e != nil {
		t.Fatal(e)
	}
	return p, s
}
func TestHostKeyComparison(t *testing.T) {
	_, k := key(t)
	_, other := key(t)
	known := store.KnownHost{Host: "localhost", Port: 22, KeyType: k.PublicKey().Type(), Fingerprint: xssh.FingerprintSHA256(k.PublicKey()), PublicKey: k.PublicKey().Marshal()}
	if PublicError(CompareHostKey("localhost", 22, k.PublicKey(), nil)).Code != "hostkey_unknown" {
		t.Fatal("unknown key accepted")
	}
	if e := CompareHostKey("localhost", 22, k.PublicKey(), []store.KnownHost{known}); e != nil {
		t.Fatal(e)
	}
	if PublicError(CompareHostKey("localhost", 22, other.PublicKey(), []store.KnownHost{known})).Code != "hostkey_changed" {
		t.Fatal("changed key accepted")
	}
	known.PublicKey = other.PublicKey().Marshal()
	if CompareHostKey("localhost", 22, k.PublicKey(), []store.KnownHost{known}) == nil {
		t.Fatal("fingerprint alone must not authenticate a key")
	}
}
func TestPublicErrorMapping(t *testing.T) {
	for _, tc := range []struct {
		err  error
		code string
	}{{vault.ErrLocked, "vault_locked"}, {session.ErrNotFound, "not_found"}, {auth.ErrForbidden, "forbidden"}, {session.ErrInvalid, "invalid"}, {errors.New("do not expose credential"), "connect_failed"}, {&Error{Code: "auth_failed", Message: "认证失败"}, "auth_failed"}} {
		got := PublicError(tc.err)
		if got.Code != tc.code || strings.Contains(got.Message, "credential") {
			t.Fatalf("bad mapping %s", tc.code)
		}
	}
}
func testRepo(t *testing.T) (*store.Store, *session.SQLiteRepo, *vault.FileVault) {
	t.Helper()
	st, e := store.Open(filepath.Join(t.TempDir(), "test.db"))
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { _ = st.Close() })
	v := vault.New(filepath.Join(t.TempDir(), "vault.key"))
	if e = v.Initialize("tdfx7Km2Q"); e != nil {
		t.Fatal(e)
	}
	if e = v.Unlock("tdfx7Km2Q"); e != nil {
		t.Fatal(e)
	}
	t.Cleanup(v.Lock)
	return st, session.NewSQLiteRepo(st, v), v
}
func create(t *testing.T, r *session.SQLiteRepo, s session.Session, c session.Credential) session.Session {
	t.Helper()
	got, e := r.CreateWithCredential(context.Background(), session.Input{Session: s, Credential: &c})
	if e != nil {
		t.Fatal(e)
	}
	return got
}
func trust(t *testing.T, h *Hub, st *store.Store, err error) {
	t.Helper()
	e := PublicError(err)
	k, ok := h.Pending(store.KnownHost{Host: e.Host, Port: e.Port, KeyType: e.KeyType, Fingerprint: e.Fingerprint})
	if !ok {
		t.Fatal("pending challenge absent")
	}
	if e := st.SaveKnownHost(context.Background(), k, false, store.Audit{Action: "test.trust"}); e != nil {
		t.Fatal(e)
	}
}
func TestHubAuthenticationReuseAndLock(t *testing.T) {
	private, signer := key(t)
	var authCount atomic.Int32
	cfg := &xssh.ServerConfig{
		PasswordCallback: func(_ xssh.ConnMetadata, p []byte) (*xssh.Permissions, error) {
			authCount.Add(1)
			if string(p) == "tdfx7Km2Q" {
				return nil, nil
			}
			return nil, errors.New("authentication rejected")
		},
		PublicKeyCallback: func(_ xssh.ConnMetadata, k xssh.PublicKey) (*xssh.Permissions, error) {
			if string(k.Marshal()) == string(signer.PublicKey().Marshal()) {
				return nil, nil
			}
			return nil, errors.New("key rejected")
		},
		KeyboardInteractiveCallback: func(_ xssh.ConnMetadata, c xssh.KeyboardInteractiveChallenge) (*xssh.Permissions, error) {
			a, e := c("", "", []string{"Password:"}, []bool{false})
			if e != nil {
				return nil, e
			}
			if len(a) == 1 && a[0] == "tdfx7Km2Q" {
				return nil, nil
			}
			return nil, errors.New("challenge rejected")
		},
	}
	cfg.AddHostKey(signer)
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
				conn, ch, req, e := xssh.NewServerConn(c, cfg)
				if e != nil {
					return
				}
				defer conn.Close()
				go xssh.DiscardRequests(req)
				for c := range ch {
					_ = c.Reject(xssh.UnknownChannelType, "no channels")
				}
			}()
		}
	}()
	host, portText, _ := net.SplitHostPort(ln.Addr().String())
	port, _ := strconv.Atoi(portText)
	st, repo, v := testRepo(t)
	s := create(t, repo, session.Session{Name: "test", Host: host, Port: port, User: "u", AuthType: session.AuthPassword}, session.Credential{Password: str("tdfx7Km2Q")})
	h := New(repo, st)
	defer h.CloseAll()
	ctx := context.Background()
	_, e = h.Connect(ctx, s.ID)
	if PublicError(e).Code != "hostkey_unknown" {
		t.Fatal("unknown should be refused")
	}
	if authCount.Load() != 0 {
		t.Fatal("credentials sent before key trust")
	}
	trust(t, h, st, e)
	c, e := h.Connect(ctx, s.ID)
	if e != nil {
		t.Fatal(e)
	}
	fresh, e := h.DialFresh(ctx, s.ID)
	if e != nil {
		t.Fatal(e)
	}
	if fresh == c || authCount.Load() != 2 {
		t.Fatal("dedicated transport must authenticate independently")
	}
	if e = fresh.Close(); e != nil {
		t.Fatal(e)
	}
	again, e := h.Connect(ctx, s.ID)
	if e != nil || again != c {
		t.Fatal("transport not reused")
	}
	h.Release(s.ID, c)
	if !h.Status(s.ID).Connected {
		t.Fatal("closed shared client")
	}
	v.Lock()
	if _, e = h.DialFresh(ctx, s.ID); !errors.Is(e, vault.ErrLocked) {
		t.Fatal("fresh connection bypassed locked vault")
	}
	if _, e = h.Connect(ctx, s.ID); !errors.Is(e, vault.ErrLocked) {
		t.Fatal("locked vault reused client")
	}
	if e = v.Unlock("tdfx7Km2Q"); e != nil {
		t.Fatal(e)
	}
	h.Release(s.ID, c)
	if h.Status(s.ID).Connected {
		t.Fatal("last reference did not close")
	}
	if _, e = h.Test(ctx, s, session.Credential{Password: str("incorrect")}); PublicError(e).Code != "auth_failed" {
		t.Fatal("bad auth mapping")
	}
	plain, e := x509.MarshalPKCS8PrivateKey(private)
	if e != nil {
		t.Fatal(e)
	}
	encrypted, e := xssh.MarshalPrivateKeyWithPassphrase(private, "", []byte("tdfx7Km2Q"))
	if e != nil {
		t.Fatal(e)
	}
	for _, tc := range []struct {
		typ  session.AuthType
		cred session.Credential
	}{{session.AuthPrivateKey, session.Credential{PrivateKey: str(string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: plain})))}}, {session.AuthPrivateKey, session.Credential{PrivateKey: str(string(pem.EncodeToMemory(encrypted))), Passphrase: str("tdfx7Km2Q")}}, {session.AuthInteractive, session.Credential{Password: str("tdfx7Km2Q")}}} {
		s.AuthType = tc.typ
		if _, e = h.Test(ctx, s, tc.cred); e != nil {
			t.Fatalf("%s failed: %s", tc.typ, PublicError(e).Code)
		}
	}
	if _, e = st.DB().Exec(`UPDATE known_hosts SET fingerprint='SHA256:changed'`); e != nil {
		t.Fatal(e)
	}
	s.AuthType = session.AuthPassword
	before := authCount.Load()
	if _, e = h.DialFresh(ctx, s.ID); PublicError(e).Code != "hostkey_changed" || authCount.Load() != before {
		t.Fatal("fresh connection failed to reject changed host key before authentication")
	}
	if _, e = h.Test(ctx, s, session.Credential{Password: str("tdfx7Km2Q")}); PublicError(e).Code != "hostkey_changed" {
		t.Fatal("changed key not refused")
	}
}

// TestProtocolTarget runs only when the declared local fixture and its runtime-generated secrets exist.
func TestProtocolTarget(t *testing.T) {
	dir := filepath.Join("..", "..", "tests", "protocol-target-ready")
	raw, e := os.ReadFile(filepath.Join(dir, "endpoints.json"))
	if os.IsNotExist(e) {
		t.Skip("protocol target metadata unavailable")
	}
	if e != nil {
		t.Fatal(e)
	}
	var endpoint struct {
		Host string `json:"host"`
		Port int    `json:"sshPort"`
		User string `json:"username"`
	}
	if e = json.Unmarshal(raw, &endpoint); e != nil {
		t.Fatal(e)
	}
	c, e := net.DialTimeout("tcp", net.JoinHostPort(endpoint.Host, strconv.Itoa(endpoint.Port)), time.Second)
	if e != nil {
		t.Skip("protocol target not running on declared SSH endpoint")
	}
	_ = c.Close()
	password, e := os.ReadFile(filepath.Join(dir, "password.txt"))
	if os.IsNotExist(e) {
		t.Skip("protocol target runtime password file unavailable")
	}
	if e != nil {
		t.Fatal(e)
	}
	st, repo, _ := testRepo(t)
	s := create(t, repo, session.Session{Name: "fixture", Host: endpoint.Host, Port: endpoint.Port, User: endpoint.User, AuthType: session.AuthPassword}, session.Credential{Password: str(strings.TrimSpace(string(password)))})
	h := New(repo, st)
	defer h.CloseAll()
	ctx := context.Background()
	_, e = h.Connect(ctx, s.ID)
	if PublicError(e).Code != "hostkey_unknown" {
		t.Fatal("fresh fixture must be rejected before trust")
	}
	trust(t, h, st, e)
	client, e := h.Connect(ctx, s.ID)
	if e != nil {
		t.Fatalf("trusted fixture connection failed: %s", PublicError(e).Code)
	}
	remote, e := client.NewSession()
	if e != nil {
		t.Fatal(e)
	}
	out, e := remote.CombinedOutput("ping")
	_ = remote.Close()
	if e != nil || !strings.Contains(string(out), "TERMDECK-PONG") {
		t.Fatal("fixture ping did not return TERMDECK-PONG")
	}
	h.Release(s.ID, client)
	if h.Status(s.ID).Connected {
		t.Fatal("fixture did not disconnect")
	}
	private, e := os.ReadFile(filepath.Join(dir, "client.key"))
	if e == nil {
		s.AuthType = session.AuthPrivateKey
		if _, e = h.Test(ctx, s, session.Credential{PrivateKey: str(string(private))}); e != nil {
			t.Fatalf("fixture private-key auth failed: %s", PublicError(e).Code)
		}
	}
	t.Log("real fixture: unknown key refused, explicit trust, password/private-key authentication, ping PONG, disconnected")
}
