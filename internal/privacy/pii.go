// Structured PII detectors return byte ranges for masking or warning.
// 注意事项：遵循 AGENTS.md > skills/ > 文件头注释。
// 雷点：Keep every accepted pattern bounded and validate semantic checks before emitting a hit.
package privacy

import (
	"regexp"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

var (
	piiEmailRE    = regexp.MustCompile(`(?i)[a-z0-9._%+-]+@[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?(?:\.[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?)+`)
	piiMobileRE   = regexp.MustCompile(`(?:\+?86[ -]?)?1[3-9](?:[ -]?\d){9}`)
	piiIDRE       = regexp.MustCompile(`[1-9]\d{5}(?:19|20)\d{2}(?:0[1-9]|1[0-2])(?:0[1-9]|[12]\d|3[01])\d{3}[\dXx]`)
	piiBankRE     = regexp.MustCompile(`(?:\d[ -]?){15,18}\d`)
	piiIntlRE     = regexp.MustCompile(`\+[0-9](?:[0-9 -]{6,20}[0-9])`)
	piiHanSurname = newPIISurnames()
)

var piiNameCues = []string{"客户", "联系人", "负责人", "姓名", "我叫", "我是", "他是", "她是", "先生", "女士", "老师", "提交者", "作者", "审核人", "审批人", "经办人", "收件人", "发件人", "收货人", "申请人", "报告人", "同事", "朋友", "老板", "经理", "总监", "主任", "师傅", "医生", "律师", "教授", "博士", "同学", "同志", "尊敬的", "亲爱的", "致", "@"}
var piiNameReject = []string{"黄绿色", "关键词", "高富帅", "黄色", "绿色", "关键字"}
var piiPhoneContext = []string{"phone", "tel", "mobile", "电话", "手机号", "手机", "联系电话"}
var piiPhoneUnits = []string{"毫秒", "字节", "条", "个", "次", "元", "秒", "万", "亿"}

func scanPII(text string, personNames bool) []Hit {
	if text == "" {
		return nil
	}
	var hits []Hit
	add := func(kind Kind, start, end int, action Action) {
		if start >= 0 && end > start && end <= len(text) {
			hits = append(hits, Hit{Kind: kind, Start: start, End: end, Action: action})
		}
	}

	if strings.Contains(text, "@") {
		for _, r := range piiEmailRE.FindAllStringIndex(text, -1) {
			if isURLAuthorityCandidate(text, r[0], r[1]) || !validEmailBoundaries(text, r[0], r[1]) {
				continue
			}
			if isSSHStyleTarget(text, r[0], r[1]) {
				continue
			}
			if piiDataPrefix(text, r[0]) {
				continue
			}
			if wordBoundary(text, r[0], r[1]) && !emailNumericSuffix(text, r[1]) && validEmail(text[r[0]:r[1]]) {
				add(KindEmail, r[0], r[1], Mask)
			}
		}
	}
	if strings.ContainsAny(text, "1+8") {
		for _, r := range piiMobileRE.FindAllStringIndex(text, -1) {
			if !digitBoundary(text, r[0], r[1]) || followedByUnit(text, r[1]) {
				continue
			}
			add(KindPhone, r[0], r[1], Mask)
		}
		for _, r := range piiIntlRE.FindAllStringIndex(text, -1) {
			v := text[r[0]:r[1]]
			digits := countDigits(v)
			if digits < 8 || digits > 15 || !digitBoundary(text, r[0], r[1]) || followedByUnit(text, r[1]) || !hasPhoneContext(text, r[0], r[1]) {
				continue
			}
			add(KindPhone, r[0], r[1], Mask)
		}
	}
	if strings.ContainsAny(text, "0123456789") {
		for _, r := range piiIDRE.FindAllStringIndex(text, -1) {
			v := text[r[0]:r[1]]
			if digitBoundary(text, r[0], r[1]) && validIDCard(v, hasIDContext(text, r[0], r[1])) {
				add(KindIDCard, r[0], r[1], Mask)
			}
		}
		for _, r := range piiBankRE.FindAllStringIndex(text, -1) {
			v := text[r[0]:r[1]]
			if !digitBoundary(text, r[0], r[1]) || strings.Contains(v, "--") {
				continue
			}
			digits := onlyDigits(v)
			if len(digits) == 18 && plausibleIDShape(digits) {
				continue
			}
			if len(digits) >= 16 && len(digits) <= 19 && luhnValid(digits) {
				add(KindBankCard, r[0], r[1], Mask)
			}
		}
	}
	if personNames && hasAnyNameCue(text) {
		hits = append(hits, scanPersonNames(text)...)
	}
	return hits
}

func validEmailBoundaries(text string, start, end int) bool {
	if start >= end || text[start] == '@' || text[end-1] == '@' {
		return false
	}
	if start > 0 {
		b := text[start-1]
		if b == '@' || b == '/' || b == ':' {
			return false
		}
	}
	localAt := strings.IndexByte(text[start:end], '@')
	if localAt <= 0 || localAt+1 >= end-start {
		return false
	}
	beforeAt := text[start+localAt-1]
	if beforeAt == '/' || beforeAt == ':' || beforeAt == '@' || isSpace(beforeAt) {
		return false
	}
	if end < len(text) {
		b := text[end]
		if b == '@' || b == '/' && end+1 < len(text) && text[end+1] == '/' {
			return false
		}
	}
	return true
}

// isURLAuthorityCandidate prevents URL credentials from being classified as
// email addresses, so removing a credential never consumes URL delimiters.
func isURLAuthorityCandidate(text string, start, end int) bool {
	if start <= 0 {
		return false
	}
	colon := strings.LastIndex(text[:start], "://")
	if colon < 0 {
		return false
	}
	authorityStart := colon + 3
	for i := authorityStart; i < start; i++ {
		if isSpace(text[i]) || strings.ContainsRune("/?#@", rune(text[i])) {
			return false
		}
	}
	for i := end; i < len(text); i++ {
		if isSpace(text[i]) || strings.ContainsRune("/?#", rune(text[i])) {
			return true
		}
	}
	return true
}

func isSSHStyleTarget(text string, start, end int) bool {
	addr := text[start:end]
	at := strings.LastIndexByte(addr, '@')
	if at < 0 {
		return false
	}
	local := addr[:at]
	if strings.EqualFold(local, "git") {
		return true
	}
	if end >= len(text) || text[end] != ':' || end+1 >= len(text) {
		return false
	}
	lo := maxInt(0, start-160)
	context := strings.ToLower(text[lo:start])
	for _, command := range []string{"git clone", "git remote", "ssh ", "scp ", "rsync ", "sftp "} {
		if strings.Contains(context, command) {
			return true
		}
	}
	return false
}

func hasAnyNameCue(s string) bool {
	for _, cue := range piiNameCues {
		if strings.Contains(s, cue) {
			return true
		}
	}
	return false
}

func piiDataPrefix(s string, start int) bool {
	lo := maxInt(0, start-320)
	for i := start - 1; i >= lo; i-- {
		if isSpace(s[i]) {
			lo = i + 1
			break
		}
	}
	return strings.Contains(piiASCIILower(s[lo:start]), "data:")
}

func emailNumericSuffix(s string, end int) bool {
	if end+1 >= len(s) || s[end] != '.' || s[end+1] < '0' || s[end+1] > '9' {
		return false
	}
	for i := end + 1; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

func piiASCIILower(s string) string {
	b := []byte(s)
	for i, c := range b {
		if c >= 'A' && c <= 'Z' {
			b[i] = c + ('a' - 'A')
		}
	}
	return string(b)
}
func validEmail(s string) bool {
	if len(s) > 320 {
		return false
	}
	at := strings.LastIndexByte(s, '@')
	if at <= 0 || at > 64 || at == len(s)-1 || len(s)-at-1 > 253 {
		return false
	}
	domain := s[at+1:]
	if strings.EqualFold(domain, "localhost") || !strings.Contains(domain, ".") {
		return false
	}
	tld := domain[strings.LastIndexByte(domain, '.')+1:]
	if len(tld) < 2 {
		return false
	}
	for i := range tld {
		if !isAlpha(tld[i]) {
			return false
		}
	}
	return true
}

func plausibleIDShape(s string) bool {
	if len(s) != 18 || s[:2] == "00" {
		return false
	}
	t, err := time.Parse("20060102", s[6:14])
	return err == nil && t.Format("20060102") == s[6:14]
}

func digitBoundary(s string, a, b int) bool {
	return (a == 0 || !isWordByte(s[a-1])) && (b == len(s) || !isWordByte(s[b]))
}
func followedByUnit(s string, end int) bool {
	for _, unit := range piiPhoneUnits {
		if strings.HasPrefix(s[end:], unit) {
			return true
		}
	}
	return false
}
func countDigits(s string) int {
	n := 0
	for i := range s {
		if s[i] >= '0' && s[i] <= '9' {
			n++
		}
	}
	return n
}
func onlyDigits(s string) string {
	b := make([]byte, 0, len(s))
	for i := range s {
		if s[i] >= '0' && s[i] <= '9' {
			b = append(b, s[i])
		}
	}
	return string(b)
}
func hasPhoneContext(s string, a, b int) bool {
	lo, hi := a-24, b+24
	if lo < 0 {
		lo = 0
	}
	if hi > len(s) {
		hi = len(s)
	}
	window := piiASCIILower(s[lo:hi])
	for _, cue := range piiPhoneContext {
		for at := 0; at < len(window); {
			i := strings.Index(window[at:], cue)
			if i < 0 {
				break
			}
			i += at
			if !isAlpha(cue[0]) || wordBoundary(window, i, i+len(cue)) {
				return true
			}
			at = i + len(cue)
		}
	}
	return false
}
func hasIDContext(s string, a, b int) bool {
	lo, hi := a-12, b+12
	if lo < 0 {
		lo = 0
	}
	if hi > len(s) {
		hi = len(s)
	}
	return strings.Contains(s[lo:hi], "身份证") || strings.Contains(s[lo:hi], "证件号")
}

func validIDCard(s string, allowBadChecksum bool) bool {
	if len(s) != 18 || s[:2] == "00" {
		return false
	}
	date := s[6:14]
	t, err := time.Parse("20060102", date)
	if err != nil || t.Format("20060102") != date {
		return false
	}
	weights := [...]int{7, 9, 10, 5, 8, 4, 2, 1, 6, 3, 7, 9, 10, 5, 8, 4, 2}
	checks := "10X98765432"
	sum := 0
	for i := 0; i < 17; i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
		sum += int(s[i]-'0') * weights[i]
	}
	want := checks[sum%11]
	got := s[17]
	if got >= 'a' && got <= 'z' {
		got -= 'a' - 'A'
	}
	if got == want {
		return true
	}
	return allowBadChecksum
}
func luhnValid(s string) bool {
	sum, double := 0, false
	for i := len(s) - 1; i >= 0; i-- {
		n := int(s[i] - '0')
		if n < 0 || n > 9 {
			return false
		}
		if double {
			n *= 2
			if n > 9 {
				n -= 9
			}
		}
		sum += n
		double = !double
	}
	return len(s) >= 16 && sum%10 == 0
}

func scanPersonNames(s string) []Hit {
	var hits []Hit
	for p := 0; p < len(s); {
		r, width := utf8.DecodeRuneInString(s[p:])
		if !isHan(r) {
			p += width
			continue
		}
		// Bounded candidate lengths keep names in long Han runs linear.
		for n, q := 1, p; n <= 4 && q < len(s); n++ {
			rr, w := utf8.DecodeRuneInString(s[q:])
			if !isHan(rr) {
				break
			}
			q += w
			if n < 2 || !hasNameCue(s, p, q) || hasRejectedName(s[p:minInt(len(s), q+6)]) {
				continue
			}
			_, first := utf8.DecodeRuneInString(s[p:q])
			_, single := piiHanSurname[s[p:p+first]]
			compound := false
			if n >= 3 {
				_, second := utf8.DecodeRuneInString(s[p+first : q])
				_, compound = piiHanSurname[s[p:p+first+second]]
			}
			if single || compound {
				hits = append(hits, Hit{Kind: KindPerson, Start: p, End: q, Action: Warn})
			}
		}
		p += width
	}
	return hits
}
func isHan(r rune) bool { return unicode.Is(unicode.Han, r) }
func hasNameCue(s string, a, b int) bool {
	lo, hi := maxInt(0, a-24), minInt(len(s), b+24)
	before := strings.TrimRight(s[lo:a], " :：=\t\"'，,")
	after := strings.TrimLeft(s[b:hi], " :：=\t\"'，,")
	before = strings.TrimSuffix(strings.TrimSuffix(before, "是"), "为")
	for _, cue := range piiNameCues {
		if strings.HasSuffix(before, cue) || strings.HasPrefix(after, cue) {
			return true
		}
	}
	return false
}
func hasRejectedName(s string) bool {
	for _, x := range piiNameReject {
		if strings.Contains(s, x) {
			return true
		}
	}
	return false
}
func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}
func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}

func newPIISurnames() map[string]struct{} {
	m := make(map[string]struct{})
	for _, r := range "赵钱孙李周吴郑王冯陈褚卫蒋沈韩杨朱秦尤许何吕施张孔曹严华金魏陶姜戚谢邹喻柏水窦章云苏潘葛奚范彭郎鲁韦昌马苗凤花方俞任袁柳鲍史唐费廉岑薛雷贺倪汤滕殷罗毕郝邬安常乐于时傅皮卞齐康伍余元卜顾孟平黄和穆萧尹姚邵湛汪祁毛禹狄米贝明臧计伏成戴谈宋茅庞熊纪舒屈项祝董梁杜阮蓝闵席季麻强贾路娄危江童颜郭梅盛林刁钟徐邱骆高夏蔡田樊胡凌霍虞万支柯管卢莫经房裘缪干解应宗丁宣贲邓郁单杭洪包诸左石崔吉钮龚程嵇邢裴陆荣翁荀羊惠甄曲家封芮羿储靳井段富巫乌焦巴弓牧山谷车侯全班仰秋仲伊宫宁仇栾暴甘厉戎祖武符刘景詹束龙叶幸司韶黎薄印宿白怀蒲从鄂索咸籍赖卓蔺屠蒙池乔阴胥能苍双闻莘党翟谭贡劳姬申扶堵冉宰雍桑桂濮牛寿通边扈燕冀浦尚农温别庄晏柴瞿阎充慕连茹习宦艾鱼容向古易慎戈廖庾终暨居衡步都耿满弘匡国文寇广禄阙东欧沃利越隆师巩聂晁勾敖融冷辛阚那简饶空曾沙养鞠须丰巢关相查后荆红游竺权盖益桓公" {
		m[string(r)] = struct{}{}
	}
	for _, s := range strings.Fields("欧阳 司马 上官 诸葛 夏侯 东方 皇甫 尉迟 公孙 慕容 令狐 宇文 司徒 司空 轩辕 钟离 长孙 南宫 端木 澹台 闻人 赫连 申屠 百里 西门 拓跋") {
		m[s] = struct{}{}
	}
	return m
}
