// Exec runs bounded, read-only monitoring commands on a verified SSH transport.
// 注意事项：遵循 AGENTS.md > skills/ > 文件头注释。
// Never expose remote stderr or raw errors; command output is capped at 1 MiB.
package ssh

import (
	"bytes"
	"context"
	"errors"
	"sync"

	xssh "golang.org/x/crypto/ssh"
)

type boundedOutput struct {
	mu       sync.Mutex
	buf      bytes.Buffer
	overflow bool
}

func (b *boundedOutput) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if len(p) > 1<<20-b.buf.Len() {
		b.overflow = true
		return 0, errors.New("SSH output exceeds limit")
	}
	return b.buf.Write(p)
}

// Exec uses a fresh exec channel, leaving an existing interactive channel untouched.
func Exec(ctx context.Context, client *xssh.Client, command string) (string, error) {
	type result struct {
		s *xssh.Session
		e error
	}
	ready := make(chan result)
	go func() {
		s, e := client.NewSession()
		select {
		case ready <- result{s, e}:
		case <-ctx.Done():
			if s != nil {
				_ = s.Close()
			}
		}
	}()
	var s *xssh.Session
	select {
	case r := <-ready:
		if r.e != nil {
			return "", r.e
		}
		s = r.s
	case <-ctx.Done():
		return "", ctx.Err()
	}
	defer s.Close()
	out := &boundedOutput{}
	s.Stdout = out
	s.Stderr = out
	done := make(chan error, 1)
	go func() { done <- s.Run(command) }()
	select {
	case err := <-done:
		if err != nil {
			return "", errors.New("SSH exec failed")
		}
		out.mu.Lock()
		defer out.mu.Unlock()
		if out.overflow {
			return "", errors.New("SSH output exceeds limit")
		}
		return out.buf.String(), nil
	case <-ctx.Done():
		return "", ctx.Err()
	}
}
