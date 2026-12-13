// Package config 负责加载 TermDeck 后端运行参数。
// 注意事项：遵循 AGENTS.md > skills/ > 文件头注释。
// 雷点：所有可配置项必须有安全默认值；监听地址默认只绑回环，避免误暴露到局域网。
package config

import (
	"net"
	"os"
	"path/filepath"
	"strings"
)

// Config 是后端进程的全部外部配置。
type Config struct {
	// Listen 形如 "127.0.0.1:49467"。
	Listen string
	// DBPath 是 SQLite 文件路径；目录不存在时由启动流程创建。
	DBPath string
	// WebDist 是前端构建产物目录，为空表示前端未构建。
	WebDist string
	// LogLevel 取 debug/info/warn/error。
	LogLevel string
	// LocalRoot confines all server-side local file operations.
	LocalRoot string
	// UpdateFeed 是「检测更新」查询的发布源，默认取项目自己的 GitHub Releases；
	// 分支/内网部署可用 TERMDECK_UPDATE_FEED 指向自己的清单地址。
	UpdateFeed string
}

// Default 返回安全默认值：仅监听回环地址。
func Default() Config {
	return Config{
		Listen:     "127.0.0.1:49467",
		DBPath:     "data/termdeck.db",
		WebDist:    "web/dist",
		LogLevel:   "info",
		LocalRoot:  "data/local",
		UpdateFeed: "",
	}
}

// Load 在默认值之上叠加环境变量覆盖。
func Load() Config {
	cfg := Default()
	if v := strings.TrimSpace(os.Getenv("TERMDECK_DATA_DIR")); v != "" {
		cfg.DBPath = filepath.Join(v, "termdeck.db")
	}
	if v := strings.TrimSpace(os.Getenv("TERMDECK_LISTEN")); v != "" {
		cfg.Listen = v
	}
	if v := strings.TrimSpace(os.Getenv("TERMDECK_DB")); v != "" {
		cfg.DBPath = v
	}
	if v := strings.TrimSpace(os.Getenv("TERMDECK_WEB")); v != "" {
		cfg.WebDist = v
	}
	if v := strings.TrimSpace(os.Getenv("TERMDECK_LOG_LEVEL")); v != "" {
		cfg.LogLevel = v
	}
	if v := strings.TrimSpace(os.Getenv("TERMDECK_LOCAL_ROOT")); v != "" {
		cfg.LocalRoot = v
	}
	if v := strings.TrimSpace(os.Getenv("TERMDECK_UPDATE_FEED")); v != "" {
		cfg.UpdateFeed = v
	}
	return cfg
}

// HostPort 拆分监听地址，便于日志与权限检查。
func (c Config) HostPort() (host, port string) {
	h, p, err := net.SplitHostPort(c.Listen)
	if err != nil {
		return c.Listen, ""
	}
	return h, p
}

// IsLoopback 报告监听地址是否仅限本机访问。
func (c Config) IsLoopback() bool {
	host, _ := c.HostPort()
	if host == "" {
		return false
	}
	if host == "localhost" {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}
