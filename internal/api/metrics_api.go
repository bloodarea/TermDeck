// Metrics routes authorize the session before reading even a cached remote sample.
// 注意事项：遵循 AGENTS.md > skills/ > 文件头注释。
// Cached results are keyed by session ID, configuration revision and collection mode, never host alone.
package api

import (
	"net/http"
	"strings"
)

func (s *Server) handleMetricsRoute(w http.ResponseWriter, r *http.Request) bool {
	parts := strings.Split(strings.TrimPrefix(r.URL.Path, "/api/sessions/"), "/")
	if len(parts) != 2 || parts[0] == "" || parts[1] != "metrics" {
		return false
	}
	if !method(w, r, "GET") {
		return true
	}
	target, err := s.sessions.Get(r.Context(), parts[0])
	if err != nil {
		apiError(w, err)
		return true
	}
	if target.Protocol != "" && target.Protocol != "ssh" {
		writeErr(w, 422, "invalid", "监控仅支持 SSH 会话")
		return true
	}
	writeJSON(w, 200, s.metrics.CollectWithHost(r.Context(), target.ID, target.UpdatedAt, target.Host))
	return true
}
