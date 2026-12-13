// portable_test.go 覆盖便携发行包布局的路径锚定与环境变量优先级。
// 注意事项：遵循 AGENTS.md > skills/ > 文件头注释。
package config

import (
	"path/filepath"
	"testing"
)

func TestPortableLayoutAnchorsToExeDir(t *testing.T) {
	exeDir := filepath.Join("D:", "Tools", "TermDeck")
	hasIndex := func(p string) bool { return p == filepath.Join(exeDir, "app", "index.html") }
	empty := func(string) string { return "" }

	got := PortableLayout(Default(), exeDir, empty, hasIndex)

	if want := filepath.Join(exeDir, "data", "termdeck.db"); got.DBPath != want {
		t.Fatalf("DBPath = %q, want %q", got.DBPath, want)
	}
	if want := filepath.Join(exeDir, "app"); got.WebDist != want {
		t.Fatalf("WebDist = %q, want %q", got.WebDist, want)
	}
	if want := filepath.Join(exeDir, "data", "local"); got.LocalRoot != want {
		t.Fatalf("LocalRoot = %q, want %q", got.LocalRoot, want)
	}
	if got.Listen != Default().Listen {
		t.Fatalf("Listen must not change: %q", got.Listen)
	}
}

func TestPortableLayoutIgnoresDevTree(t *testing.T) {
	// 仓库内开发布局没有 app/index.html，必须完全不动配置。
	got := PortableLayout(Default(), `F:\repo`, func(string) string { return "" }, func(string) bool { return false })
	if got != Default() {
		t.Fatalf("dev tree must keep defaults, got %+v", got)
	}
}

func TestPortableLayoutRespectsExplicitEnv(t *testing.T) {
	// 生产调用顺序是 Load()（已叠加环境变量）→ PortableLayout；显式设置过的路径必须原样保留。
	exeDir := filepath.Join("C:", "Apps", "TermDeck")
	cfg := Config{
		Listen:    Default().Listen,
		DBPath:    filepath.Join(`E:\data`, "termdeck.db"),
		WebDist:   `E:\web`,
		LogLevel:  "info",
		LocalRoot: `E:\local`,
	}
	env := map[string]string{
		"TERMDECK_DATA_DIR":   `E:\data`,
		"TERMDECK_WEB":        `E:\web`,
		"TERMDECK_LOCAL_ROOT": `E:\local`,
	}
	getenv := func(k string) string { return env[k] }

	got := PortableLayout(cfg, exeDir, getenv, func(string) bool { return true })

	if got != cfg {
		t.Fatalf("explicit env must win, got %+v", got)
	}
}

func TestPortableLayoutExplicitDBWins(t *testing.T) {
	exeDir := filepath.Join("C:", "Apps", "TermDeck")
	getenv := func(k string) string {
		if k == "TERMDECK_DB" {
			return `E:\db.sqlite`
		}
		return ""
	}
	got := PortableLayout(Default(), exeDir, getenv, func(string) bool { return true })
	if got.DBPath != Default().DBPath {
		t.Fatalf("explicit TERMDECK_DB must win, DBPath = %q", got.DBPath)
	}
}

func TestPortableLayoutEmptyExeDir(t *testing.T) {
	got := PortableLayout(Default(), "", func(string) string { return "" }, func(string) bool { return true })
	if got != Default() {
		t.Fatalf("empty exeDir must keep defaults, got %+v", got)
	}
}
