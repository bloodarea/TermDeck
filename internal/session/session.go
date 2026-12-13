// Package session 定义 SSH 会话、分组的数据模型与持久化边界。
// 注意事项：遵循 AGENTS.md > skills/ > 文件头注释。
// 雷点：Session 只允许携带「凭证引用」，绝不允许内联明文密码或私钥。
package session

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"

	"termdeck/internal/serial"
)

// AuthType 是 SSH 认证方式。
type AuthType string

const (
	AuthPassword    AuthType = "password"
	AuthPrivateKey  AuthType = "privatekey"
	AuthInteractive AuthType = "interactive"
)

// Session 是一条 SSH 会话配置。凭证本体由 vault 保管，这里只保留引用。
type Session struct {
	Protocol string   `json:"protocol"`
	ID       string   `json:"id"`
	Name     string   `json:"name"`
	Host     string   `json:"host"`
	Port     int      `json:"port"`
	User     string   `json:"user"`
	AuthType AuthType `json:"authType"`
	// CredentialRef 指向保险库中的条目，形如 "vault://host/<id>"。
	CredentialRef    string         `json:"-"`
	Color            string         `json:"color"`
	Encoding         string         `json:"encoding"`
	SortOrder        int            `json:"sortOrder"`
	Options          map[string]any `json:"options"`
	HasPassword      bool           `json:"hasPassword"`
	HasPrivateKey    bool           `json:"hasPrivateKey"`
	HasPassphrase    bool           `json:"hasPassphrase"`
	HasProxyPassword bool           `json:"hasProxyPassword"`
	HasJumpPassword  bool           `json:"hasJumpPassword"`
	CreatedAt        string         `json:"createdAt"`
	UpdatedAt        string         `json:"updatedAt"`
	LastConnectedAt  *string        `json:"lastConnectedAt"`
	Group            string         `json:"group"`
	Remark           string         `json:"remark"`
	// AgentAllowed 为 false 时，Agent 侧调用必须被后端拒绝（不是前端隐藏）。
	AgentAllowed bool `json:"agentAllowed"`
}

var (
	// ErrNotFound 表示目标会话不存在。
	ErrNotFound = errors.New("session: not found")
	// ErrInvalid 表示会话字段校验失败。
	ErrInvalid = errors.New("session: invalid")
)

// Validate 校验必填项与端口范围。
func (s Session) Validate() error {
	if strings.TrimSpace(s.Name) == "" {
		return fmt.Errorf("%w: name 为空", ErrInvalid)
	}
	if s.Protocol != "" && s.Protocol != "ssh" {
		switch s.Protocol {
		case "telnet":
			if strings.TrimSpace(s.Host) == "" || s.Port < 1 || s.Port > 65535 {
				return fmt.Errorf("%w: telnet requires host and port 1..65535", ErrInvalid)
			}
		case "serial":
			if _, err := serial.ParseOptions(s.Options); err != nil {
				return fmt.Errorf("%w: %v", ErrInvalid, err)
			}
		case "local":
			for _, key := range []string{"shell", "cwd"} {
				if v, ok := s.Options[key]; ok {
					if _, ok := v.(string); !ok {
						return fmt.Errorf("%w: %s must be a string", ErrInvalid, key)
					}
				}
			}
		default:
			return fmt.Errorf("%w: unsupported protocol", ErrInvalid)
		}
		if a, err := AdvancedOptions(s.Options); err != nil || a.Proxy != nil || a.Jump != nil {
			return fmt.Errorf("%w: proxy/jump require SSH", ErrInvalid)
		}
		return validateOptions(s.Options)
	}
	if strings.TrimSpace(s.Host) == "" {
		return fmt.Errorf("%w: host 为空", ErrInvalid)
	}
	if strings.TrimSpace(s.User) == "" {
		return fmt.Errorf("%w: user 为空", ErrInvalid)
	}
	if s.Port < 1 || s.Port > 65535 {
		return fmt.Errorf("%w: port 需在 1..65535，实际 %d", ErrInvalid, s.Port)
	}
	switch s.AuthType {
	case AuthPassword, AuthPrivateKey, AuthInteractive:
	default:
		return fmt.Errorf("%w: 未知认证方式 %q", ErrInvalid, s.AuthType)
	}
	return validateOptions(s.Options)
}

func validateOptions(input map[string]any) error {
	raw, err := json.Marshal(input)
	if err != nil {
		return ErrInvalid
	}
	var options any
	if err = json.Unmarshal(raw, &options); err != nil {
		return ErrInvalid
	}
	if sensitiveOptions(options) {
		return fmt.Errorf("%w: options 不允许包含凭据", ErrInvalid)
	}
	_, err = AdvancedOptions(input)
	return err
}

func sensitiveOptions(value any) bool {
	switch x := value.(type) {
	case map[string]any:
		for k, v := range x {
			low := strings.ToLower(k)
			for _, part := range []string{"password", "passwd", "passphrase", "privatekey", "token", "secret", "cookie", "credential", "ciphertext", "nonce"} {
				if strings.Contains(low, part) {
					return true
				}
			}
			if sensitiveOptions(v) {
				return true
			}
		}
	case []any:
		for _, v := range x {
			if sensitiveOptions(v) {
				return true
			}
		}
	}
	return false
}

// Repo 是会话持久化边界；P0 先用内存实现，SQLite 实现后续替换。
type Repo interface {
	List(ctx context.Context) ([]Session, error)
	Get(ctx context.Context, id string) (Session, error)
	Create(ctx context.Context, s Session) (Session, error)
	Update(ctx context.Context, s Session) error
	Delete(ctx context.Context, id string) error
}

// MemoryRepo 是并发安全的临时实现，仅用于骨架与测试。
type MemoryRepo struct {
	mu    sync.RWMutex
	seq   int
	items map[string]Session
}

// NewMemoryRepo 创建空仓库。
func NewMemoryRepo() *MemoryRepo {
	return &MemoryRepo{items: make(map[string]Session)}
}

// List 按创建顺序返回全部会话副本。
func (r *MemoryRepo) List(_ context.Context) ([]Session, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make([]Session, 0, len(r.items))
	for i := 1; i <= r.seq; i++ {
		if s, ok := r.items[fmt.Sprintf("s%d", i)]; ok {
			out = append(out, s)
		}
	}
	return out, nil
}

// Get 返回指定会话。
func (r *MemoryRepo) Get(_ context.Context, id string) (Session, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	s, ok := r.items[id]
	if !ok {
		return Session{}, ErrNotFound
	}
	return s, nil
}

// Create 校验后写入并回填 ID。
func (r *MemoryRepo) Create(_ context.Context, s Session) (Session, error) {
	normalize(&s)
	if err := s.Validate(); err != nil {
		return Session{}, err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.seq++
	s.ID = fmt.Sprintf("s%d", r.seq)
	r.items[s.ID] = s
	return s, nil
}

// Update 覆盖已存在的会话。
func (r *MemoryRepo) Update(_ context.Context, s Session) error {
	normalize(&s)
	if err := s.Validate(); err != nil {
		return err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, ok := r.items[s.ID]; !ok {
		return ErrNotFound
	}
	r.items[s.ID] = s
	return nil
}

// Delete 删除会话。
func (r *MemoryRepo) Delete(_ context.Context, id string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, ok := r.items[id]; !ok {
		return ErrNotFound
	}
	delete(r.items, id)
	return nil
}
