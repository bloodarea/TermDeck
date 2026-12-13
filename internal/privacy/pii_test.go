// PII tests use synthetic fixtures and never print matched source text.
// 注意事项：遵循 AGENTS.md > skills/ > 文件头注释。
// 雷点：Failure messages must contain only case metadata, never detected values.
package privacy

import (
	"fmt"
	"strings"
	"testing"
)

func TestScanPIIEmail(t *testing.T) {
	for _, tc := range []struct {
		text string
		want int
	}{
		{"contact alice@example.com now", 1},
		{"alice+tag@sub.example.co", 1},
		{"alice@localhost", 0},
		{"git@host", 0},
		{"user@localhost", 0},
		{"git@host/user@localhost/file", 0},
		{"user@host/file", 0},
		{"alice@example.com.123", 0},
		{"alice@example", 0},
		{"alice@example.c", 0},
		{"alice@localhost.localdomain", 1},
		{"v1.2.3@example.com", 1},
		{"file@example.123", 0},
		{"data:alice@example.com", 0},
		{"data:text/plain,alice@example.com", 0},
	} {
		hits := hitsOf(scanPII(tc.text, false), KindEmail)
		if len(hits) != tc.want {
			t.Fatalf("email detector returned %d hits; want %d", len(hits), tc.want)
		}
	}
	long := make([]byte, 70)
	for i := range long {
		long[i] = 'a'
	}
	if len(hitsOf(scanPII(fmt.Sprintf("%s@example.com", long), false), KindEmail)) != 0 {
		t.Fatal("oversized email local part was accepted")
	}
}

func TestScanPIIPhone(t *testing.T) {
	for _, tc := range []struct {
		text string
		want int
	}{
		{"call 13800138000", 1},
		{"call +86 138-0013-8000", 1},
		{"8613800138000", 1},
		{"13800138000条", 0},
		{"13800138000毫秒", 0},
		{"x13800138000", 0},
		{"version 1.3.8", 0},
		{"phone +442079460018", 1},
		{"+442079460018", 0},
		{"hotel +442079460018", 0},
		{"电话 +442079460018元", 0},
		{"phone +442079460018元", 0},
	} {
		if got := len(hitsOf(scanPII(tc.text, false), KindPhone)); got != tc.want {
			t.Fatalf("phone detector returned %d hits; want %d", got, tc.want)
		}
	}
}

func TestScanPIIIDCardValidation(t *testing.T) {
	valid := makeValidIDCard("11010519900101001")
	if len(valid) != 18 {
		t.Fatal("test ID fixture malformed")
	}
	for _, tc := range []struct {
		text string
		want int
	}{
		{"id=" + valid, 1},
		{"身份证 " + valid, 1},
		{"110105199013010012", 0},
		{"110105199002300013", 0},
		{"110105199001010019", 0},
		{"身份证 110105199001010019", 1},
		{"001105199001010019", 0},
	} {
		if got := len(hitsOf(scanPII(tc.text, false), KindIDCard)); got != tc.want {
			t.Fatalf("ID detector returned %d hits; want %d", got, tc.want)
		}
	}
}

func TestScanPIIBankCard(t *testing.T) {
	valid := makeLuhn("411111111111111")
	if len(valid) != 16 {
		t.Fatal("test card fixture malformed")
	}
	for _, tc := range []struct {
		text string
		want int
	}{
		{"card " + valid, 1},
		{"card 4111 1111 1111 1111", 1},
		{"card 4111-1111-1111-1111", 1},
		{"card 4111111111111112", 0},
		{"timestamp 20261213123456", 0},
		{"id 110105199001010019", 0},
	} {
		if got := len(hitsOf(scanPII(tc.text, false), KindBankCard)); got != tc.want {
			t.Fatalf("bank-card detector returned %d hits; want %d", got, tc.want)
		}
	}
}

func TestScanPIIPersonNamesAreWarnOnly(t *testing.T) {
	if len(hitsOf(scanPII("客户张三已登记", false), KindPerson)) != 0 {
		t.Fatal("person-name detection ran while disabled")
	}
	for _, text := range []string{"客户张三已登记", "联系人欧阳娜娜", "王小明先生"} {
		hits := hitsOf(scanPII(text, true), KindPerson)
		if len(hits) == 0 {
			t.Fatal("expected contextual person-name candidate")
		}
		for _, h := range hits {
			if h.Action != Warn {
				t.Fatal("person-name hit must be warning-only")
			}
		}
	}
	for _, text := range []string{"黄绿色", "关键词匹配", "高富帅", "绿色方案", "客户黄绿色", "姓名关键词", "客户高富帅"} {
		if len(hitsOf(scanPII(text, true), KindPerson)) != 0 {
			t.Fatal("common word was classified as a person")
		}
	}
}

func TestScanPIISSHCommandTargetsAreNotEmails(t *testing.T) {
	for _, text := range []string{
		"git clone git@github.com:o/r.git",
		"ssh git@github.com",
		"git remote add origin git@gitlab.com:group/proj.git",
		"scp file user@example.com:/tmp",
	} {
		if len(hitsOf(scanPII(text, false), KindEmail)) != 0 {
			t.Fatal("SSH target was classified as email")
		}
	}
	if len(hitsOf(scanPII("echo contact test@example.com", false), KindEmail)) != 1 {
		t.Fatal("ordinary email was not detected")
	}
	if len(hitsOf(scanPII("git@example.com", false), KindEmail)) != 0 {
		t.Fatal("git local part was classified as email")
	}
}

func TestScanPIIPersonExpandedRoleCuesAndCopulas(t *testing.T) {
	for _, text := range []string{"负责人是张伟", "提交者为张伟", "提交者 李明", "作者：李明", "审核人是王小明", "审批人：张伟", "经办人是李明", "收件人：王小明", "医生张伟"} {
		if len(hitsOf(scanPII(text, true), KindPerson)) == 0 {
			t.Fatal("expanded person role cue was not detected")
		}
	}
	for _, text := range []string{"今天黄绿色很好看", "关键词很重要", "高富帅"} {
		if len(hitsOf(scanPII(text, true), KindPerson)) != 0 {
			t.Fatal("person anti-false-positive guard failed")
		}
	}
}

func TestScanPIIHitsUseSourceByteOffsets(t *testing.T) {
	text := "邮箱：alice@example.com"
	hits := hitsOf(scanPII(text, false), KindEmail)
	if len(hits) != 1 || text[hits[0].Start:hits[0].End] != "alice@example.com" {
		t.Fatal("PII hit did not preserve source byte interval")
	}
	if hits[0].Action != Mask {
		t.Fatal("structured PII must be mask action")
	}
}

func TestEmailURLsDoNotBreakStructure(t *testing.T) {
	s, err := New(Options{PII: true})
	if err != nil {
		t.Fatal("scanner initialization failed")
	}
	token := "ghp_" + strings.Repeat("a", 40)
	cases := []struct{ input, want string }{
		{"https://token123@github.com/o/r", "https://token123@github.com/o/r"},
		{"git clone https://" + token + "@github.com/example/repo.git", "git clone https://***@github.com/example/repo.git"},
		{"see test@example.com now", "see *** now"},
		{"http://host/path", "http://host/path"},
		{"a //b// c", "a //b// c"},
	}
	for i, tc := range cases {
		got, _ := s.Mask(tc.input)
		if got != tc.want {
			t.Fatalf("URL/email regression case %d output mismatch", i)
		}
		if i == 1 {
			t.Logf("URL output: %s", got)
		}
	}
}

func hitsOf(hits []Hit, kind Kind) []Hit {
	var result []Hit
	for _, h := range hits {
		if h.Kind == kind {
			result = append(result, h)
		}
	}
	return result
}

func makeValidIDCard(prefix string) string {
	weights := [...]int{7, 9, 10, 5, 8, 4, 2, 1, 6, 3, 7, 9, 10, 5, 8, 4, 2}
	checks := "10X98765432"
	sum := 0
	for i := range prefix {
		sum += int(prefix[i]-'0') * weights[i]
	}
	return prefix + string(checks[sum%11])
}
func makeLuhn(prefix string) string {
	for d := byte('0'); d <= '9'; d++ {
		candidate := prefix + string(d)
		if luhnValid(candidate) {
			return candidate
		}
	}
	return ""
}
