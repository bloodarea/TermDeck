// Stream holds ambiguous suffixes until redaction boundaries are stable.
// 注意事项：遵循 AGENTS.md > skills/ > 文件头注释。
// 雷点：不得为降低缓存而提前写出可继续增长的命中区间。
package privacy

import (
	"strings"
	"unicode/utf8"
)

const (
	streamTailBytes  = 512
	streamMaxPending = 64 << 10
)

// Stream retains ambiguous suffixes so matches spanning writes cannot leak.
// When a custom regex is configured, only complete line boundaries are flushable.
type Stream struct {
	scanner     *Scanner
	pending     []byte
	blocked     byte // zero=normal; 'p' waits for the PEM END delimiter, space waits for a token boundary.
	blockedTail string
}

// NewStream creates an independent stream state for this Scanner.
func (s *Scanner) NewStream() *Stream { return &Stream{scanner: s} }

// Write appends bytes and returns only the prefix whose matches are settled.
func (st *Stream) Write(p []byte) []byte {
	if st == nil || len(p) == 0 {
		return nil
	}
	// Bound additional retained memory even when a caller supplies one huge write.
	if st.blocked == 0 && len(p) > 4096 {
		var out []byte
		for len(p) > 0 {
			n := len(p)
			if n > 4096 {
				n = 4096
			}
			out = append(out, st.Write(p[:n])...)
			p = p[n:]
		}
		return out
	}
	if st.blocked != 0 {
		return st.discardBlocked(p)
	}
	st.pending = append(st.pending, p...)
	if len(st.pending) <= streamTailBytes {
		return nil
	}
	cut := safeCut(st.pending, len(st.pending)-streamTailBytes)
	text := string(st.pending)
	if st.scanner != nil {
		if unsettled := st.scanner.unsettledStart(text); unsettled < cut {
			cut = unsettled
		}
		cut = cueSafeCut(text, cut)
		cut = st.scanner.customSafeCut(text, cut)
		if st.scanner.customRegex {
			lineCut := -1
			for i := 0; i < cut; i++ {
				if st.pending[i] == '\n' || st.pending[i] == '\r' {
					lineCut = i + 1
				}
			}
			if lineCut < 0 {
				cut = 0
			} else {
				cut = lineCut
			}
		}
	}
	hits := st.scanner.Scan(text)
	if st.scanner != nil && st.scanner.pii {
		for _, h := range hits {
			if isPIIKind(h.Kind) && h.End > cut && h.Start < cut+96 {
				contextStart := h.Start - 96
				if contextStart < 0 {
					contextStart = 0
				}
				if contextStart < cut {
					cut = contextStart
				}
			}
		}
	}
	for _, h := range hits {
		if h.Start < cut && h.End > cut {
			cut = h.Start
		}
		if h.Kind == KindPrivateKey && h.Start < cut && h.End == len(text) {
			cut = h.Start
		}
	}
	cut = utf8Boundary(st.pending, cut)
	if cut > 0 {
		settled := hits[:0]
		for _, h := range hits {
			if h.End <= cut {
				settled = append(settled, h)
			}
		}
		out := maskHits(string(st.pending[:cut]), settled)
		st.pending = append(st.pending[:0], st.pending[cut:]...)
		return []byte(out)
	}
	if len(st.pending) > streamMaxPending {
		marker := []byte("***")
		if containsUnclosedPEM(text) {
			marker = []byte("<private key blocked>")
			st.blocked = 'p'
		} else {
			st.blocked = ' '
		}
		st.pending = nil
		return marker
	}
	return nil
}

// Flush settles all remaining bytes. It must be called before the stream is discarded.
func (st *Stream) Flush() []byte {
	if st == nil {
		return nil
	}
	if st.blocked != 0 {
		st.pending = nil
		st.blocked = 0
		return nil
	}
	out, _ := st.scanner.Mask(string(st.pending))
	st.pending = nil
	return []byte(out)
}

func (st *Stream) discardBlocked(p []byte) []byte {
	if st.blocked == 'p' {
		combined := st.blockedTail + string(p)
		if end, closed := privateKeyEnd(combined, 0); closed {
			st.blocked = 0
			st.blockedTail = ""
			rest := combined[end:]
			if len(rest) > 0 {
				return st.Write([]byte(rest))
			}
			return nil
		}
		const keep = 16
		if len(combined) > keep {
			combined = combined[len(combined)-keep:]
		}
		st.blockedTail = combined
		return nil
	}
	for i, c := range p {
		if isSpace(c) || c == st.blocked {
			st.blocked = 0
			rest := p[i+1:]
			if len(rest) > 0 {
				return st.Write(rest)
			}
			return nil
		}
	}
	return nil
}

func safeCut(b []byte, cut int) int {
	// Do not split a possible UTF-8 rune; malformed bytes remain byte-preserving.
	if cut < 0 {
		return 0
	}
	if cut > len(b) {
		return len(b)
	}
	for cut > 0 && cut < len(b) && (b[cut]&0xC0) == 0x80 {
		cut--
	}
	if cut > 0 && cut < len(b) {
		r, n := utf8.DecodeLastRune(b[:cut])
		if r == utf8.RuneError && n == 1 && b[cut-1] >= 0xC0 {
			cut--
		}
	}
	return cut
}
func utf8Boundary(b []byte, cut int) int { return safeCut(b, cut) }
func containsUnclosedPEM(text string) bool {
	for at := 0; at < len(text); {
		i := strings.Index(text[at:], "-----BEGIN ")
		if i < 0 {
			return false
		}
		start := at + i
		rel := strings.Index(text[start+11:], "-----")
		if rel < 0 {
			return true
		}
		headerEnd := start + 11 + rel
		header := strings.ToUpper(text[start:headerEnd])
		if strings.Contains(header, "PRIVATE KEY") || strings.Contains(header, "PGP ") {
			_, closed := privateKeyEnd(text, headerEnd)
			return !closed
		}
		at = headerEnd + 5
	}
	return false
}

func indexFold(s, sub string) int {
	if len(sub) == 0 {
		return 0
	}
	for i := 0; i+len(sub) <= len(s); i++ {
		if strings.EqualFold(s[i:i+len(sub)], sub) {
			return i
		}
	}
	return -1
}
