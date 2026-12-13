// Cue scanners recognize explicit natural-language sensitive-value assignments.
// 注意事项：遵循 AGENTS.md > skills/ > 文件头注释。
// 雷点：长度按 rune、区间按 UTF-8 字节计；流式前沿必须保留不完整 cue 字节。
package privacy

import (
	"strings"
	"unicode"
	"unicode/utf8"
)

var cueLabels = [...]string{
	"我的手机号", "身份证号码", "身份证号", "手机号", "验证码",
	"密码", "密钥", "令牌", "口令", "卡号", "api key",
}

type cueResult struct {
	start, end int
	valid      bool
	pending    bool
}

// scanCues is deliberately independent of optional structured-PII detection:
// an explicit disclosure cue requests masking even for an all-numeric value.
func scanCues(text string) []Hit {
	if !hasCueMarker(text) {
		return nil
	}
	var hits []Hit
	for i := 0; i < len(text); i++ {
		if !cueMarkerByte(text[i]) {
			continue
		}
		for _, label := range cueLabels {
			result := parseCue(text, i, label)
			if result.valid {
				hits = append(hits, Hit{Kind: KindAssignment, Start: result.start, End: result.end, Action: Mask})
				// Skip the value as well as overlapping suffix labels.
				i = result.end - 1
				break
			}
		}
	}
	return hits
}

// unsettledCueStart returns the earliest cue that can still become or change a
// hit when bytes arrive, including a suffix ending inside a UTF-8 label/rune.
func unsettledCueStart(text string) int {
	if !hasCueMarker(text) {
		return -1
	}
	for i := 0; i < len(text); i++ {
		if !cueMarkerByte(text[i]) {
			continue
		}
		for _, label := range cueLabels {
			if parseCue(text, i, label).pending {
				return i
			}
		}
	}
	return -1
}

// The first-byte prefilter also admits incomplete multibyte cue prefixes.
func hasCueMarker(text string) bool {
	return strings.IndexFunc(text, func(r rune) bool {
		return r == 'a' || r == 'A' || r == '我' || r == '身' || r == '手' || r == '验' || r == '密' || r == '令' || r == '口' || r == '卡' || r == utf8.RuneError
	}) >= 0
}

func cueMarkerByte(b byte) bool {
	return b == 'a' || b == 'A' || b == 0xe4 || b == 0xe5 || b == 0xe6 || b == 0xe8 || b == 0xe9
}

func parseCue(text string, at int, label string) cueResult {
	var out cueResult
	if label == "api key" && at > 0 && isWordByte(text[at-1]) {
		return out
	}
	j, matched, partial := matchCueLabel(text, at, label)
	if !matched {
		out.pending = partial
		return out
	}
	j = skipCueSpace(text, j)
	if j == len(text) {
		out.pending = true
		return out
	}
	if !utf8.FullRuneInString(text[j:]) {
		// This may still finish a separator or horizontal Unicode whitespace.
		out.pending = true
		return out
	}
	separator := false
	for _, sep := range [...]string{"是", "为", "：", ":", "="} {
		end, full, prefix := matchCueLiteral(text, j, sep)
		if full {
			j, separator = end, true
			break
		}
		if prefix {
			out.pending = true
		}
	}
	if !separator {
		return out
	}
	j = skipCueSpace(text, j)
	// Natural prose may combine a copula with an assignment punctuation mark.
	if j < len(text) && (text[j] == ':' || text[j] == '=') {
		j = skipCueSpace(text, j+1)
	} else if strings.HasPrefix(text[j:], "：") {
		j = skipCueSpace(text, j+len("："))
	}
	if j == len(text) {
		out.pending = true
		return out
	}
	r, size := utf8.DecodeRuneInString(text[j:])
	if strings.ContainsRune("\"'`“‘「『", r) {
		j += size
	}
	out.start = j
	count := 0
	for j < len(text) {
		if !utf8.FullRuneInString(text[j:]) {
			out.pending = true
			return out
		}
		r, size = utf8.DecodeRuneInString(text[j:])
		if r == utf8.RuneError && size == 1 {
			return out
		}
		if cueValueEnd(r) {
			break
		}
		count++
		if count > 128 {
			return out
		}
		j += size
	}
	out.end = j
	out.valid = count >= 4
	out.pending = j == len(text)
	return out
}

func matchCueLabel(text string, at int, label string) (int, bool, bool) {
	if label != "api key" {
		return matchCueLiteral(text, at, label)
	}
	j, full, partial := matchCueLiteral(text, at, "api")
	if !full {
		return j, false, partial
	}
	if j == len(text) {
		return j, false, true
	}
	next := skipCueSpace(text, j)
	if next == j {
		if !utf8.FullRuneInString(text[j:]) {
			return j, false, true
		}
		return j, false, false
	}
	if next < len(text) && !utf8.FullRuneInString(text[next:]) {
		return next, false, true
	}
	return matchCueLiteral(text, next, "key")
}

// ASCII-only folding preserves byte offsets and incomplete UTF-8 sequences.
func matchCueLiteral(text string, at int, literal string) (int, bool, bool) {
	for k := 0; k < len(literal); k++ {
		if at+k == len(text) {
			return at + k, false, true
		}
		b := text[at+k]
		if b >= 'A' && b <= 'Z' {
			b += 'a' - 'A'
		}
		if b != literal[k] {
			return at + k, false, false
		}
	}
	return at + len(literal), true, false
}

func skipCueSpace(text string, at int) int {
	for at < len(text) {
		r, size := utf8.DecodeRuneInString(text[at:])
		if !unicode.IsSpace(r) || r == '\n' || r == '\r' {
			break
		}
		at += size
	}
	return at
}

func cueValueEnd(r rune) bool {
	return unicode.IsSpace(r) || unicode.IsPunct(r) || r >= '!' && r <= '/' || r >= ':' && r <= '@' || r >= '[' && r <= '`' || r >= '{' && r <= '~'
}
