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
	"time"

	"termdeck/internal/privacy"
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
		t.Fatalf("round trip mismatch (bytes=%d, err=%v)", len(got), err)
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
				t.Fatalf("redacted output mismatch (bytes=%d, err=%v)", len(got), err)
			}
		})
	}
}

func TestDefaultScannerRedactsCredentialFormats(t *testing.T) {
	for _, tc := range []struct {
		name, input, want string
	}{
		{"github", "ghp_" + strings.Repeat("A", 36), "***"},
		{"jwt", "eyJhbGciOiJub25lIn0.eyJzdWIiOiJ4In0." + strings.Repeat("A", 12), "***"},
		{"vault secret", "VaultToken:" + "example-password-1234`", "VaultToken:***"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w, err := New(t.TempDir(), "session")
			if err != nil {
				t.Fatal(err)
			}
			if n, err := w.Write([]byte(tc.input)); err != nil || n != len(tc.input) {
				t.Fatalf("Write = %d, %v", n, err)
			}
			if err := w.Close(); err != nil {
				t.Fatal(err)
			}
			got, err := os.ReadFile(w.Path())
			if err != nil || string(got) != tc.want {
				t.Fatalf("default output mismatch (bytes=%d, err=%v)", len(got), err)
			}
		})
	}
}

func TestDefaultScannerSettlesLongCredentialChunks(t *testing.T) {
	for _, tc := range []struct{ name, token string }{
		{"github", "ghp_" + strings.Repeat("A", 36)},
		{"jwt", "eyJhbGciOiJub25lIn0.eyJzdWIiOiJ4In0." + strings.Repeat("A", 12)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w, err := NewWithScanner(t.TempDir(), "session", nil)
			if err != nil {
				t.Fatal(err)
			}
			prefix, suffix := strings.Repeat("ordinary prefix ", 90), strings.Repeat(" ordinary suffix", 90)
			chunks := [][]byte{[]byte(prefix + tc.token[:2])}
			for _, b := range []byte(tc.token[2:]) {
				chunks = append(chunks, []byte{b})
			}
			chunks = append(chunks, []byte(suffix))
			for _, chunk := range chunks {
				if n, err := w.Write(chunk); err != nil || n != len(chunk) {
					t.Fatalf("Write = %d, %v", n, err)
				}
			}
			if err := w.Close(); err != nil {
				t.Fatal(err)
			}
			got, err := os.ReadFile(w.Path())
			if err != nil || string(got) != prefix+"***"+suffix {
				t.Fatalf("long chunk output mismatch (bytes=%d, err=%v)", len(got), err)
			}
		})
	}
}

func TestWriterPreservesStickyFileErrors(t *testing.T) {
	w, err := New(t.TempDir(), "session")
	if err != nil {
		t.Fatal(err)
	}
	if err := w.file.Close(); err != nil {
		t.Fatal(err)
	}
	input := []byte(strings.Repeat("ordinary bytes ", 100))
	if n, err := w.Write(input); n != 0 || !errors.Is(err, os.ErrClosed) {
		t.Fatalf("failed file Write = %d, %v", n, err)
	}
	if n, err := w.Write([]byte("later")); n != 0 || !errors.Is(err, os.ErrClosed) {
		t.Fatalf("sticky error Write = %d, %v", n, err)
	}
	if err := w.Close(); !errors.Is(err, os.ErrClosed) {
		t.Fatalf("Close error = %v", err)
	}
}

func TestSecretAcrossLongChunksAndUTF8Split(t *testing.T) {
	secret := "слово-秘密"
	input := strings.Repeat("ordinary-safe-prefix ", 80) + secret + strings.Repeat(" ordinary-safe-suffix", 80)
	encoded := []byte(input)
	secretAt := strings.Index(input, secret)
	// Include a split inside both the multibyte rune and the secret itself.
	chunks := [][]byte{encoded[:secretAt+1], encoded[secretAt+1 : secretAt+5], encoded[secretAt+5:]}
	w, err := NewWithSecrets(t.TempDir(), "session", []string{secret})
	if err != nil {
		t.Fatal(err)
	}
	for _, chunk := range chunks {
		if n, err := w.Write(chunk); err != nil || n != len(chunk) {
			t.Fatalf("Write = %d, %v", n, err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(w.Path())
	want := strings.Repeat("ordinary-safe-prefix ", 80) + "***" + strings.Repeat(" ordinary-safe-suffix", 80)
	if err != nil || string(got) != want {
		t.Fatalf("streamed output mismatch (bytes=%d, err=%v)", len(got), err)
	}
}

func TestMaskPanicPermanentlyFailsClosed(t *testing.T) {
	w, err := NewWithSecrets(t.TempDir(), "session", []string{"part-one-part-two"})
	if err != nil {
		t.Fatal(err)
	}
	if n, err := w.Write([]byte("part-one-")); err != nil || n != len("part-one-") {
		t.Fatalf("buffer Write = %d, %v", n, err)
	}
	out := w.maskOutput(func() []byte { panic("synthetic masking failure") })
	if string(out) != "***" || !w.failClosed || w.stream != nil {
		t.Fatal("mask panic did not discard stream state")
	}
	if err := w.writeOutput(out); err != nil {
		t.Fatal(err)
	}
	for _, chunk := range []string{"part-two", "more ordinary text"} {
		if n, err := w.Write([]byte(chunk)); err != nil || n != len(chunk) {
			t.Fatalf("post-panic Write = %d, %v", n, err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(w.Path())
	if err != nil || string(got) != "*********" {
		t.Fatalf("post-panic output mismatch (bytes=%d, err=%v)", len(got), err)
	}
}

func TestSecretsSanitizedAndCombinedWithGlobalRules(t *testing.T) {
	previous := privacy.Rules()
	t.Cleanup(func() {
		if err := privacy.SetCustomRules(previous); err != nil {
			t.Fatal(err)
		}
	})
	if err := privacy.SetCustomRules([]privacy.Rule{{Type: "word", Pattern: "custom-value", Enabled: true, Action: privacy.Mask}}); err != nil {
		t.Fatal(err)
	}
	secrets := []string{"", " \t\n", "x", "密", "exact-value", "exact-value", "秘密"}
	if sanitized := sanitizeSecrets(secrets); len(sanitized) != 2 {
		t.Fatalf("sanitized secret count = %d", len(sanitized))
	}
	w, err := NewWithSecrets(t.TempDir(), "session", secrets)
	if err != nil {
		t.Fatal(err)
	}
	input := "x 密 custom-value exact-value 秘密"
	if n, err := w.Write([]byte(input)); err != nil || n != len(input) {
		t.Fatalf("Write = %d, %v", n, err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(w.Path())
	if err != nil || string(got) != "x 密 *** *** ***" {
		t.Fatalf("combined output mismatch (bytes=%d, err=%v)", len(got), err)
	}
}

func TestPEMAndBinaryControlsAreRedactedAndPreserved(t *testing.T) {
	pem := "-----BEGIN " + "PRIVATE KEY-----\n" + "not-a-real-key\n" + "-----END " + "PRIVATE KEY-----"
	input := append([]byte("before\x00"+pem), append([]byte{0xff}, []byte("after")...)...)
	w, err := New(t.TempDir(), "session")
	if err != nil {
		t.Fatal(err)
	}
	for _, b := range input {
		if n, err := w.Write([]byte{b}); err != nil || n != 1 {
			t.Fatalf("Write = %d, %v", n, err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(w.Path())
	if err != nil || !bytes.HasPrefix(got, []byte("before\x00<private key blocked>")) || !bytes.HasSuffix(got, []byte{0xff, 'a', 'f', 't', 'e', 'r'}) || bytes.Contains(got, []byte("not-a-real-key")) {
		t.Fatalf("PEM output mismatch (bytes=%d, err=%v)", len(got), err)
	}
}

func TestNewWithSecretsDoesNotUseCustomRuleLimit(t *testing.T) {
	secrets := make([]string, 40)
	for i := range secrets {
		secrets[i] = "secret-value-" + strings.Repeat("x", i+1)
	}
	w, err := NewWithSecrets(t.TempDir(), "session", secrets)
	if err != nil {
		t.Fatal(err)
	}
	for i, secret := range secrets {
		if n, err := w.Write([]byte(secret)); err != nil || n != len(secret) {
			t.Fatalf("Write secret %d = %d, %v", i, n, err)
		}
		if n, err := w.Write([]byte("\n")); err != nil || n != 1 {
			t.Fatalf("Write separator = %d, %v", n, err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(w.Path())
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(got), "secret-value-") || strings.Count(string(got), "***") != len(secrets) {
		t.Fatalf("secrets not all masked (bytes=%d)", len(got))
	}
}

func TestCreateLogFileRetriesCollision(t *testing.T) {
	dir := t.TempDir()
	w, err := NewWithScanner(dir, "session", privacy.Default())
	if err != nil {
		t.Fatal(err)
	}
	_ = w.Close()
	root, err := sessionRoot(dir, "session", false)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	now := time.Date(2026, 12, 13, 12, 34, 56, 123456789, time.Local)
	base := now.Format("20060102-150405.000000000") + ".log"
	if err := root.WriteFile(base, []byte("existing"), 0600); err != nil {
		t.Fatal(err)
	}
	file, name, err := createLogFile(root, now)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	if name == base || !namePattern.MatchString(name) {
		t.Fatalf("collision name = %q", name)
	}
	if got, err := root.ReadFile(base); err != nil || string(got) != "existing" {
		t.Fatalf("existing collision file changed: %q, %v", got, err)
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
	data := bytes.Repeat([]byte("x "), limit/2)
	if n, err := w.Write(data); err != nil || n != len(data) {
		t.Fatalf("boundary Write = %d, %v", n, err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	name := filepath.Base(w.Path())
	if got, err := Read(dir, "session", name); err != nil || !bytes.Equal(got, data) {
		t.Fatalf("exact limit Read: bytes=%d, err=%v", len(got), err)
	}
	w, err = New(dir, "session")
	if err != nil {
		t.Fatal(err)
	}
	if n, err := w.Write(append(data, 'x')); err != nil || n != len(data)+1 {
		t.Fatalf("above read cap Write = %d, %v", n, err)
	}
	name = filepath.Base(w.Path())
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
