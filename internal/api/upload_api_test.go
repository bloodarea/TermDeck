// Browser upload compatibility boundary and isolated upload filesystem helper.
// 注意事项：遵循 AGENTS.md > skills/ > 文件头注释。
package api

import (
	"bytes"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"termdeck/internal/sftp"
)

type uploadTarget struct{ *sftp.Local }

func (r uploadTarget) Create(p string, overwrite bool) (io.WriteCloser, error) {
	return r.Local.Create(strings.TrimPrefix(p, "/"), overwrite)
}
func (r uploadTarget) Rename(a, b string) error {
	return r.Local.Rename(strings.TrimPrefix(a, "/"), strings.TrimPrefix(b, "/"))
}
func (r uploadTarget) Remove(p string, recursive bool) error {
	return r.Local.Remove(strings.TrimPrefix(p, "/"), recursive)
}

func TestLegacyMultipartUploadRemoved(t *testing.T) {
	s, _, _, _, admin, _ := apiFixture(t)
	if err := s.InitializeFiles(); err != nil {
		t.Fatal(err)
	}
	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	if err := writer.WriteField("sessionId", "legacy"); err != nil {
		t.Fatal(err)
	}
	if err := writer.WriteField("remotePath", "/legacy.bin"); err != nil {
		t.Fatal(err)
	}
	if _, err := writer.CreateFormFile("file", "legacy.bin"); err != nil {
		t.Fatal(err)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodPost, "/api/transfers/upload", &body)
	req.Header.Set("Content-Type", writer.FormDataContentType())
	req.AddCookie(admin)
	resp := httptest.NewRecorder()
	s.Handler().ServeHTTP(resp, req)
	if resp.Code != http.StatusNotFound {
		t.Fatalf("legacy multipart status %d want 404", resp.Code)
	}
	if _, err := s.files.local.Stat("legacy.bin"); !os.IsNotExist(err) {
		t.Fatalf("legacy upload created file: %v", err)
	}
}
