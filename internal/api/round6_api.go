// Round-six routes expose configuration grouping, backups and confirmed terminal dispatch.
// 注意事项：遵循 AGENTS.md > skills/ > 文件头注释。
// Authorization is preflighted before side effects; audit never contains command/body text.
package api

import (
	"errors"
	"net/http"
	"strings"
	"termdeck/internal/auth"
	"termdeck/internal/session"
	"termdeck/internal/store"
	"termdeck/internal/terminal"
)

func (s *Server) handleRound6(w http.ResponseWriter, r *http.Request) bool {
	path := r.URL.Path
	if path != "/api/groups" && path != "/api/groups/rename" && path != "/api/groups/delete" && path != "/api/backup" && path != "/api/backup/restore" && path != "/api/commands/batch" {
		return false
	}
	if path == "/api/commands/batch" {
		if method(w, r, "POST") {
			s.handleBatch(w, r)
		}
		return true
	}
	p, _ := auth.FromContext(r.Context())
	if path != "/api/groups" && auth.CheckAdmin(p) != nil {
		apiError(w, auth.ErrForbidden)
		return true
	}
	switch path {
	case "/api/groups":
		if !method(w, r, "GET") {
			return true
		}
		groups, e := s.sessions.Groups(r.Context())
		if e != nil {
			apiError(w, e)
		} else {
			writeJSON(w, 200, map[string]any{"groups": groups})
		}
	case "/api/groups/rename", "/api/groups/delete":
		if !method(w, r, "POST") {
			return true
		}
		var in struct {
			From   string  `json:"from"`
			To     string  `json:"to"`
			Name   string  `json:"name"`
			MoveTo *string `json:"moveTo"`
		}
		if !decode(w, r, &in) {
			return true
		}
		from, to := in.From, in.To
		rename := strings.HasSuffix(path, "rename")
		if !rename {
			from = in.Name
			to = session.DefaultGroup
			if in.MoveTo != nil {
				to = *in.MoveTo
			}
		}
		if e := s.sessions.MoveGroup(r.Context(), from, to, rename); e != nil {
			apiError(w, e)
		} else {
			writeJSON(w, 200, map[string]bool{"ok": true})
		}
	case "/api/backup":
		if !method(w, r, "GET") {
			return true
		}
		exp, e := s.sessions.Export(r.Context(), nil)
		if e != nil {
			apiError(w, e)
			return true
		}
		commands, e := s.quick.List(r.Context())
		if e != nil {
			apiError(w, e)
			return true
		}
		prefs, e := s.quick.Preferences(r.Context())
		if e != nil {
			apiError(w, e)
			return true
		}
		if e = s.fileAudit(r, "backup.export", ""); e != nil {
			apiError(w, e)
			return true
		}
		writeJSON(w, 200, session.Backup{Version: 1, ExportedAt: exp.ExportedAt, Sessions: exp.Sessions, QuickCommands: commands, Preferences: prefs})
	case "/api/backup/restore":
		if !method(w, r, "POST") {
			return true
		}
		var in struct {
			session.Backup
			Mode    string `json:"mode"`
			Confirm bool   `json:"confirm"`
		}
		if !decode(w, r, &in) {
			return true
		}
		if in.Mode == "replace" && !in.Confirm {
			writeErr(w, 422, "invalid", "替换恢复需明确确认")
			return true
		}
		old, e := s.sessions.List(r.Context())
		if e != nil {
			apiError(w, e)
			return true
		}
		out, e := s.sessions.Restore(r.Context(), in.Backup, in.Mode)
		if e != nil {
			apiError(w, e)
			return true
		}
		// Existing transports must not retain access to credentials/configurations removed by restore.
		for _, oldSession := range old {
			affected := in.Mode == "replace"
			for _, restored := range in.Sessions {
				if restored.ID == oldSession.ID {
					affected = true
					break
				}
			}
			if affected {
				s.forwards.CloseSession(oldSession.ID)
				_ = s.hub.Close(oldSession.ID)
				s.termMu.Lock()
				for _, managers := range s.terminals {
					for _, manager := range managers {
						manager.CloseSession(oldSession.ID)
					}
				}
				s.termMu.Unlock()
			}
		}
		writeJSON(w, 200, map[string]any{"restored": out})
	}
	return true
}

type batchResult struct {
	SessionID string `json:"sessionId"`
	OK        bool   `json:"ok"`
	Error     string `json:"error,omitempty"`
}

func (s *Server) handleBatch(w http.ResponseWriter, r *http.Request) {
	var in struct {
		SessionIDs []string `json:"sessionIds"`
		Command    string   `json:"command"`
		Confirm    bool     `json:"confirm"`
	}
	if !decode(w, r, &in) {
		return
	}
	if !in.Confirm || len(in.SessionIDs) == 0 || len(in.SessionIDs) > 100 || strings.TrimSpace(in.Command) == "" || len(in.Command) > 4096 || strings.ContainsRune(in.Command, 0) {
		writeErr(w, 422, "invalid", "需确认且命令不能超过4KB")
		return
	}
	seen := map[string]bool{}
	for _, id := range in.SessionIDs {
		if seen[id] {
			writeErr(w, 422, "invalid", "会话不能重复")
			return
		}
		seen[id] = true
		if _, e := s.sessions.Get(r.Context(), id); e != nil {
			apiError(w, e)
			return
		}
	}
	p, _ := auth.FromContext(r.Context())
	if e := s.st.Audit(r.Context(), store.Audit{Actor: p.ID, Role: p.Role, Action: "command.batch", Detail: map[string]any{"count": len(in.SessionIDs)}}); e != nil {
		apiError(w, e)
		return
	}
	s.termMu.Lock()
	managers := append([]*terminal.Manager(nil), s.terminals[p.ID]...)
	s.termMu.Unlock()
	out := make([]batchResult, 0, len(in.SessionIDs))
	for _, id := range in.SessionIDs {
		result := batchResult{SessionID: id, Error: "no_active_terminal"}
		for i := len(managers) - 1; i >= 0; i-- {
			e := managers[i].WriteSession(id, []byte(strings.TrimRight(in.Command, "\r\n")+"\r"))
			if e == nil {
				result.OK = true
				result.Error = ""
				break
			}
			if errors.Is(e, terminal.ErrBackpressure) {
				result.Error = "backpressure"
				break
			}
		}
		out = append(out, result)
	}
	writeJSON(w, 200, map[string]any{"results": out})
}
