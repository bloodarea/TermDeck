//go:build !windows

// Package localterm explicitly refuses local terminals outside Windows.
// 注意事项：遵循 AGENTS.md > skills/ > 文件头注释。
package localterm

import (
	"context"
	"fmt"
	"io"
	"termdeck/internal/transport"
)

func Check(map[string]any) error {
	return fmt.Errorf("local terminal unsupported: Windows ConPTY is required")
}

func Open(context.Context, map[string]any, int, int, io.Writer) (transport.Channel, error) {
	return nil, fmt.Errorf("local terminal unsupported: Windows ConPTY is required")
}
