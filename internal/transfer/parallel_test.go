// Adaptive download tests validate connection growth, saturation detection and fallback.
// 注意事项：遵循 AGENTS.md > skills/ > 文件头注释。
// Tests use deterministic throttled local fixtures, not real credentials or hosts.
package transfer

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"termdeck/internal/sftp"
)

// rateGate serializes reservations against bytes per second without relying on a
// fixed connection count. A nil gate or rate <= 0 means unthrottled.
type rateGate struct {
	mu   sync.Mutex
	rate float64
	next time.Time
}

func (g *rateGate) reserve(n int) time.Duration {
	if g == nil || g.rate <= 0 || n <= 0 {
		return 0
	}
	g.mu.Lock()
	now := time.Now()
	if g.next.Before(now) {
		g.next = now
	}
	g.next = g.next.Add(time.Duration(float64(n) / g.rate * float64(time.Second)))
	waitUntil := g.next
	g.mu.Unlock()
	if d := time.Until(waitUntil); d > 0 {
		return d
	}
	return 0
}

func reserveGates(n int, gates ...*rateGate) {
	var wait time.Duration
	for _, g := range gates {
		if d := g.reserve(n); d > wait {
			wait = d
		}
	}
	if wait > 0 {
		time.Sleep(wait)
	}
}

type throttledFS struct {
	remoteLocal
	sequential *atomic.Int32
	flow       *rateGate
	agg        *rateGate
	shut       *atomic.Int32
	read       *atomic.Int64
}

func (f *throttledFS) Open(p string) (io.ReadCloser, error) {
	rc, err := f.remoteLocal.Open(p)
	if err != nil {
		return nil, err
	}
	ra, ok := rc.(io.ReaderAt)
	if !ok {
		_ = rc.Close()
		return nil, sftp.ErrConflict
	}
	return &throttledReader{rc: rc, ra: ra, flow: f.flow, agg: f.agg, read: f.read, sequential: f.sequential}, nil
}
func (f *throttledFS) Close() error {
	if f.shut != nil {
		f.shut.Add(1)
	}
	return nil
}

type throttledReader struct {
	sequential *atomic.Int32
	rc         io.ReadCloser
	ra         io.ReaderAt
	flow       *rateGate
	agg        *rateGate
	read       *atomic.Int64
}

func (r *throttledReader) ReadAt(p []byte, off int64) (int, error) {
	reserveGates(len(p), r.flow, r.agg)
	n, err := r.ra.ReadAt(p, off)
	if n > 0 && r.read != nil {
		r.read.Add(int64(n))
	}
	return n, err
}
func (r *throttledReader) Read(p []byte) (int, error) {
	if r.sequential != nil {
		r.sequential.Add(1)
	}
	reserveGates(len(p), r.flow, r.agg)
	n, err := r.rc.Read(p)
	if n > 0 && r.read != nil {
		r.read.Add(int64(n))
	}
	return n, err
}
func (r *throttledReader) Close() error { return r.rc.Close() }

func patternBytes(n int) []byte {
	b := make([]byte, n)
	for i := range b {
		b[i] = byte(i*31 + i/251)
	}
	return b
}

type adaptiveFixture struct {
	calls      atomic.Int32
	sequential atomic.Int32
	dialErr    error
	m          *Manager
	source     string
	l          *sftp.Local
	root       string
	r          *sftp.Local
	payload    []byte
	flowRate   float64
	agg        *rateGate
	closed     *atomic.Int32
	read       *atomic.Int64
}

func newAdaptiveFixture(t *testing.T, size int, flowRate, aggRate float64, maxConnections int) *adaptiveFixture {
	t.Helper()
	l, root := local(t)
	r, rroot := local(t)
	payload := patternBytes(size)
	if err := os.WriteFile(filepath.Join(rroot, "src.bin"), payload, 0600); err != nil {
		t.Fatal(err)
	}
	f := &adaptiveFixture{l: l, source: filepath.Join(rroot, "src.bin"), root: root, r: r, payload: payload, flowRate: flowRate, agg: &rateGate{rate: aggRate}, closed: &atomic.Int32{}, read: &atomic.Int64{}}
	m := New(l, func(context.Context, string) (sftp.FileSystem, error) {
		return &throttledFS{remoteLocal: remoteLocal{r}, flow: &rateGate{rate: flowRate}, agg: f.agg, shut: f.closed, read: f.read, sequential: &f.sequential}, nil
	}, WithExtraAcquire(f.dial))
	m.parallelWindow = 160 * time.Millisecond
	m.maxParallelConnections = maxConnections
	m.minParallelGain = 0.10
	m.parallelUnit = 32 << 10
	f.m = m
	t.Cleanup(m.Close)
	return f
}

func (f *adaptiveFixture) dial(context.Context, string) (ExtraFileSystem, error) {
	f.calls.Add(1)
	if f.dialErr != nil {
		return nil, f.dialErr
	}
	return &throttledFS{remoteLocal: remoteLocal{f.r}, flow: &rateGate{rate: f.flowRate}, agg: f.agg, shut: f.closed, read: f.read}, nil
}

func (f *adaptiveFixture) downloadAndVerify(t *testing.T) Task {
	t.Helper()
	job, err := f.m.Start(context.Background(), Request{SessionID: "s", Direction: "download", LocalPath: "out.bin", RemotePath: "/src.bin"})
	if err != nil {
		t.Fatal(err)
	}
	got := waitTask(t, f.m, job.ID)
	if got.State != "done" || got.DoneBytes != int64(len(f.payload)) {
		t.Fatalf("state=%s done=%d total=%d err=%s", got.State, got.DoneBytes, got.TotalBytes, got.Error)
	}
	data, err := os.ReadFile(filepath.Join(f.root, "out.bin"))
	if err != nil || !bytes.Equal(data, f.payload) {
		t.Fatalf("downloaded content mismatch len=%d err=%v", len(data), err)
	}
	return got
}

func TestAdaptiveParallelDownloadGrowsConnections(t *testing.T) {
	f := newAdaptiveFixture(t, 8<<20, 4<<20, 1<<30, 4)
	f.downloadAndVerify(t)
	if n := f.calls.Load(); n < 1 || n > 3 {
		t.Fatalf("extra connections=%d, want between 1 and 3", n)
	}
	if f.closed.Load() != f.calls.Load() {
		t.Fatalf("closed=%d dialed=%d: dedicated connections were not released", f.closed.Load(), f.calls.Load())
	}
}

func TestAdaptiveParallelDownloadStopsAtAggregateCeiling(t *testing.T) {
	// Aggregate is capped at 8 MiB/s while each connection could do 4 MiB/s:
	// doubling once reaches the ceiling and the next probe must stop growth
	// well before the hard safety maximum of 8.
	f := newAdaptiveFixture(t, 12<<20, 4<<20, 8<<20, 8)
	f.downloadAndVerify(t)
	if n := f.calls.Load(); n < 1 || n > 3 {
		t.Fatalf("extra connections=%d, want saturation to stop at <=3 (max allowed 7)", n)
	}
}

func TestAdaptiveParallelDownloadSkipsExtraConnectionsForSmallFiles(t *testing.T) {
	for _, tc := range []struct{ size, connections int }{{0, 8}, {256 << 10, 8}, {maxTransferWindow, 8}, {maxTransferWindow + 1, 1}} {
		f := newAdaptiveFixture(t, tc.size, 0, 0, tc.connections)
		f.m.parallelUnit = defaultParallelUnit
		f.downloadAndVerify(t)
		if f.calls.Load() != 0 || f.sequential.Load() == 0 {
			t.Fatalf("size=%d connections=%d: expected sequential download without dialing", tc.size, tc.connections)
		}
	}
}

func TestAdaptiveParallelDownloadFallsBackWhenExtraDialFails(t *testing.T) {
	f := newAdaptiveFixture(t, 8<<20, 4<<20, 1<<30, 8)
	f.dialErr = errors.New("dial failed")
	f.downloadAndVerify(t)
	if f.calls.Load() < 1 {
		t.Fatal("adaptive controller never attempted an extra connection")
	}
	if f.closed.Load() != 0 {
		t.Fatalf("no dedicated connection should be closed after failed dials, got %d", f.closed.Load())
	}
}

func (f *adaptiveFixture) pauseHalfway(t *testing.T) (Task, string) {
	t.Helper()
	req := Request{SessionID: "s", Direction: "download", LocalPath: "out.bin", RemotePath: "/src.bin", SessionVersion: "v1"}
	job, err := f.m.Start(context.Background(), req)
	if err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(10 * time.Second)
	for {
		cur, _ := f.m.Get(job.ID)
		if cur.DoneBytes >= int64(len(f.payload)/2) || terminal(cur.State) {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("no streaming progress")
		}
		time.Sleep(2 * time.Millisecond)
	}
	paused, err := f.m.Pause(job.ID)
	if err != nil {
		t.Fatal(err)
	}
	if paused.State != "paused" || !paused.Resumable || paused.DoneBytes <= 0 {
		t.Fatalf("paused=%+v", paused)
	}
	parts, _ := filepath.Glob(filepath.Join(f.root, ".tmp", "*.part"))
	if len(parts) != 1 {
		t.Fatalf("expected one checkpoint part after pause, got %v", parts)
	}
	return paused, parts[0]
}

func TestAdaptiveParallelDownloadRejectsChangedCheckpoint(t *testing.T) {
	for _, target := range []string{"source", "staging", "both"} {
		t.Run(target, func(t *testing.T) {
			f := newAdaptiveFixture(t, 512<<10, 2<<20, 0, 4)
			paused, part := f.pauseHalfway(t)
			for name, path := range map[string]string{"source": f.source, "staging": part} {
				if target != "both" && target != name {
					continue
				}
				info, err := os.Stat(path)
				if err != nil {
					t.Fatal(err)
				}
				file, err := os.OpenFile(path, os.O_WRONLY, 0)
				if err != nil {
					t.Fatal(err)
				}
				_, err = file.WriteAt([]byte{f.payload[100] ^ 1}, 100)
				if err := file.Close(); err != nil {
					t.Fatal(err)
				}
				if err != nil {
					t.Fatal(err)
				}
				if err := os.Chtimes(path, info.ModTime(), info.ModTime()); err != nil {
					t.Fatal(err)
				}
			}
			if _, err := f.m.Resume(context.Background(), paused.ID, "v1"); err != nil {
				t.Fatal(err)
			}
			if got := waitTask(t, f.m, paused.ID); got.State != "failed" || got.Error != "conflict" {
				t.Fatalf("resumed=%+v", got)
			}
			if _, err := os.Stat(filepath.Join(f.root, "out.bin")); !os.IsNotExist(err) {
				t.Fatalf("unexpected output: %v", err)
			}
		})
	}
}

func TestAdaptiveParallelDownloadPauseResumeSkipsCompletedUnits(t *testing.T) {
	const size = 4 << 20
	f := newAdaptiveFixture(t, size, 1<<20, 1<<30, 8)
	paused, _ := f.pauseHalfway(t)
	priorCalls, priorRead := f.calls.Load(), f.read.Load()
	resumed, err := f.m.Resume(context.Background(), paused.ID, "v1")
	if err != nil || resumed.State != "queued" || resumed.DoneBytes != paused.DoneBytes {
		t.Fatalf("resumed=%+v err=%v", resumed, err)
	}
	got := waitTask(t, f.m, paused.ID)
	if got.State != "done" || got.DoneBytes != int64(size) {
		t.Fatalf("state=%s done=%d err=%s", got.State, got.DoneBytes, got.Error)
	}
	data, err := os.ReadFile(filepath.Join(f.root, "out.bin"))
	if err != nil || !bytes.Equal(data, f.payload) {
		t.Fatal("downloaded content mismatch after resume")
	}
	// Each completed unit is read once for validation, each missing one for copying.
	if n := f.read.Load() - priorRead; n != size {
		t.Fatalf("resume read %d bytes, want %d including verification", n, size)
	}
	if f.calls.Load() <= priorCalls {
		t.Fatal("adaptive probing did not resume")
	}
	if f.calls.Load() != f.closed.Load() {
		t.Fatalf("closed=%d dialed=%d: dedicated connections were not released", f.closed.Load(), f.calls.Load())
	}
}
