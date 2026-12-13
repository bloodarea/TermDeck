// launch_token_test.go 覆盖启动令牌门禁：带对令牌才换发会话，没带就只能看到提示页。
// 注意事项：遵循 AGENTS.md > skills/ > 文件头注释。
package api

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"termdeck/internal/auth"
	"termdeck/internal/config"
	"termdeck/internal/session"
	"termdeck/internal/store"
	"termdeck/internal/vault"
)

type gateFixture struct {
	handler http.Handler
	server  *Server
	st      *store.Store
}

func newGateFixture(t *testing.T, mode vault.Mode, listen string) gateFixture {
	t.Helper()
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	v := vault.NewWithProtector(filepath.Join(t.TempDir(), "vault.key"), &apiProtector{available: true})
	if err = v.InitializeMode("tdfx7Km2Q", mode); err != nil {
		t.Fatal(err)
	}
	a := auth.New(st, v)
	if _, err = a.CreateUser("admin", "tdfx7Km2Q", "admin", false); err != nil {
		t.Fatal(err)
	}
	cfg := config.Default()
	cfg.Listen = listen
	// 让根路径有前端产物，便于断言「页面可达」
	cfg.WebDist = filepath.Join(t.TempDir(), "web")
	if err = os.MkdirAll(cfg.WebDist, 0o700); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(cfg.WebDist, "index.html"), []byte("<html>SPA</html>"), 0o600); err != nil {
		t.Fatal(err)
	}
	s := New(cfg, session.NewSQLiteRepo(st, v), a, st, nil)
	t.Cleanup(s.cancel)
	if err = s.SetVault(v); err != nil {
		t.Fatal(err)
	}
	return gateFixture{s.Handler(), s, st}
}

// 每次 New 都应生成不同的、足够长的启动令牌。
func TestLaunchTokenIsRandomPerServer(t *testing.T) {
	a := New(config.Default(), nil, nil, nil, nil)
	b := New(config.Default(), nil, nil, nil, nil)
	t.Cleanup(a.cancel)
	t.Cleanup(b.cancel)
	if a.LaunchToken() == "" || b.LaunchToken() == "" {
		t.Fatal("launch token must not be empty")
	}
	if a.LaunchToken() == b.LaunchToken() {
		t.Fatal("two starts must not share a launch token")
	}
	if len(a.LaunchToken()) < 32 {
		t.Fatalf("launch token too short: %d", len(a.LaunchToken()))
	}
}

// 便捷模式：不带令牌进不去，带对令牌换到会话 Cookie 后即可访问。
func TestLaunchTokenGrantsSession(t *testing.T) {
	f := newGateFixture(t, vault.Convenience, "127.0.0.1:49467")
	if !f.server.TokenGateEnabled() {
		t.Fatal("token gate should be enabled in convenience mode on loopback")
	}

	// 没有令牌：页面得到提示页，接口得到 401
	rec := httptest.NewRecorder()
	f.handler.ServeHTTP(rec, httptest.NewRequest("GET", "/", nil))
	if rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), "启动") {
		t.Fatalf("gate page missing, status = %d", rec.Code)
	}
	if rec := f.apiMe(nil); rec.Code != 401 {
		t.Fatalf("api without token status = %d, want 401", rec.Code)
	}

	// 带令牌：302 去掉参数并下发 HttpOnly 会话 Cookie
	rec = httptest.NewRecorder()
	f.handler.ServeHTTP(rec, httptest.NewRequest("GET", "/?t="+f.server.LaunchToken(), nil))
	if rec.Code != http.StatusFound {
		t.Fatalf("status = %d, want 302 after token exchange", rec.Code)
	}
	if loc := rec.Header().Get("Location"); strings.Contains(loc, "t=") {
		t.Fatalf("redirect must strip token, got %q", loc)
	}
	cookies := rec.Result().Cookies()
	if len(cookies) == 0 || cookies[0].Name != auth.CookieName || !cookies[0].HttpOnly {
		t.Fatalf("expected HttpOnly session cookie, got %v", cookies)
	}

	// 用换到的 Cookie 访问接口
	if rec := f.apiMe(cookies[0]); rec.Code != 200 {
		t.Fatalf("api with session cookie status = %d, want 200", rec.Code)
	}
	// 审计可追溯
	var n int
	if err := f.st.DB().QueryRow(`SELECT count(*) FROM audit_log WHERE action='auth.login.launch_token'`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 1 {
		t.Fatalf("launch token audit rows = %d, want 1", n)
	}
}

// 令牌比对必须严格：错一个字符就进不去。
func TestLaunchTokenRejectsWrongToken(t *testing.T) {
	f := newGateFixture(t, vault.Convenience, "127.0.0.1:49467")
	wrong := f.server.LaunchToken()
	if strings.HasSuffix(wrong, "A") {
		wrong = wrong[:len(wrong)-1] + "B"
	} else {
		wrong = wrong[:len(wrong)-1] + "A"
	}
	rec := httptest.NewRecorder()
	f.handler.ServeHTTP(rec, httptest.NewRequest("GET", "/?t="+wrong, nil))
	if rec.Code != http.StatusForbidden {
		t.Fatalf("wrong token status = %d, want 403", rec.Code)
	}
	if len(rec.Result().Cookies()) != 0 {
		t.Fatal("wrong token must not issue a session cookie")
	}
}

// 标准模式保持原来的口令登录：门禁关闭，登录页必须能看到。
func TestTokenGateOffInStandardMode(t *testing.T) {
	f := newGateFixture(t, vault.Standard, "127.0.0.1:49467")
	if f.server.TokenGateEnabled() {
		t.Fatal("token gate must stay off in standard mode")
	}
	rec := httptest.NewRecorder()
	f.handler.ServeHTTP(rec, httptest.NewRequest("GET", "/", nil))
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), "SPA") {
		t.Fatalf("login page must stay reachable, status = %d", rec.Code)
	}
	if rec := f.apiMe(nil); rec.Code != 401 {
		t.Fatalf("api status = %d, want 401", rec.Code)
	}
}

// 非回环监听时不启用门禁：此时应当用口令登录，而不是靠本机令牌。
func TestTokenGateOffWhenExposed(t *testing.T) {
	f := newGateFixture(t, vault.Convenience, "0.0.0.0:49467")
	if f.server.TokenGateEnabled() {
		t.Fatal("token gate must stay off when listening on non-loopback")
	}
}

// 环境变量可以关掉门禁（排查或更保守的部署）。
func TestTokenGateDisabledByEnv(t *testing.T) {
	t.Setenv("TERMDECK_LAUNCH_TOKEN", "0")
	f := newGateFixture(t, vault.Convenience, "127.0.0.1:49467")
	if f.server.TokenGateEnabled() {
		t.Fatal("TERMDECK_LAUNCH_TOKEN=0 must disable the gate")
	}
	if rec := f.apiMe(nil); rec.Code != 401 {
		t.Fatalf("api status = %d, want 401", rec.Code)
	}
}

func (f gateFixture) apiMe(cookie *http.Cookie) *httptest.ResponseRecorder {
	req := httptest.NewRequest("GET", "/api/auth/me", nil)
	if cookie != nil {
		req.AddCookie(cookie)
	}
	rec := httptest.NewRecorder()
	f.handler.ServeHTTP(rec, req)
	return rec
}

// 门禁关闭（标准模式）时，带 ?t= 的页面请求也要把参数去掉，不能留在地址栏。
func TestTokenStrippedWhenGateOff(t *testing.T) {
	f := newGateFixture(t, vault.Standard, "127.0.0.1:49467")
	rec := httptest.NewRecorder()
	f.handler.ServeHTTP(rec, httptest.NewRequest("GET", "/?t=whatever", nil))
	if rec.Code != http.StatusFound {
		t.Fatalf("status = %d, want 302 to strip token", rec.Code)
	}
	if loc := rec.Header().Get("Location"); strings.Contains(loc, "t=") {
		t.Fatalf("location still carries token: %q", loc)
	}
}

// 门禁状态的解释短语必须可读且不含凭据。
func TestTokenGateReason(t *testing.T) {
	convenience := newGateFixture(t, vault.Convenience, "127.0.0.1:49467")
	if got := convenience.server.TokenGateReason(); got != "enabled" {
		t.Fatalf("reason = %q, want enabled", got)
	}
	standard := newGateFixture(t, vault.Standard, "127.0.0.1:49467")
	if got := standard.server.TokenGateReason(); got != "mode_standard" {
		t.Fatalf("reason = %q, want mode_standard", got)
	}
	exposed := newGateFixture(t, vault.Convenience, "0.0.0.0:49467")
	if got := exposed.server.TokenGateReason(); got != "not_loopback" {
		t.Fatalf("reason = %q, want not_loopback", got)
	}
}

// 已经登录（有有效会话）时再带 ?t= 打开，也要把参数去掉，不能让令牌留在地址栏。
func TestTokenStrippedWithValidSession(t *testing.T) {
	f := newGateFixture(t, vault.Convenience, "127.0.0.1:49467")

	// 先正常换一次会话
	rec := httptest.NewRecorder()
	f.handler.ServeHTTP(rec, httptest.NewRequest("GET", "/?t="+f.server.LaunchToken(), nil))
	cookies := rec.Result().Cookies()
	if len(cookies) == 0 {
		t.Fatal("token exchange did not set a session cookie")
	}

	// 再带着同一个 Cookie 和 ?t= 访问：应当 302 去参数，而不是直接渲染页面
	req := httptest.NewRequest("GET", "/?t="+f.server.LaunchToken(), nil)
	req.AddCookie(cookies[0])
	rec = httptest.NewRecorder()
	f.handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusFound {
		t.Fatalf("status = %d, want 302 even with a valid session", rec.Code)
	}
	if loc := rec.Header().Get("Location"); strings.Contains(loc, "t=") {
		t.Fatalf("location still carries token: %q", loc)
	}
}
