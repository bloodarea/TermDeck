// Vault policy tests exercise platform-independent DPAPI seams and durable migration.
// 注意事项：遵循 AGENTS.md > skills/ > 文件头注释。
package vault

import (
	"bytes"
	"crypto/rand"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

type testProtector struct {
	available bool
	fail      bool
	calls     int
	key       []byte
}

func newTestProtector() *testProtector {
	k := make([]byte, 32)
	_, _ = rand.Read(k)
	return &testProtector{available: true, key: k}
}
func (p *testProtector) Available() bool { return p.available }
func (p *testProtector) Protect(b []byte) ([]byte, error) {
	if !p.available || p.fail {
		return nil, ErrThisMachine
	}
	return crypt(p.key, b, true)
}
func (p *testProtector) Unprotect(b []byte) ([]byte, error) {
	p.calls++
	if !p.available || p.fail {
		return nil, ErrThisMachine
	}
	return crypt(p.key, b, false)
}
func policyFixture(t *testing.T, m Mode) (*FileVault, *testProtector) {
	t.Helper()
	p := newTestProtector()
	v := NewWithProtector(filepath.Join(t.TempDir(), "vault.key"), p)
	if e := v.InitializeMode("tdfx7Km2Q", m); e != nil {
		t.Fatal(e)
	}
	return v, p
}
func TestPolicyUnlockMatrix(t *testing.T) {
	t.Run("standard", func(t *testing.T) {
		v, p := policyFixture(t, Standard)
		if e := v.Unlock("wrong"); !errors.Is(e, ErrPassword) {
			t.Fatal(e)
		}
		if e := v.Unlock("tdfx7Km2Q"); e != nil {
			t.Fatal(e)
		}
		if p.calls != 0 {
			t.Fatal("standard touched DPAPI")
		}
	})
	t.Run("convenience", func(t *testing.T) {
		v, p := policyFixture(t, Convenience)
		if e := v.Unlock("wrong"); e != nil {
			t.Fatal("OS priority", e)
		}
		v.Lock()
		p.fail = true
		if e := v.Unlock("wrong"); !errors.Is(e, ErrPassword) {
			t.Fatal(e)
		}
		if e := v.Unlock("tdfx7Km2Q"); e != nil {
			t.Fatal("password fallback", e)
		}
	})
	t.Run("strict", func(t *testing.T) {
		v, p := policyFixture(t, Strict)
		if e := v.UnlockOS(); e == nil {
			t.Fatal("OS alone unlocked strict")
		}
		p.fail = true
		if e := v.Unlock("tdfx7Km2Q"); !errors.Is(e, ErrThisMachine) {
			t.Fatal("password alone", e)
		}
		p.fail = false
		if e := v.Unlock("wrong"); !errors.Is(e, ErrPassword) {
			t.Fatal("DPAPI alone", e)
		}
		if e := v.Unlock("tdfx7Km2Q"); e != nil {
			t.Fatal(e)
		}
		w, _, _ := v.readKey()
		if len(w.Slots) != 0 {
			t.Fatal("strict leaked portable slot")
		}
	})
}
func TestPolicyAADTampering(t *testing.T) {
	for _, m := range []Mode{Standard, Convenience, Strict} {
		for _, field := range []string{"generation", "mode"} {
			t.Run(string(m)+"/"+field, func(t *testing.T) {
				v, _ := policyFixture(t, m)
				w, _, _ := v.readKey()
				if field == "generation" {
					w.Generation++
				} else {
					if m == Standard {
						w.Mode = Convenience
						w.Slots["os"] = Slot{Wrapped: []byte("invalid OS envelope")}
					} else if m == Convenience {
						w.Mode = Standard
						delete(w.Slots, "os")
					} else {
						inner, err := v.protector.Unprotect(w.StrictOuter)
						if err != nil {
							t.Fatal(err)
						}
						var slot Slot
						if err = json.Unmarshal(inner, &slot); err != nil {
							t.Fatal(err)
						}
						wipe(inner)
						w.Mode = Standard
						w.Slots = map[string]Slot{"password": slot}
						w.StrictOuter = nil
					}
				}
				raw, _ := marshalKey(w)
				if e := os.WriteFile(v.path, raw, 0600); e != nil {
					t.Fatal(e)
				}
				if e := v.Unlock("tdfx7Km2Q"); e == nil || v.IsUnlocked() {
					t.Fatal("tampered header unlocked")
				}
			})
		}
	}
}
func legacyFixture(t *testing.T) (*FileVault, []byte, []byte) {
	t.Helper()
	v, p := policyFixture(t, Standard)
	_ = p
	key := make([]byte, 32)
	salt := make([]byte, 16)
	_, _ = rand.Read(key)
	_, _ = rand.Read(salt)
	kek := derive("tdfx7Km2Q", salt)
	defer wipe(kek)
	wrapped, e := crypt(kek, key, true)
	if e != nil {
		t.Fatal(e)
	}
	raw, _ := json.Marshal(wrappedKey{1, salt, wrapped})
	if e = os.WriteFile(v.path, raw, 0600); e != nil {
		t.Fatal(e)
	}
	sealed, e := crypt(key, []byte("tdfx7Km2Q"), true)
	wipe(key)
	if e != nil {
		t.Fatal(e)
	}
	return v, raw, sealed
}
func TestLegacyMigrationPreservesCredentialsAndBackup(t *testing.T) {
	v, original, sealed := legacyFixture(t)
	if e := v.Unlock("wrong"); !errors.Is(e, ErrPassword) {
		t.Fatal(e)
	}
	after, _ := os.ReadFile(v.path)
	if !bytes.Equal(after, original) {
		t.Fatal("failed unlock replaced legacy")
	}
	if e := v.Unlock("tdfx7Km2Q"); e != nil {
		t.Fatal(e)
	}
	status, _ := v.Status()
	if status.Mode != Standard || status.Generation != 1 || !v.TakeMigrated() {
		t.Fatal("wrong migration metadata")
	}
	plain, e := v.Decrypt(sealed)
	if e != nil || string(plain) != "tdfx7Km2Q" {
		t.Fatal("credential lost")
	}
	backup, _ := os.ReadFile(v.path + ".v1.bak")
	if !bytes.Equal(backup, original) {
		t.Fatal("backup differs")
	}
	v.Lock()
	if e = v.Unlock("tdfx7Km2Q"); e != nil || v.TakeMigrated() {
		t.Fatal("migration replayed", e)
	}
	current, _ := os.ReadFile(v.path)
	var w keyFile
	_ = json.Unmarshal(current, &w)
	if w.Version != 2 {
		t.Fatal("not v2")
	}
	var sample map[string]any
	if e = json.Unmarshal(current, &sample); e != nil {
		t.Fatal(e)
	}
	passwordSlot := sample["slots"].(map[string]any)["password"].(map[string]any)
	passwordSlot["wrapped"] = "<redacted-base64>"
	passwordSlot["kdf"].(map[string]any)["salt"] = "<redacted-base64>"
	redacted, _ := json.Marshal(sample)
	t.Log("migrated-v2 redacted sample:", string(redacted))
}
func TestLegacyMigrationFailureIsAtomicAndIdempotent(t *testing.T) {
	v, original, _ := legacyFixture(t)
	v.beforeRename = func() error { return errors.New("injected") }
	if e := v.Unlock("tdfx7Km2Q"); e == nil {
		t.Fatal("expected failure")
	}
	after, _ := os.ReadFile(v.path)
	if !bytes.Equal(original, after) || v.IsUnlocked() {
		t.Fatal("failed migration changed live file")
	}
	entries, _ := os.ReadDir(filepath.Dir(v.path))
	for _, entry := range entries {
		if entry.Name() != "vault.key" && entry.Name() != "vault.key.v1.bak" {
			t.Fatal("temp residue")
		}
	}
	v.beforeRename = nil
	if e := v.Unlock("tdfx7Km2Q"); e != nil {
		t.Fatal("safe replay", e)
	}
}
func TestDamagedLegacyNeverOverwritten(t *testing.T) {
	v, _, _ := legacyFixture(t)
	raw := []byte(`{"version":1,"salt":"damaged","wrapped":"damaged"}`)
	_ = os.WriteFile(v.path, raw, 0600)
	if e := v.Unlock("tdfx7Km2Q"); e == nil {
		t.Fatal("corrupt file unlocked")
	}
	after, _ := os.ReadFile(v.path)
	if !bytes.Equal(raw, after) {
		t.Fatal("corrupt file replaced")
	}
}
func TestRecoveryLifecycleAndPasswordRevocation(t *testing.T) {
	v, p := policyFixture(t, Standard)
	if e := v.Unlock("tdfx7Km2Q"); e != nil {
		t.Fatal(e)
	}
	sealed, _ := v.Encrypt([]byte("tdfx7Km2Q"))
	code, e := v.ChangeMode("tdfx7Km2Q", Strict, "generate", nil)
	if e != nil || len(code) != 26 {
		t.Fatal("generate", e)
	}
	for _, r := range code {
		if !bytes.ContainsRune([]byte(crockford), r) {
			t.Fatal("alphabet")
		}
	}
	v.Lock()
	p.available = false
	if e = v.UnlockRecovery(code); e != nil {
		t.Fatal("recovery portable", e)
	}
	plain, e := v.Decrypt(sealed)
	if e != nil || string(plain) != "tdfx7Km2Q" {
		t.Fatal("recovery master changed")
	}
	p.available = true
	if _, e = v.ChangeMode("tdfx7Km2Q", Standard, "keep", nil); e != nil {
		t.Fatal(e)
	}
	v.Lock()
	if e = v.UnlockRecovery(code); e != nil {
		t.Fatal("keep revoked code", e)
	}
	if _, e = v.ChangeMode("tdfx7Km2Q", Standard, "off", nil); e != nil {
		t.Fatal(e)
	}
	v.Lock()
	if e = v.UnlockRecovery(code); e == nil {
		t.Fatal("off retained code")
	}
	if e = v.Unlock("tdfx7Km2Q"); e != nil {
		t.Fatal(e)
	}
	code, e = v.ChangeMode("tdfx7Km2Q", Convenience, "generate", nil)
	if e != nil {
		t.Fatal(e)
	}
	if e = v.RewrapWithCommit("tdfx7Km2Q", "tdfx7Km2Q_NEXT", func() error { return nil }); e != nil {
		t.Fatal(e)
	}
	v.Lock()
	if e = v.UnlockRecovery(code); e == nil {
		t.Fatal("password change retained code")
	}
	if e = v.Unlock("tdfx7Km2Q_NEXT"); e != nil {
		t.Fatal(e)
	}
}
func TestPolicyNonWindowsAndDefault(t *testing.T) {
	v, p := policyFixture(t, Standard)
	p.available = false
	if e := v.Unlock("tdfx7Km2Q"); e != nil {
		t.Fatal(e)
	}
	if _, e := v.ChangeMode("tdfx7Km2Q", Convenience, "off", nil); !errors.Is(e, ErrDPAPIUnsupported) {
		t.Fatal(e)
	}
	if _, e := v.ChangeMode("tdfx7Km2Q", Strict, "off", nil); !errors.Is(e, ErrDPAPIUnsupported) {
		t.Fatal(e)
	}
	for _, mode := range []Mode{Convenience, Strict} {
		other, adapter := policyFixture(t, mode)
		adapter.available = false
		if e := other.Unlock("tdfx7Km2Q"); e == nil {
			t.Fatal("unsupported vault silently downgraded")
		}
	}
	fresh := New(filepath.Join(t.TempDir(), "vault.key"))
	if e := fresh.Initialize("tdfx7Km2Q"); e != nil {
		t.Fatal(e)
	}
	status, e := fresh.Status()
	if e != nil {
		t.Fatal(e)
	}
	want := Standard
	if runtime.GOOS == "windows" {
		want = Convenience
	}
	if status.Mode != want {
		t.Fatalf("default mode %s want %s", status.Mode, want)
	}
}
func TestStrictRepackageRequiresRecoveryState(t *testing.T) {
	v, p := policyFixture(t, Strict)
	if e := v.Unlock("tdfx7Km2Q"); e != nil {
		t.Fatal(e)
	}
	code, e := v.ChangeMode("tdfx7Km2Q", Strict, "generate", nil)
	if e != nil {
		t.Fatal(e)
	}
	p.fail = true
	if _, e = v.ChangeMode("tdfx7Km2Q", Standard, "keep", nil); e == nil {
		t.Fatal("strict bypass without recovery state")
	}
	v.Lock()
	if e = v.UnlockRecovery(code); e != nil {
		t.Fatal(e)
	}
	status, _ := v.Status()
	generation := status.Generation
	if !status.RecoveryUnlocked {
		t.Fatal("recovery state not set")
	}
	if _, e = v.ChangeMode("tdfx7Km2Q", Standard, "keep", nil); e != nil {
		t.Fatal("recovery repackage failed", e)
	}
	status, _ = v.Status()
	if status.Mode != Standard || status.Generation != generation+1 || status.RecoveryUnlocked {
		t.Fatal("repackage state")
	}
	v.Lock()
	if e = v.UnlockRecovery(code); e != nil {
		t.Fatal(e)
	}
	v.Lock()
	status, _ = v.Status()
	if status.RecoveryUnlocked {
		t.Fatal("Lock retained recovery state")
	}
	if e = v.UnlockRecovery(code); e != nil {
		t.Fatal(e)
	}
	if e = v.Unlock("tdfx7Km2Q"); e != nil {
		t.Fatal(e)
	}
	status, _ = v.Status()
	if status.RecoveryUnlocked {
		t.Fatal("normal unlock retained recovery state")
	}
}

func TestModeAtomicFailureAndAuditRollback(t *testing.T) {
	v, _ := policyFixture(t, Standard)
	_ = v.Unlock("tdfx7Km2Q")
	original, _ := os.ReadFile(v.path)
	v.beforeRename = func() error { return errors.New("injected") }
	if _, e := v.ChangeMode("tdfx7Km2Q", Convenience, "generate", nil); e == nil {
		t.Fatal("rename seam ignored")
	}
	after, _ := os.ReadFile(v.path)
	if !bytes.Equal(original, after) {
		t.Fatal("changed before rename")
	}
	entries, _ := os.ReadDir(filepath.Dir(v.path))
	if len(entries) != 1 {
		t.Fatal("temp residue")
	}
	v.beforeRename = nil
	if _, e := v.ChangeMode("tdfx7Km2Q", Strict, "generate", func() error { return errors.New("audit failed") }); e == nil {
		t.Fatal("audit failure accepted")
	}
	after, _ = os.ReadFile(v.path)
	if !bytes.Equal(original, after) {
		t.Fatal("audit rollback changed file")
	}
}
