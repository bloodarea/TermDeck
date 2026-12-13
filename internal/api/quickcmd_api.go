// Quick command routes expose templates, not command execution.
// 注意事项：遵循 AGENTS.md > skills/ > 文件头注释。
// Global template mutations require admin; command content is excluded from audits.
package api

import (
	"errors"
	"net/http"
	"strings"
	"termdeck/internal/auth"
	"termdeck/internal/quickcmd"
)

func quickError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, quickcmd.ErrInvalid):
		writeErr(w, 422, "invalid", "命令或偏好字段无效（不允许未知键或敏感键）")
	case errors.Is(err, quickcmd.ErrNotFound):
		writeErr(w, 404, "not_found", "快捷命令不存在")
	default:
		apiError(w, err)
	}
}
func (s *Server) handleQuickCommands(w http.ResponseWriter, r *http.Request) {
	path := strings.TrimPrefix(r.URL.Path, "/api/quick-commands")
	id := strings.TrimPrefix(path, "/")
	if path != "" && (id == "" || strings.Contains(id, "/")) {
		writeErr(w, 404, "not_found", "接口不存在")
		return
	}
	if r.Method == "GET" && path == "" {
		out, err := s.quick.List(r.Context())
		if err != nil {
			quickError(w, err)
			return
		}
		writeJSON(w, 200, map[string]any{"commands": out})
		return
	}
	if (path == "" && r.Method != "POST") || (path != "" && r.Method != "PUT" && r.Method != "DELETE") {
		if path == "" {
			method(w, r, "GET, POST")
		} else {
			method(w, r, "PUT, DELETE")
		}
		return
	}
	p, _ := auth.FromContext(r.Context())
	if auth.CheckAdmin(p) != nil {
		apiError(w, auth.ErrForbidden)
		return
	}
	if r.Method == "DELETE" {
		if err := s.quick.Delete(r.Context(), id); err != nil {
			quickError(w, err)
			return
		}
		w.WriteHeader(204)
		return
	}
	var in quickcmd.Input
	if !decode(w, r, &in) {
		return
	}
	out, err := s.quick.Save(r.Context(), id, in)
	if err != nil {
		quickError(w, err)
		return
	}
	status := 200
	if r.Method == "POST" {
		status = 201
	}
	writeJSON(w, status, map[string]any{"command": out})
}
