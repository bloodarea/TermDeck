// Browser upload route currently accepts only the resumable chunk protocol.
// 注意事项：遵循 AGENTS.md > skills/ > 文件头注释。
// The removed single-request multipart mode deliberately returns 404 rather than restoring a file size cap.
package api

import "net/http"

func (s *Server) handleBrowserUpload(w http.ResponseWriter, r *http.Request) {
	if !r.URL.Query().Has("resume") {
		writeErr(w, 404, "not_found", "接口不存在")
		return
	}
	s.handleResumableUpload(w, r)
}
