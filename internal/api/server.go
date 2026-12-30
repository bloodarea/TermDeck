// Package api owns HTTP routing, bounded JSON decoding and SPA fallback.
// 注意事项：遵循 AGENTS.md > skills/ > 文件头注释。
// Request bodies, query strings, headers and panic values are never logged.
package api

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"termdeck/internal/terminal"
	"time"

	"termdeck/internal/auth"
	"termdeck/internal/config"
	"termdeck/internal/monitor"
	"termdeck/internal/quickcmd"
	"termdeck/internal/session"
	sshhub "termdeck/internal/ssh"
	"termdeck/internal/store"
	"termdeck/internal/vault"
)

const Version = "0.3.0-alpha.5"

type Server struct {
	cfg         config.Config
	sessions    *session.SQLiteRepo
	auth        *auth.Service
	st          *store.Store
	log         *slog.Logger
	started     time.Time
	hub         *sshhub.Hub
	metrics     *monitor.Collector
	quick       *quickcmd.Repository
	ctx         context.Context
	cancel      context.CancelFunc
	forwards    *sshhub.Forwards
	files       fileServices
	uploads     resumeRegistry
	termMu      sync.Mutex
	terminals   map[string][]*terminal.Manager
	loginLimits *loginLimiter
	vault       *vault.FileVault
	vaultMu     sync.Mutex
	// launchToken 是本次启动的访问令牌；tokenGate 表示便捷模式的令牌门禁是否启用。
	launchToken string
	tokenGate   atomic.Bool
	// pwNoticeShown 表示本次实例是否已经提示过「当前为初始口令」。
	// 只存在于内存：引擎重启即复位，所以语义是「每个实例只提醒一次」。
	pwNoticeShown atomic.Bool
	// updateFeed 是「检测更新」的发布源（默认项目自己的 Releases，可用 TERMDECK_UPDATE_FEED 覆盖）。
	updateFeed string
	// launcherVersion 是外壳（TermDeck.exe）注入的契约版本，独立安装直接跑引擎时为空。
	launcherVersion string
	// updateRoot 是自动更新的工作根目录（默认 <dataDir>\updates）：包目录、staging 与 pending.json 都在它下面。
	// 测试会覆盖它，避免把用户数据目录写脏。
	updateRoot string
	// updateBusy 表示「准备」是否正在进行：同一时刻只允许一个下载/解压任务。
	updateBusy atomic.Bool
	// updateCheckCache 缓存最近一次「检测更新」结果（默认 60 秒）：减少对未认证 GitHub API 的请求。
	// 测试可以替换它或改它的 ttl，用来验证「过期后会重新抓取」。
	updateCheckCache *updateCheckCache
	// exitCh 在「应用更新」需要重启时关闭，main 侧与退出信号一起 select；exitOnce 保证只关一次。
	exitCh   chan struct{}
	exitOnce sync.Once

	// inputGate 保证「单终端单输入源」：别的 WS 客户端刚输入过时拒绝本次输入。
	inputGate *inputGate
	// inputAudits 是终端输入审计的异步队列，写库失败只记 warn，不反压终端 I/O。
	inputAudits *inputAuditor
	// termFactory 仅用于测试注入假通道；生产路径为 nil，走真实传输工厂。
	termFactory terminal.Factory
}

func New(cfg config.Config, repo *session.SQLiteRepo, a *auth.Service, st *store.Store, log *slog.Logger) *Server {
	if log == nil {
		log = slog.Default()
	}
	ctx, cancel := context.WithCancel(context.Background())
	s := &Server{cfg: cfg, sessions: repo, auth: a, st: st, log: log, started: time.Now(), loginLimits: newLoginLimiter(), hub: sshhub.New(repo, st), quick: quickcmd.New(st), ctx: ctx, cancel: cancel, launchToken: newLaunchToken(), updateFeed: cfg.UpdateFeed, launcherVersion: strings.TrimSpace(os.Getenv("TERMDECK_LAUNCHER_VERSION")), updateRoot: updateRootFor(cfg.DBPath), updateCheckCache: newUpdateCheckCache(updateCheckTTL), exitCh: make(chan struct{})}
	s.inputGate = newInputGate()
	if st != nil {
		if err := s.reloadPrivacyRules(ctx); err != nil {
			log.Warn("privacy rules could not be loaded; retaining current scanner")
		}
		s.inputAudits = newInputAuditor(st, log)
	}
	s.forwards = sshhub.NewForwards(s.hub, func(f sshhub.Forward) {
		_ = st.Audit(context.Background(), store.Audit{Actor: "system", Role: "system", Action: forwardAuditAction("closed", f.Type), Target: f.SessionID, Detail: map[string]any{"id": f.ID}})
	})
	s.metrics = monitor.New(func(ctx context.Context, id string) (monitor.ExecFunc, func(), error) {
		client, err := s.hub.Connect(ctx, id)
		if err != nil {
			return nil, nil, err
		}
		return func(ctx context.Context, command string) (string, error) { return sshhub.Exec(ctx, client, command) }, func() { s.hub.Release(id, client) }, nil
	})
	return s
}

// SetListen records the address actually bound by the HTTP listener. When the
// default port falls back to an adjacent port, the launch URL and token gate
// must advertise that actual address instead of the originally requested one.
// Call before serving HTTP requests or announcing the launch URL.
func (s *Server) SetListen(addr string) { s.cfg.Listen = addr }

func (s *Server) Handler() http.Handler {
	protected := s.launchTokenMiddleware(auth.RequireAuth(s.auth, http.HandlerFunc(s.protected)))
	return s.withRecover(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		limit := int64(1 << 20)
		if r.URL.Path == "/api/sessions/import" || r.URL.Path == "/api/backup/restore" {
			limit = 2 << 20
		}
		// A 1 MiB text can require six times its size when JSON-escaped.
		if r.Method == "PUT" && (r.URL.Path == "/api/local/write" || strings.HasPrefix(r.URL.Path, "/api/sessions/") && strings.HasSuffix(r.URL.Path, "/sftp/write")) {
			limit = 6*(1<<20) + 4096
		}
		// Browser uploads bound metadata separately and stream the file to SFTP.
		if r.Method != http.MethodPost || r.URL.Path != "/api/transfers/upload" {
			r.Body = http.MaxBytesReader(w, r.Body, limit)
		}
		w.Header().Set("X-Content-Type-Options", "nosniff")
		switch r.URL.Path {
		case "/api/health":
			if method(w, r, "GET") {
				s.handleHealth(w, r)
			}
			return
		case "/api/version":
			if method(w, r, "GET") {
				// 三个版本一起给：产品版本、数据库结构版本、外壳契约版本。
				// 「关于」只认这里，更新流程也只看这里，界面与脚本都不再各写一份。
				writeJSON(w, 200, map[string]any{
					"version":         Version,
					"dataVersion":     store.SchemaVersion,
					"launcherVersion": s.launcherVersion,
				})
			}
			return
		case "/api/auth/bootstrap":
			if method(w, r, "GET") {
				s.handleBootstrap(w, r)
			}
			return
		case "/api/auth/login":
			if method(w, r, "POST") {
				s.handleLogin(w, r)
			}
			return
		}
		if r.URL.Path == "/api" || strings.HasPrefix(r.URL.Path, "/api/") || r.URL.Path == "/ws" {
			protected.ServeHTTP(w, r)
			return
		}
		// 页面与静态资源同样受令牌门禁保护：没带令牌时只能看到提示页。
		s.launchTokenMiddleware(s.staticHandler()).ServeHTTP(w, r)
	}))
}
func (s *Server) protected(w http.ResponseWriter, r *http.Request) {
	switch r.URL.Path {
	case "/api/auth/me":
		if method(w, r, "GET") {
			s.handleMe(w, r)
		}
	case "/api/security/vault":
		s.handleVaultSecurity(w, r)
	case "/api/auth/unlock-recovery":
		if method(w, r, "POST") {
			s.handleRecoveryUnlock(w, r)
		}
	case "/api/auth/password":
		if method(w, r, "POST") {
			s.handlePassword(w, r)
		}
	case "/api/auth/password-notice":
		if method(w, r, "POST") {
			s.handlePasswordNoticeAck(w, r)
		}
	case "/api/update/check":
		if method(w, r, "GET") {
			s.handleUpdateCheck(w, r)
		}
	case "/api/update/prepare":
		if method(w, r, "POST") {
			s.handleUpdatePrepare(w, r)
		}
	case "/api/update/apply":
		if method(w, r, "POST") {
			s.handleUpdateApply(w, r)
		}
	case "/api/update/status":
		if method(w, r, "GET") {
			s.handleUpdateStatus(w, r)
		}
	case "/api/auth/logout":
		if method(w, r, "POST") {
			s.handleLogout(w, r)
		}
	case "/api/auth/agent-token":
		if method(w, r, "POST") {
			p, _ := auth.FromContext(r.Context())
			if auth.CheckAdmin(p) != nil {
				writeErr(w, 403, "forbidden", "权限不足")
				return
			}
			writeErr(w, 501, "not_implemented", "Agent 令牌将在后续轮次开放")
		}
	case "/api/preferences":
		s.handlePreferences(w, r)
	case "/api/audit":
		if method(w, r, "GET") {
			s.handleAudit(w, r)
		}
	case "/ws":
		if method(w, r, "GET") {
			s.handleWS(w, r)
		}
	default:
		if r.URL.Path == "/api/privacy/rules" || strings.HasPrefix(r.URL.Path, "/api/privacy/rules/") {
			s.handlePrivacyRules(w, r)
			return
		}
		if r.URL.Path == "/api/quick-commands" || strings.HasPrefix(r.URL.Path, "/api/quick-commands/") {
			s.handleQuickCommands(w, r)
			return
		}
		if s.handleRound6(w, r) || s.handleAdvancedRoute(w, r) || s.handleFileRoute(w, r) || s.handleTransferRoute(w, r) {
			return
		}
		if s.handleMetricsRoute(w, r) {
			return
		}
		if r.URL.Path == "/api/sessions" || strings.HasPrefix(r.URL.Path, "/api/sessions/") {
			s.handleSessions(w, r)
		} else {
			writeErr(w, 404, "not_found", "接口不存在")
		}
	}
}
func method(w http.ResponseWriter, r *http.Request, want string) bool {
	if r.Method != want {
		w.Header().Set("Allow", want)
		writeErr(w, 405, "method_not_allowed", "请求方法不支持")
		return false
	}
	return true
}
func (s *Server) handleHealth(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, 200, map[string]any{"status": "ok", "version": Version, "uptimeSeconds": int(time.Since(s.started).Seconds()), "loopbackOnly": s.cfg.IsLoopback()})
}
func (s *Server) staticHandler() http.Handler {
	dist := s.cfg.WebDist
	index := filepath.Join(dist, "index.html")
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !method(w, r, "GET") {
			return
		}
		if dist != "" && fileExists(index) {
			p := filepath.Join(dist, filepath.FromSlash(strings.TrimPrefix(filepath.Clean("/"+r.URL.Path), "/")))
			if !fileExists(p) {
				// index.html 必须每次协商：升级只换 app/ 下的文件，缓存住它就会继续引用旧的哈希资源。
				w.Header().Set("Cache-Control", "no-cache, must-revalidate")
				http.ServeFile(w, r, index)
				return
			}
			// 构建产物文件名带内容哈希，可长时间缓存；其余静态文件仍要求协商。
			if strings.HasPrefix(filepath.ToSlash(r.URL.Path), "/assets/") {
				w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
			} else {
				w.Header().Set("Cache-Control", "no-cache, must-revalidate")
			}
			http.FileServer(http.Dir(dist)).ServeHTTP(w, r)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write([]byte("<h1>TermDeck 后端已启动</h1><p>前端尚未构建。</p>"))
	})
}
func fileExists(p string) bool { fi, err := os.Stat(p); return err == nil && !fi.IsDir() }
func (s *Server) withRecover(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			if recover() != nil {
				s.log.Error("HTTP handler panic")
				writeErr(w, 500, "internal", "内部错误")
			}
		}()
		next.ServeHTTP(w, r)
	})
}
func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}
func writeErr(w http.ResponseWriter, status int, code, msg string) {
	writeJSON(w, status, map[string]any{"error": map[string]string{"code": code, "message": msg}})
}
func decode(w http.ResponseWriter, r *http.Request, v any) bool {
	d := json.NewDecoder(r.Body)
	d.DisallowUnknownFields()
	err := d.Decode(v)
	if err == nil {
		var extra any
		if e := d.Decode(&extra); e != io.EOF {
			err = errors.New("trailing JSON")
		}
	}
	if err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			writeErr(w, 413, "invalid", "请求体不能超过 1MB")
		} else {
			writeErr(w, 422, "invalid", "请求 JSON 无效")
		}
		return false
	}
	return true
}
func apiError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, session.ErrNotFound):
		writeErr(w, 404, "not_found", "会话不存在")
	case errors.Is(err, session.ErrConflict):
		writeErr(w, 409, "conflict", "分组名称已存在")
	case errors.Is(err, session.ErrInvalid):
		writeErr(w, 422, "invalid", "会话字段无效")
	case errors.Is(err, auth.ErrForbidden):
		writeErr(w, 403, "forbidden", "无权访问该会话")
	case errors.Is(err, vault.ErrLocked):
		writeErr(w, 423, "vault_locked", "保险库已锁定：需本机解锁或使用恢复码")
	default:
		writeErr(w, 500, "internal", "操作失败")
	}
}
