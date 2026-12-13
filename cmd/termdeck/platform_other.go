//go:build !windows

// platform_other.go 是非 Windows 平台的空实现：不改控制台，用系统命令打开浏览器。
// 注意事项：遵循 AGENTS.md > skills/ > 文件头注释。
// 雷点：非 Windows 只保证编译与基础运行，本地终端等 Windows 专属能力不可用（见 docs/reference/compatibility.md）。
package main

import (
	"os/exec"
	"runtime"
)

func initConsole() {}

func openBrowser(url string) error {
	if runtime.GOOS == "darwin" {
		return exec.Command("open", url).Start()
	}
	return exec.Command("xdg-open", url).Start()
}

// stdinIsConsole 报告标准输入是否为字符设备；重定向到管道时不应等待用户按键。
func stdinIsConsole() bool {
	fi, err := os.Stdin.Stat()
	return err == nil && fi.Mode()&os.ModeCharDevice != 0
}
