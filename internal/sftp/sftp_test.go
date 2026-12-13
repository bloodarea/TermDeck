// Filesystem tests cover root confinement, no-follow links and deterministic public error mapping.
// 注意事项：遵循 AGENTS.md > skills/ > 文件头注释。
package sftp

import (
	"errors"
	psftp "github.com/pkg/sftp"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestNormalizeAndErrors(t *testing.T) {
	for _, p := range []string{"../x", "/../../x", "a/../../x", "a\\b", "a\x00b"} {
		if _, e := Normalize(p); !errors.Is(e, ErrPathEscapes) {
			t.Errorf("accepted escape %q", p)
		}
	}
	if p, e := Normalize("/a/../b"); e != nil || p != "/b" {
		t.Fatal(p, e)
	}
	for _, tc := range []struct {
		e      error
		status int
		code   string
	}{{ErrPathEscapes, 403, "forbidden"}, {os.ErrPermission, 403, "forbidden"}, {os.ErrNotExist, 404, "not_found"}, {ErrConflict, 409, "conflict"}, {os.ErrExist, 409, "conflict"}, {ErrInvalid, 422, "invalid"}, {&psftp.StatusError{Code: 3}, 403, "forbidden"}, {&psftp.StatusError{Code: 2}, 404, "not_found"}, {&psftp.StatusError{Code: 4}, 409, "conflict"}, {errors.New("private native path"), 500, "internal"}} {
		s, c := ErrorCode(tc.e)
		if s != tc.status || c != tc.code {
			t.Fatalf("mapping %d %s", s, c)
		}
	}
}
func TestLocalOperationsAndConfinement(t *testing.T) {
	root := t.TempDir()
	fs, e := NewLocal(root)
	if e != nil {
		t.Fatal(e)
	}
	defer fs.Close()
	for _, p := range []string{"..", "../secret", "a/../../secret", "/etc/passwd", filepath.Join(t.TempDir(), "secret"), "C:/secret", "\\\\server\\share", ".tmp/x"} {
		if _, e = fs.Stat(p); !errors.Is(e, ErrPathEscapes) {
			t.Fatalf("escape accepted: %q %v", p, e)
		}
	}
	if e = fs.Mkdir("folder"); e != nil {
		t.Fatal(e)
	}
	if e = Write(fs, "folder/file", "hello 世界\n"); e != nil {
		t.Fatal(e)
	}
	if e = Copy(fs, "folder", "copy", false, false); !errors.Is(e, ErrConflict) {
		t.Fatal(e)
	}
	if e = Copy(fs, "folder", "copy", true, false); e != nil {
		t.Fatal(e)
	}
	if e = Copy(fs, "folder/file", "copy/file", false, false); !errors.Is(e, ErrConflict) {
		t.Fatal(e)
	}
	if e = Copy(fs, "folder/file", "copy/file", false, true); e != nil {
		t.Fatal(e)
	}
	if e = fs.Rename("copy/file", "copy/renamed"); e != nil {
		t.Fatal(e)
	}
	if e = fs.Chmod("copy/renamed", 0600); e != nil {
		t.Fatal(e)
	}
	if got, e := Read(fs, "copy/renamed"); e != nil || got != "hello 世界\n" {
		t.Fatal("content mismatch", e)
	}
	if e = fs.Remove("copy", false); !errors.Is(e, ErrConflict) {
		t.Fatal(e)
	}
	if e = fs.Remove("copy", true); e != nil {
		t.Fatal(e)
	}
	if e = Write(fs, "large", strings.Repeat("x", TextLimit+1)); !errors.Is(e, ErrInvalid) {
		t.Fatal(e)
	}
	if e = os.WriteFile(filepath.Join(root, "large"), []byte(strings.Repeat("x", TextLimit+1)), 0600); e != nil {
		t.Fatal(e)
	}
	if _, e = Read(fs, "large"); !errors.Is(e, ErrInvalid) {
		t.Fatal(e)
	}
	if e = fs.Remove("/", true); !errors.Is(e, ErrPathEscapes) {
		t.Fatal(e)
	}
}
func TestLocalNeverFollowsSymlinks(t *testing.T) {
	root := t.TempDir()
	outside := t.TempDir()
	if e := os.WriteFile(filepath.Join(outside, "secret"), []byte("sentinel"), 0600); e != nil {
		t.Fatal(e)
	}
	if e := os.Symlink(outside, filepath.Join(root, "link")); e != nil {
		t.Skip("symlink privilege unavailable")
	}
	fs, e := NewLocal(root)
	if e != nil {
		t.Fatal(e)
	}
	defer fs.Close()
	for _, p := range []string{"link", "link/secret"} {
		if _, e = fs.Stat(p); !errors.Is(e, ErrPathEscapes) {
			t.Fatal("followed link", e)
		}
		if e = Write(fs, p, "changed"); !errors.Is(e, ErrPathEscapes) {
			t.Fatal("wrote link", e)
		}
	}
	if e = os.Symlink(".", filepath.Join(root, "inner")); e != nil {
		t.Fatal(e)
	}
	if _, e = fs.List("inner"); !errors.Is(e, ErrPathEscapes) {
		t.Fatal("followed in-root link", e)
	}
	if got, e := os.ReadFile(filepath.Join(outside, "secret")); e != nil || string(got) != "sentinel" {
		t.Fatal("outside changed")
	}
	if e = os.Symlink(outside, filepath.Join(root, ".tmp")); e != nil {
		t.Fatal(e)
	}
	if _, _, e = fs.Temp("abc"); !errors.Is(e, ErrPathEscapes) {
		t.Fatal("followed staging link", e)
	}
}
func TestLocalPublishNoClobber(t *testing.T) {
	fs, e := NewLocal(t.TempDir())
	if e != nil {
		t.Fatal(e)
	}
	defer fs.Close()
	if e = Write(fs, "destination", "old"); e != nil {
		t.Fatal(e)
	}
	f, p, e := fs.Temp("abc")
	if e != nil {
		t.Fatal(e)
	}
	_, _ = f.Write([]byte("new"))
	_ = f.Close()
	if e = fs.Publish(p, "destination", false); !os.IsExist(e) {
		t.Fatal("overwrote destination", e)
	}
	if e = fs.Publish(p, "destination", true); e != nil {
		t.Fatal(e)
	}
	if got, e := Read(fs, "destination"); e != nil || got != "new" {
		t.Fatal(e)
	}
}
