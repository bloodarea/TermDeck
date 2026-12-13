// Remote Windows regression tests preserve SSH-only sampling and null semantics.
// 注意事项：遵循 AGENTS.md > skills/ > 文件头注释。
package monitor

import (
	"context"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"unicode/utf16"
)

const windowsFixture = `{"cpuPercent":25.5,"memTotalBytes":1024,"memUsedBytes":512,"disks":[{"mount":"C:\\","totalBytes":4096,"usedBytes":1024}],"uptimeSeconds":123.5}`

func TestWindowsRemoteRouting(t *testing.T) {
	for _, unameFails := range []bool{true, false} {
		calls := 0
		c := New(func(_ context.Context, id string) (ExecFunc, func(), error) {
			if id != "remote-windows" {
				t.Fatal("wrong remote target")
			}
			return func(_ context.Context, cmd string) (string, error) {
				calls++
				if cmd == "uname -s" {
					if unameFails {
						return "", errors.New("no uname")
					}
					return "Windows_NT", nil
				}
				if cmd != windowsCommand() {
					t.Fatal("unexpected remote command")
				}
				return windowsFixture, nil
			}, func() {}, nil
		})
		s := c.Collect(context.Background(), "remote-windows", "1")
		if calls != 2 || s.Status != "partial" || s.CPUPercent == nil || *s.CPUPercent != 25.5 || s.MemTotalBytes == nil || *s.MemTotalBytes != 1024 || len(s.Disks) != 1 || s.NetRxBps != nil || s.NetTxBps != nil || s.Load1 != nil || s.CollectedAt == "" {
			t.Fatalf("unexpected sample: %+v", s)
		}
		c.Collect(context.Background(), "remote-windows", "1")
		if calls != 2 {
			t.Fatal("cache missed")
		}
	}
}

func TestWindowsCommandEncoding(t *testing.T) {
	cmd := windowsCommand()
	if len(cmd) >= 8191 {
		t.Fatalf("command too long for cmd.exe: %d", len(cmd))
	}
	raw, err := base64.StdEncoding.DecodeString(cmd[strings.LastIndex(cmd, " ")+1:])
	if err != nil {
		t.Fatal(err)
	}
	units := make([]uint16, len(raw)/2)
	for i := range units {
		units[i] = binary.LittleEndian.Uint16(raw[2*i:])
	}
	if string(utf16.Decode(units)) != windowsScript {
		t.Fatal("script encoding mismatch")
	}
}

func TestWindowsInvalidAndPartial(t *testing.T) {
	for _, input := range []string{"", "secret remote output", "null", `{}`, `{"cpuPercent":101,"memTotalBytes":1,"memUsedBytes":2,"disks":[{"mount":"C:\\","totalBytes":1,"usedBytes":2}],"uptimeSeconds":-1,"errors":["secret"]}`} {
		s := parseWindowsSample(input)
		raw, _ := json.Marshal(s)
		if s.Status != "unavailable" || s.CPUPercent != nil || s.MemTotalBytes != nil || s.Disks != nil || s.UptimeSeconds != nil || len(s.Errors) == 0 || strings.Contains(string(raw), "secret") {
			t.Fatalf("invalid output accepted: %s", raw)
		}
	}
	s := parseWindowsSample(`{"memTotalBytes":1024,"memUsedBytes":512}`)
	if s.Status != "partial" || s.CPUPercent != nil || s.MemTotalBytes == nil || s.Disks != nil {
		t.Fatalf("partial sample lost: %+v", s)
	}
	s = sampleWindows(context.Background(), func(context.Context, string) (string, error) { return "secret", errors.New("secret") })
	if s.Status != "unavailable" || strings.Contains(strings.Join(s.Errors, ""), "secret") {
		t.Fatal("execution failure leaked")
	}
}
