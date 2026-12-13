// Package monitor collects target metrics through SSH, with Windows loopback using local native APIs.
// 注意事项：遵循 AGENTS.md > skills/ > 文件头注释。
// Unknown metrics are null; caches are session/revision isolated and never substitute old samples.
package monitor

import (
	"context"
	"errors"
	"fmt"
	"math"
	"net"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"
)

type Disk struct {
	Mount      string `json:"mount"`
	UsedBytes  uint64 `json:"usedBytes"`
	TotalBytes uint64 `json:"totalBytes"`
}
type Sample struct {
	CPUPercent    *float64 `json:"cpuPercent"`
	MemUsedBytes  *uint64  `json:"memUsedBytes"`
	MemTotalBytes *uint64  `json:"memTotalBytes"`
	Disks         []Disk   `json:"disks"`
	NetRxBps      *float64 `json:"netRxBps"`
	NetTxBps      *float64 `json:"netTxBps"`
	UptimeSeconds *float64 `json:"uptimeSeconds"`
	Load1         *float64 `json:"load1"`
	CollectedAt   string   `json:"collectedAt"`
	Status        string   `json:"status"`
	Errors        []string `json:"errors,omitempty"`
}
type ExecFunc func(context.Context, string) (string, error)
type OpenFunc func(context.Context, string) (ExecFunc, func(), error)
type cacheEntry struct {
	sample   Sample
	revision string
	expires  time.Time
}
type Collector struct {
	open  OpenFunc
	mu    sync.Mutex
	cache map[string]cacheEntry
	now   func() time.Time
	wait  func(context.Context, time.Duration) error
}

func New(open OpenFunc) *Collector {
	return &Collector{open: open, cache: map[string]cacheEntry{}, now: time.Now, wait: func(ctx context.Context, d time.Duration) error {
		t := time.NewTimer(d)
		defer t.Stop()
		select {
		case <-t.C:
			return nil
		case <-ctx.Done():
			return ctx.Err()
		}
	}}
}

// Collect requires authorization by the caller before every invocation, including cache hits.
// It always collects through the session's SSH executor.
func (c *Collector) Collect(ctx context.Context, id, revision string) Sample {
	return c.collect(ctx, id, revision, false)
}

// CollectWithHost permits a Windows backend to sample itself only for an explicit
// loopback session. All other targets remain SSH-remote, including Windows targets
// reached through a non-loopback address. The cache namespace includes this mode.
func (c *Collector) CollectWithHost(ctx context.Context, id, revision, host string) Sample {
	local := runtime.GOOS == "windows" && isLoopbackHost(host)
	return c.collect(ctx, id, revision, local)
}

func isLoopbackHost(host string) bool {
	host = strings.TrimSpace(strings.ToLower(host))
	if host == "localhost" {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

func (c *Collector) collect(ctx context.Context, id, revision string, local bool) Sample {
	mode := "remote"
	if local {
		mode = "loopback-local"
	}
	cacheID := id + "\x00" + mode
	c.mu.Lock()
	if e, ok := c.cache[cacheID]; ok && e.revision == revision && c.now().Before(e.expires) {
		c.mu.Unlock()
		return clone(e.sample)
	}
	c.mu.Unlock()
	ctx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	s := Sample{Status: "unavailable"}
	if local {
		var err error
		s, err = sampleLocalWindows(ctx)
		if err != nil {
			s = Sample{Status: "unavailable", Errors: []string{"Windows loopback：本地原生 API 采集不可用"}}
		} else {
			s.Errors = append(s.Errors, "来源：loopback-local")
		}
	} else {
		exec, close, err := c.open(ctx, id)
		if err != nil {
			s.Errors = []string{"SSH 采集连接不可用"}
		} else {
			defer close()
			s = c.sample(ctx, exec)
		}
	}
	s.CollectedAt = c.now().UTC().Format(time.RFC3339Nano)
	// Do not hold a global lock during remote I/O: a slow host must not block other sessions.
	c.mu.Lock()
	defer c.mu.Unlock()
	// Bound retention even if users create many sessions over this server lifetime.
	for key, e := range c.cache {
		if !c.now().Before(e.expires) {
			delete(c.cache, key)
		}
	}
	c.cache[cacheID] = cacheEntry{clone(s), revision, c.now().Add(5 * time.Second)}
	return s
}
func clone(s Sample) Sample {
	s.Errors = append([]string(nil), s.Errors...)
	if s.Disks != nil {
		s.Disks = append([]Disk{}, s.Disks...)
	}
	return s
}
func (c *Collector) sample(ctx context.Context, exec ExecFunc) Sample {
	os, err := exec(ctx, "uname -s")
	if err == nil && strings.TrimSpace(os) == "Linux" {
		return c.sampleLinux(ctx, exec)
	}
	osName := strings.ToLower(strings.TrimSpace(os))
	if err != nil || strings.HasPrefix(osName, "windows") || strings.Contains(osName, "mingw") || strings.Contains(osName, "msys") {
		// A Windows SSH shell normally has no uname. Probe using a fixed
		// PowerShell command that verifies Windows before invoking native APIs.
		return sampleWindows(ctx, exec)
	}
	return Sample{Status: "unavailable", Errors: []string{"目标系统非 Linux/Windows，未采集"}}
}

func (c *Collector) sampleLinux(ctx context.Context, exec ExecFunc) Sample {
	s := Sample{Status: "unavailable"}
	successes := 0
	run := func(cmd, label string) (string, bool) {
		out, err := exec(ctx, cmd)
		if err != nil {
			s.Errors = append(s.Errors, label+"：命令不可用、权限不足或执行失败")
			return "", false
		}
		return out, true
	}
	stat1, a := run("cat /proc/stat", "CPU 首次采样")
	net1, b := run("cat /proc/net/dev", "网络首次采样")
	start := c.now()
	if c.wait(ctx, 300*time.Millisecond) != nil {
		s.Errors = append(s.Errors, "采样已取消或超时")
		return s
	}
	stat2, d := run("cat /proc/stat", "CPU 二次采样")
	net2, e := run("cat /proc/net/dev", "网络二次采样")
	elapsed := c.now().Sub(start).Seconds()
	if a && d {
		if v, err := cpuPercent(stat1, stat2); err == nil {
			s.CPUPercent = &v
			successes++
		} else {
			s.Errors = append(s.Errors, "CPU：采样格式无效或计数未增长")
		}
	}
	if b && e {
		r1, t1, err1 := network(net1)
		r2, t2, err2 := network(net2)
		if err1 == nil && err2 == nil && r2 >= r1 && t2 >= t1 && elapsed > 0 {
			rx, tx := float64(r2-r1)/elapsed, float64(t2-t1)/elapsed
			s.NetRxBps = &rx
			s.NetTxBps = &tx
			successes++
		} else {
			s.Errors = append(s.Errors, "网络：采样格式无效或计数器重置")
		}
	}
	if out, ok := run("cat /proc/meminfo", "内存"); ok {
		total, used, err := memory(out)
		if err == nil {
			s.MemTotalBytes = &total
			s.MemUsedBytes = &used
			successes++
		} else {
			s.Errors = append(s.Errors, "内存：缺少有效 MemTotal/MemAvailable")
		}
	}
	if out, ok := run("df -kP", "磁盘"); ok {
		disks, err := disks(out)
		if err == nil {
			s.Disks = disks
			successes++
		} else {
			s.Errors = append(s.Errors, "磁盘：df 输出格式无效")
		}
	}
	for _, f := range []struct {
		cmd, label string
		dst        **float64
	}{{"cat /proc/uptime", "运行时间", &s.UptimeSeconds}, {"cat /proc/loadavg", "负载", &s.Load1}} {
		if out, ok := run(f.cmd, f.label); ok {
			fields := strings.Fields(out)
			if len(fields) > 0 {
				v, err := number(fields[0])
				if err == nil {
					*f.dst = &v
					successes++
					continue
				}
			}
			s.Errors = append(s.Errors, f.label+"：输出格式无效")
		}
	}
	if successes > 0 {
		s.Status = "partial"
	}
	if successes == 6 && len(s.Errors) == 0 {
		s.Status = "ok"
	}
	return s
}
func number(s string) (float64, error) {
	v, e := strconv.ParseFloat(s, 64)
	if e != nil || math.IsNaN(v) || math.IsInf(v, 0) || v < 0 {
		return 0, errors.New("invalid number")
	}
	return v, nil
}
func cpu(s string) (uint64, uint64, error) {
	for _, line := range strings.Split(s, "\n") {
		f := strings.Fields(line)
		if len(f) >= 5 && f[0] == "cpu" {
			var total, idle uint64
			for i, text := range f[1:] {
				if i >= 8 {
					break
				}
				v, e := strconv.ParseUint(text, 10, 64)
				if e != nil || total > math.MaxUint64-v {
					return 0, 0, errors.New("invalid cpu")
				}
				total += v
				if i == 3 || i == 4 {
					idle += v
				}
			}
			return total, idle, nil
		}
	}
	return 0, 0, errors.New("missing cpu")
}
func cpuPercent(a, b string) (float64, error) {
	t1, i1, e1 := cpu(a)
	t2, i2, e2 := cpu(b)
	if e1 != nil || e2 != nil || t2 <= t1 || i2 < i1 || i2-i1 > t2-t1 {
		return 0, errors.New("invalid delta")
	}
	return 100 * (1 - float64(i2-i1)/float64(t2-t1)), nil
}
func network(s string) (uint64, uint64, error) {
	var rx, tx uint64
	count := 0
	for _, line := range strings.Split(s, "\n") {
		name, data, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		f := strings.Fields(data)
		if len(f) < 16 {
			return 0, 0, errors.New("invalid net")
		}
		r, e1 := strconv.ParseUint(f[0], 10, 64)
		t, e2 := strconv.ParseUint(f[8], 10, 64)
		if e1 != nil || e2 != nil {
			return 0, 0, errors.New("invalid net")
		}
		if strings.TrimSpace(name) == "lo" {
			continue
		}
		if rx > math.MaxUint64-r || tx > math.MaxUint64-t {
			return 0, 0, errors.New("overflow")
		}
		rx += r
		tx += t
		count++
	}
	if count == 0 {
		return 0, 0, errors.New("no interfaces")
	}
	return rx, tx, nil
}
func memory(s string) (uint64, uint64, error) {
	m := map[string]uint64{}
	for _, line := range strings.Split(s, "\n") {
		f := strings.Fields(line)
		if len(f) != 3 || f[2] != "kB" {
			continue
		}
		v, e := strconv.ParseUint(f[1], 10, 64)
		if e != nil || v > math.MaxUint64/1024 {
			return 0, 0, errors.New("invalid memory")
		}
		m[strings.TrimSuffix(f[0], ":")] = v * 1024
	}
	total, ok := m["MemTotal"]
	avail, ok2 := m["MemAvailable"]
	if !ok || !ok2 || total == 0 || avail > total {
		return 0, 0, errors.New("missing memory")
	}
	return total, total - avail, nil
}
func disks(s string) ([]Disk, error) {
	lines := strings.Split(strings.TrimSpace(s), "\n")
	out := []Disk{}
	if len(lines) < 2 {
		return nil, errors.New("missing disks")
	}
	for _, line := range lines[1:] {
		f := strings.Fields(line)
		if len(f) < 6 {
			return nil, errors.New("invalid disk")
		}
		total, e1 := strconv.ParseUint(f[1], 10, 64)
		used, e2 := strconv.ParseUint(f[2], 10, 64)
		if e1 != nil || e2 != nil || total > math.MaxUint64/1024 || used > total {
			return nil, fmt.Errorf("invalid disk size")
		}
		out = append(out, Disk{strings.Join(f[5:], " "), used * 1024, total * 1024})
	}
	return out, nil
}
