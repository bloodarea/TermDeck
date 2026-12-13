// Preference routes persist a validated partial merge for the authenticated user.
// 注意事项：遵循 AGENTS.md > skills/ > 文件头注释。
// No client-provided user identity or sensitive fields are accepted.
package api

import "net/http"

func (s *Server) handlePreferences(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case "GET":
		out, err := s.quick.Preferences(r.Context())
		if err != nil {
			quickError(w, err)
			return
		}
		writeJSON(w, 200, map[string]any{"preferences": out})
	case "PUT":
		var in struct {
			Preferences map[string]any `json:"preferences"`
		}
		if !decode(w, r, &in) {
			return
		}
		out, err := s.quick.MergePreferences(r.Context(), in.Preferences)
		if err != nil {
			quickError(w, err)
			return
		}
		writeJSON(w, 200, map[string]any{"preferences": out})
	default:
		method(w, r, "GET, PUT")
	}
}
