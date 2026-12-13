//go:build windows

// Native Windows DPAPI smoke tests verify actual user-scope envelope round trips.
// 注意事项：遵循 AGENTS.md > skills/ > 文件头注释。
package vault

import (
	"errors"
	"path/filepath"
	"testing"
)

func TestNativeWindowsDPAPI(t *testing.T) {
	for _, mode := range []Mode{Convenience, Strict} {
		t.Run(string(mode), func(t *testing.T) {
			v := New(filepath.Join(t.TempDir(), "vault.key"))
			if e := v.InitializeMode("tdfx7Km2Q", mode); e != nil {
				t.Fatal(e)
			}
			if mode == Convenience {
				if e := v.UnlockOS(); e != nil {
					t.Fatal("native OS unlock", e)
				}
			} else {
				if e := v.Unlock("wrong"); !errors.Is(e, ErrPassword) {
					t.Fatal("DPAPI alone unlocked", e)
				}
				if e := v.Unlock("tdfx7Km2Q"); e != nil {
					t.Fatal("native strict unlock", e)
				}
			}
			sealed, e := v.Encrypt([]byte("tdfx7Km2Q"))
			if e != nil {
				t.Fatal(e)
			}
			v.Lock()
			if e = v.Unlock("tdfx7Km2Q"); e != nil {
				t.Fatal(e)
			}
			plain, e := v.Decrypt(sealed)
			if e != nil || string(plain) != "tdfx7Km2Q" {
				t.Fatal("native roundtrip")
			}
		})
	}
}
