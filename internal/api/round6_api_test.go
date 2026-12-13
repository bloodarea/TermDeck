// Round-six HTTP tests cover configuration safety, transaction rollback and batch preflight.
// 注意事项：遵循 AGENTS.md > skills/ > 文件头注释。
// Test credentials are synthetic; failures never print bodies containing real secrets.
package api

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"termdeck/internal/auth"
	"termdeck/internal/session"
	"termdeck/internal/terminal"
	"testing"
)

func TestRound6GroupsBackupImport(t *testing.T) {
	s, ts, repo, _, admin, agent := apiFixture(t)
	out := request(t, ts, admin, "GET", "/api/groups", nil, 200)
	if len(out["groups"].([]any)) != 1 {
		t.Fatal("default group missing")
	}
	password := "tdfx7Km2Q"
	saved, e := repo.CreateWithCredential(context.Background(), session.Input{Session: session.Session{Name: "backup", Host: "h", Port: 22, User: "u", AuthType: session.AuthPassword, Group: "A"}, Credential: &session.Credential{Password: &password}})
	if e != nil {
		t.Fatal(e)
	}
	request(t, ts, admin, "POST", "/api/groups/rename", map[string]any{"from": "A", "to": "B"}, 200)
	for _, name := range []string{"", strings.Repeat("x", 129), "默认"} {
		status := 422
		if name == "默认" {
			status = 409
		}
		request(t, ts, admin, "POST", "/api/groups/rename", map[string]any{"from": "B", "to": name}, status)
	}
	request(t, ts, agent, "POST", "/api/groups/delete", map[string]any{"name": "B"}, 403)
	request(t, ts, admin, "POST", "/api/groups/delete", map[string]any{"name": "B"}, 200)
	got, _ := repo.Get(context.Background(), saved.ID)
	if got.Group != "默认" {
		t.Fatal("default move failed")
	}
	request(t, ts, admin, "POST", "/api/quick-commands", map[string]any{"name": "quick", "command": "echo safe"}, 201)
	request(t, ts, admin, "PUT", "/api/preferences", map[string]any{"preferences": map[string]any{"theme": "dark"}}, 200)
	backup := request(t, ts, admin, "GET", "/api/backup", nil, 200)
	raw, _ := json.Marshal(backup)
	for _, key := range []string{`"credential"`, `"credentialRef"`, `"ciphertext"`, `vault://`, password} {
		if bytes.Contains(raw, []byte(key)) {
			t.Fatal("backup exposes credential")
		}
	}
	if len(backup["quickCommands"].([]any)) != 1 || backup["preferences"].(map[string]any)["theme"] != "dark" {
		t.Fatal("incomplete backup")
	}
	backup["mode"] = "replace"
	request(t, ts, admin, "POST", "/api/backup/restore", backup, 422)
	backup["mode"] = "merge"
	for i := 0; i < 2; i++ {
		request(t, ts, admin, "POST", "/api/backup/restore", backup, 200)
	}
	got, _ = repo.Get(context.Background(), saved.ID)
	if got.HasPassword || got.CredentialRef != "" {
		t.Fatal("restore retained credential")
	}
	var count int
	s.st.DB().QueryRow(`SELECT count(*) FROM sessions`).Scan(&count)
	if count != 1 {
		t.Fatal("merge duplicate")
	}
	s.st.DB().QueryRow(`SELECT count(*) FROM vault_items`).Scan(&count)
	if count != 0 {
		t.Fatal("restore retained encrypted credential")
	}
	backup["mode"] = "replace"
	backup["confirm"] = true
	backup["preferences"] = map[string]any{"lockPassword": "tdfx7Km2Q"}
	request(t, ts, admin, "POST", "/api/backup/restore", backup, 422)
	s.st.DB().QueryRow(`SELECT count(*) FROM sessions`).Scan(&count)
	if count != 1 {
		t.Fatal("invalid replace modified database")
	}
	backup["preferences"] = map[string]any{"theme": "light"}
	request(t, ts, admin, "POST", "/api/backup/restore", backup, 200)
	request(t, ts, agent, "GET", "/api/backup", nil, 403)
	request(t, ts, agent, "POST", "/api/backup/restore", backup, 403)
	imported := request(t, ts, admin, "POST", "/api/sessions/import", map[string]any{"connections": []any{map[string]any{"name": "AE", "host": "h", "port": "22", "user": "u", "protocol": "ssh", "unknown": "ignored"}, map[string]any{"name": "invalid"}, map[string]any{"host": "h", "password": "tdfx7Km2Q"}}}, 200)
	if imported["created"] != float64(1) || len(imported["skipped"].([]any)) != 2 {
		t.Fatal("tolerant import failed")
	}
	req, _ := http.NewRequest("POST", ts.URL+"/api/sessions/import", strings.NewReader(strings.Repeat(" ", (2<<20)+1)))
	req.AddCookie(admin)
	resp, e := http.DefaultClient.Do(req)
	if e != nil {
		t.Fatal(e)
	}
	io.Copy(io.Discard, resp.Body)
	resp.Body.Close()
	if resp.StatusCode != 413 {
		t.Fatal("import limit not enforced")
	}
	s.st.DB().QueryRow(`SELECT count(*) FROM audit_log WHERE action IN ('group.rename','group.delete','backup.export','backup.restore','session.import')`).Scan(&count)
	if count < 7 {
		t.Fatal("missing round6 audit")
	}
}

type batchTestChannel struct {
	done   chan struct{}
	writes chan string
}

func (c *batchTestChannel) Write(p []byte) (int, error) { c.writes <- string(p); return len(p), nil }
func (c *batchTestChannel) Close() error {
	select {
	case <-c.done:
	default:
		close(c.done)
	}
	return nil
}
func (c *batchTestChannel) Wait() error           { <-c.done; return nil }
func (c *batchTestChannel) Resize(int, int) error { return nil }
func TestRound6Batch(t *testing.T) {
	s, ts, repo, _, admin, agent := apiFixture(t)
	create := func(name string, allowed bool) string {
		got, e := repo.Create(context.Background(), session.Session{Name: name, Host: "h", Port: 22, User: "u", AuthType: session.AuthPassword, AgentAllowed: allowed})
		if e != nil {
			t.Fatal(e)
		}
		return got.ID
	}
	one, two, closed := create("one", true), create("two", true), create("closed", false)
	c := &batchTestChannel{done: make(chan struct{}), writes: make(chan string, 10)}
	connected := make(chan struct{}, 2)
	m := terminal.NewManagerWithFactory(context.Background(), func(context.Context, string, int, int, io.Writer) (terminal.Channel, error) { return c, nil }, func(e terminal.Envelope) {
		if e.Type == terminal.TypeState && strings.Contains(string(e.Payload), `"connected"`) {
			connected <- struct{}{}
		}
	})
	defer m.CloseAll()
	m.Open(one, "one", 80, 24)
	<-connected
	m.Open(two, "two", 80, 24)
	<-connected
	p, e := s.auth.Validate(auth.Token(admin.Value))
	if e != nil {
		t.Fatal(e)
	}
	s.termMu.Lock()
	s.terminals = map[string][]*terminal.Manager{p.ID: {m}}
	s.termMu.Unlock()
	body := map[string]any{"sessionIds": []string{one, two}, "command": "echo round6"}
	request(t, ts, admin, "POST", "/api/commands/batch", body, 422)
	body["confirm"] = true
	out := request(t, ts, admin, "POST", "/api/commands/batch", body, 200)
	for _, v := range out["results"].([]any) {
		if v.(map[string]any)["ok"] != true {
			t.Fatal("active terminal failed")
		}
	}
	for i := 0; i < 2; i++ {
		if <-c.writes != "echo round6\r" {
			t.Fatal("batch missing carriage return")
		}
	}
	body["sessionIds"] = []string{one, closed}
	out = request(t, ts, admin, "POST", "/api/commands/batch", body, 200)
	results := out["results"].([]any)
	if results[0].(map[string]any)["ok"] != true || results[1].(map[string]any)["error"] != "no_active_terminal" {
		t.Fatal("partial result incorrect")
	}
	<-c.writes
	request(t, ts, agent, "POST", "/api/commands/batch", body, 403)
	select {
	case <-c.writes:
		t.Fatal("forbidden batch partially wrote")
	default:
	}
	body["command"] = strings.Repeat("x", 4097)
	request(t, ts, admin, "POST", "/api/commands/batch", body, 422)
	var detail string
	if e = s.st.DB().QueryRow(`SELECT detail_json FROM audit_log WHERE action='command.batch' LIMIT 1`).Scan(&detail); e != nil || strings.Contains(detail, "echo") {
		t.Fatal("batch audit invalid")
	}
}
