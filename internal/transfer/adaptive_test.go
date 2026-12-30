// Exercise adaptive sampling, connection retirement and shared session limits.
// 注意事项：遵循 AGENTS.md > skills/ > 文件头注释。
package transfer

import (
	"context"
	"testing"
	"time"
)

func TestSamplerResumeRollbackAndRetry(t *testing.T) {
	s := sampler{bytes: 9000, at: time.Now()}
	check := func(delta int64, active, want int) {
		t.Helper()
		if got := s.target(s.at.Add(time.Second), s.bytes+delta, 12000, active, 4, .10, time.Second); got != want {
			t.Fatalf("target=%d want %d after %d bytes", got, want, delta)
		}
	}
	check(100, 1, 2)
	if s.speed != 100 {
		t.Fatal(s.speed)
	}
	s.probingFrom = 1
	check(105, 2, 1)
	check(100, 1, 1)
	check(100, 1, 1)
	check(100, 1, 2)
	s.probingFrom = 1
	check(180, 2, 4)
	s.probingFrom = 2
	check(320, 4, 4)
	check(180, 4, 2)
}

func TestParallelSessionBudget(t *testing.T) {
	t.Setenv("TERMDECK_SFTP_MAX_CONNECTIONS", "2")
	m := New(nil, nil)
	defer m.Close()
	release, ok := m.reserveExtra("s")
	if !ok {
		t.Fatal("first connection denied")
	}
	if _, ok = m.reserveExtra("s"); ok {
		t.Fatal("second job exceeded session budget")
	}
	other, ok := m.reserveExtra("other")
	if !ok {
		t.Fatal("unrelated session blocked")
	}
	other()
	release()
	release()
	again, ok := m.reserveExtra("s")
	if !ok {
		t.Fatal("slot leaked")
	}
	again()
	if len(m.extraInUse) != 0 {
		t.Fatal(m.extraInUse)
	}
}

func TestParallelRetiresUnproductiveWorkerBeforeCompletion(t *testing.T) {
	f := newAdaptiveFixture(t, 4<<20, 2<<20, 2<<20, 2)
	task, err := f.m.Start(context.Background(), Request{SessionID: "s", Direction: "download", LocalPath: "out.bin", RemotePath: "/src.bin"})
	if err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for f.closed.Load() == 0 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	current, _ := f.m.Get(task.ID)
	if f.closed.Load() == 0 || current.DoneBytes >= current.TotalBytes {
		t.Fatalf("no early retirement: %+v", current)
	}
	if got := waitTask(t, f.m, task.ID); got.State != "done" || got.DoneBytes != int64(len(f.payload)) {
		t.Fatal(got)
	}
	if f.calls.Load() < 2 || f.closed.Load() != f.calls.Load() {
		t.Fatalf("dials=%d closes=%d", f.calls.Load(), f.closed.Load())
	}
}
