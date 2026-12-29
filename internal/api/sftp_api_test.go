// File API tests cover authorization and real SFTP upload/download/cancel content reconciliation.
// 注意事项：遵循 AGENTS.md > skills/ > 文件头注释。
// Target metadata/secrets are read at runtime; never log credentials or native paths.
package api

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"termdeck/internal/session"
	"termdeck/internal/terminal"
	"termdeck/internal/transfer"
)

func fileRequest(t *testing.T, ts *httptest.Server, c *http.Cookie, method, path string, body any, status int) map[string]any {
	t.Helper()
	if status != 201 {
		return request(t, ts, c, method, path, body, status)
	}
	raw, _ := json.Marshal(body)
	r, _ := http.NewRequest(method, ts.URL+path, strings.NewReader(string(raw)))
	if c != nil {
		r.AddCookie(c)
	}
	resp, e := http.DefaultClient.Do(r)
	if e != nil {
		t.Fatal(e)
	}
	defer resp.Body.Close()
	if resp.StatusCode != status {
		t.Fatalf("file mutation status %d want %d", resp.StatusCode, status)
	}
	return nil
}
func TestLocalFileHTTPAndScope(t *testing.T) {
	s, ts, repo, _, admin, agent := apiFixture(t)
	for _, p := range []string{"/api/local/list", "/api/transfers", "/api/sessions/missing/sftp/list"} {
		request(t, ts, nil, "GET", p, nil, 401)
	}
	fileRequest(t, ts, admin, "POST", "/api/local/mkdir", map[string]any{"path": "dir"}, 201)
	request(t, ts, admin, "PUT", "/api/local/write", map[string]any{"path": "dir/file", "content": "round4 text 世界"}, 204)
	got := request(t, ts, admin, "GET", "/api/local/read?path=dir/file", nil, 200)
	if got["content"] != "round4 text 世界" {
		t.Fatal("text mismatch")
	}
	request(t, ts, admin, "POST", "/api/local/delete", map[string]any{"paths": []string{"dir"}}, 409)
	request(t, ts, admin, "POST", "/api/local/copy", map[string]any{"from": "dir", "to": "copy"}, 409)
	request(t, ts, admin, "POST", "/api/local/copy", map[string]any{"from": "dir", "to": "copy", "recursive": true}, 201)
	request(t, ts, admin, "POST", "/api/local/copy", map[string]any{"from": "dir/file", "to": "copy/file"}, 409)
	request(t, ts, admin, "POST", "/api/local/copy", map[string]any{"from": "dir/file", "to": "copy/file", "overwrite": true}, 201)
	request(t, ts, admin, "POST", "/api/local/rename", map[string]any{"from": "copy/file", "to": "copy/renamed"}, 204)
	request(t, ts, admin, "POST", "/api/local/chmod", map[string]any{"path": "copy/renamed", "mode": "0600"}, 204)
	request(t, ts, admin, "POST", "/api/local/chmod", map[string]any{"path": "copy/renamed", "mode": "9999"}, 422)
	for _, p := range []string{"../escape", "/etc/passwd", "C:/Windows", ".tmp/x"} {
		out := request(t, ts, admin, "GET", "/api/local/read?path="+url.QueryEscape(p), nil, 403)
		b, _ := json.Marshal(out)
		if strings.Contains(string(b), s.cfg.LocalRoot) {
			t.Fatal("native path leaked")
		}
	}
	request(t, ts, admin, "GET", "/api/local/read?path=missing", nil, 404)
	request(t, ts, admin, "PUT", "/api/local/write", map[string]any{"path": "limit.txt", "content": strings.Repeat("x", 1<<20)}, 204)
	request(t, ts, admin, "GET", "/api/local/read?path=limit.txt", nil, 200)
	request(t, ts, admin, "PUT", "/api/local/write", map[string]any{"path": "limit.txt", "content": strings.Repeat("x", 1+(1<<20))}, 422)
	request(t, ts, admin, "POST", "/api/local/delete", map[string]any{"paths": []string{"copy"}, "recursive": true}, 200)
	target, e := repo.Create(context.Background(), session.Session{Name: "restricted", Host: "localhost", Port: 22, User: "u", AuthType: session.AuthPassword})
	if e != nil {
		t.Fatal(e)
	}
	for _, op := range []string{"list", "read", "write", "mkdir", "rename", "chmod", "delete", "copy"} {
		request(t, ts, agent, "GET", "/api/sessions/"+target.ID+"/sftp/"+op, nil, 403)
	}
	request(t, ts, agent, "POST", "/api/transfers", map[string]any{"sessionId": target.ID, "direction": "upload", "localPath": "dir/file", "remotePath": "/x"}, 403)
	request(t, ts, agent, "GET", "/api/transfers?sessionId="+target.ID, nil, 403)
	var count int
	if e = s.st.DB().QueryRow(`SELECT count(*) FROM audit_log WHERE action IN ('local.delete','local.write','local.copy','local.chmod','local.rename')`).Scan(&count); e != nil || count < 8 {
		t.Fatal("dangerous mutations not audited", count, e)
	}
}
func waitHTTPTask(t *testing.T, ts *httptest.Server, c *http.Cookie, id string) map[string]any {
	t.Helper()
	deadline := time.Now().Add(15 * time.Second)
	for {
		got := request(t, ts, c, "GET", "/api/transfers/"+id, nil, 200)
		st := got["state"]
		if st == "done" || st == "failed" || st == "canceled" {
			return got
		}
		if time.Now().After(deadline) {
			t.Fatal("transfer timeout")
		}
		time.Sleep(10 * time.Millisecond)
	}
}
func TestSFTPProtocolTarget(t *testing.T) {
	dir := filepath.Join("..", "..", "tests", "protocol-target-ready")
	raw, e := os.ReadFile(filepath.Join(dir, "endpoints.json"))
	if os.IsNotExist(e) {
		t.Skip("target metadata missing")
	}
	if e != nil {
		t.Fatal("target metadata unreadable")
	}
	var ep struct {
		Host string `json:"host"`
		Port int    `json:"sshPort"`
		User string `json:"username"`
	}
	if json.Unmarshal(raw, &ep) != nil {
		t.Fatal("target metadata invalid")
	}
	raw, e = os.ReadFile(filepath.Join(dir, "password.txt"))
	if e != nil {
		t.Fatal("target secret unavailable")
	}
	password := strings.TrimSpace(string(raw))
	s, ts, repo, _, admin, agent := apiFixture(t)
	saved, e := repo.CreateWithCredential(context.Background(), session.Input{Session: session.Session{Name: "sftp fixture", Host: ep.Host, Port: ep.Port, User: ep.User, AuthType: session.AuthPassword}, Credential: &session.Credential{Password: &password}})
	if e != nil {
		t.Fatal("target session unavailable")
	}
	probe := request(t, ts, admin, "POST", "/api/sessions/test", map[string]any{"sessionId": saved.ID}, 200)
	challenge, ok := probe["error"].(map[string]any)
	if !ok || challenge["code"] != "hostkey_unknown" {
		t.Fatal("expected explicit target trust challenge")
	}
	request(t, ts, admin, "POST", "/api/sessions/"+saved.ID+"/trust-hostkey", map[string]any{"host": ep.Host, "port": ep.Port, "keyType": probe["keyType"], "fingerprint": probe["fingerprint"]}, 204)
	conn := wsDial(t, ts, admin)
	agentConn := wsDial(t, ts, agent)
	wsSend(t, conn, terminal.TypeOpen, saved.ID, "reuse", map[string]int{"cols": 80, "rows": 24})
	wsState(t, conn, "reuse", "connected")
	before, e := s.hub.Connect(context.Background(), saved.ID)
	if e != nil {
		t.Fatal("transport unavailable")
	}
	defer s.hub.Release(saved.ID, before)
	base := "/r4-" + strings.ReplaceAll(time.Now().UTC().Format("150405.000000000"), ".", "")
	route := "/api/sessions/" + saved.ID + "/sftp/"
	fileRequest(t, ts, admin, "POST", route+"mkdir", map[string]any{"path": base}, 201)
	defer request(t, ts, admin, "POST", route+"delete", map[string]any{"paths": []string{base}, "recursive": true}, 200)
	request(t, ts, admin, "GET", route+"list?path=/", nil, 200)
	payload := "R4 target content: upload/download 世界\n"
	request(t, ts, admin, "PUT", "/api/local/write", map[string]any{"path": "upload.txt", "content": payload}, 204)
	up := request(t, ts, admin, "POST", "/api/transfers", map[string]any{"sessionId": saved.ID, "direction": "upload", "localPath": "upload.txt", "remotePath": base + "/upload.txt"}, 202)
	id := up["transferId"].(string)
	if got := waitHTTPTask(t, ts, admin, id); got["state"] != "done" {
		t.Fatal("real upload failed", got["error"])
	}
	event := wsRead(t, conn, func(m terminal.Envelope) bool {
		var task transfer.Task
		_ = json.Unmarshal(m.Payload, &task)
		return m.Type == "transfer.progress" && task.ID == id && task.State == "done"
	})
	if event.SessionID != saved.ID {
		t.Fatal("progress session mismatch")
	}
	got := request(t, ts, admin, "GET", route+"read?path="+url.QueryEscape(base+"/upload.txt"), nil, 200)
	if got["content"] != payload {
		t.Fatal("remote payload mismatch")
	}
	after, e := s.hub.Connect(context.Background(), saved.ID)
	if e != nil {
		t.Fatal(e)
	}
	s.hub.Release(saved.ID, after)
	if before != after {
		t.Fatal("SFTP did not reuse active SSH transport")
	}
	request(t, ts, admin, "POST", route+"chmod", map[string]any{"path": base + "/upload.txt", "mode": "0600"}, 204)
	overwrite := request(t, ts, admin, "POST", "/api/transfers", map[string]any{"sessionId": saved.ID, "direction": "upload", "localPath": "upload.txt", "remotePath": base + "/upload.txt", "overwrite": true}, 202)
	if task := waitHTTPTask(t, ts, admin, overwrite["transferId"].(string)); task["state"] != "done" {
		t.Fatal("atomic remote overwrite failed", task["error"])
	}
	request(t, ts, admin, "POST", route+"rename", map[string]any{"from": base + "/upload.txt", "to": base + "/renamed.txt"}, 204)
	request(t, ts, admin, "POST", route+"copy", map[string]any{"from": base + "/renamed.txt", "to": base + "/copy.txt"}, 201)
	down := request(t, ts, admin, "POST", "/api/transfers", map[string]any{"sessionId": saved.ID, "direction": "download", "localPath": "download.txt", "remotePath": base + "/renamed.txt"}, 202)
	if task := waitHTTPTask(t, ts, admin, down["transferId"].(string)); task["state"] != "done" {
		t.Fatal("real download failed", task["error"])
	}
	if b, e := os.ReadFile(filepath.Join(s.cfg.LocalRoot, "download.txt")); e != nil || string(b) != payload {
		t.Fatal("local downloaded content mismatch")
	}
	t.Logf("content reconciliation: source=remote readback=local download, bytes=%d sha256=%x", len(payload), sha256.Sum256([]byte(payload)))
	wsSend(t, agentConn, terminal.TypePing, "", "scope-check", map[string]int{"t": 1})
	wsRead(t, agentConn, func(m terminal.Envelope) bool {
		if m.Type == "transfer.progress" {
			t.Fatal("restricted progress leaked to agent WS")
		}
		return m.Type == terminal.TypePong
	})
	request(t, ts, agent, "GET", "/api/transfers/"+id, nil, 403)
	request(t, ts, agent, "DELETE", "/api/transfers/"+id, nil, 403)
	for _, action := range []string{"pause", "resume"} {
		request(t, ts, agent, "POST", "/api/transfers/"+id+"/"+action, nil, 403)
		request(t, ts, admin, "POST", "/api/transfers/"+id+"/"+action, nil, 409)
	}
	request(t, ts, admin, "DELETE", "/api/transfers/"+id, nil, 409)
	request(t, ts, admin, "POST", route+"delete", map[string]any{"paths": []string{base}}, 409)
	request(t, ts, admin, "GET", route+"read?path="+url.QueryEscape("/../../escape"), nil, 403)
	request(t, ts, admin, "POST", "/api/transfers", map[string]any{"sessionId": saved.ID, "direction": "download", "localPath": "../escape", "remotePath": base + "/renamed.txt"}, 403)
	// Stream a large sparse local file so cancel occurs after actual remote writes, not merely queued.
	big, e := os.Create(filepath.Join(s.cfg.LocalRoot, "big.bin"))
	if e != nil {
		t.Fatal(e)
	}
	if e = big.Truncate(64 << 20); e != nil {
		t.Fatal(e)
	}
	_ = big.Close()
	cancelJob := request(t, ts, admin, "POST", "/api/transfers", map[string]any{"sessionId": saved.ID, "direction": "upload", "localPath": "big.bin", "remotePath": base + "/cancel.bin"}, 202)
	cancelID := cancelJob["transferId"].(string)
	wsRead(t, conn, func(m terminal.Envelope) bool {
		var task transfer.Task
		_ = json.Unmarshal(m.Payload, &task)
		return m.Type == "transfer.progress" && task.ID == cancelID && task.State == "running" && task.DoneBytes > 0
	})
	if out := request(t, ts, admin, "DELETE", "/api/transfers/"+cancelID, nil, 200); out["state"] != "canceled" {
		t.Fatal("cancel did not settle")
	}
	listing := request(t, ts, admin, "GET", route+"list?path="+url.QueryEscape(base), nil, 200)
	for _, v := range listing["entries"].([]any) {
		name := v.(map[string]any)["name"].(string)
		if strings.Contains(name, ".part") || name == "cancel.bin" {
			t.Fatal("remote canceled transfer residue")
		}
	}
	largeUp := request(t, ts, admin, "POST", "/api/transfers", map[string]any{"sessionId": saved.ID, "direction": "upload", "localPath": "big.bin", "remotePath": base + "/large.bin"}, 202)
	pauseResume := func(transferID string) {
		t.Helper()
		wsRead(t, conn, func(m terminal.Envelope) bool {
			var task transfer.Task
			_ = json.Unmarshal(m.Payload, &task)
			return m.Type == "transfer.progress" && task.ID == transferID && task.State == "running" && task.DoneBytes > 0
		})
		uri := "/api/transfers/" + transferID
		paused := request(t, ts, admin, "POST", uri+"/pause", nil, 200)
		if paused["state"] != "paused" || paused["resumable"] != true || paused["doneBytes"].(float64) <= 0 {
			t.Fatal("expected a nonzero resumable checkpoint")
		}
		resumed := request(t, ts, admin, "POST", uri+"/resume", nil, 200)
		if resumed["state"] != "queued" || resumed["transferId"] != transferID || resumed["doneBytes"] != paused["doneBytes"] {
			t.Fatal("restart did not preserve acknowledged offset")
		}
	}
	pauseResume(largeUp["transferId"].(string))
	if task := waitHTTPTask(t, ts, admin, largeUp["transferId"].(string)); task["state"] != "done" {
		t.Fatal("large source upload failed", task["error"])
	}
	cancelDown := request(t, ts, admin, "POST", "/api/transfers", map[string]any{"sessionId": saved.ID, "direction": "download", "localPath": "cancel-download.bin", "remotePath": base + "/large.bin"}, 202)
	cancelDownID := cancelDown["transferId"].(string)
	pauseResume(cancelDownID)
	wsRead(t, conn, func(m terminal.Envelope) bool {
		var task transfer.Task
		_ = json.Unmarshal(m.Payload, &task)
		return m.Type == "transfer.progress" && task.ID == cancelDownID && task.State == "running" && task.DoneBytes > 0
	})
	request(t, ts, admin, "DELETE", "/api/transfers/"+cancelDownID, nil, 200)
	if _, e = os.Stat(filepath.Join(s.cfg.LocalRoot, "cancel-download.bin")); !os.IsNotExist(e) {
		t.Fatal("canceled download published")
	}
	parts, _ := filepath.Glob(filepath.Join(s.cfg.LocalRoot, ".tmp", "*.part"))
	if len(parts) > 0 {
		t.Fatal("local temp residue")
	}
	t.Log("REAL TARGET PASS: shared SSH; list/mkdir/rename/copy/delete; upload+download byte-exact; running cancel removes part; traversal rejected; authenticated task scope")
}
