//go:build !windows

// Non-Windows backends never sample themselves as Windows loopback targets.
// 注意事项：遵循 AGENTS.md > skills/ > 文件头注释。
package monitor

import (
	"context"
	"errors"
)

func sampleLocalWindows(context.Context) (Sample, error) {
	return Sample{Status: "unavailable"}, errors.New("Windows local API unavailable")
}
