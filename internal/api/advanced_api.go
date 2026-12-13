// Advanced REST routes authorize every session and never expose vault secrets.
// 注意事项：遵循 AGENTS.md > skills/ > 文件头注释。
// Forward listeners are runtime resources, not persisted configuration.
package api

import (
	"errors"
	"net/http"
	"os"
	"strings"

	"termdeck/internal/auth"
	"termdeck/internal/privacy"
	sshhub "termdeck/internal/ssh"
	"termdeck/internal/store"
	"termdeck/internal/transcript"
)

func (s *Server) advancedAudit(r *http.Request, action, target, result string) error {
	p, _ := auth.FromContext(r.Context())
	return s.st.Audit(r.Context(), store.Audit{Actor: p.ID, Role: p.Role, Action: action, Target: target, Result: result, RemoteAddr: r.RemoteAddr})
}
func (s *Server) handleAdvancedRoute(w http.ResponseWriter, r *http.Request) bool {
	if r.URL.Path == "/api/portforwards" {
		switch r.Method {
		case "GET":
			id := r.URL.Query().Get("sessionId")
			if id != "" {
				if _, e := s.sessions.Get(r.Context(), id); e != nil {
					apiError(w, e)
					return true
				}
			}
			out := []sshhub.Forward{}
			for _, f := range s.forwards.List() {
				if id != "" && f.SessionID != id {
					continue
				}
				if _, e := s.sessions.Get(r.Context(), f.SessionID); e == nil {
					out = append(out, f)
				}
			}
			writeJSON(w, 200, map[string]any{"forwards": out})
		case "POST":
			var in sshhub.Forward
			if !decode(w, r, &in) {
				return true
			}
			if _, e := s.sessions.Get(r.Context(), in.SessionID); e != nil {
				apiError(w, e)
				return true
			}
			f, e := s.forwards.Open(r.Context(), in)
			if e != nil {
				advancedError(w, e)
				return true
			}
			if e = s.advancedAudit(r, forwardAuditAction("create", f.Type), f.SessionID, "ok"); e != nil {
				_ = s.forwards.Delete(f.ID)
				apiError(w, e)
				return true
			}
			writeJSON(w, 201, f)
		default:
			method(w, r, "GET, POST")
		}
		return true
	}
	if strings.HasPrefix(r.URL.Path, "/api/portforwards/") {
		if !method(w, r, "DELETE") {
			return true
		}
		id := strings.TrimPrefix(r.URL.Path, "/api/portforwards/")
		f, e := s.forwards.Get(id)
		if e != nil {
			apiError(w, e)
			return true
		}
		if _, e = s.sessions.Get(r.Context(), f.SessionID); e != nil {
			apiError(w, e)
			return true
		}
		if e = s.advancedAudit(r, forwardAuditAction("delete", f.Type), f.SessionID, "ok"); e != nil {
			apiError(w, e)
			return true
		}
		_ = s.forwards.Delete(id)
		w.WriteHeader(204)
		return true
	}
	if !strings.HasPrefix(r.URL.Path, "/api/sessions/") {
		return false
	}
	parts := strings.Split(strings.TrimPrefix(r.URL.Path, "/api/sessions/"), "/")
	if len(parts) < 2 || parts[1] != "logs" {
		return false
	}
	if !method(w, r, "GET") {
		return true
	}
	if _, e := s.sessions.Get(r.Context(), parts[0]); e != nil {
		apiError(w, e)
		return true
	}
	if len(parts) == 2 {
		logs, e := transcript.ListEntries(s.logDir(), parts[0])
		if os.IsNotExist(e) {
			logs, e = []transcript.Entry{}, nil
		}
		if e != nil {
			writeErr(w, 500, "internal", "无法读取会话日志")
			return true
		}
		writeJSON(w, 200, map[string]any{"logs": logs})
		return true
	}
	if len(parts) != 3 {
		writeErr(w, 403, "forbidden", "日志路径无效")
		return true
	}
	data, e := transcript.Read(s.logDir(), parts[0], parts[2])
	if errors.Is(e, transcript.ErrTooLarge) {
		writeErr(w, 413, "invalid", "会话日志下载不能超过 5MB")
		return true
	}
	if e != nil {
		writeErr(w, 404, "not_found", "日志不存在、路径无效或超过 5MB")
		return true
	}
	masked, e := maskTranscriptDownload(data)
	if e != nil {
		writeErr(w, 500, "internal", "无法安全读取会话日志")
		return true
	}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("Content-Disposition", "attachment; filename=\""+parts[2]+"\"")
	w.WriteHeader(200)
	_, _ = w.Write(masked)
	return true
}

// maskTranscriptDownload fails closed if scanner lookup or masking panics.
func maskTranscriptDownload(data []byte) (masked []byte, err error) {
	defer func() {
		if recover() != nil {
			masked = nil
			err = errors.New("transcript masking failed")
		}
	}()
	scanner := privacy.Default()
	if scanner == nil {
		return nil, errors.New("transcript scanner unavailable")
	}
	text, _ := scanner.Mask(string(data))
	return []byte(text), nil
}

// Keep legacy local action names; new modes are explicitly distinguishable.
func forwardAuditAction(operation, kind string) string {
	if kind == "remote" || kind == "dynamic" {
		return "portforward." + kind + "." + operation
	}
	return "portforward." + operation
}

func advancedError(w http.ResponseWriter, e error) {
	p := sshhub.PublicError(e)
	status := 502
	switch p.Code {
	case "invalid":
		status = 422
	case "vault_locked":
		status = 423
	case "forbidden":
		status = 403
	case "not_found":
		status = 404
	case "hostkey_unknown", "hostkey_changed":
		status = 409
	}
	writeJSON(w, status, map[string]any{"error": p})
}
