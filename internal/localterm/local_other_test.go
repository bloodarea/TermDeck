//go:build !windows

// Non-Windows local terminals must fail explicitly.
// 注意事项：遵循 AGENTS.md > skills/ > 文件头注释。
package localterm

import (
	"context"
	"io"
	"strings"
	"testing"
)

func TestUnsupported(t *testing.T) {
	if e := Check(nil); e == nil || !strings.Contains(e.Error(), "unsupported") {
		t.Fatal(e)
	}
	c, e := Open(context.Background(), nil, 80, 24, io.Discard)
	if c != nil || e == nil || !strings.Contains(e.Error(), "unsupported") {
		t.Fatal(c, e)
	}
}
