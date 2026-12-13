// Round-three HTTP tests cover authority, persistence, validation and cache authorization.
// 注意事项：遵循 AGENTS.md > skills/ > 文件头注释。
package api

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"termdeck/internal/auth"
	"termdeck/internal/config"
	"termdeck/internal/monitor"
	"termdeck/internal/quickcmd"
	"termdeck/internal/session"
	"termdeck/internal/store"
	"termdeck/internal/vault"
)

func TestRound3HTTP(t *testing.T) {
	dir := t.TempDir()
	db := filepath.Join(dir, "state.db")
	st, err := store.Open(db)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()
	v := vault.New(filepath.Join(dir, "vault.key"))
	if err = v.Initialize("tdfx7Km2Q"); err != nil {
		t.Fatal(err)
	}
	a := auth.New(st, v)
	for _, role := range []string{"admin", "agent"} {
		if _, err = a.CreateUser(role, "tdfx7Km2Q", role, role == "agent"); err != nil {
			t.Fatal(err)
		}
	}
	repo := session.NewSQLiteRepo(st, v)
	srv := New(config.Default(), repo, a, st, slog.New(slog.NewTextHandler(io.Discard, nil)))
	handler := srv.Handler()
	calls := 0
	srv.metrics = monitor.New(func(_ context.Context, id string) (monitor.ExecFunc, func(), error) {
		calls++
		return func(context.Context, string) (string, error) { return "Windows_NT", nil }, func() {}, nil
	})
	call := func(method, path, body string, cookie *http.Cookie, status int) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		if cookie != nil {
			req.AddCookie(cookie)
		}
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, req)
		if w.Code != status {
			t.Fatalf("%s %s got %d want %d: %s", method, path, w.Code, status, w.Body.String())
		}
		return w
	}
	login := func(name string) *http.Cookie {
		return call("POST", "/api/auth/login", `{"username":"`+name+`","password":"tdfx7Km2Q"}`, nil, 200).Result().Cookies()[0]
	}
	admin, agent := login("admin"), login("agent")
	for _, path := range []string{"/api/quick-commands", "/api/preferences", "/api/sessions/missing/metrics"} {
		call("GET", path, "", nil, 401)
	}
	call("POST", "/api/quick-commands", `{}`, agent, 403)
	call("GET", "/api/quick-commands", "", agent, 200)
	call("POST", "/api/quick-commands", `{"name":"missing command"}`, admin, 422)
	call("POST", "/api/quick-commands", `{"name":"x","command":"pwd","extra":true}`, admin, 422)
	res := call("POST", "/api/quick-commands", `{"name":"List","command":"ls -la","group":"B","sortOrder":2}`, admin, 201)
	var created struct {
		Command quickcmd.Command `json:"command"`
	}
	if err = json.Unmarshal(res.Body.Bytes(), &created); err != nil {
		t.Fatal(err)
	}
	id := created.Command.ID
	call("PUT", "/api/quick-commands/"+id, `{"name":"pwd","command":"pwd","group":"A","sortOrder":1}`, agent, 403)
	call("DELETE", "/api/quick-commands/"+id, "", agent, 403)
	call("PUT", "/api/quick-commands/"+id, `{"name":"pwd","command":"pwd","group":"A","sortOrder":1}`, admin, 200)
	call("POST", "/api/quick-commands", `{"name":"last","command":"date","group":"B","sortOrder":0}`, admin, 201)
	list := call("GET", "/api/quick-commands", "", admin, 200)
	if strings.Index(list.Body.String(), `"group":"A"`) > strings.Index(list.Body.String(), `"group":"B"`) {
		t.Fatal("bad sort")
	}
	for _, body := range []string{`{}`, `{"preferences":null}`, `{"preferences":{"lockPassword":"tdfx7Km2Q"}}`, `{"preferences":{"lockScreen":true}}`, `{"preferences":{"token":"tdfx7Km2Q"}}`, `{"preferences":{"theme":{"password":"tdfx7Km2Q"}}}`, `{"preferences":{"unknown":1}}`, `{"preferences":{"terminalFontSize":11}}`, `{"preferences":{"terminalFontSize":14.5}}`, `{"preferences":{"scrollback":999}}`, `{"preferences":{"lineHeight":0.5}}`, `{"preferences":{"lineHeight":3.1}}`, `{"preferences":{"logRetentionDays":3651}}`, `{"preferences":{"copyOnSelect":"true"}}`, `{"preferences":{"theme":"bad\n"}}`} {
		call("PUT", "/api/preferences", body, admin, 422)
	}
	call("PUT", "/api/preferences", `{"preferences":{"theme":"dark","terminalFontSize":14,"scrollback":3000,"lineHeight":1,"enhancedDownload":true,"closePrompt":true}}`, admin, 200)
	merged := call("PUT", "/api/preferences", `{"preferences":{"theme":"light"}}`, admin, 200)
	if !strings.Contains(merged.Body.String(), `"terminalFontSize":14`) {
		t.Fatal("not merged")
	}
	empty := call("GET", "/api/preferences", "", agent, 200)
	if empty.Body.String() != "{\"preferences\":{}}\n" {
		t.Fatal("user preferences leaked")
	}
	call("PUT", "/api/preferences", `{"preferences":{"theme":"agent"}}`, agent, 200)
	c := call("POST", "/api/sessions", `{"name":"target","host":"h","port":22,"user":"u","authType":"password"}`, admin, 201)
	var target struct {
		Session session.Session `json:"session"`
	}
	_ = json.Unmarshal(c.Body.Bytes(), &target)
	path := "/api/sessions/" + target.Session.ID + "/metrics"
	call("GET", path, "", agent, 403)
	metrics := call("GET", path, "", admin, 200)
	if !strings.Contains(metrics.Body.String(), `"status":"unavailable"`) || !strings.Contains(metrics.Body.String(), `"cpuPercent":null`) || !strings.Contains(metrics.Body.String(), `"collectedAt":"`) {
		t.Fatal(metrics.Body.String())
	}
	call("GET", path, "", admin, 200)
	if calls != 1 {
		t.Fatal("not cached")
	}
	call("GET", path, "", agent, 403)
	if calls != 1 {
		t.Fatal("scope checked after collection")
	}
	call("PATCH", "/api/sessions/"+target.Session.ID, `{"agentAllowed":true}`, admin, 200)
	call("GET", path, "", agent, 200)
	// Cookie and all durable data survive closing/reopening the actual SQLite database.
	if err = st.Close(); err != nil {
		t.Fatal(err)
	}
	st, err = store.Open(db)
	if err != nil {
		t.Fatal(err)
	}
	a = auth.New(st, v)
	srv = New(config.Default(), session.NewSQLiteRepo(st, v), a, st, nil)
	handler = srv.Handler()
	persisted := call("GET", "/api/preferences", "", admin, 200)
	if !strings.Contains(persisted.Body.String(), `"theme":"light"`) || !strings.Contains(persisted.Body.String(), `"terminalFontSize":14`) {
		t.Fatal(persisted.Body.String())
	}
	persisted = call("GET", "/api/quick-commands", "", admin, 200)
	if !strings.Contains(persisted.Body.String(), id) {
		t.Fatal("commands not persistent")
	}
	call("DELETE", "/api/quick-commands/"+id, "", admin, 204)
	call("DELETE", "/api/quick-commands/"+id, "", admin, 404)
	call("PUT", "/api/quick-commands/missing", `{"name":"x","command":"pwd"}`, admin, 404)
	var n int
	if err = st.DB().QueryRow(`SELECT count(*) FROM audit_log WHERE action IN ('quick_command.create','quick_command.update','quick_command.delete')`).Scan(&n); err != nil || n != 4 {
		t.Fatalf("audit %d %v", n, err)
	}
	call("PUT", "/api/preferences", `{"preferences":{"theme":"`+strings.Repeat("x", 1<<20)+`"}}`, admin, 413)
}
