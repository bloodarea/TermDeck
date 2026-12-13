// Advanced API tests cover scope, option validation and real target scripts/logs over WebSocket.
// 注意事项：遵循 AGENTS.md > skills/ > 文件头注释。
// Live tests read credentials only from the explicitly selected target state; never print them.
package api

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	xssh "golang.org/x/crypto/ssh"
	"termdeck/internal/session"
	"termdeck/internal/store"
	"termdeck/internal/terminal"
	"termdeck/internal/transcript"
)

func TestForwardAuditActionsDistinguishForwardTypes(t *testing.T) {
	if forwardAuditAction("create", "local") != "portforward.create" || forwardAuditAction("create", "remote") != "portforward.remote.create" || forwardAuditAction("create", "dynamic") != "portforward.dynamic.create" {
		t.Fatal("forward audit actions do not preserve legacy local and distinguish remote/dynamic")
	}
}

func TestAdvancedAPIScopeAndValidation(t *testing.T) {
	s, ts, repo, _, admin, agent := apiFixture(t)
	s.cfg.DBPath = filepath.Join(t.TempDir(), "test.db")
	saved, e := repo.Create(context.Background(), session.Session{Name: "advanced", Host: "127.0.0.1", Port: 22, User: "u", AuthType: session.AuthPassword})
	if e != nil {
		t.Fatal(e)
	}
	request(t, ts, admin, "GET", "/api/sessions/"+saved.ID+"/logs", nil, 200)
	request(t, ts, agent, "GET", "/api/sessions/"+saved.ID+"/logs", nil, 403)
	request(t, ts, admin, "GET", "/api/sessions/"+saved.ID+"/logs/not-a-log", nil, 404)
	request(t, ts, admin, "GET", "/api/sessions/"+saved.ID+"/logs/%2e%2e%2fescape.log", nil, 403)
	largeName := "large-legacy.log"
	largePath := filepath.Join(s.logDir(), saved.ID, largeName)
	if err := os.MkdirAll(filepath.Dir(largePath), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(largePath, []byte(strings.Repeat("x", 5*(1<<20)+1)), 0600); err != nil {
		t.Fatal("failed to create large legacy transcript")
	}
	request(t, ts, admin, "GET", "/api/sessions/"+saved.ID+"/logs/"+largeName, nil, 413)
	request(t, ts, agent, "POST", "/api/portforwards", map[string]any{"sessionId": saved.ID, "type": "local", "listenHost": "127.0.0.1", "targetHost": "127.0.0.1", "targetPort": 23}, 403)
	for _, typ := range []string{"", "unsupported"} {
		request(t, ts, admin, "POST", "/api/portforwards", map[string]any{"sessionId": saved.ID, "type": typ, "listenHost": "127.0.0.1", "targetHost": "127.0.0.1", "targetPort": 23}, 422)
	}
	oldPassword := "tdfx7Km2Q"
	proxySaved, err := repo.CreateWithCredential(context.Background(), session.Input{Session: session.Session{Name: "probe", Host: "127.0.0.1", Port: 22, User: "u", AuthType: session.AuthPassword, Options: map[string]any{"proxy": map[string]any{"type": "http", "host": "127.0.0.1", "port": 1}}}, Credential: &session.Credential{Password: &oldPassword, ProxyPassword: &oldPassword}})
	if err != nil {
		t.Fatal(err)
	}
	probe := request(t, ts, admin, "POST", "/api/sessions/test", map[string]any{"sessionId": proxySaved.ID, "options": map[string]any{"proxy": map[string]any{"type": "http", "host": "127.0.0.1", "port": 1, "password": "new-tdfx7Km2Q"}}}, 200)
	if probe["error"].(map[string]any)["code"] != "proxy_failed" {
		t.Fatal("unsaved secret override was not applied")
	}
	for _, opts := range []map[string]any{{"loginScriptDelayMs": -1}, {"proxy": map[string]any{"type": "ftp", "host": "h", "port": 80}}, {"logTranscript": "true"}} {
		request(t, ts, admin, "POST", "/api/sessions", map[string]any{"name": "invalid", "host": "h", "port": 22, "user": "u", "authType": "password", "options": opts}, 422)
	}
}

func TestTranscriptDownloadMasksLegacyLogAndPreservesMetadata(t *testing.T) {
	s, ts, repo, _, admin, agent := apiFixture(t)
	saved, err := repo.Create(context.Background(), session.Session{Name: "legacy transcript", Host: "127.0.0.1", Port: 22, User: "u", AuthType: session.AuthPassword})
	if err != nil {
		t.Fatal(err)
	}
	token := "ghp_" + strings.Repeat("A", 36)
	name := "legacy-test.log"
	legacyPath := filepath.Join(s.logDir(), saved.ID, name)
	if err := os.MkdirAll(filepath.Dir(legacyPath), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(legacyPath, []byte("legacy output: "+token+"\n"), 0600); err != nil {
		t.Fatal("failed to create legacy transcript")
	}
	stored, err := os.ReadFile(legacyPath)
	if err != nil || !strings.Contains(string(stored), token) {
		t.Fatal("legacy transcript fixture was not retained unchanged")
	}
	deniedReq, err := http.NewRequest("GET", ts.URL+"/api/sessions/"+saved.ID+"/logs/"+name, nil)
	if err != nil {
		t.Fatal("failed to prepare denied transcript request")
	}
	deniedReq.AddCookie(agent)
	deniedResp, err := http.DefaultClient.Do(deniedReq)
	if err != nil {
		t.Fatal("denied transcript request failed")
	}
	_ = deniedResp.Body.Close()
	if deniedResp.StatusCode != http.StatusForbidden {
		t.Fatal("agent transcript access was not denied")
	}
	req, err := http.NewRequest("GET", ts.URL+"/api/sessions/"+saved.ID+"/logs/"+name, nil)
	if err != nil {
		t.Fatal("failed to prepare transcript request")
	}
	req.AddCookie(admin)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal("transcript download request failed")
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatal("transcript download failed")
	}
	if got, want := resp.Header.Get("Content-Disposition"), `attachment; filename="`+name+`"`; got != want {
		t.Fatal("transcript download disposition changed")
	}
	if strings.Contains(string(body), token) || !strings.Contains(string(body), "***") {
		t.Fatal("legacy transcript response was not safely masked")
	}
	stored, err = os.ReadFile(legacyPath)
	if err != nil || !strings.Contains(string(stored), token) {
		t.Fatal("download modified the legacy transcript on disk")
	}
}

func TestAdvancedFactoryWritesMaskedTranscriptForNonSSHProtocol(t *testing.T) {
	s, _, repo, _, _, _ := apiFixture(t)
	saved, err := repo.Create(context.Background(), session.Session{Protocol: "telnet", Name: "telnet transcript", Host: "127.0.0.1", Port: 23, Options: map[string]any{"logTranscript": true}})
	if err != nil {
		t.Fatal(err)
	}
	token := "ghp_" + strings.Repeat("B", 36)
	channel := &batchTestChannel{done: make(chan struct{}), writes: make(chan string, 1)}
	factory := s.advancedFactory(func(_ context.Context, _ string, _, _ int, out io.Writer) (terminal.Channel, error) {
		if _, err := io.WriteString(out, "telnet output: "+token+"\n"); err != nil {
			return nil, err
		}
		return channel, nil
	})
	wrapped, err := factory(context.Background(), saved.ID, 80, 24, io.Discard)
	if err != nil {
		t.Fatal("non-SSH transcript factory failed")
	}
	if err = wrapped.Close(); err != nil {
		t.Fatal("non-SSH transcript close failed")
	}
	entries, err := transcript.ListEntries(s.logDir(), saved.ID)
	if err != nil || len(entries) != 1 {
		t.Fatal("non-SSH transcript was not created")
	}
	data, err := transcript.Read(s.logDir(), saved.ID, entries[0].Name)
	if err != nil || strings.Contains(string(data), token) || !strings.Contains(string(data), "***") {
		t.Fatal("non-SSH transcript was not masked")
	}
}

func TestAdvancedFactoryPreservesExactWhitespaceInVaultSecret(t *testing.T) {
	s, _, repo, _, _, _ := apiFixture(t)
	secret := "  hunter2  "
	saved, err := repo.CreateWithCredential(context.Background(), session.Input{
		Session:    session.Session{Name: "whitespace secret", Host: "127.0.0.1", Port: 22, User: "u", AuthType: session.AuthPassword, Options: map[string]any{"logTranscript": true}},
		Credential: &session.Credential{Password: &secret},
	})
	if err != nil {
		t.Fatal(err)
	}
	channel := &batchTestChannel{done: make(chan struct{}), writes: make(chan string, 1)}
	factory := s.advancedFactory(func(_ context.Context, _ string, _, _ int, out io.Writer) (terminal.Channel, error) {
		if _, err := io.WriteString(out, "saved=["+secret+"] normal=hunter2\n"); err != nil {
			return nil, err
		}
		return channel, nil
	})
	wrapped, err := factory(context.Background(), saved.ID, 80, 24, io.Discard)
	if err != nil {
		t.Fatal("SSH transcript factory failed")
	}
	if err := wrapped.Close(); err != nil {
		t.Fatal("SSH transcript close failed")
	}
	entries, err := transcript.ListEntries(s.logDir(), saved.ID)
	if err != nil || len(entries) != 1 {
		t.Fatal("SSH transcript was not created")
	}
	data, err := transcript.Read(s.logDir(), saved.ID, entries[0].Name)
	if err != nil || string(data) != "saved=[***] normal=hunter2\n" {
		t.Fatal("whitespace-bearing secret was not matched exactly")
	}
}

func TestAdvancedLiveScriptAndLogs(t *testing.T) {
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
	p, e := os.ReadFile(filepath.Join(dir, "password.txt"))
	if e != nil {
		t.Fatal("credential unavailable")
	}
	password := strings.TrimSpace(string(p))
	s, ts, repo, _, admin, _ := apiFixture(t)
	s.cfg.DBPath = filepath.Join(t.TempDir(), "test.db")
	raw, e = os.ReadFile(filepath.Join(dir, "known_hosts"))
	if e != nil {
		t.Fatal(e)
	}
	_, _, pub, _, _, e := xssh.ParseKnownHosts(raw)
	if e != nil {
		t.Fatal(e)
	}
	if e = s.st.SaveKnownHost(context.Background(), store.KnownHost{Host: ep.Host, Port: ep.SSHPort, KeyType: pub.Type(), Fingerprint: xssh.FingerprintSHA256(pub), PublicKey: pub.Marshal()}, false, store.Audit{Action: "integration.trust"}); e != nil {
		t.Fatal(e)
	}
	saved, e := repo.CreateWithCredential(context.Background(), session.Input{Session: session.Session{Name: "script-log", Host: ep.Host, Port: ep.SSHPort, User: ep.Username, AuthType: session.AuthPassword, Options: map[string]any{"loginScript": "ping\necho R5-SCRIPT", "loginScriptDelayMs": 10, "logTranscript": true, "jump": map[string]any{"host": ep.Host, "port": ep.SSHPort, "username": ep.Username}}}, Credential: &session.Credential{Password: &password, JumpPassword: &password}})
	if e != nil {
		t.Fatal(e)
	}
	c := wsDial(t, ts, admin)
	wsSend(t, c, terminal.TypeOpen, saved.ID, "r5-live", map[string]int{"cols": 80, "rows": 24})
	var output strings.Builder
	waitOutput := func(marker string) {
		t.Helper()
		if strings.Contains(output.String(), marker) {
			return
		}
		wsRead(t, c, func(m terminal.Envelope) bool {
			if m.Type == terminal.TypeError {
				t.Fatal("terminal error during advanced live test")
			}
			if m.Type == terminal.TypeData {
				var p struct{ Data string }
				_ = json.Unmarshal(m.Payload, &p)
				bytes, _ := base64.StdEncoding.DecodeString(p.Data)
				output.Write(bytes)
			}
			return strings.Contains(output.String(), marker)
		})
	}
	waitOutput("TERMDECK-PONG")
	waitOutput("R5-SCRIPT")
	t.Log("loginScript ping + echo R5-SCRIPT executed after verified double SSH shell")
	wsSend(t, c, terminal.TypeData, saved.ID, "r5-live", map[string]string{"data": base64.StdEncoding.EncodeToString([]byte("echo " + password + "\r"))})
	waitOutput(password)
	f := request(t, ts, admin, "POST", "/api/portforwards", map[string]any{"sessionId": saved.ID, "type": "local", "listenHost": "127.0.0.1", "listenPort": 0, "targetHost": "127.0.0.1", "targetPort": ep.TelnetPort}, 201)
	addr := net.JoinHostPort("127.0.0.1", strconv.Itoa(int(f["listenPort"].(float64))))
	tcp, e := net.DialTimeout("tcp", addr, time.Second)
	if e != nil {
		t.Fatal(e)
	}
	tcp.Close()
	wsSend(t, c, terminal.TypeClose, saved.ID, "r5-live", map[string]any{})
	wsState(t, c, "r5-live", "disconnected")
	if tcp, e = net.DialTimeout("tcp", addr, time.Second); e == nil {
		tcp.Close()
		t.Fatal("terminal close retained forward listener")
	}
	logs := request(t, ts, admin, "GET", "/api/sessions/"+saved.ID+"/logs", nil, 200)["logs"].([]any)
	if len(logs) != 1 {
		t.Fatalf("logs count=%d", len(logs))
	}
	entry := logs[0].(map[string]any)
	name := entry["name"].(string)
	req, _ := http.NewRequest("GET", ts.URL+"/api/sessions/"+saved.ID+"/logs/"+name, nil)
	req.AddCookie(admin)
	resp, e := http.DefaultClient.Do(req)
	if e != nil {
		t.Fatal(e)
	}
	defer resp.Body.Close()
	data, e := io.ReadAll(resp.Body)
	if e != nil || resp.StatusCode != 200 || !strings.Contains(string(data), "TERMDECK-PONG") || !strings.Contains(string(data), "R5-SCRIPT") || strings.Contains(string(data), password) {
		t.Fatal("transcript missing expected output or leaked credential")
	}
	if !strings.Contains(string(data), "***") {
		t.Fatal("output credential was not redacted")
	}
	t.Logf("GET logs and download PASS (%d bytes); PONG/script markers present, output credential redacted, close released forward", len(data))
	var detail string
	var count int
	if e = s.st.DB().QueryRow(`SELECT COUNT(*),COALESCE(MAX(detail_json),'') FROM audit_log WHERE action='session.login_script' AND target=?`, saved.ID).Scan(&count, &detail); e != nil || count != 1 || strings.Contains(detail, "R5-SCRIPT") {
		t.Fatal("script audit missing or leaked text")
	}
	t.Log("script audit contains metadata only")
}
