// Package terminal owns bounded messages and independent SSH terminal channel lifetimes.
// 注意事项：遵循 AGENTS.md > skills/ > 文件头注释。
// Output callbacks must not block; each input stream is serialized independently.
package terminal

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"sort"
	"sync"
	"time"

	xssh "golang.org/x/crypto/ssh"
	sshhub "termdeck/internal/ssh"
)

const (
	TypeOpen       = "terminal.open"
	TypeData       = "terminal.data"
	TypeResize     = "terminal.resize"
	TypeClose      = "terminal.close"
	TypeError      = "terminal.error"
	TypeState      = "terminal.state"
	TypeExit       = "terminal.exit"
	TypePing       = "terminal.ping"
	TypePong       = "terminal.pong"
	MaxMessageSize = 1 << 20
)

type Envelope struct {
	Type      string          `json:"type"`
	SessionID string          `json:"sessionId,omitempty"`
	ChannelID string          `json:"channelId,omitempty"`
	Payload   json.RawMessage `json:"payload,omitempty"`
}

func Message(kind, sessionID, channelID string, payload any) Envelope {
	raw, _ := json.Marshal(payload)
	return Envelope{kind, sessionID, channelID, raw}
}
func Decode(raw []byte) (Envelope, error) {
	var m Envelope
	if len(raw) > MaxMessageSize {
		return m, ErrTooLarge
	}
	err := json.Unmarshal(raw, &m)
	if err == nil && m.Type == "" {
		err = ErrInvalid
	}
	return m, err
}
func Encode(m Envelope) ([]byte, error) {
	raw, err := json.Marshal(m)
	if len(raw) > MaxMessageSize {
		return nil, ErrTooLarge
	}
	return raw, err
}

var ErrTooLarge = errors.New("terminal message exceeds 1MB")
var ErrInvalid = errors.New("invalid terminal message")
var ErrBackpressure = errors.New("terminal input queue full")

type State string

const (
	StateConnecting   State = "connecting"
	StateConnected    State = "connected"
	StateDisconnected State = "disconnected"
)

// Channel is one SSH session, not an entire transport. Close must unblock Wait and Write.
type Channel interface {
	io.WriteCloser
	Resize(cols, rows int) error
	Wait() error
}
type Factory func(context.Context, string, int, int, io.Writer) (Channel, error)
type Manager struct {
	ctx      context.Context
	factory  Factory
	emit     func(Envelope)
	mu       sync.Mutex
	channels map[string]*channel
	closed   bool
	wg       sync.WaitGroup
}
type channel struct {
	id, sessionID string
	ctx           context.Context
	cancel        context.CancelFunc
	remote        Channel
	input         chan []byte
}

func NewManager(ctx context.Context, hub *sshhub.Hub, emit func(Envelope)) *Manager {
	return NewManagerWithFactory(ctx, SSHFactory(hub), emit)
}

func SSHFactory(hub *sshhub.Hub) Factory {
	return func(ctx context.Context, id string, cols, rows int, out io.Writer) (Channel, error) {
		client, err := hub.Connect(ctx, id)
		if err != nil {
			return nil, err
		}
		release := func() { hub.Release(id, client) }
		setup, cancel := context.WithTimeout(ctx, 8*time.Second)
		defer cancel()
		stop := context.AfterFunc(setup, func() { _ = client.Close() })
		defer stop()
		s, err := client.NewSession()
		if err != nil {
			release()
			return nil, err
		}
		failed := true
		defer func() {
			if failed {
				_ = s.Close()
				release()
			}
		}()
		s.Stdout = out
		s.Stderr = out
		input, err := s.StdinPipe()
		if err != nil {
			return nil, err
		}
		if err = s.RequestPty("xterm-256color", rows, cols, xssh.TerminalModes{xssh.ECHO: 1, xssh.TTY_OP_ISPEED: 14400, xssh.TTY_OP_OSPEED: 14400}); err != nil {
			return nil, err
		}
		if err = s.Shell(); err != nil {
			return nil, err
		}
		if !stop() || setup.Err() != nil {
			return nil, context.DeadlineExceeded
		}
		failed = false
		return &sshChannel{s: s, input: input, release: release}, nil
	}
}
func NewManagerWithFactory(ctx context.Context, f Factory, emit func(Envelope)) *Manager {
	return &Manager{ctx: ctx, factory: f, emit: emit, channels: map[string]*channel{}}
}
func (m *Manager) send(c *channel, kind string, p any) { m.emit(Message(kind, c.sessionID, c.id, p)) }
func ValidSize(cols, rows int) bool                    { return cols > 0 && rows > 0 && cols <= 1000 && rows <= 1000 }
func (m *Manager) Open(sessionID, channelID string, cols, rows int) error {
	if sessionID == "" || channelID == "" || len(channelID) > 256 || len(sessionID) > 256 || !ValidSize(cols, rows) {
		return ErrInvalid
	}
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return sshhub.ErrNotConnected
	}
	if _, ok := m.channels[channelID]; ok || len(m.channels) >= 64 {
		m.mu.Unlock()
		return ErrInvalid
	}
	ctx, cancel := context.WithCancel(m.ctx)
	c := &channel{id: channelID, sessionID: sessionID, ctx: ctx, cancel: cancel, input: make(chan []byte, 32)}
	m.channels[channelID] = c
	m.wg.Add(1)
	m.mu.Unlock()
	m.send(c, TypeState, map[string]any{"state": StateConnecting})
	go m.run(c, cols, rows)
	return nil
}

type output struct {
	m *Manager
	c *channel
}

func (o output) Write(p []byte) (int, error) {
	n := len(p)
	if o.c.ctx.Err() != nil {
		return 0, io.ErrClosedPipe
	}
	for len(p) > 0 {
		size := len(p)
		if size > 32*1024 {
			size = 32 * 1024
		}
		o.m.send(o.c, TypeData, map[string]string{"data": base64.StdEncoding.EncodeToString(p[:size])})
		p = p[size:]
	}
	return n, nil
}
func (m *Manager) run(c *channel, cols, rows int) {
	defer m.wg.Done()
	remote, err := m.factory(c.ctx, c.sessionID, cols, rows, output{m, c})
	m.mu.Lock()
	active := m.channels[c.id] == c && c.ctx.Err() == nil
	if err == nil && active {
		c.remote = remote
		m.send(c, TypeState, map[string]any{"state": StateConnected})
	}
	m.mu.Unlock()
	if !active {
		if remote != nil {
			_ = remote.Close()
		}
		return
	}
	if err != nil {
		m.send(c, TypeError, sshhub.PublicError(err))
		m.finish(c, nil, false)
		return
	}
	writerDone := make(chan struct{})
	go func() {
		defer close(writerDone)
		for {
			select {
			case p := <-c.input:
				for len(p) > 0 {
					n, e := remote.Write(p)
					if e != nil || n == 0 {
						m.finish(c, e, true)
						return
					}
					p = p[n:]
				}
			case <-c.ctx.Done():
				return
			}
		}
	}()
	err = remote.Wait()
	m.finish(c, err, true)
	<-writerDone
}
func (m *Manager) finish(c *channel, err error, exit bool) {
	m.mu.Lock()
	if m.channels[c.id] != c {
		m.mu.Unlock()
		return
	}
	delete(m.channels, c.id)
	c.cancel()
	m.mu.Unlock()
	if c.remote != nil {
		_ = c.remote.Close()
	}
	if exit {
		code := 0
		reason := "远端终端已退出"
		if err != nil {
			code = -1
			var e *xssh.ExitError
			if errors.As(err, &e) {
				code = e.ExitStatus()
			}
			reason = "终端通道已断开"
		}
		m.send(c, TypeExit, map[string]any{"code": code, "reason": reason})
	}
	m.send(c, TypeState, map[string]any{"state": StateDisconnected})
}
func (m *Manager) get(id string) (*channel, Channel, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	c := m.channels[id]
	if c == nil || c.remote == nil {
		return nil, nil, sshhub.ErrNotConnected
	}
	return c, c.remote, nil
}
func (m *Manager) Write(id string, p []byte) error {
	if len(p) > MaxMessageSize {
		return ErrTooLarge
	}
	c, _, err := m.get(id)
	if err != nil {
		return err
	}
	select {
	case <-c.ctx.Done():
		return sshhub.ErrNotConnected
	case c.input <- append([]byte(nil), p...):
		return nil
	default:
		return ErrBackpressure
	}
}

// CloseSession invalidates channels after a configuration/credential restore.
func (m *Manager) CloseSession(sessionID string) {
	m.mu.Lock()
	ids := []string{}
	for id, c := range m.channels {
		if c.sessionID == sessionID {
			ids = append(ids, id)
		}
	}
	m.mu.Unlock()
	for _, id := range ids {
		_ = m.Close(id)
	}
}

// WriteSession selects one connected channel deterministically and reuses its serialized input queue.
func (m *Manager) WriteSession(sessionID string, p []byte) error {
	m.mu.Lock()
	ids := []string{}
	for id, c := range m.channels {
		if c.sessionID == sessionID && c.remote != nil && c.ctx.Err() == nil {
			ids = append(ids, id)
		}
	}
	m.mu.Unlock()
	sort.Strings(ids)
	if len(ids) == 0 {
		return sshhub.ErrNotConnected
	}
	return m.Write(ids[0], p)
}
func (m *Manager) Resize(id string, cols, rows int) error {
	if !ValidSize(cols, rows) {
		return ErrInvalid
	}
	_, remote, err := m.get(id)
	if err != nil {
		return err
	}
	return remote.Resize(cols, rows)
}
func (m *Manager) Close(id string) error {
	m.mu.Lock()
	c := m.channels[id]
	m.mu.Unlock()
	if c == nil {
		return sshhub.ErrNotConnected
	}
	m.finish(c, nil, false)
	m.send(c, TypeClose, struct{}{})
	return nil
}
func (m *Manager) CloseAll() error {
	m.mu.Lock()
	m.closed = true
	all := make([]*channel, 0, len(m.channels))
	for _, c := range m.channels {
		all = append(all, c)
	}
	m.mu.Unlock()
	for _, c := range all {
		m.finish(c, nil, false)
	}
	m.wg.Wait()
	return nil
}

type sshChannel struct {
	s       *xssh.Session
	input   io.WriteCloser
	once    sync.Once
	release func()
}

func (c *sshChannel) Write(p []byte) (int, error) { return c.input.Write(p) }
func (c *sshChannel) Resize(cols, rows int) error { return c.s.WindowChange(rows, cols) }
func (c *sshChannel) Wait() error                 { return c.s.Wait() }
func (c *sshChannel) Close() error {
	var err error
	c.once.Do(func() { err = c.s.Close(); _ = c.input.Close(); c.release() })
	return err
}
