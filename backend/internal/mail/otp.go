package mail

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"golang.org/x/net/html"
)

const (
	OTPTextLimit = 8 << 10
	OTPHTMLLimit = 64 << 10

	otpTextLimit     = OTPTextLimit
	otpHTMLLimit     = OTPHTMLLimit
	otpLiveWindow    = 15 * time.Minute
	otpClockSkew     = 2 * time.Minute
	maxOTPCandidates = 5
)

var (
	otpShape = regexp.MustCompile(`(?i:g)-[0-9]{6}|[0-9]{4}[ \t\x{a0}-][0-9]{4}|[0-9]{3}[ \t\x{a0}-][0-9]{3}|[A-Z0-9]{4,8}`)
	otpYear  = regexp.MustCompile(`^(?:19|20)[0-9]{2}$`)
	// Read the human-readable item of the Structured Field, never its machine token.
	otpHeaderItem  = regexp.MustCompile(`^"([^"\\]{1,12})"`)
	otpHeaderParam = regexp.MustCompile(`^[ \t]*;[ \t]*([a-z*][a-z0-9_.*-]*)(?:=("(?:[^"\\]|\\["\\])*"|[^;," \t]+))?`)
	otpOrigin      = regexp.MustCompile(`^"https?://[^" /?#]+"$`)
	// W3C / Apple origin-bound one-time code format: @example.com #482910
	otpW3COrigin    = regexp.MustCompile(`(?m)(?:^|[\s\r\n])@(?:[a-zA-Z0-9-]+\.)+[a-zA-Z]{2,24}[ \t]+#([A-Z0-9]{4,8})(?:$|[\s\r\n.,!?;:。！？；])`)
	otpWords        = regexp.MustCompile(`(?i)验证码|校验码|安全码|动态密码|动态口令|一次性(?:密码|口令|代码|验证码)|登录码|确认码|认证码|激活码|驗證碼|校驗碼|安全代碼|動態密碼|登入碼|確認碼|認證碼|一次性驗證碼|認証コード|確認コード|セキュリティコード|ワンタイムパスワード|パスコード|인증\s*번호|인증\s*코드|보안\s*코드|일회용\s*비밀번호|\b(?:(?:verification|security|confirmation|log[ -]?in|sign[ -]?in|auth(?:entication)?|2fa|mfa|one[ -]time|temporary|unlock|access|activation|recovery)(?:\s+(?:verification|security|log[ -]?in|sign[ -]?in|auth(?:entication)?|access|one[ -]time))?\s+(?:code|passcode|password|pin)|your\s+pin|otp|passcode|código\s+de\s+(?:verificación|seguridad|confirmación|acceso)|code\s+de\s+(?:vérification|sécurité|confirmation|connexion)|bestätigungscode|sicherheitscode|verifizierungscode|einmalpasswort)\b|(?-i:\bPIN\b)`)
	otpSubjectWords = regexp.MustCompile(`(?i)(?:邮箱|郵箱|邮件|郵件|账号|賬號|账户|賬戶|身份|安全|登录|登入|两步|兩步|双重|雙重)(?:验证|驗證|确认|確認)|(?:验证|驗證|确认|確認).{0,16}(?:邮箱|郵箱|邮件|郵件|账号|賬號|账户|賬戶)|メールアドレスの確認|ログイン確認|本人確認|이메일\s*인증|본인\s*확인|로그인\s*인증|\b(?:confirm|verify)\b.{0,28}\b(?:email|account|address|identity|security|log[ -]?in|sign[ -]?in)\b|\b(?:email|account|identity|security|log[ -]?in|sign[ -]?in)\s+(?:verification|confirmation|check)\b`)
	otpSubjectColon = regexp.MustCompile(`(?i)(?:(?:确认|確認|验证|驗證).{0,24}(?:邮箱|郵箱|邮件|郵件|账号|賬號|账户|賬戶)|(?:邮箱|郵箱|账号|賬號|身份|安全|登录|登入)(?:验证|驗證|确认|確認)|メールアドレスの確認|ログイン確認|本人確認|이메일\s*인증|본인\s*확인|\b(?:confirm|verify)\b.{0,32}\b(?:email|account|address|identity|log[ -]?in|sign[ -]?in)\b)[ \t]*[:：-][ \t]*$`)
	otpActionBefore = regexp.MustCompile(`(?:请|請)?(?:使用|輸入|输入|填入)[ \t：:]*$`)
	otpActionAfter  = regexp.MustCompile(`^[ \t]*(?:来|來|以|即可|进行|進行|完成)?[ \t]*(?:设置|設定|验证|驗證|确认|確認|绑定|綁定|登录|登入|完成)`)
	otpTTLWords     = regexp.MustCompile(`(?i)(?:\d+[ \t]*(?:分钟|分鐘|秒|小时|小時)[ \t]*(?:内|內|之内|之內)?[ \t]*(?:有效|过期|過期|失效)|有效(?:期)?(?:为|為|：|:)?[ \t]*\d+[ \t]*(?:分钟|分鐘|秒|小时|小時)|\b(?:expires?|valid)\s+(?:in|for)\s+\d+\s*(?:min(?:ute)?s?|sec(?:ond)?s?|hours?)\b|有効期限|\d+\s*分以内に|\d+\s*분\s*(?:내|동안|이내)\s*유효)`)
	otpWarnWords    = regexp.MustCompile(`(?i)(?:请勿|請勿|切勿|不要|勿将|勿將).{0,12}(?:泄露|洩露|透露|转告|轉告|告诉|告訴|分享|提供给他人)|\b(?:do\s+not|don't|never)\s+share\s+(?:this|the|your)\b`)
	otpQuote        = regexp.MustCompile(`(?im)^\s*(?:-{2,}\s*(?:original message|forwarded message|原始邮件|转发邮件)|on .{1,250} wrote:|在.{1,250}(?:写道|寫道)[：:]).*$`)
	otpClaims       = []*regexp.Regexp{
		regexp.MustCompile(`(?i)(?:[a-z][a-z0-9+.-]*://|www\.)[^\s<>"，。；、]+|[\w.+%-]+@[\w.-]+\.[a-z]{2,}|\b(?:[a-z0-9-]+\.)+[a-z]{2,}/[^\s<>"，。；、]*`),
		regexp.MustCompile(`\b(?:\d{1,3}\.){3}\d{1,3}\b|\b[\da-fA-F]{0,4}(?::[\da-fA-F]{0,4}){2,}\b|\+\d{1,3}[ .-]?(?:\(?\d{2,4}\)?[ .-]?){2,4}\d{2,4}|\b(?:\d{3}[ .-]?){2}\d{4}\b|\b1[3-9]\d[ -]?\d{4}[ -]?\d{4}\b|\(\d{3}\)[ .-]*\d{3}[ .-]?\d{4}`),
		regexp.MustCompile(`\b\d{4}[-./年]\d{1,2}[-./月]\d{1,2}(?:日)?|\b\d{1,2}[-/.]\d{1,2}[-/.]\d{2,4}\b|\b\d{1,2}:\d{2}(?::\d{2})?\b`),
		regexp.MustCompile(`(?i)(?:[¥￥$€£]|\b(?:RMB|USD|CNY|EUR|GBP|JPY|KRW)\b)[ \t]*\d[\d,.]*|\d[\d,.]*[ \t]*(?:元|块|塊|円|원|\b(?:RMB|USD|CNY|EUR|GBP|JPY|KRW)\b)|\d+[ \t]*(?:分钟|分鐘|小时|小時|秒|天|%|％|\b(?:min(?:ute)?s?|hours?|seconds?|days?)\b)`),
		regexp.MustCompile(`(?i)#[a-z0-9-]{4,}|(?:\b(?:order|invoice|bill|tracking|receipt|reference|ticket)\b(?:[ \t]+(?:id|no|number)\b\.?)?|订单号|訂單號|订单编号|账单号|帳單號|发票号|發票號|发票代码|發票代碼|运单号|運單號|单号|單號)[ \t]*[:：#-]?[ \t]*[a-z0-9-]*\d[a-z0-9-]*`),
		regexp.MustCompile(`(?i)(?:\b(?:promo(?:tional)?|discount|coupon|voucher|referral|invite)(?:[ \t]+code)?\b|优惠码|優惠碼|折扣码|折扣碼|促销码|領券碼|邀请码|邀請碼|推荐码|推薦碼)[ \t]*(?:(?:is|为|為)[ \t]*)?[:：#-]?[ \t]*[a-z0-9-]+`),
		regexp.MustCompile(`(?i)(?:防钓鱼码|防釣魚碼|钓鱼码|釣魚碼|\banti[ -]?phishing(?:[ \t]+code)?\b)[ \t]*(?:(?:is|为|為)[ \t]*)?[:：#-]?[ \t]*[a-z0-9-]+`),
		regexp.MustCompile(`(?i)(?:尾号|尾號|末四位|后四位|後四位|\b(?:card[ \t]+)?ending[ \t]+in\b|\blast[ \t]+4[ \t]+digits?\b)[ \t]*[:：#-]?[ \t]*\d{3,6}`),
		regexp.MustCompile(`(?i)(?:\b(?:booking|reservation|itinerary|flight|airline|pnr|record[ \t]+locator)(?:[ \t]+confirmation)?[ \t]+(?:code|reference|number)\b|\b(?:zip|postal|error|status)[ \t]*code\b|预订号|預訂號|航班号|航班號|取票码|取票碼|取件码|取件碼|提货码|提貨碼|邮编|郵編|错误码|錯誤碼|税控.{0,6}校验码)[ \t]*(?:(?:is|为|為)[ \t]*)?[:：#-]?[ \t]*[a-z0-9-]+`),
	}
)

// OTPCandidate represents a normalized candidate code harvested locally for Tier 2 slot arbitration.
type OTPCandidate struct {
	Code    string
	Raw     string
	Context string
	Score   int
}

// OTPAnalysis holds the deterministic Tier 0 / Tier 1 result plus local candidate slots for Tier 2.
type OTPAnalysis struct {
	BestCode   string
	BestScore  int
	Tier0      bool
	AuthFailed bool
	Candidates []OTPCandidate
}

func normalizeOTP(raw string) string {
	raw = strings.TrimSpace(raw)
	if otpShape.FindString(raw) != raw || raw == "" {
		return ""
	}
	if len(raw) == 9 && raw[4] == '-' && otpYear.MatchString(raw[:4]) && otpYear.MatchString(raw[5:]) {
		return ""
	}
	code := raw
	if len(code) == 8 && strings.EqualFold(code[:2], "G-") {
		code = code[2:]
	}
	code = strings.NewReplacer(" ", "", "\t", "", "\u00a0", "", "-", "").Replace(code)
	digits, distinct := 0, false
	for i := range len(code) {
		if code[i] >= '0' && code[i] <= '9' {
			digits++
		}
		distinct = distinct || code[i] != code[0]
	}
	switch {
	case !distinct, digits == 0, digits == len(code) && otpYear.MatchString(code):
		return ""
	case digits == len(code), len(code) >= 5:
		return code
	default:
		return ""
	}
}

func readOTPHeader(values []string) string {
	if len(values) != 1 {
		return ""
	}
	item := otpHeaderItem.FindStringSubmatch(strings.TrimSpace(values[0]))
	if item == nil {
		return ""
	}
	origin := false
	for params := strings.TrimSpace(values[0])[len(item[0]):]; strings.TrimSpace(params) != ""; {
		param := otpHeaderParam.FindStringSubmatch(params)
		if param == nil {
			return ""
		}
		if param[1] == "origin" {
			if origin || !otpOrigin.MatchString(param[2]) {
				return ""
			}
			origin = true
		}
		params = params[len(param[0]):]
	}
	if origin {
		return normalizeOTP(item[1])
	}
	return ""
}

func extractW3COriginOTP(text string) string {
	if quote := otpQuote.FindStringIndex(text); quote != nil {
		text = text[:quote[0]]
	}
	matches := otpW3COrigin.FindAllStringSubmatch(text, -1)
	if len(matches) == 0 {
		return ""
	}
	found := ""
	for _, m := range matches {
		code := normalizeOTP(m[1])
		if code == "" {
			continue
		}
		if found != "" && found != code {
			return ""
		}
		found = code
	}
	return found
}

type otpVisual struct {
	start, end, weight int
}

func inspectOTPNodeStyle(n *html.Node, inherited int, zeroFont bool) (weight int, curZeroFont, block, marked, hidden bool, value string) {
	weight = inherited
	curZeroFont = zeroFont
	if n.Type != html.ElementNode {
		return
	}
	switch n.Data {
	case "td", "th", "tr", "p", "div", "section", "li", "br", "hr", "pre":
		block = true
	case "h1", "h2", "h3":
		block = true
		weight = max(weight, 24)
	case "code", "strong", "b":
		weight = max(weight, 15)
	}
	hasBoxBg, hasBoxShape := false, false
	for _, attr := range n.Attr {
		switch attr.Key {
		case "hidden":
			hidden = true
		case "aria-hidden":
			hidden = hidden || strings.EqualFold(attr.Val, "true")
		case "class", "id":
			for _, name := range strings.Fields(strings.ToLower(attr.Val)) {
				hidden = hidden || name == "preheader" || name == "gmail_quote" || name == "email-footer"
			}
		case "autocomplete":
			marked = slices.Contains(strings.Fields(strings.ToLower(attr.Val)), "one-time-code")
		case "value":
			value = attr.Val
		case "style":
			for rule := range strings.SplitSeq(strings.ToLower(attr.Val), ";") {
				name, raw, _ := strings.Cut(rule, ":")
				prop := strings.TrimSpace(name)
				raw = strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(raw), "!important"))
				switch prop {
				case "display":
					hidden = hidden || raw == "none"
				case "visibility":
					hidden = hidden || raw == "hidden" || raw == "collapse"
				case "opacity", "max-height":
					unit := ""
					for _, u := range []string{"rem", "em", "px", "pt"} {
						if strings.HasSuffix(raw, u) {
							unit = u
							break
						}
					}
					num, parseErr := strconv.ParseFloat(strings.TrimSuffix(raw, unit), 64)
					hidden = hidden || parseErr == nil && num == 0
				case "font-size":
					unit := ""
					for _, u := range []string{"rem", "em", "px", "pt"} {
						if strings.HasSuffix(raw, u) {
							unit = u
							break
						}
					}
					if num, parseErr := strconv.ParseFloat(strings.TrimSuffix(raw, unit), 64); parseErr == nil {
						curZeroFont = num == 0
						if (unit == "px" && num >= 18) || (unit == "pt" && num >= 14) || ((unit == "rem" || unit == "em") && num >= 1.25) {
							weight = max(weight, 26)
						}
					}
				case "letter-spacing":
					if raw != "" && raw != "normal" && raw != "0" && raw != "0px" && raw != "0em" && raw != "0rem" && !strings.HasPrefix(raw, "-") {
						weight = max(weight, 22)
					}
				case "font-family":
					if strings.Contains(raw, "mono") || strings.Contains(raw, "consolas") || strings.Contains(raw, "courier") || strings.Contains(raw, "menlo") {
						weight = max(weight, 18)
					}
				case "font-weight":
					if raw == "bold" || raw == "bolder" {
						weight = max(weight, 15)
					} else if fw, fwErr := strconv.Atoi(raw); fwErr == nil && fw >= 600 {
						weight = max(weight, 15)
					}
				case "background", "background-color":
					if raw != "" && raw != "transparent" && raw != "none" && raw != "#fff" && raw != "#ffffff" && raw != "white" && raw != "inherit" {
						hasBoxBg = true
					}
				case "border", "border-radius", "padding":
					if raw != "" && raw != "none" && raw != "0" && raw != "0px" {
						hasBoxShape = true
					}
				}
			}
		}
	}
	if hasBoxBg && hasBoxShape {
		weight = max(weight, 16)
	}
	return
}

func extractSingleBoxText(n *html.Node, inherited int, zeroFont bool) (string, int, bool) {
	if n.Type != html.ElementNode {
		return "", 0, false
	}
	switch n.Data {
	case "td", "th", "span", "div", "b", "strong", "code", "p":
	default:
		return "", 0, false
	}
	weight, curZeroFont, _, _, hidden, _ := inspectOTPNodeStyle(n, inherited, zeroFont)
	if hidden {
		return "", 0, false
	}
	var sb strings.Builder
	maxW := weight
	var collect func(*html.Node, int, bool) bool
	collect = func(cur *html.Node, w int, zf bool) bool {
		if cur.Type == html.TextNode {
			if !zf {
				sb.WriteString(cur.Data)
			}
			return sb.Len() <= 16
		}
		if cur.Type != html.ElementNode {
			return true
		}
		switch cur.Data {
		case "head", "script", "style", "template", "textarea", "blockquote", "footer", "nav", "a", "table", "tr":
			return false
		}
		cw, czf, _, _, chidden, _ := inspectOTPNodeStyle(cur, w, zf)
		if chidden {
			return true
		}
		maxW = max(maxW, cw)
		for ch := cur.FirstChild; ch != nil; ch = ch.NextSibling {
			if !collect(ch, cw, czf) {
				return false
			}
		}
		return true
	}
	for ch := n.FirstChild; ch != nil; ch = ch.NextSibling {
		if !collect(ch, weight, curZeroFont) {
			return "", 0, false
		}
	}
	return strings.TrimSpace(sb.String()), maxW, true
}

// Collapse segmented single-character OTP boxes (e.g. 6 sibling <td> or <span> cells).
func extractSegmentedOTPBoxes(n *html.Node, inherited int, zeroFont bool) (string, int, bool) {
	if n.Type != html.ElementNode {
		return "", 0, false
	}
	switch n.Data {
	case "tr", "div", "p", "td", "section":
	default:
		return "", 0, false
	}
	var raw strings.Builder
	codeChars, elemCount, maxWeight := 0, 0, max(inherited, 26)
	hasSep := false
	for child := n.FirstChild; child != nil; child = child.NextSibling {
		if child.Type == html.TextNode {
			t := strings.TrimSpace(child.Data)
			if t == "" {
				continue
			}
			if (t == "-" || t == "–") && !hasSep && (codeChars == 1 || codeChars == 3 || codeChars == 4) {
				raw.WriteByte('-')
				hasSep = true
				continue
			}
			return "", 0, false
		}
		if child.Type == html.CommentNode {
			continue
		}
		cellText, cellWeight, ok := extractSingleBoxText(child, inherited, zeroFont)
		if !ok {
			return "", 0, false
		}
		elemCount++
		if cellText == "" {
			continue
		}
		if (cellText == "-" || cellText == "–") && !hasSep && (codeChars == 1 || codeChars == 3 || codeChars == 4) {
			raw.WriteByte('-')
			hasSep = true
			continue
		}
		if len(cellText) != 1 {
			return "", 0, false
		}
		ch := cellText[0]
		if !((ch >= '0' && ch <= '9') || (ch >= 'A' && ch <= 'Z') || (ch == 'g' && codeChars == 0)) {
			return "", 0, false
		}
		raw.WriteByte(ch)
		codeChars++
		maxWeight = max(maxWeight, cellWeight)
		if codeChars > 8 {
			return "", 0, false
		}
	}
	if elemCount < 4 || codeChars < 4 || codeChars > 8 {
		return "", 0, false
	}
	joined := raw.String()
	if normalizeOTP(joined) == "" {
		return "", 0, false
	}
	return joined, maxWeight, true
}

// HTML is the visible source for HTML mail. enmime can synthesize body_text
// from that same HTML, including text hidden by email styles.
func readOTPHTML(body string) (string, []otpVisual, string) {
	doc, err := html.Parse(strings.NewReader(body))
	if err != nil {
		// Parsing a bounded string has no I/O errors. Reject unexpected input.
		return "", nil, ""
	}
	var text strings.Builder
	var visuals []otpVisual
	var explicit string
	conflict := false
	var walk func(*html.Node, int, bool)
	walk = func(n *html.Node, inherited int, zeroFont bool) {
		if n.Type == html.TextNode {
			if zeroFont {
				return
			}
			start := text.Len()
			text.WriteString(n.Data)
			if inherited > 0 {
				visuals = append(visuals, otpVisual{start, text.Len(), inherited})
			}
			return
		}

		if n.Type == html.ElementNode {
			switch n.Data {
			case "head", "script", "style", "template", "textarea", "blockquote", "footer", "nav", "a":
				text.WriteByte('\n')
				return
			}
		}
		weight, curZeroFont, block, marked, hidden, value := inspectOTPNodeStyle(n, inherited, zeroFont)
		if hidden {
			text.WriteByte('\n')
			return
		}
		if block {
			text.WriteByte('\n')
		}
		if joined, segWeight, ok := extractSegmentedOTPBoxes(n, weight, curZeroFont); ok && !marked {
			text.WriteByte('\n')
			segStart := text.Len()
			text.WriteString(joined)
			visuals = append(visuals, otpVisual{segStart, text.Len(), segWeight})
			text.WriteByte('\n')
			return
		}
		start := text.Len()
		for child := n.FirstChild; child != nil; child = child.NextSibling {
			walk(child, weight, curZeroFont)
		}
		if marked && !curZeroFont {
			if n.Data != "input" {
				value = text.String()[start:]
			}
			if code := normalizeOTP(value); code != "" {
				conflict = conflict || explicit != "" && explicit != code
				explicit = code
			}
		}
		if block {
			text.WriteByte('\n')
		}
	}
	walk(doc, 0, false)
	if conflict {
		explicit = ""
	}
	return text.String(), visuals, explicit
}

func otpPrefix(text string, limit int) string {
	if len(text) <= limit {
		return text
	}
	for limit > 0 && !utf8.RuneStart(text[limit]) {
		limit--
	}
	// A partial final token must not be mistaken for a complete code.
	return text[:limit] + "x"
}

func otpWordByte(c byte) bool {
	return c >= '0' && c <= '9' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c == '_'
}

func otpBounded(text string, start, end int) bool {
	if (start > 0 && otpWordByte(text[start-1])) || (end < len(text) && otpWordByte(text[end])) {
		return false
	}
	if start > 1 && text[start-1] == '-' && otpWordByte(text[start-2]) {
		return false
	}
	if end+1 < len(text) && text[end] == '-' && otpWordByte(text[end+1]) {
		return false
	}
	return true
}

func otpLeadGap(gap string) bool {
	if strings.IndexByte(gap, '\n') < 0 {
		return false
	}
	trimmed := strings.TrimRight(gap, " \t\r\n\u00a0")
	if strings.HasSuffix(trimmed, ".") {
		trimmed = strings.TrimSuffix(trimmed, ".")
	} else if strings.HasSuffix(trimmed, "。") {
		trimmed = strings.TrimSuffix(trimmed, "。")
	} else {
		return false
	}
	return !strings.ContainsAny(trimmed, ".!?。！？；\n")
}

func adjacentLineContext(text string, lineStart, lineEnd int) string {
	prevStart := lineStart
	for prevStart > 0 && (text[prevStart-1] == '\n' || text[prevStart-1] == '\r' || text[prevStart-1] == ' ' || text[prevStart-1] == '\t') {
		prevStart--
	}
	if idx := strings.LastIndexByte(text[:prevStart], '\n'); idx >= 0 {
		prevStart = idx + 1
	} else {
		prevStart = 0
	}

	nextEnd := lineEnd
	for nextEnd < len(text) && (text[nextEnd] == '\n' || text[nextEnd] == '\r' || text[nextEnd] == ' ' || text[nextEnd] == '\t') {
		nextEnd++
	}
	if idx := strings.IndexByte(text[nextEnd:], '\n'); idx >= 0 {
		nextEnd += idx
	} else {
		nextEnd = len(text)
	}
	return text[max(prevStart, lineStart-180):min(nextEnd, lineEnd+180)]
}

func sliceUTF8Context(text string, start, end, radius int) string {
	left := max(0, start-radius)
	for left < start && !utf8.RuneStart(text[left]) {
		left++
	}
	right := min(len(text), end+radius)
	for right > end && right < len(text) && !utf8.RuneStart(text[right]) {
		right--
	}
	window := strings.TrimSpace(text[left:right])
	return strings.Join(strings.Fields(window), " ")
}

type scoredHit struct {
	code           string
	raw            string
	context        string
	score          int
	qualifiesTier1 bool
	isSubject      bool
}

func scanOTPSource(text string, visuals []otpVisual, isSubject, subjectContext bool) []scoredHit {
	if quote := otpQuote.FindStringIndex(text); quote != nil {
		text = text[:quote[0]]
	}
	claimed := make([]bool, len(text))
	for _, re := range otpClaims {
		for _, claim := range re.FindAllStringIndex(text, -1) {
			for i := claim[0]; i < claim[1]; i++ {
				claimed[i] = true
			}
		}
	}
	words := otpWords.FindAllStringIndex(text, -1)
	visualIndex, wordIndex := 0, 0
	lineStart, lineEnd := 0, -1
	var hits []scoredHit
	for _, match := range otpShape.FindAllStringIndex(text, -1) {
		start, end := match[0], match[1]
		if !otpBounded(text, start, end) || slices.Contains(claimed[start:end], true) {
			continue
		}
		raw := text[start:end]
		code := normalizeOTP(raw)
		if code == "" {
			continue
		}
		if start > lineEnd {
			lineStart = lineEnd + 2 + strings.LastIndexByte(text[lineEnd+1:start], '\n')
			lineEnd = len(text)
			if nextLine := strings.IndexByte(text[end:], '\n'); nextLine >= 0 {
				lineEnd = end + nextLine
			}
		}
		before, after := text[lineStart:start], text[end:lineEnd]
		if strings.HasPrefix(strings.TrimSpace(before), ">") {
			continue
		}
		lexical, structure, ttlBonus := 0, 0, 0
		for visualIndex < len(visuals) && visuals[visualIndex].end <= start {
			visualIndex++
		}
		for i := visualIndex; i < len(visuals) && visuals[i].start < end; i++ {
			structure = max(structure, visuals[i].weight)
		}
		standalone := strings.TrimSpace(before) == "" && strings.TrimSpace(after) == ""
		if standalone {
			structure += 10
		}
		// Evaluate the closest keyword on each side, with a bounded window.
		for wordIndex < len(words) && words[wordIndex][1] <= start {
			wordIndex++
		}
		for i := max(0, wordIndex-1); i < min(wordIndex+1, len(words)); i++ {
			word := words[i]
			var gap string
			leftKeyword := false
			if word[1] <= start {
				gap = text[word[1]:start]
				leftKeyword = true
			} else if word[0] >= end {
				gap = text[end:word[0]]
			} else {
				continue
			}
			if len(gap) <= 140 && (!strings.ContainsAny(gap, ".!?。！？；") || (leftKeyword && standalone && otpLeadGap(gap))) {
				distance := utf8.RuneCountInString(gap)
				if distance <= 42 {
					lexical = max(lexical, 70-distance)
				}
			}
		}
		if otpActionBefore.MatchString(before[max(0, len(before)-48):]) && otpActionAfter.MatchString(after) {
			lexical = max(lexical, 72)
		}
		if isSubject && strings.TrimSpace(after) == "" && otpSubjectColon.MatchString(before) {
			lexical = max(lexical, 68)
		}
		if !isSubject && (standalone || structure >= 15) {
			adj := adjacentLineContext(text, lineStart, lineEnd)
			if otpTTLWords.MatchString(adj) {
				ttlBonus += 26
			}
			if otpWarnWords.MatchString(adj) {
				ttlBonus += 18
			}
		}

		// Candidate harvesting gate: ignore completely unstyled inline prose numbers with zero nearby signals.
		if lexical == 0 && structure == 0 && ttlBonus == 0 && !standalone && !isSubject {
			continue
		}

		effectiveLexical := max(lexical, ttlBonus)
		if lexical > 0 && ttlBonus > 0 {
			effectiveLexical = lexical + min(ttlBonus, 20)
		}
		qualifiesTier1 := effectiveLexical >= 42 || (subjectContext && (structure >= 24 || (standalone && ttlBonus >= 26)))

		shape := 0
		if len(code) == 6 {
			shape = 5
		}
		hits = append(hits, scoredHit{
			code:           code,
			raw:            raw,
			context:        sliceUTF8Context(text, start, end, 110),
			score:          effectiveLexical + structure + shape,
			qualifiesTier1: qualifiesTier1,
			isSubject:      isSubject,
		})
	}
	return hits
}

func otpAuthFailed(auth *AuthResults) bool {
	return auth != nil && auth.DKIM != "pass" && (auth.DMARC == "fail" || auth.SPF == "fail")
}

// AnalyzeOTP runs Tier 0 protocol checks, Tier 1 structural/lexical scoring, and harvests candidate slots for Tier 2.
func AnalyzeOTP(subject, bodyText, bodyHTML, hint string, auth *AuthResults) OTPAnalysis {
	if otpAuthFailed(auth) {
		return OTPAnalysis{AuthFailed: true}
	}
	if hint != "" {
		return OTPAnalysis{BestCode: hint, BestScore: 200, Tier0: true}
	}

	subject = otpPrefix(subject, 1024)
	var bodySource string
	var visuals []otpVisual
	if bodyHTML != "" && !strings.HasPrefix(bodyHTML, `<pre style="white-space:pre-wrap;font-family:inherit;margin:0">`) {
		visible, vis, explicit := readOTPHTML(otpPrefix(bodyHTML, otpHTMLLimit))
		if explicit != "" {
			return OTPAnalysis{BestCode: explicit, BestScore: 200, Tier0: true}
		}
		if w3c := extractW3COriginOTP(visible); w3c != "" {
			return OTPAnalysis{BestCode: w3c, BestScore: 180, Tier0: true}
		}
		bodySource, visuals = visible, vis
	} else {
		bodySource = otpPrefix(bodyText, otpTextLimit)
		if w3c := extractW3COriginOTP(bodySource); w3c != "" {
			return OTPAnalysis{BestCode: w3c, BestScore: 180, Tier0: true}
		}
	}

	hasSubjectCtx := otpWords.MatchString(subject) || otpSubjectWords.MatchString(subject)
	allHits := scanOTPSource(subject, nil, true, false)
	allHits = append(allHits, scanOTPSource(bodySource, visuals, false, hasSubjectCtx)...)

	tier1Scores := make(map[string]int)
	byCode := make(map[string]OTPCandidate)
	var order []string
	for _, h := range allHits {
		if h.qualifiesTier1 {
			tier1Scores[h.code] = max(tier1Scores[h.code], h.score)
		}
		existing, ok := byCode[h.code]
		if !ok {
			order = append(order, h.code)
			byCode[h.code] = OTPCandidate{
				Code:    h.code,
				Raw:     strings.TrimSpace(h.raw),
				Context: h.context,
				Score:   h.score,
			}
			continue
		}
		if h.score > existing.Score {
			existing.Score = h.score
			existing.Raw = strings.TrimSpace(h.raw)
		}
		if !h.isSubject && h.context != "" {
			existing.Context = h.context
		}
		byCode[h.code] = existing
	}

	best, bestScore := "", 0
	for code, score := range tier1Scores {
		switch {
		case score > bestScore:
			best, bestScore = code, score
		case score == bestScore:
			best = ""
		}
	}

	candidates := make([]OTPCandidate, 0, len(order))
	for _, code := range order {
		candidates = append(candidates, byCode[code])
	}
	slices.SortStableFunc(candidates, func(a, b OTPCandidate) int {
		return cmp.Compare(b.Score, a.Score)
	})
	if len(candidates) > maxOTPCandidates {
		candidates = candidates[:maxOTPCandidates]
	}

	return OTPAnalysis{
		BestCode:   best,
		BestScore:  bestScore,
		Candidates: candidates,
	}
}

func extractOTP(subject, bodyText, bodyHTML, hint string, auth *AuthResults) string {
	return AnalyzeOTP(subject, bodyText, bodyHTML, hint, auth).BestCode
}

type slotNeedle struct {
	needle      string
	placeholder string
}

// MaskOTPCandidates replaces bounded occurrences of candidate raw/normalized codes with [[CAND_1]]..[[CAND_K]].
func MaskOTPCandidates(text string, candidates []OTPCandidate) string {
	if text == "" || len(candidates) == 0 {
		return text
	}
	needles := make([]slotNeedle, 0, len(candidates)*2)
	seen := make(map[string]bool)
	for i, c := range candidates {
		ph := fmt.Sprintf("[[CAND_%d]]", i+1)
		for _, s := range []string{strings.TrimSpace(c.Raw), c.Code} {
			if s != "" && !seen[s] {
				seen[s] = true
				needles = append(needles, slotNeedle{needle: s, placeholder: ph})
			}
		}
	}
	slices.SortStableFunc(needles, func(a, b slotNeedle) int {
		return cmp.Compare(len(b.needle), len(a.needle))
	})

	out := text
	for _, item := range needles {
		var sb strings.Builder
		pos := 0
		for {
			idx := strings.Index(out[pos:], item.needle)
			if idx < 0 {
				sb.WriteString(out[pos:])
				break
			}
			absStart := pos + idx
			absEnd := absStart + len(item.needle)
			if otpBounded(out, absStart, absEnd) {
				sb.WriteString(out[pos:absStart])
				sb.WriteString(item.placeholder)
			} else {
				sb.WriteString(out[pos:absEnd])
			}
			pos = absEnd
		}
		out = sb.String()
	}
	return out
}

// ScrubOTPCandidates removes any residual literal occurrence of candidate tokens after PII masking.
func ScrubOTPCandidates(text string, candidates []OTPCandidate) string {
	if text == "" || len(candidates) == 0 {
		return text
	}
	pairs := make([]string, 0, len(candidates)*4)
	seen := make(map[string]bool)
	needles := make([]string, 0, len(candidates)*2)
	for _, c := range candidates {
		for _, s := range []string{strings.TrimSpace(c.Raw), c.Code} {
			if s != "" && !seen[s] {
				seen[s] = true
				needles = append(needles, s)
			}
		}
	}
	slices.SortStableFunc(needles, func(a, b string) int {
		return cmp.Compare(len(b), len(a))
	})
	for _, n := range needles {
		pairs = append(pairs, n, "[REDACTED]")
	}
	return strings.NewReplacer(pairs...).Replace(text)
}

// RecentOTPArrival reports whether a message timestamp falls inside the 15-minute live notification window.
func RecentOTPArrival(sentAt, now time.Time, historical bool) bool {
	return recentOTPArrival(sentAt, now, historical)
}

func recentOTPArrival(sentAt, now time.Time, historical bool) bool {
	if historical {
		return false
	}
	age := now.Sub(sentAt)
	return age >= -otpClockSkew && age <= otpLiveWindow
}

type ThreadOTP struct {
	MessageID   uuid.UUID
	Code        string
	UnreadCount int
}

// ThreadOTPs fetches bounded content from the latest inbound message per thread.
// Select the message before suppressing spam or trash so an older code never replaces it.
func (s *Service) ThreadOTPs(ctx context.Context, userID uuid.UUID, threadIDs []uuid.UUID) (map[uuid.UUID]ThreadOTP, error) {
	return s.threadOTPs(ctx, userID, threadIDs, nil)
}

func (s *Service) threadOTPs(ctx context.Context, userID uuid.UUID, threadIDs []uuid.UUID, viewFolderID *uuid.UUID) (map[uuid.UUID]ThreadOTP, error) {
	out := make(map[uuid.UUID]ThreadOTP)
	if len(threadIDs) == 0 || s.db == nil {
		return out, nil
	}
	d := s.db.Dialect()
	inMClause, inMArgs, nextIdx := inUUIDClause(d, "m.thread_id", 2, threadIDs)
	inTClause, inTArgs, nextIdx := inUUIDClause(d, "t.id", nextIdx, threadIDs)
	textLimIdx := nextIdx
	htmlLimIdx := nextIdx + 1
	viewFolderIdx := nextIdx + 2

	args := make([]any, 0, 4+len(inMArgs)+len(inTArgs))
	args = append(args, userID)
	args = append(args, inMArgs...)
	args = append(args, inTArgs...)
	args = append(args, otpTextLimit+1, otpHTMLLimit+1, viewFolderID)

	query := fmt.Sprintf(`
		WITH ranked AS (
			SELECT m.thread_id, m.id,
			       CASE WHEN m.otp_code IS NOT NULL OR m.otp_checked THEN '' ELSE SUBSTR(m.subject, 1, 1025) END AS subject,
			       CASE WHEN m.otp_code IS NOT NULL OR m.otp_checked THEN '' ELSE SUBSTR(m.body_text, 1, $%d) END AS body_text,
			       CASE WHEN m.otp_code IS NOT NULL OR m.otp_checked THEN '' ELSE SUBSTR(m.body_html_clean, 1, $%d) END AS body_html,
			       COALESCE(m.otp_hint, '') AS hint,
			       m.otp_code,
			       m.otp_checked,
			       m.auth_results,
			       f.role,
			       ROW_NUMBER() OVER (PARTITION BY m.thread_id ORDER BY m.sent_at DESC, m.received_at DESC, m.id DESC) AS rn
			FROM messages m
			JOIN folders f ON f.id = m.folder_id
			WHERE m.user_id = $1 AND %s AND NOT m.is_draft
			      AND f.role NOT IN ('sent', 'drafts') AND COALESCE(m.send_status, '') <> 'sent'
		)
		SELECT t.id, t.unread_count, latest.id, latest.subject, latest.body_text, latest.body_html, latest.hint,
		       latest.otp_code, latest.otp_checked, latest.auth_results
		FROM threads t
		JOIN ranked latest ON latest.thread_id = t.id AND latest.rn = 1 AND latest.role NOT IN ('spam', 'trash')
		WHERE t.user_id = $1 AND %s AND t.primary_role NOT IN ('spam', 'trash')
		  AND COALESCE(t.ai_category, '') NOT IN ('promotions', 'newsletters')
		  AND NOT EXISTS (SELECT 1 FROM folders WHERE id = $%d AND user_id = $1 AND role IN ('spam', 'trash'))
	`, textLimIdx, htmlLimIdx, inMClause, inTClause, viewFolderIdx)

	rows, err := s.db.Query(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("mail.ThreadOTPs: user %s: query latest messages: %w", userID, err)
	}
	defer rows.Close()
	for rows.Next() {
		var id uuid.UUID
		var otp ThreadOTP
		var subject, body, markup, hint string
		var storedCode *string
		var otpChecked bool
		var authRaw json.RawMessage
		if err := rows.Scan(&id, &otp.UnreadCount, &otp.MessageID, &subject, &body, &markup, &hint, &storedCode, &otpChecked, &authRaw); err != nil {
			return nil, fmt.Errorf("mail.ThreadOTPs: user %s: scan latest messages: %w", userID, err)
		}
		var auth AuthResults
		if len(authRaw) > 0 {
			_ = json.Unmarshal(authRaw, &auth)
		}
		if otpAuthFailed(&auth) {
			continue
		}
		switch {
		case otpChecked:
			if storedCode != nil {
				otp.Code = *storedCode
			}
		case storedCode != nil:
			otp.Code = *storedCode
		default:
			otp.Code = extractOTP(subject, body, markup, hint, &auth)
		}
		if otp.Code != "" {
			out[id] = otp
		}
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("mail.ThreadOTPs: user %s: read latest messages: %w", userID, err)
	}
	return out, nil
}
