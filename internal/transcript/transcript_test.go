// Transcript tests cover private storage, streaming redaction and rooted path containment.
// 注意事项：遵循 AGENTS.md > skills/ > 文件头注释。
package transcript

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestWriterRoundTripAndPermissions(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "logs")
	w, err := New(dir, "abc-123_x.y")
	if err != nil {
		t.Fatal(err)
	}
	data := []byte{0, 1, '\r', '\n', 255, 'x'}
	for _, chunk := range [][]byte{data[:3], data[3:]} {
		if n, err := w.Write(chunk); err != nil || n != len(chunk) {
			t.Fatalf("Write = %d, %v", n, err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatalf("second Close: %v", err)
	}
	if n, err := w.Write([]byte("late")); n != 0 || !errors.Is(err, os.ErrClosed) {
		t.Fatalf("write after Close = %d, %v", n, err)
	}
	got, err := os.ReadFile(w.Path())
	if err != nil || !bytes.Equal(got, data) {
		t.Fatalf("round trip = %v, %v", got, err)
	}
	if rel, err := filepath.Rel(dir, w.Path()); err != nil || filepath.IsAbs(rel) || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		t.Fatalf("Path escaped dir: %q, %v", rel, err)
	}
	if runtime.GOOS == "windows" {
		t.Log("POSIX mode assertion not applicable on Windows; creation requests 0700/0600")
		return
	}
	for _, tc := range []struct {
		path string
		mode os.FileMode
	}{{dir, 0700}, {filepath.Dir(w.Path()), 0700}, {w.Path(), 0600}} {
		info, err := os.Stat(tc.path)
		if err != nil || info.Mode().Perm() != tc.mode {
			t.Fatalf("permissions %s: %v, %v", tc.path, info, err)
		}
	}
}

func TestInvalidSessionID(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "not-created")
	for _, id := range []string{"", "../x", ".", "..", strings.Repeat("a", 65), "a/b", `a\b`, "x:y", "with space", "中文", "line\n"} {
		if _, err := New(dir, id); !errors.Is(err, ErrInvalidSessionID) {
			t.Errorf("New accepted %q: %v", id, err)
		}
		if _, err := List(dir, id); !errors.Is(err, ErrInvalidSessionID) {
			t.Errorf("List accepted %q: %v", id, err)
		}
		if _, err := Read(dir, id, "sample.log"); !errors.Is(err, ErrInvalidSessionID) {
			t.Errorf("Read accepted %q: %v", id, err)
		}
	}
	if _, err := os.Stat(dir); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("invalid IDs created a directory: %v", err)
	}
	if _, err := New("", "valid"); err == nil {
		t.Fatal("empty directory accepted")
	}
	w, err := New(t.TempDir(), strings.Repeat("a", 64))
	if err != nil {
		t.Fatalf("64-character session: %v", err)
	}
	_ = w.Close()
}

func TestRedactionAcrossChunks(t *testing.T) {
	for _, tc := range []struct {
		name    string
		secrets []string
		chunks  []string
		want    string
	}{
		{"plain", nil, []string{"raw\x00", "bytes"}, "raw\x00bytes"},
		{"matches", []string{"", "tdfx7Km2Q", "SECOND"}, []string{"tdfx7Km2Q SECOND tdfx7Km2Q"}, "*** *** ***"},
		{"split", []string{"tdfx7Km2Q"}, []string{"before td", "fx", "7Km", "2Q after"}, "before *** after"},
		{"unmatched-prefix", []string{"tdfx7Km2Q"}, []string{"td", "fx"}, "tdfx"},
		{"overlap", []string{"tdfx7K", "tdfx7Km2Q"}, []string{"tdfx7K", "m2Q tdfx7K"}, "*** ***"},
		{"mismatch", []string{"tdfx7Km2Q"}, []string{"td", "X tdfx7Km2Q"}, "tdX ***"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			w, err := NewWithSecrets(dir, "session", tc.secrets)
			if err != nil {
				t.Fatal(err)
			}
			for _, chunk := range tc.chunks {
				if n, err := w.Write([]byte(chunk)); err != nil || n != len(chunk) {
					t.Fatalf("Write = %d, %v", n, err)
				}
			}
			if err := w.Close(); err != nil {
				t.Fatal(err)
			}
			got, err := os.ReadFile(w.Path())
			if err != nil || string(got) != tc.want {
				t.Fatalf("redacted bytes = %q, %v; want %q", got, err, tc.want)
			}
		})
	}
}

func TestListReadAndTraversal(t *testing.T) {
	dir := t.TempDir()
	w, err := New(dir, "session")
	if err != nil {
		t.Fatal(err)
	}
	_, _ = w.Write([]byte("output"))
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	name := filepath.Base(w.Path())
	if err := os.WriteFile(filepath.Join(dir, "session", "ignore.txt"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	names, err := List(dir, "session")
	if err != nil || len(names) != 1 || names[0] != name {
		t.Fatalf("List = %v, %v", names, err)
	}
	if got, err := Read(dir, "session", name); err != nil || string(got) != "output" {
		t.Fatalf("Read = %q, %v", got, err)
	}
	entries, err := ListEntries(dir, "session")
	if err != nil || len(entries) != 1 || entries[0].Name != name || entries[0].Size != 6 || entries[0].ModTime.IsZero() {
		t.Fatalf("ListEntries = %v, %v", entries, err)
	}
	for _, name := range []string{"", "../outside.log", `..\outside.log`, "/outside.log", "C:outside.log", "wrong.txt", strings.Repeat("a", 129) + ".log"} {
		if _, err := Read(dir, "session", name); !errors.Is(err, ErrInvalidName) {
			t.Errorf("Read accepted name %q: %v", name, err)
		}
	}
	if _, err := List(dir, "missing"); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("missing session = %v", err)
	}
}

func TestReadSizeLimit(t *testing.T) {
	const limit = 5 << 20
	dir := t.TempDir()
	w, err := New(dir, "session")
	if err != nil {
		t.Fatal(err)
	}
	data := bytes.Repeat([]byte("x"), limit)
	if n, err := w.Write(data); err != nil || n != len(data) {
		t.Fatalf("boundary Write = %d, %v", n, err)
	}
	name := filepath.Base(w.Path())
	if got, err := Read(dir, "session", name); err != nil || !bytes.Equal(got, data) {
		t.Fatalf("exact limit Read: bytes=%d, err=%v", len(got), err)
	}
	if n, err := w.Write([]byte("x")); err != nil || n != 1 {
		t.Fatalf("append above read cap = %d, %v", n, err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	if got, err := Read(dir, "session", name); !errors.Is(err, ErrTooLarge) || got != nil {
		t.Fatalf("over-limit Read: bytes=%d, err=%v", len(got), err)
	}
}

func TestSymlinkEscapeRejected(t *testing.T) {
	dir, outside := t.TempDir(), t.TempDir()
	if err := os.Symlink(outside, filepath.Join(dir, "escape")); err != nil {
		t.Skipf("symlink creation unavailable: %v", err)
	}
	if w, err := New(dir, "escape"); err == nil {
		_ = w.Close()
		t.Fatal("New followed an escaping session symlink")
	}
	if _, err := List(dir, "escape"); err == nil {
		t.Fatal("List followed an escaping session symlink")
	}
	entries, err := os.ReadDir(outside)
	if err != nil || len(entries) != 0 {
		t.Fatalf("New created outside dir: %v, %v", entries, err)
	}
	w, err := New(dir, "safe")
	if err != nil {
		t.Fatal(err)
	}
	_ = w.Close()
	if err := os.WriteFile(filepath.Join(outside, "outside.log"), []byte("outside"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(outside, "outside.log"), filepath.Join(dir, "safe", "link.log")); err != nil {
		t.Fatal(err)
	}
	if _, err := Read(dir, "safe", "link.log"); err == nil {
		t.Fatal("Read followed an escaping log symlink")
	}
}
