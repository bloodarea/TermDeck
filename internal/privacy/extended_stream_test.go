// Tests stream frontiers for optional PII, custom rules, and natural prose.
// 注意事项：遵循 AGENTS.md > skills/ > 文件头注释。
// 雷点：每个样例必须跨越实际安全切点，不能只测试小于尾缓存的短输入。
package privacy

import (
	"bytes"
	"strings"
	"testing"
	"time"
)

func TestExtendedEveryByteSplit(t *testing.T) {
	s, err := New(Options{PII: true, PersonNames: true, Custom: []Rule{
		{Type: "word", Pattern: "fixture-word", WholeWord: true, Enabled: true},
		{Type: "prefix", Pattern: "fixture_", Enabled: true},
	}})
	if err != nil {
		t.Fatal("scanner initialization failed")
	}
	cases := []string{
		"sample@example.test", "+86 138-0000-0000", "110101199001010015", "fixture-word", "fixture_abcdefgh", "密钥是" + strings.Repeat("f", 8) + "。", "客户张三先生", "13800000000条", "notfixture-wordX", "身份证 110101199001010014", "phone +12025550123", "4000 0000 0000 0002",
		"Xfixture-word!", "fixture-wordX!",
	}
	for n, body := range cases {
		input := strings.Repeat("ordinary output; ", 40) + body + " | " + strings.Repeat("normal output; ", 40)
		want, _ := s.Mask(input)
		for split := 0; split <= len(input); split++ {
			st := s.NewStream()
			got := append([]byte(nil), st.Write([]byte(input[:split]))...)
			got = append(got, st.Write([]byte(input[split:]))...)
			got = append(got, st.Flush()...)
			if !bytes.Equal(got, []byte(want)) {
				idx := 0
				for idx < len(got) && idx < len(want) && got[idx] == want[idx] {
					idx++
				}
				t.Fatalf("stream case %d mismatch at offset %d output byte %d (lengths %d/%d)", n, split, idx, len(got), len(want))
			}
		}
	}
}

func TestCustomLongMatchesAndRegexLineFrontier(t *testing.T) {
	s, err := New(Options{Custom: []Rule{{Type: "regex", Pattern: `fixture:[a-z]+`, Enabled: true}}})
	if err != nil {
		t.Fatal("regex scanner initialization failed")
	}
	input := "fixture:" + strings.Repeat("a", 5000) + "\n"
	want, hits := s.Mask(input)
	if len(hits) == 0 || strings.Contains(want, strings.Repeat("a", 8)) {
		t.Fatal("long regex match leaked")
	}
	st := s.NewStream()
	if got := st.Write([]byte(input[:len(input)-1])); len(got) != 0 {
		t.Fatal("regex flushed before line boundary")
	}
	got := st.Write([]byte("\n"))
	got = append(got, st.Flush()...)
	if !bytes.Equal(got, []byte(want)) {
		t.Fatal("regex stream mismatch")
	}
}

func TestCustomWordEveryByteSplit(t *testing.T) {
	s, _ := New(Options{Custom: []Rule{{Type: "word", Pattern: "fixture-word", WholeWord: true, Enabled: true}}})
	for _, body := range []string{" fixture-word! ", " Xfixture-word! ", " fixture-wordX! "} {
		input := strings.Repeat("normal output; ", 40) + body + strings.Repeat("normal output; ", 40)
		want, _ := s.Mask(input)
		for split := 0; split <= len(input); split++ {
			st := s.NewStream()
			got := append([]byte(nil), st.Write([]byte(input[:split]))...)
			got = append(got, st.Write([]byte(input[split:]))...)
			got = append(got, st.Flush()...)
			if !bytes.Equal(got, []byte(want)) {
				t.Fatalf("custom word stream mismatch at byte %d", split)
			}
		}
	}
}

func TestOrdinaryMegabytePerformanceSmoke(t *testing.T) {
	s, _ := New(Options{PII: true, PersonNames: true})
	text := strings.Repeat("ordinary output; ", (1<<20)/17)
	start := time.Now()
	got, hits := s.Mask(text)
	elapsed := time.Since(start)
	if got != text || len(hits) != 0 {
		t.Fatal("ordinary text changed")
	}
	t.Logf("ordinary bytes=%d elapsed=%s", len(text), elapsed)
	// Race instrumentation has substantial per-byte overhead on Windows; the
	// normal (non-race) run is recorded separately for the 100ms budget.
	if elapsed > 500*time.Millisecond {
		t.Fatalf("ordinary scan exceeded generous instrumented budget: %s", elapsed)
	}
}
