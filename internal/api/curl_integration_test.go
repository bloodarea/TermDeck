// Curl integration starts and stops only its own backend with isolated temporary data and local roots.
// 注意事项：遵循 AGENTS.md > skills/ > 文件头注释。
// Credentials go to curl stdin, never arguments/output; the existing acceptance server is untouched.
package api

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestIsolatedCurlBackend(t *testing.T) {
	curl, e := exec.LookPath("curl")
	if e != nil {
		t.Skip("curl unavailable")
	}
	root := t.TempDir()
	binary := filepath.Join(root, "termdeck.exe")
	build := exec.Command("go", "build", "-o", binary, "./cmd/termdeck")
	build.Dir = filepath.Join("..", "..")
	if e = build.Run(); e != nil {
		t.Fatal("isolated backend build failed")
	}
	listener, e := net.Listen("tcp", "127.0.0.1:0")
	if e != nil {
		t.Fatal(e)
	}
	address := listener.Addr().String()
	_ = listener.Close()
	child := exec.Command(binary)
	// 本用例验证的是「未登录必须 401」的接口契约，因此显式关掉便捷模式的启动令牌门禁。
	child.Env = append(os.Environ(), "TERMDECK_LISTEN="+address, "TERMDECK_DATA_DIR="+filepath.Join(root, "state"), "TERMDECK_LOCAL_ROOT="+filepath.Join(root, "local"), "TERMDECK_ADMIN_USER=admin", "TERMDECK_ADMIN_PASSWORD=tdfx7Km2Q", "TERMDECK_LAUNCH_TOKEN=0")
	child.Stdout = io.Discard
	child.Stderr = io.Discard
	if e = child.Start(); e != nil {
		t.Fatal("isolated backend start failed")
	}
	defer func() { _ = child.Process.Kill(); _ = child.Wait() }()
	deadline := time.Now().Add(15 * time.Second)
	for {
		c, err := net.DialTimeout("tcp", address, 100*time.Millisecond)
		if err == nil {
			_ = c.Close()
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("isolated backend not ready")
		}
		time.Sleep(25 * time.Millisecond)
	}
	jar := filepath.Join(root, "cookie.jar")
	call := func(method, path string, body any, want int) map[string]any {
		t.Helper()
		args := []string{"--silent", "--show-error", "--request", method, "--cookie", jar, "--cookie-jar", jar, "--header", "Content-Type: application/json", "--write-out", "\n%{http_code}", "http://" + address + path}
		var input []byte
		if body != nil {
			input, _ = json.Marshal(body)
			args = append(args, "--data-binary", "@-")
		}
		cmd := exec.Command(curl, args...)
		cmd.Stdin = bytes.NewReader(input)
		output, err := cmd.Output()
		if err != nil {
			t.Fatal("curl invocation failed")
		}
		at := bytes.LastIndexByte(output, '\n')
		if at < 0 {
			t.Fatal("curl status missing")
		}
		status, _ := strconv.Atoi(string(output[at+1:]))
		if status != want {
			t.Fatalf("curl %s expected %d got %d", method, want, status)
		}
		out := map[string]any{}
		if len(bytes.TrimSpace(output[:at])) > 0 {
			if json.Unmarshal(output[:at], &out) != nil {
				t.Fatal("curl JSON invalid")
			}
		}
		return out
	}
	call("GET", "/api/local/list", nil, 401)
	call("POST", "/api/auth/login", map[string]any{"username": "admin", "password": "tdfx7Km2Q"}, 200)
	for _, in := range []map[string]any{
		{"name": "curl telnet", "protocol": "telnet", "host": "127.0.0.1", "port": 2323},
		{"name": "curl local", "protocol": "local", "options": map[string]any{"shell": "cmd.exe"}},
		{"name": "curl serial", "protocol": "serial", "options": map[string]any{"serialPort": "COM_TERMDECK_NONEXISTENT", "baud": 115200}},
	} {
		out := call("POST", "/api/sessions", in, 201)
		item := out["session"].(map[string]any)
		if item["protocol"] != in["protocol"] {
			t.Fatal("curl protocol field lost")
		}
		id := item["id"].(string)
		call("PUT", "/api/sessions/"+id, in, 200)
		probe := call("POST", "/api/sessions/test", map[string]any{"sessionId": id}, 200)
		if in["protocol"] == "serial" && (probe["ok"] != false || probe["error"].(map[string]any)["code"] != "serial_unavailable") {
			t.Fatal("curl missing serial device probe fabricated success")
		}
		call("GET", "/api/sessions/"+id+"/metrics", nil, 422)
		call("GET", "/api/sessions/"+id+"/sftp/list", nil, 422)
		call("DELETE", "/api/sessions/"+id, nil, 204)
	}
	call("POST", "/api/sessions", map[string]any{"name": "invalid serial", "protocol": "serial", "options": map[string]any{"serialPort": "COM3", "baud": 123}}, 422)
	t.Log("CURL protocol PASS: isolated random port + temporary state; telnet/local/serial create/update/delete and nonSSH metrics/SFTP 422; invalid baud 422")
	call("POST", "/api/local/mkdir", map[string]any{"path": "curl"}, 201)
	call("PUT", "/api/local/write", map[string]any{"path": "curl/source", "content": "curl content roundtrip"}, 204)
	if out := call("GET", "/api/local/read?path=curl/source", nil, 200); out["content"] != "curl content roundtrip" {
		t.Fatal("curl local content mismatch")
	}
	call("GET", "/api/local/list?path=..", nil, 403)
	raw, err := os.ReadFile(filepath.Join("..", "..", "tests", "protocol-target-ready", "endpoints.json"))
	if err != nil {
		t.Fatal("target metadata unavailable")
	}
	var ep struct {
		Host string `json:"host"`
		Port int    `json:"sshPort"`
		User string `json:"username"`
	}
	if json.Unmarshal(raw, &ep) != nil {
		t.Fatal("target metadata invalid")
	}
	raw, err = os.ReadFile(filepath.Join("..", "..", "tests", "protocol-target-ready", "password.txt"))
	if err != nil {
		t.Fatal("target secret unavailable")
	}
	created := call("POST", "/api/sessions", map[string]any{"name": "curl fixture", "host": ep.Host, "port": ep.Port, "user": ep.User, "authType": "password", "credential": map[string]any{"password": strings.TrimSpace(string(raw))}}, 201)
	id := created["session"].(map[string]any)["id"].(string)
	probe := call("POST", "/api/sessions/test", map[string]any{"sessionId": id}, 200)
	call("POST", "/api/sessions/"+id+"/trust-hostkey", map[string]any{"host": ep.Host, "port": ep.Port, "keyType": probe["keyType"], "fingerprint": probe["fingerprint"]}, 204)
	base := fmt.Sprintf("/curl-r4-%d", time.Now().UnixNano())
	route := "/api/sessions/" + id + "/sftp/"
	call("POST", route+"mkdir", map[string]any{"path": base}, 201)
	defer call("POST", route+"delete", map[string]any{"paths": []string{base}, "recursive": true}, 200)
	call("GET", route+"list?path=/", nil, 200)
	await := func(id string) {
		t.Helper()
		deadline := time.Now().Add(10 * time.Second)
		for {
			out := call("GET", "/api/transfers/"+id, nil, 200)
			if out["state"] == "done" {
				return
			}
			if out["state"] == "failed" || time.Now().After(deadline) {
				t.Fatal("curl transfer failed")
			}
			time.Sleep(10 * time.Millisecond)
		}
	}
	up := call("POST", "/api/transfers", map[string]any{"sessionId": id, "direction": "upload", "localPath": "curl/source", "remotePath": base + "/file"}, 202)
	await(up["transferId"].(string))
	if out := call("GET", route+"read?path="+base+"/file", nil, 200); out["content"] != "curl content roundtrip" {
		t.Fatal("curl remote content mismatch")
	}
	down := call("POST", "/api/transfers", map[string]any{"sessionId": id, "direction": "download", "localPath": "curl/download", "remotePath": base + "/file"}, 202)
	await(down["transferId"].(string))
	if b, e := os.ReadFile(filepath.Join(root, "local", "curl", "download")); e != nil || string(b) != "curl content roundtrip" {
		t.Fatal("curl downloaded bytes mismatch")
	}
	call("POST", "/api/local/delete", map[string]any{"paths": []string{"curl"}, "recursive": true}, 200)
	t.Log("CURL PASS: isolated child/temporary data; auth 401; local root traversal 403; live SFTP list/mkdir/upload/read/download/delete byte-exact; child terminated by test cleanup")
}
