//go:build windows

// Windows-only local smoke-test helper; production samples still run remotely over SSH.
// 注意事项：遵循 AGENTS.md > skills/ > 文件头注释。
// Do not route production calls through this backend-host sampler.

package monitor

import (
	"context"
	"os/exec"
	"strings"
)

func sampleLocalWindows(ctx context.Context) (Sample, error) {
	encoded := strings.TrimPrefix(windowsCommand(), "powershell.exe -NoLogo -NoProfile -NonInteractive -EncodedCommand ")
	out, err := exec.CommandContext(ctx, "powershell.exe", "-NoLogo", "-NoProfile", "-NonInteractive", "-EncodedCommand", encoded).CombinedOutput()
	if err != nil {
		return Sample{}, err
	}
	return parseWindowsSample(string(out)), nil
}
