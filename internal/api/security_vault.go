// Vault security endpoints validate administrator credentials and never audit recovery material.
// 注意事项：遵循 AGENTS.md > skills/ > 文件头注释。
// Recovery unlock requires an authenticated administrator and shares the login limiter.
package api

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"strconv"
	"termdeck/internal/auth"
	"termdeck/internal/store"
	"termdeck/internal/vault"
)

// SetVault wires the concrete policy manager without widening the credential Vault interface.
func (s *Server) SetVault(v *vault.FileVault) error {
	s.vault = v
	status, err := v.Status()
	if err != nil {
		return err
	}
	if status.Mode == vault.Convenience {
		if unlockErr := v.UnlockOS(); unlockErr != nil {
			// 便捷模式本应开机自动解锁；失败必须留痕，否则用户只会看到「要口令」而不知道为什么。
			s.log.Warn("便捷模式自动解锁失败", "err", unlockErr)
		} else if err = s.st.Audit(context.Background(), store.Audit{Actor: "system", Role: "system", Action: "vault.unlock.os"}); err != nil {
			v.Lock()
			return err
		}
	}
	s.refreshTokenGate()
	return nil
}
func (s *Server) vaultAdmin(w http.ResponseWriter, r *http.Request) (auth.Principal, bool) {
	p, _ := auth.FromContext(r.Context())
	if auth.CheckAdmin(p) != nil {
		writeErr(w, 403, "forbidden", "仅管理员可管理保险库")
		return p, false
	}
	if s.vault == nil {
		writeErr(w, 409, "vault_unavailable", "保险库策略管理不可用")
		return p, false
	}
	return p, true
}
func vaultError(w http.ResponseWriter, e error) {
	switch {
	case errors.Is(e, vault.ErrDPAPIUnsupported):
		writeErr(w, 422, "dpapi_unsupported", vault.ErrDPAPIUnsupported.Error())
	case errors.Is(e, vault.ErrThisMachine):
		writeErr(w, 423, "strict_requires_this_machine", vault.ErrThisMachine.Error())
	case errors.Is(e, vault.ErrPassword):
		writeErr(w, 401, "invalid_credentials", "当前口令或恢复码错误")
	case errors.Is(e, vault.ErrMode):
		writeErr(w, 422, "invalid", "保险库模式或恢复操作无效")
	default:
		apiError(w, e)
	}
}
func (s *Server) handleVaultSecurity(w http.ResponseWriter, r *http.Request) {
	s.vaultMu.Lock()
	defer s.vaultMu.Unlock()
	p, ok := s.vaultAdmin(w, r)
	if !ok {
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	if r.Method == "GET" {
		status, e := s.vault.Status()
		if e != nil {
			vaultError(w, e)
			return
		}
		writeJSON(w, 200, status)
		return
	}
	if !method(w, r, "PUT") {
		return
	}
	var in struct {
		Mode            vault.Mode `json:"mode"`
		CurrentPassword string     `json:"currentPassword"`
		NewPassword     string     `json:"newPassword"`
		ConfirmPassword string     `json:"confirmPassword"`
		Recovery        string     `json:"recovery"`
	}
	if !decode(w, r, &in) {
		return
	}
	if in.Recovery == "" {
		in.Recovery = "keep"
	}
	before, e := s.vault.Status()
	if e != nil {
		vaultError(w, e)
		return
	}
	// 便捷模式没有用户已知的口令（本机 DPAPI 自动解锁），切到标准/严格时改为「设置新口令」，
	// 否则用户会被“请输入当前口令”卡死——他从来就没设过口令。
	// 若调用方仍提供了当前口令（例如从便捷模式登录过的人），走原来的校验路径。
	sameConvenience := before.Mode == vault.Convenience && in.Mode == vault.Convenience
	// 用户已经自己设过口令（password_custom=1）时，离开便捷模式仍然校验当前口令，
	// 只有「从未设过口令」的场景才走「设置新口令」。
	customPassword, customErr := s.st.UserPasswordCustom(r.Context(), p.ID)
	if customErr != nil {
		apiError(w, customErr)
		return
	}
	adopt := before.Mode == vault.Convenience && in.Mode != vault.Convenience && in.NewPassword != "" && !customPassword
	if (adopt || sameConvenience) && before.Locked {
		if failed := s.vault.UnlockOS(); failed != nil {
			s.log.Warn("便捷模式按需解锁失败", "err", failed)
			writeErr(w, 401, "vault_locked", "保险库未解锁，无法保存保险库保护设置")
			return
		}
		if before, e = s.vault.Status(); e != nil {
			vaultError(w, e)
			return
		}
	}
	if adopt {
		if before.Locked {
			// 便捷模式的主密钥本来由本机 DPAPI 保管，这里按需解一次即可；
			// 解不开才说明确实需要用户口令（例如换了机器或密钥文件损坏）。
			if failed := s.vault.UnlockOS(); failed != nil {
				s.log.Warn("便捷模式按需解锁失败", "err", failed)
				writeErr(w, 401, "vault_locked", "保险库未解锁，无法切换到口令模式")
				return
			}
			if before, e = s.vault.Status(); e != nil {
				vaultError(w, e)
				return
			}
		}
		if in.NewPassword != in.ConfirmPassword {
			writeErr(w, 422, "invalid", "两次输入的新口令不一致")
			return
		}
		if e = auth.ValidatePasswordPolicy(in.NewPassword); e != nil {
			writeErr(w, 422, "invalid_password", "新口令需 12–128 个字符，且不能使用示例口令")
			return
		}
	} else if !sameConvenience {
		hash, e := s.st.UserPasswordHash(r.Context(), p.ID)
		if e != nil {
			apiError(w, e)
			return
		}
		if !auth.VerifyPassword(in.CurrentPassword, hash) {
			writeErr(w, 401, "invalid_credentials", "当前口令错误")
			return
		}
	}
	// 便捷模式同级保存（例如只勾/取消恢复码）不校验任何口令：这一类用户没有用户口令，
	// 主密钥本来就在内存里，重写 key 文件即可。
	// Keep the audit transaction and file replacement compensatable together.
	commit := func() error {
		tx, e := s.st.DB().BeginTx(r.Context(), &sql.TxOptions{})
		if e != nil {
			return e
		}
		defer tx.Rollback()
		audit := func(action string) error {
			return store.WriteAudit(r.Context(), tx, store.Audit{Actor: p.ID, Role: p.Role, Action: action, RemoteAddr: r.RemoteAddr, Detail: map[string]any{"from": before.Mode, "to": in.Mode, "via": func() string {
				if before.RecoveryUnlocked {
					return "recovery"
				}
				return "password"
			}()}})
		}
		if before.RecoveryUnlocked {
			if e = audit("vault.recovery.repackage"); e != nil {
				return e
			}
		}
		if before.Mode != in.Mode || before.RecoveryUnlocked {
			if e = audit("vault.mode.change"); e != nil {
				return e
			}
		}
		if in.Recovery == "generate" {
			if e = audit("vault.recovery.generate"); e != nil {
				return e
			}
		}
		if in.Recovery == "off" && before.RecoveryEnabled {
			if e = audit("vault.recovery.remove"); e != nil {
				return e
			}
		}
		return tx.Commit()
	}
	code, e := "", error(nil)
	switch {
	case sameConvenience:
		code, e = s.vault.RepackageCurrentMode(in.Recovery, commit)
	case adopt:
		// 顺序很重要：先落新口令散列，再用同一个口令重封装保险库。
		// 反过来的话，一旦重封装成功而口令没写进去，就会把用户锁在门外。
		if e = s.auth.AdoptPassword(r.Context(), p, in.NewPassword, r.RemoteAddr); e != nil {
			if errors.Is(e, auth.ErrInvalidPassword) {
				writeErr(w, 422, "invalid_password", "新口令需 12–128 个字符，且不能使用示例口令")
				return
			}
			apiError(w, e)
			return
		}
		code, e = s.vault.ChangeModeFromUnlocked(in.NewPassword, in.Mode, in.Recovery, commit)
	default:
		code, e = s.vault.ChangeMode(in.CurrentPassword, in.Mode, in.Recovery, commit)
	}
	if e != nil {
		vaultError(w, e)
		return
	}
	status, e := s.vault.Status()
	if e != nil {
		vaultError(w, e)
		return
	}
	out := map[string]any{"mode": status.Mode, "supportedModes": status.SupportedModes, "dpapiAvailable": status.DPAPIAvailable, "recoveryEnabled": status.RecoveryEnabled, "generation": status.Generation, "locked": status.Locked}
	if code != "" {
		out["recoveryCode"] = code
	}
	if status.Mode == vault.Strict && !status.RecoveryEnabled {
		out["warning"] = "strict_without_recovery_irreversible"
	}
	if before.Mode == vault.Strict && before.RecoveryUnlocked && status.Mode != vault.Strict {
		out["downgradedFrom"] = "strict"
		out["warning"] = "strict_recovery_repackage"
	}
	// 模式切换立刻影响登录方式：切到标准/严格后不再启用启动令牌门禁。
	s.refreshTokenGate()
	out["tokenGate"] = s.tokenGate.Load()
	writeJSON(w, 200, out)
}
func (s *Server) handleRecoveryUnlock(w http.ResponseWriter, r *http.Request) {
	s.vaultMu.Lock()
	defer s.vaultMu.Unlock()
	p, ok := s.vaultAdmin(w, r)
	if !ok {
		return
	}
	var in struct {
		RecoveryCode string `json:"recoveryCode"`
	}
	if !decode(w, r, &in) {
		return
	}
	limits := s.loginLimits
	limits.mu.Lock()
	defer limits.mu.Unlock()
	key := loginKey{"vault-recovery", clientIP(r)}
	if retry := limits.retryAfter(key); retry > 0 {
		w.Header().Set("Retry-After", strconv.Itoa(retry))
		writeErr(w, 429, "throttled", "恢复码失败次数过多，请稍后重试")
		return
	}
	status, e := s.vault.Status()
	if e != nil {
		vaultError(w, e)
		return
	}
	if !status.Locked || !status.RecoveryEnabled {
		writeErr(w, 409, "recovery_unavailable", "保险库未锁定或未启用恢复码")
		return
	}
	if e = s.vault.UnlockRecovery(in.RecoveryCode); e != nil {
		limits.failed(key)
		writeErr(w, 401, "invalid_credentials", "恢复码无效")
		return
	}
	if e = s.st.Audit(r.Context(), store.Audit{Actor: p.ID, Role: p.Role, Action: "vault.unlock.recovery", RemoteAddr: r.RemoteAddr}); e != nil {
		s.vault.Lock()
		apiError(w, e)
		return
	}
	delete(limits.entries, key)
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, 200, map[string]bool{"unlocked": true})
}
