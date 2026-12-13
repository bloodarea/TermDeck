// Tests explicit disclosure cues, byte offsets, and stream-safe cue frontiers.
// 注意事项：遵循 AGENTS.md > skills/ > 文件头注释。
// 雷点：仅用构造假值；断言失败不输出待脱敏原文。
package privacy

import (
	"strings"
	"testing"
)

func TestCuesPositiveAndByteOffsets(t *testing.T) {
	cases := []struct{ name, cue, value, tail string }{
		{"password copula", "密码为 ", strings.Repeat("a", 4), "。"},
		{"password is", "密码是", strings.Repeat("b", 5), ","},
		{"key", "密钥是 ", strings.Repeat("c", 6), ";"},
		{"token", "令牌为", strings.Repeat("d", 7), "！"},
		{"passphrase", "口令：", strings.Repeat("e", 8), "?"},
		{"phone", "我的手机号是 ", strings.Repeat("0", 11), " "},
		{"identity", "身份证号码是", strings.Repeat("0", 18), "，"},
		{"card", "卡号是 ", strings.Repeat("0", 16), "；"},
		{"verification", "验证码是 ", strings.Repeat("0", 6), "."},
		{"english mixed", "aPi KeY 为 ", strings.Repeat("f", 9), "\n"},
		{"equals", "密码 = ", strings.Repeat("g", 4), ""},
		{"colon quote", "密钥 : \"", strings.Repeat("h", 4), "\""},
		{"unicode value", "口令 是 “", strings.Repeat("假", 4), "”"},
		{"two separators", "令牌是：", strings.Repeat("i", 4), "。"},
		{"api whitespace", "API\t KEY=", strings.Repeat("j", 4), " "},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			prefix := "日志：" + tc.cue
			text := prefix + tc.value + tc.tail
			hits := scanCues(text)
			if len(hits) != 1 {
				t.Fatalf("expected one cue hit, got %d", len(hits))
			}
			h := hits[0]
			if h.Start != len(prefix) || h.End != len(prefix)+len(tc.value) || h.Kind != KindAssignment || h.Action != Mask {
				t.Fatal("cue did not preserve context and exact byte interval")
			}
		})
	}
}

func TestCuesNegativeAndIdempotence(t *testing.T) {
	negative := []string{
		"错误代码是404", "版本号是1.27.3", "编号为000000", "状态是正常",
		"密码" + strings.Repeat("a", 8), "验证码是000", "密码是***",
		"令牌为 ****", "myapi key = " + strings.Repeat("a", 4),
		"密码为" + strings.Repeat("假", 129), "密码：\"\"", "密码\n是aaaa",
	}
	for i, text := range negative {
		if len(scanCues(text)) != 0 {
			t.Errorf("negative cue case %d unexpectedly matched", i)
		}
	}
	s, err := New(Options{})
	if err != nil {
		t.Fatal("default scanner creation failed")
	}
	text := "验证码是" + strings.Repeat("0", 6) + "，密码为" + strings.Repeat("假", 4)
	masked, hits := s.Mask(text)
	if len(hits) != 2 || masked != "验证码是***，密码为***" {
		t.Fatal("explicit cues must mask with PII disabled")
	}
	second, hits := s.Mask(masked)
	if second != masked || len(hits) != 0 {
		t.Fatal("cue masking is not idempotent")
	}
}

func TestCueRuneLengthBounds(t *testing.T) {
	for _, n := range []int{4, 128} {
		if hits := scanCues("密码为" + strings.Repeat("假", n)); len(hits) != 1 {
			t.Errorf("rune length %d should match", n)
		}
	}
	for _, n := range []int{3, 129} {
		if hits := scanCues("密码为" + strings.Repeat("假", n)); len(hits) != 0 {
			t.Errorf("rune length %d should not match", n)
		}
	}
}

func TestUnsettledCueAllByteSplits(t *testing.T) {
	for _, label := range cueLabels {
		prefix := "日志 "
		for _, spacing := range []string{" ", "\u3000"} {
			body := label + spacing + "是" + spacing + "“" + strings.Repeat("假", 4)
			for split := 1; split <= len(body); split++ {
				if got := unsettledCueStart(prefix + body[:split]); got != len(prefix) {
					t.Errorf("label byte length %d split %d: frontier %d, want %d", len(label), split, got, len(prefix))
				}
			}
			if got := unsettledCueStart(prefix + body + "”"); got != -1 {
				t.Errorf("closed cue frontier %d, want -1", got)
			}
		}
	}
}

func TestUnsettledCueSettledAndLength(t *testing.T) {
	for i, text := range []string{"ordinary text", "错误代码是404", "密码是***", "密码是abc。", "api keX", "密码为" + strings.Repeat("假", 129)} {
		if got := unsettledCueStart(text); got != -1 {
			t.Errorf("settled case %d retained frontier %d", i, got)
		}
	}
	for _, n := range []int{0, 3, 4, 128} {
		if got := unsettledCueStart("密码为" + strings.Repeat("假", n)); got != 0 {
			t.Errorf("open value rune length %d lost cue frontier", n)
		}
	}
}
