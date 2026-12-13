// launcher_test 覆盖发行包目录结构校验：缺引擎或缺界面时必须在启动前停住。
// 注意事项：遵循 AGENTS.md > skills/ > 文件头注释。
package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// makePackage 造一个最小发行包目录，返回根目录。
func makePackage(t *testing.T, withCore, withApp bool) string {
	t.Helper()
	root := t.TempDir()
	if withCore {
		dir := filepath.Join(root, "core")
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, coreName()), []byte("stub"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if withApp {
		dir := filepath.Join(root, "app")
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "index.html"), []byte("<html></html>"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

func TestResolveLayoutOK(t *testing.T) {
	root := makePackage(t, true, true)
	core, app, err := resolveLayout(root)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if want := filepath.Join(root, "core", coreName()); core != want {
		t.Fatalf("core = %q, want %q", core, want)
	}
	if want := filepath.Join(root, "app"); app != want {
		t.Fatalf("app = %q, want %q", app, want)
	}
}

func TestResolveLayoutMissingCore(t *testing.T) {
	root := makePackage(t, false, true)
	_, _, err := resolveLayout(root)
	if err == nil || !strings.Contains(err.Error(), "core") {
		t.Fatalf("expect missing-core error, got %v", err)
	}
}

func TestResolveLayoutMissingApp(t *testing.T) {
	root := makePackage(t, true, false)
	_, _, err := resolveLayout(root)
	if err == nil || !strings.Contains(err.Error(), "app") {
		t.Fatalf("expect missing-app error, got %v", err)
	}
}

func TestSetDefaultKeepsExistingValue(t *testing.T) {
	t.Setenv("TERMDECK_WEB", `D:\custom\web`)
	setDefault("TERMDECK_WEB", `C:\should\not\win`)
	if got := os.Getenv("TERMDECK_WEB"); got != `D:\custom\web` {
		t.Fatalf("explicit env must win, got %q", got)
	}
	// 未设置的键会被填上
	os.Unsetenv("TERMDECK_LOCAL_ROOT")
	setDefault("TERMDECK_LOCAL_ROOT", `C:\pkg\data\local`)
	if got := os.Getenv("TERMDECK_LOCAL_ROOT"); got != `C:\pkg\data\local` {
		t.Fatalf("default not applied, got %q", got)
	}
}
