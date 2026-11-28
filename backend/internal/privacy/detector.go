package privacy

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"bryfo/internal/netguard"
)

// Span 表示在输入文本中检测到的一个敏感数据区间（Start/End 为字节偏移）。
type Span struct {
	Kind     string
	RuleID   string
	RuleName string
	Start    int
	End      int
	Text     string
	HighRisk bool
}

// Detector 隐私检测扩展接口（支持内置规则检测器与二期可选本地 ONNX/NER 侧车检测器）。
type Detector interface {
	Name() string
	Detect(ctx context.Context, text string) ([]Span, error)
}

var (
	reEmail = regexp.MustCompile(`[a-zA-Z0-9._%+\-]{1,64}@[a-zA-Z0-9.-]+\.[a-zA-Z]{2,24}`)

	// 中国大陆手机号（含可选 +86 前缀与常见空格/短横线分隔）
	reCNPhone = regexp.MustCompile(`(?:\+?86[\s\-]?)?1[3-9]\d(?:[\s\-]?\d{4}){2}`)
	// 国际 E.164 号码
	reE164Phone = regexp.MustCompile(`\+[1-9]\d{0,2}(?:[\s\-]?\(?\d{1,4}\)?){1,4}[\s\-]?\d{2,6}`)

	// 18 位中国居民身份证候选
	reIDCard = regexp.MustCompile(`[1-9]\d{5}(?:19|20)\d{2}(?:0[1-9]|1[0-2])(?:0[1-9]|[12]\d|3[01])\d{3}[\dXx]`)

	// 13-19 位银行卡候选（支持空格或短横线分隔）
	reBankCard = regexp.MustCompile(`\d(?:[ -]?\d){12,18}`)

	// OTP 上下文关键词（中英文，含防钓鱼码）与 4-8 位数字及分组验证码（如 482-910 / 482 910）候选
	reOTPKeyword       = regexp.MustCompile(`(?i)(?:验证码|校验码|安全码|防钓鱼码|动态密码|动态口令|一次性密码|登录码|确认码|\bverification\s+code\b|\bsecurity\s+code\b|\banti-?phishing\s+code\b|\bone-?time(?:\s+(?:password|passcode|code))?\b|\botp\b|\bpasscode\b|\bauth(?:entication)?\s+code\b|\blogin\s+code\b|\bconfirmation\s+code\b|\bverify\s+code\b|\b(?:2fa|mfa)\s+code\b)`)
	rePINKeyword       = regexp.MustCompile(`(?:\bPIN\b(?:\s*(?:code|number|码))?|(?i:\bpin\s*(?:code|number)\b|\bpin\s*[:：=]|pin\s*码))`)
	reOTPActionSubject = regexp.MustCompile(`(?:使用|输入)\s*(\d{4,8})\s*(?:设置|验证|确认|绑定|登录|完成)`)
	reOTPDigits        = regexp.MustCompile(`\d{3}[ -]\d{3}|\d{4,8}`)

	// SECRET 规则组
	rePEMKey         = regexp.MustCompile(`-----BEGIN [A-Z0-9 ]*PRIVATE KEY-----[\s\S]{16,}?-----END [A-Z0-9 ]*PRIVATE KEY-----`)
	reConnString     = regexp.MustCompile(`(?i)\b(?:postgres(?:ql)?|mysql|mariadb|mongodb(?:\+srv)?|redis|rediss|amqp|amqps)://[^\s:@/"'<>]+:[^\s@/"'<>]+@[^\s"'<>]+`)
	reJWT            = regexp.MustCompile(`eyJ[A-Za-z0-9_\-]{8,}\.eyJ[A-Za-z0-9_\-]{8,}\.[A-Za-z0-9_\-]{8,}`)
	reKnownKey       = regexp.MustCompile(`(?:sk-proj-[A-Za-z0-9_\-]{16,}|sk-ant-api\d+-[A-Za-z0-9_\-]{16,}|sk-or-v1-[A-Za-z0-9]{20,}|sk-(?:live|test)_[A-Za-z0-9]{16,}|sk-[A-Za-z0-9_\-]{20,}|(?:ghp|gho|ghu|ghs|ghr)_[A-Za-z0-9]{20,}|github_pat_[A-Za-z0-9_]{22,}|(?:AKIA|ASIA)[0-9A-Z]{16}|xox[baprs]-[A-Za-z0-9\-]{16,}|glpat-[A-Za-z0-9_\-]{16,}|AIza[0-9A-Za-z_\-]{30,}|SG\.[A-Za-z0-9_\-]{16,}\.[A-Za-z0-9_\-]{16,}|(?:re|hf)_[A-Za-z0-9_]{20,}|(?:pk|rk)_(?:live|test)_[A-Za-z0-9]{20,})`)
	reBearer         = regexp.MustCompile(`(?i)\bBearer\s+([A-Za-z0-9._~+/=\-]{20,})`)
	reAssignSec      = regexp.MustCompile(`(?i)\b(?:api[_-]?key|api[_-]?secret|access[_-]?token|secret[_-]?key|client[_-]?secret|auth[_-]?token)\s*[:=]\s*["']?([A-Za-z0-9_\-+/=]{20,})["']?`)
	reAssignPassword = regexp.MustCompile(`(?i)(?:\b(?:password|passwd|pwd|passphrase|passcode)\b|密码|口令)\s*([:=：])\s*(?:"([^"\r\n]{6,64})"|'([^'\r\n]{6,64})'|([^\s"'<>,;，；。]{6,64}))`)

	// IPv4 与 IPv6 候选（支持任意位置的 :: 压缩与 IPv4-mapped IPv6，交由 netip.ParseAddr 强校验）
	reIPv4 = regexp.MustCompile(`(?:25[0-5]|2[0-4]\d|1\d\d|[1-9]?\d)(?:\.(?:25[0-5]|2[0-4]\d|1\d\d|[1-9]?\d)){3}`)
	reIPv6 = regexp.MustCompile(`[0-9a-fA-F:]*:[0-9a-fA-F:]*:[0-9a-fA-F:]*(?:\.(?:25[0-5]|2[0-4]\d|1\d\d|[1-9]?\d)){0,3}`)

	versionContextMarkers = []string{
		"version ", "version:", "ver ", "ver.", "release ", "build ",
		"chrome/", "safari/", "firefox/", "mozilla/", "webkit/", "edge/", "node/", "go/",
	}
)

type compiledCustomRule struct {
	rule Rule
	re   *regexp.Regexp
}

type RuleDetector struct {
	enabledBuiltins map[string]Rule
	customRules     []compiledCustomRule
}

func NewRuleDetector(cfg *Config) (*RuleDetector, error) {
	norm, err := NormalizeAndValidate(cfg)
	if err != nil {
		return nil, err
	}
	rd := &RuleDetector{
		enabledBuiltins: make(map[string]Rule),
		customRules:     make([]compiledCustomRule, 0),
	}
	for _, r := range norm.Rules {
		if !r.Enabled {
			continue
		}
		if r.Builtin {
			rd.enabledBuiltins[r.ID] = r
		} else {
			re, err := regexp.Compile(r.Pattern)
			if err != nil {
				return nil, fmt.Errorf("compile custom rule %q: %w", r.ID, err)
			}
			rd.customRules = append(rd.customRules, compiledCustomRule{rule: r, re: re})
		}
	}
	return rd, nil
}

func (d *RuleDetector) Name() string { return "builtin_and_custom_rules" }

func (d *RuleDetector) Detect(_ context.Context, text string) ([]Span, error) {
	if text == "" {
		return nil, nil
	}
	var spans []Span

	if r, ok := d.enabledBuiltins["builtin_secret"]; ok {
		spans = append(spans, detectSecrets(text, r)...)
	}
	if r, ok := d.enabledBuiltins["builtin_id_card"]; ok {
		spans = append(spans, detectIDCards(text, r)...)
	}
	if r, ok := d.enabledBuiltins["builtin_bank_card"]; ok {
		spans = append(spans, detectBankCards(text, r)...)
	}
	if r, ok := d.enabledBuiltins["builtin_email"]; ok {
		spans = append(spans, detectEmails(text, r)...)
	}
	if r, ok := d.enabledBuiltins["builtin_phone"]; ok {
		spans = append(spans, detectPhones(text, r)...)
	}
	if r, ok := d.enabledBuiltins["builtin_ip"]; ok {
		spans = append(spans, detectIPs(text, r)...)
	}
	if r, ok := d.enabledBuiltins["builtin_otp"]; ok {
		spans = append(spans, detectOTPs(text, r)...)
	}

	for _, cr := range d.customRules {
		locs := cr.re.FindAllStringIndex(text, -1)
		for _, loc := range locs {
			if loc[1] <= loc[0] {
				continue
			}
			spans = append(spans, Span{
				Kind:     cr.rule.Kind,
				RuleID:   cr.rule.ID,
				RuleName: cr.rule.Name,
				Start:    loc[0],
				End:      loc[1],
				Text:     text[loc[0]:loc[1]],
				HighRisk: cr.rule.HighRisk,
			})
		}
	}
	return spans, nil
}

func detectEmails(text string, r Rule) []Span {
	locs := reEmail.FindAllStringIndex(text, -1)
	out := make([]Span, 0, len(locs))
	for _, loc := range locs {
		start, end := loc[0], loc[1]
		if start > 0 && isEmailLocalChar(text[start-1]) {
			continue
		}
		if end < len(text) && (isASCIIAlnum(text[end]) || text[end] == '-') {
			continue
		}
		val := text[start:end]
		if !ValidateEmail(val) {
			continue
		}
		out = append(out, Span{
			Kind: r.Kind, RuleID: r.ID, RuleName: r.Name,
			Start: start, End: end, Text: val, HighRisk: r.HighRisk,
		})
	}
	return out
}

func detectIDCards(text string, r Rule) []Span {
	locs := reIDCard.FindAllStringIndex(text, -1)
	out := make([]Span, 0, len(locs))
	for _, loc := range locs {
		start, end := loc[0], loc[1]
		if start > 0 && isASCIIAlnum(text[start-1]) {
			continue
		}
		if end < len(text) && isASCIIAlnum(text[end]) {
			continue
		}
		val := text[start:end]
		if !ValidateChineseIDCard(val) {
			continue
		}
		out = append(out, Span{
			Kind: r.Kind, RuleID: r.ID, RuleName: r.Name,
			Start: start, End: end, Text: val, HighRisk: r.HighRisk,
		})
	}
	return out
}

func detectBankCards(text string, r Rule) []Span {
	locs := reBankCard.FindAllStringIndex(text, -1)
	out := make([]Span, 0, len(locs))
	for _, loc := range locs {
		start, end := loc[0], loc[1]
		if start > 0 && (isASCIIAlnum(text[start-1]) || text[start-1] == '.' || text[start-1] == '+') {
			continue
		}
		if end < len(text) && (isASCIIAlnum(text[end]) || text[end] == '.') {
			continue
		}
		val := text[start:end]
		if !ValidateBankCardFormat(val) {
			continue
		}
		out = append(out, Span{
			Kind: r.Kind, RuleID: r.ID, RuleName: r.Name,
			Start: start, End: end, Text: val, HighRisk: r.HighRisk,
		})
	}
	return out
}

func detectPhones(text string, r Rule) []Span {
	var out []Span

	// 1. 国际 E.164 号码
	for _, loc := range reE164Phone.FindAllStringIndex(text, -1) {
		start, end := loc[0], loc[1]
		val := strings.TrimRight(text[start:end], " -")
		end = start + len(val)
		if start > 0 && isASCIIAlnum(text[start-1]) {
			continue
		}
		if end < len(text) && isASCIIAlnum(text[end]) {
			continue
		}
		if !ValidateE164Phone(val) {
			continue
		}
		out = append(out, Span{
			Kind: r.Kind, RuleID: r.ID, RuleName: r.Name,
			Start: start, End: end, Text: val, HighRisk: r.HighRisk,
		})
	}

	// 2. 中国大陆 11 位手机号
	for _, loc := range reCNPhone.FindAllStringIndex(text, -1) {
		start, end := loc[0], loc[1]
		if start > 0 && (isASCIIAlnum(text[start-1]) || text[start-1] == '.') {
			continue
		}
		if end < len(text) && (isASCIIAlnum(text[end]) || text[end] == '.') {
			continue
		}
		val := text[start:end]
		digits := extractDigits(val)
		if strings.HasPrefix(digits, "86") && len(digits) == 13 {
			digits = digits[2:]
		}
		if len(digits) != 11 || digits[0] != '1' || digits[1] < '3' || digits[1] > '9' {
			continue
		}
		out = append(out, Span{
			Kind: r.Kind, RuleID: r.ID, RuleName: r.Name,
			Start: start, End: end, Text: val, HighRisk: r.HighRisk,
		})
	}
	return out
}

func detectSecrets(text string, r Rule) []Span {
	var out []Span
	add := func(start, end int) {
		out = append(out, Span{
			Kind: r.Kind, RuleID: r.ID, RuleName: r.Name,
			Start: start, End: end, Text: text[start:end], HighRisk: r.HighRisk,
		})
	}

	// 1. PEM 私钥块
	for _, loc := range rePEMKey.FindAllStringIndex(text, -1) {
		add(loc[0], loc[1])
	}
	// 2. 带密码的数据库连接串
	for _, loc := range reConnString.FindAllStringIndex(text, -1) {
		val := strings.TrimRight(text[loc[0]:loc[1]], ".,;)")
		if len(val) > 0 {
			add(loc[0], loc[0]+len(val))
		}
	}
	// 3. JWT
	for _, loc := range reJWT.FindAllStringIndex(text, -1) {
		start, end := loc[0], loc[1]
		if start > 0 && isTokenChar(text[start-1]) {
			continue
		}
		if end < len(text) && isTokenChar(text[end]) {
			continue
		}
		if ValidateJWT(text[start:end]) {
			add(start, end)
		}
	}
	// 4. 知名厂商前缀 API Key（配合香农熵校验排除全重复占位示例）
	for _, loc := range reKnownKey.FindAllStringIndex(text, -1) {
		start, end := loc[0], loc[1]
		if start > 0 && isTokenChar(text[start-1]) {
			continue
		}
		if end < len(text) && isTokenChar(text[end]) {
			continue
		}
		val := text[start:end]
		payload := stripKnownSecretPrefix(val)
		if ShannonEntropy(payload) < 2.5 {
			continue
		}
		add(start, end)
	}
	// 5. Bearer Token（仅捕获 Token 本体，高熵校验）
	for _, m := range reBearer.FindAllStringSubmatchIndex(text, -1) {
		if len(m) < 4 {
			continue
		}
		start, end := m[2], m[3]
		val := text[start:end]
		if ShannonEntropy(val) < 3.2 {
			continue
		}
		add(start, end)
	}
	// 6. 显式密钥赋值语句（api_key=... 等，高熵校验）
	for _, m := range reAssignSec.FindAllStringSubmatchIndex(text, -1) {
		if len(m) < 4 {
			continue
		}
		start, end := m[2], m[3]
		val := text[start:end]
		if ShannonEntropy(val) < 3.4 {
			continue
		}
		add(start, end)
	}
	// 7. 显式密码/口令赋值语句（password= / passcode: / 密码：等，排除 OTP 语境与占位掩码）
	for _, m := range reAssignPassword.FindAllStringSubmatchIndex(text, -1) {
		if len(m) < 10 {
			continue
		}
		sep := ""
		if m[2] >= 0 && m[3] > m[2] {
			sep = text[m[2]:m[3]]
		}
		start, end, quoted := -1, -1, false
		switch {
		case m[4] >= 0 && m[5] > m[4]:
			start, end, quoted = m[4], m[5], true
		case m[6] >= 0 && m[7] > m[6]:
			start, end, quoted = m[6], m[7], true
		case m[8] >= 0 && m[9] > m[8]:
			start, end = m[8], m[9]
		}
		if start < 0 || end <= start {
			continue
		}
		val := text[start:end]
		if isDummyPasswordValue(val) {
			continue
		}
		ctxStart := rewindBytesUTF8(text, m[0], 12)
		if reOTPKeyword.MatchString(text[ctxStart:start]) && isOTPCandidateValue(val) {
			continue
		}
		if !quoted && sep != "=" && !hasPasswordComplexity(val) {
			continue
		}
		add(start, end)
	}
	return out
}

func isDummyPasswordValue(s string) bool {
	if s == "" || strings.Contains(s, "***") || strings.Contains(s, "•••") {
		return true
	}
	allSame := true
	for i := 1; i < len(s); i++ {
		if s[i] != s[0] {
			allSame = false
			break
		}
	}
	if allSame {
		return true
	}
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "password", "passwd", "passcode", "secret", "changeme", "redacted",
		"masked", "placeholder", "required", "optional", "none", "null",
		"undefined", "example", "sample", "your_password", "your-password":
		return true
	}
	return false
}

func isOTPCandidateValue(s string) bool {
	return isShortPureDigits(s) || isGroupedSixDigits(s)
}

func hasPasswordComplexity(s string) bool {
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c < 'a' || c > 'z' {
			return true
		}
	}
	return false
}

func detectIPs(text string, r Rule) []Span {
	var out []Span

	// IPv4
	for _, loc := range reIPv4.FindAllStringIndex(text, -1) {
		start, end := loc[0], loc[1]
		if start > 0 && (isASCIIAlnum(text[start-1]) || text[start-1] == '.' || text[start-1] == '-' || text[start-1] == '_') {
			continue
		}
		if end < len(text) && (isASCIIAlnum(text[end]) || text[end] == '.') {
			continue
		}
		// 排除常见版本号前缀上下文
		ctxStart := start - 20
		if ctxStart < 0 {
			ctxStart = 0
		}
		prefixLower := strings.ToLower(text[ctxStart:start])
		isVer := false
		for _, marker := range versionContextMarkers {
			if strings.HasSuffix(prefixLower, marker) || strings.Contains(prefixLower, marker) && len(strings.TrimSpace(prefixLower[strings.LastIndex(prefixLower, marker)+len(marker):])) == 0 {
				isVer = true
				break
			}
		}
		if isVer {
			continue
		}
		val := text[start:end]
		if !ValidateIPv4(val) {
			continue
		}
		out = append(out, Span{
			Kind: r.Kind, RuleID: r.ID, RuleName: r.Name,
			Start: start, End: end, Text: val, HighRisk: r.HighRisk,
		})
	}

	// IPv6
	for _, loc := range reIPv6.FindAllStringIndex(text, -1) {
		start, end := loc[0], loc[1]
		val := text[start:end]
		trimmedColon := false
		// 若末尾带单个冒号（如 "2001:db8::1: 描述"）且非 "::" 结尾，去掉分隔冒号
		if strings.HasSuffix(val, ":") && !strings.HasSuffix(val, "::") {
			val = strings.TrimSuffix(val, ":")
			end = start + len(val)
			trimmedColon = true
		}
		if start > 0 && (isASCIIAlnum(text[start-1]) || text[start-1] == ':') {
			continue
		}
		if end < len(text) && (isASCIIAlnum(text[end]) || (!trimmedColon && text[end] == ':')) {
			continue
		}
		if !ValidateIPv6(val) {
			continue
		}
		out = append(out, Span{
			Kind: r.Kind, RuleID: r.ID, RuleName: r.Name,
			Start: start, End: end, Text: val, HighRisk: r.HighRisk,
		})
	}
	return out
}

// detectOTPs 仅在邻近上下文命中验证码关键词（或明确 PIN / 动作型验证码句式）时提取 4-8 位数字或分组 6 位验证码（如 482-910），绝不误伤年份、日期或金额。
func detectOTPs(text string, r Rule) []Span {
	kwLocs := reOTPKeyword.FindAllStringIndex(text, -1)
	if pinLocs := rePINKeyword.FindAllStringIndex(text, -1); len(pinLocs) > 0 {
		kwLocs = append(kwLocs, pinLocs...)
	}

	seen := make(map[int]struct{})
	var out []Span

	// 捕获标题常见无“验证码”字样的句式，如「使用 512841 设置辅助邮箱」
	for _, m := range reOTPActionSubject.FindAllStringSubmatchIndex(text, -1) {
		if len(m) < 4 || m[2] < 0 || m[3] <= m[2] {
			continue
		}
		cand := text[m[2]:m[3]]
		if len(cand) == 4 && (strings.HasPrefix(cand, "19") || strings.HasPrefix(cand, "20")) {
			continue
		}
		seen[m[2]] = struct{}{}
		out = append(out, Span{
			Kind: r.Kind, RuleID: r.ID, RuleName: r.Name,
			Start: m[2], End: m[3], Text: cand, HighRisk: r.HighRisk,
		})
	}

	if len(kwLocs) == 0 {
		return out
	}

	for _, kw := range kwLocs {
		// 优先在关键词之后 80 字节（含中文约 35-48 字符）内寻找最近的有效 OTP
		afterEnd := advanceBytesUTF8(text, kw[1], 80)
		bestStart, bestEnd := findClosestValidOTP(text, kw[1], afterEnd, true)
		if bestStart < 0 {
			// 次选在关键词之前 48 字节内寻找（例如 "482910 is your verification code"）
			beforeStart := rewindBytesUTF8(text, kw[0], 48)
			bestStart, bestEnd = findClosestValidOTP(text, beforeStart, kw[0], false)
		}
		if bestStart < 0 {
			continue
		}
		if _, dup := seen[bestStart]; dup {
			continue
		}
		seen[bestStart] = struct{}{}
		out = append(out, Span{
			Kind: r.Kind, RuleID: r.ID, RuleName: r.Name,
			Start: bestStart, End: bestEnd, Text: text[bestStart:bestEnd], HighRisk: r.HighRisk,
		})
	}
	return out
}

func findClosestValidOTP(text string, winStart, winEnd int, preferFirst bool) (int, int) {
	if winEnd <= winStart {
		return -1, -1
	}
	sub := text[winStart:winEnd]
	locs := reOTPDigits.FindAllStringIndex(sub, -1)
	if len(locs) == 0 {
		return -1, -1
	}
	checkCandidate := func(relStart, relEnd int) bool {
		absStart := winStart + relStart
		absEnd := winStart + relEnd
		// 不能嵌入在更长数字或字母串内
		if absStart > 0 && (isASCIIAlnum(text[absStart-1]) || text[absStart-1] == '.' || text[absStart-1] == '$') {
			return false
		}
		// 检查前一个 UTF-8 rune 是否为货币符号 ¥ / ￥ / € / £
		if absStart > 0 {
			prevRune, _ := utf8.DecodeLastRuneInString(text[:absStart])
			if prevRune == '¥' || prevRune == '￥' || prevRune == '€' || prevRune == '£' {
				return false
			}
		}
		// 排除日期的一部分（如 2026-11-25 或 2026/11/25）
		if absStart > 1 && (text[absStart-1] == '-' || text[absStart-1] == '/') && isASCIIDigit(text[absStart-2]) {
			return false
		}
		if absEnd+1 < len(text) && (text[absEnd] == '-' || text[absEnd] == '/') && isASCIIDigit(text[absEnd+1]) {
			return false
		}
		if absEnd < len(text) && (isASCIIAlnum(text[absEnd]) || text[absEnd] == '.' || text[absEnd] == '%') {
			return false
		}
		// 排除紧跟“年 / 元 / 块 / 美元 / 分钟”等量词的年份/金额
		if absEnd < len(text) {
			tail := strings.TrimLeft(text[absEnd:], " ")
			for _, badSuffix := range []string{"年", "元", "块", "美元", "人民币", "RMB", "USD", "CNY", "EUR", "分钟", "小时", "秒", "天"} {
				if strings.HasPrefix(tail, badSuffix) {
					return false
				}
			}
		}
		// 排除紧接在 RMB/USD/CNY 之后的金额
		if absStart > 0 {
			head := strings.TrimRight(text[:absStart], " :：")
			upperHead := strings.ToUpper(head)
			for _, badPrefix := range []string{"RMB", "USD", "CNY", "EUR", "金额", "人民币", "合计", "总计"} {
				if strings.HasSuffix(upperHead, badPrefix) {
					return false
				}
			}
		}
		return true
	}

	if preferFirst {
		for _, loc := range locs {
			if checkCandidate(loc[0], loc[1]) {
				return winStart + loc[0], winStart + loc[1]
			}
		}
	} else {
		for i := len(locs) - 1; i >= 0; i-- {
			if checkCandidate(locs[i][0], locs[i][1]) {
				return winStart + locs[i][0], winStart + locs[i][1]
			}
		}
	}
	return -1, -1
}

func advanceBytesUTF8(s string, pos, maxBytes int) int {
	end := pos + maxBytes
	if end >= len(s) {
		return len(s)
	}
	for end < len(s) && !utf8.RuneStart(s[end]) {
		end++
	}
	return end
}

func rewindBytesUTF8(s string, pos, maxBytes int) int {
	start := pos - maxBytes
	if start <= 0 {
		return 0
	}
	for start > 0 && !utf8.RuneStart(s[start]) {
		start--
	}
	return start
}

func isASCIIDigit(b byte) bool {
	return b >= '0' && b <= '9'
}

func isASCIIAlnum(b byte) bool {
	return (b >= '0' && b <= '9') || (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z')
}

func isEmailLocalChar(b byte) bool {
	return isASCIIAlnum(b) || b == '.' || b == '_' || b == '%' || b == '+' || b == '-'
}

func isTokenChar(b byte) bool {
	return isASCIIAlnum(b) || b == '_' || b == '-'
}

func kindPriority(kind string) int {
	switch kind {
	case KindSecret:
		return 100
	case KindIDCard:
		return 90
	case KindBankCard:
		return 80
	case KindEmail:
		return 70
	case KindPhone:
		return 60
	case KindIP:
		return 50
	case KindOTP:
		return 40
	default:
		return 30
	}
}

// resolveOverlaps 对所有检测器产出的候选区间按起点升序、长度降序、优先级降序去重合并为无重叠区间列表。
func resolveOverlaps(spans []Span) []Span {
	if len(spans) <= 1 {
		return spans
	}
	cp := append([]Span{}, spans...)
	sort.Slice(cp, func(i, j int) bool {
		if cp[i].Start != cp[j].Start {
			return cp[i].Start < cp[j].Start
		}
		if cp[i].End != cp[j].End {
			return cp[i].End > cp[j].End
		}
		pi, pj := kindPriority(cp[i].Kind), kindPriority(cp[j].Kind)
		if pi != pj {
			return pi > pj
		}
		return cp[i].RuleID < cp[j].RuleID
	})

	out := make([]Span, 0, len(cp))
	lastEnd := -1
	for _, sp := range cp {
		if sp.Start < lastEnd {
			continue
		}
		out = append(out, sp)
		lastEnd = sp.End
	}
	return out
}

// HTTPNERDetector 是可选的本地 ONNX/NER 侧车 HTTP 检测器（[9.4 P2]）。
// 仅在 Config.NEREndpoint 非空时启用；默认 fail-open（超时或异常不影响主流程）。
type HTTPNERDetector struct {
	endpoint string
	client   *http.Client
}

// NewHTTPNERDetector 构建 NER 侧车 HTTP 检测器（默认 allowPrivate=false 严格拦截内网与云元数据地址；在 self_hosted 模式下可显式传入 allowPrivate=true 连接本机回环侧车）。
func NewHTTPNERDetector(endpoint string, allowPrivate ...bool) *HTTPNERDetector {
	allow := len(allowPrivate) > 0 && allowPrivate[0]
	return NewHTTPNERDetectorWithPolicy(endpoint, allow)
}

// NewHTTPNERDetectorWithPolicy 构建可选放行私网的 NER 侧车 HTTP 检测器（默认通过 netguard.NewSafeHTTPClient 拦截私网与云元数据地址）。
func NewHTTPNERDetectorWithPolicy(endpoint string, allowPrivate bool) *HTTPNERDetector {
	return &HTTPNERDetector{
		endpoint: strings.TrimSpace(endpoint),
		client:   netguard.NewSafeHTTPClient(2*time.Second, allowPrivate, 2),
	}
}

// NewHTTPNERDetectorWithClient 使用自定义 *http.Client 构建 NER 侧车检测器。
func NewHTTPNERDetectorWithClient(endpoint string, client *http.Client) *HTTPNERDetector {
	if client == nil {
		return NewHTTPNERDetector(endpoint)
	}
	return &HTTPNERDetector{
		endpoint: strings.TrimSpace(endpoint),
		client:   client,
	}
}

func (d *HTTPNERDetector) Name() string { return "http_ner_sidecar" }

type nerEntity struct {
	Kind     string `json:"kind"`
	Label    string `json:"label"`
	Start    int    `json:"start"` // rune offset (or byte offset if text matches)
	End      int    `json:"end"`
	Text     string `json:"text"`
	HighRisk bool   `json:"high_risk"`
}

func (d *HTTPNERDetector) Detect(ctx context.Context, text string) ([]Span, error) {
	if d.endpoint == "" || strings.TrimSpace(text) == "" {
		return nil, nil
	}
	payload, err := json.Marshal(map[string]string{"text": text})
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, d.endpoint, bytes.NewReader(payload))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := d.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("ner sidecar HTTP %d", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
	if err != nil {
		return nil, err
	}
	var parsed struct {
		Entities []nerEntity `json:"entities"`
	}
	if err := json.Unmarshal(body, &parsed); err != nil {
		return nil, err
	}

	runeOffsets := buildRuneByteOffsets(text)
	out := make([]Span, 0, len(parsed.Entities))
	for _, ent := range parsed.Entities {
		kind := ent.Kind
		if kind == "" {
			kind = ent.Label
		}
		kind = normalizeKind(kind)
		startByte, endByte := -1, -1
		// 优先尝试按字节偏移校验文本匹配，再按 rune 偏移映射
		if ent.Start >= 0 && ent.End > ent.Start && ent.End <= len(text) && (ent.Text == "" || text[ent.Start:ent.End] == ent.Text) {
			startByte, endByte = ent.Start, ent.End
		} else if ent.Start >= 0 && ent.End > ent.Start && ent.End < len(runeOffsets) {
			sb, eb := runeOffsets[ent.Start], runeOffsets[ent.End]
			if ent.Text == "" || text[sb:eb] == ent.Text {
				startByte, endByte = sb, eb
			}
		}
		if startByte < 0 || endByte <= startByte {
			continue
		}
		out = append(out, Span{
			Kind:     kind,
			RuleID:   "ner_" + strings.ToLower(kind),
			RuleName: "Local NER (" + kind + ")",
			Start:    startByte,
			End:      endByte,
			Text:     text[startByte:endByte],
			HighRisk: ent.HighRisk,
		})
	}
	return out, nil
}

// buildRuneByteOffsets 返回长度为 runeCount+1 的表，offsets[i] 为第 i 个 rune 对应的字节起点。
func buildRuneByteOffsets(s string) []int {
	offsets := make([]int, 0, utf8.RuneCountInString(s)+1)
	for i := range s {
		offsets = append(offsets, i)
	}
	offsets = append(offsets, len(s))
	return offsets
}
