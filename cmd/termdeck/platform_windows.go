//go:build windows

// platform_windows.go 提供 Windows 专属的启动体验：控制台标题与 UTF-8 代码页、用默认浏览器打开界面。
// 注意事项：遵循 AGENTS.md > skills/ > 文件头注释。
// 雷点：
//  1. 控制台默认代码页是 936，Go 直接写 UTF-8 会出乱码，必须先切到 65001。
//  2. 没有控制台（被重定向到管道）时 SetConsoleOutputCP 会失败，这里忽略错误，不能因此退出。
//  3. 打开浏览器只用于双击启动的发行包体验，用 rundll32 走系统默认浏览器，不假定 Chrome 路径。
package main

import (
	"os"
	"os/exec"

	"golang.org/x/sys/windows"
)

func initConsole() {
	// 控制台默认代码页是 936，中文日志必须是 UTF-8(65001) 才不出现乱码。
	_ = windows.SetConsoleOutputCP(65001)
}

func openBrowser(url string) error {
	return exec.Command("rundll32", "url.dll,FileProtocolHandler", url).Start()
}

// stdinIsConsole 报告标准输入是否连着控制台；重定向到管道时不应等待用户按键。
func stdinIsConsole() bool {
	var mode uint32
	return windows.GetConsoleMode(windows.Handle(os.Stdin.Fd()), &mode) == nil
}
