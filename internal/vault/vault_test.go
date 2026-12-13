// Vault tests cover locked behavior, authenticated encryption and durable key wrapping.
// 注意事项：遵循 AGENTS.md > skills/ > 文件头注释。
package vault

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestVaultLifecycle(t *testing.T) {
	path := filepath.Join(t.TempDir(), "vault.key")
	v := New(path)
	if _, err := v.Encrypt([]byte("tdfx7Km2Q")); !errors.Is(err, ErrLocked) {
		t.Fatal(err)
	}
	if _, err := v.Decrypt(nil); !errors.Is(err, ErrLocked) {
		t.Fatal(err)
	}
	if err := v.InitializeMode("tdfx7Km2Q", Standard); err != nil {
		t.Fatal(err)
	}
	if v.IsUnlocked() {
		t.Fatal("initialize must leave locked")
	}
	raw, err := os.ReadFile(path)
	if err != nil || bytes.Contains(raw, []byte("tdfx7Km2Q")) {
		t.Fatal("key file not wrapped", err)
	}
	if err = v.Unlock("incorrect"); !errors.Is(err, ErrPassword) {
		t.Fatal(err)
	}
	if v.IsUnlocked() {
		t.Fatal("wrong password unlocked vault")
	}
	if err = v.Unlock("tdfx7Km2Q"); err != nil {
		t.Fatal(err)
	}
	plain := []byte("tdfx7Km2Q")
	sealed, err := v.Encrypt(plain)
	if err != nil || bytes.Equal(plain, sealed) {
		t.Fatal(err)
	}
	other, err := v.Encrypt(plain)
	if err != nil || bytes.Equal(other, sealed) {
		t.Fatal("nonce reused")
	}
	got, err := v.Decrypt(sealed)
	if err != nil || !bytes.Equal(got, plain) {
		t.Fatal(err)
	}
	damaged := append([]byte(nil), sealed...)
	damaged[len(damaged)-1] ^= 1
	if _, err = v.Decrypt(damaged); err == nil {
		t.Fatal("tamper accepted")
	}
	v.Lock()
	if v.IsUnlocked() {
		t.Fatal("lock failed")
	}
	reopened := New(path)
	if err = reopened.Unlock("tdfx7Km2Q"); err != nil {
		t.Fatal(err)
	}
	got, err = reopened.Decrypt(sealed)
	if err != nil || !bytes.Equal(got, plain) {
		t.Fatal("reopen failed", err)
	}
	reopened.Lock()
	if err = reopened.InitializeMode("tdfx7Km2Q", Standard); err == nil {
		t.Fatal("existing key replaced")
	}
}
