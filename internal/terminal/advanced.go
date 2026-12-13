// Login script helpers send commands with cancellable inter-line delays.
// 注意事项：遵循 AGENTS.md > skills/ > 文件头注释。
// Errors identify source line numbers, never command text; callers serialize terminal input.
package terminal

import (
	"context"
	"fmt"
	"io"
	"strings"
	"time"
)

// ApplyLoginScript sends nonempty lines using the default background context.
func ApplyLoginScript(w io.Writer, script string, delay time.Duration) error {
	return ApplyLoginScriptContext(context.Background(), w, script, delay)
}

// ApplyLoginScriptContext sends nonempty lines separated by delay.
// Negative delay selects 300ms; zero sends lines without an additional wait.
// Cancellation interrupts delays; it cannot interrupt an already blocked Writer.Write.
func ApplyLoginScriptContext(ctx context.Context, w io.Writer, script string, delay time.Duration) error {
	if delay < 0 {
		delay = 300 * time.Millisecond
	}
	written := false
	for i, raw := range strings.Split(script, "\n") {
		line := strings.ReplaceAll(raw, "\r", "")
		if line == "" {
			continue
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if written && delay > 0 {
			timer := time.NewTimer(delay)
			select {
			case <-ctx.Done():
				timer.Stop()
				return ctx.Err()
			case <-timer.C:
			}
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		command := line + "\r"
		n, err := io.WriteString(w, command)
		if err == nil && n != len(command) {
			err = io.ErrShortWrite
		}
		if err != nil {
			return fmt.Errorf("login script line %d: %w", i+1, err)
		}
		written = true
	}
	return ctx.Err()
}
