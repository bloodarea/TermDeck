// adopt.go 处理「从便捷模式切到口令模式」时补设管理员口令。
// 注意事项：遵循 AGENTS.md > skills/ > 文件头注释。
// 雷点：
//  1. 便捷模式没有用户已知的口令（本机 DPAPI 自动解锁），所以这里只允许在「便捷模式 + 已解锁」时调用。
//  2. 口令策略必须与 ChangePassword 完全一致，否则会出现「能改模式但登不进去」的口子。
//  3. 必须写审计（auth.password.adopt），事后能区分「用户主动改口令」与「切模式补设口令」。
//  4. 只改口令散列；保险库的重封装由 vault.ChangeModeFromUnlocked 用同一个新口令完成。
package auth

import (
	"context"
	"unicode/utf8"

	"termdeck/internal/store"
)

// AdoptPassword 为管理员设置口令，不校验旧口令。
//
// 调用前提由上层保证：当前保险库是便捷模式且已解锁，且请求来自本机回环地址。
func (s *Service) AdoptPassword(ctx context.Context, p Principal, newPassword, remoteAddr string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if p.Role != "admin" || p.AgentScoped {
		return ErrUnauthorized
	}
	if err := ValidatePasswordPolicy(newPassword); err != nil {
		return err
	}
	hash, err := s.st.UserPasswordHash(ctx, p.ID)
	if err != nil {
		return err
	}
	nextHash, err := HashPassword(newPassword)
	if err != nil {
		return err
	}
	return s.st.UpdateUserPassword(ctx, p.ID, hash, nextHash, store.Audit{Actor: p.ID, Role: p.Role, Action: "auth.password.adopt", RemoteAddr: remoteAddr})
}

// ValidatePasswordPolicy 是全局唯一的口令强度口径：12–128 字符。
//
// 「新口令不得与当前口令相同」由调用方用散列比对（ChangePassword）或改用 AdoptPassword 承担，
// 这里不持有任何具体口令字面量：仓库里不得出现任何真实或出厂口令（AGENTS.md 凭据零信任）。
func ValidatePasswordPolicy(password string) error {
	n := utf8.RuneCountInString(password)
	if n < 12 || n > 128 {
		return ErrInvalidPassword
	}
	return nil
}
