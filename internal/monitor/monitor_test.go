// Collector tests inject remote output; no local host metrics can enter results.
// 注意事项：遵循 AGENTS.md > skills/ > 文件头注释。
package monitor

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"strings"
	"testing"
	"time"
)

func fixture(t *testing.T, system, missing string) (*Collector, *int) {
	t.Helper()
	opens := 0
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	c := New(func(ctx context.Context, id string) (ExecFunc, func(), error) {
		opens++
		stat, net := 0, 0
		return func(_ context.Context, cmd string) (string, error) {
			if cmd == missing {
				return "", errors.New("denied secret remote text")
			}
			switch cmd {
			case "uname -s":
				return system, nil
			case "cat /proc/stat":
				stat++
				if stat == 1 {
					return "cpu 100 0 100 800 0 0 0 0 50 0\n", nil
				}
				return "cpu 130 0 120 850 0 0 0 0 60 0\n", nil
			case "cat /proc/net/dev":
				net++
				if net == 1 {
					return "eth0: 100 0 0 0 0 0 0 0 200 0 0 0 0 0 0 0\n", nil
				}
				return "eth0: 130 0 0 0 0 0 0 0 260 0 0 0 0 0 0 0\n", nil
			case "cat /proc/meminfo":
				return "MemTotal: 1000 kB\nMemAvailable: 400 kB\n", nil
			case "df -kP":
				return "Filesystem 1024-blocks Used Available Capacity Mounted on\n/dev/root 1000 300 700 30% /\n", nil
			case "cat /proc/uptime":
				return "120.25 100.00", nil
			case "cat /proc/loadavg":
				return "0.5 0.2 0.1 1/100 100", nil
			}
			if cmd == windowsCommand() {
				return "", errors.New("PowerShell unavailable")
			}
			t.Fatalf("unexpected command %q", cmd)
			return "", nil
		}, func() {}, nil
	})
	c.now = func() time.Time { return now }
	c.wait = func(_ context.Context, d time.Duration) error {
		if d != 300*time.Millisecond {
			t.Fatalf("interval %s", d)
		}
		now = now.Add(d)
		return nil
	}
	return c, &opens
}
func TestLinuxSample(t *testing.T) {
	c, _ := fixture(t, "Linux\n", "")
	s := c.Collect(context.Background(), "a", "1")
	if s.Status != "ok" || len(s.Errors) != 0 || s.CollectedAt == "" {
		t.Fatalf("%+v", s)
	}
	if s.CPUPercent == nil || math.Abs(*s.CPUPercent-50) > 0.001 {
		t.Fatalf("CPU %v", s.CPUPercent)
	}
	if *s.MemUsedBytes != 600*1024 || *s.MemTotalBytes != 1000*1024 || len(s.Disks) != 1 || s.Disks[0].UsedBytes != 300*1024 || *s.NetRxBps != 100 || *s.NetTxBps != 200 || *s.UptimeSeconds != 120.25 || *s.Load1 != 0.5 {
		t.Fatalf("bad values %+v", s)
	}
}
func TestPartialAndUnavailable(t *testing.T) {
	c, _ := fixture(t, "Linux", "df -kP")
	s := c.Collect(context.Background(), "a", "")
	if s.Status != "partial" || s.Disks != nil || s.CPUPercent == nil || len(s.Errors) != 1 {
		t.Fatalf("%+v", s)
	}
	if strings.Contains(s.Errors[0], "secret") {
		t.Fatal("raw error leaked")
	}
	for _, system := range []string{"Windows_NT", "Darwin"} {
		c, _ := fixture(t, system, "")
		s := c.Collect(context.Background(), system, "")
		raw, _ := json.Marshal(s)
		if s.Status != "unavailable" || s.CPUPercent != nil || s.MemTotalBytes != nil || !strings.Contains(string(raw), `"cpuPercent":null`) {
			t.Fatalf("%s", raw)
		}
	}
	c, _ = fixture(t, "", "uname -s")
	if s = c.Collect(context.Background(), "a", ""); s.Status != "unavailable" || len(s.Errors) == 0 {
		t.Fatal(s)
	}
}
func TestCacheIsolationAndExpiry(t *testing.T) {
	c, n := fixture(t, "Linux", "")
	ctx := context.Background()
	a := c.Collect(ctx, "a", "1")
	c.Collect(ctx, "a", "1")
	if *n != 1 {
		t.Fatal(*n)
	}
	c.Collect(ctx, "b", "1")
	if *n != 2 {
		t.Fatal("cross-session cache reuse")
	}
	c.Collect(ctx, "a", "2")
	if *n != 3 {
		t.Fatal("revision reused")
	}
	old := c.now
	c.now = func() time.Time { return old().Add(6 * time.Second) }
	b := c.Collect(ctx, "a", "2")
	if *n != 4 || a.CollectedAt == b.CollectedAt {
		t.Fatal("expired cache reused")
	}
}
func TestInvalidCPUAndMemory(t *testing.T) {
	for _, pair := range [][2]string{{"cpu 1 0 0 9", "cpu 1 0 0 9"}, {"cpu 1 0 0 9", "cpu 1 0 0 8"}, {"cpu bad 0 0 9", "cpu 2 0 0 10"}} {
		if _, err := cpuPercent(pair[0], pair[1]); err == nil {
			t.Fatal("invalid CPU accepted")
		}
	}
	if _, _, err := memory("MemTotal: 1 kB\nMemAvailable: 2 kB"); err == nil {
		t.Fatal("invalid memory accepted")
	}
}
