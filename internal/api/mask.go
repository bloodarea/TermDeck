// 命令脱敏：审计只保留命令结构，凭据值统一替换为 ***。
// 注意事项：遵循 AGENTS.md > skills/ > 文件头注释。
// 雷点：
//  1. 脱敏必须由服务端完成（唯一权威），前端自觉不能当作安全边界。
//  2. 只替换「值」，保留命令名、参数名、认证 scheme 与引号，审计才看得出「做了哪类事」。
//  3. 方向一律 fail-closed：宁可多打码，也不允许凭据原文落库；新增凭据形态都加在这里。
package api

import (
	"regexp"
	"strings"
	"unicode/utf8"

	"termdeck/internal/privacy"
)

// MaxAuditCommandBytes 是单条审计命令的字节上限；超出部分丢弃并通过 truncated 标记。
const MaxAuditCommandBytes = 4096

var (
	// 私钥块：BEGIN/END 成对时整块替换；只有 BEGIN（被截断）时替换到结尾。
	privateKeyBlockRe = regexp.MustCompile(`(?is)-----BEGIN [A-Z0-9 ]*PRIVATE KEY(?: BLOCK)?-----.*?(?:-----END [A-Z0-9 ]*PRIVATE KEY(?: BLOCK)?-----|$)`)
	// URL userinfo（协议://用户:密码@主机）：只替换密码部分。
	urlUserInfoRe = regexp.MustCompile(`([A-Za-z][A-Za-z0-9+.\-]*://)([^\s/:@]+):([^\s/@]*)@`)
	// 敏感 header 前缀（含冒号与空白）；值由 headerValueEnd 按引号上下文切出。
	headerNameRe = regexp.MustCompile(`(?i)\b((?:proxy-?)?authorization|[A-Za-z0-9_.-]*(?:api[-_]?key|token|secret|cookie)[A-Za-z0-9_.-]*)(\s*[:=]\s*)`)
	// 显式凭据参数：--password=xxx / --token xxx / --api-key xxx 等。
	flagSecretRe = regexp.MustCompile(`(?i)(--(?:password|passwd|pass|passphrase|token|api[-_]?key|apikey|secret|auth[-_]?token|access[-_]?token|refresh[-_]?token|client[-_]?secret|private[-_]?key)(?:=|\s+))("[^"]*"|'[^']*'|[^\s"']+)`)
	// 环境变量赋值：NAME=value；NAME 是否凭据名由 isSecretEnvName 判断。
	envAssignRe = regexp.MustCompile(`(?i)(\b[A-Za-z_][A-Za-z0-9_]*\s*=\s*)("[^"]*"|'[^']*'|[^\s"']+)`)
	// key/token/secret 参数后跟长 base64/hex 串。
	longSecretRe = regexp.MustCompile(`(?i)(\b[A-Za-z0-9_.-]*(?:key|token|secret|password)[A-Za-z0-9_.-]*\s*[:=]\s*|\b[A-Za-z0-9_.-]*(?:key|token|secret|password)[A-Za-z0-9_.-]*\s+)("[^"]*"|'[^']*'|[^\s"']+)`)
	// mysql 家族 -p<值> 与 -p <值>。
	mysqlAttachedRe = regexp.MustCompile(`(^|\s)-p([^\s]+)`)
	mysqlSeparateRe = regexp.MustCompile(`(^|\s)-p\s+([^\s]+)`)
	// curl basic-auth and cookie flags. User passwords retain the username and colon.
	userFlagRe   = regexp.MustCompile(`(?i)(^|\s)(-u|--user)(=|\s+)("[^"]*"|'[^']*'|[^\s"']+)`)
	cookieFlagRe = regexp.MustCompile(`(?i)(^|\s)(-b|--cookie)(=|\s+)("[^"]*"|'[^']*'|[^\s"']+)`)
)

// mysqlPasswordFamily 是 -p 表示口令（而不是端口）的命令名集合。
var mysqlPasswordFamily = map[string]bool{
	"mysql": true, "mysqldump": true, "mysqladmin": true, "mysqlcheck": true,
	"mariadb": true, "mariadb-dump": true, "mariadb-admin": true, "sshpass": true,
}

// authSchemes 是 Authorization 头里需要保留的认证 scheme。
var authSchemes = map[string]bool{
	"bearer": true, "basic": true, "digest": true, "negotiate": true, "token": true,
	"apikey": true, "ntlm": true,
}

// MaskCommand 返回可安全写入审计的单行命令：去掉控制字符、凭据值打码、超长截断。
func MaskCommand(raw string) string {
	out, _ := MaskCommandLine(raw)
	return out
}

// MaskCommandLine 与 MaskCommand 相同，但额外返回是否因超长而截断。
func MaskCommandLine(raw string) (string, bool) {
	masked := maskValues(stripControlChars(raw))
	if len(masked) <= MaxAuditCommandBytes {
		return masked, false
	}
	cut := masked[:MaxAuditCommandBytes]
	for len(cut) > 0 && !utf8.ValidString(cut) {
		cut = cut[:len(cut)-1]
	}
	return cut, true
}

// stripControlChars 把换行/制表等控制字符折叠成单个空格并去掉首尾空白。
func stripControlChars(raw string) string {
	var b strings.Builder
	b.Grow(len(raw))
	pendingSpace := false
	lastSpace := false
	for _, r := range raw {
		if r == '\t' || r == '\r' || r == '\n' || r < 0x20 || r == 0x7f || (r >= 0x80 && r <= 0x9f) {
			if b.Len() > 0 {
				pendingSpace = true
			}
			continue
		}
		if pendingSpace {
			if r != ' ' && !lastSpace {
				b.WriteByte(' ')
				lastSpace = true
			}
			pendingSpace = false
		}
		b.WriteRune(r)
		lastSpace = r == ' '
	}
	return strings.TrimSpace(b.String())
}

func maskValues(s string) string {
	s = privateKeyBlockRe.ReplaceAllString(s, "<private key blocked>")
	s = urlUserInfoRe.ReplaceAllString(s, "$1$2:***@")
	s = maskHeaderValues(s)
	if hasCurlFamily(s) {
		s = userFlagRe.ReplaceAllStringFunc(s, func(match string) string {
			g := userFlagRe.FindStringSubmatch(match)
			value := unquoteFlagValue(g[4])
			if colon := strings.IndexByte(value, ':'); colon >= 0 {
				value = value[:colon+1] + "***"
			} else {
				value = "***"
			}
			return g[1] + g[2] + g[3] + wrapLike(g[4], value)
		})
		s = cookieFlagRe.ReplaceAllStringFunc(s, func(match string) string {
			g := cookieFlagRe.FindStringSubmatch(match)
			value := unquoteFlagValue(g[4])
			if !strings.Contains(value, "=") {
				return match // curl also accepts a cookie file path.
			}
			return g[1] + g[2] + g[3] + wrapLike(g[4], maskCookiePairs(value))
		})
	}
	s = flagSecretRe.ReplaceAllStringFunc(s, func(match string) string {
		g := flagSecretRe.FindStringSubmatch(match)
		return g[1] + maskValue(g[2])
	})
	s = maskMySQLPassword(s)
	s = envAssignRe.ReplaceAllStringFunc(s, func(match string) string {
		g := envAssignRe.FindStringSubmatch(match)
		if !isSecretEnvName(g[1]) {
			return match
		}
		return g[1] + maskValue(g[2])
	})
	s = longSecretRe.ReplaceAllStringFunc(s, func(match string) string {
		g := longSecretRe.FindStringSubmatch(match)
		if !looksLikeOpaqueSecret(g[2]) {
			return match
		}
		return g[1] + maskValue(g[2])
	})
	return maskCredentialFormats(s)
}

func maskCredentialFormats(s string) (out string) {
	out = s
	defer func() {
		if recover() != nil {
			out = s
		}
	}()
	masked, _ := privacy.Default().Mask(s)
	return masked
}

func unquoteFlagValue(value string) string {
	if len(value) >= 2 && ((value[0] == '"' && value[len(value)-1] == '"') || (value[0] == '\'' && value[len(value)-1] == '\'')) {
		return value[1 : len(value)-1]
	}
	return value
}

func wrapLike(original, value string) string {
	if len(original) >= 2 && original[0] == original[len(original)-1] && (original[0] == '"' || original[0] == '\'') {
		return string(original[0]) + value + string(original[0])
	}
	return value
}

func maskCookiePairs(value string) string {
	parts := strings.Split(value, ";")
	for i, part := range parts {
		if eq := strings.IndexByte(part, '='); eq >= 0 {
			parts[i] = part[:eq+1] + "***"
		}
	}
	return strings.Join(parts, ";")
}

func hasCurlFamily(s string) bool {
	for _, field := range strings.Fields(s) {
		field = strings.Trim(field, `"'`)
		if i := strings.LastIndexAny(field, `/\`); i >= 0 {
			field = field[i+1:]
		}
		if strings.EqualFold(strings.TrimRight(field, ";,"), "curl") {
			return true
		}
	}
	return false
}

// maskValue 保留原引号风格，只把内容换成 ***。
func maskValue(value string) string {
	if len(value) >= 2 {
		if value[0] == '"' && value[len(value)-1] == '"' {
			return `"***"`
		}
		if value[0] == '\'' && value[len(value)-1] == '\'' {
			return "'***'"
		}
	}
	return "***"
}

// isSecretEnvName 判断环境变量名是否属于凭据：TOKEN/SECRET/PASSWORD 或 *_TOKEN/_SECRET/_KEY/_PASSWORD。
func isSecretEnvName(prefix string) bool {
	name := strings.ToUpper(strings.TrimSpace(prefix))
	if i := strings.IndexByte(name, '='); i >= 0 {
		name = strings.TrimSpace(name[:i])
	}
	name = strings.TrimLeft(name, "-")
	switch name {
	case "TOKEN", "SECRET", "PASSWORD", "PASSWD":
		return true
	}
	for _, suffix := range []string{"_TOKEN", "_SECRET", "_KEY", "_PASSWORD", "_PASSWD"} {
		if strings.HasSuffix(name, suffix) {
			return true
		}
	}
	return false
}

// maskHeaderValues 处理 Authorization/Cookie/X-Api-Key 等 header：按引号上下文切出值再打码。
func maskHeaderValues(s string) string {
	matches := headerNameRe.FindAllStringSubmatchIndex(s, -1)
	if len(matches) == 0 {
		return s
	}
	var b strings.Builder
	b.Grow(len(s))
	last := 0
	for _, m := range matches {
		nameStart, nameEnd := m[2], m[3]
		valueStart := m[5]
		if nameStart < last || valueStart > len(s) {
			continue
		}
		name := strings.ToLower(s[nameStart:nameEnd])
		quote, inQuote := quoteStateAt(s, nameStart)
		// An open quote without a matching close is not reliable header context.
		if inQuote && strings.IndexByte(s[valueStart:], quote) < 0 {
			inQuote = false
		}
		valueEnd := headerValueEnd(s, valueStart, inQuote, quote)
		value := s[valueStart:valueEnd]
		masked := maskValue(value)
		if isAuthorizationHeader(name) {
			var extra int
			masked, extra = maskAuthorizationValue(s, valueEnd, value, inQuote)
			valueEnd = extra
		}
		b.WriteString(s[last:valueStart])
		b.WriteString(masked)
		last = valueEnd
	}
	b.WriteString(s[last:])
	return b.String()
}

func isAuthorizationHeader(name string) bool {
	return strings.HasSuffix(name, "authorization")
}

// maskAuthorizationValue 保留认证 scheme，只替换凭据值。
func maskAuthorizationValue(s string, end int, value string, inQuote bool) (string, int) {
	raw := value
	quote := byte(0)
	if len(raw) >= 2 && (raw[0] == '\'' || raw[0] == '"') && raw[len(raw)-1] == raw[0] {
		quote = raw[0]
		raw = raw[1 : len(raw)-1]
	} else if len(raw) > 0 && (raw[0] == '\'' || raw[0] == '"') {
		// An unclosed value quote must not hide the scheme and leave the next
		// credential word unmasked. Discard only that uncertain opening quote.
		raw = raw[1:]
	}
	wrap := func(v string) string {
		if quote != 0 {
			return string(quote) + v + string(quote)
		}
		return v
	}
	if scheme, rest, ok := splitScheme(raw); ok {
		if rest == "" {
			return wrap(scheme), end
		}
		return wrap(scheme + " ***"), end
	}
	// 未加引号时 header 值只到空白为止：scheme 后面的凭据是下一个 shell 词。
	if quote == 0 && !inQuote && authSchemes[strings.ToLower(strings.TrimSpace(raw))] {
		next := end
		for next < len(s) && (s[next] == ' ' || s[next] == '\t') {
			next++
		}
		tokenEnd := shellWordEnd(s, next)
		if tokenEnd > next {
			return strings.TrimSpace(raw) + " " + maskValue(s[next:tokenEnd]), tokenEnd
		}
		return wrap(raw), end
	}
	return wrap("***"), end
}

// splitScheme 把 "Bearer abc" 拆成 scheme 与剩余值。
func splitScheme(value string) (string, string, bool) {
	trimmed := strings.TrimSpace(value)
	i := strings.IndexAny(trimmed, " \t")
	if i < 0 {
		return "", "", false
	}
	scheme := trimmed[:i]
	if !authSchemes[strings.ToLower(scheme)] {
		return "", "", false
	}
	rest := strings.TrimSpace(trimmed[i+1:])
	if rest == "" {
		return scheme, "", true
	}
	return scheme, rest, true
}

// headerValueEnd 按引号上下文确定 header 值的结束位置。
func headerValueEnd(s string, start int, inQuote bool, quote byte) int {
	if start >= len(s) {
		return start
	}
	if q := s[start]; q == '\'' || q == '"' {
		if i := strings.IndexByte(s[start+1:], q); i >= 0 {
			return start + 1 + i + 1
		}
		return shellWordEnd(s, start)
	}
	if inQuote {
		if i := strings.IndexByte(s[start:], quote); i >= 0 {
			return start + i
		}
		// A stray quote earlier in a command (for example in "don't") can make
		// shell quote state unknowable. Fail closed for this word, not the rest
		// of the command, so later command structure remains auditable.
		return shellWordEnd(s, start)
	}
	return shellWordEnd(s, start)
}

func shellWordEnd(s string, start int) int {
	for i := start; i < len(s); i++ {
		switch s[i] {
		case ' ', '\t', '\r', '\n', ';', '|', '&', '<', '>':
			return i
		}
	}
	return len(s)
}

// quoteStateAt 判断 idx 之前是否处于未闭合的单/双引号里。
func quoteStateAt(s string, idx int) (byte, bool) {
	var single, double bool
	var reliable bool
	for i := 0; i < idx && i < len(s); i++ {
		switch s[i] {
		case '\\':
			i++
		case '\'':
			if !double {
				if !single {
					reliable = i == 0 || strings.ContainsRune(" \t;|&<>=", rune(s[i-1]))
				}
				single = !single
			}
		case '"':
			if !single {
				if !double {
					reliable = i == 0 || strings.ContainsRune(" \t;|&<>=", rune(s[i-1]))
				}
				double = !double
			}
		}
	}
	if single && reliable {
		return '\'', true
	}
	if double && reliable {
		return '"', true
	}
	return 0, false
}

// maskMySQLPassword 只对 mysql 家族处理 -p：ssh -p <port> 之类的端口参数必须原样保留。
func maskMySQLPassword(s string) string {
	if !hasMySQLFamily(s) {
		return s
	}
	s = mysqlAttachedRe.ReplaceAllString(s, "$1-p***")
	return mysqlSeparateRe.ReplaceAllStringFunc(s, func(match string) string {
		g := mysqlSeparateRe.FindStringSubmatch(match)
		value := g[2]
		if strings.HasPrefix(value, "-") && len(value) > 1 {
			// 单独的 -p 表示交互式输入口令，值是下一个参数。
			return match
		}
		return g[1] + "-p ***"
	})
}

// hasMySQLFamily 在命令里寻找 mysql/mysqldump/sshpass 家族的可执行名。
func hasMySQLFamily(s string) bool {
	for _, field := range strings.Fields(s) {
		field = strings.Trim(field, `"'`)
		if i := strings.LastIndexAny(field, `/\`); i >= 0 {
			field = field[i+1:]
		}
		field = strings.TrimRight(field, ";,")
		if mysqlPasswordFamily[strings.ToLower(field)] {
			return true
		}
	}
	return false
}

// looksLikeOpaqueSecret 判断参数值是否像长 base64/hex 串（>=32 字符、含数字、不含路径前缀）。
func looksLikeOpaqueSecret(value string) bool {
	value = strings.Trim(value, `"'`)
	if len(value) < 32 {
		return false
	}
	if strings.HasPrefix(value, "/") || strings.HasPrefix(value, "~") || strings.HasPrefix(value, "./") || strings.HasPrefix(value, `.\`) {
		return false
	}
	hasDigit := false
	for _, r := range value {
		switch {
		case r >= '0' && r <= '9':
			hasDigit = true
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r == '+', r == '/', r == '=', r == '_', r == '-', r == '.':
		default:
			return false
		}
	}
	return hasDigit
}
