// termdeck 是 TermDeck 后端入口：加载配置、装配依赖、启动 HTTP 服务并处理优雅退出。
// 注意事项：遵循 AGENTS.md > skills/ > 文件头注释。
// 雷点：本文件只做装配，不写业务逻辑；新增依赖一律在 New(...) 处注入，便于测试替换。
package main

import (
	"bufio"
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"syscall"
	"time"

	"termdeck/internal/api"
	"termdeck/internal/auth"
	"termdeck/internal/config"
	"termdeck/internal/session"
	"termdeck/internal/store"
	"termdeck/internal/vault"
)

func main() {
	cfg := config.Load()
	cfg = config.PortableLayout(cfg, executableDir(), os.Getenv, fileExists)
	log := newLogger(cfg.LogLevel)
	initConsole()

	if !cfg.IsLoopback() {
		log.Warn("监听地址不是回环，若为公网部署请务必启用 HTTPS", "listen", cfg.Listen)
	}

	st, err := store.Open(cfg.DBPath)
	if err != nil {
		fatal(log, "数据库初始化失败，请确认数据目录可写", err)
	}
	defer st.Close()
	if err = st.InvalidateAllAuthSessions(context.Background()); err != nil {
		fatal(log, "启动登录态作废失败，拒绝启动", err)
	}
	log.Info("启动时已作废全部登录态，请重新登录解锁保险库")
	dataDir := filepath.Dir(cfg.DBPath)
	if v := os.Getenv("TERMDECK_DATA_DIR"); v != "" {
		dataDir = v
	}
	v := vault.New(filepath.Join(dataDir, "vault.key"))
	defer v.Lock()
	a := auth.New(st, v)
	if err := initializeAdmin(a, v, dataDir); err != nil {
		fatal(log, "管理员初始化失败", err)
	}
	repo := session.NewSQLiteRepo(st, v)
	srv := api.New(cfg, repo, a, st, log)
	defer srv.Close()
	if err = srv.SetVault(v); err != nil {
		fatal(log, "保险库策略初始化失败", err)
	}
	if err = srv.InitializeFiles(); err != nil {
		fatal(log, "本地文件根初始化失败，请检查 TERMDECK_LOCAL_ROOT 指向的目录", err)
	}
	cleanupStop := make(chan struct{})
	defer close(cleanupStop)
	go func() {
		ticker := time.NewTicker(time.Minute)
		defer ticker.Stop()
		for {
			select {
			case <-ticker.C:
				if err := a.Cleanup(); err != nil {
					log.Error("登录态清理失败")
				}
			case <-cleanupStop:
				return
			}
		}
	}()

	httpSrv := &http.Server{
		Addr:              cfg.Listen,
		Handler:           srv.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       120 * time.Second,
	}

	// 先显式监听，端口冲突时才能给出可读的中文提示，而不是只留一行日志。
	ln, actual, err := bindListen(cfg.Listen, os.Getenv("TERMDECK_LISTEN") == "")
	if err != nil {
		fatal(log, "端口无法监听：设置环境变量 TERMDECK_LISTEN 换一个端口（例如 127.0.0.1:49500）后重试", err)
	}
	if actual != cfg.Listen {
		log.Warn("默认端口被占用，已改用其它端口", "wanted", cfg.Listen, "using", actual)
	}
	cfg.Listen = actual
	log.Info("TermDeck 后端启动", "listen", cfg.Listen, "version", api.Version, "webDist", cfg.WebDist, "dataDir", dataDir)
	log.Info("启动令牌门禁", "enabled", srv.TokenGateEnabled(), "reason", srv.TokenGateReason())

	go func() {
		if err := httpSrv.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
			fatal(log, "HTTP 服务异常退出", err)
		}
	}()

	// 启动器替换完组件只删 pending.json：安装包残留与过期的说明文档由新引擎自己收尾。
	// 必须放在监听器起来之后，且是异步的——收尾失败只记日志，不影响这次启动。
	srv.StartUpdateCleanup()

	announce(cfg, srv, log)

	stop := make(chan os.Signal, 1)
	signal.Notify(stop, os.Interrupt, syscall.SIGTERM)
	// 两条退出路径共用一个优雅关闭：Ctrl+C/关窗口，或「应用更新」后引擎必须自己退出去让启动器替换组件。
	select {
	case <-stop:
		log.Info("收到退出信号，开始优雅关闭")
	case <-srv.ExitRequested():
		log.Info("更新已准备好，引擎退出以便启动器替换组件")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := httpSrv.Shutdown(ctx); err != nil {
		log.Error("优雅关闭失败", "err", err)
	}
}

// executableDir 返回运行中可执行文件所在目录；失败时返回空串，配置保持原样。
func executableDir() string {
	p, err := os.Executable()
	if err != nil {
		return ""
	}
	return filepath.Dir(p)
}

// nextListenAddrs 给出候选监听地址：首选原地址，必要时再试相邻端口。
//
// 雷点：只有用户没有显式指定 TERMDECK_LISTEN 时才允许顺延端口；
// 用户指定过端口就必须按他的来，不能悄悄换掉。
func nextListenAddrs(listen string, allowFallback bool) []string {
	addrs := []string{listen}
	if !allowFallback {
		return addrs
	}
	host, port, err := net.SplitHostPort(listen)
	if err != nil {
		return addrs
	}
	base, convErr := strconv.Atoi(port)
	if convErr != nil {
		return addrs
	}
	for i := 1; i <= 9; i++ {
		addrs = append(addrs, net.JoinHostPort(host, strconv.Itoa(base+i)))
	}
	return addrs
}

// bindListen 依次尝试候选地址，返回已建立的监听器与实际地址。
func bindListen(listen string, allowFallback bool) (net.Listener, string, error) {
	var lastErr error
	for _, addr := range nextListenAddrs(listen, allowFallback) {
		ln, err := net.Listen("tcp", addr)
		if err == nil {
			return ln, addr, nil
		}
		lastErr = err
	}
	return nil, listen, lastErr
}

// fileExists 报告路径是否为已存在的文件（目录不算）。
func fileExists(p string) bool {
	fi, err := os.Stat(p)
	return err == nil && !fi.IsDir()
}

// announce 打印面向使用者的就绪信息，并按需自动打开浏览器。
//
// 雷点：TERMDECK_NO_BROWSER 必须能关掉自动打开——开发期反复重启时浏览器会一直弹。
// 雷点：静态根下没有 index.html（前端未构建，例如直接用 bin\ 或临时目录开发）时也不能自动打开，
// 否则每次重启都弹一个「前端尚未构建」的兜底页；此时只提示并保留访问地址供手动打开。
func announce(cfg config.Config, srv *api.Server, log *slog.Logger) {
	url := srv.LaunchURL()
	fmt.Println()
	fmt.Println("  TermDeck " + api.Version + " 已启动")
	if srv.TokenGateEnabled() {
		fmt.Println("  访问地址（含本次启动的访问令牌，重启后失效）：")
	} else {
		fmt.Println("  访问地址：")
	}
	fmt.Println("  " + url)
	fmt.Println("  关闭此窗口即停止服务（已连接的远端会话会断开）")
	fmt.Println("  数据目录：" + filepath.Dir(cfg.DBPath))
	fmt.Println()
	noBrowser := os.Getenv("TERMDECK_NO_BROWSER") != ""
	open, reason := shouldAutoOpenBrowser(noBrowser, cfg.WebDist)
	if !open {
		// 用户显式关掉浏览器时保持安静；只有「前端没构建」才提示一句，说明为什么没弹。
		if !noBrowser {
			fmt.Println("  " + reason + "；后端仍在 " + url + " 提供服务，需要界面时手动打开上面的地址")
		}
		return
	}
	if err := openBrowser(url); err != nil {
		log.Warn("自动打开浏览器失败，请手动访问上面的地址", "err", err)
	}
}

// shouldAutoOpenBrowser 判断启动后是否自动打开浏览器，并给出不打开时的原因说明。
//
// 两个条件取「或」：显式设置 TERMDECK_NO_BROWSER，或静态根下没有 index.html（前端未构建）。
// webRoot 为空、路径不存在、index.html 是目录都按「前端未构建」处理，绝不 panic。
func shouldAutoOpenBrowser(noBrowser bool, webRoot string) (open bool, reason string) {
	if noBrowser {
		return false, "已设置 TERMDECK_NO_BROWSER，按配置跳过自动打开浏览器"
	}
	if webRoot == "" {
		return false, "前端构建目录未配置（WebDist 为空），已跳过自动打开浏览器"
	}
	index := filepath.Join(webRoot, "index.html")
	if !fileExists(index) {
		return false, fmt.Sprintf("未找到前端构建产物（%s），已跳过自动打开浏览器", index)
	}
	return true, ""
}

// fatal 打印启动失败原因后退出；双击启动时窗口不会立刻消失，便于看清原因。
func fatal(log *slog.Logger, msg string, err error) {
	if err != nil {
		log.Error(msg, "err", err)
	} else {
		log.Error(msg)
	}
	if os.Getenv("TERMDECK_NO_PAUSE") == "" && stdinIsConsole() {
		fmt.Fprintln(os.Stderr, "\n按回车键关闭窗口…")
		_, _ = bufio.NewReader(os.Stdin).ReadString('\n')
	}
	os.Exit(1)
}

// initializeAdmin creates the first administrator and wraps the vault master key.
func initializeAdmin(a *auth.Service, v *vault.FileVault, dataDir string) error {
	n, err := a.CountUsers()
	if err != nil || n > 0 {
		return err
	}
	username := os.Getenv("TERMDECK_ADMIN_USER")
	if username == "" {
		username = "admin"
	}
	password := os.Getenv("TERMDECK_ADMIN_PASSWORD")
	generated := password == ""
	if generated {
		raw := make([]byte, 15)
		if _, err = rand.Read(raw); err != nil {
			return err
		}
		password = base64.RawURLEncoding.EncodeToString(raw)
	}
	if err = v.Initialize(password); err != nil {
		return err
	}
	if generated {
		if err = os.MkdirAll(dataDir, 0700); err != nil {
			return err
		}
		f, e := os.OpenFile(filepath.Join(dataDir, "initial-admin.txt"), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
		if e != nil {
			return e
		}
		_, err = fmt.Fprintf(f, "username: %s\npassword: %s\n", username, password)
		closeErr := f.Close()
		if err != nil {
			return err
		}
		if closeErr != nil {
			return closeErr
		}
	}
	if _, err = a.CreateUser(username, password, "admin", false); err != nil {
		return err
	}
	// Direct terminal output only; never pass the password to the structured logger.
	if generated {
		fmt.Printf("\n  初始管理员账号：%s\n  初始口令：%s\n  登录后请立即修改口令，并删除 data\\initial-admin.txt。\n\n", username, password)
	}
	return nil
}

// newLogger 按级别构造结构化日志。
func newLogger(level string) *slog.Logger {
	var lv slog.Level
	switch level {
	case "debug":
		lv = slog.LevelDebug
	case "warn":
		lv = slog.LevelWarn
	case "error":
		lv = slog.LevelError
	default:
		lv = slog.LevelInfo
	}
	return slog.New(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{Level: lv}))
}
