// Session REST handlers delegate validation, scope checks and persistence to the repository.
// 注意事项：遵循 AGENTS.md > skills/ > 文件头注释。
// DTOs never include credential references or plaintext secrets, including export.
package api

import (
	"io"
	"net/http"
	"strings"
	"termdeck/internal/auth"
	"termdeck/internal/session"
)

func (s *Server) handleSessions(w http.ResponseWriter, r *http.Request) {
	if s.handleSSHRoute(w, r) {
		return
	}
	path := strings.TrimPrefix(r.URL.Path, "/api/sessions")
	if path == "" {
		switch r.Method {
		case "GET":
			f := session.Filter{Query: r.URL.Query().Get("q")}
			if r.URL.Query().Has("group") {
				g := r.URL.Query().Get("group")
				f.Group = &g
			}
			list, err := s.sessions.ListFiltered(r.Context(), f)
			if err != nil {
				apiError(w, err)
				return
			}
			writeJSON(w, 200, map[string]any{"sessions": list})
		case "POST":
			var in session.Input
			if !decode(w, r, &in) {
				return
			}
			created, err := s.sessions.CreateWithCredential(r.Context(), in)
			if err != nil {
				apiError(w, err)
				return
			}
			writeJSON(w, 201, map[string]any{"session": created, "warnings": session.ConfigWarnings(created)})
		default:
			method(w, r, "GET, POST")
		}
		return
	}
	switch path {
	case "/export":
		if !method(w, r, "GET") {
			return
		}
		p, _ := auth.FromContext(r.Context())
		if auth.CheckAdmin(p) != nil {
			apiError(w, auth.ErrForbidden)
			return
		}
		var ids []string
		if raw := r.URL.Query().Get("ids"); raw != "" {
			ids = strings.Split(raw, ",")
		}
		out, err := s.sessions.Export(r.Context(), ids)
		if err != nil {
			apiError(w, err)
			return
		}
		writeJSON(w, 200, out)
		return
	case "/import":
		if !method(w, r, "POST") {
			return
		}
		p, _ := auth.FromContext(r.Context())
		if auth.CheckAdmin(p) != nil {
			apiError(w, auth.ErrForbidden)
			return
		}
		raw, err := io.ReadAll(r.Body)
		if err != nil {
			writeErr(w, 413, "invalid", "导入不能超过2MB")
			return
		}
		version, items, err := session.ParseImport(raw)
		if err != nil {
			apiError(w, err)
			return
		}
		out, err := s.sessions.Import(r.Context(), version, items)
		if err != nil {
			apiError(w, err)
			return
		}
		writeJSON(w, 200, out)
		return
	case "/reorder":
		if !method(w, r, "POST") {
			return
		}
		var in struct {
			Group string   `json:"group"`
			IDs   []string `json:"ids"`
		}
		if !decode(w, r, &in) {
			return
		}
		list, err := s.sessions.Reorder(r.Context(), in.Group, in.IDs)
		if err != nil {
			apiError(w, err)
			return
		}
		writeJSON(w, 200, map[string]any{"sessions": list})
		return
	}
	parts := strings.Split(strings.TrimPrefix(path, "/"), "/")
	id := parts[0]
	if id == "" || len(parts) > 2 {
		writeErr(w, 404, "not_found", "接口不存在")
		return
	}
	if len(parts) == 2 {
		if parts[1] != "clone" {
			writeErr(w, 404, "not_found", "接口不存在")
			return
		}
		if !method(w, r, "POST") {
			return
		}
		var in struct {
			Name string `json:"name"`
		}
		if !decode(w, r, &in) {
			return
		}
		created, err := s.sessions.Clone(r.Context(), id, in.Name)
		if err != nil {
			apiError(w, err)
			return
		}
		writeJSON(w, 201, map[string]any{"session": created})
		return
	}
	switch r.Method {
	case "GET":
		got, err := s.sessions.Get(r.Context(), id)
		if err != nil {
			apiError(w, err)
			return
		}
		writeJSON(w, 200, map[string]any{"session": got})
	case "PUT":
		var in session.Input
		if !decode(w, r, &in) {
			return
		}
		got, err := s.sessions.UpdateWithCredential(r.Context(), id, in)
		if err != nil {
			apiError(w, err)
			return
		}
		writeJSON(w, 200, map[string]any{"session": got, "warnings": session.ConfigWarnings(got)})
	case "PATCH":
		var in session.Patch
		if !decode(w, r, &in) {
			return
		}
		got, err := s.sessions.Patch(r.Context(), id, in)
		if err != nil {
			apiError(w, err)
			return
		}
		writeJSON(w, 200, map[string]any{"session": got, "warnings": session.ConfigWarnings(got)})
	case "DELETE":
		if err := s.sessions.Delete(r.Context(), id); err != nil {
			apiError(w, err)
			return
		}
		s.forwards.CloseSession(id)
		_ = s.hub.Close(id)
		w.WriteHeader(204)
	default:
		method(w, r, "GET, PUT, PATCH, DELETE")
	}
}
