// Package auth implements persisted authentication and server-side scope checks.
// 注意事项：遵循 AGENTS.md > skills/ > 文件头注释。
// Tokens are only stored as SHA-256 digests; plaintext credentials must never be logged.
package auth

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"

	"golang.org/x/crypto/argon2"
	"termdeck/internal/store"
	"termdeck/internal/vault"
)

type Token string
type Principal struct {
	ID          string `json:"id"`
	Username    string `json:"username"`
	Role        string `json:"role"`
	AgentScoped bool   `json:"agentScoped"`
}

var ErrUnauthorized = errors.New("auth: unauthorized")
var ErrForbidden = errors.New("auth: forbidden")

const TTL = 12 * time.Hour
const CookieName = "termdeck_session"

type Authenticator interface {
	Login(string, string) (Token, error)
	Validate(Token) (Principal, error)
	Logout(Token) error
}
type Service struct {
	mu  sync.Mutex
	st  *store.Store
	v   vault.Vault
	now func() time.Time
}

func New(st *store.Store, v vault.Vault) *Service { return &Service{st: st, v: v, now: time.Now} }
func HashPassword(password string) (string, error) {
	salt := make([]byte, 16)
	if _, err := rand.Read(salt); err != nil {
		return "", err
	}
	hash := argon2.IDKey([]byte(password), salt, 3, 65536, 2, 32)
	return fmt.Sprintf("argon2id$v=19$m=65536,t=3,p=2$%s$%s", base64.RawStdEncoding.EncodeToString(salt), base64.RawStdEncoding.EncodeToString(hash)), nil
}
func VerifyPassword(password, encoded string) bool {
	parts := strings.Split(encoded, "$")
	if len(parts) != 5 || parts[0] != "argon2id" || parts[1] != "v=19" || parts[2] != "m=65536,t=3,p=2" {
		return false
	}
	salt, e := base64.RawStdEncoding.DecodeString(parts[3])
	if e != nil || len(salt) != 16 {
		return false
	}
	hash, e := base64.RawStdEncoding.DecodeString(parts[4])
	if e != nil || len(hash) != 32 {
		return false
	}
	actual := argon2.IDKey([]byte(password), salt, 3, 65536, 2, 32)
	return subtle.ConstantTimeCompare(actual, hash) == 1
}
func (s *Service) CountUsers() (int, error) {
	var n int
	err := s.st.DB().QueryRow(`SELECT count(*) FROM users`).Scan(&n)
	return n, err
}
func (s *Service) CreateUser(username, password, role string, scoped bool) (Principal, error) {
	if strings.TrimSpace(username) == "" || password == "" || (role != "admin" && role != "agent") {
		return Principal{}, errors.New("invalid user")
	}
	hash, err := HashPassword(password)
	if err != nil {
		return Principal{}, err
	}
	p := Principal{store.ID(), username, role, scoped}
	now := store.Now()
	_, err = s.st.DB().Exec(`INSERT INTO users(id,username,password_hash,role,agent_scoped,created_at,updated_at) VALUES(?,?,?,?,?,?,?)`, p.ID, p.Username, hash, p.Role, p.AgentScoped, now, now)
	return p, err
}

var ErrInvalidPassword = errors.New("新口令须为 12–128 个字符，不能与旧口令相同或使用初始口令")
var ErrVaultUnavailable = errors.New("保险库未解锁，无法修改口令，请重新登录后重试")

func (s *Service) ChangePassword(ctx context.Context, p Principal, oldPassword, newPassword, remoteAddr string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	hash, err := s.st.UserPasswordHash(ctx, p.ID)
	if err != nil {
		return err
	}
	if !VerifyPassword(oldPassword, hash) {
		return ErrUnauthorized
	}
	if err = ValidatePasswordPolicy(newPassword); err != nil {
		return err
	}
	if newPassword == oldPassword {
		return ErrInvalidPassword
	}
	nextHash, err := HashPassword(newPassword)
	if err != nil {
		return err
	}
	commit := func() error {
		return s.st.UpdateUserPassword(ctx, p.ID, hash, nextHash, store.Audit{Actor: p.ID, Role: p.Role, Action: "auth.password.change", RemoteAddr: remoteAddr})
	}
	if p.Role == "admin" && !p.AgentScoped {
		wrapper, ok := s.v.(interface {
			RewrapWithCommit(string, string, func() error) error
		})
		if !ok {
			return ErrVaultUnavailable
		}
		err = wrapper.RewrapWithCommit(oldPassword, newPassword, commit)
		if errors.Is(err, vault.ErrLocked) {
			return ErrVaultUnavailable
		}
		if errors.Is(err, vault.ErrPassword) {
			return ErrUnauthorized
		}
		return err
	}
	return commit()
}

func digest(t Token) string { h := sha256.Sum256([]byte(t)); return hex.EncodeToString(h[:]) }
func (s *Service) Login(username, password string) (Token, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var p Principal
	var hash string
	err := s.st.DB().QueryRow(`SELECT id,username,role,agent_scoped,password_hash FROM users WHERE username=?`, username).Scan(&p.ID, &p.Username, &p.Role, &p.AgentScoped, &hash)
	if err != nil || !VerifyPassword(password, hash) {
		return "", ErrUnauthorized
	}
	raw := make([]byte, 32)
	if _, err = rand.Read(raw); err != nil {
		return "", err
	}
	t := Token(base64.RawURLEncoding.EncodeToString(raw))
	now := s.now().UTC()
	_, err = s.st.DB().Exec(`INSERT INTO auth_sessions(token_hash,user_id,created_at,expires_at,last_seen_at) VALUES(?,?,?,?,?)`, digest(t), p.ID, now.Format(time.RFC3339Nano), now.Add(TTL).Format(time.RFC3339Nano), now.Format(time.RFC3339Nano))
	if err != nil {
		return "", err
	}
	// An agent's different password must not initialize or replace the admin key file.
	if p.Role == "admin" && !p.AgentScoped && s.v != nil {
		_ = s.v.Unlock(password)
	}
	return t, nil
}
func (s *Service) Validate(t Token) (Principal, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var p Principal
	var expiry, seen string
	err := s.st.DB().QueryRow(`SELECT u.id,u.username,u.role,u.agent_scoped,a.expires_at,a.last_seen_at FROM auth_sessions a JOIN users u ON u.id=a.user_id WHERE a.token_hash=?`, digest(t)).Scan(&p.ID, &p.Username, &p.Role, &p.AgentScoped, &expiry, &seen)
	if err != nil {
		if !errors.Is(err, sql.ErrNoRows) {
			return p, err
		}
		_ = s.cleanupLocked()
		return p, ErrUnauthorized
	}
	exp, e := time.Parse(time.RFC3339Nano, expiry)
	last, e2 := time.Parse(time.RFC3339Nano, seen)
	now := s.now().UTC()
	if e != nil || e2 != nil || !exp.After(now) {
		_, _ = s.st.DB().Exec(`DELETE FROM auth_sessions WHERE token_hash=?`, digest(t))
		_ = s.cleanupLocked()
		return Principal{}, ErrUnauthorized
	}
	if now.Sub(last) > 5*time.Minute {
		_, err = s.st.DB().Exec(`UPDATE auth_sessions SET expires_at=?,last_seen_at=? WHERE token_hash=?`, now.Add(TTL).Format(time.RFC3339Nano), now.Format(time.RFC3339Nano), digest(t))
		if err != nil {
			return Principal{}, err
		}
	}
	return p, nil
}
func (s *Service) Logout(t Token) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, err := s.st.DB().Exec(`DELETE FROM auth_sessions WHERE token_hash=?`, digest(t))
	s.lockVaultWhenProtected()
	return err
}
func (s *Service) cleanupLocked() error {
	_, err := s.st.DB().Exec(`DELETE FROM auth_sessions WHERE julianday(expires_at)<=julianday(?)`, s.now().UTC().Format(time.RFC3339Nano))
	if err != nil {
		return err
	}
	var n int
	err = s.st.DB().QueryRow(`SELECT count(*) FROM auth_sessions`).Scan(&n)
	if err == nil && n == 0 {
		s.lockVaultWhenProtected()
	}
	return err
}

// lockVaultWhenProtected 只在「口令保护模式」下随会话清空而锁定保险库。
//
// 雷点：便捷模式（DPAPI 自动解锁）必须保持解锁——它没有用户已知的口令，
// 锁上之后就再也没法靠用户操作解开，已保存的凭据会一直 423。
func (s *Service) lockVaultWhenProtected() {
	if s.v == nil {
		return
	}
	if probe, ok := s.v.(interface {
		Status() (vault.Status, error)
	}); ok {
		if status, err := probe.Status(); err == nil && status.Mode == vault.Convenience {
			return
		}
	}
	s.v.Lock()
}

// Cleanup also runs on a timer, so idle expiration does not leave decrypted key material resident.
func (s *Service) Cleanup() error { s.mu.Lock(); defer s.mu.Unlock(); return s.cleanupLocked() }

type contextKey struct{}

func WithPrincipal(ctx context.Context, p Principal) context.Context {
	return context.WithValue(ctx, contextKey{}, p)
}
func FromContext(ctx context.Context) (Principal, bool) {
	p, ok := ctx.Value(contextKey{}).(Principal)
	return p, ok
}
func CheckSession(p Principal, allowed bool) error {
	if (p.Role == "agent" || p.AgentScoped) && !allowed {
		return ErrForbidden
	}
	return nil
}
func CheckAdmin(p Principal) error {
	if p.Role != "admin" || p.AgentScoped {
		return ErrForbidden
	}
	return nil
}
func RequestToken(r *http.Request) Token {
	if header := r.Header.Get("Authorization"); header != "" {
		parts := strings.Fields(header)
		if len(parts) == 2 && strings.EqualFold(parts[0], "Bearer") {
			return Token(parts[1])
		}
		return ""
	}
	if c, e := r.Cookie(CookieName); e == nil {
		return Token(c.Value)
	}
	return ""
}

// Expires returns the database expiry so a browser cookie follows sliding renewal.
func (s *Service) Expires(t Token) (time.Time, error) {
	var raw string
	err := s.st.DB().QueryRow(`SELECT expires_at FROM auth_sessions WHERE token_hash=?`, digest(t)).Scan(&raw)
	if err != nil {
		return time.Time{}, err
	}
	return time.Parse(time.RFC3339Nano, raw)
}
func RequireAuth(a Authenticator, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p, err := a.Validate(RequestToken(r))
		if err != nil {
			w.Header().Set("Content-Type", "application/json; charset=utf-8")
			w.WriteHeader(401)
			_ = json.NewEncoder(w).Encode(map[string]any{"error": map[string]string{"code": "unauthorized", "message": "请先登录"}})
			return
		}
		if r.Header.Get("Authorization") == "" {
			if c, e := r.Cookie(CookieName); e == nil {
				if source, ok := a.(interface {
					Expires(Token) (time.Time, error)
				}); ok {
					if expiry, e := source.Expires(Token(c.Value)); e == nil {
						http.SetCookie(w, &http.Cookie{Name: CookieName, Value: c.Value, Path: "/", HttpOnly: true, SameSite: http.SameSiteLaxMode, Secure: r.TLS != nil, Expires: expiry, MaxAge: int(time.Until(expiry).Seconds())})
					}
				}
			}
		}
		w.Header().Set("Cache-Control", "no-store")
		next.ServeHTTP(w, r.WithContext(WithPrincipal(r.Context(), p)))
	})
}

type DenyAll struct{}

func (DenyAll) Login(string, string) (Token, error) { return "", ErrUnauthorized }
func (DenyAll) Validate(Token) (Principal, error)   { return Principal{}, ErrUnauthorized }
func (DenyAll) Logout(Token) error                  { return nil }
