// Package privacy detects and masks credential-shaped text for local logging.
// 注意事项：遵循 AGENTS.md > skills/ > 文件头注释。
// 雷点：保留区间偏移为 UTF-8 字节偏移；任何不确定的流边界都必须暂存。
package privacy

import (
	"fmt"
	"sort"
	"strings"
)

// Kind identifies the class of sensitive value detected by a Scanner.
type Kind string

const (
	KindPrivateKey       Kind = "private_key"
	KindURLPassword      Kind = "url_password"
	KindJWT              Kind = "jwt"
	KindOpenAIToken      Kind = "openai_token"
	KindGoogleAPIKey     Kind = "google_api_key"
	KindGitHubToken      Kind = "github_token"
	KindGitLabToken      Kind = "gitlab_token"
	KindNPMToken         Kind = "npm_token"
	KindPyPIToken        Kind = "pypi_token"
	KindHuggingFaceToken Kind = "huggingface_token"
	KindAWSKey           Kind = "aws_access_key"
	KindAliyunKey        Kind = "aliyun_access_key"
	KindTencentKey       Kind = "tencent_access_key"
	KindSlackToken       Kind = "slack_token"
	KindStripeKey        Kind = "stripe_key"
	KindSendGridKey      Kind = "sendgrid_key"
	KindMailgunKey       Kind = "mailgun_key"
	KindBearerToken      Kind = "bearer_token"
	KindBasicToken       Kind = "basic_token"
	KindQuerySecret      Kind = "query_secret"
	KindAssignment       Kind = "credential_assignment"
	KindCustom           Kind = "custom"
	KindEmail            Kind = "email"
	KindPhone            Kind = "phone"
	KindIDCard           Kind = "id_card"
	KindBankCard         Kind = "bank_card"
	KindPerson           Kind = "person_name"
	KindVaultSecret      Kind = "vault_secret"
)

// Action is the policy requested for a match.
type Action int

const (
	Mask Action = iota
	Warn
	Allow
	Block
)

// Hit identifies a sensitive byte interval in the scanned source.
type Hit struct {
	Kind       Kind
	Start, End int
	Action     Action
}

// Rule describes a future custom detection rule.
type Rule struct {
	Name, Kind                 string
	Type                       string // word|prefix|regex
	Pattern                    string
	CaseInsensitive, WholeWord bool
	Action                     Action
	Enabled                    bool
}

// Options configures the scanner. PII enables structured PII;
// PersonNames independently controls the higher-false-positive name detector.
// Regex custom rules require Stream to retain data until a CR/LF line boundary.
type Options struct {
	PII         bool
	PersonNames bool
	Custom      []Rule
	Allow       []string
	Secrets     []string // Exact caller-known values masked as literal substrings.
}

// Scanner detects known credential formats and assignment-style secrets.
type Scanner struct {
	customRegex bool
	pii         bool
	personNames bool
	custom      []compiledRule
	allow       []string
	secrets     *secretMatcher
}

// New constructs a scanner and rejects malformed custom-rule structures.
func New(opts Options) (*Scanner, error) {
	s := &Scanner{pii: opts.PII, personNames: opts.PersonNames, allow: append([]string(nil), opts.Allow...)}
	var err error
	s.secrets, err = newSecretMatcher(opts.Secrets)
	if err != nil {
		return nil, err
	}
	if len(opts.Custom) > 32 {
		return nil, fmt.Errorf("too many custom rules")
	}
	for i, r := range opts.Custom {
		if r.Type != "word" && r.Type != "prefix" && r.Type != "regex" {
			return nil, fmt.Errorf("custom rule %d has unsupported type", i+1)
		}
		if r.Pattern == "" {
			return nil, fmt.Errorf("custom rule %d has empty pattern", i+1)
		}
		if r.Action < Mask || r.Action > Block {
			return nil, fmt.Errorf("custom rule %d has invalid action", i+1)
		}
		if r.Type == "regex" {
			s.customRegex = true
			if len(r.Pattern) > 300 {
				return nil, fmt.Errorf("custom rule %d pattern is too long", i+1)
			}
			re, err := compileRuleRegex(r)
			if err != nil {
				return nil, fmt.Errorf("custom rule %d has invalid pattern", i+1)
			}
			if re.MatchString("") {
				return nil, fmt.Errorf("custom rule %d can match empty text", i+1)
			}
			s.custom = append(s.custom, newCompiledRule(r, re))
		} else if r.Type == "prefix" && (len(r.Pattern) < 3 || len(r.Pattern) > 64) {
			return nil, fmt.Errorf("custom rule %d prefix length is invalid", i+1)
		} else if r.Type == "word" {
			if len([]rune(r.Pattern)) < 2 {
				return nil, fmt.Errorf("custom rule %d word is too short", i+1)
			}
			s.custom = append(s.custom, newCompiledRule(r, nil))
		} else if r.Type == "prefix" {
			s.custom = append(s.custom, newCompiledRule(r, nil))
		}
	}
	return s, nil
}

// unsettledStart finds the earliest suffix that could become a future hit if more
// bytes arrive. Stream must not commit bytes at or after this point.
func (s *Scanner) unsettledStart(text string) int {
	if s == nil || len(text) == 0 {
		return len(text)
	}
	earliest := len(text)
	consider := func(start int) {
		if start >= 0 && start < earliest {
			earliest = start
		}
	}
	// An incomplete private-key header/block can grow without a bounded token length.
	if i := strings.LastIndex(text, "-----BEGIN "); i >= 0 {
		rel := strings.Index(text[i+11:], "-----")
		if rel < 0 {
			consider(i)
		} else {
			headerEnd := i + 11 + rel
			header := strings.ToUpper(text[i:headerEnd])
			if (strings.Contains(header, "PRIVATE KEY") || strings.Contains(header, "PGP ")) && indexFold(text[headerEnd:], "-----END ") < 0 {
				consider(i)
			}
		}
	}
	// Partial literal prefixes and token bodies not yet long enough to decide.
	for i := 0; i < len(text); i++ {
		if i > 0 && isWordByte(text[i-1]) {
			continue
		}
		for _, p := range credentialPatterns {
			remaining := text[i:]
			if len(remaining) < len(p.prefix) && strings.HasPrefix(p.prefix, remaining) && remaining != "" {
				consider(i)
				continue
			}
			if len(remaining) < len(p.prefix) || !strings.HasPrefix(remaining, p.prefix) {
				continue
			}
			a := i + len(p.prefix)
			b := a
			for b < len(text) && b-a < p.max && allowed(p.chars, text[b]) {
				b++
			}
			if b == len(text) && b-a < p.max {
				body := text[a:b]
				if len(body) < p.min || p.kind == KindOpenAIToken && !hasDigit(body) && len(body) < p.max {
					consider(i)
				}
			}
		}
	}
	if jwtStart := unsettledJWTStart(text); jwtStart >= 0 {
		consider(jwtStart)
	}
	if i := unsettledSchemeStart(text); i >= 0 {
		consider(i)
	}
	if i := unsettledAssignmentStart(text); i >= 0 {
		consider(i)
	}
	if i := unsettledQueryStart(text); i >= 0 {
		consider(i)
	}
	if i := unsettledUserInfoStart(text); i >= 0 {
		consider(i)
	}
	if i := unsettledCueStart(text); i >= 0 {
		consider(i)
	}
	if i := s.unsettledExtraStart(text); i >= 0 {
		consider(i)
	}
	if i := s.unsettledSecretStart(text); i >= 0 {
		consider(i)
	}
	return earliest
}

func unsettledJWTStart(s string) int {
	for i := 0; i < len(s); {
		if !isB64URL(s[i]) || i > 0 && isWordByte(s[i-1]) {
			i++
			continue
		}
		j := i
		for j < len(s) && isB64URL(s[j]) {
			j++
		}
		if j == len(s) {
			if strings.HasPrefix(s[i:j], "eyJ") {
				return i
			}
			i = j
			continue
		}
		if s[j] != '.' {
			i = j + 1
			continue
		}
		second := j + 1
		k := second
		for k < len(s) && isB64URL(s[k]) {
			k++
		}
		secondText := s[second:k]
		if strings.HasPrefix("eyJ", secondText) && len(secondText) < 3 && k == len(s) {
			return i
		}
		if strings.HasPrefix(secondText, "eyJ") {
			if k == len(s) {
				return i
			}
			if s[k] == '.' {
				l := k + 1
				for l < len(s) && isB64URL(s[l]) {
					l++
				}
				if l == len(s) && l-k-1 >= 8 {
					return i
				}
			}
		}
		i = j + 1
	}
	return -1
}

func unsettledSchemeStart(s string) int {
	for i := 0; i < len(s); i++ {
		if i > 0 && isWordByte(s[i-1]) {
			continue
		}
		for _, scheme := range []string{"Bearer", "Basic"} {
			remaining := s[i:]
			if len(remaining) < len(scheme) && strings.EqualFold(scheme[:len(remaining)], remaining) {
				return i
			}
			if len(remaining) >= len(scheme) && strings.EqualFold(remaining[:len(scheme)], scheme) {
				a := i + len(scheme)
				if a == len(s) {
					return i
				}
				if s[a] == ' ' || s[a] == '\t' {
					for a < len(s) && (s[a] == ' ' || s[a] == '\t') {
						a++
					}
					if a == len(s) {
						return i
					}
				}
			}
		}
	}
	return -1
}

func unsettledAssignmentStart(s string) int {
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
		if !sensitiveName(name) {
			continue
		}
		j := i
		for j < len(s) && (s[j] == ' ' || s[j] == '\t') {
			j++
		}
		if j == len(s) {
			return start
		}
		if s[j] != '=' && s[j] != ':' {
			continue
		}
		j++
		for j < len(s) && (s[j] == ' ' || s[j] == '\t') {
			j++
		}
		if j == len(s) {
			return start
		}
		a, b := unquoteValue(s, j)
		if b == len(s) && !assignmentValue(s[a:b]) {
			return start
		}
	}
	return -1
}

func unsettledQueryStart(s string) int {
	keys := []string{"signature", "sig", "token", "key", "secret", "access_token", "pass" + "word"}
	lower := strings.ToLower(s)
	for _, key := range keys {
		for at := 0; at < len(s); {
			i := strings.Index(lower[at:], key)
			if i < 0 {
				break
			}
			i += at
			if i > 0 && s[i-1] != '?' && s[i-1] != '&' && s[i-1] != ';' {
				at = i + len(key)
				continue
			}
			j := i + len(key)
			if j == len(s) || s[j] == '=' && j+1 == len(s) {
				return i
			}
			at = j + 1
		}
	}
	return -1
}

func unsettledUserInfoStart(s string) int {
	for i := 0; i < len(s); i++ {
		if !isAlpha(s[i]) {
			continue
		}
		j := i + 1
		for j < len(s) && (isAlphaNum(s[j]) || strings.ContainsRune("+.-", rune(s[j]))) {
			j++
		}
		if j+3 > len(s) {
			if strings.HasPrefix("://", s[j:]) {
				return i
			}
			continue
		}
		if s[j:j+3] != "://" {
			continue
		}
		end := j + 3
		for end < len(s) && !isSpace(s[end]) && s[end] != '/' && s[end] != '?' && s[end] != '#' {
			end++
		}
		authority := s[j+3 : end]
		if strings.Contains(authority, ":") && !strings.Contains(authority, "@") {
			return i
		}
		i = end
	}
	return -1
}

// Scan returns all detected ranges, sorted and merged into non-overlapping hits.
func (s *Scanner) Scan(text string) []Hit {
	if s == nil {
		return nil
	}
	hits := scanBuiltins(text)
	hits = append(hits, scanCues(text)...)
	if s.pii {
		piiHits := scanPII(text, s.personNames)
		for i := range piiHits {
			if s.isAllowed(text[piiHits[i].Start:piiHits[i].End]) {
				piiHits[i].Action = Allow
			}
		}
		hits = append(hits, piiHits...)
	}
	hits = append(hits, s.scanCustom(text)...)
	hits = append(hits, s.scanSecrets(text)...)
	return mergeHits(hits)
}

// Mask masks detected secrets in one pass over the original source.
func (s *Scanner) Mask(text string) (string, []Hit) {
	hits := s.Scan(text)
	return maskHits(text, hits), hits
}

func maskHits(text string, hits []Hit) string {
	if len(hits) == 0 {
		return text
	}
	var b strings.Builder
	b.Grow(len(text))
	last := 0
	for _, h := range hits {
		b.WriteString(text[last:h.Start])
		if h.Action != Mask && h.Action != Block {
			b.WriteString(text[h.Start:h.End])
		} else if h.Kind == KindPrivateKey {
			b.WriteString("<private key blocked>")
		} else {
			b.WriteString("***")
		}
		last = h.End
	}
	b.WriteString(text[last:])
	return b.String()
}

func wordBoundary(s string, start, end int) bool {
	return (start == 0 || !isWordByte(s[start-1])) && (end == len(s) || !isWordByte(s[end]))
}
func isWordByte(c byte) bool {
	return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '_'
}

func mergeHits(in []Hit) []Hit {
	if len(in) == 0 {
		return nil
	}
	type event struct{ at, index, delta int }
	events := make([]event, 0, len(in)*2)
	for i, h := range in {
		if h.Start < 0 || h.End <= h.Start {
			continue
		}
		events = append(events, event{h.Start, i, 1}, event{h.End, i, -1})
	}
	sort.Slice(events, func(i, j int) bool { return events[i].at < events[j].at })
	active := make(map[int]bool)
	out := make([]Hit, 0, len(in))
	for i := 0; i < len(events); {
		at := events[i].at
		for i < len(events) && events[i].at == at {
			if events[i].delta > 0 {
				active[events[i].index] = true
			} else {
				delete(active, events[i].index)
			}
			i++
		}
		if i == len(events) {
			break
		}
		best := -1
		for index := range active {
			if best < 0 || actionPriority(in[index].Action) > actionPriority(in[best].Action) || actionPriority(in[index].Action) == actionPriority(in[best].Action) && (in[index].Kind == KindPrivateKey && in[best].Kind != KindPrivateKey || in[index].Kind == in[best].Kind && index < best || in[index].Kind != KindPrivateKey && in[best].Kind != KindPrivateKey && index < best) {
				best = index
			}
		}
		if best < 0 {
			continue
		}
		h := in[best]
		h.Start, h.End = at, events[i].at
		if len(out) > 0 && out[len(out)-1].End == h.Start && out[len(out)-1].Action == h.Action && out[len(out)-1].Kind == h.Kind {
			out[len(out)-1].End = h.End
		} else {
			out = append(out, h)
		}
	}
	return out
}

func actionPriority(a Action) int {
	switch a {
	case Block:
		return 3
	case Mask:
		return 2
	case Warn:
		return 1
	default:
		return 0
	}
}
