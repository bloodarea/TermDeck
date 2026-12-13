// Tests credential detection, false-positive gates, and stream equivalence.
// 注意事项：遵循 AGENTS.md > skills/ > 文件头注释。
// 雷点：所有凭据内容必须由明显假值构造，失败消息不得包含原文。
package privacy

import (
	"bytes"
	"strings"
	"testing"
)

func fakeCredential(prefix string, n int) string { return prefix + strings.Repeat("0", n) }

func TestCredentialFormats(t *testing.T) {
	pat := []struct{ name, value string }{
		{"openai", "sk-" + strings.Repeat("a", 18) + "0a"}, {"openai alternate", "sk-ant-" + strings.Repeat("a", 18) + "0a"},
		{"google", fakeCredential("AIza", 35)},
		{"github ghp", fakeCredential("ghp_", 36)}, {"github gho", fakeCredential("gho_", 36)}, {"github ghu", fakeCredential("ghu_", 36)}, {"github ghs", fakeCredential("ghs_", 36)}, {"github ghr", fakeCredential("ghr_", 36)}, {"github pat", fakeCredential("github_pat_", 22)},
		{"gitlab", fakeCredential("glpat-", 20)}, {"npm", fakeCredential("npm_", 36)}, {"pypi", fakeCredential("pypi-", 40)}, {"huggingface", fakeCredential("hf_", 30)},
		{"aws access", fakeCredential("AKIA", 16)}, {"aws session", fakeCredential("ASIA", 16)}, {"aliyun", fakeCredential("LTAI", 12)}, {"tencent", fakeCredential("AKID", 28)},
		{"slack xoxa", fakeCredential("xoxa-", 10)}, {"slack xoxb", fakeCredential("xoxb-", 10)}, {"slack xoxp", fakeCredential("xoxp-", 10)}, {"slack xoxr", fakeCredential("xoxr-", 10)}, {"slack xoxs", fakeCredential("xoxs-", 10)},
		{"stripe live", fakeCredential("sk_live_", 16)}, {"stripe test", fakeCredential("sk_test_", 16)}, {"stripe restricted", fakeCredential("rk_live_", 16)}, {"stripe webhook", fakeCredential("whsec_", 24)},
		{"sendgrid", "SG." + strings.Repeat("0", 12) + "." + strings.Repeat("a", 10)}, {"mailgun", "key-" + strings.Repeat("a", 32)},
	}
	s, _ := New(Options{})
	for _, tc := range pat {
		t.Run(tc.name, func(t *testing.T) {
			got, hits := s.Mask("value=" + tc.value)
			if len(hits) == 0 || strings.Contains(got, tc.value) {
				t.Error("expected credential to be masked")
			}
		})
	}
}

func TestSpecialFormatsAndAssignments(t *testing.T) {
	s, _ := New(Options{})
	text := "https://alice:" + "pwValue123" + "@example.test/ Authorization: Bearer abc.def.ghi ?sig=opaqueValue api_key=" + "secretvalue123" + " pass" + "word: sample-credential"
	got, hits := s.Mask(text)
	for _, value := range []string{"pwValue123", "abc.def.ghi", "opaqueValue", "secretvalue123", "sample-credential"} {
		if strings.Contains(got, value) {
			t.Fatal("sensitive value remained visible")
		}
	}
	if len(hits) < 5 || !strings.Contains(got, "alice:***@") || !strings.Contains(got, "Bearer ***") {
		t.Fatal("expected masked values with context retained")
	}
	if plain, _ := s.Mask("tokens=123 pwd=1234567"); plain != "tokens=123 pwd=1234567" {
		t.Fatal("short numeric assignment was masked")
	}
}

func TestFalsePositiveGates(t *testing.T) {
	s, _ := New(Options{})
	plain := strings.Join([]string{"550e8400-e29b-41d4-a716-446655440000", strings.Repeat("a", 40), strings.Repeat("b", 64), "0xdeadbeef", "1700000000", "1700000000000", "127.0.0.1:49467", "v1.27.3", "react@19.2.0", "data:image/png;base64,AAAA", "0123456789abcdef0123456789abcdef", "sess_0123456789abcdef0123456789abcdef", "***", "{{already_masked}}", "ordinarylongenglishword"}, " ")
	got, h := s.Mask(plain)
	if len(h) != 0 || got != plain {
		t.Fatal("ordinary value was masked")
	}
	if got, _ = s.Mask("prefix " + fakeCredential("AKIA", 16) + " suffix"); !strings.Contains(got, "***") {
		t.Fatal("known format was not masked")
	}
}

func TestJWTOverlapAndFormatGuards(t *testing.T) {
	s, _ := New(Options{})
	jwt := "e30.eyJhYmNkZWZnaA.abc123xyz"
	if got, hits := s.Mask("Authorization: Bearer " + jwt); len(hits) == 0 || strings.Contains(got, jwt) {
		t.Fatal("JWT credential was not masked")
	}
	longGitHub := fakeCredential("ghp_", 36)
	got, hits := s.Mask("token=" + longGitHub)
	if len(hits) != 1 || got != "token=***" {
		t.Fatal("overlapping hits were not replaced once")
	}
	negative := []string{
		"sk-" + strings.Repeat("a", 30),
		fakeCredential("ghp_", 15),
		"akia" + strings.Repeat("A", 16),
		"key-" + strings.Repeat("z", 32),
	}
	for i, value := range negative {
		if _, hits := s.Mask(value); len(hits) != 0 {
			t.Fatalf("malformed credential candidate %d was masked", i)
		}
	}
	custom, err := New(Options{Custom: []Rule{{Name: "example", Kind: "custom", Type: "prefix", Pattern: "prefix", Enabled: true}}})
	if err != nil {
		t.Fatal("valid custom rule structure was rejected")
	}
	if masked, _ := custom.Mask("prefix-value"); masked != "prefix-value" {
		t.Fatal("custom rule matching was activated before its assigned slice")
	}
}

func TestPEMAndStreamBoundaries(t *testing.T) {
	s, _ := New(Options{})
	closed := "before -----BEGIN RSA PRIVATE KEY-----fake body-----END RSA PRIVATE KEY----- after"
	got, h := s.Mask(closed)
	if len(h) != 1 || !strings.Contains(got, "<private key blocked>") || strings.Contains(got, "fake body") {
		t.Fatal("closed PEM block was not masked")
	}
	inputs := []string{
		"https://u:" + "pwValue123" + "@example.test/", "prefix " + fakeCredential("AKIA", 16) + " suffix", closed,
		"before -----BEGIN PGP PRIVATE KEY BLOCK-----fake unclosed",
		"?access_token=" + strings.Repeat("a", 48) + "&x=1", "信息 " + fakeCredential("AIza", 35) + " tail",
		"\x1b[31mAuthorization: Bearer abc.def.ghi\x1b[0m",
	}
	for _, input := range inputs {
		want, _ := s.Mask(input)
		for split := 0; split <= len(input); split++ {
			st := s.NewStream()
			var out []byte
			out = append(out, st.Write([]byte(input[:split]))...)
			out = append(out, st.Write([]byte(input[split:]))...)
			out = append(out, st.Flush()...)
			if !bytes.Equal(out, []byte(want)) {
				t.Fatalf("stream mismatch at byte split %d", split)
			}
		}
	}
}

func TestClosedPEMConsumesCompleteEndDelimiter(t *testing.T) {
	s, _ := New(Options{})
	input := "before -----BEGIN RSA PRIVATE KEY-----fixture-body-----END RSA PRIVATE KEY----- after"
	want := "before <private key blocked> after"
	got, hits := s.Mask(input)
	if got != want || len(hits) != 1 || strings.Contains(got, "END") || strings.Contains(got, "PRIVATE KEY-----") || strings.Contains(got, "fixture-body") {
		t.Fatal("closed private-key block was not fully replaced")
	}
	t.Logf("PEM output: %s", got)
	for split := 0; split <= len(input); split++ {
		st := s.NewStream()
		out := append([]byte(nil), st.Write([]byte(input[:split]))...)
		out = append(out, st.Write([]byte(input[split:]))...)
		out = append(out, st.Flush()...)
		if !bytes.Equal(out, []byte(want)) {
			t.Fatalf("closed private-key stream mismatch at byte split %d", split)
		}
	}
}

func TestPEMEndDelimiterIsFullyReplaced(t *testing.T) {
	s, _ := New(Options{})
	input := "before\n" + "-----BEGIN RSA " + "PRIVATE KEY-----" + "fake-body" + "-----END RSA " + "PRIVATE KEY-----" + "\nafter"
	got, hits := s.Mask(input)
	if len(hits) != 1 || !strings.Contains(got, "<private key blocked>") {
		t.Fatal("expected PEM block to be replaced as one interval")
	}
	if strings.Contains(got, "END RSA PRIVATE KEY") || strings.Contains(got, "fake-body") {
		t.Fatal("PEM terminator or body remained visible")
	}
	if !strings.HasSuffix(got, "after") {
		t.Fatal("text after PEM block was not preserved")
	}
}

func TestStreamOneByteAndLargePlainText(t *testing.T) {
	s, _ := New(Options{})
	input := "start " + strings.Repeat("x", 600) + " " + fakeCredential("AKIA", 16) + " end"
	want, _ := s.Mask(input)
	st := s.NewStream()
	var out []byte
	for i := 0; i < len(input); i++ {
		out = append(out, st.Write([]byte{input[i]})...)
	}
	out = append(out, st.Flush()...)
	if !bytes.Equal(out, []byte(want)) {
		t.Fatal("one-byte stream output differed from whole-input output")
	}
	plain := strings.Repeat("ordinary output ", 1<<16)
	st = s.NewStream()
	out = st.Write([]byte(plain))
	out = append(out, st.Flush()...)
	if !bytes.Equal(out, []byte(plain)) {
		t.Fatal("large plain stream changed bytes")
	}
}

func TestBareLongJWTEveryByteSplitMatchesMask(t *testing.T) {
	s, _ := New(Options{})
	jwt := "eyJ" + strings.Repeat("a", 600) + ".eyJ" + strings.Repeat("b", 600) + "." + strings.Repeat("c", 600)
	input := "see " + jwt + " done\n"
	want, hits := s.Mask(input)
	if len(hits) != 1 {
		t.Fatal("expected one bare JWT detection")
	}
	for split := 0; split <= len(input); split++ {
		st := s.NewStream()
		var got []byte
		got = append(got, st.Write([]byte(input[:split]))...)
		got = append(got, st.Write([]byte(input[split:]))...)
		got = append(got, st.Flush()...)
		if !bytes.Equal(got, []byte(want)) {
			t.Fatalf("TestBareLongJWTEveryByteSplitMatchesMask mismatch at byte %d", split)
		}
	}
}

func TestLongOpenAITokenEveryByteSplitMatchesMask(t *testing.T) {
	s, _ := New(Options{})
	for _, token := range []string{
		"sk-" + strings.Repeat("a", 100) + "0" + strings.Repeat("b", 100),
		"sk-" + strings.Repeat("a", 300) + "0" + strings.Repeat("b", 300),
	} {
		input := "see " + token + " done\n"
		want, hits := s.Mask(input)
		if len(hits) != 1 {
			t.Fatal("expected one OpenAI-style token detection")
		}
		for split := 0; split <= len(input); split++ {
			st := s.NewStream()
			var got []byte
			got = append(got, st.Write([]byte(input[:split]))...)
			got = append(got, st.Write([]byte(input[split:]))...)
			got = append(got, st.Flush()...)
			if !bytes.Equal(got, []byte(want)) {
				t.Fatalf("OpenAI-style token stream mismatch at byte %d", split)
			}
		}
	}
}

func TestLongGHPrefixEveryByteSplitMatchesMask(t *testing.T) {
	s, _ := New(Options{})
	input := "see " + fakeCredential("ghp_", 36) + " done\n"
	want, hits := s.Mask(input)
	if len(hits) != 1 {
		t.Fatal("expected one GitHub token detection")
	}
	for split := 0; split <= len(input); split++ {
		st := s.NewStream()
		var got []byte
		got = append(got, st.Write([]byte(input[:split]))...)
		got = append(got, st.Write([]byte(input[split:]))...)
		got = append(got, st.Flush()...)
		if !bytes.Equal(got, []byte(want)) {
			t.Fatalf("GitHub prefix stream mismatch at byte %d", split)
		}
	}
}

func TestUnsettledBearerAndAssignmentNames(t *testing.T) {
	s, _ := New(Options{})
	prefix := strings.Repeat("x", 700) + " "
	if got := s.unsettledStart(prefix + "Bearer"); got != len(prefix) {
		t.Fatalf("unfinished Bearer scheme not held at its start (offset=%d)", got)
	}
	if got := s.unsettledStart(prefix + "api_key"); got != len(prefix) {
		t.Fatalf("unfinished sensitive assignment name not held at its start (offset=%d)", got)
	}
	for _, suffix := range []string{"Bearer fakeToken123\n", "api_key=fakeSecret123\n"} {
		input := prefix + suffix
		want, _ := s.Mask(input)
		st := s.NewStream()
		var got []byte
		got = append(got, st.Write([]byte(input[:len(prefix)+len(strings.TrimRight(suffix, "\n"))]))...)
		got = append(got, st.Write([]byte("\n"))...)
		got = append(got, st.Flush()...)
		if !bytes.Equal(got, []byte(want)) {
			t.Fatal("unfinished scheme or assignment stream differed from whole-input output")
		}
	}
}

func TestUnsettledPrefixAcrossWrites(t *testing.T) {
	s, _ := New(Options{})
	input := "see " + fakeCredential("ghp_", 36) + " done"
	want, _ := s.Mask(input)
	st := s.NewStream()
	var got []byte
	got = append(got, st.Write([]byte("see gh"))...)
	got = append(got, st.Write([]byte(input[len("see gh"):]))...)
	got = append(got, st.Flush()...)
	if !bytes.Equal(got, []byte(want)) {
		t.Fatal("partial credential prefix stream differed from whole-input output")
	}
}

func TestStreamOverLimitFailsClosedAndRegexWaitsForLine(t *testing.T) {
	s, _ := New(Options{})
	if got := s.unsettledStart("eyJ" + strings.Repeat("a", 600)); got != 0 {
		t.Fatalf("long incomplete JWT was not held from its start (offset=%d)", got)
	}
	if got := s.unsettledStart("see eyJ" + strings.Repeat("a", 600)); got != 4 {
		t.Fatalf("prefixed incomplete JWT was not held from its start (offset=%d)", got)
	}
	large := "see eyJ" + strings.Repeat("a", streamMaxPending+100)
	st := s.NewStream()
	var out []byte
	out = append(out, st.Write([]byte(large))...)
	out = append(out, st.Flush()...)
	if bytes.Contains(out, []byte(strings.Repeat("a", 64))) {
		t.Fatalf("over-limit unresolved token bytes escaped masking (output=%d bytes, repeated-run=%d)", len(out), bytes.Index(out, []byte(strings.Repeat("a", 64))))
	}

	regexScanner, err := New(Options{Custom: []Rule{{Type: "regex", Pattern: "[a-z]+"}}})
	if err != nil {
		t.Fatal("valid regex structure was rejected")
	}
	lineStream := regexScanner.NewStream()
	if got := lineStream.Write([]byte(strings.Repeat("ordinary", 80))); len(got) != 0 {
		t.Fatal("regex-configured stream committed data before a line boundary")
	}
	_ = lineStream.Write([]byte("\n"))
	_ = lineStream.Flush()
}

func TestNewRejectsInvalidCustomRuleWithoutEcho(t *testing.T) {
	_, err := New(Options{Custom: []Rule{{Type: "regex", Pattern: "(secret"}}})
	if err == nil || strings.Contains(err.Error(), "secret") {
		t.Fatal("invalid rule error missing or exposed rule data")
	}
}
