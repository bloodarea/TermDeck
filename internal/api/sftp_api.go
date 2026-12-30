// File APIs share rooted local and verified SFTP operations, with session authorization before I/O.
// 注意事项：遵循 AGENTS.md > skills/ > 文件头注释。
// Never include raw filesystem errors, file contents, or native paths in audit/log records.
package api

import (
	"context"
	"errors"
	"io"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync"

	"termdeck/internal/auth"
	"termdeck/internal/session"
	"termdeck/internal/sftp"
	sshhub "termdeck/internal/ssh"
	"termdeck/internal/store"
	"termdeck/internal/transfer"
	"termdeck/internal/vault"
)

type fileServices struct {
	once      sync.Once
	err       error
	local     *sftp.Local
	remote    *sftp.Manager
	transfers *transfer.Manager
}

func (s *Server) InitializeFiles() error {
	s.files.once.Do(func() {
		root := s.cfg.LocalRoot
		if root == "" {
			root = "data/local"
		}
		s.files.local, s.files.err = sftp.NewLocal(root)
		if s.files.err != nil {
			return
		}
		if s.files.err = s.files.local.CleanupStaging(); s.files.err != nil {
			return
		}
		s.files.remote = sftp.New(s.hub)
		s.files.transfers = transfer.New(
			s.files.local,
			func(ctx context.Context, id string) (sftp.FileSystem, error) { return s.files.remote.Client(ctx, id) },
			transfer.WithExtraAcquire(func(ctx context.Context, id string) (transfer.ExtraFileSystem, error) {
				return s.files.remote.Dial(ctx, id)
			}),
		)
	})
	return s.files.err
}
func fileError(w http.ResponseWriter, e error) {
	if errors.Is(e, auth.ErrForbidden) || errors.Is(e, session.ErrNotFound) || errors.Is(e, vault.ErrLocked) {
		apiError(w, e)
		return
	}
	var se *sshhub.Error
	if errors.As(e, &se) {
		status := 409
		if se.Code == "forbidden" {
			status = 403
		}
		writeErr(w, status, se.Code, se.Message)
		return
	}
	status, code := sftp.ErrorCode(e)
	writeErr(w, status, code, map[string]string{"forbidden": "路径越界或禁止访问", "not_found": "文件不存在", "conflict": "目标存在或目录非空", "invalid": "文件参数无效或文本超过 1MB", "internal": "文件操作失败"}[code])
}
func (s *Server) fileAudit(r *http.Request, action, target string) error {
	p, _ := auth.FromContext(r.Context())
	return s.st.Audit(r.Context(), store.Audit{Actor: p.ID, Role: p.Role, Action: action, Target: target, Result: "requested"})
}

// Session authorization and audit must precede streaming. Never append JSON to a partial download.
func streamRemoteFile(w http.ResponseWriter, r *http.Request, fs sftp.FileSystem) {
	p := r.URL.Query().Get("path")
	clean, err := sftp.Normalize(p)
	if err != nil || clean != p || p == "/" {
		fileError(w, sftp.ErrPathEscapes)
		return
	}
	for i := 1; i <= len(p); i++ {
		if i < len(p) && p[i] != '/' {
			continue
		}
		info, e := fs.Stat(p[:i])
		if e != nil {
			fileError(w, e)
			return
		}
		if i < len(p) {
			if !info.IsDir() {
				fileError(w, sftp.ErrPathEscapes)
				return
			}
			continue
		}
		if !info.Mode().IsRegular() || info.Size() < 0 {
			fileError(w, sftp.ErrConflict)
			return
		}
		src, e := fs.Open(p)
		if e != nil {
			fileError(w, e)
			return
		}
		defer src.Close()
		w.Header().Set("Content-Type", "application/octet-stream")
		w.Header().Set("Content-Disposition", "attachment")
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Content-Length", strconv.FormatInt(info.Size(), 10))
		w.WriteHeader(http.StatusOK)
		if _, e = io.CopyN(w, src, info.Size()); e != nil {
			return
		}
	}
}

func (s *Server) handleFileRoute(w http.ResponseWriter, r *http.Request) bool {
	var id, op string
	local := false
	if strings.HasPrefix(r.URL.Path, "/api/local/") {
		local = true
		op = strings.TrimPrefix(r.URL.Path, "/api/local/")
		if op == "upload-plan" {
			s.localUploadPlan(w, r)
			return true
		}
	} else {
		parts := strings.Split(strings.TrimPrefix(r.URL.Path, "/api/sessions/"), "/")
		if len(parts) != 3 || parts[1] != "sftp" || parts[0] == "" {
			return false
		}
		id, op = parts[0], parts[2]
		target, e := s.sessions.Get(r.Context(), id)
		if e != nil {
			apiError(w, e)
			return true
		}
		if target.Protocol != "" && target.Protocol != "ssh" {
			writeErr(w, 422, "invalid", "SFTP 仅支持 SSH 会话")
			return true
		}
	}
	want := "POST"
	if op == "download" && local {
		writeErr(w, 404, "not_found", "接口不存在")
		return true
	}
	if op == "list" || op == "read" || op == "download" {
		want = "GET"
	}
	if op == "write" {
		want = "PUT"
	}
	switch op {
	case "list", "read", "download", "write", "mkdir", "rename", "chmod", "delete", "copy":
	default:
		writeErr(w, 404, "not_found", "接口不存在")
		return true
	}
	if !method(w, r, want) {
		return true
	}
	if e := s.InitializeFiles(); e != nil {
		fileError(w, e)
		return true
	}
	var fs sftp.FileSystem = s.files.local
	prefix := "local."
	if !local {
		prefix = "sftp."
		remote, e := s.files.remote.Client(r.Context(), id)
		if e != nil {
			fileError(w, e)
			return true
		}
		fs = remote
	}
	if op == "download" {
		if err := s.fileAudit(r, "sftp.download", id); err != nil {
			apiError(w, err)
		} else {
			streamRemoteFile(w, r, fs)
		}
		return true
	}
	if op == "list" || op == "read" {
		p := r.URL.Query().Get("path")
		if p == "" {
			if local {
				p = "."
			} else {
				p = "/"
			}
		}
		if op == "list" {
			entries, e := fs.List(p)
			if e != nil {
				fileError(w, e)
			} else {
				writeJSON(w, 200, map[string]any{"path": p, "entries": entries})
			}
		} else {
			content, e := sftp.Read(fs, p)
			if e != nil {
				fileError(w, e)
			} else {
				writeJSON(w, 200, map[string]any{"path": p, "content": content})
			}
		}
		return true
	}
	var in struct {
		Path      string   `json:"path"`
		From      string   `json:"from"`
		To        string   `json:"to"`
		Mode      string   `json:"mode"`
		Paths     []string `json:"paths"`
		Recursive bool     `json:"recursive"`
		Overwrite bool     `json:"overwrite"`
		Content   string   `json:"content"`
	}
	if !decode(w, r, &in) {
		return true
	}
	if (op == "rename" || op == "copy") && (in.From == "" || in.To == "") || op != "rename" && op != "copy" && op != "delete" && in.Path == "" || op == "delete" && (len(in.Paths) == 0 || len(in.Paths) > 100) {
		fileError(w, sftp.ErrInvalid)
		return true
	}
	// Audits intentionally contain only a session ID (or local), never user-provided paths/content.
	target := id
	if local {
		target = "local"
	}
	if op == "delete" || op == "chmod" || op == "write" || op == "copy" || op == "rename" {
		if e := s.fileAudit(r, prefix+op, target); e != nil {
			apiError(w, e)
			return true
		}
	}
	var e error
	switch op {
	case "mkdir":
		e = fs.Mkdir(in.Path)
	case "rename":
		e = fs.Rename(in.From, in.To)
	case "chmod":
		var n uint64
		n, e = strconv.ParseUint(in.Mode, 8, 12)
		if e != nil || len(in.Mode) < 3 || len(in.Mode) > 4 || n > 0777 {
			e = sftp.ErrInvalid
		} else {
			e = fs.Chmod(in.Path, os.FileMode(n))
		}
	case "write":
		e = sftp.Write(fs, in.Path, in.Content)
	case "copy":
		e = sftp.Copy(fs, in.From, in.To, in.Recursive, in.Overwrite)
	case "delete":
		deleted := []string{}
		failed := []map[string]string{}
		firstStatus := 0
		firstCode := ""
		for _, p := range in.Paths {
			if p == "" {
				e = sftp.ErrInvalid
			} else {
				e = fs.Remove(p, in.Recursive)
			}
			if e != nil {
				status, code := sftp.ErrorCode(e)
				if firstStatus == 0 {
					firstStatus, firstCode = status, code
				}
				publicPath := p
				if code == "forbidden" {
					publicPath = ""
				}
				failed = append(failed, map[string]string{"path": publicPath, "error": code})
			} else {
				deleted = append(deleted, p)
			}
		}
		status := 200
		out := map[string]any{"deleted": deleted, "failed": failed}
		if len(deleted) == 0 && len(failed) > 0 {
			status = firstStatus
			out["error"] = map[string]string{"code": firstCode, "message": "删除失败"}
		}
		writeJSON(w, status, out)
		return true
	}
	if e != nil {
		fileError(w, e)
		return true
	}
	if op == "copy" {
		writeJSON(w, 201, map[string]any{"copied": []map[string]string{{"from": in.From, "to": in.To}}})
	} else if op == "mkdir" {
		w.WriteHeader(201)
	} else {
		w.WriteHeader(204)
	}
	return true
}
func (s *Server) handleTransferRoute(w http.ResponseWriter, r *http.Request) bool {
	if r.URL.Path != "/api/transfers" && !strings.HasPrefix(r.URL.Path, "/api/transfers/") {
		return false
	}
	if e := s.InitializeFiles(); e != nil {
		fileError(w, e)
		return true
	}
	if r.URL.Path == "/api/transfers/upload" {
		s.handleBrowserUpload(w, r)
		return true
	}
	m := s.files.transfers
	if r.URL.Path == "/api/transfers" {
		switch r.Method {
		case "POST":
			var in transfer.Request
			if !decode(w, r, &in) {
				return true
			}
			target, e := s.sessions.Get(r.Context(), in.SessionID)
			if e != nil {
				apiError(w, e)
				return true
			}
			if target.Protocol != "" && target.Protocol != "ssh" {
				writeErr(w, 422, "invalid", "文件传输仅支持 SSH 会话")
				return true
			}
			if in.Overwrite {
				if e := s.fileAudit(r, "transfer.overwrite", in.SessionID); e != nil {
					apiError(w, e)
					return true
				}
			}
			p, _ := auth.FromContext(r.Context())
			in.SessionVersion = transferVersion(target)
			prefs, e := s.quick.Preferences(r.Context())
			if e != nil {
				quickError(w, e)
				return true
			}
			in.Tuning = transfer.TransferTuning(prefs, in.Direction)
			t, e := m.Start(auth.WithPrincipal(s.ctx, p), in)
			if e != nil {
				fileError(w, e)
			} else {
				writeJSON(w, 202, map[string]string{"transferId": t.ID, "state": "queued"})
			}
		case "GET":
			id := r.URL.Query().Get("sessionId")
			if id != "" {
				if _, e := s.sessions.Get(r.Context(), id); e != nil {
					apiError(w, e)
					return true
				}
			}
			out := []transfer.Task{}
			for _, t := range m.List(id) {
				if _, e := s.sessions.Get(r.Context(), t.SessionID); e == nil {
					out = append(out, t)
				}
			}
			writeJSON(w, 200, map[string]any{"transfers": out})
		default:
			method(w, r, "GET, POST")
		}
		return true
	}
	parts := strings.Split(strings.TrimPrefix(r.URL.Path, "/api/transfers/"), "/")
	if len(parts) > 2 || parts[0] == "" {
		writeErr(w, 404, "not_found", "接口不存在")
		return true
	}
	t, e := m.Get(parts[0])
	if e != nil {
		fileError(w, e)
		return true
	}
	target, e := s.sessions.Get(r.Context(), t.SessionID)
	if e != nil {
		apiError(w, e)
		return true
	}
	if len(parts) == 2 {
		if parts[1] == "pause" || parts[1] == "resume" {
			if !method(w, r, "POST") {
				return true
			}
			if parts[1] == "pause" {
				t, e = m.Pause(t.ID)
			} else {
				p, _ := auth.FromContext(r.Context())
				t, e = m.Resume(auth.WithPrincipal(s.ctx, p), t.ID, transferVersion(target))
			}
			if e != nil {
				if errors.Is(e, transfer.ErrPausedLimit) {
					writeErr(w, 429, "busy", "暂停的任务过多，请先取消或继续旧任务")
				} else {
					fileError(w, e)
				}
			} else {
				writeJSON(w, 200, t)
			}
			return true
		}
		if parts[1] != "download" {
			writeErr(w, 404, "not_found", "接口不存在")
			return true
		}
		if !method(w, r, "GET") {
			return true
		}
		if t.Direction != "download" || t.State != "done" {
			fileError(w, sftp.ErrConflict)
			return true
		}
		f, e := s.files.local.Open(t.LocalPath)
		if e != nil {
			fileError(w, e)
			return true
		}
		defer f.Close()
		w.Header().Set("Content-Type", "application/octet-stream")
		_, _ = io.Copy(w, f)
		return true
	}
	switch r.Method {
	case "GET":
		writeJSON(w, 200, t)
	case "DELETE":
		t, e = m.CancelWithSession(r.Context(), t.ID, transferVersion(target))
		if e != nil {
			fileError(w, e)
		} else {
			writeJSON(w, 200, map[string]string{"state": t.State})
		}
	default:
		method(w, r, "GET, DELETE")
	}
	return true
}

// Re-authenticate on every resume and refuse to append after a session was edited.
func transferVersion(target session.Session) string {
	return strings.Join([]string{target.Host, strconv.Itoa(target.Port), target.User, target.Protocol, target.UpdatedAt}, "\x00")
}
