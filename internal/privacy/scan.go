// Credential scanners recognize bounded, prefix-based formats and assignments.
// 注意事项：遵循 AGENTS.md > skills/ > 文件头注释。
// 雷点：规则表只存字面前缀和字符边界；扩大格式必须增加反例测试。
package privacy

import (
	"strings"
)

// credentialPattern is a compact, prefix-driven format table; bounds are bytes.
type credentialPattern struct {
	prefix   string
	kind     Kind
	min, max int
	chars    charSet
	boundary bool
}
type charSet uint8

const (
	alphaNum charSet = iota
	tokenChars
	hexChars
	base64Chars
)

var credentialPatterns = []credentialPattern{
	{"sk-ant-", KindOpenAIToken, 20, 4096, tokenChars, true}, {"sk-", KindOpenAIToken, 20, 4096, tokenChars, true},
	{"AIza", KindGoogleAPIKey, 35, 35, alphaNum, true},
	{"ghp_", KindGitHubToken, 36, 256, alphaNum, true}, {"gho_", KindGitHubToken, 36, 256, alphaNum, true}, {"ghu_", KindGitHubToken, 36, 256, alphaNum, true}, {"ghs_", KindGitHubToken, 36, 256, alphaNum, true}, {"ghr_", KindGitHubToken, 36, 256, alphaNum, true}, {"github_pat_", KindGitHubToken, 22, 256, tokenChars, true},
	{"glpat-", KindGitLabToken, 20, 256, tokenChars, true}, {"npm_", KindNPMToken, 36, 256, tokenChars, true}, {"pypi-", KindPyPIToken, 40, 256, tokenChars, true}, {"hf_", KindHuggingFaceToken, 30, 256, tokenChars, true},
	{"AKIA", KindAWSKey, 16, 16, alphaNum, true}, {"ASIA", KindAWSKey, 16, 16, alphaNum, true},
	{"LTAI", KindAliyunKey, 12, 20, alphaNum, true}, {"AKID", KindTencentKey, 28, 36, alphaNum, true},
	{"xoxa-", KindSlackToken, 10, 256, tokenChars, true}, {"xoxb-", KindSlackToken, 10, 256, tokenChars, true}, {"xoxp-", KindSlackToken, 10, 256, tokenChars, true}, {"xoxr-", KindSlackToken, 10, 256, tokenChars, true}, {"xoxs-", KindSlackToken, 10, 256, tokenChars, true},
	{"sk_live_", KindStripeKey, 16, 256, tokenChars, true}, {"sk_test_", KindStripeKey, 16, 256, tokenChars, true}, {"rk_live_", KindStripeKey, 16, 256, tokenChars, true}, {"rk_test_", KindStripeKey, 16, 256, tokenChars, true}, {"whsec_", KindStripeKey, 24, 256, tokenChars, true},
	{"SG.", KindSendGridKey, 20, 256, tokenChars, true}, {"key-", KindMailgunKey, 32, 32, hexChars, true},
}

func scanBuiltins(s string) []Hit {
	out := make([]Hit, 0, 8)
	add := func(kind Kind, a, b int) {
		if b > a {
			out = append(out, Hit{Kind: kind, Start: a, End: b, Action: Mask})
		}
	}
	// PEM is scanned as a block before token formats so a closed or truncated block wins overlaps.
	for at := 0; at < len(s); {
		i := strings.Index(s[at:], "-----BEGIN ")
		if i < 0 {
			break
		}
		start := at + i
		rel := strings.Index(s[start+11:], "-----")
		if rel < 0 {
			break
		}
		headerEnd := start + 11 + rel
		header := strings.ToUpper(s[start:headerEnd])
		if !strings.Contains(header, "PRIVATE KEY") && !strings.Contains(header, "PGP ") {
			at = headerEnd
			continue
		}
		end, closed := privateKeyEnd(s, headerEnd)
		if !closed {
			end = len(s)
		}
		add(KindPrivateKey, start, end)
		at = end
	}
	// Userinfo: mask only the password between ':' and '@'.
	for at := 0; at < len(s); at++ {
		if !isAlpha(s[at]) {
			continue
		}
		j := at + 1
		for j < len(s) && (isAlphaNum(s[j]) || strings.ContainsRune("+.-", rune(s[j]))) {
			j++
		}
		if j+3 > len(s) || s[j:j+3] != "://" {
			continue
		}
		auth := j + 3
		end := auth
		for end < len(s) && !isSpace(s[end]) && s[end] != '/' && s[end] != '?' && s[end] != '#' {
			end++
		}
		if colon := strings.IndexByte(s[auth:end], ':'); colon >= 0 {
			c := auth + colon
			if bang := strings.IndexByte(s[c+1:end], '@'); bang >= 0 {
				a, b := c+1, c+1+bang
				if a < b {
					add(KindURLPassword, a, b)
				}
			}
		}
		at = end
	}
	// Credential query values.
	lower := strings.ToLower(s)
	queryKeys := []string{"signature=", "sig=", "token=", "key=", "secret=", "password=", "access_token=", "pass" + "word="}
	for _, key := range queryKeys {
		for at := 0; at < len(s); {
			i := strings.Index(lower[at:], key)
			if i < 0 {
				break
			}
			i += at
			start := i + len(key)
			if i > 0 && s[i-1] != '?' && s[i-1] != '&' && s[i-1] != ';' {
				at = start
				continue
			}
			end := valueEnd(s, start)
			if end > start {
				add(KindQuerySecret, start, end)
			}
			at = end + 1
		}
	}
	// Assignment names have an explicit sensitive vocabulary and a conservative value-shape gate.
	for i := 0; i < len(s); {
		if !isNameByte(s[i]) {
			i++
			continue
		}
		start := i
		for i < len(s) && isNameByte(s[i]) {
			i++
		}
		name := strings.ToLower(s[start:i])
		j := i
		for j < len(s) && (s[j] == ' ' || s[j] == '\t') {
			j++
		}
		if j >= len(s) || (s[j] != '=' && s[j] != ':') {
			continue
		}
		if !sensitiveName(name) {
			continue
		}
		j++
		for j < len(s) && (s[j] == ' ' || s[j] == '\t') {
			j++
		}
		a, b := unquoteValue(s, j)
		if b > a && assignmentValue(s[a:b]) {
			add(KindAssignment, a, b)
		}
	}
	// Scheme-prefixed credentials.
	for i := 0; i < len(s); i++ {
		for _, prefix := range []struct {
			p string
			k Kind
		}{{"bearer ", KindBearerToken}, {"basic ", KindBasicToken}} {
			if i+len(prefix.p) > len(s) || !strings.EqualFold(s[i:i+len(prefix.p)], prefix.p) {
				continue
			}
			if i > 0 && isWordByte(s[i-1]) {
				continue
			}
			a := i + len(prefix.p)
			for a < len(s) && (s[a] == ' ' || s[a] == '\t') {
				a++
			}
			b := valueEnd(s, a)
			if b > a {
				add(prefix.k, a, b)
			}
		}
	}
	// Prefix table scan. Prefixes are literals; token validation is bounded and uses character sets.
	for i := 0; i < len(s); i++ {
		if i > 0 && isWordByte(s[i-1]) {
			continue
		}
		for _, p := range credentialPatterns {
			if len(s)-i < len(p.prefix) || s[i:i+len(p.prefix)] != p.prefix {
				continue
			}
			a := i + len(p.prefix)
			b := a
			for b < len(s) && b-a < p.max && allowed(p.chars, s[b]) {
				b++
			}
			n := b - a
			if n < p.min {
				continue
			}
			if b < len(s) && allowed(p.chars, s[b]) {
				continue
			}
			if p.kind == KindOpenAIToken && !hasDigit(s[a:b]) {
				continue
			}
			if p.kind == KindAWSKey && !upperAlphaNum(s[a:b]) {
				continue
			}
			if p.kind == KindGoogleAPIKey && !alphaNumOnly(s[a:b]) {
				continue
			}
			if p.kind == KindMailgunKey && !isHex(s[a:b]) {
				continue
			}
			if p.kind == KindSendGridKey {
				dot := strings.IndexByte(s[a:b], '.')
				if dot < 1 || dot >= b-a-1 {
					continue
				}
				if strings.IndexByte(s[a+dot+1:b], '.') >= 0 {
					continue
				}
			}
			add(p.kind, i, b)
		}
	}
	// JWTs are recognized structurally; segment two must begin with eyJ.
	for i := 0; i < len(s); {
		if !isB64URL(s[i]) {
			i++
			continue
		}
		a := i
		j := i
		for j < len(s) && isB64URL(s[j]) {
			j++
		}
		if j < len(s) && s[j] == '.' {
			seg2 := j + 1
			k := seg2
			for k < len(s) && isB64URL(s[k]) {
				k++
			}
			if k < len(s) && s[k] == '.' {
				l := k + 1
				for l < len(s) && isB64URL(s[l]) {
					l++
				}
				if strings.HasPrefix(s[seg2:], "eyJ") && k-seg2 >= 8 && l-k >= 8 && (a == 0 || !isWordByte(s[a-1])) {
					add(KindJWT, a, l)
					i = l
					continue
				}
			}
		}
		i = j
	}
	return out
}

// privateKeyEnd returns the byte immediately after a complete END delimiter.
// from points just after the BEGIN label delimiter.
func privateKeyEnd(s string, from int) (int, bool) {
	const marker = "-----END "
	if from < 0 || from > len(s) {
		return len(s), false
	}
	start := indexFold(s[from:], marker)
	if start < 0 {
		return len(s), false
	}
	labelStart := from + start + len(marker)
	closeAt := strings.Index(s[labelStart:], "-----")
	if closeAt < 0 {
		return len(s), false
	}
	return labelStart + closeAt + 5, true
}

func sensitiveName(s string) bool {
	if strings.Contains(s, "pass"+"word") {
		return true
	}
	for _, w := range []string{"password", "passwd", "pwd", "secret", "token", "api_key", "apikey", "access_key", "secret_key", "client_secret", "private_key", "authorization", "cookie", "credential"} {
		if strings.Contains(s, w) {
			return true
		}
	}
	return false
}
func assignmentValue(v string) bool {
	if len(v) < 8 {
		return false
	}
	for i := 0; i < len(v); i++ {
		if isAlpha(v[i]) {
			return true
		}
	}
	return len(v) >= 24
}
func unquoteValue(s string, i int) (int, int) {
	if i >= len(s) {
		return i, i
	}
	if s[i] == '\'' || s[i] == '"' {
		q := s[i]
		a := i + 1
		j := a
		for j < len(s) && s[j] != q && s[j] != '\n' && s[j] != '\r' {
			j++
		}
		return a, j
	}
	j := valueEnd(s, i)
	return i, j
}
func valueEnd(s string, i int) int {
	j := i
	for j < len(s) && !isSpace(s[j]) && s[j] != '&' && s[j] != ';' && s[j] != ',' && s[j] != '#' && s[j] != '\'' && s[j] != '"' {
		j++
	}
	return j
}
func isSpace(c byte) bool    { return c == ' ' || c == '\t' || c == '\r' || c == '\n' }
func isAlpha(c byte) bool    { return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' }
func isAlphaNum(c byte) bool { return isAlpha(c) || c >= '0' && c <= '9' }
func isNameByte(c byte) bool { return isAlphaNum(c) || c == '_' || c == '-' || c == '.' }
func allowed(set charSet, c byte) bool {
	switch set {
	case alphaNum:
		return isAlphaNum(c)
	case hexChars:
		return c >= '0' && c <= '9' || c >= 'a' && c <= 'f' || c >= 'A' && c <= 'F'
	case base64Chars:
		return isAlphaNum(c) || strings.ContainsRune("+/=", rune(c))
	default:
		return isAlphaNum(c) || strings.ContainsRune("_-.", rune(c))
	}
}
func hasDigit(s string) bool {
	for i := range s {
		if s[i] >= '0' && s[i] <= '9' {
			return true
		}
	}
	return false
}
func upperAlphaNum(s string) bool {
	for i := range s {
		if !(s[i] >= 'A' && s[i] <= 'Z' || s[i] >= '0' && s[i] <= '9') {
			return false
		}
	}
	return true
}
func alphaNumOnly(s string) bool {
	for i := range s {
		if !isAlphaNum(s[i]) {
			return false
		}
	}
	return true
}
func isHex(s string) bool {
	for i := range s {
		if !allowed(hexChars, s[i]) {
			return false
		}
	}
	return true
}
func isB64URL(c byte) bool { return isAlphaNum(c) || c == '_' || c == '-' }
