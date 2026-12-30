// Adaptive multi-connection SFTP downloads use independent SSH transports per worker.
// 注意事项：遵循 AGENTS.md > skills/ > 文件头注释。
// Start with one worker on the session transport; add dedicated connections while
// each batch measurably raises throughput and enough bytes remain. Units are
// checkpointed so pause/resume skips completed ranges instead of replaying them.
package transfer

import (
	"context"
	"crypto/sha256"
	"errors"
	"io"
	"os"
	"sync"
	"sync/atomic"
	"time"

	"termdeck/internal/sftp"
)

const (
	defaultParallelWindow         = 2 * time.Second
	defaultMaxParallelConnections = 16
	defaultMinParallelGain        = 0.10
	defaultParallelUnit           = maxTransferWindow
)

type parallelState struct {
	unitSize  int64
	total     int64
	modTime   time.Time
	units     int
	done      map[int][sha256.Size]byte
	completed int64
}

func newParallelState(total int64, modTime time.Time, unit int64) *parallelState {
	if unit <= 0 {
		unit = defaultParallelUnit
	}
	if total < unit {
		unit = total
		if unit <= 0 {
			unit = 1
		}
	}
	units := 0
	if total > 0 {
		units = int((total-1)/unit + 1)
	}
	return &parallelState{unitSize: unit, total: total, modTime: modTime, units: units, done: make(map[int][sha256.Size]byte)}
}

// During a run, accesses to done require run.mu. Each digest also marks its unit complete.
func (p *parallelState) isDone(i int) bool {
	_, ok := p.done[i]
	return ok
}
func (p *parallelState) bounds(i int) (int64, int64) {
	start := int64(i) * p.unitSize
	return start, start + min(p.unitSize, p.total-start)
}

// Check every acknowledged range, including out-of-order writes beyond holes,
// against the original bytes before any resumed worker can change the stage.
func (p *parallelState) verify(ctx context.Context, fs sftp.FileSystem, path string, dst io.ReaderAt) error {
	if p.completed == 0 {
		return nil
	}
	src, err := fs.Open(path)
	if err != nil {
		return err
	}
	closeSrc := sync.OnceFunc(func() { _ = src.Close() })
	defer closeSrc()
	stop := context.AfterFunc(ctx, closeSrc)
	defer stop()
	remote, ok := src.(io.ReaderAt)
	if !ok {
		return sftp.ErrConflict
	}
	buf := make([]byte, p.unitSize)
	var checked int64
	for i := 0; i < p.units && checked < p.completed; i++ {
		want, done := p.done[i]
		if !done {
			continue
		}
		start, end := p.bounds(i)
		unit := buf[:end-start]
		for _, file := range []io.ReaderAt{dst, remote} {
			if err := ctx.Err(); err != nil {
				return err
			}
			n, err := file.ReadAt(unit, start)
			if err != nil && !errors.Is(err, io.EOF) {
				return err
			}
			if n != len(unit) || sha256.Sum256(unit) != want {
				return sftp.ErrConflict
			}
		}
		checked += end - start
	}
	if checked != p.completed {
		return sftp.ErrConflict
	}
	return ctx.Err()
}

type parallelRun struct {
	m      *Manager
	j      *job
	state  *parallelState
	dst    *os.File
	ctx    context.Context
	cancel context.CancelFunc

	next      atomic.Int64
	retire    []chan struct{} // controller-owned, newest dedicated worker last
	exhausted chan struct{}

	mu       sync.Mutex
	cleanups map[chan struct{}]func()
	firstErr error
	lastEmit time.Time

	wg sync.WaitGroup
}

func (r *parallelRun) closeAll() {
	r.mu.Lock()
	var fns []func()
	for _, fn := range r.cleanups {
		fns = append(fns, fn)
	}
	r.mu.Unlock()
	for _, fn := range fns {
		fn()
	}
}
func (r *parallelRun) fail(err error) {
	if err == nil {
		return
	}
	r.mu.Lock()
	if r.firstErr == nil {
		r.firstErr = err
	}
	r.mu.Unlock()
	r.cancel()
	r.closeAll()
}
func (r *parallelRun) err() error {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.firstErr
}
func (r *parallelRun) completed() int64 {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.state.completed
}

func (r *parallelRun) startWorker(fs sftp.FileSystem, owned io.Closer) error {
	src, err := fs.Open(r.j.req.RemotePath)
	if err != nil {
		return err
	}
	ra, ok := src.(io.ReaderAt)
	if !ok {
		_ = src.Close()
		return sftp.ErrConflict
	}
	var once sync.Once
	cleanup := func() {
		once.Do(func() {
			_ = src.Close()
			if owned != nil {
				_ = owned.Close()
			}
		})
	}
	stop := make(chan struct{})
	if owned != nil {
		r.retire = append(r.retire, stop)
	}
	r.mu.Lock()
	r.cleanups[stop] = cleanup
	r.mu.Unlock()
	r.wg.Add(1)
	go r.work(stop, ra, cleanup)
	return nil
}

func (r *parallelRun) work(stop chan struct{}, ra io.ReaderAt, cleanup func()) {
	defer r.wg.Done()
	defer func() { r.mu.Lock(); delete(r.cleanups, stop); r.mu.Unlock() }()
	defer cleanup()
	buf := make([]byte, r.state.unitSize)
	for {
		// Retire only between units so a claimed range is never abandoned.
		select {
		case <-stop:
			return
		case <-r.ctx.Done():
			return
		default:
		}
		idx := int(r.next.Add(1) - 1)
		if idx == r.state.units {
			close(r.exhausted)
		}
		if idx >= r.state.units {
			return
		}
		r.mu.Lock()
		done := r.state.isDone(idx)
		r.mu.Unlock()
		if done {
			continue
		}
		start, end := r.state.bounds(idx)
		unit := buf[:end-start]
		off := 0
		for off < len(unit) {
			n, err := ra.ReadAt(unit[off:], start+int64(off))
			if n > 0 {
				off += n
			}
			if err != nil {
				if errors.Is(err, io.EOF) && off == len(unit) {
					break
				}
				r.fail(err)
				return
			}
			if n == 0 {
				r.fail(io.ErrUnexpectedEOF)
				return
			}
		}
		if r.ctx.Err() != nil {
			return
		}
		written := 0
		for written < len(unit) {
			n, err := r.dst.WriteAt(unit[written:], start+int64(written))
			if n > 0 {
				written += n
			}
			if err != nil {
				r.fail(err)
				return
			}
			if n == 0 {
				r.fail(io.ErrShortWrite)
				return
			}
		}
		r.completeUnit(idx, unit)
	}
}

// completeUnit updates the checkpoint and task progress under the run lock so
// pause snapshots always observe DoneBytes == sum(completed units).
func (r *parallelRun) completeUnit(idx int, unit []byte) {
	digest := sha256.Sum256(unit)
	size := int64(len(unit))
	now := time.Now()
	r.mu.Lock()
	if r.state.isDone(idx) {
		r.mu.Unlock()
		return
	}
	r.state.done[idx] = digest
	r.state.completed += size
	r.m.mu.Lock()
	r.j.DoneBytes += size
	r.j.UpdatedAt = now.UTC()
	emit := r.lastEmit.IsZero() || now.Sub(r.lastEmit) >= 100*time.Millisecond
	var out Task
	if emit {
		r.lastEmit = now
		out = r.j.Task
	}
	r.m.mu.Unlock()
	r.mu.Unlock()
	if emit {
		r.m.emit(out)
	}
}

func (m *Manager) downloadUnit(j *job) int64 {
	if j.req.Tuning.Window > 0 {
		return int64(j.req.Tuning.Window)
	}
	return m.parallelUnit
}

func (m *Manager) copyDownloadParallel(j *job, primary sftp.FileSystem, from, to string, total int64, modTime time.Time) error {
	state := j.parallel
	var dst *os.File
	var part string
	if state != nil {
		if state.unitSize <= 0 || state.total != total || !state.modTime.Equal(modTime) || state.completed < 0 || state.completed > total {
			return sftp.ErrConflict
		}
		part = j.checkpoint.part
		if part == "" {
			part = ".tmp/" + j.ID + ".part"
			j.checkpoint.part = part
		}
		f, err := m.local.OpenTemp(j.ID)
		if err != nil {
			return err
		}
		info, err := f.Stat()
		if err != nil || !info.Mode().IsRegular() || info.Size() != total {
			_ = f.Close()
			return sftp.ErrConflict
		}
		if err := state.verify(j.ctx, primary, from, f); err != nil {
			_ = f.Close()
			return err
		}
		dst = f
		m.mu.Lock()
		if j.DoneBytes != state.completed {
			j.DoneBytes = state.completed
			j.UpdatedAt = time.Now().UTC()
			out := j.Task
			m.mu.Unlock()
			m.emit(out)
		} else {
			m.mu.Unlock()
		}
	} else {
		wc, p, err := m.local.Temp(j.ID)
		if err != nil {
			return err
		}
		j.checkpoint.part = p
		f, ok := wc.(*os.File)
		if !ok {
			_ = wc.Close()
			return sftp.ErrConflict
		}
		if err = f.Truncate(total); err != nil {
			_ = f.Close()
			return err
		}
		state = newParallelState(total, modTime, m.downloadUnit(j))
		j.parallel = state
		dst = f
		part = p
		m.mu.Lock()
		j.DoneBytes = 0
		j.UpdatedAt = time.Now().UTC()
		out := j.Task
		m.mu.Unlock()
		m.emit(out)
	}
	defer func() {
		if dst != nil {
			_ = dst.Close()
		}
	}()

	ctx, cancel := context.WithCancel(j.ctx)
	defer cancel()
	r := &parallelRun{m: m, j: j, state: state, dst: dst, ctx: ctx, cancel: cancel,
		cleanups: make(map[chan struct{}]func()), exhausted: make(chan struct{})}
	stopParent := context.AfterFunc(j.ctx, func() {
		cancel()
		r.closeAll()
	})
	defer stopParent()

	baseline := state.completed // snapshot before even the first worker can write
	remaining := state.units - len(state.done)
	if err := r.startWorker(primary, nil); err != nil {
		return err
	}
	if target := j.req.Tuning.Connections; target > 0 {
		// Keep any available workers if a dial fails or the shared budget runs out.
		r.grow(min(target, m.maxParallelConnections, remaining) - 1)
	} else {
		r.control(baseline)
	}
	// No more Add calls after control returns. Drain outstanding ranges before
	// closing their handles, including when the primary finishes first.
	r.wg.Wait()
	cancel()

	if err := j.ctx.Err(); err != nil {
		return err
	}
	if err := r.err(); err != nil {
		return err
	}
	if r.completed() != total {
		return io.ErrUnexpectedEOF
	}
	fi, err := primary.Stat(from)
	if err != nil {
		return err
	}
	if !fi.Mode().IsRegular() || fi.Size() != total || !fi.ModTime().Equal(modTime) {
		return sftp.ErrConflict
	}
	if err = dst.Close(); err != nil {
		dst = nil
		return err
	}
	dst = nil

	m.mu.Lock()
	defer m.mu.Unlock()
	if err = j.ctx.Err(); err != nil {
		return err
	}
	if err = m.local.Publish(part, to, j.req.Overwrite); err == nil {
		j.State = "done"
	}
	return err
}
