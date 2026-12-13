// Login script tests cover framing, source line errors and cancellable pacing.
// 注意事项：遵循 AGENTS.md > skills/ > 文件头注释。
package terminal

import (
	"bytes"
	"context"
	"errors"
	"io"
	"strings"
	"testing"
	"time"
)

func TestApplyLoginScriptLines(t *testing.T) {
	var out bytes.Buffer
	if err := ApplyLoginScript(&out, "\nfirst\r\n\r\nsec\rond\n\n", time.Nanosecond); err != nil {
		t.Fatal(err)
	}
	if got := out.String(); got != "first\rsecond\r" {
		t.Fatalf("unexpected framing: %q", got)
	}
}

func TestApplyLoginScriptDefaultDelay(t *testing.T) {
	var out bytes.Buffer
	start := time.Now()
	if err := ApplyLoginScript(&out, "first\nsecond", -1); err != nil {
		t.Fatal(err)
	}
	if time.Since(start) < 300*time.Millisecond || out.String() != "first\rsecond\r" {
		t.Fatal("negative delay did not select the 300ms default")
	}
}

func TestApplyLoginScriptZeroDelay(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	var out bytes.Buffer
	if err := ApplyLoginScriptContext(ctx, &out, "first\nsecond", 0); err != nil {
		t.Fatalf("zero delay must not wait for the default interval: %v", err)
	}
	if out.String() != "first\rsecond\r" {
		t.Fatal("zero delay changed output")
	}
}

func TestApplyLoginScriptPositiveDelay(t *testing.T) {
	const delay = 20 * time.Millisecond
	var out bytes.Buffer
	start := time.Now()
	if err := ApplyLoginScript(&out, "first\nsecond", delay); err != nil {
		t.Fatal(err)
	}
	if time.Since(start) < delay || out.String() != "first\rsecond\r" {
		t.Fatal("positive delay was not applied")
	}
}

type loginErrorWriter struct{ err error }

func (w loginErrorWriter) Write([]byte) (int, error) { return 0, w.err }

type loginShortWriter struct{}

func (loginShortWriter) Write(p []byte) (int, error) { return len(p) - 1, nil }

func TestApplyLoginScriptWriteError(t *testing.T) {
	cause := errors.New("write failed")
	for _, tc := range []struct {
		writer io.Writer
		cause  error
	}{{loginErrorWriter{cause}, cause}, {loginShortWriter{}, io.ErrShortWrite}} {
		err := ApplyLoginScript(tc.writer, "\n\nprivate-command", time.Nanosecond)
		if !errors.Is(err, tc.cause) || !strings.Contains(err.Error(), "line 3") {
			t.Fatalf("missing cause or source line: %v", err)
		}
		if strings.Contains(err.Error(), "private-command") {
			t.Fatal("script text leaked")
		}
	}
}

type loginCancelWriter struct {
	buffer bytes.Buffer
	cancel context.CancelFunc
}

func (w *loginCancelWriter) Write(p []byte) (int, error) {
	n, err := w.buffer.Write(p)
	w.cancel()
	return n, err
}

func (w *loginCancelWriter) String() string { return w.buffer.String() }

func TestApplyLoginScriptContextCancelled(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	var out bytes.Buffer
	if err := ApplyLoginScriptContext(ctx, &out, "first", 0); !errors.Is(err, context.Canceled) || out.Len() != 0 {
		t.Fatalf("pre-cancellation: %v, %q", err, out.String())
	}
	ctx, cancel = context.WithCancel(context.Background())
	defer cancel()
	writer := &loginCancelWriter{cancel: cancel}
	if err := ApplyLoginScriptContext(ctx, writer, "first\nsecond", time.Hour); !errors.Is(err, context.Canceled) || writer.String() != "first\r" {
		t.Fatalf("between lines: %v, %q", err, writer.String())
	}
}

func TestApplyLoginScriptContextInterruptsDelay(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	var out bytes.Buffer
	start := time.Now()
	if err := ApplyLoginScriptContext(ctx, &out, "first\nsecond", time.Hour); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("delay cancellation: %v", err)
	}
	if time.Since(start) > time.Second || out.String() != "first\r" {
		t.Fatal("cancellation did not interrupt delay")
	}
}
