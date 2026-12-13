// Tests exact caller-supplied secret detection and stream equivalence.
// 注意事项：遵循 AGENTS.md > skills/ > 文件头注释。
// 雷点：失败输出不得包含秘密值。
package privacy

import (
	"bytes"
	"strings"
	"testing"
)

func TestExactSecretsMaskAndDeduplicate(t *testing.T) {
	s, err := New(Options{Secrets: []string{"fixture-vault-value", "fixture-vault-value", "   "}})
	if err != nil {
		t.Fatal("valid secrets rejected")
	}
	got, hits := s.Mask("value=fixture-vault-value")
	if got != "value=***" || len(hits) != 1 || hits[0].Kind != KindVaultSecret || hits[0].Action != Mask {
		t.Fatal("exact secret policy mismatch")
	}
}

func TestExactSecretsEveryByteSplit(t *testing.T) {
	s, err := New(Options{Secrets: []string{"fixture-vault-value"}})
	if err != nil {
		t.Fatal("valid secret rejected")
	}
	input := strings.Repeat("ordinary output; ", 40) + " fixture-vault-value " + strings.Repeat("ordinary output; ", 40)
	want, _ := s.Mask(input)
	for split := 0; split <= len(input); split++ {
		st := s.NewStream()
		got := append([]byte(nil), st.Write([]byte(input[:split]))...)
		got = append(got, st.Write([]byte(input[split:]))...)
		got = append(got, st.Flush()...)
		if !bytes.Equal(got, []byte(want)) {
			t.Fatalf("exact secret stream mismatch at byte %d", split)
		}
	}
}

func TestExactSecretsOverlapFormatAndDoNotUseCustomLimit(t *testing.T) {
	token := fakeCredential("ghp_", 36)
	secrets := make([]string, 40)
	for i := range secrets {
		secrets[i] = "fixture-value-" + strings.Repeat("x", i+1)
	}
	secrets = append(secrets, token[5:18])
	s, err := New(Options{Secrets: secrets})
	if err != nil {
		t.Fatal("more than 32 exact secrets rejected")
	}
	got, hits := s.Mask(token)
	if got != "***" || len(hits) == 0 {
		t.Fatal("overlapping exact secret and token were not masked as a union")
	}
}

func TestExactSecretsLimitAndGlobalRulesIsolation(t *testing.T) {
	if _, err := New(Options{Secrets: make([]string, maxExactSecrets+1)}); err == nil {
		t.Fatal("exact-secret upper bound was not enforced")
	}
	before := Rules()
	if _, err := New(Options{Secrets: []string{"fixture-private-value"}}); err != nil {
		t.Fatal("exact secret was rejected")
	}
	after := Rules()
	if len(before) != len(after) {
		t.Fatal("per-scanner secrets changed global rules")
	}
	for i := range before {
		if before[i] != after[i] {
			t.Fatal("per-scanner secrets changed global rules")
		}
	}
}
