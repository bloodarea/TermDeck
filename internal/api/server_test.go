// HTTP integration tests assert the public contract and database-side effects.
// 注意事项：遵循 AGENTS.md > skills/ > 文件头注释。
package api

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"termdeck/internal/auth"
	"termdeck/internal/config"
	"termdeck/internal/session"
	"termdeck/internal/store"
	"termdeck/internal/vault"
	"testing"
)

func TestHTTPBusinessChain(t *testing.T) {
	dir := t.TempDir()
	db := filepath.Join(dir, "termdeck.db")
	st, err := store.Open(db)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()
	v := vault.New(filepath.Join(dir, "vault.key"))
	// 标准模式：这些用例断言「清空会话即锁库」，便捷模式按设计不锁库。
	if err = v.InitializeMode("tdfx7Km2Q", vault.Standard); err != nil {
		t.Fatal(err)
	}
	a := auth.New(st, v)
	if _, err = a.CreateUser("admin", "tdfx7Km2Q", "admin", false); err != nil {
		t.Fatal(err)
	}
	if _, err = a.CreateUser("agent", "tdfx7Km2Q", "agent", true); err != nil {
		t.Fatal(err)
	}
	cfg := config.Default()
	cfg.WebDist = filepath.Join(dir, "web")
	if err = os.MkdirAll(cfg.WebDist, 0700); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(cfg.WebDist, "index.html"), []byte("SPA marker"), 0600); err != nil {
		t.Fatal(err)
	}
	if err = os.MkdirAll(filepath.Join(cfg.WebDist, "assets"), 0700); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(cfg.WebDist, "assets", "index-abc123.js"), []byte("console.log(1)"), 0600); err != nil {
		t.Fatal(err)
	}
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	handler := New(cfg, session.NewSQLiteRepo(st, v), a, st, logger).Handler()
	call := func(method, path, body string, cookie *http.Cookie, code int) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		if cookie != nil {
			req.AddCookie(cookie)
		}
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != code {
			t.Fatalf("%s %s: want %d got %d %s", method, path, code, rec.Code, rec.Body.String())
		}
		return rec
	}
	call("GET", "/api/sessions", "", nil, 401)
	call("GET", "/ws", "", nil, 401)
	call("GET", "/api/auth/me", "", nil, 401)
	call("GET", "/api/health", "", nil, 200)
	// 「关于」等界面只从 /api/version 取版本号：这里钉住产品版本、数据库结构版本与外壳版本，
	// 避免界面另写一份硬编码后随发版漂移，也保证更新前校验拿得到这三个值。
	versionBody := call("GET", "/api/version", "", nil, 200).Body.String()
	for _, want := range []string{
		`"version":"` + Version + `"`,
		fmt.Sprintf(`"dataVersion":%d`, store.SchemaVersion),
		`"launcherVersion":`,
	} {
		if !strings.Contains(versionBody, want) {
			t.Fatalf("/api/version missing %s: %s", want, versionBody)
		}
	}
	call("POST", "/api/health", "", nil, 405)
	call("GET", "/api/auth/bootstrap", "", nil, 200)
	call("POST", "/api/auth/login", `{"username":"admin","password":"incorrect"}`, nil, 401)
	login := call("POST", "/api/auth/login", `{"username":"admin","password":"tdfx7Km2Q"}`, nil, 200)
	cookies := login.Result().Cookies()
	if len(cookies) != 1 || !cookies[0].HttpOnly || cookies[0].Path != "/" || cookies[0].SameSite != http.SameSiteLaxMode || cookies[0].Secure {
		t.Fatal("bad cookie", cookies)
	}
	if strings.Contains(login.Body.String(), cookies[0].Value) || strings.Contains(login.Body.String(), "tdfx7Km2Q") {
		t.Fatal("login leaked secret")
	}
	cookie := cookies[0]
	call("GET", "/api/auth/me", "", cookie, 200)
	call("POST", "/api/sessions", `{"name":"invalid"}`, cookie, 422)
	call("POST", "/api/sessions", `{"name":"no secrets","host":"h","port":22,"user":"u","authType":"password","options":{"proxy":{"Password":"tdfx7Km2Q"}}}`, cookie, 422)
	call("POST", "/api/sessions", `{} {}`, cookie, 422)
	call("POST", "/api/auth/login", `{"username":"admin","password":"tdfx7Km2Q","extra":true}`, nil, 422)
	call("POST", "/api/auth/login", `{"password":"`+strings.Repeat("x", 1<<20)+`"}`, nil, 413)
	body := `{"name":"prod","host":"127.0.0.1","port":22,"user":"root","authType":"password","group":"G","options":{"fontSize":14},"credential":{"password":"tdfx7Km2Q"}}`
	rec := call("POST", "/api/sessions", body, cookie, 201)
	var created struct {
		Session session.Session `json:"session"`
	}
	if err = json.Unmarshal(rec.Body.Bytes(), &created); err != nil {
		t.Fatal(err)
	}
	id := created.Session.ID
	if id == "" || !created.Session.HasPassword || strings.Contains(rec.Body.String(), "tdfx7Km2Q") || strings.Contains(rec.Body.String(), "credentialRef") {
		t.Fatal(rec.Body.String())
	}
	call("GET", "/api/sessions?q=prod&group=G", "", cookie, 200)
	call("GET", "/api/sessions/"+id, "", cookie, 200)
	call("PATCH", "/api/sessions/"+id, `{"name":"renamed","color":"#ff0000"}`, cookie, 200)
	call("PATCH", "/api/sessions/"+id, `{"host":"forbidden-field"}`, cookie, 422)
	call("PUT", "/api/sessions/"+id, `{"name":"renamed","host":"127.0.0.1","port":22,"user":"root","authType":"password","group":"G"}`, cookie, 200)
	clone := call("POST", "/api/sessions/"+id+"/clone", `{}`, cookie, 201)
	if bytes.Contains(clone.Body.Bytes(), []byte(`"hasPassword":true`)) {
		t.Fatal("clone leaked credential")
	}
	call("POST", "/api/sessions/reorder", `{"group":"G","ids":["`+id+`"]}`, cookie, 200)
	exp := call("GET", "/api/sessions/export", "", cookie, 200)
	if strings.Contains(exp.Body.String(), "tdfx7Km2Q") || strings.Contains(exp.Body.String(), "credentialRef") {
		t.Fatal("export leaked")
	}
	call("POST", "/api/sessions/import", `{"version":1,"sessions":[{"name":"imported","host":"h","port":22,"user":"u","authType":"password"}]}`, cookie, 200)
	call("POST", "/api/sessions/import", `{"version":2,"sessions":[]}`, cookie, 422)
	call("POST", "/api/sessions/import", exp.Body.String(), cookie, 200)
	agentLogin := call("POST", "/api/auth/login", `{"username":"agent","password":"tdfx7Km2Q"}`, nil, 200)
	agentCookie := agentLogin.Result().Cookies()[0]
	for _, pair := range [][2]string{{"GET", "/api/sessions/" + id}, {"DELETE", "/api/sessions/" + id}, {"POST", "/api/sessions/" + id + "/clone"}, {"PATCH", "/api/sessions/" + id}, {"GET", "/api/audit"}, {"GET", "/api/sessions/export"}, {"POST", "/api/sessions/import"}} {
		payload := "{}"
		if pair[0] == "PATCH" {
			payload = `{"name":"blocked"}`
		}
		call(pair[0], pair[1], payload, agentCookie, 403)
	}
	list := call("GET", "/api/sessions", "", agentCookie, 200)
	if strings.Contains(list.Body.String(), id) {
		t.Fatal("agent list leaked disallowed row")
	}
	call("PATCH", "/api/sessions/"+id, `{"agentAllowed":true}`, cookie, 200)
	call("GET", "/api/sessions/"+id, "", agentCookie, 200)
	call("PATCH", "/api/sessions/"+id, `{"agentAllowed":false}`, agentCookie, 403)
	req := httptest.NewRequest("GET", "/api/auth/me", nil)
	req.Header.Set("Authorization", "Bearer "+agentCookie.Value)
	bearer := httptest.NewRecorder()
	handler.ServeHTTP(bearer, req)
	if bearer.Code != 200 {
		t.Fatal("bearer failed")
	}
	call("POST", "/api/auth/agent-token", `{}`, cookie, 501)
	call("GET", "/api/missing", "", cookie, 404)
	call("POST", "/api/sessions/"+id, "", cookie, 405)
	spa := call("GET", "/some/client/route", "", nil, 200)
	if spa.Body.String() != "SPA marker" {
		t.Fatal(spa.Body.String())
	}
	// 自动更新只替换 app/：入口不能被缓存，否则普通刷新仍吃旧版本；带哈希的产物相反要长缓存。
	if got := spa.Header().Get("Cache-Control"); !strings.Contains(got, "no-cache") {
		t.Fatalf("SPA 回退必须禁用强缓存：%q", got)
	}
	if got := call("GET", "/", "", nil, 200).Header().Get("Cache-Control"); !strings.Contains(got, "no-cache") {
		t.Fatalf("入口 index.html 必须禁用强缓存：%q", got)
	}
	if got := call("GET", "/assets/index-abc123.js", "", nil, 200).Header().Get("Cache-Control"); !strings.Contains(got, "immutable") {
		t.Fatalf("带哈希的静态产物应可长期缓存：%q", got)
	}
	if err = st.Close(); err != nil {
		t.Fatal(err)
	}
	st, err = store.Open(db)
	if err != nil {
		t.Fatal(err)
	}
	v.Lock()
	v = vault.New(filepath.Join(dir, "vault.key"))
	if err = st.InvalidateAllAuthSessions(context.Background()); err != nil {
		t.Fatal(err)
	}
	a = auth.New(st, v)
	handler = New(cfg, session.NewSQLiteRepo(st, v), a, st, logger).Handler()
	if v.IsUnlocked() {
		t.Fatal("restart must leave vault locked")
	}
	for _, old := range []*http.Cookie{cookie, agentCookie} {
		call("GET", "/api/auth/me", "", old, 401)
		call("GET", "/api/sessions/"+id, "", old, 401)
		call("GET", "/ws", "", old, 401)
	}
	if err = st.InvalidateAllAuthSessions(context.Background()); err != nil {
		t.Fatal("invalidation must be idempotent", err)
	}
	freshLogin := call("POST", "/api/auth/login", `{"username":"admin","password":"tdfx7Km2Q"}`, nil, 200)
	freshCookie := freshLogin.Result().Cookies()[0]
	if freshCookie.Value == cookie.Value {
		t.Fatal("restart reused old login token")
	}
	cookie = freshCookie
	if !v.IsUnlocked() {
		t.Fatal("fresh login did not unlock vault")
	}
	call("GET", "/api/auth/me", "", cookie, 200)
	restored := call("GET", "/api/sessions/"+id, "", cookie, 200)
	if !strings.Contains(restored.Body.String(), `"hasPassword":true`) {
		t.Fatal("restart failed")
	}
	v.Lock()
	call("PATCH", "/api/sessions/"+id, `{"remark":"locked config works"}`, cookie, 200)
	call("PUT", "/api/sessions/"+id, body, cookie, 423)
	call("POST", "/api/auth/login", `{"username":"admin","password":"tdfx7Km2Q"}`, nil, 200)
	audit := call("GET", "/api/audit?limit=100", "", cookie, 200)
	if !strings.Contains(audit.Body.String(), "session.create") || !strings.Contains(audit.Body.String(), "session.export") {
		t.Fatal("audit missing", audit.Body.String())
	}
	call("DELETE", "/api/sessions/"+id, "", cookie, 204)
	call("GET", "/api/sessions/"+id, "", cookie, 404)
	call("POST", "/api/auth/logout", "", cookie, 204)
	if v.IsUnlocked() {
		t.Fatal("logout did not lock")
	}
	call("GET", "/api/auth/me", "", cookie, 401)
	var count int
	if err = st.DB().QueryRow(`SELECT count(*) FROM audit_log WHERE action='session.delete'`).Scan(&count); err != nil || count != 1 {
		t.Fatal("audit not persisted", count, err)
	}
}
