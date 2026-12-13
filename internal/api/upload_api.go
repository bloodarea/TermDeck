// Multipart upload fields precede a single file, streamed to the remote transfer manager.
// 注意事项：遵循 AGENTS.md > skills/ > 文件头注释。
// No multipart filename or body content is trusted as an instruction or native path.
package api

import (
	"errors"
	"io"
	"net/http"
	"termdeck/internal/session"
	"termdeck/internal/sftp"
	"termdeck/internal/transfer"
)

func (s *Server) handleBrowserUpload(w http.ResponseWriter, r *http.Request) {
	if !method(w, r, "POST") {
		return
	}
	reader, e := r.MultipartReader()
	if e != nil {
		fileError(w, sftp.ErrInvalid)
		return
	}
	fields := map[string]string{}
	for i := 0; i < 3; i++ {
		part, e := reader.NextPart()
		if e != nil {
			fileError(w, sftp.ErrInvalid)
			return
		}
		name := part.FormName()
		if name != "file" {
			if (name != "sessionId" && name != "remotePath") || fields[name] != "" {
				fileError(w, sftp.ErrInvalid)
				return
			}
			raw, e := io.ReadAll(io.LimitReader(part, 4097))
			part.Close()
			if e != nil || len(raw) > 4096 {
				fileError(w, sftp.ErrInvalid)
				return
			}
			fields[name] = string(raw)
			continue
		}
		if fields["sessionId"] == "" || fields["remotePath"] == "" {
			writeErr(w, 422, "invalid", "sessionId和remotePath必须位于file之前")
			return
		}
		target, e := s.sessions.Get(r.Context(), fields["sessionId"])
		if e != nil {
			apiError(w, e)
			return
		}
		if target.Protocol != "" && target.Protocol != "ssh" {
			apiError(w, session.ErrInvalid)
			return
		}
		if e = s.fileAudit(r, "transfer.upload", target.ID); e != nil {
			apiError(w, e)
			return
		}
		out, e := s.files.transfers.Receive(r.Context(), target.ID, fields["remotePath"], struct {
			io.Reader
			io.Closer
		}{part, r.Body}, func() error {
			_, e := reader.NextPart()
			if e == io.EOF {
				return nil
			}
			if e == nil {
				return sftp.ErrInvalid
			}
			return e
		})
		if e != nil {
			var max *http.MaxBytesError
			if errors.Is(e, transfer.ErrTooLarge) || errors.As(e, &max) {
				writeErr(w, 413, "invalid", "文件不能超过64MB")
			} else {
				fileError(w, e)
			}
			return
		}
		writeJSON(w, 202, map[string]string{"transferId": out.ID})
		return
	}
	fileError(w, sftp.ErrInvalid)
}
