// Rewrap tests verify durable encrypted replacement and failure compensation.
// 注意事项：遵循 AGENTS.md > skills/ > 文件头注释。
package vault

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRewrapLifecycleAndAtomicFailure(t *testing.T) {
	path := filepath.Join(t.TempDir(), "vault.key")
	v := New(path)
	if err := v.InitializeMode("tdfx7Km2Q", Standard); err != nil {
		t.Fatal(err)
	}
	if err := v.Rewrap(strings.Repeat("x", 16)); !errors.Is(err, ErrLocked) {
		t.Fatal("locked rewrap", err)
	}
	if err := v.Unlock("tdfx7Km2Q"); err != nil {
		t.Fatal(err)
	}
	sealed, err := v.Encrypt([]byte("tdfx7Km2Q"))
	if err != nil {
		t.Fatal(err)
	}
	original, _ := os.ReadFile(path)
	next := strings.Repeat("x", 16)
	v.beforeRename = func() error { return errors.New("injected before rename") }
	if err := v.Rewrap(next); err == nil {
		t.Fatal("expected injected failure")
	}
	current, _ := os.ReadFile(path)
	if !bytes.Equal(original, current) {
		t.Fatal("old file changed before rename")
	}
	entries, _ := os.ReadDir(filepath.Dir(path))
	if len(entries) != 1 {
		t.Fatal("temporary file leaked")
	}
	v.beforeRename = nil
	if err := v.Unlock("tdfx7Km2Q"); err != nil {
		t.Fatal("old file unusable", err)
	}
	called := false
	if err := v.RewrapWithCommit(strings.Repeat("z", 16), next, func() error { called = true; return nil }); !errors.Is(err, ErrPassword) || called {
		t.Fatal("wrong wrapping password accepted")
	}
	if err := v.Rewrap(next); err != nil {
		t.Fatal(err)
	}
	v.Lock()
	if err := v.Unlock("tdfx7Km2Q"); !errors.Is(err, ErrPassword) {
		t.Fatal("old password accepted")
	}
	if err := v.Unlock(next); err != nil {
		t.Fatal(err)
	}
	plain, err := v.Decrypt(sealed)
	if err != nil || string(plain) != "tdfx7Km2Q" {
		t.Fatal("master key changed")
	}
}
func TestRewrapRollbackOnCommitFailure(t *testing.T) {
	path := filepath.Join(t.TempDir(), "vault.key")
	v := New(path)
	if err := v.InitializeMode("tdfx7Km2Q", Standard); err != nil {
		t.Fatal(err)
	}
	if err := v.Unlock("tdfx7Km2Q"); err != nil {
		t.Fatal(err)
	}
	original, _ := os.ReadFile(path)
	failure := errors.New("database commit failed")
	next := strings.Repeat("x", 16)
	if err := v.RewrapWithCommit("tdfx7Km2Q", next, func() error { return failure }); !errors.Is(err, failure) {
		t.Fatal(err)
	}
	after, _ := os.ReadFile(path)
	if !bytes.Equal(original, after) {
		t.Fatal("rollback did not restore exact encrypted bytes")
	}
	v.Lock()
	if err := v.Unlock(next); !errors.Is(err, ErrPassword) {
		t.Fatal("new password accepted after rollback")
	}
	if err := v.Unlock("tdfx7Km2Q"); err != nil {
		t.Fatal("old password unavailable", err)
	}
}
