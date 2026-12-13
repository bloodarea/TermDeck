//go:build windows

// ConPTY integration verifies real cmd output and resize, not a pipe substitute.
// 注意事项：遵循 AGENTS.md > skills/ > 文件头注释。
package localterm

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"
)

type output struct {
	mu    sync.Mutex
	text  strings.Builder
	ready chan struct{}
	once  sync.Once
}

func (o *output) Write(p []byte) (int, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	n, _ := o.text.Write(p)
	if strings.Contains(o.text.String(), "TERMDECK-LOCAL") {
		o.once.Do(func() { close(o.ready) })
	}
	return n, nil
}
func TestConPTY(t *testing.T) {
	if e := Check(map[string]any{"shell": "cmd.exe"}); e != nil {
		t.Fatal(e)
	}
	if e := Check(map[string]any{"shell": "arbitrary-program"}); e == nil {
		t.Fatal("invalid shell accepted")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	out := &output{ready: make(chan struct{})}
	c, e := Open(ctx, map[string]any{"shell": "cmd.exe"}, 80, 24, out)
	if e != nil {
		t.Fatal(e)
	}
	defer c.Close()
	if e = c.Resize(100, 30); e != nil {
		t.Fatal(e)
	}
	if _, e = c.Write([]byte("echo TERMDECK-^LOCAL\r\n")); e != nil {
		t.Fatal(e)
	}
	select {
	case <-out.ready:
	case <-ctx.Done():
		t.Fatal("ConPTY output unavailable")
	}
	if e = c.Close(); e != nil {
		t.Fatal(e)
	}
	done := make(chan struct{})
	go func() { _ = c.Wait(); close(done) }()
	select {
	case <-done:
	case <-ctx.Done():
		t.Fatal("ConPTY close did not reclaim process")
	}
	t.Log("PASS real ConPTY cmd.exe echo TERMDECK-LOCAL, resize and close")
}
