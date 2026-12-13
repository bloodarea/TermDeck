// portable.go 负责识别「便携发行包」目录布局，并把数据目录与界面目录锚定到 exe 所在位置。
// 注意事项：遵循 AGENTS.md > skills/ > 文件头注释。
// 雷点：
//  1. 只有 exe 同级存在 app/index.html 时才认定为发行包；仓库内开发（web/dist）行为不得改变。
//  2. 任何显式环境变量都优先于便携布局，用户设置过的路径绝不被覆盖。
//  3. 发行包必须能从任意工作目录双击启动，因此这里只用 exe 目录做基准，不看 os.Getwd()。
package config

import (
	"os"
	"path/filepath"
)

// PortableLayout 在检测到发行包布局时返回锚定到 exeDir 的配置副本。
// exeDir 为空、缺少 app/index.html、或对应环境变量已显式设置时，对应字段保持原值。
func PortableLayout(cfg Config, exeDir string, getenv func(string) string, fileExists func(string) bool) Config {
	if exeDir == "" || fileExists == nil {
		return cfg
	}
	if !fileExists(filepath.Join(exeDir, "app", "index.html")) {
		return cfg
	}
	if getenv == nil {
		getenv = os.Getenv
	}
	if getenv("TERMDECK_DB") == "" && getenv("TERMDECK_DATA_DIR") == "" {
		cfg.DBPath = filepath.Join(exeDir, "data", "termdeck.db")
	}
	if getenv("TERMDECK_WEB") == "" {
		cfg.WebDist = filepath.Join(exeDir, "app")
	}
	if getenv("TERMDECK_LOCAL_ROOT") == "" {
		cfg.LocalRoot = filepath.Join(exeDir, "data", "local")
	}
	return cfg
}
