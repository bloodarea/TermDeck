// Package vault wraps a random master key with a password-derived KEK.
// 注意事项：遵循 AGENTS.md > skills/ > 文件头注释。
// Only startup initialization may create a key file; failed unlock never replaces it.
package vault

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"errors"
	"os"
	"path/filepath"
	"sync"

	"golang.org/x/crypto/argon2"
)

var ErrLocked = errors.New("vault: locked")
var ErrPassword = errors.New("vault: incorrect password or damaged key")

type Vault interface {
	Unlock(string) error
	Lock()
	IsUnlocked() bool
	Encrypt([]byte) ([]byte, error)
	Decrypt([]byte) ([]byte, error)
}
type FileVault struct {
	mu   sync.RWMutex
	path string
	key  []byte
	// beforeRename is a package-private failure seam for atomic-write tests.
	beforeRename     func() error
	protector        Protector
	migrated         bool
	recoveryUnlocked bool
}
type wrappedKey struct {
	Version int    `json:"version"`
	Salt    []byte `json:"salt"`
	Wrapped []byte `json:"wrapped"`
}

func New(path string) *FileVault { return &FileVault{path: path, protector: platformProtector{}} }

// NewWithProtector injects a bounded OS-protection adapter for platform tests.
func NewWithProtector(path string, p Protector) *FileVault {
	return &FileVault{path: path, protector: p}
}
func crypt(key, data []byte, encrypt bool) ([]byte, error) {
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	g, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	if encrypt {
		nonce := make([]byte, g.NonceSize())
		if _, err = rand.Read(nonce); err != nil {
			return nil, err
		}
		return g.Seal(nonce, nonce, data, nil), nil
	}
	if len(data) < g.NonceSize()+g.Overhead() {
		return nil, ErrPassword
	}
	return g.Open(nil, data[:g.NonceSize()], data[g.NonceSize():], nil)
}
func derive(password string, salt []byte) []byte {
	return argon2.IDKey([]byte(password), salt, 3, 65536, 2, 32)
}
func wipe(b []byte) {
	for i := range b {
		b[i] = 0
	}
}

// Initialize creates a password-wrapped key once, and leaves the vault locked.
func (v *FileVault) Initialize(password string) error {
	mode := Standard
	if v.protector.Available() {
		mode = Convenience
	}
	return v.InitializeMode(password, mode)
}
func (v *FileVault) InitializeMode(password string, mode Mode) error {
	v.mu.Lock()
	defer v.mu.Unlock()
	if _, err := os.Stat(v.path); err == nil {
		return errors.New("vault: key already exists")
	} else if !os.IsNotExist(err) {
		return err
	}
	key := make([]byte, 32)
	defer wipe(key)
	if _, err := rand.Read(key); err != nil {
		return err
	}
	w, err := v.wrapV2(password, mode, 1, key)
	if err != nil {
		return err
	}
	raw, err := marshalKey(w)
	if err != nil {
		return err
	}
	if err = os.MkdirAll(filepath.Dir(v.path), 0700); err != nil {
		return err
	}
	f, err := os.OpenFile(v.path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	if _, err = f.Write(raw); err == nil {
		err = f.Sync()
	}
	closeErr := f.Close()
	if err != nil || closeErr != nil {
		_ = os.Remove(v.path)
		return errors.Join(err, closeErr)
	}
	return nil
}
func (v *FileVault) Unlock(password string) error {
	v.mu.Lock()
	defer v.mu.Unlock()
	w, raw, err := v.readKey()
	if err != nil {
		return err
	}
	var key []byte
	if w.Version == 2 && w.Mode == Convenience && v.protector.Available() {
		key, _ = v.openOS(w)
	}
	if len(key) != 32 {
		key, err = v.openPassword(w, password)
	}
	if err != nil || len(key) != 32 {
		wipe(key)
		if err != nil {
			return err
		}
		return ErrPassword
	}
	if w.Version == 1 {
		next, e := v.wrapV2(password, Standard, 1, key)
		if e == nil {
			e = v.backupV1(raw)
		}
		if e == nil {
			var encoded []byte
			encoded, e = marshalKey(next)
			if e == nil {
				e = v.replaceWrapped(encoded)
			}
		}
		if e != nil {
			wipe(key)
			return e
		}
		v.migrated = true
	}
	wipe(v.key)
	v.key = key
	v.recoveryUnlocked = false
	return nil
}
func (v *FileVault) Lock() {
	v.mu.Lock()
	defer v.mu.Unlock()
	wipe(v.key)
	v.key = nil
	v.recoveryUnlocked = false
}
func (v *FileVault) IsUnlocked() bool { v.mu.RLock(); defer v.mu.RUnlock(); return len(v.key) == 32 }
func (v *FileVault) Encrypt(plain []byte) ([]byte, error) {
	v.mu.RLock()
	defer v.mu.RUnlock()
	if len(v.key) != 32 {
		return nil, ErrLocked
	}
	return crypt(v.key, plain, true)
}
func (v *FileVault) Decrypt(data []byte) ([]byte, error) {
	v.mu.RLock()
	defer v.mu.RUnlock()
	if len(v.key) != 32 {
		return nil, ErrLocked
	}
	return crypt(v.key, data, false)
}

type Sealed struct{}

func (Sealed) Unlock(string) error            { return ErrLocked }
func (Sealed) Lock()                          {}
func (Sealed) IsUnlocked() bool               { return false }
func (Sealed) Encrypt([]byte) ([]byte, error) { return nil, ErrLocked }
func (Sealed) Decrypt([]byte) ([]byte, error) { return nil, ErrLocked }
