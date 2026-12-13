//go:build windows

// stdin_windows.go 判断标准输入是否连着控制台，供启动器决定要不要等待按键。
// 注意事项：遵循 AGENTS.md > skills/ > 文件头注释。
// 雷点：重定向到管道时 GetConsoleMode 失败，此时不应阻塞等待。
package main

import (
	"os"

	"golang.org/x/sys/windows"
)

func stdinIsConsole() bool {
	var mode uint32
	return windows.GetConsoleMode(windows.Handle(os.Stdin.Fd()), &mode) == nil
}
