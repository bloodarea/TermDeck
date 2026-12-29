// Verify paused-transfer retention limits, expiry cleanup and stale staging removal.
// 注意事项：遵循 AGENTS.md > skills/ > 文件头注释。
package transfer

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"termdeck/internal/sftp"
)

type listingLocal struct{ remoteLocal }

func (l listingLocal) List(p string) ([]sftp.Entry, error) {
	return l.Local.List(strings.TrimPrefix(p, "/"))
}

func TestPausedLimitAndExpiry(t *testing.T) {
	l, _ := local(t)
	m := New(l, func(context.Context, string) (sftp.FileSystem, error) { return nil, nil })
	defer m.Close()
	now := time.Now()
	for i := 0; i < maxPausedJobs; i++ {
		id := fmt.Sprintf("%032x", i)
		finished := make(chan struct{})
		close(finished)
		m.jobs[id] = &job{Task: Task{ID: id, State: "paused", UpdatedAt: now}, finished: finished, cancel: func() {}}
	}
	running := &job{Task: Task{ID: strings.Repeat("f", 32), State: "running", Resumable: true}, ctx: context.Background(), cancel: func() {}, finished: make(chan struct{})}
	m.jobs[running.ID] = running
	if _, err := m.Pause(running.ID); !errors.Is(err, ErrPausedLimit) {
		t.Fatalf("pause beyond cap: %v", err)
	}
}

func TestExpiredPausedJobReleasesRecordAndStaging(t *testing.T) {
	l, _ := local(t)
	m := New(l, func(context.Context, string) (sftp.FileSystem, error) { return nil, nil })
	defer m.Close()
	id := strings.Repeat("a", 32)
	f, part, err := l.Temp(id)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = f.Write([]byte("partial")); err != nil {
		t.Fatal(err)
	}
	if err = f.Close(); err != nil {
		t.Fatal(err)
	}
	finished := make(chan struct{})
	close(finished)
	j := &job{Task: Task{ID: id, Direction: "download", State: "paused", UpdatedAt: time.Now().Add(-pausedJobLifetime - time.Minute)}, checkpoint: copyCheckpoint{part: part}, finished: finished}
	m.jobs[id] = j
	m.expirePaused(time.Now())
	deadline := time.Now().Add(time.Second)
	for {
		if _, err = m.Get(id); errors.Is(err, os.ErrNotExist) {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("expired paused job stayed in manager")
		}
		time.Sleep(time.Millisecond)
	}
	if _, err = os.Stat(part); !os.IsNotExist(err) {
		t.Fatalf("expired stage remains: %v", err)
	}
}

func TestStagingCleanupOnlyRemovesPrivateFiles(t *testing.T) {
	l, _ := local(t)
	r, root := local(t)
	m := New(l, func(context.Context, string) (sftp.FileSystem, error) { return nil, nil })
	defer m.Close()
	stale := []string{".termdeck-" + strings.Repeat("a", 32) + ".part", ".termdeck-" + strings.Repeat("b", 32) + ".tmp"}
	keep := []string{".termdeck-user.part", ".termdeck-" + strings.Repeat("g", 32) + ".part", "normal.part", ".termdeck-" + strings.Repeat("d", 32) + ".part"}
	for _, name := range append(append([]string{}, stale...), keep...) {
		if err := os.WriteFile(root+string(os.PathSeparator)+name, []byte(name), 0600); err != nil {
			t.Fatal(err)
		}
	}
	old := time.Now().Add(-pausedJobLifetime - time.Hour)
	for _, name := range stale {
		if err := os.Chtimes(root+string(os.PathSeparator)+name, old, old); err != nil {
			t.Fatal(err)
		}
	}
	m.CleanStaging(context.Background(), "/", listingLocal{remoteLocal{r}})
	for _, name := range stale {
		if _, err := os.Stat(root + string(os.PathSeparator) + name); !os.IsNotExist(err) {
			t.Fatalf("stale %s remains", name)
		}
	}
	for _, name := range keep {
		if _, err := os.Stat(root + string(os.PathSeparator) + name); err != nil {
			t.Fatalf("kept %s removed: %v", name, err)
		}
	}
}

func TestLocalStartupCleanupRemovesStagingOnly(t *testing.T) {
	l, root := local(t)
	f, part, err := l.Temp(strings.Repeat("c", 32))
	if err != nil {
		t.Fatal(err)
	}
	if _, err = f.Write([]byte("leftover")); err != nil {
		t.Fatal(err)
	}
	if err = f.Close(); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(root+"/keep.txt", []byte("keep"), 0600); err != nil {
		t.Fatal(err)
	}
	if err = l.CleanupStaging(); err != nil {
		t.Fatal(err)
	}
	if _, err = os.Stat(part); !os.IsNotExist(err) {
		t.Fatalf("local staging remains: %v", err)
	}
	if _, err = os.Stat(root + "/keep.txt"); err != nil {
		t.Fatalf("user file removed: %v", err)
	}
}
