// Configuration tests cover safe defaults and explicit environment overrides.
// 注意事项：遵循 AGENTS.md > skills/ > 文件头注释。
package config

import (
	"path/filepath"
	"testing"
)

func TestLocalRootConfig(t *testing.T) {
	t.Setenv("TERMDECK_LOCAL_ROOT", "")
	if Load().LocalRoot != "data/local" {
		t.Fatal("local root default changed")
	}
	t.Setenv("TERMDECK_LOCAL_ROOT", "custom-local")
	if Load().LocalRoot != "custom-local" {
		t.Fatal("local root override ignored")
	}
}

func TestDataDirOverride(t *testing.T) {
	t.Setenv("TERMDECK_DATA_DIR", "custom-data")
	t.Setenv("TERMDECK_DB", "")
	cfg := Load()
	if cfg.DBPath != filepath.Join("custom-data", "termdeck.db") {
		t.Fatal(cfg.DBPath)
	}
	t.Setenv("TERMDECK_DB", "explicit.db")
	if cfg = Load(); cfg.DBPath != "explicit.db" {
		t.Fatal("explicit DB must take precedence")
	}
}

func TestLoadDefaults(t *testing.T) {
	t.Setenv("TERMDECK_LISTEN", "")
	t.Setenv("TERMDECK_DB", "")
	t.Setenv("TERMDECK_WEB", "")

	cfg := Load()
	if cfg.Listen != "127.0.0.1:49467" {
		t.Fatalf("默认监听地址应为回环，实际 %q", cfg.Listen)
	}
	if !cfg.IsLoopback() {
		t.Fatal("默认配置必须仅监听回环地址")
	}
}

func TestLoadEnvOverride(t *testing.T) {
	t.Setenv("TERMDECK_LISTEN", "0.0.0.0:8080")
	t.Setenv("TERMDECK_DB", "tmp/test.db")

	cfg := Load()
	if cfg.Listen != "0.0.0.0:8080" || cfg.DBPath != "tmp/test.db" {
		t.Fatalf("环境变量未生效：%+v", cfg)
	}
	if cfg.IsLoopback() {
		t.Fatal("0.0.0.0 不应被判定为回环")
	}
	host, port := cfg.HostPort()
	if host != "0.0.0.0" || port != "8080" {
		t.Fatalf("HostPort 解析错误：%q %q", host, port)
	}
}
