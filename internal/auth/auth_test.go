// Auth tests verify password hashing, token persistence, expiry and scope enforcement.
// 注意事项：遵循 AGENTS.md > skills/ > 文件头注释。
package auth

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"termdeck/internal/store"
	"termdeck/internal/vault"
	"testing"
	"time"
)

func TestHashPassword(t *testing.T) {
	a, err := HashPassword("tdfx7Km2Q")
	if err != nil {
		t.Fatal(err)
	}
	b, _ := HashPassword("tdfx7Km2Q")
	if a == b || !strings.HasPrefix(a, "argon2id$v=19$m=65536,t=3,p=2$") || !VerifyPassword("tdfx7Km2Q", a) || VerifyPassword("incorrect", a) {
		t.Fatal("bad hash or verification")
	}
	for _, bad := range []string{"", a + "$extra", strings.Replace(a, "m=65536", "m=999999999", 1)} {
		if VerifyPassword("tdfx7Km2Q", bad) {
			t.Fatal("malformed hash accepted")
		}
	}
}
func TestServiceLifecycle(t *testing.T) {
	dir := t.TempDir()
	st, err := store.Open(filepath.Join(dir, "db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	v := vault.New(filepath.Join(dir, "vault.key"))
	// 用标准模式建库：本文件的断言是关于「口令保护模式下清空会话要锁库」。
	if err = v.InitializeMode("tdfx7Km2Q", vault.Standard); err != nil {
		t.Fatal(err)
	}
	s := New(st, v)
	p, err := s.CreateUser("admin", "tdfx7Km2Q", "admin", false)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	s.now = func() time.Time { return now }
	if _, err = s.Login("admin", "incorrect"); !errors.Is(err, ErrUnauthorized) {
		t.Fatal(err)
	}
	token, err := s.Login("admin", "tdfx7Km2Q")
	if err != nil {
		t.Fatal(err)
	}
	if !v.IsUnlocked() {
		t.Fatal("successful admin login did not unlock")
	}
	got, err := s.Validate(token)
	if err != nil || got.ID != p.ID || got.Role != "admin" {
		t.Fatalf("%+v %v", got, err)
	}
	var hash, expiry string
	if err = st.DB().QueryRow(`SELECT token_hash,expires_at FROM auth_sessions`).Scan(&hash, &expiry); err != nil {
		t.Fatal(err)
	}
	if hash == string(token) || len(hash) != 64 {
		t.Fatal("plaintext token persisted")
	}
	now = now.Add(6 * time.Minute)
	if _, err = s.Validate(token); err != nil {
		t.Fatal(err)
	}
	var renewed string
	_ = st.DB().QueryRow(`SELECT expires_at FROM auth_sessions`).Scan(&renewed)
	if renewed == expiry {
		t.Fatal("sliding expiry not renewed")
	}
	called := false
	handler := RequireAuth(s, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ctxP, ok := FromContext(r.Context())
		if !ok || ctxP.ID != p.ID {
			t.Fatal("principal missing")
		}
		called = true
		w.WriteHeader(204)
	}))
	for _, bearer := range []bool{false, true} {
		req := httptest.NewRequest("GET", "/", nil)
		if bearer {
			req.Header.Set("Authorization", "Bearer "+string(token))
		} else {
			req.AddCookie(&http.Cookie{Name: CookieName, Value: string(token)})
		}
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != 204 || !called {
			t.Fatal(rec.Code)
		}
	}
	now = now.Add(13 * time.Hour)
	if _, err = s.Validate(token); !errors.Is(err, ErrUnauthorized) {
		t.Fatal(err)
	}
	if v.IsUnlocked() {
		t.Fatal("expired last token left vault unlocked")
	}
	token, err = s.Login("admin", "tdfx7Km2Q")
	if err != nil {
		t.Fatal(err)
	}
	if err = s.Logout(token); err != nil {
		t.Fatal(err)
	}
	if _, err = s.Validate(token); !errors.Is(err, ErrUnauthorized) {
		t.Fatal(err)
	}
	if v.IsUnlocked() {
		t.Fatal("logout left unlocked")
	}
	_ = context.Background()
}
func TestAgentScope(t *testing.T) {
	for _, p := range []Principal{{Role: "agent"}, {Role: "admin", AgentScoped: true}} {
		if !errors.Is(CheckSession(p, false), ErrForbidden) || CheckSession(p, true) != nil || CheckAdmin(p) == nil {
			t.Fatal("agent bypass")
		}
	}
	if CheckSession(Principal{Role: "admin"}, false) != nil {
		t.Fatal("admin denied")
	}
}
func TestCleanupIdleExpiry(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	s := New(st, vault.Sealed{})
	if err = s.Cleanup(); err != nil {
		t.Fatal(err)
	}
	rec := httptest.NewRecorder()
	RequireAuth(s, http.HandlerFunc(func(http.ResponseWriter, *http.Request) { t.Fatal("unauthorized passed") })).ServeHTTP(rec, httptest.NewRequest("GET", "/", nil))
	if rec.Code != 401 || !strings.Contains(rec.Body.String(), `"code":"unauthorized"`) {
		t.Fatal(rec.Body.String())
	}
}

// 便捷模式没有用户已知的口令：会话清空也不能锁库，否则已保存的凭据再也解不开。
func TestConvenienceKeepsVaultUnlockedAfterLogout(t *testing.T) {
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	v := vault.New(filepath.Join(t.TempDir(), "vault.key"))
	if err = v.InitializeMode("tdfx7Km2Q", vault.Convenience); err != nil {
		t.Skipf("本机无 DPAPI，跳过便捷模式用例: %v", err)
	}
	s := New(st, v)
	if _, err = s.CreateUser("admin", "tdfx7Km2Q", "admin", false); err != nil {
		t.Fatal(err)
	}
	token, err := s.Login("admin", "tdfx7Km2Q")
	if err != nil {
		t.Fatal(err)
	}
	if err = s.Logout(token); err != nil {
		t.Fatal(err)
	}
	if !v.IsUnlocked() {
		t.Fatal("convenience vault must stay unlocked after logout")
	}
	if err = s.Cleanup(); err != nil {
		t.Fatal(err)
	}
	if !v.IsUnlocked() {
		t.Fatal("convenience vault must stay unlocked after cleanup")
	}
}
