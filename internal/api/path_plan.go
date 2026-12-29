// 为按路径上传生成只读清单，所有遍历仍通过本地根句柄。
// 注意事项：遵循 AGENTS.md > skills/ > 文件头注释。
// 不接受越界路径、临时目录、链接、设备或整棵本地根。
package api

import (
	"context"
	"errors"
	"net/http"
	"path"
	"path/filepath"
	"strings"
	"termdeck/internal/auth"
	"termdeck/internal/sftp"
)

type planItem struct {
	Local     string `json:"localPath"`
	Relative  string `json:"relative"`
	Directory bool   `json:"directory"`
	Size      int64  `json:"size"`
}

var errPlanSize = errors.New("upload plan too large")

func planUpload(ctx context.Context, fs *sftp.Local, root, input string) ([]planItem, error) {
	if strings.ContainsRune(input, 0) || strings.HasPrefix(input, `\\`) || strings.HasPrefix(input, "//") {
		return nil, sftp.ErrPathEscapes
	}
	for _, part := range strings.Split(filepath.ToSlash(input), "/") {
		if part == ".." || strings.EqualFold(strings.TrimRight(part, " ."), ".tmp") {
			return nil, sftp.ErrPathEscapes
		}
	}
	if filepath.IsAbs(input) {
		rel, err := filepath.Rel(root, input)
		if err != nil {
			return nil, sftp.ErrPathEscapes
		}
		input = rel
	}
	if !filepath.IsLocal(input) {
		return nil, sftp.ErrPathEscapes
	}
	name := filepath.ToSlash(filepath.Clean(input))
	if name == "." {
		return nil, sftp.ErrPathEscapes
	}
	items := []planItem{}
	var visit func(string, string, int) error
	visit = func(file, rel string, depth int) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		if depth > 64 || len(items) >= 10000 || len(file) > 4096 {
			return errPlanSize
		}
		if strings.ContainsAny(file, `\:`) || strings.ContainsAny(file, "\r\n\t") {
			return sftp.ErrPathEscapes
		}
		stat, err := fs.Stat(file)
		if err != nil {
			return err
		}
		if !stat.IsDir() && !stat.Mode().IsRegular() {
			return sftp.ErrPathEscapes
		}
		entry := planItem{Local: file, Relative: rel, Directory: stat.IsDir()}
		if !entry.Directory {
			entry.Size = stat.Size()
		}
		items = append(items, entry)
		if !entry.Directory {
			return nil
		}
		children, err := fs.List(file)
		if err != nil {
			return err
		}
		if len(children) > 10000-len(items) {
			return errPlanSize
		}
		for _, child := range children {
			if err := visit(path.Join(file, child.Name), path.Join(rel, child.Name), depth+1); err != nil {
				return err
			}
		}
		return nil
	}
	if err := visit(name, path.Base(name), 0); err != nil {
		return nil, err
	}
	return items, nil
}

func (s *Server) localUploadPlan(w http.ResponseWriter, r *http.Request) {
	if !method(w, r, "POST") {
		return
	}
	var in struct {
		SessionID string `json:"sessionId"`
		Path      string `json:"path"`
	}
	if !decode(w, r, &in) {
		return
	}
	session, err := s.sessions.Get(r.Context(), in.SessionID)
	if err != nil {
		apiError(w, err)
		return
	}
	if session.Protocol != "" && session.Protocol != "ssh" {
		writeErr(w, 422, "invalid", "SFTP 仅支持 SSH 会话")
		return
	}
	if err = s.InitializeFiles(); err != nil {
		fileError(w, err)
		return
	}
	root := s.cfg.LocalRoot
	if root == "" {
		root = "data/local"
	}
	root, err = filepath.Abs(root)
	if err != nil {
		fileError(w, err)
		return
	}
	if in.Path == "" {
		p, _ := auth.FromContext(r.Context())
		if auth.CheckAdmin(p) != nil {
			root = "."
		}
		writeJSON(w, 200, map[string]string{"root": root})
		return
	}
	items, err := planUpload(r.Context(), s.files.local, root, in.Path)
	if errors.Is(err, errPlanSize) {
		writeErr(w, 422, "invalid", "目录超过 10000 项、64 层或路径过长，请分批上传")
		return
	}
	if err != nil {
		fileError(w, err)
		return
	}
	writeJSON(w, 200, map[string]any{"items": items})
}
