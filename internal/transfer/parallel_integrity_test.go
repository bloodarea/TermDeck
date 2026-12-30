// Test resume validation of sparse parallel download checkpoints.
// 注意事项：遵循 AGENTS.md > skills/ > 文件头注释。
// A short final unit can be acknowledged before a preceding unit.
package transfer

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"termdeck/internal/sftp"
)

func TestParallelResumeValidatesSparseCheckpoint(t *testing.T) {
	for _, change := range []string{"none", "remote", "stage", "both"} {
		t.Run(change, func(t *testing.T) {
			const unit = 32 << 10
			const size = 2*unit + 123
			f := newAdaptiveFixture(t, size, 0, 0, 2)
			fs := remoteLocal{f.r}
			const source = "/src.bin"
			info, err := fs.Stat(source)
			if err != nil {
				t.Fatal(err)
			}
			state := newParallelState(size, info.ModTime(), unit)
			j := &job{Task: Task{ID: "sparse", TotalBytes: size}, req: Request{RemotePath: source}, parallel: state, ctx: t.Context()}
			r := parallelRun{m: f.m, j: j, state: state}
			stage := bytes.Clone(f.payload)
			clear(stage[unit : 2*unit])
			// Model the original acknowledged tail independently of the current remote bytes.
			if change == "remote" || change == "both" {
				stage[size-1] ^= 1
			}
			r.completeUnit(0, stage[:unit])
			r.completeUnit(2, stage[2*unit:])
			if change == "stage" || change == "both" {
				stage[size-1] ^= 1
			}
			file, part, err := f.l.Temp(j.ID)
			if err != nil {
				t.Fatal(err)
			}
			j.checkpoint.part = part
			_, writeErr := file.Write(stage)
			if err := file.Close(); err != nil || writeErr != nil {
				t.Fatalf("stage write=%v close=%v", writeErr, err)
			}
			err = f.m.copyDownloadParallel(j, fs, source, "out.bin", size, info.ModTime())
			out, readErr := os.ReadFile(filepath.Join(f.root, "out.bin"))
			if change == "none" {
				if err != nil || readErr != nil || !bytes.Equal(out, f.payload) {
					t.Fatalf("valid sparse resume failed: copy=%v read=%v", err, readErr)
				}
			} else if !errors.Is(err, sftp.ErrConflict) || !os.IsNotExist(readErr) || j.DoneBytes != unit+123 {
				t.Fatalf("corruption must fail before copying: copy=%v read=%v done=%d", err, readErr, j.DoneBytes)
			}
		})
	}
}
