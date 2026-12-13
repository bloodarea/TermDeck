// Custom rule matching for the privacy scanner.
// 注意事项：遵循 AGENTS.md > skills/ > 文件头注释。
// 雷点：RE2 limits backtracking; custom values are bounded before masking.
package privacy

import (
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
)

type compiledRule struct {
	rule    Rule
	re      *regexp.Regexp
	word    string
	partial []rune
	failure []int
}

func asciiLower(s string) string {
	b := []byte(s)
	for i, c := range b {
		if c >= 'A' && c <= 'Z' {
			b[i] = c + ('a' - 'A')
		}
	}
	return string(b)
}

func compileRuleRegex(r Rule) (*regexp.Regexp, error) {
	p := r.Pattern
	if r.CaseInsensitive {
		p = "(?i:" + p + ")"
	}
	return regexp.Compile(p)
}

func newCompiledRule(r Rule, re *regexp.Regexp) compiledRule {
	w := r.Pattern
	if r.CaseInsensitive {
		w = asciiLower(w)
	}
	partial := []rune(r.Pattern)
	if r.CaseInsensitive {
		for i := range partial {
			partial[i] = foldRune(partial[i])
		}
	}
	failure := make([]int, len(partial))
	for i, j := 1, 0; i < len(partial); i++ {
		for j > 0 && partial[i] != partial[j] {
			j = failure[j-1]
		}
		if partial[i] == partial[j] {
			j++
		}
		failure[i] = j
	}
	if r.Type == "word" {
		literal := r
		literal.Pattern = regexp.QuoteMeta(r.Pattern)
		re, _ = compileRuleRegex(literal)
	}
	return compiledRule{rule: r, re: re, word: w, partial: partial, failure: failure}
}

func (s *Scanner) scanCustom(text string) []Hit {
	if s == nil || len(s.custom) == 0 || len(text) == 0 {
		return nil
	}
	out := make([]Hit, 0)
	for _, c := range s.custom {
		r := c.rule
		if !r.Enabled {
			continue
		}
		kind := Kind(r.Kind)
		if kind == "" {
			kind = KindCustom
		}
		add := func(a, b int) {
			if b <= a {
				return
			}
			if alreadyMasked(text, a, b) {
				return
			}
			action := r.Action
			if action == Allow && r.Type != "word" {
				action = Mask
			}
			if r.Type == "word" && action == Mask && s.isAllowed(text[a:b]) {
				action = Allow
			}
			// Long matches remain fail-closed; divide the retained ranges rather
			// than skipping a match that exceeds the per-range bound.
			for b-a > 4096 {
				out = append(out, Hit{Kind: kind, Start: a, End: a + 4096, Action: action})
				a += 4096
			}
			out = append(out, Hit{Kind: kind, Start: a, End: b, Action: action})
		}
		switch r.Type {
		case "word":
			c.eachWord(text, func(a, b int) {
				if !r.WholeWord || wordBoundary(text, a, b) {
					add(a, b)
				}
			})
		case "prefix":
			source := text
			needle := r.Pattern
			if r.CaseInsensitive {
				source, needle = asciiLower(text), c.word
			}
			for at := 0; at < len(text); {
				i := strings.Index(source[at:], needle)
				if i < 0 {
					break
				}
				a := at + i
				b := a + len(r.Pattern)
				for b < len(text) && isPrefixTail(text[b]) {
					b++
				}
				if b-a-len(r.Pattern) >= 8 {
					add(a, b)
				}
				at = b
			}
		case "regex":
			for _, loc := range c.re.FindAllStringIndex(text, -1) {
				add(loc[0], loc[1])
			}
		}
	}
	return out
}

func isPrefixTail(c byte) bool {
	return isAlphaNum(c) || c == '_' || c == '-'
}

func (s *Scanner) unsettledExtraStart(text string) int {
	earliest := -1
	consider := func(i int) {
		if i >= 0 && (earliest < 0 || i < earliest) {
			earliest = i
		}
	}
	for _, c := range s.custom {
		if !c.rule.Enabled {
			continue
		}
		switch c.rule.Type {
		case "word", "prefix":
			needle := c.rule.Pattern
			source := text
			if c.rule.CaseInsensitive {
				needle, source = c.word, asciiLower(text)
			}
			consider(c.partialStart(text))
			if c.rule.Type == "prefix" {
				if i := strings.LastIndex(source, needle); i >= 0 {
					tail := text[i+len(needle):]
					if allPrefixTail(tail) {
						consider(i)
					}
				}
			} else if c.rule.Type == "word" && c.rule.WholeWord {
				if strings.HasSuffix(source, needle) {
					consider(len(text) - len(needle))
				}
			}
		case "regex":
			// Regex streams are held to CR/LF by Stream; no extra suffix guess.
		}
	}
	if s.pii {
		consider(unsettledPIIStart(text))
	}
	return earliest
}

func (c compiledRule) partialStart(text string) int {
	if len(c.partial) == 0 {
		return -1
	}
	complete := len(text)
	if complete > 0 {
		start := complete - 1
		for start > 0 && text[start]&0xC0 == 0x80 {
			start--
		}
		if !utf8.FullRuneInString(text[start:]) {
			complete = start
		}
	}
	matched := 0
	for _, r := range text[:complete] {
		if c.rule.CaseInsensitive {
			r = foldRune(r)
		}
		for matched > 0 && (matched == len(c.partial) || r != c.partial[matched]) {
			matched = c.failure[matched-1]
		}
		if r == c.partial[matched] {
			matched++
		}
	}
	if matched == 0 {
		return -1
	}
	// Return a conservative byte start even for Unicode case-fold pairs whose
	// byte widths differ; the bounded suffix protects incomplete UTF-8 writes.
	start := complete
	for matched > 0 && start > 0 {
		start--
		for start > 0 && text[start]&0xC0 == 0x80 {
			start--
		}
		matched--
	}
	return start
}

func foldRune(r rune) rune {
	min := r
	for next := unicode.SimpleFold(r); next != r; next = unicode.SimpleFold(next) {
		if next < min {
			min = next
		}
	}
	return min
}

func (c compiledRule) eachWord(text string, add func(int, int)) {
	if len(c.partial) == 0 {
		return
	}
	starts := make([]int, len(c.partial))
	matched, n := 0, 0
	for at, r := range text {
		starts[n%len(starts)] = at
		n++
		original := r
		if c.rule.CaseInsensitive {
			r = foldRune(r)
		}
		for matched > 0 && r != c.partial[matched] {
			matched = c.failure[matched-1]
		}
		if r == c.partial[matched] {
			matched++
		}
		if matched == len(c.partial) {
			add(starts[(n-matched)%len(starts)], at+utf8.RuneLen(original))
			matched = c.failure[matched-1]
		}
	}
}

func alreadyMasked(text string, a, b int) bool {
	lo := a - 2
	if lo < 0 {
		lo = 0
	}
	hi := b + 2
	if hi > len(text) {
		hi = len(text)
	}
	for at := lo; at+3 <= hi; at++ {
		if text[at:at+3] == "***" && a >= at && b <= at+3 {
			return true
		}
	}
	return false
}

func (s *Scanner) customSafeCut(text string, cut int) int {
	for _, c := range s.custom {
		if !c.rule.Enabled || c.rule.Type != "word" || !c.rule.WholeWord {
			continue
		}
		c.eachWord(text, func(a, b int) {
			if a <= cut && b > cut {
				if a > 0 {
					a--
				}
				if a < cut {
					cut = a
				}
			}
		})
	}
	return cut
}

func allPrefixTail(s string) bool {
	for i := range s {
		if !isPrefixTail(s[i]) {
			return false
		}
	}
	return true
}
