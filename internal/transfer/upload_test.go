// Browser upload tests verify bounded streaming, final validation and staging cleanup.
// 注意事项：遵循 AGENTS.md > skills/ > 文件头注释。
package transfer

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"termdeck/internal/sftp"
	"testing"
	"time"
)

type zeros struct{}

func (zeros) Read(p []byte) (int, error) { clear(p); return len(p), nil }
func TestReceiveCancelClosesSource(t *testing.T) {
	l, _ := local(t)
	r, root := local(t)
	m := New(l, func(context.Context, string) (sftp.FileSystem, error) { return remoteLocal{r}, nil })
	defer m.Close()
	src := &stalledReader{closed: make(chan struct{})}
	done := make(chan struct{})
	go func() { defer close(done); _, _ = m.Receive(context.Background(), "s", "/canceled", src, nil) }()
	deadline := time.Now().Add(3 * time.Second)
	id := ""
	for id == "" {
		for _, task := range m.List("s") {
			if task.DoneBytes > 0 {
				id = task.ID
			}
		}
		if time.Now().After(deadline) {
			t.Fatal("upload did not start")
		}
		time.Sleep(time.Millisecond)
	}
	task, e := m.Cancel(id)
	if e != nil || task.State != "canceled" {
		t.Fatal("cancel did not settle")
	}
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("upload source not closed")
	}
	parts, _ := filepath.Glob(filepath.Join(root, ".termdeck-*.tmp"))
	if len(parts) != 0 {
		t.Fatal("canceled tmp remains")
	}
	if _, e = os.Stat(filepath.Join(root, "canceled")); !os.IsNotExist(e) {
		t.Fatal("canceled upload published")
	}
}
func TestReceiveUpload(t *testing.T) {
	l, _ := local(t)
	r, root := local(t)
	m := New(l, func(context.Context, string) (sftp.FileSystem, error) { return remoteLocal{r}, nil })
	defer m.Close()
	for _, tc := range []struct {
		name     string
		source   io.Reader
		validate func() error
		want     error
	}{{"good", strings.NewReader("payload"), nil, nil}, {"oversize", io.LimitReader(zeros{}, UploadLimit+1), nil, ErrTooLarge}, {"malformed", strings.NewReader("payload"), func() error { return sftp.ErrInvalid }, sftp.ErrInvalid}} {
		task, e := m.Receive(context.Background(), "s", "/"+tc.name, tc.source, tc.validate)
		if !errors.Is(e, tc.want) {
			t.Fatalf("%s unexpected result", tc.name)
		}
		if tc.want == nil {
			if task.State != "done" || task.DoneBytes != 7 || task.TotalBytes != 7 {
				t.Fatal("upload result incorrect")
			}
		} else if task.State != "failed" {
			t.Fatal("failed upload state incorrect")
		}
		parts, _ := filepath.Glob(filepath.Join(root, ".termdeck-*.tmp"))
		if len(parts) != 0 {
			t.Fatal("upload staging not cleaned")
		}
		if tc.want != nil {
			if _, e = os.Stat(filepath.Join(root, tc.name)); !os.IsNotExist(e) {
				t.Fatal("invalid upload published")
			}
		}
	}
	_, e := m.Receive(context.Background(), "s", "/good", strings.NewReader("changed"), nil)
	if e == nil {
		t.Fatal("silently overwrote destination")
	}
}
