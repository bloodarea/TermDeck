// Package ssh maintains verified SSH transports and explicit host-key challenges.
// 注意事项：遵循 AGENTS.md > skills/ > 文件头注释。
// Host keys are checked during handshake, before credentials are sent; never silent TOFU.
package ssh

import (
	"bytes"
	"context"
	"errors"
	"net"
	"strconv"
	"strings"
	"sync"
	"time"

	xssh "golang.org/x/crypto/ssh"
	"termdeck/internal/auth"
	"termdeck/internal/session"
	"termdeck/internal/store"
	"termdeck/internal/vault"
)

var ErrNotConnected = errors.New("ssh: not connected")

type Error struct {
	Code        string `json:"code"`
	Message     string `json:"message"`
	Host        string `json:"host,omitempty"`
	Port        int    `json:"port,omitempty"`
	KeyType     string `json:"keyType,omitempty"`
	Fingerprint string `json:"fingerprint,omitempty"`
}

func (e *Error) Error() string { return e.Code + ": " + e.Message }
func PublicError(err error) *Error {
	var e *Error
	if errors.As(err, &e) {
		return e
	}
	switch {
	case errors.Is(err, vault.ErrLocked):
		return &Error{Code: "vault_locked", Message: "保险库已锁定：需本机解锁或使用恢复码"}
	case errors.Is(err, session.ErrNotFound), errors.Is(err, ErrNotConnected):
		return &Error{Code: "not_found", Message: "会话或通道不存在"}
	case errors.Is(err, auth.ErrForbidden):
		return &Error{Code: "forbidden", Message: "无权访问该会话"}
	case errors.Is(err, session.ErrInvalid):
		return &Error{Code: "invalid", Message: "连接参数无效"}
	default:
		return &Error{Code: "connect_failed", Message: "SSH 连接失败"}
	}
}

type Status struct {
	Warning     string    `json:"warning,omitempty"`
	Connected   bool      `json:"connected"`
	Fingerprint string    `json:"fingerprint,omitempty"`
	Since       time.Time `json:"since,omitempty"`
}
type Repository interface {
	Get(context.Context, string) (session.Session, error)
	Credentials(context.Context, string) (session.Credential, error)
}
type connection struct {
	client *xssh.Client
	status Status
	refs   int
	key    store.KnownHost
	config string
	done   chan struct{}
}
type pendingKey struct {
	key store.KnownHost
	at  time.Time
}
type Hub struct {
	repo    Repository
	st      *store.Store
	mu      sync.Mutex
	dialMu  sync.Mutex
	conns   map[string]*connection
	pending map[string]pendingKey
}

func New(repo Repository, st *store.Store) *Hub {
	return &Hub{repo: repo, st: st, conns: map[string]*connection{}, pending: map[string]pendingKey{}}
}
func challengeID(k store.KnownHost) string {
	return net.JoinHostPort(k.Host, strconv.Itoa(k.Port)) + "/" + k.KeyType + "/" + k.Fingerprint
}

// CompareHostKey compares both encoded key and fingerprint; any previously known host changing key is rejected.
func CompareHostKey(host string, port int, key xssh.PublicKey, known []store.KnownHost) error {
	fp := xssh.FingerprintSHA256(key)
	for _, k := range known {
		if k.KeyType == key.Type() && k.Fingerprint == fp && bytes.Equal(k.PublicKey, key.Marshal()) {
			return nil
		}
	}
	code, msg := "hostkey_unknown", "主机密钥未知，请确认指纹"
	if len(known) > 0 {
		code, msg = "hostkey_changed", "主机密钥已变化，请显式确认替换"
	}
	return &Error{Code: code, Message: msg, Host: host, Port: port, KeyType: key.Type(), Fingerprint: fp}
}
func (h *Hub) callback(ctx context.Context, s session.Session, observed *store.KnownHost) xssh.HostKeyCallback {
	return func(_ string, _ net.Addr, key xssh.PublicKey) error {
		k := store.KnownHost{Host: s.Host, Port: s.Port, KeyType: key.Type(), Fingerprint: xssh.FingerprintSHA256(key), PublicKey: append([]byte(nil), key.Marshal()...)}
		*observed = k
		known, err := h.st.KnownHosts(ctx, s.Host, s.Port)
		if err != nil {
			return err
		}
		if err = CompareHostKey(s.Host, s.Port, key, known); err != nil {
			h.mu.Lock()
			for id, p := range h.pending {
				if time.Since(p.at) > 10*time.Minute {
					delete(h.pending, id)
				}
			}
			if len(h.pending) >= 256 {
				for id := range h.pending {
					delete(h.pending, id)
					break
				}
			}
			h.pending[challengeID(k)] = pendingKey{k, time.Now()}
			h.mu.Unlock()
			return err
		}
		return nil
	}
}

// Pending resolves only a recently observed key; the browser cannot inject a public key.
func (h *Hub) Pending(k store.KnownHost) (store.KnownHost, bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	p, ok := h.pending[challengeID(k)]
	return p.key, ok && time.Since(p.at) <= 10*time.Minute
}
func value(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}
func authMethods(s session.Session, c session.Credential) ([]xssh.AuthMethod, error) {
	switch s.AuthType {
	case session.AuthPassword:
		return []xssh.AuthMethod{xssh.Password(value(c.Password))}, nil
	case session.AuthInteractive:
		return []xssh.AuthMethod{xssh.KeyboardInteractive(func(_ string, _ string, q []string, _ []bool) ([]string, error) {
			answers := make([]string, len(q))
			for i := range answers {
				answers[i] = value(c.Password)
			}
			return answers, nil
		})}, nil
	case session.AuthPrivateKey:
		var signer xssh.Signer
		var err error
		raw := []byte(value(c.PrivateKey))
		defer func() {
			for i := range raw {
				raw[i] = 0
			}
		}()
		if value(c.Passphrase) != "" {
			signer, err = xssh.ParsePrivateKeyWithPassphrase(raw, []byte(value(c.Passphrase)))
		} else {
			signer, err = xssh.ParsePrivateKey(raw)
		}
		if err != nil {
			return nil, &Error{Code: "auth_failed", Message: "私钥或私钥口令无效"}
		}
		return []xssh.AuthMethod{xssh.PublicKeys(signer)}, nil
	default:
		return nil, session.ErrInvalid
	}
}
func (h *Hub) dial(ctx context.Context, s session.Session, c session.Credential, timeout time.Duration) (*xssh.Client, store.KnownHost, error) {
	var observed store.KnownHost
	methods, err := authMethods(s, c)
	if err != nil {
		return nil, observed, err
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	conn, err := h.chain(ctx, s, c, timeout)
	if err != nil {
		public := PublicError(err)
		if public.Code == "hostkey_unknown" || public.Code == "hostkey_changed" {
			observed, _ = h.Pending(store.KnownHost{Host: public.Host, Port: public.Port, KeyType: public.KeyType, Fingerprint: public.Fingerprint})
		}
		return nil, observed, public
	}
	deadline, _ := ctx.Deadline()
	_ = conn.SetDeadline(deadline)
	stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
	defer stop()
	cfg := &xssh.ClientConfig{User: s.User, Auth: methods, HostKeyCallback: h.callback(ctx, s, &observed), Timeout: timeout}
	cc, ch, req, err := xssh.NewClientConn(conn, net.JoinHostPort(s.Host, strconv.Itoa(s.Port)), cfg)
	if err != nil {
		_ = conn.Close()
		var e *Error
		if errors.As(err, &e) {
			return nil, observed, e
		}
		if strings.Contains(err.Error(), "unable to authenticate") {
			return nil, observed, &Error{Code: "auth_failed", Message: "SSH 身份验证失败"}
		}
		return nil, observed, PublicError(err)
	}
	if !stop() || ctx.Err() != nil {
		_ = cc.Close()
		return nil, observed, PublicError(context.DeadlineExceeded)
	}
	_ = conn.SetDeadline(time.Time{})
	return h.x11Client(ctx, s, cc, ch, req), observed, nil
}

// Connect authorizes and decrypts on every acquire, even when reusing a transport.
func (h *Hub) Connect(ctx context.Context, id string) (*xssh.Client, error) {
	s, err := h.repo.Get(ctx, id)
	if err != nil {
		return nil, err
	}
	if s.Protocol != "" && s.Protocol != "ssh" {
		return nil, &Error{Code: "invalid", Message: "This operation requires an SSH session"}
	}
	cred, err := h.repo.Credentials(ctx, id)
	if err != nil {
		return nil, err
	}
	h.dialMu.Lock()
	defer h.dialMu.Unlock()
	h.mu.Lock()
	old := h.conns[id]
	if old != nil && old.config != s.UpdatedAt+"/"+net.JoinHostPort(s.Host, strconv.Itoa(s.Port))+"/"+s.User+"/"+string(s.AuthType) {
		delete(h.conns, id)
		_ = old.client.Close()
		old = nil
	}
	if old != nil {
		old.refs++
		h.mu.Unlock()
		return old.client, nil
	}
	h.mu.Unlock()
	client, k, err := h.dial(ctx, s, cred, 8*time.Second)
	if err != nil {
		return nil, err
	}
	c := &connection{client: client, done: make(chan struct{}), status: Status{Connected: true, Fingerprint: k.Fingerprint, Since: time.Now()}, refs: 1, key: k, config: s.UpdatedAt + "/" + net.JoinHostPort(s.Host, strconv.Itoa(s.Port)) + "/" + s.User + "/" + string(s.AuthType)}
	h.mu.Lock()
	h.conns[id] = c
	h.mu.Unlock()
	_, _ = h.st.DB().ExecContext(ctx, `UPDATE sessions SET last_connected_at=? WHERE id=?`, store.Now(), id)
	go func() {
		_ = client.Wait()
		close(c.done)
		h.mu.Lock()
		if h.conns[id] == c {
			delete(h.conns, id)
		}
		h.mu.Unlock()
	}()
	return client, nil
}

// DialFresh opens an uncached transport with the same authorization and host-key
// verification as Connect. The caller owns the client and must close it; this is
// used for parallel transfer workers that need independent TCP connections.
func (h *Hub) DialFresh(ctx context.Context, id string) (*xssh.Client, error) {
	s, err := h.repo.Get(ctx, id)
	if err != nil {
		return nil, err
	}
	if s.Protocol != "" && s.Protocol != "ssh" {
		return nil, &Error{Code: "invalid", Message: "This operation requires an SSH session"}
	}
	cred, err := h.repo.Credentials(ctx, id)
	if err != nil {
		return nil, err
	}
	client, _, err := h.dial(ctx, s, cred, 8*time.Second)
	if err != nil {
		return nil, err
	}
	return client, nil
}

// Test never stores a transport or trusts a key and bounds the whole probe to five seconds.
func (h *Hub) Test(ctx context.Context, s session.Session, c session.Credential) (store.KnownHost, error) {
	client, k, err := h.dial(ctx, s, c, 5*time.Second)
	if client != nil {
		_ = client.Close()
	}
	return k, err
}

// Disconnected observes the lifetime of one exact acquired transport.
func (h *Hub) Disconnected(id string, client *xssh.Client) <-chan struct{} {
	h.mu.Lock()
	defer h.mu.Unlock()
	if c := h.conns[id]; c != nil && c.client == client {
		return c.done
	}
	done := make(chan struct{})
	close(done)
	return done
}
func (h *Hub) Status(id string) Status {
	h.mu.Lock()
	defer h.mu.Unlock()
	if c := h.conns[id]; c != nil {
		return c.status
	}
	return Status{}
}
func (h *Hub) Release(id string, client *xssh.Client) {
	h.mu.Lock()
	c := h.conns[id]
	if c != nil && c.client != client {
		c = nil
	}
	if c != nil {
		c.refs--
		if c.refs <= 0 {
			delete(h.conns, id)
		} else {
			c = nil
		}
	}
	h.mu.Unlock()
	if c != nil {
		_ = c.client.Close()
	}
}
func (h *Hub) Close(id string) error {
	h.mu.Lock()
	c := h.conns[id]
	delete(h.conns, id)
	h.mu.Unlock()
	if c == nil {
		return ErrNotConnected
	}
	return c.client.Close()
}
func (h *Hub) CloseAll() error {
	h.dialMu.Lock()
	defer h.dialMu.Unlock()
	h.mu.Lock()
	all := h.conns
	h.conns = map[string]*connection{}
	h.mu.Unlock()
	for _, c := range all {
		_ = c.client.Close()
	}
	return nil
}
