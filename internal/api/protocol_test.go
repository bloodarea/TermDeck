// Protocol API/WS tests use isolated data and exercise actual channel state and output.
// 注意事项：遵循 AGENTS.md > skills/ > 文件头注释。
// The live target check is opt-in; TERMDECK_PROTOCOL_INTEGRATION=1 requires TCP 2323, never skips a failed target.
package api

import (
	"encoding/base64"
	"encoding/json"
	"net"
	"os"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"termdeck/internal/terminal"
)

func TestProtocolAPI(t *testing.T) {
	_, ts, _, _, admin, agent := apiFixture(t)
	for _, in := range []map[string]any{{"name": "telnet", "protocol": "telnet", "host": "127.0.0.1", "port": 2323}, {"name": "local", "protocol": "local", "options": map[string]any{"shell": "cmd.exe"}}, {"name": "serial", "protocol": "serial", "options": map[string]any{"serialPort": "COM_TERMDECK_NONEXISTENT", "baud": 115200}}} {
		out := request(t, ts, admin, "POST", "/api/sessions", in, 201)
		s := out["session"].(map[string]any)
		id := s["id"].(string)
		if s["protocol"] != in["protocol"] {
			t.Fatal("protocol lost")
		}
		request(t, ts, admin, "PUT", "/api/sessions/"+id, in, 200)
		for _, suffix := range []string{"/metrics", "/sftp/list", "/hostkey"} {
			request(t, ts, admin, "GET", "/api/sessions/"+id+suffix, nil, 422)
		}
		request(t, ts, admin, "POST", "/api/transfers", map[string]any{"sessionId": id, "direction": "upload", "localPath": "x", "remotePath": "x"}, 422)
		probe := request(t, ts, admin, "POST", "/api/sessions/test", map[string]any{"sessionId": id}, 200)
		if in["protocol"] == "serial" {
			if probe["ok"] != false || probe["error"].(map[string]any)["code"] != "serial_unavailable" {
				t.Fatal("missing serial probe fabricated success")
			}
		}
		request(t, ts, agent, "GET", "/api/sessions/"+id+"/metrics", nil, 403)
		if in["protocol"] == "serial" {
			c := wsDial(t, ts, admin)
			wsSend(t, c, terminal.TypeOpen, id, "serial", map[string]int{"cols": 80, "rows": 24})
			m := wsKind(t, c, terminal.TypeError, "serial")
			if !strings.Contains(string(m.Payload), "unavailable") {
				t.Fatalf("missing device not readable: %s", m.Payload)
			}
			wsState(t, c, "serial", "disconnected")
			_ = c.Close()
		}
	}
	for _, in := range []map[string]any{{"name": "bad", "protocol": "telnet", "host": "h"}, {"name": "bad", "protocol": "serial", "options": map[string]any{"serialPort": "COM3", "baud": 123}}, {"name": "bad", "protocol": "local", "credential": map[string]any{"password": "tdfx7Km2Q"}}} {
		request(t, ts, admin, "POST", "/api/sessions", in, 422)
	}
}
func exerciseWS(t *testing.T, c *websocket.Conn, id, channel, input string, markers ...string) {
	t.Helper()
	wsSend(t, c, terminal.TypeOpen, id, channel, map[string]int{"cols": 80, "rows": 24})
	_ = c.SetReadDeadline(time.Now().Add(12 * time.Second))
	var output strings.Builder
	connected := false
	for {
		var m terminal.Envelope
		if e := c.ReadJSON(&m); e != nil {
			t.Fatal("protocol output/state timeout", e)
		}
		if m.ChannelID != channel {
			continue
		}
		switch m.Type {
		case terminal.TypeError:
			t.Fatalf("channel open failed: %s", m.Payload)
		case terminal.TypeState:
			var p struct {
				State string `json:"state"`
			}
			_ = json.Unmarshal(m.Payload, &p)
			if p.State == "connected" && !connected {
				connected = true
				wsSend(t, c, terminal.TypeResize, id, channel, map[string]int{"cols": 100, "rows": 30})
				wsSend(t, c, terminal.TypeData, id, channel, map[string]string{"data": base64.StdEncoding.EncodeToString([]byte(input))})
			}
		case terminal.TypeData:
			var p struct {
				Data string `json:"data"`
			}
			_ = json.Unmarshal(m.Payload, &p)
			b, e := base64.StdEncoding.DecodeString(p.Data)
			if e != nil {
				t.Fatal(e)
			}
			output.Write(b)
		}
		good := connected
		for _, marker := range markers {
			good = good && strings.Contains(output.String(), marker)
		}
		if good {
			break
		}
	}
	wsSend(t, c, terminal.TypeClose, id, channel, struct{}{})
	wsState(t, c, channel, "disconnected")
	t.Logf("WS %s PASS connected/data/resize/close/disconnected markers=%v", channel, markers)
}
func TestLiveProtocolTarget(t *testing.T) {
	if os.Getenv("TERMDECK_PROTOCOL_INTEGRATION") != "1" {
		t.Skip("set TERMDECK_PROTOCOL_INTEGRATION=1 to require the real 2323 target")
	}
	_, ts, _, _, admin, _ := apiFixture(t)
	out := request(t, ts, admin, "POST", "/api/sessions", map[string]any{"name": "live telnet", "protocol": "telnet", "host": "127.0.0.1", "port": 2323}, 201)
	id := out["session"].(map[string]any)["id"].(string)
	probe := request(t, ts, admin, "POST", "/api/sessions/test", map[string]any{"protocol": "telnet", "host": "127.0.0.1", "port": 2323}, 200)
	if probe["ok"] != true || probe["fingerprint"] != nil {
		t.Fatal("real Telnet probe failed", probe)
	}
	c := wsDial(t, ts, admin)
	exerciseWS(t, c, id, "telnet", "ping\r\n", "TERMDECK-TELNET ready", "TERMDECK-PONG")
	if runtime.GOOS == "windows" {
		out = request(t, ts, admin, "POST", "/api/sessions", map[string]any{"name": "live local", "protocol": "local", "options": map[string]any{"shell": "cmd.exe"}}, 201)
		id = out["session"].(map[string]any)["id"].(string)
		probe = request(t, ts, admin, "POST", "/api/sessions/test", map[string]any{"sessionId": id}, 200)
		if probe["ok"] != true {
			t.Fatal("local executable/ConPTY check failed", probe)
		}
		exerciseWS(t, c, id, "local", "echo TERMDECK-^LOCAL\r\n", "TERMDECK-LOCAL")
	}
}
func TestTelnetWSWithoutVault(t *testing.T) {
	_, ts, _, v, admin, _ := apiFixture(t)
	ln, e := net.Listen("tcp", "127.0.0.1:0")
	if e != nil {
		t.Fatal(e)
	}
	defer ln.Close()
	go func() {
		p, e := ln.Accept()
		if e != nil {
			return
		}
		defer p.Close()
		_, _ = p.Write([]byte("fixture ready\r\n"))
		buf := make([]byte, 32)
		_, _ = p.Read(buf)
		_, _ = p.Write([]byte("fixture response\r\n"))
		_, _ = p.Read(buf)
	}()
	out := request(t, ts, admin, "POST", "/api/sessions", map[string]any{"name": "TCP", "protocol": "telnet", "host": "127.0.0.1", "port": ln.Addr().(*net.TCPAddr).Port}, 201)
	v.Lock()
	c := wsDial(t, ts, admin)
	exerciseWS(t, c, out["session"].(map[string]any)["id"].(string), "tcp", "ping\r\n", "fixture ready", "fixture response")
}
