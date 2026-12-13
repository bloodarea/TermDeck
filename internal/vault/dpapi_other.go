//go:build !windows

// Non-Windows hosts refuse DPAPI-dependent vault policies without silent fallback.
// 注意事项：遵循 AGENTS.md > skills/ > 文件头注释。
package vault

type platformProtector struct{}

func (platformProtector) Available() bool                  { return false }
func (platformProtector) Protect([]byte) ([]byte, error)   { return nil, ErrDPAPIUnsupported }
func (platformProtector) Unprotect([]byte) ([]byte, error) { return nil, ErrDPAPIUnsupported }
