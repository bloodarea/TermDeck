// local.go 提供「本机可信」前提下的管理员会话签发，供便捷保险库模式自动登录使用。
// 注意事项：遵循 AGENTS.md > skills/ > 文件头注释。
// 雷点：
//  1. 本方法不做任何口令校验，调用方必须先确认本机可信（便捷模式 + 回环监听 + 保险库已解锁）。
//  2. 只签发给唯一的非代理管理员账号，绝不把权限降级或越权扩散出去。
//  3. 签发的会话与口令登录得到的会话完全等价，所以同样要写库、同样受 TTL 与启动作废约束。
package auth

import (
	"crypto/rand"
	"encoding/base64"
	"time"
)

// IssueLocal 为管理员直接签发一个会话，用于便捷模式下的本机自动登录。
func (s *Service) IssueLocal(remoteAddr string) (Token, Principal, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var p Principal
	err := s.st.DB().QueryRow(`SELECT id,username,role,agent_scoped FROM users WHERE role='admin' AND agent_scoped=0 ORDER BY rowid LIMIT 1`).
		Scan(&p.ID, &p.Username, &p.Role, &p.AgentScoped)
	if err != nil {
		return "", Principal{}, ErrUnauthorized
	}
	t, err := s.issueLocked(p)
	if err != nil {
		return "", Principal{}, err
	}
	return t, p, nil
}

// issueLocked 写入一条会话记录并返回令牌；调用方必须已持有 s.mu。
func (s *Service) issueLocked(p Principal) (Token, error) {
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return "", err
	}
	t := Token(base64.RawURLEncoding.EncodeToString(raw))
	now := s.now().UTC()
	_, err := s.st.DB().Exec(`INSERT INTO auth_sessions(token_hash,user_id,created_at,expires_at,last_seen_at) VALUES(?,?,?,?,?)`,
		digest(t), p.ID, now.Format(time.RFC3339Nano), now.Add(TTL).Format(time.RFC3339Nano), now.Format(time.RFC3339Nano))
	if err != nil {
		return "", err
	}
	return t, nil
}
