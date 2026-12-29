// 按路径上传的清单、根目录和会话权限测试。
// 注意事项：遵循 AGENTS.md > skills/ > 文件头注释。
package api

import (
	"context"
	"os"
	"path/filepath"
	"termdeck/internal/session"
	"testing"
)

func TestPathUploadPlan(t *testing.T) {
	s, ts, repo, _, admin, agent := apiFixture(t)
	target, err := repo.Create(context.Background(), session.Session{Name: "plan", Host: "localhost", Port: 22, User: "u", AuthType: session.AuthPassword})
	if err != nil {
		t.Fatal(err)
	}
	root := s.cfg.LocalRoot
	if err = os.MkdirAll(filepath.Join(root, "镜像", "empty"), 0700); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(root, "镜像", "image.iso")
	if err = os.WriteFile(file, []byte("iso"), 0600); err != nil {
		t.Fatal(err)
	}
	const route = "/api/local/upload-plan"
	body := map[string]string{"sessionId": target.ID, "path": "镜像"}
	request(t, ts, nil, "POST", route, body, 401)
	request(t, ts, agent, "POST", route, body, 403)
	items := request(t, ts, admin, "POST", route, body, 200)["items"].([]any)
	if len(items) != 3 || items[0].(map[string]any)["relative"] != "镜像" {
		t.Fatal("missing root or empty folder")
	}
	body["path"] = file
	item := request(t, ts, admin, "POST", route, body, 200)["items"].([]any)[0].(map[string]any)
	if item["localPath"] != "镜像/image.iso" || item["relative"] != "image.iso" || item["size"] != float64(3) {
		t.Fatal("file mapping")
	}
	for _, bad := range []string{".", root, filepath.Dir(root), "../file", ".tmp/file", ".TMP/file", "镜像/../file", "//server/share"} {
		body["path"] = bad
		request(t, ts, admin, "POST", route, body, 403)
	}
	if os.Symlink(file, filepath.Join(root, "link")) == nil {
		body["path"] = "link"
		request(t, ts, admin, "POST", route, body, 403)
	}
}
