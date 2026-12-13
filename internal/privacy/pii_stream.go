// PII frontier retains bounded structured candidates and their nearby context.
// 注意事项：遵循 AGENTS.md > skills/ > 文件头注释。
// 雷点：保留值前的上下文字节，不能只保留尚未完整的数字或邮箱。
package privacy

func isPIIKind(k Kind) bool {
	return k == KindEmail || k == KindPhone || k == KindIDCard || k == KindBankCard || k == KindPerson
}

func cueSafeCut(text string, cut int) int {
	start := cut - 640
	if start < 0 {
		start = 0
	}
	for i := start; i < cut; i++ {
		if !cueMarkerByte(text[i]) {
			continue
		}
		for _, label := range cueLabels {
			r := parseCue(text, i, label)
			if r.valid && r.end > cut {
				return i
			}
		}
	}
	return cut
}

func unsettledPIIStart(text string) int {
	// Structured PII candidates are bounded to a few hundred bytes. Keep a
	// context window before a trailing candidate; Stream already holds 512
	// bytes for partial UTF-8 and short candidates that do not reach this window.
	start := len(text)
	for start > 0 {
		c := text[start-1]
		if !(isAlphaNum(c) || c == '_' || c == '.' || c == '@' || c == '+' || c == '-' || c == ' ' || c == '\t') {
			break
		}
		start--
		if len(text)-start > 512 {
			return -1
		}
	}
	if start == len(text) {
		return -1
	}
	if start > 350 {
		start -= 350
	} else {
		start = 0
	}
	for start > 0 && text[start]&0xC0 == 0x80 {
		start--
	}
	return start
}
