// Login limits use transport peer IP, never client-supplied forwarded headers.
// 注意事项：遵循 AGENTS.md > skills/ > 文件头注释。
package api

import (
	"net"
	"net/http"
	"sync"
	"time"
)

type loginKey struct{ username, ip string }
type loginFailures struct {
	count          int
	until, touched time.Time
}
type loginLimiter struct {
	mu      sync.Mutex
	entries map[loginKey]loginFailures
	now     func() time.Time
}

func newLoginLimiter() *loginLimiter {
	return &loginLimiter{entries: make(map[loginKey]loginFailures), now: time.Now}
}
func clientIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	if ip := net.ParseIP(host); ip != nil {
		return ip.String()
	}
	return host
}

// Caller holds mu through authentication so concurrent failures cannot bypass the limit.
func (l *loginLimiter) retryAfter(key loginKey) int {
	now := l.now()
	for k, entry := range l.entries {
		if !entry.until.IsZero() && !entry.until.After(now) || entry.until.IsZero() && now.Sub(entry.touched) >= 10*time.Minute {
			delete(l.entries, k)
		}
	}
	if until := l.entries[key].until; until.After(now) {
		return int((until.Sub(now) + time.Second - 1) / time.Second)
	}
	return 0
}
func (l *loginLimiter) failed(key loginKey) {
	entry := l.entries[key]
	entry.count++
	entry.touched = l.now()
	if entry.count >= 5 {
		entry.until = entry.touched.Add(60 * time.Second)
	}
	l.entries[key] = entry
}
