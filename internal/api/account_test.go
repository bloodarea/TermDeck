// Account security integration tests use temporary storage, never the running data directory.
// 注意事项：遵循 AGENTS.md > skills/ > 文件头注释。
package api

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"termdeck/internal/auth"
	"termdeck/internal/config"
	"termdeck/internal/session"
	"termdeck/internal/store"
	"termdeck/internal/vault"
)

type accountFixture struct {
	server  *Server
	handler http.Handler
	st      *store.Store
	v       *vault.FileVault
	keyPath string
}

func newAccountFixture(t *testing.T) accountFixture {
	t.Helper()
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	keyPath := filepath.Join(t.TempDir(), "vault.key")
	v := vault.New(keyPath)
	if err := v.InitializeMode("tdfx7Km2Q", vault.Standard); err != nil {
		t.Fatal(err)
	}
	a := auth.New(st, v)
	if _, err := a.CreateUser("admin", "tdfx7Km2Q", "admin", false); err != nil {
		t.Fatal(err)
	}
	s := New(config.Default(), session.NewSQLiteRepo(st, v), a, st, nil)
	t.Cleanup(s.cancel)
	if err := s.SetVault(v); err != nil {
		t.Fatal(err)
	}
	return accountFixture{s, s.Handler(), st, v, keyPath}
}
func (f accountFixture) call(t *testing.T, path string, body any, cookie *http.Cookie, ip string, status int) *httptest.ResponseRecorder {
	t.Helper()
	data, err := json.Marshal(body)
	if err != nil {
		t.Fatal(err)
	}
	method := "POST"
	if path == "/api/auth/me" {
		method = "GET"
	}
	req := httptest.NewRequest(method, path, bytes.NewReader(data))
	req.RemoteAddr = ip
	req.Header.Set("X-Forwarded-For", "198.51.100.99")
	if cookie != nil {
		req.AddCookie(cookie)
	}
	rec := httptest.NewRecorder()
	f.handler.ServeHTTP(rec, req)
	if rec.Code != status {
		t.Fatalf("%s: want %d got %d", path, status, rec.Code)
	}
	return rec
}
func loginBody(password string) map[string]string {
	return map[string]string{"username": "admin", "password": password}
}
func passwordBody(old, next string) map[string]string {
	return map[string]string{"oldPassword": old, "newPassword": next}
}
func TestAccountPasswordAndVault(t *testing.T) {
	f := newAccountFixture(t)
	ip := "192.0.2.1:12345"
	f.call(t, "/api/auth/password", passwordBody("tdfx7Km2Q", strings.Repeat("n", 16)), nil, ip, 401)
	login := f.call(t, "/api/auth/login", loginBody("tdfx7Km2Q"), nil, ip, 200)
	cookie := login.Result().Cookies()[0]
	me := f.call(t, "/api/auth/me", nil, cookie, ip, 200)
	if !strings.Contains(me.Body.String(), `"defaultPassword":true`) {
		t.Fatal("missing default flag")
	}
	next := strings.Repeat("n", 16)
	wrong := f.call(t, "/api/auth/password", passwordBody(strings.Repeat("w", 16), next), cookie, ip, 401)
	if !strings.Contains(wrong.Body.String(), `"code":"invalid_credentials"`) {
		t.Fatal("wrong old error code")
	}
	// 口令策略只看长度：过短与过长都必须被拒（仓库里不再有「出厂口令」字面量）。
	for _, invalid := range []string{"short", strings.Repeat("x", 129)} {
		result := f.call(t, "/api/auth/password", passwordBody("tdfx7Km2Q", invalid), cookie, ip, 422)
		if !strings.Contains(result.Body.String(), `"code":"invalid"`) {
			t.Fatal("invalid new error code")
		}
	}
	// An existing stored proxy credential must survive rewrapping and logout/login.
	sealed, err := f.v.Encrypt([]byte("tdfx7Km2Q"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.st.DB().Exec(`INSERT INTO vault_items(ref,nonce,ciphertext,created_at,updated_at) VALUES(?,?,?,?,?)`, "proxy", []byte{}, sealed, store.Now(), store.Now()); err != nil {
		t.Fatal(err)
	}
	f.call(t, "/api/auth/password", passwordBody("tdfx7Km2Q", next), cookie, ip, 204)
	me = f.call(t, "/api/auth/me", nil, cookie, ip, 200)
	if !strings.Contains(me.Body.String(), `"defaultPassword":false`) {
		t.Fatal("default flag not cleared or cookie invalidated")
	}
	f.call(t, "/api/auth/password", passwordBody(next, next), cookie, ip, 422)
	f.call(t, "/api/auth/logout", nil, cookie, ip, 204)
	if f.v.IsUnlocked() {
		t.Fatal("logout did not lock vault")
	}
	f.call(t, "/api/auth/login", loginBody("tdfx7Km2Q"), nil, ip, 401)
	f.call(t, "/api/auth/login", loginBody(next), nil, ip, 200)
	if !f.v.IsUnlocked() {
		t.Fatal("new password failed to auto-unlock vault")
	}
	var stored []byte
	if err := f.st.DB().QueryRow(`SELECT ciphertext FROM vault_items WHERE ref='proxy'`).Scan(&stored); err != nil {
		t.Fatal(err)
	}
	plain, err := f.v.Decrypt(stored)
	if err != nil || string(plain) != "tdfx7Km2Q" {
		t.Fatal("stored credential changed")
	}
	var count int
	var detail string
	if err := f.st.DB().QueryRow(`SELECT count(*),detail_json FROM audit_log WHERE action='auth.password.change'`).Scan(&count, &detail); err != nil || count != 1 || detail != "{}" {
		t.Fatal("password audit missing or contains credential fields", err)
	}
}
func TestPasswordDatabaseFailureRollsBackVault(t *testing.T) {
	f := newAccountFixture(t)
	ip := "192.0.2.1:12345"
	cookie := f.call(t, "/api/auth/login", loginBody("tdfx7Km2Q"), nil, ip, 200).Result().Cookies()[0]
	original, err := os.ReadFile(f.keyPath)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.st.DB().Exec(`CREATE TRIGGER reject_password BEFORE UPDATE OF password_hash ON users BEGIN SELECT RAISE(ABORT,'injected'); END`); err != nil {
		t.Fatal(err)
	}
	next := strings.Repeat("n", 16)
	f.call(t, "/api/auth/password", passwordBody("tdfx7Km2Q", next), cookie, ip, 500)
	after, _ := os.ReadFile(f.keyPath)
	if !bytes.Equal(original, after) {
		t.Fatal("vault rollback bytes differ")
	}
	f.v.Lock()
	if err := f.v.Unlock("tdfx7Km2Q"); err != nil {
		t.Fatal("old vault unavailable after rollback")
	}
	f.call(t, "/api/auth/login", loginBody(next), nil, ip, 401)
	f.call(t, "/api/auth/login", loginBody("tdfx7Km2Q"), nil, ip, 200)
	var count int
	f.st.DB().QueryRow(`SELECT count(*) FROM audit_log WHERE action='auth.password.change'`).Scan(&count)
	if count != 0 {
		t.Fatal("rolled-back password produced success audit")
	}
	f.v.Lock()
	f.call(t, "/api/auth/password", passwordBody("tdfx7Km2Q", next), cookie, ip, 409)
}
func TestLoginThrottleExpiryIsolationAndAudits(t *testing.T) {
	f := newAccountFixture(t)
	now := time.Now()
	f.server.loginLimits.now = func() time.Time { return now }
	ip := "192.0.2.1:12345"
	for i := 0; i < 5; i++ {
		f.call(t, "/api/auth/login", loginBody("wrong"), nil, ip, 401)
	}
	rec := f.call(t, "/api/auth/login", loginBody("tdfx7Km2Q"), nil, "192.0.2.1:9876", 429)
	if rec.Header().Get("Retry-After") != "60" {
		t.Fatal("missing retry seconds")
	}
	now = now.Add(1500 * time.Millisecond)
	rec = f.call(t, "/api/auth/login", loginBody("wrong"), nil, ip, 429)
	if rec.Header().Get("Retry-After") != "59" {
		t.Fatal("retry must round up remaining duration")
	}
	f.call(t, "/api/auth/login", loginBody("tdfx7Km2Q"), nil, "192.0.2.2:12345", 200)
	f.call(t, "/api/auth/login", map[string]string{"username": "other", "password": "wrong"}, nil, ip, 401)
	now = now.Add(58500 * time.Millisecond)
	f.call(t, "/api/auth/login", loginBody("tdfx7Km2Q"), nil, ip, 200)
	// A success clears earlier consecutive failures.
	for i := 0; i < 4; i++ {
		f.call(t, "/api/auth/login", loginBody("wrong"), nil, ip, 401)
	}
	f.call(t, "/api/auth/login", loginBody("tdfx7Km2Q"), nil, ip, 200)
	f.call(t, "/api/auth/login", loginBody("wrong"), nil, ip, 401)
	var detail, remote string
	if err := f.st.DB().QueryRow(`SELECT detail_json,remote_addr FROM audit_log WHERE action='auth.login.throttled' LIMIT 1`).Scan(&detail, &remote); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(detail, `"username":"admin"`) || !strings.Contains(detail, `"ip":"192.0.2.1"`) || strings.Contains(detail, "password") || remote != "192.0.2.1" {
		t.Fatal("throttle audit lacks username/IP or leaked credential")
	}
	var failures, successes int
	f.st.DB().QueryRow(`SELECT count(*) FROM audit_log WHERE action='auth.login' AND result='failed'`).Scan(&failures)
	f.st.DB().QueryRow(`SELECT count(*) FROM audit_log WHERE action='auth.login' AND result='ok'`).Scan(&successes)
	if failures != 11 || successes != 3 {
		t.Fatalf("login audit counts %d %d", failures, successes)
	}
	now = now.Add(10 * time.Minute)
	f.server.loginLimits.mu.Lock()
	f.server.loginLimits.retryAfter(loginKey{"unused", "192.0.2.9"})
	n := len(f.server.loginLimits.entries)
	f.server.loginLimits.mu.Unlock()
	if n != 0 {
		t.Fatal("expired entries retained")
	}
}
func TestConcurrentLoginFailuresCannotBypassLimit(t *testing.T) {
	f := newAccountFixture(t)
	var wg sync.WaitGroup
	codes := make(chan int, 10)
	for i := 0; i < 10; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			req := httptest.NewRequest("POST", "/api/auth/login", strings.NewReader(`{"username":"missing","password":"tdfx7Km2Q"}`))
			req.RemoteAddr = "192.0.2.1:12345"
			rec := httptest.NewRecorder()
			f.handler.ServeHTTP(rec, req)
			codes <- rec.Code
		}()
	}
	wg.Wait()
	close(codes)
	counts := map[int]int{}
	for code := range codes {
		counts[code]++
	}
	if counts[401] != 5 || counts[429] != 5 {
		t.Fatalf("concurrent statuses %v", counts)
	}
}

// 初始口令提示是「每个实例只提醒一次」：读接口本身不消耗标记，ack 之后同一实例不再提示，
// 但换一个新实例（模拟引擎重启）会重新提示。
func TestPasswordNoticeShownOncePerInstance(t *testing.T) {
	f := newAccountFixture(t)
	ip := "192.0.2.7:12345"
	login := f.call(t, "/api/auth/login", loginBody("tdfx7Km2Q"), nil, ip, 200)
	cookie := login.Result().Cookies()[0]

	// 首次读取：需要提示。
	if me := f.call(t, "/api/auth/me", nil, cookie, ip, 200); !strings.Contains(me.Body.String(), `"passwordNotice":true`) {
		t.Fatalf("first me should ask for notice: %s", me.Body.String())
	}
	// 再读一次（等价于刷新页面）：读接口不消耗标记，仍为 true，由前端渲染后 ack。
	if me := f.call(t, "/api/auth/me", nil, cookie, ip, 200); !strings.Contains(me.Body.String(), `"passwordNotice":true`) {
		t.Fatalf("reading me must not consume the notice: %s", me.Body.String())
	}

	// 未登录不能 ack。
	req := httptest.NewRequest("POST", "/api/auth/password-notice", strings.NewReader(""))
	req.RemoteAddr = ip
	rec := httptest.NewRecorder()
	f.handler.ServeHTTP(rec, req)
	if rec.Code != 401 {
		t.Fatalf("anonymous ack: want 401 got %d", rec.Code)
	}

	f.call(t, "/api/auth/password-notice", nil, cookie, ip, 200)
	// ack 之后同一实例不再提示，且重复 ack 幂等。
	for i := 0; i < 2; i++ {
		if me := f.call(t, "/api/auth/me", nil, cookie, ip, 200); !strings.Contains(me.Body.String(), `"passwordNotice":false`) {
			t.Fatalf("notice reappeared in the same instance: %s", me.Body.String())
		}
		f.call(t, "/api/auth/password-notice", nil, cookie, ip, 200)
	}

	// 同一库、新实例（引擎重启）：标记复位，重新提示一次。
	restarted := New(config.Default(), session.NewSQLiteRepo(f.st, f.v), auth.New(f.st, f.v), f.st, nil)
	t.Cleanup(restarted.cancel)
	if err := restarted.SetVault(f.v); err != nil {
		t.Fatal(err)
	}
	req = httptest.NewRequest("GET", "/api/auth/me", nil)
	req.RemoteAddr = ip
	req.AddCookie(cookie)
	rec = httptest.NewRecorder()
	restarted.Handler().ServeHTTP(rec, req)
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"passwordNotice":true`) {
		t.Fatalf("restarted instance should ask again: %d %s", rec.Code, rec.Body.String())
	}
}
