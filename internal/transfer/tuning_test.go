// Verify automatic defaults and per-job manual transfer settings.
// 注意事项：遵循 AGENTS.md > skills/ > 文件头注释。
package transfer

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"testing"
)

func TestTransferTuning(t *testing.T) {
	p := map[string]any{"sftpUploadKiB": float64(64), "sftpDownloadConnections": float64(3)}
	for _, dir := range []string{"upload", "download"} {
		if TransferTuning(p, dir) != (Tuning{}) {
			t.Fatal("missing mode must remain automatic")
		}
	}
	p["sftpUploadAuto"] = false
	if TransferTuning(p, "upload").Window != 64<<10 || TransferTuning(p, "download") != (Tuning{}) {
		t.Fatal("directions must be independent")
	}
	p["sftpUploadAuto"] = true
	p["sftpDownloadAuto"] = false
	if TransferTuning(p, "upload") != (Tuning{}) || TransferTuning(p, "download") != (Tuning{Window: 2048 << 10, Connections: 3}) {
		t.Fatal("manual values leaked into automatic mode")
	}
}

func TestManualDownload(t *testing.T) {
	for _, tc := range []struct{ target, extra int }{{1, 0}, {2, 1}, {8, 2}} {
		f := newAdaptiveFixture(t, 512<<10, 2<<20, 0, 3)
		f.m.parallelUnit = defaultParallelUnit
		job, err := f.m.Start(context.Background(), Request{SessionID: "s", Direction: "download", LocalPath: "out.bin", RemotePath: "/src.bin", Tuning: Tuning{Window: 64 << 10, Connections: tc.target}})
		if err != nil {
			t.Fatal(err)
		}
		got := waitTask(t, f.m, job.ID)
		data, err := os.ReadFile(filepath.Join(f.root, "out.bin"))
		if got.State != "done" || err != nil || !bytes.Equal(data, f.payload) || int(f.calls.Load()) != tc.extra || f.closed.Load() != f.calls.Load() {
			t.Fatalf("target %d: state %s, extra %d, err %v", tc.target, got.State, f.calls.Load(), err)
		}
	}
}
