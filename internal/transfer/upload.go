// Browser uploads stream directly to a remote staging file without buffering file bytes.
// 注意事项：遵循 AGENTS.md > skills/ > 文件头注释。
// Publication occurs only after the entire multipart body validates; every failure removes staging.
package transfer

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"io"
	"path"
	"termdeck/internal/sftp"
	"time"
)

const UploadLimit int64 = 64 << 20

var ErrTooLarge = errors.New("upload too large")

// Receive consumes the request before returning; its task/progress remain queryable afterwards.
func (m *Manager) Receive(ctx context.Context, id, to string, src io.Reader, validate func() error) (Task, error) {
	remotePath, e := sftp.Normalize(to)
	if e != nil {
		return Task{}, e
	}
	if id == "" || to == "" || remotePath == "/" {
		return Task{}, sftp.ErrInvalid
	}
	b := make([]byte, 16)
	if _, e = rand.Read(b); e != nil {
		return Task{}, e
	}
	tid := hex.EncodeToString(b)
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	now := time.Now().UTC()
	j := &job{Task: Task{ID: tid, SessionID: id, RemotePath: remotePath, Direction: "upload", State: "running", CreatedAt: now, UpdatedAt: now}, ctx: ctx, cancel: cancel, finished: make(chan struct{})}
	m.mu.Lock()
	if m.closed || len(m.jobs) >= 1000 {
		m.mu.Unlock()
		return Task{}, sftp.ErrConflict
	}
	if m.slots[id] == nil {
		m.slots[id] = make(chan struct{}, 2)
	}
	slot := m.slots[id]
	m.jobs[tid] = j
	m.wg.Add(1)
	m.mu.Unlock()
	defer m.wg.Done()
	defer close(j.finished)
	if closer, ok := src.(io.Closer); ok {
		stopRead := context.AfterFunc(ctx, func() { _ = closer.Close() })
		defer stopRead()
	}

	m.emit(j.Task)
	e = func() error {
		select {
		case slot <- struct{}{}:
			defer func() { <-slot }()
		case <-ctx.Done():
			return ctx.Err()
		}
		remote, e := m.acquire(ctx, id)
		if e != nil {
			return e
		}
		part := path.Join(path.Dir(remotePath), ".termdeck-"+tid+".tmp")
		dst, e := remote.Create(part, false)
		if e != nil {
			return e
		}
		defer remote.Remove(part, false)
		defer dst.Close()
		stop := context.AfterFunc(ctx, func() { _ = dst.Close() })
		defer stop()
		buf := make([]byte, 64<<10)
		last := time.Now()
		for {
			if e = ctx.Err(); e != nil {
				return e
			}
			n, re := src.Read(buf)
			if n > 0 {
				m.mu.Lock()
				over := j.DoneBytes+int64(n) > UploadLimit
				m.mu.Unlock()
				if over {
					return ErrTooLarge
				}
				wn, we := dst.Write(buf[:n])
				if we != nil {
					return we
				}
				if wn != n {
					return io.ErrShortWrite
				}
				m.mu.Lock()
				j.DoneBytes += int64(n)
				j.UpdatedAt = time.Now().UTC()
				out := j.Task
				m.mu.Unlock()
				if time.Since(last) >= 100*time.Millisecond {
					m.emit(out)
					last = time.Now()
				}
			}
			if re != nil {
				if re != io.EOF {
					return re
				}
				break
			}
		}
		if validate != nil {
			if e = validate(); e != nil {
				return e
			}
		}
		if e = dst.Close(); e != nil {
			return e
		}
		m.mu.Lock()
		defer m.mu.Unlock()
		if e = ctx.Err(); e != nil {
			return e
		}
		if committer, ok := remote.(interface {
			Commit(string, string, bool) error
		}); ok {
			e = committer.Commit(part, remotePath, false)
		} else {
			e = remote.Rename(part, remotePath)
		}
		if e == nil {
			j.State = "done"
			j.TotalBytes = j.DoneBytes
		}
		return e
	}()
	m.finish(j, e)
	out, _ := m.Get(tid)
	return out, e
}
