//go:build windows

// Windows user-scope DPAPI wraps key envelopes without displaying interactive UI.
// 注意事项：遵循 AGENTS.md > skills/ > 文件头注释。
package vault

import (
	"golang.org/x/sys/windows"
	"runtime"
	"unsafe"
)

type platformProtector struct{}

func (platformProtector) Available() bool { return true }
func dpapiBlob(b []byte) windows.DataBlob { return windows.DataBlob{Size: uint32(len(b)), Data: &b[0]} }
func dpapi(data []byte, protect bool) ([]byte, error) {
	if len(data) == 0 {
		return nil, ErrPassword
	}
	entropy := []byte("termdeck-vault-v2")
	in := dpapiBlob(data)
	extra := dpapiBlob(entropy)
	var out windows.DataBlob
	var e error
	if protect {
		e = windows.CryptProtectData(&in, nil, &extra, 0, nil, windows.CRYPTPROTECT_UI_FORBIDDEN, &out)
	} else {
		e = windows.CryptUnprotectData(&in, nil, &extra, 0, nil, windows.CRYPTPROTECT_UI_FORBIDDEN, &out)
	}
	runtime.KeepAlive(data)
	runtime.KeepAlive(entropy)
	if e != nil {
		return nil, e
	}
	defer windows.LocalFree(windows.Handle(unsafe.Pointer(out.Data)))
	result := append([]byte(nil), unsafe.Slice(out.Data, int(out.Size))...)
	wipe(unsafe.Slice(out.Data, int(out.Size)))
	return result, nil
}
func (platformProtector) Protect(b []byte) ([]byte, error)   { return dpapi(b, true) }
func (platformProtector) Unprotect(b []byte) ([]byte, error) { return dpapi(b, false) }
