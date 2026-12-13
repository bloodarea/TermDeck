// vault_adopt_test.go 覆盖「便捷模式 → 口令模式」必须能补设新口令，而不是卡在旧口令上。
// 注意事项：遵循 AGENTS.md > skills/ > 文件头注释。
package api

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"termdeck/internal/auth"
	"termdeck/internal/config"
	"termdeck/internal/session"
	"termdeck/internal/store"
	"termdeck/internal/vault"
)

type adoptFixture struct {
	handler http.Handler
	server  *Server
	st      *store.Store
	auth    *auth.Service
}

func newAdoptFixture(t *testing.T) adoptFixture {
	t.Helper()
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	v := vault.NewWithProtector(filepath.Join(t.TempDir(), "vault.key"), &apiProtector{available: true})
	if err = v.InitializeMode("tdfx7Km2Q", vault.Convenience); err != nil {
		t.Fatal(err)
	}
	a := auth.New(st, v)
	if _, err = a.CreateUser("admin", "tdfx7Km2Q", "admin", false); err != nil {
		t.Fatal(err)
	}
	cfg := config.Default()
	s := New(cfg, session.NewSQLiteRepo(st, v), a, st, nil)
	t.Cleanup(s.cancel)
	if err = s.SetVault(v); err != nil {
		t.Fatal(err)
	}
	return adoptFixture{s.Handler(), s, st, a}
}

func (f adoptFixture) put(t *testing.T, body map[string]any) *httptest.ResponseRecorder {
	t.Helper()
	payload, err := json.Marshal(body)
	if err != nil {
		t.Fatal(err)
	}
	// 便捷模式启用了启动令牌门禁：带上本次启动令牌，由中间件换发管理员会话。
	req := httptest.NewRequest("PUT", "/api/security/vault?t="+f.server.LaunchToken(), bytes.NewReader(payload))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	f.handler.ServeHTTP(rec, req)
	return rec
}

func (f adoptFixture) userID(t *testing.T) string {
	t.Helper()
	var id string
	if err := f.st.DB().QueryRow(`SELECT id FROM users WHERE username='admin'`).Scan(&id); err != nil {
		t.Fatal(err)
	}
	return id
}

// 便捷模式切标准模式：不需要旧口令，但必须给出符合策略的新口令。
func TestAdoptPasswordWhenLeavingConvenience(t *testing.T) {
	f := newAdoptFixture(t)
	const next = "Zx9!quiet-harbor-42"
	rec := f.put(t, map[string]any{"mode": "standard", "newPassword": next, "confirmPassword": next, "recovery": "off"})
	if rec.Code != 200 {
		t.Fatalf("status = %d body = %s", rec.Code, rec.Body.String())
	}
	status, err := f.server.vault.Status()
	if err != nil {
		t.Fatal(err)
	}
	if status.Mode != vault.Standard {
		t.Fatalf("mode = %s, want standard", status.Mode)
	}
	// 新口令必须能登录（否则用户会被锁在门外）
	if _, err = f.auth.Login("admin", next); err != nil {
		t.Fatalf("login with adopted password failed: %v", err)
	}
	var adopt int
	if err = f.st.DB().QueryRow(`SELECT count(*) FROM audit_log WHERE action='auth.password.adopt'`).Scan(&adopt); err != nil {
		t.Fatal(err)
	}
	if adopt != 1 {
		t.Fatalf("adopt audit rows = %d, want 1", adopt)
	}
}

// 新口令不合策略（太短）必须被拒绝，且模式不变。
func TestAdoptPasswordRejectsWeak(t *testing.T) {
	f := newAdoptFixture(t)
	rec := f.put(t, map[string]any{"mode": "standard", "newPassword": "short", "confirmPassword": "short"})
	if rec.Code != 422 {
		t.Fatalf("status = %d, want 422", rec.Code)
	}
	status, err := f.server.vault.Status()
	if err != nil {
		t.Fatal(err)
	}
	if status.Mode != vault.Convenience {
		t.Fatalf("mode = %s, want convenience (unchanged)", status.Mode)
	}
}

// 两次输入不一致必须被拒绝。
func TestAdoptPasswordRejectsMismatch(t *testing.T) {
	f := newAdoptFixture(t)
	rec := f.put(t, map[string]any{"mode": "standard", "newPassword": "Zx9!quiet-harbor-42", "confirmPassword": "Zx9!quiet-harbor-43"})
	if rec.Code != 422 {
		t.Fatalf("status = %d, want 422", rec.Code)
	}
}

// 标准模式改模式仍然需要当前口令（不能走补设口令的口子）。
func TestStandardModeStillRequiresCurrentPassword(t *testing.T) {
	f := newAdoptFixture(t)
	const next = "Zx9!quiet-harbor-42"
	if rec := f.put(t, map[string]any{"mode": "standard", "newPassword": next, "confirmPassword": next}); rec.Code != 200 {
		t.Fatalf("setup failed: %d %s", rec.Code, rec.Body.String())
	}
	rec := f.put(t, map[string]any{"mode": "strict"})
	if rec.Code != 401 {
		t.Fatalf("status = %d, want 401 without current password", rec.Code)
	}
}

func (f adoptFixture) post(t *testing.T, path string, body map[string]any) *httptest.ResponseRecorder {
	t.Helper()
	payload, err := json.Marshal(body)
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest("POST", path+"?t="+f.server.LaunchToken(), bytes.NewReader(payload))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	f.handler.ServeHTTP(rec, req)
	return rec
}

// 便捷模式同级保存（例如只勾「生成恢复码」）不需要任何口令——用户本就没有口令。
func TestConvenienceSameModeSaveWithoutPassword(t *testing.T) {
	f := newAdoptFixture(t)
	rec := f.put(t, map[string]any{"mode": "convenience", "recovery": "generate"})
	if rec.Code != 200 {
		t.Fatalf("status = %d body = %s", rec.Code, rec.Body.String())
	}
	status, err := f.server.vault.Status()
	if err != nil {
		t.Fatal(err)
	}
	if status.Mode != vault.Convenience {
		t.Fatalf("mode = %s, want convenience", status.Mode)
	}
	if !status.RecoveryEnabled {
		t.Fatal("recovery should be enabled after generate")
	}
	if status.Generation < 2 {
		t.Fatalf("generation = %d, want >= 2", status.Generation)
	}
}

// 便捷模式下从未设过口令：允许「只给新口令」的首次设置，设置后可用它登录。
func TestSetInitialPasswordInConvenience(t *testing.T) {
	f := newAdoptFixture(t)
	const next = "Harbor-7-lantern!"
	rec := f.post(t, "/api/auth/password", map[string]any{"newPassword": next})
	if rec.Code != 200 {
		t.Fatalf("status = %d body = %s", rec.Code, rec.Body.String())
	}
	if _, err := f.auth.Login("admin", next); err != nil {
		t.Fatalf("login with initial password failed: %v", err)
	}
	var adopt int
	if err := f.st.DB().QueryRow(`SELECT count(*) FROM audit_log WHERE action='auth.password.adopt'`).Scan(&adopt); err != nil {
		t.Fatal(err)
	}
	if adopt != 1 {
		t.Fatalf("adopt audit rows = %d, want 1", adopt)
	}
	// 第二次不能再走「首次设置」，必须用当前口令修改
	if again := f.post(t, "/api/auth/password", map[string]any{"newPassword": "Another-8-window!"}); again.Code != 409 {
		t.Fatalf("second adopt status = %d, want 409", again.Code)
	}
}

// 标准模式下没有「首次设置」这回事，空旧口令必须被拒绝。
func TestSetInitialPasswordRejectedOutsideConvenience(t *testing.T) {
	f := newAdoptFixture(t)
	const first = "Zx9!quiet-harbor-42"
	if rec := f.put(t, map[string]any{"mode": "standard", "newPassword": first, "confirmPassword": first}); rec.Code != 200 {
		t.Fatalf("setup failed: %d %s", rec.Code, rec.Body.String())
	}
	rec := f.post(t, "/api/auth/password", map[string]any{"newPassword": "Another-8-window!"})
	if rec.Code != 401 {
		t.Fatalf("status = %d, want 401", rec.Code)
	}
}
