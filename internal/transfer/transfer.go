// Package transfer runs bounded, cancelable server-side transfers with private staging files.
// 注意事项：遵循 AGENTS.md > skills/ > 文件头注释。
// Task errors are public codes only; cancel waits for stream closure and staging cleanup.
package transfer

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"path"
	"sort"
	"sync"
	"time"

	"termdeck/internal/sftp"
)

type Request struct {
	SessionID  string `json:"sessionId"`
	Direction  string `json:"direction"`
	LocalPath  string `json:"localPath"`
	RemotePath string `json:"remotePath"`
	Overwrite  bool   `json:"overwrite,omitempty"`
}
type Task struct {
	ID         string    `json:"transferId"`
	SessionID  string    `json:"sessionId"`
	Direction  string    `json:"direction"`
	LocalPath  string    `json:"localPath"`
	RemotePath string    `json:"remotePath"`
	DoneBytes  int64     `json:"doneBytes"`
	TotalBytes int64     `json:"totalBytes"`
	State      string    `json:"state"`
	Error      string    `json:"error,omitempty"`
	CreatedAt  time.Time `json:"createdAt"`
	UpdatedAt  time.Time `json:"updatedAt"`
}
type job struct {
	Task
	req      Request
	ctx      context.Context
	cancel   context.CancelFunc
	finished chan struct{}
}
type Acquire func(context.Context, string) (sftp.FileSystem, error)
type Manager struct {
	mu          sync.Mutex
	local       *sftp.Local
	acquire     Acquire
	jobs        map[string]*job
	slots       map[string]chan struct{}
	subscribers map[int]func(Task)
	next        int
	closed      bool
	wg          sync.WaitGroup
}

func New(local *sftp.Local, acquire Acquire) *Manager {
	return &Manager{local: local, acquire: acquire, jobs: map[string]*job{}, slots: map[string]chan struct{}{}, subscribers: map[int]func(Task){}}
}
func terminal(state string) bool { return state == "done" || state == "failed" || state == "canceled" }
func (m *Manager) Subscribe(fn func(Task)) func() {
	m.mu.Lock()
	m.next++
	id := m.next
	m.subscribers[id] = fn
	m.mu.Unlock()
	return func() { m.mu.Lock(); delete(m.subscribers, id); m.mu.Unlock() }
}
func (m *Manager) emit(t Task) {
	m.mu.Lock()
	fns := make([]func(Task), 0, len(m.subscribers))
	for _, f := range m.subscribers {
		fns = append(fns, f)
	}
	m.mu.Unlock()
	for _, f := range fns {
		f(t)
	}
}
func (m *Manager) Start(ctx context.Context, in Request) (Task, error) {
	if in.SessionID == "" || (in.Direction != "upload" && in.Direction != "download") || in.RemotePath == "" {
		return Task{}, sftp.ErrInvalid
	}
	remote, e := sftp.Normalize(in.RemotePath)
	if e != nil {
		return Task{}, e
	}
	in.RemotePath = remote
	if in.LocalPath == "" && in.Direction == "download" {
		in.LocalPath = path.Base(remote)
	}
	if in.LocalPath == "" {
		return Task{}, sftp.ErrInvalid
	}
	if _, e = m.local.Stat(in.LocalPath); e != nil && !os.IsNotExist(e) {
		return Task{}, e
	}
	b := make([]byte, 16)
	if _, e = rand.Read(b); e != nil {
		return Task{}, e
	}
	id := hex.EncodeToString(b)
	ctx, cancel := context.WithCancel(ctx)
	now := time.Now().UTC()
	j := &job{Task: Task{ID: id, SessionID: in.SessionID, Direction: in.Direction, LocalPath: in.LocalPath, RemotePath: remote, State: "queued", CreatedAt: now, UpdatedAt: now}, req: in, ctx: ctx, cancel: cancel, finished: make(chan struct{})}
	m.mu.Lock()
	if m.closed || len(m.jobs) >= 1000 {
		m.mu.Unlock()
		cancel()
		return Task{}, sftp.ErrConflict
	}
	if m.slots[in.SessionID] == nil {
		m.slots[in.SessionID] = make(chan struct{}, 2)
	}
	slot := m.slots[in.SessionID]
	m.jobs[id] = j
	m.wg.Add(1)
	out := j.Task
	m.mu.Unlock()
	m.emit(out)
	go m.run(j, slot)
	return out, nil
}
func (m *Manager) Get(id string) (Task, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if j := m.jobs[id]; j != nil {
		return j.Task, nil
	}
	return Task{}, os.ErrNotExist
}
func (m *Manager) List(sessionID string) []Task {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := []Task{}
	for _, j := range m.jobs {
		if sessionID == "" || j.SessionID == sessionID {
			out = append(out, j.Task)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].CreatedAt.Before(out[j].CreatedAt) })
	return out
}
func (m *Manager) Cancel(id string) (Task, error) {
	m.mu.Lock()
	j := m.jobs[id]
	if j == nil {
		m.mu.Unlock()
		return Task{}, os.ErrNotExist
	}
	if terminal(j.State) {
		m.mu.Unlock()
		return Task{}, sftp.ErrConflict
	}
	j.cancel()
	m.mu.Unlock()
	<-j.finished
	return m.Get(id)
}
func (m *Manager) Close() {
	m.mu.Lock()
	m.closed = true
	for _, j := range m.jobs {
		if !terminal(j.State) {
			j.cancel()
		}
	}
	m.mu.Unlock()
	m.wg.Wait()
}
func (m *Manager) run(j *job, slot chan struct{}) {
	defer m.wg.Done()
	defer close(j.finished)
	defer j.cancel()
	select {
	case slot <- struct{}{}:
		defer func() { <-slot }()
	case <-j.ctx.Done():
		m.finish(j, j.ctx.Err())
		return
	}
	if e := j.ctx.Err(); e != nil {
		m.finish(j, e)
		return
	}
	m.mu.Lock()
	j.State = "running"
	j.UpdatedAt = time.Now().UTC()
	out := j.Task
	m.mu.Unlock()
	m.emit(out)
	e := m.copy(j)
	m.finish(j, e)
}
func (m *Manager) finish(j *job, e error) {
	m.mu.Lock()
	if j.State != "done" {
		if j.ctx.Err() != nil {
			j.State = "canceled"
		} else if e != nil {
			j.State = "failed"
			_, j.Error = sftp.ErrorCode(e)
		} else {
			j.State = "done"
		}
	}
	j.UpdatedAt = time.Now().UTC()
	out := j.Task
	m.mu.Unlock()
	m.emit(out)
}
func (m *Manager) copy(j *job) error {
	remote, e := m.acquire(j.ctx, j.SessionID)
	if e != nil {
		return e
	}
	var srcFS, dstFS sftp.FileSystem = remote, m.local
	from, to := j.RemotePath, j.LocalPath
	if j.Direction == "upload" {
		srcFS, dstFS = m.local, remote
		from, to = j.LocalPath, j.RemotePath
	}
	fi, e := srcFS.Stat(from)
	if e != nil {
		return e
	}
	if !fi.Mode().IsRegular() {
		return sftp.ErrConflict
	}
	m.mu.Lock()
	j.TotalBytes = fi.Size()
	m.mu.Unlock()
	if fi, e := dstFS.Stat(to); e == nil {
		if !j.req.Overwrite || !fi.Mode().IsRegular() {
			return sftp.ErrConflict
		}
	} else if !os.IsNotExist(e) {
		return e
	}
	src, e := srcFS.Open(from)
	if e != nil {
		return e
	}
	defer src.Close()
	stopRead := context.AfterFunc(j.ctx, func() { _ = src.Close() })
	defer stopRead()
	var dst io.WriteCloser
	var part string
	if j.Direction == "download" {
		dst, part, e = m.local.Temp(j.ID)
	} else {
		part = path.Join(path.Dir(to), ".termdeck-"+j.ID+".part")
		dst, e = dstFS.Create(part, false)
	}
	if e != nil {
		return e
	}
	defer func() {
		if j.Direction == "download" {
			_ = m.local.Discard(part)
		} else {
			_ = dstFS.Remove(part, false)
		}
	}()
	stopWrite := context.AfterFunc(j.ctx, func() { _ = dst.Close() })
	defer stopWrite()
	defer dst.Close()
	buf := make([]byte, 64*1024)
	last := time.Now()
	for {
		if e = j.ctx.Err(); e != nil {
			return e
		}
		n, re := src.Read(buf)
		if n > 0 {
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
			if !errors.Is(re, io.EOF) {
				return re
			}
			break
		}
	}
	if e = dst.Close(); e != nil {
		return e
	}
	// Cancellation and final publication serialize: a canceled task can never publish afterwards.
	m.mu.Lock()
	defer m.mu.Unlock()
	if e = j.ctx.Err(); e != nil {
		return e
	}
	if j.Direction == "download" {
		e = m.local.Publish(part, to, j.req.Overwrite)
	} else if committer, ok := dstFS.(interface {
		Commit(string, string, bool) error
	}); ok {
		e = committer.Commit(part, to, j.req.Overwrite)
	} else {
		if j.req.Overwrite {
			if fi, se := dstFS.Stat(to); se == nil {
				if !fi.Mode().IsRegular() {
					return sftp.ErrConflict
				}
				if e = dstFS.Remove(to, false); e != nil {
					return e
				}
			} else if !os.IsNotExist(se) {
				return se
			}
		}
		e = dstFS.Rename(part, to)
	}
	if e == nil {
		j.State = "done"
	}
	return e
}
