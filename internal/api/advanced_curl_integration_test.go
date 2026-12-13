// Isolated curl acceptance launches a separate backend binary and runtime data directory.
// 注意事项：遵循 AGENTS.md > skills/ > 文件头注释。
// No request body, cookie value or target secret is emitted in acceptance output.
package api

import (
	"context"
	"crypto/rand"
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
	"testing"
	"time"

	"termdeck/internal/terminal"
)

func TestAdvancedIsolatedCurl(t *testing.T) {
	target := os.Getenv("TERMDECK_R5_TARGET")
	if target == "" {
		t.Skip("TERMDECK_R5_TARGET not selected")
	}
	var ep struct {
		Host     string
		SSHPort  int
		Username string
	}
	raw, e := os.ReadFile(filepath.Join(target, "endpoints.json"))
	if e != nil {
		t.Fatal(e)
	}
	if e = json.Unmarshal(raw, &ep); e != nil {
		t.Fatal(e)
	}
	p, e := os.ReadFile(filepath.Join(target, "password.txt"))
	if e != nil {
		t.Fatal("credential unavailable")
	}
	password := strings.TrimSpace(string(p))
	dir := t.TempDir()
	binary := filepath.Join(dir, "termdeck")
	if runtime.GOOS == "windows" {
		binary += ".exe"
	}
	root, e := filepath.Abs("../..")
	if e != nil {
		t.Fatal(e)
	}
	build := exec.Command("go", "build", "-o", binary, "./cmd/termdeck")
	build.Dir = root
	if out, e := build.CombinedOutput(); e != nil {
		t.Fatalf("isolated build failed: %s", out)
	}
	const addr = "127.0.0.1:49504"
	probe, e := net.Listen("tcp", addr)
	if e != nil {
		t.Fatal("isolated port49504 unavailable")
	}
	_ = probe.Close()
	adminBytes := make([]byte, 24)
	if _, e = rand.Read(adminBytes); e != nil {
		t.Fatal(e)
	}
	adminPassword := hex.EncodeToString(adminBytes)
	ctx, cancel := context.WithCancel(context.Background())
	cmd := exec.CommandContext(ctx, binary)
	cmd.Dir = root
	cmd.Env = append(os.Environ(), "TERMDECK_LISTEN="+addr, "TERMDECK_DATA_DIR="+dir, "TERMDECK_LOCAL_ROOT="+filepath.Join(dir, "local"), "TERMDECK_ADMIN_PASSWORD="+adminPassword)
	cmd.Stdout = io.Discard
	cmd.Stderr = io.Discard
	if e = cmd.Start(); e != nil {
		cancel()
		t.Fatal(e)
	}
	defer func() { cancel(); _ = cmd.Wait() }()
	base := "http://" + addr
	deadline := time.Now().Add(10 * time.Second)
	ready := false
	for time.Now().Before(deadline) {
		resp, e := http.Get(base + "/api/health")
		if e == nil {
			resp.Body.Close()
			ready = true
			break
		}
		time.Sleep(30 * time.Millisecond)
	}
	if !ready {
		t.Fatal("isolated server not ready")
	}
	cookieJar := filepath.Join(dir, "curl-cookies.txt")
	curl := func(method, path string, body any, want int) []byte {
		t.Helper()
		requestCtx, stop := context.WithTimeout(context.Background(), 10*time.Second)
		defer stop()
		args := []string{"--silent", "--show-error", "--max-time", "8", "--request", method, "--cookie", cookieJar, "--cookie-jar", cookieJar, "--write-out", "\n%{http_code}"}
		var input []byte
		if body != nil {
			input, _ = json.Marshal(body)
			args = append(args, "--header", "Content-Type: application/json", "--data-binary", "@-")
		}
		args = append(args, base+path)
		c := exec.CommandContext(requestCtx, "curl", args...)
		c.Stdin = strings.NewReader(string(input))
		out, e := c.Output()
		if e != nil {
			t.Fatal("curl transport failed")
		}
		i := strings.LastIndexByte(string(out), '\n')
		if i < 0 || string(out[i+1:]) != strconv.Itoa(want) {
			t.Fatalf("curl %s %s status mismatch (want%d)", method, path, want)
		}
		t.Logf("curl %s %s => %d", method, path, want)
		return out[:i]
	}
	curl("GET", "/api/health", nil, 200)
	login := curl("POST", "/api/auth/login", map[string]string{"username": "admin", "password": adminPassword}, 200)
	if strings.Contains(string(login), adminPassword) {
		t.Fatal("login leaked credential")
	}
	body := map[string]any{"name": "isolated-r5", "host": ep.Host, "port": ep.SSHPort, "user": ep.Username, "authType": "password", "credential": map[string]string{"password": password}, "options": map[string]any{"jump": map[string]any{"host": ep.Host, "port": ep.SSHPort, "username": ep.Username, "password": password}, "loginScript": "ping", "loginScriptDelayMs": 10, "logTranscript": true}}
	var created struct{ Session struct{ ID string } }
	raw = curl("POST", "/api/sessions", body, 201)
	if strings.Contains(string(raw), password) {
		t.Fatal("DTO leaked target credential")
	}
	if e = json.Unmarshal(raw, &created); e != nil {
		t.Fatal(e)
	}
	id := created.Session.ID
	raw = curl("POST", "/api/sessions/test", map[string]string{"sessionId": id}, 200)
	var challenge struct {
		Error struct {
			Code, Host, KeyType, Fingerprint string
			Port                             int
		}
	}
	if e = json.Unmarshal(raw, &challenge); e != nil || challenge.Error.Code != "hostkey_unknown" {
		t.Fatal("missing explicit host-key challenge")
	}
	k := challenge.Error
	curl("POST", "/api/sessions/"+id+"/trust-hostkey", map[string]any{"host": k.Host, "port": k.Port, "keyType": k.KeyType, "fingerprint": k.Fingerprint}, 204)
	raw = curl("POST", "/api/sessions/test", map[string]string{"sessionId": id}, 200)
	var result struct{ OK bool }
	_ = json.Unmarshal(raw, &result)
	if !result.OK {
		t.Fatal("double SSH probe failed")
	}
	raw = curl("POST", "/api/portforwards", map[string]any{"sessionId": id, "type": "local", "listenHost": "127.0.0.1", "listenPort": 0, "targetHost": "127.0.0.1", "targetPort": 2323}, 201)
	var f struct {
		ID         string
		ListenPort int
	}
	if e = json.Unmarshal(raw, &f); e != nil || f.ListenPort == 0 {
		t.Fatal("forward response invalid")
	}
	tcp, e := net.DialTimeout("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(f.ListenPort)), time.Second)
	if e != nil {
		t.Fatal(e)
	}
	_ = tcp.SetDeadline(time.Now().Add(5 * time.Second))
	_, _ = io.WriteString(tcp, "ping\r\n")
	var text strings.Builder
	buf := make([]byte, 4096)
	for !strings.Contains(text.String(), "TERMDECK-PONG") {
		n, e := tcp.Read(buf)
		text.Write(buf[:n])
		if e != nil {
			t.Fatal("curl-created forward did not reach Telnet2323")
		}
	}
	tcp.Close()
	t.Log("curl-created local forward -> double SSH -> Telnet2323 ping => TERMDECK-PONG")
	curl("GET", "/api/portforwards?sessionId="+id, nil, 200)
	curl("DELETE", "/api/portforwards/"+f.ID, nil, 204)
	// Obtain a WS cookie independently without ever exposing its value.
	response, e := http.Post(base+"/api/auth/login", "application/json", strings.NewReader(fmt.Sprintf(`{"username":"admin","password":%q}`, adminPassword)))
	if e != nil {
		t.Fatal(e)
	}
	response.Body.Close()
	if len(response.Cookies()) == 0 {
		t.Fatal("WS login cookie absent")
	}
	ws := wsDial(t, &httptest.Server{URL: base}, response.Cookies()[0])
	wsSend(t, ws, terminal.TypeOpen, id, "curl-live", map[string]int{"cols": 80, "rows": 24})
	var shellOutput strings.Builder
	wsRead(t, ws, func(m terminal.Envelope) bool {
		if m.Type == terminal.TypeError {
			t.Fatal("isolated WS failed")
		}
		if m.Type == terminal.TypeData {
			var data struct{ Data string }
			_ = json.Unmarshal(m.Payload, &data)
			decoded, _ := base64.StdEncoding.DecodeString(data.Data)
			shellOutput.Write(decoded)
		}
		return strings.Contains(shellOutput.String(), "TERMDECK-PONG")
	})
	wsSend(t, ws, terminal.TypeClose, id, "curl-live", nil)
	wsState(t, ws, "curl-live", "disconnected")
	_ = ws.Close()
	raw = curl("GET", "/api/sessions/"+id+"/logs", nil, 200)
	var logs struct{ Logs []struct{ Name string } }
	if e = json.Unmarshal(raw, &logs); e != nil || len(logs.Logs) == 0 {
		t.Fatal("isolated transcript absent")
	}
	raw = curl("GET", "/api/sessions/"+id+"/logs/"+logs.Logs[0].Name, nil, 200)
	if !strings.Contains(string(raw), "TERMDECK-PONG") || strings.Contains(string(raw), password) {
		t.Fatal("isolated transcript output invalid")
	}
	curl("POST", "/api/portforwards", map[string]any{"sessionId": id, "type": "remote"}, 422)
	t.Log("independent port49504 and temporary data directory PASS; production49467/data untouched")
}
