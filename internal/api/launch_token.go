// launch_token.go 实现「启动令牌」门禁：便捷模式下每次启动签发一个新令牌，浏览器必须带令牌才能进入工作区。
// 注意事项：遵循 AGENTS.md > skills/ > 文件头注释。
// 雷点：
//  1. 令牌只在进程内有效，每次启动重新生成——这是「本机桌面应用」体验的信任锚点：能读到启动窗口的人才能进。
//  2. 令牌通过 URL 查询参数进入一次，随后立刻换成 HttpOnly 会话 Cookie 并 302 去掉参数，避免留在地址栏、历史记录和 Referer 里。
//  3. 只有「便捷模式 + DPAPI 可用 + 保险库已解锁 + 回环监听」四条同时成立才开门；标准/严格模式一律走用户名口令登录。
//  4. 门禁对 /api、/ws 与页面一视同仁；白名单接口（health/version/login 等）不受影响，因为它们本来就不在受保护链上。
//  5. WebSocket 握手同样只带 Cookie，所以令牌换成 Cookie 后要把 Cookie 补进请求头再交给下游校验。
package api

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"net/http"
	"os"
	"strings"

	"termdeck/internal/auth"
	"termdeck/internal/store"
	"termdeck/internal/vault"
)

// newLaunchToken 生成一个进程内有效的启动令牌。
func newLaunchToken() string {
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return ""
	}
	return base64.RawURLEncoding.EncodeToString(raw)
}

// LaunchToken 返回本次启动的访问令牌，供启动横幅拼出带令牌的链接。
func (s *Server) LaunchToken() string { return s.launchToken }

// LaunchURL 返回带令牌的入口地址；监听在通配地址时用 127.0.0.1 代替。
func (s *Server) LaunchURL() string {
	host, port := s.cfg.HostPort()
	if host == "" || host == "0.0.0.0" || host == "::" {
		host = "127.0.0.1"
	}
	return "http://" + host + ":" + port + "/?t=" + s.launchToken
}

// refreshTokenGate 重新计算门禁开关，供启动与保险库模式切换时调用。
func (s *Server) refreshTokenGate() {
	s.tokenGate.Store(s.computeTokenGate())
}

func (s *Server) computeTokenGate() bool {
	if s.vault == nil || s.launchToken == "" {
		return false
	}
	switch strings.ToLower(strings.TrimSpace(os.Getenv("TERMDECK_LAUNCH_TOKEN"))) {
	case "0", "off", "false", "no":
		return false
	}
	if !s.cfg.IsLoopback() {
		return false
	}
	status, err := s.vault.Status()
	if err != nil {
		return false
	}
	return status.Mode == vault.Convenience && status.DPAPIAvailable && !status.Locked
}

// TokenGateEnabled 报告当前是否启用启动令牌门禁。
func (s *Server) TokenGateEnabled() bool { return s.tokenGate.Load() }

// TokenGateReason 解释门禁为什么是这个状态，启动日志与服务端排障都用它。
//
// 雷点：返回值会进日志，不能包含令牌或任何凭据，只能给枚举式的短语。
func (s *Server) TokenGateReason() string {
	if s.vault == nil {
		return "vault_unavailable"
	}
	switch strings.ToLower(strings.TrimSpace(os.Getenv("TERMDECK_LAUNCH_TOKEN"))) {
	case "0", "off", "false", "no":
		return "disabled_by_env"
	}
	if !s.cfg.IsLoopback() {
		return "not_loopback"
	}
	status, err := s.vault.Status()
	if err != nil {
		return "vault_status_error"
	}
	if status.Mode != vault.Convenience {
		return "mode_" + string(status.Mode)
	}
	if !status.DPAPIAvailable {
		return "dpapi_unavailable"
	}
	if status.Locked {
		return "vault_locked"
	}
	return "enabled"
}

// launchTokenMiddleware 校验会话或启动令牌：没有凭证时页面给出提示，接口返回 401。
func (s *Server) launchTokenMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !s.tokenGate.Load() {
			// 门禁没启用时令牌本来无效，但也不该把 ?t= 留在地址栏与浏览历史里。
			if redirectStripsToken(w, r) {
				return
			}
			next.ServeHTTP(w, r)
			return
		}
		// 已有有效会话：正常放行，不重复签发。
		// 但地址里若还挂着 ?t=，仍要跳一次把它去掉——会话有效不代表地址干净。
		if token := auth.RequestToken(r); token != "" {
			if _, err := s.auth.Validate(token); err == nil {
				if redirectStripsToken(w, r) {
					return
				}
				next.ServeHTTP(w, r)
				return
			}
		}
		// 带对了启动令牌：换发会话 Cookie。
		if provided := r.URL.Query().Get("t"); provided != "" &&
			subtle.ConstantTimeCompare([]byte(provided), []byte(s.launchToken)) == 1 {
			token, p, err := s.auth.IssueLocal(r.RemoteAddr)
			if err == nil {
				http.SetCookie(w, &http.Cookie{
					Name:     auth.CookieName,
					Value:    string(token),
					Path:     "/",
					HttpOnly: true,
					Secure:   r.TLS != nil,
					SameSite: http.SameSiteLaxMode,
					MaxAge:   int(auth.TTL.Seconds()),
				})
				_ = s.st.Audit(r.Context(), store.Audit{Actor: p.ID, Role: p.Role, Action: "auth.login.launch_token", RemoteAddr: r.RemoteAddr})
				if !isAPIPath(r) {
					// 页面请求：切到不带令牌的地址，避免令牌停在地址栏与浏览历史里。
					target := *r.URL
					query := target.Query()
					query.Del("t")
					target.RawQuery = query.Encode()
					http.Redirect(w, r, target.String(), http.StatusFound)
					return
				}
				// 接口请求：把刚签发的 Cookie 补进请求头，下游 RequireAuth 才能认出身份。
				if existing := r.Header.Get("Cookie"); existing == "" {
					r.Header.Set("Cookie", auth.CookieName+"="+string(token))
				} else {
					r.Header.Set("Cookie", existing+"; "+auth.CookieName+"="+string(token))
				}
				next.ServeHTTP(w, r)
				return
			}
		}
		if isAPIPath(r) {
			writeErr(w, 401, "launch_token_required", "请使用启动 TermDeck 时自动打开的链接访问")
			return
		}
		serveLaunchGatePage(w)
	})
}

// redirectStripsToken 在「页面请求且地址里带 t」时跳转到去掉该参数的地址，返回是否已跳转。
//
// 雷点：接口请求不能 302（客户端拿不到 JSON），所以这里只处理非 /api、非 /ws 的请求。
func redirectStripsToken(w http.ResponseWriter, r *http.Request) bool {
	if r.URL.Query().Get("t") == "" || isAPIPath(r) {
		return false
	}
	target := *r.URL
	query := target.Query()
	query.Del("t")
	target.RawQuery = query.Encode()
	http.Redirect(w, r, target.String(), http.StatusFound)
	return true
}

func isAPIPath(r *http.Request) bool {
	p := r.URL.Path
	return p == "/api" || strings.HasPrefix(p, "/api/") || p == "/ws"
}

// serveLaunchGatePage 是没带令牌时的提示页：不用任何前端资源，避免被静态资源请求干扰。
func serveLaunchGatePage(w http.ResponseWriter) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusForbidden)
	_, _ = w.Write([]byte(`<!doctype html><html lang="zh-CN"><head><meta charset="utf-8">
<title>TermDeck — 需要启动链接</title>
<style>
body{margin:0;height:100vh;display:flex;align-items:center;justify-content:center;background:#121212;color:#fff;
font-family:-apple-system,"Segoe UI","Microsoft YaHei",sans-serif}
main{max-width:520px;padding:28px 30px;background:#222;border:1px solid #434343;border-radius:10px}
h1{margin:0 0 10px;font-size:20px}p{margin:10px 0;color:#aaa;line-height:1.7;font-size:14px}
code{background:#2e2e2e;padding:2px 6px;border-radius:4px;color:#e6e9ef}
</style></head><body><main>
<h1>请使用启动时自动打开的链接</h1>
<p>为安全起见，TermDeck 每次启动都会生成一次性访问令牌。请回到 TermDeck 的黑色启动窗口，复制其中的
<code>访问地址</code> 重新打开；或重启程序，浏览器会自动打开正确链接。</p>
<p>令牌只存在于本次运行，重启后旧链接即失效。</p>
</main></body></html>`))
}
