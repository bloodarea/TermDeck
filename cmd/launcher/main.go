// TermDeck 启动器：定位同目录的引擎与界面、把路径通过环境变量交给引擎、等待引擎退出并透传退出码。
// 注意事项：遵循 AGENTS.md > skills/ > 文件头注释。
// 雷点：
//  1. 本程序必须保持“薄”：只做路径解析与进程管理，任何业务逻辑都留在 core。这样升级引擎时不用动它，
//     用户的快捷方式也不会失效。
//  2. 引擎放在 core 子目录，它自己的便携布局检测（找同级 app/index.html）不成立，所以三条路径必须由这里显式注入。
//  3. 子进程共用当前控制台：标准输入输出直接接过去，Ctrl+C 才能同时作用于两者。
//  4. 找不到引擎时要有可读的中文提示并停住，双击启动时窗口不能一闪而过。
package main

import (
	"bufio"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
)

func main() {
	root, err := executableDir()
	if err != nil {
		fail("无法确定程序所在目录：" + err.Error())
	}

	core, app, err := resolveLayout(root)
	if err != nil {
		fail(err.Error())
	}

	// 路径由启动器统一注入；用户显式设置过的环境变量不覆盖。
	setDefault("TERMDECK_WEB", app)
	setDefault("TERMDECK_DATA_DIR", filepath.Join(root, "data"))
	setDefault("TERMDECK_LOCAL_ROOT", filepath.Join(root, "data", "local"))

	cmd := exec.Command(core)
	cmd.Dir = root
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	if err := cmd.Run(); err != nil {
		if exitErr, ok := err.(*exec.ExitError); ok {
			os.Exit(exitErr.ExitCode())
		}
		fail("启动 core 失败：" + err.Error())
	}
}

// resolveLayout 校验发行包目录结构，返回引擎与界面路径。
//
// 雷点：两个路径都必须存在，缺一个就停住——半套文件启动起来只会让用户看到白屏。
func resolveLayout(root string) (corePath, appPath string, err error) {
	corePath = filepath.Join(root, "core", coreName())
	if !isFile(corePath) {
		return "", "", errors.New("找不到 core\\" + coreName() + "。\n" +
			"请确认解压完整：core 文件夹必须和 TermDeck.exe 在同一个目录，不能只拷 exe。")
	}
	appPath = filepath.Join(root, "app")
	if !isFile(filepath.Join(appPath, "index.html")) {
		return "", "", errors.New("找不到 app\\index.html。\n" +
			"app 是界面文件，必须和 TermDeck.exe 在同一个目录，不能改名或删除。")
	}
	return corePath, appPath, nil
}

func coreName() string {
	if runtime.GOOS == "windows" {
		return "termdeck-core.exe"
	}
	return "termdeck-core"
}

func executableDir() (string, error) {
	p, err := os.Executable()
	if err != nil {
		return "", err
	}
	return filepath.Dir(p), nil
}

func setDefault(key, value string) {
	if os.Getenv(key) == "" {
		_ = os.Setenv(key, value)
	}
}

func isFile(p string) bool {
	fi, err := os.Stat(p)
	return err == nil && !fi.IsDir()
}

// fail 打印原因并停住，避免双击启动时窗口瞬间消失看不到原因。
func fail(msg string) {
	fmt.Fprintln(os.Stderr, "  [错误] "+msg)
	if os.Getenv("TERMDECK_NO_PAUSE") == "" && stdinIsConsole() {
		fmt.Fprintln(os.Stderr, "\n按回车键关闭窗口…")
		_, _ = bufio.NewReader(os.Stdin).ReadString('\n')
	}
	os.Exit(1)
}
