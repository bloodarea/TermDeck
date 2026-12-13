//go:build windows

// Windows smoke tests execute the exact remote script locally only as a test fixture.
// 注意事项：遵循 AGENTS.md > skills/ > 文件头注释。
package monitor

import (
	"context"
	"encoding/json"
	"testing"
	"time"
)

func TestWindowsNativeSample(t *testing.T) {
	for i := 0; i < 2; i++ {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		s, err := sampleLocalWindows(ctx)
		cancel()
		if err != nil {
			t.Fatalf("native script failed: %v", err)
		}
		if s.CPUPercent != nil && (*s.CPUPercent < 0 || *s.CPUPercent > 100) {
			t.Fatal("CPU outside 0..100")
		}
		if s.MemTotalBytes == nil || *s.MemTotalBytes == 0 || s.MemUsedBytes == nil || *s.MemUsedBytes > *s.MemTotalBytes || len(s.Disks) != 1 || s.Disks[0].TotalBytes == 0 || s.Disks[0].UsedBytes > s.Disks[0].TotalBytes || s.UptimeSeconds == nil || *s.UptimeSeconds <= 0 {
			raw, _ := json.Marshal(s)
			t.Fatalf("invalid real Windows metrics: %s", raw)
		}
	}
}

func TestWindowsLoopbackAndRemoteCacheNamespaces(t *testing.T) {
	remoteCalls := 0
	c := New(func(_ context.Context, id string) (ExecFunc, func(), error) {
		if id != "same-session" {
			t.Fatalf("unexpected id %q", id)
		}
		remoteCalls++
		calls := 0
		return func(_ context.Context, cmd string) (string, error) {
			if cmd == "uname -s" {
				return "Windows_NT", nil
			}
			if cmd != windowsCommand() {
				t.Fatalf("unexpected remote command")
			}
			calls++
			return `{"cpuPercent":25.5,"memTotalBytes":1024,"memUsedBytes":512,"disks":[{"mount":"C:\\\\","totalBytes":4096,"usedBytes":1024}],"uptimeSeconds":123.5}`, nil
		}, func() {}, nil
	})
	local := c.CollectWithHost(context.Background(), "same-session", "1", "localhost")
	if local.MemTotalBytes == nil || local.UptimeSeconds == nil || !contains(local.Errors, "来源：loopback-local") {
		t.Fatalf("invalid loopback sample: %+v", local)
	}
	remote := c.CollectWithHost(context.Background(), "same-session", "1", "10.0.0.9")
	if remote.MemTotalBytes == nil || remote.CPUPercent == nil || remoteCalls != 1 {
		t.Fatalf("remote route/cache namespace failed: %+v calls=%d", remote, remoteCalls)
	}
	c.CollectWithHost(context.Background(), "same-session", "1", "10.0.0.9")
	if remoteCalls != 1 {
		t.Fatal("remote cache missed")
	}
}

func contains(values []string, want string) bool {
	for _, value := range values {
		if value == want {
			return true
		}
	}
	return false
}
