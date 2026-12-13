//go:build windows

// Package localterm owns Windows ConPTY processes and their output lifetimes.
// 注意事项：遵循 AGENTS.md > skills/ > 文件头注释。
// Shell selection is an executable allowlist, not a user supplied command line.
package localterm

import (
	"context"
	"fmt"
	"io"
	"os/exec"
	"strings"
	"sync"

	"github.com/UserExistsError/conpty"
	"termdeck/internal/transport"
)

type channel struct {
	p      *conpty.ConPty
	once   sync.Once
	done   chan struct{}
	cancel context.CancelFunc
	err    error
}

func shellPath(options map[string]any) (string, error) {
	if !conpty.IsConPtyAvailable() {
		return "", fmt.Errorf("Windows ConPTY unsupported on this operating system")
	}
	shell, _ := options["shell"].(string)
	if shell == "" {
		shell = "cmd.exe"
	}
	switch strings.ToLower(shell) {
	case "cmd", "cmd.exe":
		shell = "cmd.exe"
	case "powershell", "powershell.exe":
		shell = "powershell.exe"
	default:
		return "", fmt.Errorf("local shell must be cmd.exe or powershell.exe")
	}
	path, err := exec.LookPath(shell)
	if err != nil {
		return "", fmt.Errorf("local shell unavailable: %w", err)
	}
	return path, nil
}

func Check(options map[string]any) error { _, err := shellPath(options); return err }

func Open(parent context.Context, options map[string]any, cols, rows int, out io.Writer) (transport.Channel, error) {
	if err := parent.Err(); err != nil {
		return nil, err
	}
	path, err := shellPath(options)
	if err != nil {
		return nil, err
	}
	cwd, _ := options["cwd"].(string)
	p, err := conpty.Start(`"`+path+`"`, conpty.ConPtyDimensions(cols, rows), conpty.ConPtyWorkDir(cwd))
	if err != nil {
		return nil, fmt.Errorf("ConPTY start failed: %w", err)
	}
	ctx, cancel := context.WithCancel(parent)
	c := &channel{p: p, done: make(chan struct{}), cancel: cancel}
	readerDone := make(chan struct{})
	go func() { _, _ = io.Copy(out, p); close(readerDone); cancel() }()
	go func() {
		code, err := p.Wait(ctx)
		c.err = err
		if err == nil && code != 0 {
			c.err = fmt.Errorf("local process exited with code %d", code)
		}
		_ = c.Close()
		<-readerDone
		close(c.done)
	}()
	return c, nil
}
func (c *channel) Write(p []byte) (int, error) { return c.p.Write(p) }
func (c *channel) Resize(cols, rows int) error { return c.p.Resize(cols, rows) }
func (c *channel) Close() error {
	var err error
	c.once.Do(func() { c.cancel(); err = c.p.Close() })
	return err
}
func (c *channel) Wait() error { <-c.done; return c.err }
