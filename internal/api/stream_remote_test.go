// 测试浏览器下载流边界、文件长度和非普通文件拦截。
// 注意事项：遵循 AGENTS.md > skills/ > 文件头注释。
package api

import (
	"bytes"
	"io"
	"net/http/httptest"
	"os"
	"strconv"
	"termdeck/internal/sftp"
	"testing"
	"testing/fstest"
)

type browserRemote struct {
	sftp.FileSystem
	files fstest.MapFS
}

func (f browserRemote) Stat(p string) (os.FileInfo, error)   { return f.files.Lstat(p[1:]) }
func (f browserRemote) Open(p string) (io.ReadCloser, error) { return f.files.Open(p[1:]) }
func TestStreamRemoteFile(t *testing.T) {
	data := bytes.Repeat([]byte{0, 255, 13}, 500000)
	fs := browserRemote{files: fstest.MapFS{"folder/data": {Data: data}, "empty": {}, "link": {Mode: os.ModeSymlink, Data: []byte("folder")}, "folder": {Mode: os.ModeDir}}}
	for _, p := range []string{"/folder/data", "/empty", "/folder", "/../data", "/link", "/link/data", "/", "relative"} {
		r := httptest.NewRequest("GET", "/download?path="+p, nil)
		w := httptest.NewRecorder()
		streamRemoteFile(w, r, fs)
		if p == "/folder/data" || p == "/empty" {
			want := fs.files[p[1:]].Data
			if w.Code != 200 || !bytes.Equal(w.Body.Bytes(), want) || w.Header().Get("Content-Length") != strconv.Itoa(len(want)) {
				t.Errorf("bad response for %s: %d", p, w.Code)
			}
		} else if w.Code < 400 {
			t.Errorf("unexpected access to %s", p)
		}
	}
}
