// Vault v2 authenticates protection policy and supports portable 130-bit recovery codes.
// 注意事项：遵循 AGENTS.md > skills/ > 文件头注释。
// Strict keeps the KDF inside DPAPI; recovery keys and codes are never retained in memory.
package vault

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"golang.org/x/crypto/hkdf"
)

type Mode string

const (
	Convenience Mode = "convenience"
	Standard    Mode = "standard"
	Strict      Mode = "strict"
)

var ErrDPAPIUnsupported = errors.New("dpapi_unsupported: 当前平台不支持 Windows 用户作用域 DPAPI，仅允许 standard 模式")
var ErrThisMachine = errors.New("strict_requires_this_machine: 保险库已锁定：需本机解锁或使用恢复码")
var ErrMode = errors.New("vault: invalid mode or recovery operation")

type Protector interface {
	Available() bool
	Protect([]byte) ([]byte, error)
	Unprotect([]byte) ([]byte, error)
}
type KDF struct {
	Algo string `json:"algo"`
	M    int    `json:"m"`
	T    int    `json:"t"`
	P    int    `json:"p"`
	Salt []byte `json:"salt"`
}
type Slot struct {
	KDF     *KDF   `json:"kdf,omitempty"`
	Wrapped []byte `json:"wrapped"`
}
type keyFile struct {
	Version     int             `json:"version"`
	Mode        Mode            `json:"mode"`
	Generation  int             `json:"generation"`
	Slots       map[string]Slot `json:"slots,omitempty"`
	StrictOuter []byte          `json:"strictOuter"`
	Recovery    *Slot           `json:"recovery"`
	Salt        []byte          `json:"salt,omitempty"`
	Wrapped     []byte          `json:"wrapped,omitempty"`
}
type Status struct {
	Mode             Mode   `json:"mode"`
	SupportedModes   []Mode `json:"supportedModes"`
	DPAPIAvailable   bool   `json:"dpapiAvailable"`
	RecoveryEnabled  bool   `json:"recoveryEnabled"`
	Generation       int    `json:"generation"`
	Locked           bool   `json:"locked"`
	Reason           string `json:"reason,omitempty"`
	RecoveryUnlocked bool   `json:"recoveryUnlocked"`
}

func marshalKey(w keyFile) ([]byte, error) { return json.Marshal(w) }
func (v *FileVault) readKey() (keyFile, []byte, error) {
	raw, e := os.ReadFile(v.path)
	var w keyFile
	if e != nil {
		return w, nil, e
	}
	if len(raw) > 65536 || json.Unmarshal(raw, &w) != nil {
		return w, raw, ErrPassword
	}
	if w.Version == 1 && len(w.Salt) == 16 && len(w.Wrapped) == 60 {
		return w, raw, nil
	}
	if w.Version != 2 || w.Generation < 1 || !validMode(w.Mode) {
		return w, raw, ErrPassword
	}
	switch w.Mode {
	case Standard:
		if len(w.Slots) != 1 || w.Slots["password"].KDF == nil || len(w.StrictOuter) != 0 {
			return w, raw, ErrPassword
		}
	case Convenience:
		if len(w.Slots) != 2 || w.Slots["password"].KDF == nil || len(w.Slots["os"].Wrapped) == 0 || len(w.StrictOuter) != 0 {
			return w, raw, ErrPassword
		}
	case Strict:
		if len(w.Slots) != 0 || len(w.StrictOuter) == 0 {
			return w, raw, ErrPassword
		}
	}
	return w, raw, nil
}
func validMode(m Mode) bool { return m == Standard || m == Convenience || m == Strict }
func newKDF(algo string) (*KDF, error) {
	salt := make([]byte, 16)
	if _, e := rand.Read(salt); e != nil {
		return nil, e
	}
	return &KDF{algo, 65536, 3, 2, salt}, nil
}
func validKDF(k *KDF) bool {
	return k != nil && k.Algo == "argon2id" && k.M == 65536 && k.T == 3 && k.P == 2 && len(k.Salt) == 16
}
func aad(w keyFile, k *KDF) []byte {
	raw, _ := json.Marshal(k)
	sum := sha256.Sum256(raw)
	return []byte(fmt.Sprintf("termdeck-v2|%s|%d|%s", w.Mode, w.Generation, hex.EncodeToString(sum[:])))
}
func cryptAAD(key, data, aad []byte, encrypt bool) ([]byte, error) {
	b, e := aes.NewCipher(key)
	if e != nil {
		return nil, e
	}
	g, e := cipher.NewGCM(b)
	if e != nil {
		return nil, e
	}
	if encrypt {
		n := make([]byte, g.NonceSize())
		if _, e = rand.Read(n); e != nil {
			return nil, e
		}
		return g.Seal(n, n, data, aad), nil
	}
	if len(data) < g.NonceSize()+g.Overhead() {
		return nil, ErrPassword
	}
	return g.Open(nil, data[:g.NonceSize()], data[g.NonceSize():], aad)
}
func (v *FileVault) wrapV2(password string, mode Mode, generation int, key []byte) (keyFile, error) {
	w := keyFile{Version: 2, Mode: mode, Generation: generation}
	if !validMode(mode) {
		return w, ErrMode
	}
	if mode != Standard && !v.protector.Available() {
		return w, ErrDPAPIUnsupported
	}
	k, e := newKDF("argon2id")
	if e != nil {
		return w, e
	}
	kek := derive(password, k.Salt)
	defer wipe(kek)
	wrapped, e := cryptAAD(kek, key, aad(w, k), true)
	if e != nil {
		return w, e
	}
	slot := Slot{k, wrapped}
	if mode == Strict {
		inner, _ := json.Marshal(slot)
		defer wipe(inner)
		w.StrictOuter, e = v.protector.Protect(inner)
	} else {
		w.Slots = map[string]Slot{"password": slot}
		if mode == Convenience {
			inner, _ := json.Marshal(struct {
				Key []byte `json:"key"`
				AAD []byte `json:"aad"`
			}{key, aad(w, k)})
			defer wipe(inner)
			var outer []byte
			outer, e = v.protector.Protect(inner)
			w.Slots["os"] = Slot{Wrapped: outer}
		}
	}
	return w, e
}
func (v *FileVault) openPassword(w keyFile, password string) ([]byte, error) {
	if w.Version == 1 {
		kek := derive(password, w.Salt)
		defer wipe(kek)
		key, e := crypt(kek, w.Wrapped, false)
		if e != nil {
			return nil, ErrPassword
		}
		return key, nil
	}
	if w.Mode != Standard && !v.protector.Available() {
		if w.Mode == Strict {
			return nil, ErrThisMachine
		}
		return nil, ErrDPAPIUnsupported
	}
	slot := w.Slots["password"]
	if w.Mode == Strict {
		raw, e := v.protector.Unprotect(w.StrictOuter)
		if e != nil {
			return nil, ErrThisMachine
		}
		defer wipe(raw)
		if json.Unmarshal(raw, &slot) != nil {
			return nil, ErrPassword
		}
	}
	if !validKDF(slot.KDF) {
		return nil, ErrPassword
	}
	kek := derive(password, slot.KDF.Salt)
	defer wipe(kek)
	key, e := cryptAAD(kek, slot.Wrapped, aad(w, slot.KDF), false)
	if e != nil || len(key) != 32 {
		wipe(key)
		return nil, ErrPassword
	}
	return key, nil
}
func (v *FileVault) openOS(w keyFile) ([]byte, error) {
	if w.Mode != Convenience {
		return nil, ErrLocked
	}
	if !v.protector.Available() {
		return nil, ErrDPAPIUnsupported
	}
	raw, e := v.protector.Unprotect(w.Slots["os"].Wrapped)
	if e != nil {
		return nil, e
	}
	defer wipe(raw)
	var p struct {
		Key []byte `json:"key"`
		AAD []byte `json:"aad"`
	}
	if json.Unmarshal(raw, &p) != nil || len(p.Key) != 32 || !validKDF(w.Slots["password"].KDF) || subtle.ConstantTimeCompare(p.AAD, aad(w, w.Slots["password"].KDF)) != 1 {
		wipe(p.Key)
		return nil, ErrPassword
	}
	return p.Key, nil
}
func (v *FileVault) UnlockOS() error {
	v.mu.Lock()
	defer v.mu.Unlock()
	w, _, e := v.readKey()
	if e != nil {
		return e
	}
	key, e := v.openOS(w)
	if e != nil {
		return e
	}
	wipe(v.key)
	v.key = key
	v.recoveryUnlocked = false
	return nil
}
func (v *FileVault) Status() (Status, error) {
	v.mu.RLock()
	defer v.mu.RUnlock()
	w, _, e := v.readKey()
	if e != nil {
		return Status{}, e
	}
	mode := w.Mode
	if w.Version == 1 {
		mode = Standard
	}
	s := Status{mode, []Mode{Convenience, Standard, Strict}, v.protector.Available(), w.Recovery != nil, w.Generation, len(v.key) != 32, "", v.recoveryUnlocked}
	if !s.DPAPIAvailable {
		s.SupportedModes = []Mode{Standard}
	}
	if s.Locked && mode == Strict {
		s.Reason = "strict_requires_this_machine"
	} else if mode == Convenience && !s.DPAPIAvailable {
		s.Reason = "dpapi_unsupported"
	}
	return s, nil
}
func (v *FileVault) TakeMigrated() bool {
	v.mu.Lock()
	defer v.mu.Unlock()
	b := v.migrated
	v.migrated = false
	return b
}
func (v *FileVault) backupV1(raw []byte) error {
	path := v.path + ".v1.bak"
	f, e := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if os.IsExist(e) {
		old, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		if subtle.ConstantTimeCompare(old, raw) != 1 {
			return errors.New("vault: existing v1 backup differs")
		}
		return nil
	}
	if e != nil {
		return e
	}
	if _, e = f.Write(raw); e == nil {
		e = f.Sync()
	}
	ce := f.Close()
	if e != nil || ce != nil {
		_ = os.Remove(path)
		return errors.Join(e, ce)
	}
	return nil
}

const crockford = "0123456789ABCDEFGHJKMNPQRSTVWXYZ"

func recoveryKey(code string, k *KDF) ([]byte, error) {
	if k == nil || k.Algo != "hkdf-sha256" || len(k.Salt) != 16 {
		return nil, ErrPassword
	}
	code = strings.ToUpper(strings.ReplaceAll(strings.TrimSpace(code), "-", ""))
	if len(code) != 26 {
		return nil, ErrPassword
	}
	for _, r := range code {
		if !strings.ContainsRune(crockford, r) {
			return nil, ErrPassword
		}
	}
	key := make([]byte, 32)
	_, e := io.ReadFull(hkdf.New(sha256.New, []byte(code), k.Salt, []byte("termdeck-recovery")), key)
	return key, e
}
func makeRecovery(master []byte) (*Slot, string, error) {
	// Each of 26 independently uniform symbols contributes five bits: 130 bits total.
	random := make([]byte, 26)
	if _, e := rand.Read(random); e != nil {
		return nil, "", e
	}
	defer wipe(random)
	for i := range random {
		random[i] = crockford[random[i]&31]
	}
	code := string(random)
	k, e := newKDF("hkdf-sha256")
	if e != nil {
		return nil, "", e
	}
	k.M = 0
	k.T = 0
	k.P = 0
	key, e := recoveryKey(code, k)
	if e != nil {
		return nil, "", e
	}
	defer wipe(key)
	wrapped, e := cryptAAD(key, master, []byte("termdeck-recovery"), true)
	return &Slot{k, wrapped}, code, e
}
func (v *FileVault) UnlockRecovery(code string) error {
	v.mu.Lock()
	defer v.mu.Unlock()
	if len(v.key) == 32 {
		return ErrMode
	}
	w, _, e := v.readKey()
	if e != nil {
		return e
	}
	if w.Recovery == nil {
		return ErrPassword
	}
	kek, e := recoveryKey(code, w.Recovery.KDF)
	if e != nil {
		return e
	}
	defer wipe(kek)
	key, e := cryptAAD(kek, w.Recovery.Wrapped, []byte("termdeck-recovery"), false)
	if e != nil || len(key) != 32 {
		wipe(key)
		return ErrPassword
	}
	v.key = key
	v.recoveryUnlocked = true
	return nil
}
func (v *FileVault) ChangeMode(password string, mode Mode, recovery string, commit func() error) (string, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	if len(v.key) != 32 {
		return "", ErrLocked
	}
	if recovery != "keep" && recovery != "off" && recovery != "generate" {
		return "", ErrMode
	}
	old, original, e := v.readKey()
	if e != nil {
		return "", e
	}
	key, e := v.openPassword(old, password)
	if e != nil && v.recoveryUnlocked && old.Mode == Strict {
		// The HTTP boundary must verify the current account password. Recovery
		// alone supplies M, never an ability to decrypt the old strict envelope.
		key = append([]byte(nil), v.key...)
		e = nil
	}
	defer wipe(key)
	if e != nil {
		return "", e
	}
	if subtle.ConstantTimeCompare(key, v.key) != 1 {
		return "", ErrPassword
	}
	return v.repackageLocked(old, original, password, mode, recovery, commit)
}

// ChangeModeFromUnlocked 用内存里的主密钥把保险库改成目标模式，并用 newPassword 重新封装。
//
// 用途：便捷模式没有「用户已知的口令」（本机 DPAPI 自动解锁），要从便捷切到标准/严格时，
// 旧口令无从校验，改为让用户设置一个新口令。因此本方法只接受「当前是便捷模式且已解锁」，
// 其它模式一律返回 ErrPassword，避免绕过旧口令校验。
func (v *FileVault) ChangeModeFromUnlocked(newPassword string, mode Mode, recovery string, commit func() error) (string, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	if len(v.key) != 32 {
		return "", ErrLocked
	}
	if recovery != "keep" && recovery != "off" && recovery != "generate" {
		return "", ErrMode
	}
	old, original, e := v.readKey()
	if e != nil {
		return "", e
	}
	if old.Mode != Convenience {
		return "", ErrPassword
	}
	if !validMode(mode) || mode == Convenience {
		return "", ErrMode
	}
	return v.repackageLocked(old, original, newPassword, mode, recovery, commit)
}

// RepackageCurrentMode 保持当前模式与槽位不变，只重算恢复码并推进 generation。
//
// 用途：便捷模式下用户重新保存同一种模式（例如只勾「生成恢复码」）时，不该索要口令——
// 便捷模式的口令是首次启动随机生成、用户并不知道的；主密钥已在内存里，直接重写 key 文件即可。
func (v *FileVault) RepackageCurrentMode(recovery string, commit func() error) (string, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	if len(v.key) != 32 {
		return "", ErrLocked
	}
	if recovery != "keep" && recovery != "off" && recovery != "generate" {
		return "", ErrMode
	}
	old, original, e := v.readKey()
	if e != nil {
		return "", e
	}
	next := old
	next.Generation = old.Generation + 1
	code := ""
	switch recovery {
	case "off":
		next.Recovery = nil
	case "generate":
		next.Recovery, code, e = makeRecovery(v.key)
		if e != nil {
			return "", e
		}
	}
	if e = v.replaceWrapped(mustMarshal(next)); e != nil {
		return "", e
	}
	if e = commitOrRollback(v, original, commit); e != nil {
		return "", e
	}
	v.recoveryUnlocked = false
	return code, nil
}

// SetPassword 在便捷模式下把主密钥用新口令重新封装，让用户从此真的拥有一个可用口令。
//
// 调用前提：当前是便捷模式且已解锁；其它模式改口令走 RewrapWithCommit 与旧口令校验。
func (v *FileVault) SetPassword(newPassword string, commit func() error) error {
	v.mu.Lock()
	defer v.mu.Unlock()
	if len(v.key) != 32 {
		return ErrLocked
	}
	old, original, e := v.readKey()
	if e != nil {
		return e
	}
	if old.Mode != Convenience {
		return ErrMode
	}
	next, e := v.wrapV2(newPassword, old.Mode, old.Generation+1, v.key)
	if e != nil {
		return e
	}
	next.Recovery = old.Recovery
	if e = v.replaceWrapped(mustMarshal(next)); e != nil {
		return e
	}
	if e = commitOrRollback(v, original, commit); e != nil {
		return e
	}
	v.recoveryUnlocked = false
	return nil
}

// mustMarshal 把 keyFile 序列化；失败只可能是内存分配问题，沿用 panic 以简化调用方。
func mustMarshal(w keyFile) []byte {
	raw, e := marshalKey(w)
	if e != nil {
		panic(e)
	}
	return raw
}

// commitOrRollback 提交审计；失败时把 key 文件回滚成 original，保证文件与数据库一致。
func commitOrRollback(v *FileVault, original []byte, commit func() error) error {
	if commit == nil {
		return nil
	}
	if e := commit(); e != nil {
		if rollback := v.replaceWrapped(original); rollback != nil {
			return errors.Join(e, rollback)
		}
		return e
	}
	return nil
}

// repackageLocked 用 wrapPassword 重新封装当前主密钥并按 commit 提交；调用方必须已持有 v.mu。
func (v *FileVault) repackageLocked(old keyFile, original []byte, wrapPassword string, mode Mode, recovery string, commit func() error) (string, error) {
	next, e := v.wrapV2(wrapPassword, mode, old.Generation+1, v.key)
	if e != nil {
		return "", e
	}
	code := ""
	if recovery == "keep" {
		next.Recovery = old.Recovery
	}
	if recovery == "generate" {
		next.Recovery, code, e = makeRecovery(v.key)
		if e != nil {
			return "", e
		}
	}
	raw, e := marshalKey(next)
	if e != nil {
		return "", e
	}
	if e = v.replaceWrapped(raw); e != nil {
		return "", e
	}
	if commit != nil {
		if e = commit(); e != nil {
			if rollback := v.replaceWrapped(original); rollback != nil {
				return "", errors.Join(e, rollback)
			}
			return "", e
		}
	}
	v.recoveryUnlocked = false
	return code, nil
}
