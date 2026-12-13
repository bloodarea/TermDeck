//go:build !windows

// stdin_other.go 在非 Windows 平台上判断标准输入是否为字符设备。
// 注意事项：遵循 AGENTS.md > skills/ > 文件头注释。
// 雷点：重定向到管道时应返回 false，不能阻塞等待按键。
package main

import "os"

func stdinIsConsole() bool {
	fi, err := os.Stdin.Stat()
	return err == nil && fi.Mode()&os.ModeCharDevice != 0
}
