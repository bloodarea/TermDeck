// Verify acknowledged offsets, tamper rejection, cancellation and recovery after transport loss.
// 注意事项：遵循 AGENTS.md > skills/ > 文件头注释。
package transfer

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"termdeck/internal/sftp"
)

type flakyRemote struct {
	remoteLocal
	resumedAt atomic.Int64
	failed    atomic.Bool
	offline   atomic.Bool
}

func (r *flakyRemote) Remove(p string, recursive bool) error {
	if r.offline.Load() {
		return io.ErrClosedPipe
	}
	return r.remoteLocal.Remove(p, recursive)
}

// Simulate a broken pipe after the server accepted part of the next buffer.
type brokenWriter struct {
	io.WriteCloser
	first bool
}

func (w *brokenWriter) Write(b []byte) (int, error) {
	if !w.first {
		w.first = true
		return w.WriteCloser.Write(b)
	}
	n, err := w.WriteCloser.Write(b[:17])
	if err != nil {
		return n, err
	}
	return n, io.ErrClosedPipe
}

type brokenReader struct {
	io.ReadCloser
	first bool
}

func (r *brokenReader) Read(b []byte) (int, error) {
	if r.first {
		return 0, io.ErrUnexpectedEOF
	}
	r.first = true
	return r.ReadCloser.Read(b)
}

func (r *flakyRemote) Open(p string) (io.ReadCloser, error) {
	f, err := r.remoteLocal.Open(p)
	if err != nil || r.failed.Swap(true) {
		return f, err
	}
	return &brokenReader{ReadCloser: f}, nil
}
func (r *flakyRemote) Create(p string, overwrite bool) (io.WriteCloser, error) {
	f, err := r.remoteLocal.Create(p, overwrite)
	if err != nil || r.failed.Swap(true) {
		return f, err
	}
	return &brokenWriter{WriteCloser: f}, nil
}
func (r *flakyRemote) OpenResume(p string, offset int64) (io.WriteCloser, error) {
	r.resumedAt.Store(offset)
	return r.Local.OpenResume(strings.TrimPrefix(p, "/"), offset)
}

func TestCheckpointRecovery(t *testing.T) {
	for _, direction := range []string{"upload", "download"} {
		for _, action := range []string{"continue", "cancel", "stage changed", "source changed", "target exists", "shutdown"} {
			t.Run(direction+"/"+action, func(t *testing.T) {
				l, localRoot := local(t)
				r, remoteRoot := local(t)
				remote := &flakyRemote{remoteLocal: remoteLocal{r}}
				m := New(l, func(context.Context, string) (sftp.FileSystem, error) {
					if remote.offline.Load() {
						return remoteLocal{r}, nil
					}
					return remote, nil
				})
				defer m.Close()
				src, dst := filepath.Join(localRoot, "local"), filepath.Join(remoteRoot, "remote")
				if direction == "download" {
					src, dst = dst, src
				}
				// Keep the payload larger than the dynamic 2 MiB transfer window so
				// the fake writer can fail in a second buffer.
				payload := bytes.Repeat([]byte("0123456789文件内容"), 100000)
				if err := os.WriteFile(src, payload, 0600); err != nil {
					t.Fatal(err)
				}
				ctx := context.Background()
				job, err := m.Start(ctx, Request{SessionID: "session", Direction: direction, LocalPath: "local", RemotePath: "/remote", SessionVersion: "original"})
				if err != nil {
					t.Fatal(err)
				}
				m.mu.Lock()
				finished := m.jobs[job.ID].finished
				m.mu.Unlock()
				select {
				case <-finished:
				case <-time.After(3 * time.Second):
					t.Fatal("copy stalled")
				}
				paused, err := m.Get(job.ID)
				firstBuffer := int64(transferBufferSize(int64(len(payload))))
				if err != nil || paused.State != "paused" || paused.Error == "" || paused.DoneBytes != firstBuffer {
					t.Fatal(paused, err)
				}
				if _, err = os.Stat(dst); !os.IsNotExist(err) {
					t.Fatal("incomplete target published")
				}
				if _, err = m.Resume(ctx, job.ID, "wrong"); !errors.Is(err, sftp.ErrConflict) {
					t.Fatal("session edit accepted")
				}
				part := filepath.Join(remoteRoot, ".termdeck-"+job.ID+".part")
				if direction == "download" {
					part = filepath.Join(localRoot, ".tmp", job.ID+".part")
				}
				switch action {
				case "shutdown":
					m.Close()
				case "cancel":
					if direction == "upload" {
						remote.offline.Store(true)
						if _, err := m.CancelWithSession(ctx, job.ID, "wrong"); !errors.Is(err, io.ErrClosedPipe) {
							t.Fatal("reconnected with edited session")
						}
					}
					if got, err := m.CancelWithSession(ctx, job.ID, "original"); err != nil || got.State != "canceled" {
						t.Fatal(got, err)
					}
				case "stage changed", "source changed":
					name := part
					if action == "source changed" {
						name = src
					}
					f, err := os.OpenFile(name, os.O_WRONLY, 0)
					if err != nil {
						t.Fatal(err)
					}
					_, err = f.WriteAt([]byte("changed"), 10)
					if e := f.Close(); err != nil || e != nil {
						t.Fatal(err, e)
					}
				case "target exists":
					if err := os.WriteFile(dst, []byte("keep"), 0600); err != nil {
						t.Fatal(err)
					}
				}
				if action != "cancel" && action != "shutdown" {
					continued, err := m.Resume(ctx, job.ID, "original")
					if err != nil || continued.DoneBytes != paused.DoneBytes || continued.State != "queued" {
						t.Fatal(continued, err)
					}
					if _, err = m.Resume(ctx, job.ID, "original"); !errors.Is(err, sftp.ErrConflict) {
						t.Fatal("duplicate resume")
					}
					got := waitTask(t, m, job.ID)
					if action == "continue" {
						if got.State != "done" || got.DoneBytes != int64(len(payload)) {
							t.Fatal(got)
						}
						if direction == "upload" && remote.resumedAt.Load() != paused.DoneBytes {
							t.Fatal("offset was not used")
						}
					} else if got.State != "failed" || got.Error != "conflict" {
						t.Fatal(got)
					}
				}
				if _, err := os.Stat(part); !os.IsNotExist(err) {
					t.Fatal("stage leaked")
				}
				data, err := os.ReadFile(dst)
				switch action {
				case "continue":
					if err != nil || !bytes.Equal(data, payload) {
						t.Fatal("resumed file mismatch", err)
					}
				case "target exists":
					if string(data) != "keep" {
						t.Fatal("overwrote other file")
					}
				default:
					if !os.IsNotExist(err) {
						t.Fatal("unexpected publication")
					}
				}
			})
		}
	}
}

func TestCheckpointRejectsMiddlePrefixChange(t *testing.T) {
	payload := bytes.Repeat([]byte("0123456789abcdef"), 16384)
	cp := &copyCheckpoint{}
	for start := 0; start < len(payload); start += 64 << 10 {
		cp.record(payload[start:min(start+64<<10, len(payload))])
	}
	ctx := context.Background()
	unchanged := bytes.NewReader(payload)
	if err := cp.check(ctx, unchanged, int64(len(payload))); err != nil {
		t.Fatal(err)
	}
	changed := append([]byte(nil), payload...)
	changed[len(changed)/2] ^= 0xff
	if err := cp.check(ctx, bytes.NewReader(changed), int64(len(payload))); !errors.Is(err, sftp.ErrConflict) {
		t.Fatalf("middle change accepted: %v", err)
	}
}
