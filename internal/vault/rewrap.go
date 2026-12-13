// Password rewrapping preserves the master key and compensates failed database commits.
// 注意事项：遵循 AGENTS.md > skills/ > 文件头注释。
// Never replace an encrypted key file with plaintext, including during rollback.
package vault

import (
	"crypto/subtle"
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

// replaceWrapped writes in the same directory so rename is an atomic replacement.
func (v *FileVault) replaceWrapped(raw []byte) error {
	f, err := os.CreateTemp(filepath.Dir(v.path), ".vault-rewrap-*")
	if err != nil {
		return err
	}
	name := f.Name()
	defer os.Remove(name)
	if err = f.Chmod(0600); err == nil {
		_, err = f.Write(raw)
	}
	if err == nil {
		err = f.Sync()
	}
	closeErr := f.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	if v.beforeRename != nil {
		if err = v.beforeRename(); err != nil {
			return err
		}
	}
	return os.Rename(name, v.path)
}

func (v *FileVault) rewrapLocked(newPassword string) error {
	if len(v.key) != 32 {
		return ErrLocked
	}
	old, _, err := v.readKey()
	if err != nil {
		return err
	}
	mode := old.Mode
	if old.Version == 1 {
		mode = Standard
	}
	next, err := v.wrapV2(newPassword, mode, old.Generation+1, v.key)
	if err != nil {
		return err
	}
	// The recovery secret is not retained; password changes revoke the old slot.
	raw, err := marshalKey(next)
	if err != nil {
		return err
	}
	return v.replaceWrapped(raw)
}

// Rewrap changes only the key-encryption password, never the master key.
func (v *FileVault) Rewrap(newPassword string) error {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.rewrapLocked(newPassword)
}

// RewrapWithCommit verifies the old wrapping password and rolls the key file back
// if the caller's atomic database update fails. Both files remain encrypted.
func (v *FileVault) RewrapWithCommit(oldPassword, newPassword string, commit func() error) error {
	v.mu.Lock()
	defer v.mu.Unlock()
	if len(v.key) != 32 {
		return ErrLocked
	}
	original, err := os.ReadFile(v.path)
	if err != nil {
		return err
	}
	old, _, err := v.readKey()
	if err != nil {
		return err
	}
	key, err := v.openPassword(old, oldPassword)
	defer wipe(key)
	if err != nil || len(key) != 32 || subtle.ConstantTimeCompare(key, v.key) != 1 {
		return ErrPassword
	}
	if err = v.rewrapLocked(newPassword); err != nil {
		return err
	}
	if err = commit(); err != nil {
		if rollbackErr := v.replaceWrapped(original); rollbackErr != nil {
			return fmt.Errorf("vault: rollback failed: %w", errors.Join(err, rollbackErr))
		}
		return err
	}
	return nil
}
