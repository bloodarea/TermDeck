// WebSocket transport authenticates before upgrade and multiplexes bounded terminal channels.
// 注意事项：遵循 AGENTS.md > skills/ > 文件头注释。
// Exactly one writer; queue overflow closes the connection, never blocks SSH readers.
package api

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"strconv"
	"sync"
	"time"

	"github.com/gorilla/websocket"
	"termdeck/internal/auth"
	sshhub "termdeck/internal/ssh"
	"termdeck/internal/store"
	"termdeck/internal/terminal"
	"termdeck/internal/transfer"
)

func (s *Server) Close() error {
	s.cancel()
	s.expireUploads(time.Now(), true)
	if s.inputAudits != nil {
		s.inputAudits.close()
	}
	s.forwards.Close()
	if s.files.transfers != nil {
		s.files.transfers.Close()
	}
	if s.files.remote != nil {
		s.files.remote.Close()
	}
	if s.files.local != nil {
		_ = s.files.local.Close()
	}
	return s.hub.CloseAll()
}
func (s *Server) handleWS(w http.ResponseWriter, r *http.Request) {
	cookie, err := r.Cookie(auth.CookieName)
	if err != nil {
		writeErr(w, 401, "unauthorized", "请先登录")
		return
	}
	p, err := s.auth.Validate(auth.Token(cookie.Value))
	if err != nil {
		writeErr(w, 401, "unauthorized", "请先登录")
		return
	}
	// Gorilla's default origin policy permits no Origin or exact request host only.
	conn, err := (&websocket.Upgrader{ReadBufferSize: 4096, WriteBufferSize: 4096}).Upgrade(w, r, nil)
	if err != nil {
		return
	}
	ctx, cancel := context.WithCancel(auth.WithPrincipal(r.Context(), p))
	defer cancel()
	done := make(chan struct{})
	var once sync.Once
	stop := func() { once.Do(func() { close(done); cancel(); _ = conn.Close() }) }
	defer stop()
	shutdown := context.AfterFunc(s.ctx, stop)
	defer shutdown()
	send := make(chan []byte, 64)
	clientID := store.ID()
	trace := newTerminalTrace(s, p)
	emit := func(m terminal.Envelope) {
		if m.Type == terminal.TypeData && m.ChannelID != "" {
			var payload struct {
				Data string `json:"data"`
			}
			if json.Unmarshal(m.Payload, &payload) == nil {
				if raw, e := base64.StdEncoding.DecodeString(payload.Data); e == nil {
					// 输出只用于识别口令提示，不保存、不记录。
					trace.observeOutput(m.ChannelID, raw)
				}
			}
		}
		raw, e := terminal.Encode(m)
		if e != nil {
			stop()
			return
		}
		select {
		case <-done:
			return
		default:
		}
		select {
		case send <- raw:
		case <-done:
		default:
			stop()
		}
	}
	if e := s.InitializeFiles(); e != nil {
		return
	}
	unsubscribe := s.files.transfers.Subscribe(func(t transfer.Task) {
		current, e := s.auth.Validate(auth.Token(cookie.Value))
		if e != nil {
			return
		}
		if _, e := s.sessions.Get(auth.WithPrincipal(ctx, current), t.SessionID); e != nil {
			return
		}
		emit(terminal.Message("transfer.progress", t.SessionID, "", t))
	})
	defer unsubscribe()
	factory := s.advancedFactory(terminal.ProtocolFactory(s.sessions, terminal.SSHFactory(s.hub)))
	if s.termFactory != nil {
		factory = s.termFactory
	}
	manager := terminal.NewManagerWithFactory(ctx, factory, emit)
	defer manager.CloseAll()
	s.termMu.Lock()
	if s.terminals == nil {
		s.terminals = map[string][]*terminal.Manager{}
	}
	s.terminals[p.ID] = append(s.terminals[p.ID], manager)
	s.termMu.Unlock()
	defer func() {
		s.termMu.Lock()
		defer s.termMu.Unlock()
		list := s.terminals[p.ID]
		for i, m := range list {
			if m == manager {
				s.terminals[p.ID] = append(list[:i], list[i+1:]...)
				break
			}
		}
		if len(s.terminals[p.ID]) == 0 {
			delete(s.terminals, p.ID)
		}
	}()
	writerDone := make(chan struct{})
	go func() {
		defer close(writerDone)
		defer stop()
		for {
			select {
			case raw := <-send:
				_ = conn.SetWriteDeadline(time.Now().Add(10 * time.Second))
				if conn.WriteMessage(websocket.TextMessage, raw) != nil {
					return
				}
			case <-done:
				return
			}
		}
	}()
	defer func() { stop(); <-writerDone }()
	conn.SetReadLimit(terminal.MaxMessageSize)
	seq := 0
	for {
		kind, raw, e := conn.ReadMessage()
		if e != nil {
			return
		}
		if kind != websocket.TextMessage {
			return
		}
		m, e := terminal.Decode(raw)
		if e != nil {
			return
		}
		fail := func(err error) {
			e := sshhub.PublicError(err)
			if err == terminal.ErrInvalid {
				e = &sshhub.Error{Code: "invalid", Message: "终端消息无效"}
			}
			emit(terminal.Message(terminal.TypeError, m.SessionID, m.ChannelID, e))
		}
		switch m.Type {
		case terminal.TypeOpen:
			var payload struct {
				SessionID string `json:"sessionId"`
				Cols      int    `json:"cols"`
				Rows      int    `json:"rows"`
			}
			if json.Unmarshal(m.Payload, &payload) != nil {
				fail(terminal.ErrInvalid)
				continue
			}
			if m.SessionID == "" {
				m.SessionID = payload.SessionID
			}
			if m.ChannelID == "" {
				seq++
				m.ChannelID = "c" + strconv.Itoa(seq)
			}
			if payload.Cols == 0 {
				payload.Cols = 120
			}
			if payload.Rows == 0 {
				payload.Rows = 30
			}
			if e = manager.Open(m.SessionID, m.ChannelID, payload.Cols, payload.Rows); e != nil {
				fail(e)
				continue
			}
			trace.openChannel(m.ChannelID, m.SessionID)
		case terminal.TypeData:
			var payload struct {
				Data string `json:"data"`
			}
			if json.Unmarshal(m.Payload, &payload) != nil {
				fail(terminal.ErrInvalid)
				continue
			}
			data, e := base64.StdEncoding.DecodeString(payload.Data)
			if e != nil {
				fail(terminal.ErrInvalid)
				continue
			}
			if len(data) > 0 {
				sessionID := trace.sessionOf(m.ChannelID, m.SessionID)
				if !s.inputGate.allow(sessionID, clientID) {
					emit(inputBusyEvent(sessionID, m.ChannelID))
					continue
				}
			}
			if e = manager.Write(m.ChannelID, data); e != nil {
				if e == terminal.ErrBackpressure {
					return
				}
				fail(e)
				continue
			}
			trace.acceptInput(m.ChannelID, data)
		case terminal.TypeResize:
			var payload struct {
				Cols int `json:"cols"`
				Rows int `json:"rows"`
			}
			if json.Unmarshal(m.Payload, &payload) != nil {
				fail(terminal.ErrInvalid)
				continue
			}
			if e = manager.Resize(m.ChannelID, payload.Cols, payload.Rows); e != nil {
				fail(e)
			}
		case terminal.TypeClose:
			if e = manager.Close(m.ChannelID); e != nil {
				fail(e)
				continue
			}
			trace.closeChannel(m.ChannelID)
		case terminal.TypePing:
			var payload struct {
				T float64 `json:"t"`
			}
			if json.Unmarshal(m.Payload, &payload) != nil {
				fail(terminal.ErrInvalid)
				continue
			}
			emit(terminal.Message(terminal.TypePong, m.SessionID, m.ChannelID, payload))
		case terminal.TypePong:
		default:
			fail(terminal.ErrInvalid)
		}
	}
}
