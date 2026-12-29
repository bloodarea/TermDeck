// Round-six acceptance uses a private protocol target, port 49505 and temporary backend data.
// 注意事项：遵循 AGENTS.md > skills/ > 文件头注释。
// Runtime secrets and cookies stay in memory/private temp files and never enter test output.
package api

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"termdeck/internal/terminal"
	"testing"
	"time"
)

func TestRound6IsolatedCurl(t *testing.T) {
	if os.Getenv("TERMDECK_R6_INTEGRATION") != "1" {
		t.Skip("set TERMDECK_R6_INTEGRATION=1 for private live target acceptance")
	}
	root, e := filepath.Abs("../..")
	if e != nil {
		t.Fatal(e)
	}
	dir := t.TempDir()
	targetDir, e := os.MkdirTemp(filepath.Join(root, "tests"), "r6-backend-")
	if e != nil {
		t.Fatal("private target state unavailable")
	}
	if e = os.Remove(targetDir); e != nil {
		t.Fatal(e)
	}
	defer os.RemoveAll(targetDir)
	python := filepath.Join(root, ".venv", "bin", "python")
	if runtime.GOOS == "windows" {
		python = filepath.Join(root, ".venv", "Scripts", "python.exe")
	}
	if _, e := os.Stat(python); e != nil {
		// 兼容历史位置：靶机虚拟环境曾误放在 node_modules/ 下。
		python = filepath.Join(root, "node_modules", ".termdeck-target-venv", "Scripts", "python.exe")
		if runtime.GOOS != "windows" {
			python = filepath.Join(root, "node_modules", ".termdeck-target-venv", "bin", "python")
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	target := exec.CommandContext(ctx, python, "-B", filepath.Join(root, "internal", "testsupport", "protocol-target", "target.py"), "--state", targetDir, "--ssh-port", "0", "--telnet-port", "0")
	target.Stdout = io.Discard
	target.Stderr = io.Discard
	if e = target.Start(); e != nil {
		t.Fatal("private target launch failed")
	}
	defer func() { cancel(); _ = target.Wait() }()
	var ep struct {
		Host       string
		SSHPort    int
		TelnetPort int
		Username   string
	}
	deadline := time.Now().Add(15 * time.Second)
	for {
		raw, e := os.ReadFile(filepath.Join(targetDir, "endpoints.json"))
		if e == nil && json.Unmarshal(raw, &ep) == nil && ep.SSHPort != 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("private target not ready")
		}
		time.Sleep(30 * time.Millisecond)
	}
	secret, e := os.ReadFile(filepath.Join(targetDir, "password.txt"))
	if e != nil {
		t.Fatal("private credential unavailable")
	}
	password := strings.TrimSpace(string(secret))
	binary := filepath.Join(dir, "termdeck")
	if runtime.GOOS == "windows" {
		binary += ".exe"
	}
	build := exec.Command("go", "build", "-o", binary, "./cmd/termdeck")
	build.Dir = root
	if out, e := build.CombinedOutput(); e != nil {
		t.Fatalf("build failed: %s", out)
	}
	const addr = "127.0.0.1:49505"
	probe, e := net.Listen("tcp", addr)
	if e != nil {
		t.Fatal("isolated port49505 unavailable")
	}
	probe.Close()
	random := make([]byte, 24)
	if _, e = rand.Read(random); e != nil {
		t.Fatal(e)
	}
	adminPassword := hex.EncodeToString(random)
	serverCtx, stopServer := context.WithCancel(context.Background())
	defer stopServer()
	cmd := exec.CommandContext(serverCtx, binary)
	cmd.Dir = root
	cmd.Env = append(os.Environ(), "TERMDECK_LISTEN="+addr, "TERMDECK_DATA_DIR="+filepath.Join(dir, "backend"), "TERMDECK_LOCAL_ROOT="+filepath.Join(dir, "local"), "TERMDECK_ADMIN_PASSWORD="+adminPassword)
	cmd.Stdout = io.Discard
	cmd.Stderr = io.Discard
	if e = cmd.Start(); e != nil {
		t.Fatal("isolated backend failed")
	}
	defer func() { stopServer(); _ = cmd.Wait() }()
	base := "http://" + addr
	deadline = time.Now().Add(15 * time.Second)
	for {
		resp, e := http.Get(base + "/api/health")
		if e == nil {
			resp.Body.Close()
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("isolated backend not ready")
		}
		time.Sleep(30 * time.Millisecond)
	}
	jar := filepath.Join(dir, "cookies")
	curl := func(method, path string, body any, want int) []byte {
		t.Helper()
		args := []string{"--silent", "--show-error", "--max-time", "15", "--request", method, "--cookie", jar, "--cookie-jar", jar, "--write-out", "\n%{http_code}"}
		var input []byte
		if body != nil {
			input, _ = json.Marshal(body)
			args = append(args, "--header", "Content-Type: application/json", "--data-binary", "@-")
		}
		args = append(args, base+path)
		c := exec.Command("curl", args...)
		c.Stdin = bytes.NewReader(input)
		out, e := c.Output()
		if e != nil {
			t.Fatal("curl transport failed")
		}
		i := bytes.LastIndexByte(out, '\n')
		if i < 0 || string(out[i+1:]) != strconv.Itoa(want) {
			t.Fatalf("curl %s %s unexpected status want %d", method, path, want)
		}
		t.Logf("curl %s %s => %d", method, path, want)
		return out[:i]
	}
	curl("GET", "/api/health", nil, 200)
	curl("POST", "/api/auth/login", map[string]string{"username": "admin", "password": adminPassword}, 200)
	ids := []string{}
	for i := 0; i < 2; i++ {
		var got struct{ Session struct{ ID string } }
		raw := curl("POST", "/api/sessions", map[string]any{"name": fmt.Sprintf("batch-%d", i), "host": ep.Host, "port": ep.SSHPort, "user": ep.Username, "authType": "password", "group": "R6", "credential": map[string]string{"password": password}}, 201)
		if json.Unmarshal(raw, &got) != nil {
			t.Fatal("session response invalid")
		}
		ids = append(ids, got.Session.ID)
	}
	raw := curl("POST", "/api/sessions/test", map[string]string{"sessionId": ids[0]}, 200)
	var challenge struct {
		Error       struct{ Code string }
		KeyType     string
		Fingerprint string
	}
	if json.Unmarshal(raw, &challenge) != nil || challenge.Error.Code != "hostkey_unknown" {
		t.Fatal("missing hostkey challenge")
	}
	curl("POST", "/api/sessions/"+ids[0]+"/trust-hostkey", map[string]any{"host": ep.Host, "port": ep.SSHPort, "keyType": challenge.KeyType, "fingerprint": challenge.Fingerprint}, 204)
	// Cookie for websocket is fetched without writing its value to output.
	loginBody, _ := json.Marshal(map[string]string{"username": "admin", "password": adminPassword})
	resp, e := http.Post(base+"/api/auth/login", "application/json", bytes.NewReader(loginBody))
	if e != nil {
		t.Fatal(e)
	}
	resp.Body.Close()
	if len(resp.Cookies()) == 0 {
		t.Fatal("no WS cookie")
	}
	ws := wsDial(t, &httptest.Server{URL: base}, resp.Cookies()[0])
	defer ws.Close()
	for i, id := range ids {
		channel := fmt.Sprintf("r6-%d", i)
		wsSend(t, ws, terminal.TypeOpen, id, channel, map[string]int{"cols": 80, "rows": 24})
		wsState(t, ws, channel, "connected")
	}
	raw = curl("POST", "/api/commands/batch", map[string]any{"sessionIds": ids, "command": "ping", "confirm": true}, 200)
	var batch struct{ Results []struct{ OK bool } }
	if json.Unmarshal(raw, &batch) != nil || len(batch.Results) != 2 || !batch.Results[0].OK || !batch.Results[1].OK {
		t.Fatal("real terminal batch failed")
	}
	observed := map[string]bool{}
	wsRead(t, ws, func(m terminal.Envelope) bool {
		if m.Type == terminal.TypeData {
			var p struct{ Data string }
			json.Unmarshal(m.Payload, &p)
			data, _ := base64.StdEncoding.DecodeString(p.Data)
			if bytes.Contains(data, []byte("TERMDECK-PONG")) {
				observed[m.SessionID] = true
			}
		}
		return len(observed) == 2
	})
	t.Log("batch two active SSH terminals ok=true; both output TERMDECK-PONG")
	payload := bytes.Repeat([]byte("0123456789ABCDEF"), 65536) // exactly 1 MiB
	if len(payload) != 1<<20 {
		t.Fatal("payload size")
	}
	raw = curl("POST", "/api/transfers/upload?resume=init", map[string]any{
		"sessionId": ids[0], "remotePath": "/upload-big.bin", "size": len(payload),
		"clientUploadId": "12345678-1234-4321-8765-123456789012", "fingerprint": strings.Repeat("a", 64),
	}, 200)
	var initialized struct{ UploadID string }
	if json.Unmarshal(raw, &initialized) != nil || initialized.UploadID == "" {
		t.Fatal("resumable upload init missing id")
	}
	args := []string{"--silent", "--show-error", "--max-time", "30", "--cookie", jar, "--header", "Content-Type: application/octet-stream",
		"--data-binary", "@-", "--write-out", "\n%{http_code}", base + "/api/transfers/upload?resume=chunk&uploadId=" + initialized.UploadID + "&offset=0"}
	c := exec.Command("curl", args...)
	c.Stdin = bytes.NewReader(payload)
	uploaded, e := c.Output()
	if e != nil {
		t.Fatal("curl chunk upload failed")
	}
	i := bytes.LastIndexByte(uploaded, '\n')
	if i < 0 || string(uploaded[i+1:]) != "200" {
		t.Fatal("chunk upload HTTP status invalid")
	}
	var finalized struct {
		State  string
		Offset int64
	}
	if json.Unmarshal(uploaded[:i], &finalized) != nil || finalized.State != "done" || finalized.Offset != 1<<20 {
		t.Fatal("chunk upload did not confirm publication")
	}
	t.Log("curl resume=init/chunk => 200; /upload-big.bin 1048576 bytes")
	var task struct{ TransferID string }
	raw = curl("POST", "/api/transfers", map[string]any{"sessionId": ids[0], "direction": "download", "remotePath": "/upload-big.bin", "localPath": "readback.bin"}, 202)
	json.Unmarshal(raw, &task)
	for {
		raw = curl("GET", "/api/transfers/"+task.TransferID, nil, 200)
		var status struct{ State string }
		json.Unmarshal(raw, &status)
		if status.State == "done" {
			break
		}
		if status.State == "failed" {
			t.Fatal("readback failed")
		}
		time.Sleep(30 * time.Millisecond)
	}
	get := exec.Command("curl", "--silent", "--show-error", "--max-time", "10", "--cookie", jar, base+"/api/transfers/"+task.TransferID+"/download")
	readback, e := get.Output()
	if e != nil {
		t.Fatal("readback stream failed")
	}
	expected, actual := sha256.Sum256(payload), sha256.Sum256(readback)
	if len(readback) != len(payload) || expected != actual {
		t.Fatal("readback size/hash mismatch")
	}
	t.Logf("real upload/readback size=%d SHA256=%x MATCH", len(readback), actual)
	curl("GET", "/api/groups", nil, 200)
	curl("POST", "/api/groups/rename", map[string]string{"from": "R6", "to": "R6-renamed"}, 200)
	curl("POST", "/api/groups/delete", map[string]string{"name": "R6-renamed"}, 200)
	backup := curl("GET", "/api/backup", nil, 200)
	if bytes.Contains(backup, []byte(password)) || bytes.Contains(backup, []byte(`"credential"`)) || bytes.Contains(backup, []byte("ciphertext")) {
		t.Fatal("backup sensitive content")
	}
	var restored map[string]any
	json.Unmarshal(backup, &restored)
	restored["mode"] = "merge"
	curl("POST", "/api/backup/restore", restored, 200)
	raw = curl("GET", "/api/sessions/"+ids[0], nil, 200)
	if bytes.Contains(raw, []byte(`"hasPassword":true`)) {
		t.Fatal("restored credentials present")
	}
	t.Log("port49505 private data and private target PASS; 49467/data and existing targets untouched")
}
