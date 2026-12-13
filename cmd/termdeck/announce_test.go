// shouldAutoOpenBrowser 的判定测试：只有发布包布局 + 静态目录正好是 <root>\app + 有前端 + 没显式关闭才自动弹浏览器。
// 注意事项：遵循 AGENTS.md > skills/ > 文件头注释。
// 雷点：源码布局（go run、bin\、临时目录）哪怕 web\dist 在也不得自动打开，否则开发机每次重启都弹标签页；
// bin 布局（bin\TermDeck.exe + bin\core\）布局像发布包但界面还指向仓库 web\dist，同样不许弹。
package main

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"termdeck/internal/config"
)

// writeTestFile 造一个真实文件，避免用「假设存在」的路径糊弄存在性判定。
func writeTestFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

// releaseLayout 造一个发布包布局：<root>\TermDeck.exe + <root>\core\<engine> + <root>\app\index.html。
// 返回引擎路径与界面目录；indexHTML 为 false 时故意不写 app\index.html。
func releaseLayout(t *testing.T, withIndex bool) (exePath, webRoot string) {
	t.Helper()
	root := t.TempDir()
	writeTestFile(t, filepath.Join(root, "TermDeck.exe"), "launcher-binary")
	exePath = filepath.Join(root, "core", "termdeck-core.exe")
	webRoot = filepath.Join(root, "app")
	if withIndex {
		writeTestFile(t, filepath.Join(webRoot, "index.html"), "<html>SPA</html>")
	} else if err := os.MkdirAll(webRoot, 0o700); err != nil {
		t.Fatal(err)
	}
	return exePath, webRoot
}

// sourceLayout 造一个源码布局：引擎不在 core\ 下（bin\、临时目录、go run 都是这种），没有 TermDeck.exe。
func sourceLayout(t *testing.T) (exePath, webRoot string) {
	t.Helper()
	dir := t.TempDir()
	exePath = filepath.Join(dir, "bin", "termdeck-core.exe")
	webRoot = filepath.Join(t.TempDir(), "web")
	writeTestFile(t, filepath.Join(webRoot, "index.html"), "<html>SPA</html>")
	return exePath, webRoot
}

// binLayout 造 scripts\build.ps1 的产物布局：<root>\TermDeck.exe + <root>\core\<engine> + 仓库里那份 web\dist。
// 这种布局同样满足「引擎在 core\ 下 + 根目录有 TermDeck.exe」，但界面不在 <root>\app 里，
// 只能靠静态目录这一条拦下来——否则从 bin\ 启动仍会弹浏览器。
func binLayout(t *testing.T) (exePath, repoWebDist string) {
	t.Helper()
	root := t.TempDir()
	writeTestFile(t, filepath.Join(root, "TermDeck.exe"), "launcher-binary")
	exePath = filepath.Join(root, "core", "termdeck-core.exe")
	repoWebDist = filepath.Join(root, "web", "dist")
	writeTestFile(t, filepath.Join(repoWebDist, "index.html"), "<html>SPA</html>")
	return exePath, repoWebDist
}

// TestShouldAutoOpenBrowser 表驱动覆盖发布包、源码布局、缺前端、显式关闭与畸形路径。
func TestShouldAutoOpenBrowser(t *testing.T) {
	releaseExe, releaseWeb := releaseLayout(t, true)
	// 有 TermDeck.exe、引擎也在 core\ 下，但界面文件缺失。
	noIndexExe, noIndexWeb := releaseLayout(t, false)
	// 引擎在 core\ 下，但根目录没有 TermDeck.exe：解压不完整或干脆是开发目录。
	orphanRoot := t.TempDir()
	orphanExe := filepath.Join(orphanRoot, "core", "termdeck-core.exe")
	orphanWeb := filepath.Join(t.TempDir(), "web")
	writeTestFile(t, filepath.Join(orphanWeb, "index.html"), "<html>SPA</html>")

	srcExe, srcWeb := sourceLayout(t)

	// 目录存在但前端没构建；index.html 是目录这种畸形布局也不能当成产物。
	unbuilt := t.TempDir()
	dirAsIndex := t.TempDir()
	if err := os.Mkdir(filepath.Join(dirAsIndex, "index.html"), 0o700); err != nil {
		t.Fatal(err)
	}
	missing := filepath.Join(t.TempDir(), "app")

	// bin 布局：布局判定会通过，但 WebDist 指向仓库 web\dist，必须由静态目录这条拦下。
	binExe, binWeb := binLayout(t)

	// 相对路径场景：判定必须按工作目录解析后再比，纯字符串比较会把 app 和 <root>\app 判成不同。
	relRoot := t.TempDir()
	writeTestFile(t, filepath.Join(relRoot, "TermDeck.exe"), "launcher-binary")
	relExe := filepath.Join(relRoot, "core", "termdeck-core.exe")
	writeTestFile(t, filepath.Join(relRoot, "app", "index.html"), "<html>SPA</html>")
	writeTestFile(t, filepath.Join(relRoot, "web", "dist", "index.html"), "<html>SPA</html>")

	cases := []struct {
		name      string
		noBrowser bool
		webRoot   string
		exePath   string
		chdir     string // 非空时先切到该目录，用来构造相对路径的 WebDist
		wantOpen  bool
		wantIn    string // 不打开时 reason 必须包含的片段；打开时要求 reason 为空
	}{
		{
			name: "发布包布局且有 index.html", webRoot: releaseWeb, exePath: releaseExe,
			wantOpen: true,
		},
		{
			// 发布包布局 + WebDist 正好是 <root>\app，这才是安装包该有的唯一形态。
			name: "发布包布局且 WebDist 就是 <root>\\app", webRoot: releaseWeb, exePath: releaseExe,
			wantOpen: true,
		},
		{
			// 本次要堵的第二个漏网场景：布局像发布包，界面却是仓库里的 web\dist。
			name: "发布包布局但 WebDist 指向仓库 web\\dist", webRoot: binWeb, exePath: binExe,
			wantOpen: false, wantIn: "静态目录",
		},
		{
			name: "WebDist 是相对路径 web\\dist", webRoot: filepath.Join("web", "dist"), exePath: relExe,
			chdir: relRoot, wantOpen: false, wantIn: "静态目录",
		},
		{
			name: "WebDist 是相对路径 app 也认", webRoot: "app", exePath: relExe,
			chdir: relRoot, wantOpen: true,
		},
		{
			// 这条就是本次要堵的漏网场景：源码布局下有 web\dist，以前照样弹浏览器。
			name: "源码布局（bin，无 TermDeck.exe）", webRoot: srcWeb, exePath: srcExe,
			wantOpen: false, wantIn: "非发布包布局",
		},
		{
			name: "go run 临时目录布局", webRoot: srcWeb, exePath: filepath.Join(os.TempDir(), "go-build123", "termdeck.exe"),
			wantOpen: false, wantIn: "非发布包布局",
		},
		{
			name: "core 下但根目录缺 TermDeck.exe", webRoot: orphanWeb, exePath: orphanExe,
			wantOpen: false, wantIn: "非发布包布局",
		},
		{
			name: "发布包布局但 index.html 缺失", webRoot: noIndexWeb, exePath: noIndexExe,
			wantOpen: false, wantIn: "index.html",
		},
		{
			name: "取不到可执行文件路径", webRoot: releaseWeb, exePath: "",
			wantOpen: false, wantIn: "非发布包布局",
		},
		{
			name: "设置 NO_BROWSER 且有前端", noBrowser: true, webRoot: releaseWeb, exePath: releaseExe,
			wantOpen: false, wantIn: "TERMDECK_NO_BROWSER",
		},
		{
			name: "设置 NO_BROWSER 且缺前端", noBrowser: true, webRoot: unbuilt, exePath: releaseExe,
			wantOpen: false, wantIn: "TERMDECK_NO_BROWSER",
		},
		{
			name: "设置 NO_BROWSER 且源码布局", noBrowser: true, webRoot: srcWeb, exePath: srcExe,
			wantOpen: false, wantIn: "TERMDECK_NO_BROWSER",
		},
		{
			name: "webRoot 为空", webRoot: "", exePath: releaseExe,
			wantOpen: false, wantIn: "WebDist",
		},
		{
			name: "webRoot 不存在", webRoot: missing, exePath: releaseExe,
			wantOpen: false, wantIn: "index.html",
		},
		{
			name: "index.html 是目录", webRoot: dirAsIndex, exePath: releaseExe,
			wantOpen: false, wantIn: "index.html",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if tc.chdir != "" {
				t.Chdir(tc.chdir)
			}
			// 畸形输入也绝不能 panic：这里不加 recover，panic 直接判失败。
			open, reason := shouldAutoOpenBrowser(tc.noBrowser, tc.webRoot, tc.exePath)
			if open != tc.wantOpen {
				t.Fatalf("open = %v, want %v (reason=%q)", open, tc.wantOpen, reason)
			}
			if tc.wantOpen {
				if reason != "" {
					t.Fatalf("打开时不应给原因，got %q", reason)
				}
				return
			}
			if reason == "" {
				t.Fatal("不打开时必须说明原因")
			}
			if !strings.Contains(reason, tc.wantIn) {
				t.Fatalf("reason = %q, 缺少片段 %q", reason, tc.wantIn)
			}
		})
	}
}

// TestShouldAutoOpenBrowserCaseInsensitiveWebDist Windows 上 <root>\App 与 <root>\app 是同一个目录。
func TestShouldAutoOpenBrowserCaseInsensitiveWebDist(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("只有 Windows 路径大小写不敏感")
	}
	exePath, webRoot := releaseLayout(t, true)
	open, reason := shouldAutoOpenBrowser(false, strings.ToUpper(webRoot), exePath)
	if !open {
		t.Fatalf("大小写不同的 app 目录仍应算同一个，reason = %q", reason)
	}
	if reason != "" {
		t.Fatalf("打开时不应给原因，got %q", reason)
	}
}

// TestShouldAutoOpenBrowserRealLayouts 复刻真实启动链路，锁住两种布局的结论：
// 安装包（启动器注入 TERMDECK_WEB=<root>\app）会打开；bin 布局（直接在仓库里跑 bin\core\termdeck-core.exe
// ，WebDist 仍是相对的 web/dist）不会打开。这里只算判定结果，不启动任何进程。
func TestShouldAutoOpenBrowserRealLayouts(t *testing.T) {
	// 安装包：<root>\TermDeck.exe + <root>\core\<engine> + <root>\app\index.html，
	// 启动器按 resolveLayout 的结果注入 TERMDECK_WEB。
	installRoot := t.TempDir()
	writeTestFile(t, filepath.Join(installRoot, "TermDeck.exe"), "launcher-binary")
	installExe := filepath.Join(installRoot, "core", "termdeck-core.exe")
	writeTestFile(t, filepath.Join(installRoot, "app", "index.html"), "<html>SPA</html>")
	installEnv := map[string]string{
		"TERMDECK_WEB":        filepath.Join(installRoot, "app"),
		"TERMDECK_DATA_DIR":   filepath.Join(installRoot, "data"),
		"TERMDECK_LOCAL_ROOT": filepath.Join(installRoot, "data", "local"),
	}
	// config.Load() 等价物：默认值 + 环境变量覆盖（这里用显式映射代替进程环境，避免受宿主环境影响）。
	installCfg := config.Default()
	installCfg.DBPath = filepath.Join(installEnv["TERMDECK_DATA_DIR"], "termdeck.db")
	installCfg.WebDist = installEnv["TERMDECK_WEB"]
	installCfg.LocalRoot = installEnv["TERMDECK_LOCAL_ROOT"]
	installCfg = config.PortableLayout(installCfg, filepath.Dir(installExe),
		func(k string) string { return installEnv[k] }, fileExists)
	if installCfg.WebDist != installEnv["TERMDECK_WEB"] {
		t.Fatalf("安装包 WebDist = %q, want 启动器注入的 %q", installCfg.WebDist, installEnv["TERMDECK_WEB"])
	}
	if open, reason := shouldAutoOpenBrowser(false, installCfg.WebDist, installExe); !open {
		t.Fatalf("安装包布局应自动打开浏览器，reason = %q", reason)
	}

	// bin 布局：脚本只产出 bin\TermDeck.exe + bin\core\<engine>，没有 bin\app；
	// 在仓库根直接跑引擎时 WebDist 还是相对的 web/dist（仓库里那份），前端找得到但目录不对。
	binRoot := t.TempDir()
	writeTestFile(t, filepath.Join(binRoot, "TermDeck.exe"), "launcher-binary")
	binExe := filepath.Join(binRoot, "core", "termdeck-core.exe")
	writeTestFile(t, filepath.Join(binRoot, "web", "dist", "index.html"), "<html>SPA</html>")
	binCfg := config.PortableLayout(config.Default(), filepath.Dir(binExe),
		func(string) string { return "" }, fileExists)
	if binCfg.WebDist != config.Default().WebDist {
		t.Fatalf("bin 布局 WebDist 应保持默认相对路径，got %q", binCfg.WebDist)
	}
	t.Chdir(binRoot)
	open, reason := shouldAutoOpenBrowser(false, binCfg.WebDist, binExe)
	if open {
		t.Fatal("bin 布局不得自动打开浏览器")
	}
	if !strings.Contains(reason, "静态目录") {
		t.Fatalf("reason = %q, 应指出静态目录不对", reason)
	}
}

// TestSameInstallPath 目录相等判定：绝对化 + Clean + Windows 忽略大小写；畸形输入不能误判为相等。
func TestSameInstallPath(t *testing.T) {
	root := t.TempDir()
	if !sameInstallPath(filepath.Join(root, "app"), filepath.Join(root, "app")) {
		t.Fatal("同一路径应判定相等")
	}
	// 尾部分隔符、. 段落不影响结论。
	if !sameInstallPath(filepath.Join(root, "app", ".", ""), filepath.Join(root, ".", "app")) {
		t.Fatal("Clean 后相同应判定相等")
	}
	if sameInstallPath(filepath.Join(root, "app"), filepath.Join(root, "web", "dist")) {
		t.Fatal("不同目录不得判定相等")
	}
	if sameInstallPath("", filepath.Join(root, "app")) {
		t.Fatal("空路径不得判定相等")
	}
	// 相对路径按当前工作目录解析后应与绝对路径相等。
	t.Chdir(root)
	if !sameInstallPath("app", filepath.Join(root, "app")) {
		t.Fatal("相对路径应解析成同一个目录")
	}
}

// TestShouldAutoOpenBrowserReasonMentionsIndexPath 提示语要能让开发者直接找到缺的东西。
func TestShouldAutoOpenBrowserReasonMentionsIndexPath(t *testing.T) {
	exePath, _ := releaseLayout(t, false)
	root := t.TempDir()
	_, reason := shouldAutoOpenBrowser(false, root, exePath)
	want := filepath.Join(root, "index.html")
	if !strings.Contains(reason, want) {
		t.Fatalf("reason = %q, want 包含 %q", reason, want)
	}
}

// TestShouldAutoOpenBrowserReasonMentionsAppDir 静态目录不对时，提示语要同时给出现用目录与应有目录。
func TestShouldAutoOpenBrowserReasonMentionsAppDir(t *testing.T) {
	exePath, webRoot := binLayout(t)
	_, reason := shouldAutoOpenBrowser(false, webRoot, exePath)
	want := filepath.Join(filepath.Dir(filepath.Dir(exePath)), "app")
	for _, frag := range []string{"静态目录", webRoot, want} {
		if !strings.Contains(reason, frag) {
			t.Fatalf("reason = %q, 缺少片段 %q", reason, frag)
		}
	}
}

// TestBrowserSkipNotice 显式关闭要保持沉默；其它原因必须打印一行并带访问地址。
func TestBrowserSkipNotice(t *testing.T) {
	const url = "http://127.0.0.1:49467/?token=abc"
	if got := browserSkipNotice(true, "已设置 TERMDECK_NO_BROWSER，按配置跳过自动打开浏览器", url); got != "" {
		t.Fatalf("显式设置 NO_BROWSER 时应保持沉默，got %q", got)
	}
	cases := []struct {
		name   string
		reason string
		wantIn []string
	}{
		{
			name:   "非发布包布局",
			reason: "非发布包布局（缺少 TermDeck.exe 或不在 core\\ 下），已跳过自动打开浏览器",
			wantIn: []string{"非发布包布局", url},
		},
		{
			name:   "缺少前端产物",
			reason: `未找到前端构建产物（F:\repo\web\dist\index.html），已跳过自动打开浏览器`,
			wantIn: []string{"index.html", url},
		},
		{
			// bin 布局要让人一眼看出「静态目录不对」，而不是以为前端没构建。
			name:   "静态目录不是安装包 app 目录",
			reason: `静态目录不是安装包的 app\ 目录（当前 web/dist，应为 D:\TermDeck\app），已跳过自动打开浏览器`,
			wantIn: []string{"静态目录", "app\\", url},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := browserSkipNotice(false, tc.reason, url)
			for _, frag := range tc.wantIn {
				if !strings.Contains(got, frag) {
					t.Fatalf("notice = %q, 缺少片段 %q", got, frag)
				}
			}
		})
	}
}

// TestReleaseRoot 布局判定本身的行为：只认 <root>\core\<engine> 且根目录有 TermDeck.exe。
func TestReleaseRoot(t *testing.T) {
	root := t.TempDir()
	writeTestFile(t, filepath.Join(root, "TermDeck.exe"), "launcher-binary")
	if got := releaseRoot(filepath.Join(root, "core", "termdeck-core.exe")); got != root {
		t.Fatalf("releaseRoot = %q, want %q", got, root)
	}
	// core 目录大小写不同也应承认（Windows 路径不敏感）。
	upper := t.TempDir()
	writeTestFile(t, filepath.Join(upper, "TermDeck.exe"), "launcher-binary")
	if got := releaseRoot(filepath.Join(upper, "Core", "termdeck-core.exe")); got != upper {
		t.Fatalf("releaseRoot(Core) = %q, want %q", got, upper)
	}
	// 引擎直接摆在根目录、或只有 core 没 TermDeck.exe，都不算发布包。
	if got := releaseRoot(filepath.Join(root, "termdeck-core.exe")); got != "" {
		t.Fatalf("根目录引擎不应算发布包，got %q", got)
	}
	bare := t.TempDir()
	if got := releaseRoot(filepath.Join(bare, "core", "termdeck-core.exe")); got != "" {
		t.Fatalf("缺 TermDeck.exe 不应算发布包，got %q", got)
	}
	if got := releaseRoot(""); got != "" {
		t.Fatalf("空路径不应算发布包，got %q", got)
	}
}
