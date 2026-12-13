// Telnet probes require a real negotiated ready banner within a three-second total deadline.
// 注意事项：遵循 AGENTS.md > skills/ > 文件头注释。
package telnet

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"time"
)

type probeOutput struct {
	mu    sync.Mutex
	text  string
	ready chan struct{}
	once  sync.Once
}

func (p *probeOutput) Write(b []byte) (int, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.text += string(b)
	if len(p.text) > 65536 {
		p.text = p.text[len(p.text)-65536:]
	}
	if strings.Contains(strings.ToLower(p.text), "ready") {
		p.once.Do(func() { close(p.ready) })
	}
	return len(b), nil
}
func Probe(parent context.Context, host string, port int) error {
	ctx, cancel := context.WithTimeout(parent, 3*time.Second)
	defer cancel()
	out := &probeOutput{ready: make(chan struct{})}
	c, err := Open(ctx, host, port, 80, 24, out)
	if err != nil {
		return err
	}
	defer c.Close()
	done := make(chan error, 1)
	go func() { done <- c.Wait() }()
	select {
	case <-out.ready:
		return nil
	case err := <-done:
		select {
		case <-out.ready:
			return nil
		default:
		}
		if ctx.Err() != nil {
			return fmt.Errorf("Telnet ready banner timeout (3s): %w", ctx.Err())
		}
		if err != nil {
			return fmt.Errorf("Telnet closed before ready: %w", err)
		}
		return fmt.Errorf("Telnet closed before ready banner")
	case <-ctx.Done():
		return fmt.Errorf("Telnet ready banner timeout (3s): %w", ctx.Err())
	}
}
