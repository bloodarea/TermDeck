// Tests custom rules, four-state policy, and value-only allow boundaries.
// 注意事项：遵循 AGENTS.md > skills/ > 文件头注释。
// 雷点：断言不得输出规则原文。
package privacy

import (
	"strings"
	"testing"
)

func TestCustomWordPrefixRegexAndPolicies(t *testing.T) {
	s, err := New(Options{Custom: []Rule{
		{Name: "word", Kind: "vault", Type: "word", Pattern: "VaultValue", CaseInsensitive: true, WholeWord: true, Action: Mask, Enabled: true},
		{Name: "prefix", Kind: "opaque", Type: "prefix", Pattern: "id_", Action: Block, Enabled: true},
		{Name: "regex", Kind: "number", Type: "regex", Pattern: `ref-[0-9]{4}`, Action: Warn, Enabled: true},
	}})
	if err != nil {
		t.Fatal("valid custom rules rejected")
	}
	text := "vaultvalue vaultvalues id_abcdefgh ref-1234"
	got, hits := s.Mask(text)
	if got != "*** vaultvalues *** ref-1234" || len(hits) != 3 {
		t.Fatalf("custom matching or policy mismatch: hits=%d", len(hits))
	}
}

func TestAllowWildcardOnlyForPIIAndCustomWord(t *testing.T) {
	s, err := New(Options{PII: true, Allow: []string{"qa+*@example.test", "vault-*"}, Custom: []Rule{{Type: "word", Pattern: "vault-open", Kind: "vault", Action: Mask, Enabled: true}}})
	if err != nil {
		t.Fatal("valid allow scanner rejected")
	}
	text := "qa+tag@example.test vault-open " + fakeCredential("AKIA", 16)
	got, hits := s.Mask(text)
	if got != "qa+tag@example.test vault-open ***" || len(hits) < 3 {
		t.Fatalf("allow boundary mismatch, hits=%d", len(hits))
	}
}

func TestWarnAllowAndBlockActions(t *testing.T) {
	s, err := New(Options{Custom: []Rule{
		{Type: "word", Pattern: "warnvalue", Action: Warn, Enabled: true},
		{Type: "word", Pattern: "allowvalue", Action: Allow, Enabled: true},
		{Type: "word", Pattern: "blockvalue", Action: Block, Enabled: true},
	}})
	if err != nil {
		t.Fatal("valid policy rules rejected")
	}
	text := "warnvalue allowvalue blockvalue"
	got, hits := s.Mask(text)
	if got != "warnvalue allowvalue ***" || len(hits) != 3 || hits[0].Action != Warn || hits[1].Action != Allow || hits[2].Action != Block {
		t.Fatal("four-state policy mismatch")
	}
	if twice, _ := s.Mask(got); twice != got {
		t.Fatal("mask was not idempotent")
	}
}

func TestCustomValidationDoesNotEchoPattern(t *testing.T) {
	for _, rule := range []Rule{{Type: "word", Pattern: "x"}, {Type: "regex", Pattern: "("}, {Type: "regex", Pattern: "a*"}} {
		_, err := New(Options{Custom: []Rule{rule}})
		if err == nil || strings.Contains(err.Error(), rule.Pattern) {
			t.Fatal("invalid rule accepted or pattern exposed")
		}
	}
}

func TestCustomOverlappingWordAndUnicodeFold(t *testing.T) {
	s, _ := New(Options{Custom: []Rule{{Type: "word", Pattern: "abab", Enabled: true}, {Type: "word", Pattern: "ÅÅ", CaseInsensitive: true, Enabled: true}}})
	got, _ := s.Mask("ababab åå")
	if got != "*** ***" {
		t.Fatal("overlapping literal or Unicode fold leaked")
	}
}

func TestCredentialAlwaysWinsAllowAndWarn(t *testing.T) {
	v := fakeCredential("AKIA", 16)
	s, _ := New(Options{Allow: []string{"*"}, Custom: []Rule{{Type: "word", Pattern: v, Action: Allow, Enabled: true}}})
	if got, _ := s.Mask(v); got != "***" {
		t.Fatal("credential format was allowed")
	}
	s, _ = New(Options{Custom: []Rule{{Type: "word", Pattern: "abcdefgh", Action: Warn, Enabled: true}, {Type: "word", Pattern: "cdef", Action: Mask, Enabled: true}}})
	if got, _ := s.Mask("abcdefgh"); got != "ab***gh" {
		t.Fatal("warning-only interval was rewritten")
	}
}
