// 测试任务记录回收不影响活跃任务与断点。
// 注意事项：遵循 AGENTS.md > skills/ > 文件头注释。
package transfer

import (
	"strconv"
	"testing"
	"time"
)

func TestReserveTransferHistory(t *testing.T) {
	m := Manager{jobs: map[string]*job{}}
	for i := 0; i < 1000; i++ {
		id := strconv.Itoa(i)
		m.jobs[id] = &job{Task: Task{ID: id, State: "paused", UpdatedAt: time.Unix(int64(i), 0)}, finished: make(chan struct{})}
		close(m.jobs[id].finished)
	}
	if m.reserveJobLocked() {
		t.Fatal("evicted live checkpoint")
	}
	m.jobs["1"].State = "done"
	m.jobs["5"].State = "failed"
	if !m.reserveJobLocked() || m.jobs["1"] != nil || len(m.jobs) != 999 {
		t.Fatal("did not reclaim oldest completed job")
	}
}
