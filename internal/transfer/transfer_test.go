// Transfer tests validate state ordering, bounded concurrency, cleanup and cancel publication races.
// 注意事项：遵循 AGENTS.md > skills/ > 文件头注释。
package transfer

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"termdeck/internal/sftp"
	"testing"
	"time"
)

type remoteLocal struct{ *sftp.Local }

func (r remoteLocal) Stat(p string) (os.FileInfo, error) {
	return r.Local.Stat(strings.TrimPrefix(p, "/"))
}
func (r remoteLocal) Open(p string) (io.ReadCloser, error) {
	return r.Local.Open(strings.TrimPrefix(p, "/"))
}
func (r remoteLocal) Create(p string, b bool) (io.WriteCloser, error) {
	return r.Local.Create(strings.TrimPrefix(p, "/"), b)
}
func (r remoteLocal) Rename(a, b string) error {
	return r.Local.Rename(strings.TrimPrefix(a, "/"), strings.TrimPrefix(b, "/"))
}
func (r remoteLocal) Remove(p string, b bool) error {
	return r.Local.Remove(strings.TrimPrefix(p, "/"), b)
}
func local(t *testing.T) (*sftp.Local, string) {
	t.Helper()
	root := t.TempDir()
	l, e := sftp.NewLocal(root)
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { _ = l.Close() })
	return l, root
}
func waitTask(t *testing.T, m *Manager, id string) Task {
	t.Helper()
	deadline := time.After(5 * time.Second)
	tick := time.NewTicker(time.Millisecond)
	defer tick.Stop()
	for {
		v, e := m.Get(id)
		if e != nil {
			t.Fatal(e)
		}
		if terminal(v.State) {
			return v
		}
		select {
		case <-deadline:
			t.Fatal("task did not settle")
		case <-tick.C:
		}
	}
}
func TestTransferContentAndStates(t *testing.T) {
	for _, c := range []struct {
		total int64
		want  int
	}{
		{0, 32 << 10}, {100 << 10, 100 << 10}, {2 << 20, 2 << 20}, {512 << 20, 2 << 20},
	} {
		if got := transferBufferSize(c.total); got != c.want {
			t.Fatalf("buffer size for %d = %d, want %d", c.total, got, c.want)
		}
	}
	l, root := local(t)
	r, _ := local(t)
	if e := sftp.Write(l, "source", "transfer payload 世界\n"); e != nil {
		t.Fatal(e)
	}
	m := New(l, func(context.Context, string) (sftp.FileSystem, error) { return remoteLocal{r}, nil })
	defer m.Close()
	var mu sync.Mutex
	states := map[string][]string{}
	unsubscribe := m.Subscribe(func(task Task) { mu.Lock(); states[task.ID] = append(states[task.ID], task.State); mu.Unlock() })
	defer unsubscribe()
	up, e := m.Start(context.Background(), Request{SessionID: "s", Direction: "upload", LocalPath: "source", RemotePath: "/remote"})
	if e != nil {
		t.Fatal(e)
	}
	if got := waitTask(t, m, up.ID); got.State != "done" || got.DoneBytes != got.TotalBytes || got.TotalBytes == 0 {
		t.Fatal(got)
	}
	down, e := m.Start(context.Background(), Request{SessionID: "s", Direction: "download", LocalPath: "received", RemotePath: "/remote"})
	if e != nil {
		t.Fatal(e)
	}
	if got := waitTask(t, m, down.ID); got.State != "done" {
		t.Fatal(got)
	}
	a, _ := sftp.Read(l, "source")
	b, _ := sftp.Read(l, "received")
	if a != b {
		t.Fatal("content mismatch")
	}
	if _, e = m.Cancel(up.ID); !errors.Is(e, sftp.ErrConflict) {
		t.Fatal(e)
	}
	fail, e := m.Start(context.Background(), Request{SessionID: "s", Direction: "download", LocalPath: "received", RemotePath: "/remote"})
	if e != nil {
		t.Fatal(e)
	}
	if got := waitTask(t, m, fail.ID); got.State != "failed" || got.Error != "conflict" {
		t.Fatal(got)
	}
	mu.Lock()
	for _, id := range []string{up.ID, down.ID} {
		st := states[id]
		if len(st) < 3 || st[0] != "queued" || st[1] != "running" || st[len(st)-1] != "done" {
			t.Fatal(st)
		}
	}
	mu.Unlock()
	parts, _ := filepath.Glob(filepath.Join(root, ".tmp", "*.part"))
	if len(parts) != 0 {
		t.Fatal("parts remain")
	}
	for _, req := range []Request{{SessionID: "s", Direction: "upload", LocalPath: "../escape", RemotePath: "/x"}, {SessionID: "s", Direction: "download", LocalPath: "/absolute", RemotePath: "/x"}, {SessionID: "s", Direction: "download", LocalPath: "x", RemotePath: "/../../escape"}} {
		if _, e = m.Start(context.Background(), req); !errors.Is(e, sftp.ErrPathEscapes) {
			t.Fatal(e)
		}
	}
}

type stalledUploadFS struct{ remoteLocal }

func (f stalledUploadFS) Create(p string, b bool) (io.WriteCloser, error) {
	w, err := f.remoteLocal.Create(p, b)
	if err != nil {
		return nil, err
	}
	return &stalledWriteCloser{WriteCloser: w, release: make(chan struct{})}, nil
}

type stalledWriteCloser struct {
	io.WriteCloser
	once    sync.Once
	release chan struct{}
	blocked bool
}

func (w *stalledWriteCloser) Write(b []byte) (int, error) {
	if !w.blocked {
		w.blocked = true
		return w.WriteCloser.Write(b)
	}
	<-w.release
	return 0, io.ErrClosedPipe
}
func (w *stalledWriteCloser) Close() error {
	w.once.Do(func() { close(w.release) })
	return w.WriteCloser.Close()
}

func TestDuplicateUploadJoinsActiveJob(t *testing.T) {
	l, root := local(t)
	r, _ := local(t)
	if err := os.WriteFile(filepath.Join(root, "source"), make([]byte, 2<<20+1), 0600); err != nil {
		t.Fatal(err)
	}
	m := New(l, func(context.Context, string) (sftp.FileSystem, error) { return stalledUploadFS{remoteLocal{r}}, nil })
	defer m.Close()
	req := Request{SessionID: "dup", Direction: "upload", LocalPath: "source", RemotePath: "/remote"}
	first, e := m.Start(context.Background(), req)
	if e != nil {
		t.Fatal(e)
	}
	deadline := time.Now().Add(3 * time.Second)
	for {
		if v, _ := m.Get(first.ID); v.DoneBytes > 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("no streaming progress")
		}
		time.Sleep(time.Millisecond)
	}
	second, e := m.Start(context.Background(), req)
	if e != nil || second.ID != first.ID {
		t.Fatal("duplicate request did not join the active job", second, e)
	}
	if _, e = m.Start(context.Background(), Request{SessionID: "dup", Direction: "upload", LocalPath: "other", RemotePath: "/remote"}); !errors.Is(e, sftp.ErrConflict) {
		t.Fatal("different source for a busy destination must conflict", e)
	}
	if got, e := m.Cancel(first.ID); e != nil || got.State != "canceled" {
		t.Fatal(got, e)
	}
}

type stalledReader struct {
	closed chan struct{}
	once   sync.Once
	first  bool
}

func (r *stalledReader) Read(p []byte) (int, error) {
	if !r.first {
		r.first = true
		copy(p, "some data")
		return len("some data"), nil
	}
	<-r.closed
	return 0, io.ErrClosedPipe
}
func (r *stalledReader) Close() error { r.once.Do(func() { close(r.closed) }); return nil }

type slowFS struct{ sftp.FileSystem }

func (f slowFS) Open(string) (io.ReadCloser, error) {
	return &stalledReader{closed: make(chan struct{})}, nil
}
func TestCancelRunningAndQueuedCleanParts(t *testing.T) {
	l, root := local(t)
	r, _ := local(t)
	_ = sftp.Write(r, "source", "some data")
	m := New(l, func(context.Context, string) (sftp.FileSystem, error) { return slowFS{remoteLocal{r}}, nil })
	defer m.Close()
	jobs := []Task{}
	for i := 0; i < 3; i++ {
		j, e := m.Start(context.Background(), Request{SessionID: "same", Direction: "download", RemotePath: "/source", LocalPath: []string{"one", "two", "three"}[i]})
		if e != nil {
			t.Fatal(e)
		}
		jobs = append(jobs, j)
	}
	deadline := time.Now().Add(3 * time.Second)
	var cancelOrder []string
	for {
		running := []string{}
		queued := []string{}
		for _, job := range jobs {
			v, _ := m.Get(job.ID)
			if v.DoneBytes > 0 {
				running = append(running, v.ID)
			} else if v.State == "queued" {
				queued = append(queued, v.ID)
			}
		}
		if len(running) == 2 && len(queued) == 1 {
			cancelOrder = append(queued, running...)
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("no streaming progress")
		}
		time.Sleep(time.Millisecond)
	}
	// Cancel queued work first; then running work, ensuring both cleanup branches execute.
	for _, id := range cancelOrder {
		got, e := m.Cancel(id)
		if e != nil || got.State != "canceled" {
			t.Fatal(got, e)
		}
	}
	parts, _ := filepath.Glob(filepath.Join(root, ".tmp", "*.part"))
	if len(parts) != 0 {
		t.Fatal("canceled parts remain")
	}
	for _, p := range []string{"one", "two", "three"} {
		if _, e := os.Stat(filepath.Join(root, p)); !os.IsNotExist(e) {
			t.Fatal("canceled destination published")
		}
	}
}
