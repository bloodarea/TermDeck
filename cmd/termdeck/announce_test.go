// shouldAutoOpenBrowser 的判定测试：前端未构建或显式关闭时都不得自动弹浏览器。
// 注意事项：遵循 AGENTS.md > skills/ > 文件头注释。
package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestShouldAutoOpenBrowser 表驱动覆盖四种输入：有产物、缺产物、显式关闭、路径不可用。
func TestShouldAutoOpenBrowser(t *testing.T) {
	built := t.TempDir()
	if err := os.WriteFile(filepath.Join(built, "index.html"), []byte("<html>SPA</html>"), 0o600); err != nil {
		t.Fatal(err)
	}
	// 目录存在但前端没构建：开发期用 bin\ 或临时目录启动就是这种情况。
	unbuilt := t.TempDir()
	// index.html 是目录这种畸形布局也不能当成产物。
	dirAsIndex := t.TempDir()
	if err := os.Mkdir(filepath.Join(dirAsIndex, "index.html"), 0o700); err != nil {
		t.Fatal(err)
	}
	missing := filepath.Join(t.TempDir(), "app")

	cases := []struct {
		name      string
		noBrowser bool
		webRoot   string
		wantOpen  bool
		wantIn    string // 不打开时 reason 必须包含的片段；打开时要求 reason 为空
	}{
		{name: "已构建且未设置 NO_BROWSER", noBrowser: false, webRoot: built, wantOpen: true},
		{name: "缺 index.html", noBrowser: false, webRoot: unbuilt, wantOpen: false, wantIn: "index.html"},
		{name: "设置 NO_BROWSER 且有产物", noBrowser: true, webRoot: built, wantOpen: false, wantIn: "TERMDECK_NO_BROWSER"},
		{name: "设置 NO_BROWSER 且缺产物", noBrowser: true, webRoot: unbuilt, wantOpen: false, wantIn: "TERMDECK_NO_BROWSER"},
		{name: "webRoot 为空", noBrowser: false, webRoot: "", wantOpen: false, wantIn: "WebDist"},
		{name: "webRoot 不存在", noBrowser: false, webRoot: missing, wantOpen: false, wantIn: "index.html"},
		{name: "index.html 是目录", noBrowser: false, webRoot: dirAsIndex, wantOpen: false, wantIn: "index.html"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			open, reason := shouldAutoOpenBrowser(tc.noBrowser, tc.webRoot)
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

// TestShouldAutoOpenBrowserReasonMentionsIndexPath 提示语要能让开发者直接找到缺的东西。
func TestShouldAutoOpenBrowserReasonMentionsIndexPath(t *testing.T) {
	root := t.TempDir()
	_, reason := shouldAutoOpenBrowser(false, root)
	want := filepath.Join(root, "index.html")
	if !strings.Contains(reason, want) {
		t.Fatalf("reason = %q, want 包含 %q", reason, want)
	}
}
