// Pause and restart a server-side copy without replaying acknowledged SFTP writes.
// 注意事项：遵循 AGENTS.md > skills/ > 文件头注释。
// Checkpoints belong to a single engine, immutable session revision, task and staging path.
package transfer

import (
	"context"
	"crypto/sha256"
	"errors"
	"hash"
	"io"
	"os"
	"path"
	"time"

	"termdeck/internal/sftp"
)

type copyCheckpoint struct {
	part    string
	dst     sftp.FileSystem
	modTime time.Time
	prefix  hash.Hash
}

func (cp *copyCheckpoint) record(b []byte) {
	if cp.prefix == nil {
		cp.prefix = sha256.New()
	}
	cp.prefix.Write(b)
}

func seek(f io.ReadSeeker, offset int64) error {
	n, err := f.Seek(offset, io.SeekStart)
	if err != nil {
		return err
	}
	if n != offset {
		return sftp.ErrConflict
	}
	return nil
}

// Re-read and hash the complete acknowledged prefix so a change in a middle block
// can never be joined to already-written bytes. This applies to both local files and SFTP.
func (cp *copyCheckpoint) check(ctx context.Context, f io.ReadSeeker, offset int64) error {
	if offset == 0 {
		return seek(f, 0)
	}
	buf := make([]byte, 64<<10)
	if err := seek(f, 0); err != nil {
		return err
	}
	digest := sha256.New()
	for left := offset; left > 0; {
		if err := ctx.Err(); err != nil {
			return err
		}
		n, err := io.ReadFull(f, buf[:min(left, int64(len(buf)))])
		if err != nil {
			return err
		}
		digest.Write(buf[:n])
		left -= int64(n)
	}
	if string(digest.Sum(nil)) != string(cp.prefix.Sum(nil)) {
		return sftp.ErrConflict
	}
	return seek(f, offset)
}

func (m *Manager) openCheckpoint(j *job, src io.ReadCloser, fs sftp.FileSystem, to string) (io.WriteCloser, error) {
	cp := &j.checkpoint
	localDst := j.Direction == "download"
	if cp.part == "" {
		var dst io.WriteCloser
		var err error
		var part string
		if localDst {
			dst, part, err = m.local.Temp(j.ID)
		} else {
			part = path.Join(path.Dir(to), ".termdeck-"+j.ID+".part")
			dst, err = fs.Create(part, false)
		}
		if err == nil {
			cp.part, cp.dst = part, fs
		}
		return dst, err
	}
	cp.dst = fs
	r, ok := src.(io.ReadSeeker)
	if !ok {
		return nil, sftp.ErrConflict
	}
	if err := cp.check(j.ctx, r, j.DoneBytes); err != nil {
		return nil, err
	}
	var file io.ReadCloser
	var err error
	if localDst {
		file, err = m.local.OpenTemp(j.ID)
	} else {
		file, err = fs.Open(cp.part)
	}
	if err != nil {
		return nil, err
	}
	defer file.Close()
	stop := context.AfterFunc(j.ctx, func() { _ = file.Close() })
	defer stop()
	r, ok = file.(io.ReadSeeker)
	if !ok {
		return nil, sftp.ErrConflict
	}
	// An interrupted write can leave at most one unacknowledged buffer.
	size, err := r.Seek(0, io.SeekEnd)
	if err != nil {
		return nil, err
	}
	if size < j.DoneBytes || size-j.DoneBytes > maxTransferWindow {
		return nil, sftp.ErrConflict
	}
	if err := cp.check(j.ctx, r, j.DoneBytes); err != nil {
		return nil, err
	}
	if err := file.Close(); err != nil {
		return nil, err
	}
	if err := j.ctx.Err(); err != nil {
		return nil, err
	}
	if localDst {
		return m.local.ResumeTemp(j.ID, j.DoneBytes)
	}
	opener, ok := fs.(interface {
		OpenResume(string, int64) (io.WriteCloser, error)
	})
	if !ok {
		return nil, sftp.ErrConflict
	}
	return opener.OpenResume(cp.part, j.DoneBytes)
}

func (m *Manager) discardCheckpoint(j *job) error {
	cp := &j.checkpoint
	if cp.part == "" {
		return nil
	}
	var err error
	if j.Direction == "download" {
		err = m.local.Discard(cp.part)
	} else {
		err = cp.dst.Remove(cp.part, false)
	}
	if os.IsNotExist(err) {
		return nil
	}
	return err
}

func (m *Manager) finishCopy(j *job, err error) {
	m.mu.Lock()
	if j.State == "done" {
		j.checkpoint = copyCheckpoint{}
		j.parallel = nil
		m.mu.Unlock()
		m.finish(j, nil)
		return
	}
	// A transport loss preserves acknowledged bytes. Validation failures are final.
	status, code := sftp.ErrorCode(err)
	interrupted := j.ctx.Err() == nil && err != nil && status == 500 && j.checkpoint.part != "" && j.DoneBytes > 0
	if j.Resumable && !j.stopping && !m.closed && (j.pausing || interrupted) && (j.pausing || m.pausedCountLocked() < maxPausedJobs) {
		j.State = "paused"
		if !j.pausing {
			j.Error = code
		}
		j.pausing = false
		j.UpdatedAt = time.Now().UTC()
		out := j.Task
		m.mu.Unlock()
		m.emit(out)
		return
	}
	j.stopping = true
	j.parallel = nil
	m.mu.Unlock()
	_ = m.discardCheckpoint(j)
	j.checkpoint = copyCheckpoint{}
	m.finish(j, err)
}

func (m *Manager) Pause(id string) (Task, error) {
	m.mu.Lock()
	j := m.jobs[id]
	if j == nil {
		m.mu.Unlock()
		return Task{}, os.ErrNotExist
	}
	if m.closed || !j.Resumable || j.stopping || j.pausing || (j.State != "queued" && j.State != "running") {
		m.mu.Unlock()
		return Task{}, sftp.ErrConflict
	}
	if m.pausedCountLocked() >= maxPausedJobs {
		m.mu.Unlock()
		return Task{}, ErrPausedLimit
	}
	j.pausing = true
	j.cancel()
	m.mu.Unlock()
	<-j.finished
	m.mu.Lock()
	defer m.mu.Unlock()
	return j.Task, nil
}

func (m *Manager) Resume(ctx context.Context, id, version string) (Task, error) {
	m.mu.Lock()
	old := m.jobs[id]
	if old == nil {
		m.mu.Unlock()
		return Task{}, os.ErrNotExist
	}
	if m.closed || !old.Resumable || old.stopping || old.State != "paused" || old.req.SessionVersion != version {
		m.mu.Unlock()
		return Task{}, sftp.ErrConflict
	}
	ctx, cancel := context.WithCancel(ctx)
	j := &job{Task: old.Task, req: old.req, checkpoint: old.checkpoint, parallel: old.parallel, ctx: ctx, cancel: cancel, finished: make(chan struct{})}
	j.State, j.Error, j.UpdatedAt = "queued", "", time.Now().UTC()
	m.jobs[id] = j
	slot := m.slots[j.SessionID]
	m.wg.Add(1)
	out := j.Task
	m.mu.Unlock()
	m.emit(out)
	go m.run(j, slot)
	return out, nil
}

func (m *Manager) cancelPaused(j *job, ctx context.Context, version string) (Task, error) {
	err := m.discardCheckpoint(j)
	if err != nil && ctx != nil && j.Direction == "upload" && j.req.SessionVersion == version {
		if remote, acquireErr := m.acquire(ctx, j.SessionID); acquireErr == nil {
			j.checkpoint.dst = remote
			err = m.discardCheckpoint(j)
		}
	}
	m.mu.Lock()
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		j.stopping = false
		m.mu.Unlock()
		return Task{}, err
	}
	j.checkpoint = copyCheckpoint{}
	j.parallel = nil
	j.State, j.Error, j.UpdatedAt = "canceled", "", time.Now().UTC()
	out := j.Task
	m.mu.Unlock()
	m.emit(out)
	return out, nil
}
