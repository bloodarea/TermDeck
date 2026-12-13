// Authentication HTTP handlers never expose session tokens in response bodies.
// 注意事项：遵循 AGENTS.md > skills/ > 文件头注释。
// Cookie Secure is based on the actual TLS transport, never an untrusted forwarded header.
package api

import (
	"errors"
	"net/http"
	"strconv"
	"time"

	"termdeck/internal/auth"
	"termdeck/internal/store"
	"termdeck/internal/vault"
)

func (s *Server) handleBootstrap(w http.ResponseWriter, _ *http.Request) {
	n, err := s.auth.CountUsers()
	if err != nil {
		apiError(w, err)
		return
	}
	writeJSON(w, 200, map[string]bool{"needsSetup": n == 0})
}
func (s *Server) handleLogin(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Username string `json:"username"`
		Password string `json:"password"`
	}
	if !decode(w, r, &in) {
		return
	}
	limits := s.loginLimits
	limits.mu.Lock()
	defer limits.mu.Unlock()
	key := loginKey{in.Username, clientIP(r)}
	if retry := limits.retryAfter(key); retry > 0 {
		if err := s.st.Audit(r.Context(), store.Audit{Action: "auth.login.throttled", Target: in.Username, RemoteAddr: key.ip, Detail: map[string]any{"username": in.Username, "ip": key.ip}, Result: "denied"}); err != nil {
			apiError(w, err)
			return
		}
		w.Header().Set("Retry-After", strconv.Itoa(retry))
		writeErr(w, 429, "throttled", "登录失败次数过多，请稍后重试")
		return
	}
	t, err := s.auth.Login(in.Username, in.Password)
	if err != nil {
		if !errors.Is(err, auth.ErrUnauthorized) {
			apiError(w, err)
			return
		}
		limits.failed(key)
		if auditErr := s.st.Audit(r.Context(), store.Audit{Action: "auth.login", Target: in.Username, RemoteAddr: r.RemoteAddr, Result: "failed"}); auditErr != nil {
			apiError(w, auditErr)
			return
		}
		writeErr(w, 401, "invalid", "用户名或口令错误")
		return
	}
	delete(limits.entries, key)
	p, err := s.auth.Validate(t)
	if err != nil {
		apiError(w, err)
		return
	}
	if err = s.st.Audit(r.Context(), store.Audit{Actor: p.ID, Role: p.Role, Action: "auth.login", RemoteAddr: r.RemoteAddr}); err != nil {
		_ = s.auth.Logout(t)
		apiError(w, err)
		return
	}
	if s.vault != nil && s.vault.TakeMigrated() {
		if err = s.st.Audit(r.Context(), store.Audit{Actor: p.ID, Role: p.Role, Action: "vault.migrate.v2", Detail: map[string]any{"from": 1, "to": 2, "mode": "standard"}}); err != nil {
			_ = s.auth.Logout(t)
			apiError(w, err)
			return
		}
	}
	http.SetCookie(w, &http.Cookie{Name: auth.CookieName, Value: string(t), Path: "/", HttpOnly: true, Secure: r.TLS != nil, SameSite: http.SameSiteLaxMode, MaxAge: int(auth.TTL.Seconds()), Expires: time.Now().Add(auth.TTL)})
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, 200, map[string]any{"user": p})
}
func (s *Server) handleMe(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.FromContext(r.Context())
	// password_custom 是唯一权威信号：用户本人设置过口令即为 true。
	// 这里不再用「口令散列是否等于某个出厂口令」来判断，仓库里不留任何口令字面量。
	custom, err := s.st.UserPasswordCustom(r.Context(), p.ID)
	if err != nil {
		apiError(w, err)
		return
	}
	// passwordNotice 是本实例的「还没提示过」标记：前端一渲染常驻提示就 ack，
	// 因此刷新页面、重开标签页都不再弹；引擎重启后标记复位，重新提示一次。
	notice := !custom && !s.pwNoticeShown.Load()
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, 200, map[string]any{"user": p, "defaultPassword": !custom, "passwordNotice": notice, "passwordConfigured": custom, "tokenGate": s.tokenGate.Load()})
}

// handlePasswordNoticeAck 记下「本次实例的初始口令提示已展示过」。
//
// 幂等：重复调用没有任何额外效果；只动内存标记，不写审计、不改账号状态。
// 返回 200 而不是 204：Go 在 handler 未读请求体时会对 204 直接断连，Chromium 侧会记成
// net::ERR_ABORTED（状态码虽已落地，但网络面板/诊断里是噪声），带 JSON 体的 200 没有这个问题。
func (s *Server) handlePasswordNoticeAck(w http.ResponseWriter, r *http.Request) {
	if _, ok := auth.FromContext(r.Context()); !ok {
		writeErr(w, 401, "unauthorized", "请先登录")
		return
	}
	s.pwNoticeShown.Store(true)
	writeJSON(w, 200, map[string]bool{"acknowledged": true})
}

func (s *Server) handlePassword(w http.ResponseWriter, r *http.Request) {
	s.vaultMu.Lock()
	defer s.vaultMu.Unlock()
	var in struct {
		OldPassword string `json:"oldPassword"`
		NewPassword string `json:"newPassword"`
	}
	if !decode(w, r, &in) {
		return
	}
	p, _ := auth.FromContext(r.Context())
	// 便捷模式下用户从未设置过口令：允许「只给新口令」的首次设置，而不是要求当前口令。
	if in.OldPassword == "" {
		s.handleSetInitialPassword(w, r, p, in.NewPassword)
		return
	}
	recoveryEnabled := false
	if s.vault != nil {
		if status, e := s.vault.Status(); e == nil {
			recoveryEnabled = status.RecoveryEnabled
		}
	}
	err := s.auth.ChangePassword(r.Context(), p, in.OldPassword, in.NewPassword, r.RemoteAddr)
	switch {
	case errors.Is(err, auth.ErrUnauthorized):
		writeErr(w, 401, "invalid_credentials", "当前口令错误")
	case errors.Is(err, auth.ErrInvalidPassword):
		writeErr(w, 422, "invalid", auth.ErrInvalidPassword.Error())
	case errors.Is(err, auth.ErrVaultUnavailable):
		writeErr(w, 409, "vault_locked", auth.ErrVaultUnavailable.Error())
	case err != nil:
		apiError(w, err)
	default:
		if recoveryEnabled {
			writeJSON(w, 200, map[string]bool{"recoveryInvalidated": true})
			return
		}
		w.WriteHeader(204)
	}
}

func (s *Server) handleLogout(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.FromContext(r.Context())
	if err := s.auth.Logout(auth.RequestToken(r)); err != nil {
		apiError(w, err)
		return
	}
	if err := s.st.Audit(r.Context(), store.Audit{Actor: p.ID, Role: p.Role, Action: "auth.logout", RemoteAddr: r.RemoteAddr}); err != nil {
		apiError(w, err)
		return
	}
	http.SetCookie(w, &http.Cookie{Name: auth.CookieName, Value: "", Path: "/", HttpOnly: true, Secure: r.TLS != nil, SameSite: http.SameSiteLaxMode, MaxAge: -1, Expires: time.Unix(1, 0)})
	w.WriteHeader(204)
}
func (s *Server) handleAudit(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.FromContext(r.Context())
	if auth.CheckAdmin(p) != nil {
		writeErr(w, 403, "forbidden", "仅管理员可读取审计")
		return
	}
	limit := 50
	if raw := r.URL.Query().Get("limit"); raw != "" {
		n, e := strconv.Atoi(raw)
		if e != nil || n < 1 || n > 1000 {
			writeErr(w, 422, "invalid", "limit 必须在 1..1000")
			return
		}
		limit = n
	}
	entries, err := s.st.Audits(r.Context(), limit)
	if err != nil {
		apiError(w, err)
		return
	}
	writeJSON(w, 200, map[string]any{"entries": entries})
}

// handleSetInitialPassword 处理便捷模式下的「首次设置口令」：不需要旧口令。
//
// 前提：当前保险库是便捷模式，且该账号的 password_custom 仍为 0（从未由用户设置过）。
// 顺序：先用新口令重封装保险库（可回滚），commit 内写入口令散列与审计。
func (s *Server) handleSetInitialPassword(w http.ResponseWriter, r *http.Request, p auth.Principal, newPassword string) {
	if s.vault == nil {
		writeErr(w, 409, "vault_unavailable", "保险库策略管理不可用")
		return
	}
	status, err := s.vault.Status()
	if err != nil {
		vaultError(w, err)
		return
	}
	if status.Mode != vault.Convenience {
		writeErr(w, 401, "invalid_credentials", "当前口令错误")
		return
	}
	if status.Locked {
		if failed := s.vault.UnlockOS(); failed != nil {
			s.log.Warn("便捷模式按需解锁失败", "err", failed)
			writeErr(w, 423, "vault_locked", "保险库未解锁，无法设置口令")
			return
		}
	}
	custom, err := s.st.UserPasswordCustom(r.Context(), p.ID)
	if err != nil {
		apiError(w, err)
		return
	}
	if custom {
		writeErr(w, 409, "password_exists", "已设置过口令，请用当前口令修改")
		return
	}
	if err = auth.ValidatePasswordPolicy(newPassword); err != nil {
		writeErr(w, 422, "invalid_password", "口令需 12–128 个字符，且不能使用示例口令")
		return
	}
	commit := func() error { return s.auth.AdoptPassword(r.Context(), p, newPassword, r.RemoteAddr) }
	if err = s.vault.SetPassword(newPassword, commit); err != nil {
		vaultError(w, err)
		return
	}
	writeJSON(w, 200, map[string]bool{"passwordConfigured": true})
}
