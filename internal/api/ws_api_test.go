// HTTP/WS tests exercise cookie authentication, scope enforcement and real fixture channels.
// 注意事项：遵循 AGENTS.md > skills/ > 文件头注释。
// Runtime fixture secrets are read locally and never printed on failure.
package api

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"termdeck/internal/auth"
	"termdeck/internal/config"
	"termdeck/internal/session"
	"termdeck/internal/store"
	"termdeck/internal/terminal"
	"termdeck/internal/vault"
)

func apiFixture(t *testing.T) (*Server, *httptest.Server, *session.SQLiteRepo, *vault.FileVault, *http.Cookie, *http.Cookie) {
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
	a := auth.New(st, v)
	if _, e = a.CreateUser("admin", "tdfx7Km2Q", "admin", false); e != nil {
		t.Fatal(e)
	}
	if _, e = a.CreateUser("agent", "tdfx7Km2Q", "agent", true); e != nil {
		t.Fatal(e)
	}
	repo := session.NewSQLiteRepo(st, v)
	cfg := config.Default()
	cfg.LocalRoot = t.TempDir()
	s := New(cfg, repo, a, st, slog.New(slog.NewTextHandler(io.Discard, nil)))
	t.Cleanup(func() { _ = s.Close(); v.Lock() })
	ts := httptest.NewServer(s.Handler())
	t.Cleanup(ts.Close)
	login := func(user string) *http.Cookie {
		r, e := http.Post(ts.URL+"/api/auth/login", "application/json", strings.NewReader(`{"username":"`+user+`","password":"tdfx7Km2Q"}`))
		if e != nil {
			t.Fatal(e)
		}
		defer r.Body.Close()
		if r.StatusCode != 200 {
			t.Fatal("login failed")
		}
		return r.Cookies()[0]
	}
	return s, ts, repo, v, login("admin"), login("agent")
}
func request(t *testing.T, ts *httptest.Server, cookie *http.Cookie, method, path string, body any, want int) map[string]any {
	t.Helper()
	raw, e := json.Marshal(body)
	if e != nil {
		t.Fatal(e)
	}
	r, e := http.NewRequest(method, ts.URL+path, strings.NewReader(string(raw)))
	if e != nil {
		t.Fatal(e)
	}
	if cookie != nil {
		r.AddCookie(cookie)
	}
	resp, e := http.DefaultClient.Do(r)
	if e != nil {
		t.Fatal(e)
	}
	defer resp.Body.Close()
	if resp.StatusCode != want {
		t.Fatalf("%s %s status %d want %d", method, path, resp.StatusCode, want)
	}
	out := map[string]any{}
	if resp.StatusCode != 204 {
		if e = json.NewDecoder(resp.Body).Decode(&out); e != nil {
			t.Fatal(e)
		}
	}
	return out
}
func wsDial(t *testing.T, ts *httptest.Server, cookie *http.Cookie) *websocket.Conn {
	t.Helper()
	h := http.Header{}
	if cookie != nil {
		h.Set("Cookie", cookie.String())
	}
	c, _, e := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(ts.URL, "http")+"/ws", h)
	if e != nil {
		t.Fatal("WS upgrade failed")
	}
	t.Cleanup(func() { _ = c.Close() })
	return c
}
func wsSend(t *testing.T, c *websocket.Conn, typ, id, channel string, p any) {
	t.Helper()
	if e := c.WriteJSON(terminal.Message(typ, id, channel, p)); e != nil {
		t.Fatal(e)
	}
}
func wsRead(t *testing.T, c *websocket.Conn, predicate func(terminal.Envelope) bool) terminal.Envelope {
	t.Helper()
	_ = c.SetReadDeadline(time.Now().Add(8 * time.Second))
	for {
		var m terminal.Envelope
		if e := c.ReadJSON(&m); e != nil {
			t.Fatal("WS expected event unavailable", e)
		}
		if predicate(m) {
			return m
		}
	}
}
func wsKind(t *testing.T, c *websocket.Conn, kind, channel string) terminal.Envelope {
	return wsRead(t, c, func(m terminal.Envelope) bool { return m.Type == kind && m.ChannelID == channel })
}
func wsState(t *testing.T, c *websocket.Conn, channel, want string) {
	t.Helper()
	wsRead(t, c, func(m terminal.Envelope) bool {
		var p struct {
			State string `json:"state"`
		}
		_ = json.Unmarshal(m.Payload, &p)
		return m.Type == terminal.TypeState && m.ChannelID == channel && p.State == want
	})
}
func TestWSAuthProtocolAndScope(t *testing.T) {
	_, ts, repo, v, admin, agent := apiFixture(t)
	url := "ws" + strings.TrimPrefix(ts.URL, "http") + "/ws"
	for _, h := range []http.Header{nil, {"Authorization": []string{"Bearer " + admin.Value}}} {
		c, resp, e := websocket.DefaultDialer.Dial(url, h)
		if c != nil {
			_ = c.Close()
		}
		if e == nil || resp == nil || resp.StatusCode != 401 {
			t.Fatal("unauthenticated WS upgraded")
		}
		_ = resp.Body.Close()
	}
	_, resp, e := websocket.DefaultDialer.Dial(url, http.Header{"Cookie": []string{admin.String()}, "Origin": []string{"https://attacker.invalid"}})
	if e == nil || resp.StatusCode != 403 {
		t.Fatal("cross-origin WS upgraded")
	}
	_ = resp.Body.Close()
	saved, e := repo.Create(context.Background(), session.Session{Name: "restricted", Host: "localhost", Port: 22, User: "u", AuthType: session.AuthPassword})
	if e != nil {
		t.Fatal(e)
	}
	conn := wsDial(t, ts, admin)
	wsSend(t, conn, terminal.TypePing, "", "tab", map[string]int{"t": 123})
	pong := wsKind(t, conn, terminal.TypePong, "tab")
	if string(pong.Payload) != `{"t":123}` {
		t.Fatal("ping timestamp not echoed")
	}
	wsSend(t, conn, terminal.TypeOpen, "missing", "", map[string]int{"cols": 80, "rows": 24})
	m := wsKind(t, conn, terminal.TypeError, "c1")
	if !strings.Contains(string(m.Payload), `"code":"not_found"`) {
		t.Fatal("bad missing-session error")
	}
	wsState(t, conn, "c1", "disconnected")
	restricted := wsDial(t, ts, agent)
	wsSend(t, restricted, terminal.TypeOpen, saved.ID, "agent-tab", map[string]int{"cols": 80, "rows": 24})
	m = wsKind(t, restricted, terminal.TypeError, "agent-tab")
	if !strings.Contains(string(m.Payload), `"code":"forbidden"`) {
		t.Fatal("agent opened restricted session")
	}
	wsState(t, restricted, "agent-tab", "disconnected")
	request(t, ts, agent, "GET", "/api/sessions/"+saved.ID+"/hostkey", nil, 403)
	request(t, ts, admin, "GET", "/api/sessions/"+saved.ID+"/hostkey", nil, 200)
	request(t, ts, admin, "POST", "/api/sessions/"+saved.ID+"/trust-hostkey", map[string]any{"host": "localhost", "port": 22, "keyType": "ssh-ed25519", "fingerprint": "SHA256:invented"}, 409)
	v.Lock()
	probe := request(t, ts, admin, "POST", "/api/sessions/test", map[string]string{"sessionId": saved.ID}, 200)
	if probe["ok"] != false || probe["error"].(map[string]any)["code"] != "vault_locked" {
		t.Fatal("locked test not refused")
	}
	tooBig := wsDial(t, ts, admin)
	_ = tooBig.WriteMessage(websocket.TextMessage, []byte(strings.Repeat("x", terminal.MaxMessageSize+1)))
	_ = tooBig.SetReadDeadline(time.Now().Add(2 * time.Second))
	if _, _, e = tooBig.ReadMessage(); e == nil {
		t.Fatal("oversized WS message accepted")
	}
}
func TestWSProtocolTarget(t *testing.T) {
	dir := filepath.Join("..", "..", "tests", "protocol-target-ready")
	raw, e := os.ReadFile(filepath.Join(dir, "endpoints.json"))
	if os.IsNotExist(e) {
		t.Skip("protocol target metadata unavailable")
	}
	if e != nil {
		t.Fatal(e)
	}
	var ep struct {
		Host string `json:"host"`
		Port int    `json:"sshPort"`
		User string `json:"username"`
	}
	if e = json.Unmarshal(raw, &ep); e != nil {
		t.Fatal(e)
	}
	probe, e := net.DialTimeout("tcp", net.JoinHostPort(ep.Host, strconv.Itoa(ep.Port)), time.Second)
	if e != nil {
		t.Skip("protocol target not running")
	}
	_ = probe.Close()
	secret, e := os.ReadFile(filepath.Join(dir, "password.txt"))
	if e != nil {
		t.Fatal("runtime target password unavailable")
	}
	password := strings.TrimSpace(string(secret))
	s, ts, repo, _, admin, _ := apiFixture(t)
	saved, e := repo.CreateWithCredential(context.Background(), session.Input{Session: session.Session{Name: "fixture", Host: ep.Host, Port: ep.Port, User: ep.User, AuthType: session.AuthPassword}, Credential: &session.Credential{Password: &password}})
	if e != nil {
		t.Fatal(e)
	}
	conn := wsDial(t, ts, admin)
	wsSend(t, conn, terminal.TypeOpen, saved.ID, "fixture-1", map[string]int{"cols": 120, "rows": 30})
	m := wsKind(t, conn, terminal.TypeError, "fixture-1")
	var hostkey map[string]any
	if e = json.Unmarshal(m.Payload, &hostkey); e != nil {
		t.Fatal(e)
	}
	if hostkey["code"] != "hostkey_unknown" {
		t.Fatal("fresh fixture not refused")
	}
	wsState(t, conn, "fixture-1", "disconnected")
	body := map[string]any{"host": hostkey["host"], "port": hostkey["port"], "keyType": hostkey["keyType"], "fingerprint": hostkey["fingerprint"]}
	request(t, ts, admin, "POST", "/api/sessions/"+saved.ID+"/trust-hostkey", body, 204)
	request(t, ts, admin, "POST", "/api/sessions/"+saved.ID+"/trust-hostkey", body, 409)
	known := request(t, ts, admin, "GET", "/api/sessions/"+saved.ID+"/hostkey", nil, 200)
	if known["known"] != true || known["fingerprint"] != hostkey["fingerprint"] {
		t.Fatal("trusted hostkey not persisted")
	}
	result := request(t, ts, admin, "POST", "/api/sessions/test", map[string]string{"sessionId": saved.ID}, 200)
	if result["ok"] != true {
		t.Fatal("trusted connection test failed")
	}
	wsSend(t, conn, terminal.TypeOpen, saved.ID, "fixture-1", map[string]int{"cols": 120, "rows": 30})
	wsState(t, conn, "fixture-1", "connected")
	wsSend(t, conn, terminal.TypeOpen, saved.ID, "fixture-2", map[string]int{"cols": 80, "rows": 24})
	wsState(t, conn, "fixture-2", "connected")
	wsSend(t, conn, terminal.TypeResize, "", "fixture-1", map[string]int{"cols": 100, "rows": 40})
	wsSend(t, conn, terminal.TypeData, "", "fixture-1", map[string]string{"data": base64.StdEncoding.EncodeToString([]byte("ping\r"))})
	all := ""
	wsRead(t, conn, func(m terminal.Envelope) bool {
		if m.Type == terminal.TypeData && m.ChannelID == "fixture-1" {
			var p struct {
				Data string `json:"data"`
			}
			_ = json.Unmarshal(m.Payload, &p)
			b, _ := base64.StdEncoding.DecodeString(p.Data)
			all += string(b)
		}
		return strings.Contains(all, "TERMDECK-PONG")
	})
	wsSend(t, conn, terminal.TypeData, "", "fixture-1", map[string]string{"data": base64.StdEncoding.EncodeToString([]byte("size\r"))})
	sizeOutput := ""
	wsRead(t, conn, func(m terminal.Envelope) bool {
		if m.Type == terminal.TypeData && m.ChannelID == "fixture-1" {
			var p struct {
				Data string `json:"data"`
			}
			_ = json.Unmarshal(m.Payload, &p)
			b, _ := base64.StdEncoding.DecodeString(p.Data)
			sizeOutput += string(b)
		}
		return strings.Contains(sizeOutput, "SIZE 100x40")
	})
	wsSend(t, conn, terminal.TypeClose, "", "fixture-1", map[string]any{})
	wsState(t, conn, "fixture-1", "disconnected")
	if !s.hub.Status(saved.ID).Connected {
		t.Fatal("closing first channel closed shared transport")
	}
	wsSend(t, conn, terminal.TypeClose, "", "fixture-2", map[string]any{})
	wsState(t, conn, "fixture-2", "disconnected")
	if s.hub.Status(saved.ID).Connected {
		t.Fatal("last close left SSH transport connected")
	}
	if _, e = s.st.DB().Exec(`UPDATE known_hosts SET fingerprint='SHA256:tampered'`); e != nil {
		t.Fatal(e)
	}
	result = request(t, ts, admin, "POST", "/api/sessions/test", map[string]string{"sessionId": saved.ID}, 200)
	if result["ok"] != false || result["error"].(map[string]any)["code"] != "hostkey_changed" {
		t.Fatal("changed key not refused")
	}
	request(t, ts, admin, "POST", "/api/sessions/"+saved.ID+"/trust-hostkey", body, 409)
	request(t, ts, admin, "PUT", "/api/sessions/"+saved.ID+"/hostkey", body, 204)
	result = request(t, ts, admin, "POST", "/api/sessions/test", map[string]string{"sessionId": saved.ID}, 200)
	if result["ok"] != true {
		t.Fatal("explicit replacement failed")
	}
	audit := request(t, ts, admin, "GET", "/api/audit?limit=100", nil, 200)
	encoded, _ := json.Marshal(audit)
	if !strings.Contains(string(encoded), "hostkey.trust") || !strings.Contains(string(encoded), "hostkey.replace") || strings.Contains(string(encoded), password) {
		t.Fatal("hostkey audit missing or contains secret")
	}
	wsSend(t, conn, terminal.TypeOpen, saved.ID, "fixture-reconnect", map[string]int{"cols": 80, "rows": 24})
	wsState(t, conn, "fixture-reconnect", "connected")
	_ = conn.Close()
	deadline := time.Now().Add(2 * time.Second)
	for s.hub.Status(saved.ID).Connected && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if s.hub.Status(saved.ID).Connected {
		t.Fatal("WS disconnect leaked SSH transport")
	}
	t.Log("real WS fixture: unknown refusal, trust, two channels, resize, ping PONG, close/reconnect, changed refusal/explicit replacement, audit and disconnect cleanup PASS")
}
