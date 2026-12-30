// Cover browser resume checkpoints across lost responses, interruption, tampering and cancellation.
// 注意事项：遵循 AGENTS.md > skills/ > 文件头注释。
package api

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"termdeck/internal/session"
)

func (r uploadTarget) Stat(p string) (os.FileInfo, error) {
	return r.Local.Stat(strings.TrimPrefix(p, "/"))
}
func (r uploadTarget) Open(p string) (io.ReadCloser, error) {
	return r.Local.Open(strings.TrimPrefix(p, "/"))
}
func (r uploadTarget) OpenResume(p string, n int64) (io.WriteCloser, error) {
	return r.Local.OpenResume(strings.TrimPrefix(p, "/"), n)
}

type resumeTestClient struct {
	t      *testing.T
	server *httptest.Server
	cookie *http.Cookie
}

func (c resumeTestClient) call(query string, body any, status int) resumeStatus {
	c.t.Helper()
	var raw []byte
	switch v := body.(type) {
	case []byte:
		raw = v
	case nil:
	default:
		raw, _ = json.Marshal(body)
	}
	req, err := http.NewRequest("POST", c.server.URL+"/api/transfers/upload?resume="+query, bytes.NewReader(raw))
	if err != nil {
		c.t.Fatal(err)
	}
	req.AddCookie(c.cookie)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		c.t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != status {
		c.t.Fatalf("%s: HTTP %d want %d", strings.Split(query, "&")[0], resp.StatusCode, status)
	}
	var result resumeStatus
	if status == 200 {
		if err = json.NewDecoder(resp.Body).Decode(&result); err != nil {
			c.t.Fatal(err)
		}
	}
	return result
}
func (c resumeTestClient) chunk(id string, offset int64, data []byte, status int) resumeStatus {
	c.t.Helper()
	return c.call(fmt.Sprintf("chunk&uploadId=%s&offset=%d", id, offset), data, status)
}
func resumeTestMeta(sessionID, remote string, size int64, i int) map[string]any {
	return map[string]any{"sessionId": sessionID, "remotePath": remote, "size": size, "clientUploadId": fmt.Sprintf("392cd046-c5f0-4c5a-872d-%012d", i), "fingerprint": strings.Repeat("a", 64)}
}
func TestBrowserResumeUpload(t *testing.T) {
	s, ts, repo, _, admin, agent := apiFixture(t)
	target, err := repo.Create(context.Background(), session.Session{Name: "image", Host: "localhost", Port: 22, User: "test", AuthType: session.AuthPassword})
	if err != nil {
		t.Fatal(err)
	}
	if err = s.InitializeFiles(); err != nil {
		t.Fatal(err)
	}
	fs := uploadTarget{s.files.local}
	s.uploads.connect = func(context.Context, string) (resumeFS, error) { return fs, nil }
	c := resumeTestClient{t, ts, admin}
	denied := resumeTestClient{t, ts, agent}
	meta := resumeTestMeta(target.ID, "/image.iso", resumeBlock+3, 1)
	denied.call("init", meta, 403)
	request(t, ts, admin, "PUT", "/api/preferences", map[string]any{"preferences": map[string]any{
		"sftpUploadAuto": false, "sftpUploadKiB": 64, "sftpDownloadAuto": true,
		"sftpDownloadKiB": 2048, "sftpDownloadConnections": 4,
	}}, 200)
	init := c.call("init", meta, 200)
	if jobs := s.uploads.snapshot(); len(jobs) != 1 || jobs[0].window != 64<<10 {
		t.Fatal("manual SFTP window not applied")
	}
	request(t, ts, admin, "PUT", "/api/preferences", map[string]any{"preferences": map[string]any{"sftpUploadAuto": true}}, 200)
	id := init.UploadID
	if id == "" || c.call("init", meta, 200).UploadID != id {
		t.Fatal("init retry not idempotent")
	}
	meta["uploadId"] = id
	denied.call("pause&uploadId="+id, nil, 404)
	meta["remotePath"] = "/other"
	c.call("init", meta, 409)
	meta["remotePath"] = "/image.iso"
	meta["fingerprint"] = strings.Repeat("b", 64)
	c.call("init", meta, 409)
	meta["fingerprint"] = strings.Repeat("a", 64)
	block := bytes.Repeat([]byte{0x4b}, int(resumeBlock))
	c.chunk(id, 0, block[:100], 422)
	first := c.chunk(id, 0, block, 200)
	digest := sha256.Sum256(block)
	want := sha256.Sum256(digest[:])
	if first.Offset != resumeBlock || first.PrefixDigest != hex.EncodeToString(want[:]) {
		t.Fatal("bad checkpoint")
	}
	c.chunk(id, 0, block, 409)
	c.call("pause&uploadId="+id, nil, 200)
	c.chunk(id, resumeBlock, []byte("end"), 409)
	list := request(t, ts, admin, "GET", "/api/transfers/upload?resume=list&sessionId="+target.ID, nil, 200)
	if items := list["uploads"].([]any); len(items) != 1 || items[0].(map[string]any)["state"] != "paused" {
		t.Fatal("paused item missing")
	}
	part := filepath.Join(s.cfg.LocalRoot, s.uploads.snapshot()[0].part)
	if err = os.WriteFile(part, []byte("short"), 0600); err != nil {
		t.Fatal(err)
	}
	c.call("init", meta, 409)
	if err = os.WriteFile(part, make([]byte, resumeBlock), 0600); err != nil {
		t.Fatal(err)
	}
	c.call("init", meta, 409)
	if err = os.WriteFile(part, append(block, '?'), 0600); err != nil {
		t.Fatal(err)
	}
	if resumed := c.call("init", meta, 200); resumed.Offset != resumeBlock || resumed.State != "running" {
		t.Fatal("lost confirmed offset")
	}
	if done := c.chunk(id, resumeBlock, []byte("end"), 200); done.State != "done" || done.Offset != resumeBlock+3 {
		t.Fatal("bad result")
	}
	if c.call("init", meta, 200).State != "done" {
		t.Fatal("lost final response")
	}
	got, err := os.ReadFile(filepath.Join(s.cfg.LocalRoot, "image.iso"))
	if err != nil || !bytes.Equal(got, append(block, "end"...)) {
		t.Fatal("bad staged data")
	}
	c.call("init", resumeTestMeta(target.ID, "/image.iso", 3, 2), 409)
	conflict := c.call("init", resumeTestMeta(target.ID, "/existing", 3, 3), 200)
	existing := filepath.Join(s.cfg.LocalRoot, "existing")
	if err = os.WriteFile(existing, []byte("keep"), 0600); err != nil {
		t.Fatal(err)
	}
	c.chunk(conflict.UploadID, 0, []byte("bad"), 409)
	if got, err := os.ReadFile(existing); err != nil || string(got) != "keep" {
		t.Fatal("overwrote destination")
	}
	c.call("cancel&uploadId="+conflict.UploadID, nil, 200)
	empty := c.call("init", resumeTestMeta(target.ID, "/empty", 0, 4), 200)
	if c.chunk(empty.UploadID, 0, nil, 200).State != "done" {
		t.Fatal("empty upload failed")
	}
	pending := c.call("init", resumeTestMeta(target.ID, "/expire", 1, 5), 200)
	s.expireUploads(time.Now().Add(25*time.Hour), false)
	c.call("pause&uploadId="+pending.UploadID, nil, 404)
	if parts, _ := filepath.Glob(filepath.Join(s.cfg.LocalRoot, "*.part")); len(parts) != 0 {
		t.Fatal("staging leak")
	}
}

func TestBrowserPauseAndCancelAfterSessionEdit(t *testing.T) {
	s, ts, repo, _, admin, _ := apiFixture(t)
	target, err := repo.Create(context.Background(), session.Session{Name: "pause-edit", Host: "localhost", Port: 22, User: "test", AuthType: session.AuthPassword})
	if err != nil {
		t.Fatal(err)
	}
	if err = s.InitializeFiles(); err != nil {
		t.Fatal(err)
	}
	fs := uploadTarget{s.files.local}
	s.uploads.connect = func(context.Context, string) (resumeFS, error) { return fs, nil }
	c := resumeTestClient{t, ts, admin}
	meta := resumeTestMeta(target.ID, "/edit.bin", resumeBlock+1, 41)
	init := c.call("init", meta, 200)
	if init.UploadID == "" {
		t.Fatal("missing upload id")
	}
	target.Name = "pause-edit-renamed"
	if err = repo.Update(context.Background(), target); err != nil {
		t.Fatal(err)
	}
	c.call("pause&uploadId="+init.UploadID, nil, 200)
	list := request(t, ts, admin, "GET", "/api/transfers/upload?resume=list&sessionId="+target.ID, nil, 200)
	if items := list["uploads"].([]any); len(items) != 1 {
		t.Fatal("edited session paused upload disappeared")
	}
	if canceled := c.call("cancel&uploadId="+init.UploadID, nil, 200); canceled.State != "canceled" {
		t.Fatal("cancel after edit failed", canceled)
	}
	if parts, _ := filepath.Glob(filepath.Join(s.cfg.LocalRoot, "*.part")); len(parts) != 0 {
		t.Fatal("edited session staging leaked")
	}
}
