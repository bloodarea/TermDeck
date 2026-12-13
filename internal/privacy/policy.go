// Value-based allow policy helpers for privacy scanning.
// 注意事项：遵循 AGENTS.md > skills/ > 文件头注释。
// 雷点：Allow is never consulted for built-in credential-format hits.
package privacy

import "strings"

func (s *Scanner) isAllowed(value string) bool {
	if s == nil {
		return false
	}
	for _, pattern := range s.allow {
		if globFold(pattern, value) {
			return true
		}
	}
	return false
}

func globFold(pattern, value string) bool {
	pattern, value = strings.ToLower(pattern), strings.ToLower(value)
	parts := strings.Split(pattern, "*")
	if len(parts) == 1 {
		return pattern == value
	}
	if !strings.HasPrefix(value, parts[0]) {
		return false
	}
	value = value[len(parts[0]):]
	last := parts[len(parts)-1]
	if !strings.HasSuffix(value, last) {
		return false
	}
	value = value[:len(value)-len(last)]
	for _, part := range parts[1 : len(parts)-1] {
		i := strings.Index(value, part)
		if i < 0 {
			return false
		}
		value = value[i+len(part):]
	}
	return true
}
