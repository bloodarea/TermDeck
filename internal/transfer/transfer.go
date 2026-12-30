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
	"strconv"
	"strings"
	"sync"
	"time"

	"termdeck/internal/sftp"
)

type Request struct {
	SessionID      string `json:"sessionId"`
	Direction      string `json:"direction"`
	LocalPath      string `json:"localPath"`
	RemotePath     string `json:"remotePath"`
	Overwrite      bool   `json:"overwrite,omitempty"`
	SessionVersion string `json:"-"`
	Tuning         Tuning `json:"-"`
}
type Task struct {
	ID             string    `json:"transferId"`
	ClientUploadID string    `json:"clientUploadId,omitempty"`
	Resumable      bool      `json:"resumable,omitempty"`
	SessionID      string    `json:"sessionId"`
	Direction      string    `json:"direction"`
	LocalPath      string    `json:"localPath"`
	RemotePath     string    `json:"remotePath"`
	DoneBytes      int64     `json:"doneBytes"`
	TotalBytes     int64     `json:"totalBytes"`
	State          string    `json:"state"`
	Error          string    `json:"error,omitempty"`
	CreatedAt      time.Time `json:"createdAt"`
	UpdatedAt      time.Time `json:"updatedAt"`
}
type job struct {
	Task
	req        Request
	ctx        context.Context
	cancel     context.CancelFunc
	finished   chan struct{}
	checkpoint copyCheckpoint
	parallel   *parallelState
	pausing    bool
	stopping   bool
}
type Acquire func(context.Context, string) (sftp.FileSystem, error)
type Option func(*Manager)

// ExtraFileSystem owns a dedicated SSH transport, released by Close.
type ExtraFileSystem interface {
	sftp.FileSystem
	io.Closer
}

type ExtraAcquire func(context.Context, string) (ExtraFileSystem, error)

// WithExtraAcquire supplies an independent SFTP connection per extra worker.
func WithExtraAcquire(fn ExtraAcquire) Option {
	return func(m *Manager) { m.extra = fn }
}

type Manager struct {
	mu          sync.Mutex
	local       *sftp.Local
	acquire     Acquire
	extra       ExtraAcquire
	extraInUse  map[string]int
	jobs        map[string]*job
	slots       map[string]chan struct{}
	subscribers map[int]func(Task)
	next        int
	closed      bool
	wg          sync.WaitGroup
	stopReaper  chan struct{}
	closeOnce   sync.Once
	cleanMu     sync.Mutex
	cleanedDirs map[string]chan struct{}
	// Adaptive download tuning. These are observation windows and safety
	// bounds, not an assumed bandwidth or a fixed connection count: the worker
	// count starts at one and only grows while each added connection measurably
	// increases throughput.
	parallelWindow         time.Duration
	maxParallelConnections int
	minParallelGain        float64
	parallelUnit           int64
}

const (
	maxPausedJobs     = 256
	pausedJobLifetime = 24 * time.Hour
	// maxTransferWindow bounds a single concurrent SFTP write: pkg/sftp's
	// default 64 in-flight requests * 32 KiB packet size. The SSH channel
	// window is of the same order, so a larger buffer cannot raise throughput.
	maxTransferWindow = (64 * 32) << 10
	minTransferWindow = 32 << 10
)

var ErrPausedLimit = errors.New("too many paused transfers")

// transferBufferSize grows with the file instead of using one fixed small
// chunk: tiny files keep a 32 KiB floor, while files at or above the 2 MiB
// window let pkg/sftp fill every concurrent request slot. This avoids both a
// fixed-bandwidth ceiling for large files and oversized buffers for small ones.
func transferBufferSize(total int64) int {
	if total < minTransferWindow {
		return minTransferWindow
	}
	if total > maxTransferWindow {
		return maxTransferWindow
	}
	return int(total)
}

func New(local *sftp.Local, acquire Acquire, opts ...Option) *Manager {
	m := &Manager{
		local: local, acquire: acquire, jobs: map[string]*job{}, slots: map[string]chan struct{}{}, subscribers: map[int]func(Task){},
		parallelWindow:         defaultParallelWindow,
		maxParallelConnections: defaultMaxParallelConnections,
		minParallelGain:        defaultMinParallelGain,
		parallelUnit:           defaultParallelUnit,
	}
	if raw := os.Getenv("TERMDECK_SFTP_MAX_CONNECTIONS"); raw != "" {
		if n, err := strconv.Atoi(raw); err == nil && n > 0 && n <= 64 {
			m.maxParallelConnections = n
		}
	}
	for _, opt := range opts {
		opt(m)
	}
	m.stopReaper = make(chan struct{})
	m.cleanedDirs = map[string]chan struct{}{}
	m.wg.Add(1)
	go m.reapPaused()
	return m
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
	// Re-submitting the same source/destination (for example after a page
	// reload or a duplicate upload request) joins the existing job instead of
	// racing it to the same final name. A paused job on the same session
	// revision resumes; another source targeting a busy destination conflicts.
	m.mu.Lock()
	var duplicate *job
	if in.Direction == "upload" {
		for _, existing := range m.jobs {
			if existing.SessionID != in.SessionID || existing.RemotePath != remote {
				continue
			}
			if existing.State == "queued" || existing.State == "running" || existing.State == "paused" {
				duplicate = existing
				break
			}
		}
	}
	if duplicate != nil {
		out := duplicate.Task
		sameSource := duplicate.LocalPath == in.LocalPath
		canResume := sameSource && out.State == "paused" && duplicate.Resumable && duplicate.req.SessionVersion == in.SessionVersion
		m.mu.Unlock()
		if !sameSource {
			return Task{}, sftp.ErrConflict
		}
		if out.State == "paused" {
			if !canResume {
				return Task{}, sftp.ErrConflict
			}
			resumed, err := m.Resume(ctx, out.ID, in.SessionVersion)
			if err == nil {
				return resumed, nil
			}
			if current, getErr := m.Get(out.ID); getErr == nil && (current.State == "queued" || current.State == "running") {
				return current, nil
			}
			return Task{}, err
		}
		return out, nil
	}
	m.mu.Unlock()
	b := make([]byte, 16)
	if _, e = rand.Read(b); e != nil {
		return Task{}, e
	}
	id := hex.EncodeToString(b)
	ctx, cancel := context.WithCancel(ctx)
	now := time.Now().UTC()
	j := &job{Task: Task{ID: id, SessionID: in.SessionID, Direction: in.Direction, LocalPath: in.LocalPath, RemotePath: remote, State: "queued", Resumable: !in.Overwrite, CreatedAt: now, UpdatedAt: now}, req: in, ctx: ctx, cancel: cancel, finished: make(chan struct{})}
	m.mu.Lock()
	if m.closed || !m.reserveJobLocked() {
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

// Keep a bounded history without making the lifetime transfer count a quota.
// Active jobs and paused checkpoints must never be evicted.
func (m *Manager) reserveJobLocked() bool {
	if len(m.jobs) < 1000 {
		return true
	}
	var oldest *job
	for _, j := range m.jobs {
		if j.State != "done" && j.State != "failed" && j.State != "canceled" {
			continue
		}
		select {
		case <-j.finished:
			if oldest == nil || j.UpdatedAt.Before(oldest.UpdatedAt) {
				oldest = j
			}
		default:
		}
	}
	if oldest == nil {
		return false
	}
	delete(m.jobs, oldest.ID)
	return true
}

func (m *Manager) reapPaused() {
	defer m.wg.Done()
	ticker := time.NewTicker(time.Minute)
	defer ticker.Stop()
	for {
		select {
		case <-m.stopReaper:
			return
		case now := <-ticker.C:
			m.expirePaused(now)
		}
	}
}

// expirePaused discards the staging of old paused jobs and removes their record.
// Cleanup is best effort: an offline host must not keep a paused record forever.
func (m *Manager) expirePaused(now time.Time) {
	var due []*job
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return
	}
	for _, j := range m.jobs {
		if j.State == "paused" && !j.stopping && now.Sub(j.UpdatedAt) >= pausedJobLifetime {
			j.stopping = true
			due = append(due, j)
			m.wg.Add(1)
		}
	}
	m.mu.Unlock()
	for _, j := range due {
		go func(j *job) {
			defer m.wg.Done()
			_, err := m.cancelPaused(j, nil, "")
			m.mu.Lock()
			if err == nil && m.jobs[j.ID] == j {
				delete(m.jobs, j.ID)
			} else if err != nil {
				j.stopping = false
			}
			m.mu.Unlock()
		}(j)
	}
}

func (m *Manager) pausedCountLocked() int {
	count := 0
	for _, j := range m.jobs {
		if j.State == "paused" || j.pausing {
			count++
		}
	}
	return count
}

func staleStageFile(name string) bool {
	if !strings.HasPrefix(name, ".termdeck-") || (!strings.HasSuffix(name, ".part") && !strings.HasSuffix(name, ".tmp")) {
		return false
	}
	id := strings.TrimSuffix(strings.TrimPrefix(name, ".termdeck-"), path.Ext(name))
	if len(id) != 32 {
		return false
	}
	for _, c := range id {
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f')) {
			return false
		}
	}
	return true
}

// CleanStaging removes crash leftovers matching our private staging names before
// the first upload in a directory. Concurrent callers wait for that scan so a
// newly created active staging file can never be mistaken for stale garbage.
func (m *Manager) CleanStaging(ctx context.Context, dir string, fs sftp.FileSystem) {
	key := path.Clean(dir)
	m.cleanMu.Lock()
	if done, ok := m.cleanedDirs[key]; ok {
		m.cleanMu.Unlock()
		select {
		case <-done:
		case <-ctx.Done():
		}
		return
	}
	done := make(chan struct{})
	m.cleanedDirs[key] = done
	m.cleanMu.Unlock()
	defer close(done)
	entries, err := fs.List(dir)
	if err != nil {
		return
	}
	for _, entry := range entries {
		if entry.IsDir || entry.Symlink || !staleStageFile(entry.Name) {
			continue
		}
		// A fresh part may belong to an active or paused transfer (including
		// browser-upload checkpoints tracked outside this manager). Only
		// orphaned files past the retention window are safe to delete.
		if entry.ModTime.After(time.Now().Add(-pausedJobLifetime)) {
			continue
		}
		if err := ctx.Err(); err != nil {
			return
		}
		_ = fs.Remove(path.Join(dir, entry.Name), false)
	}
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
	return m.CancelWithSession(nil, id, "")
}

// CancelWithSession may reconnect a lost upload solely to discard its private stage.
func (m *Manager) CancelWithSession(ctx context.Context, id, version string) (Task, error) {
	m.mu.Lock()
	j := m.jobs[id]
	if j == nil {
		m.mu.Unlock()
		return Task{}, os.ErrNotExist
	}
	if terminal(j.State) || j.stopping || j.pausing || m.closed {
		m.mu.Unlock()
		return Task{}, sftp.ErrConflict
	}
	j.stopping = true
	if j.State == "paused" {
		m.wg.Add(1)
		m.mu.Unlock()
		defer m.wg.Done()
		return m.cancelPaused(j, ctx, version)
	}
	j.cancel()
	m.mu.Unlock()
	<-j.finished
	return m.Get(id)
}
func (m *Manager) Close() {
	m.closeOnce.Do(func() { close(m.stopReaper) })
	m.mu.Lock()
	m.closed = true
	for _, j := range m.jobs {
		if !terminal(j.State) {
			j.cancel()
		}
	}
	m.mu.Unlock()
	m.wg.Wait()
	var paused []*job
	m.mu.Lock()
	for _, j := range m.jobs {
		if j.State == "paused" {
			paused = append(paused, j)
		}
	}
	m.mu.Unlock()
	for _, j := range paused {
		_, _ = m.cancelPaused(j, nil, "")
	}
}
func (m *Manager) run(j *job, slot chan struct{}) {
	defer m.wg.Done()
	defer close(j.finished)
	defer j.cancel()
	select {
	case slot <- struct{}{}:
		defer func() { <-slot }()
	case <-j.ctx.Done():
		m.finishCopy(j, j.ctx.Err())
		return
	}
	if e := j.ctx.Err(); e != nil {
		m.finishCopy(j, e)
		return
	}
	m.mu.Lock()
	j.State = "running"
	j.UpdatedAt = time.Now().UTC()
	out := j.Task
	m.mu.Unlock()
	m.emit(out)
	e := m.copy(j)
	m.finishCopy(j, e)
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
	if j.Direction == "upload" {
		m.CleanStaging(j.ctx, path.Dir(j.RemotePath), remote)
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
	if !fi.Mode().IsRegular() || fi.Size() < 0 {
		return sftp.ErrConflict
	}
	cp := &j.checkpoint
	if cp.part != "" && (j.TotalBytes != fi.Size() || !cp.modTime.Equal(fi.ModTime())) {
		return sftp.ErrConflict
	}
	cp.modTime = fi.ModTime()
	totalSize := fi.Size()
	m.mu.Lock()
	j.TotalBytes = totalSize
	m.mu.Unlock()
	if fi, e := dstFS.Stat(to); e == nil {
		if !j.req.Overwrite || !fi.Mode().IsRegular() {
			return sftp.ErrConflict
		}
	} else if !os.IsNotExist(e) {
		return e
	}
	// A single unit cannot be shared. Keep the original checkpoint format on resume.
	unit := m.downloadUnit(j)
	connections := m.maxParallelConnections
	if j.req.Tuning.Connections > 0 {
		connections = min(connections, j.req.Tuning.Connections)
	}
	canSplit := cp.part == "" && m.extra != nil && connections > 1 && totalSize > unit
	if j.Direction == "download" && (j.parallel != nil || canSplit) {
		return m.copyDownloadParallel(j, remote, from, to, totalSize, fi.ModTime())
	}
	src, e := srcFS.Open(from)
	if e != nil {
		return e
	}
	defer src.Close()
	stopRead := context.AfterFunc(j.ctx, func() { _ = src.Close() })
	defer stopRead()
	dst, e := m.openCheckpoint(j, src, dstFS, to)
	if e != nil {
		return e
	}
	part := cp.part
	stopWrite := context.AfterFunc(j.ctx, func() { _ = dst.Close() })
	defer stopWrite()
	defer dst.Close()
	size := transferBufferSize(totalSize)
	if j.req.Tuning.Window > 0 {
		size = min(size, j.req.Tuning.Window)
	}
	buf := make([]byte, size)
	last := time.Now()
	for {
		if e = j.ctx.Err(); e != nil {
			return e
		}
		n, re := src.Read(buf)
		if n > 0 {
			if int64(n) > j.TotalBytes-j.DoneBytes {
				return sftp.ErrConflict
			}
			wn, we := dst.Write(buf[:n])
			if we != nil {
				return we
			}
			if wn != n {
				return io.ErrShortWrite
			}
			cp.record(buf[:n])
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
	if j.DoneBytes != j.TotalBytes {
		return io.ErrUnexpectedEOF
	}
	fi, e = srcFS.Stat(from)
	if e != nil {
		return e
	}
	if !fi.Mode().IsRegular() || fi.Size() != j.TotalBytes || !cp.modTime.Equal(fi.ModTime()) {
		return sftp.ErrConflict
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
