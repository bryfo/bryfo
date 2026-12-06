package mail

import (
	"context"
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
	otpTextLimit  = 8 << 10
	otpHTMLLimit  = 64 << 10
	otpLiveWindow = 15 * time.Minute
	otpClockSkew  = 2 * time.Minute
)

var (
	otpShape = regexp.MustCompile(`(?i:g)-[0-9]{6}|[0-9]{4}[ \t\x{a0}-][0-9]{4}|[0-9]{3}[ \t\x{a0}-][0-9]{3}|[A-Z0-9]{4,8}`)
	otpYear  = regexp.MustCompile(`^(?:19|20)[0-9]{2}$`)
	// Read the human-readable item of the Structured Field, never its machine token.
	otpHeaderItem   = regexp.MustCompile(`^"([^"\\]{1,12})"`)
	otpHeaderParam  = regexp.MustCompile(`^[ \t]*;[ \t]*([a-z*][a-z0-9_.*-]*)(?:=("(?:[^"\\]|\\["\\])*"|[^;," \t]+))?`)
	otpOrigin       = regexp.MustCompile(`^"https?://[^" /?#]+"$`)
	otpWords        = regexp.MustCompile(`(?i)验证码|校验码|安全码|防钓鱼码|动态密码|动态口令|一次性(?:密码|口令|代码)|登录码|确认码|驗證碼|校驗碼|安全代碼|登入碼|確認碼|\b(?:(?:verification|security|confirmation|log[ -]?in|sign[ -]?in|auth(?:entication)?|2fa|mfa|one[ -]time)\s+(?:code|passcode|password|pin)|otp|passcode|pin)\b`)
	otpActionBefore = regexp.MustCompile(`(?:请)?(?:使用|輸入|输入|填入)[ \t：:]*$`)
	otpActionAfter  = regexp.MustCompile(`^[ \t]*(?:来|來|以|即可|进行|進行|完成)?[ \t]*(?:设置|設定|验证|驗證|确认|確認|绑定|綁定|登录|登入|完成)`)
	otpQuote        = regexp.MustCompile(`(?im)^\s*(?:-{2,}\s*(?:original message|forwarded message|原始邮件|转发邮件)|on .{1,250} wrote:|在.{1,250}(?:写道|寫道)[：:]).*$`)
	otpClaims       = []*regexp.Regexp{
		regexp.MustCompile(`(?i)(?:[a-z][a-z0-9+.-]*://|www\.)[^\s<>"，。；、]+|[\w.+%-]+@[\w.-]+\.[a-z]{2,}|\b(?:[a-z0-9-]+\.)+[a-z]{2,}/[^\s<>"，。；、]*`),
		regexp.MustCompile(`\b(?:\d{1,3}\.){3}\d{1,3}\b|\b[\da-fA-F]{0,4}(?::[\da-fA-F]{0,4}){2,}\b|\+\d{1,3}[ .-]?(?:\(?\d{2,4}\)?[ .-]?){2,4}\d{2,4}|\b(?:\d{3}[ .-]?){2}\d{4}\b|\b1[3-9]\d[ -]?\d{4}[ -]?\d{4}\b|\(\d{3}\)[ .-]*\d{3}[ .-]?\d{4}`),
		regexp.MustCompile(`\b\d{4}[-./年]\d{1,2}[-./月]\d{1,2}(?:日)?|\b\d{1,2}[-/.]\d{1,2}[-/.]\d{2,4}\b|\b\d{1,2}:\d{2}(?::\d{2})?\b`),
		regexp.MustCompile(`(?i)(?:[¥￥$€£]|\b(?:RMB|USD|CNY|EUR|GBP)\b)[ \t]*\d[\d,.]*|\d[\d,.]*[ \t]*(?:元|块|塊|\b(?:RMB|USD|CNY|EUR|GBP)\b)|\d+[ \t]*(?:分钟|分鐘|小时|小時|秒|天|%|％|\b(?:min(?:ute)?s?|hours?|seconds?|days?)\b)`),
		regexp.MustCompile(`(?i)#[a-z0-9-]{4,}|(?:\b(?:order|invoice|bill|tracking|receipt|reference)\b(?:[ \t]+(?:id|no|number)\b\.?)?|订单号|訂單號|订单编号|账单号|帳單號|发票号|發票號|单号|單號)[ \t]*[:：#-]?[ \t]*[a-z0-9-]*\d[a-z0-9-]*`),
		regexp.MustCompile(`(?i)(?:\b(?:promo(?:tional)?|discount|coupon|voucher)(?:[ \t]+code)?\b|优惠码|優惠碼|折扣码|折扣碼|促销码|領券碼)[ \t]*(?:(?:is|为|為)[ \t]*)?[:：#-]?[ \t]*[a-z0-9-]+`),
	}
)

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

type otpVisual struct {
	start, end, weight int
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
	var walk func(*html.Node, int)
	walk = func(n *html.Node, inherited int) {
		if n.Type == html.TextNode {
			start := text.Len()
			text.WriteString(n.Data)
			if inherited > 0 {
				visuals = append(visuals, otpVisual{start, text.Len(), inherited})
			}
			return
		}

		weight := inherited
		block, marked, hidden := false, false, false
		var value string
		if n.Type == html.ElementNode {
			switch n.Data {
			case "head", "script", "style", "template", "textarea", "blockquote", "footer", "nav", "a":
				text.WriteByte('\n')
				return
			case "td", "th", "tr", "p", "div", "section", "li", "br", "hr", "pre", "h1", "h2", "h3":
				block = true
			case "code", "strong", "b":
				weight = max(weight, 15)
			}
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
						raw = strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(raw), "!important"))
						switch strings.TrimSpace(name) {
						case "display":
							hidden = hidden || raw == "none"
						case "visibility":
							hidden = hidden || raw == "hidden" || raw == "collapse"
						case "opacity", "font-size", "max-height":
							num, parseErr := strconv.ParseFloat(strings.TrimSuffix(raw, "px"), 64)
							hidden = hidden || parseErr == nil && num == 0
							if strings.TrimSpace(name) == "font-size" && strings.HasSuffix(raw, "px") && num >= 18 {
								weight = max(weight, 26)
							}
						case "letter-spacing":
							if raw != "" && raw != "normal" && raw != "0" && raw != "0px" {
								weight = max(weight, 22)
							}
						case "font-weight":
							if raw == "bold" || raw == "700" {
								weight = max(weight, 15)
							}
						}
					}
				}
			}
		}
		if hidden {
			text.WriteByte('\n')
			return
		}
		if block {
			text.WriteByte('\n')
		}
		start := text.Len()
		for child := n.FirstChild; child != nil; child = child.NextSibling {
			walk(child, weight)
		}
		if marked {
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
	walk(doc, 0)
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

func scoreOTPs(text string, visuals []otpVisual, subjectContext bool, scores map[string]int) {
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
	for _, match := range otpShape.FindAllStringIndex(text, -1) {
		start, end := match[0], match[1]
		if !otpBounded(text, start, end) || slices.Contains(claimed[start:end], true) {
			continue
		}
		code := normalizeOTP(text[start:end])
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
		lexical, structure := 0, 0
		for visualIndex < len(visuals) && visuals[visualIndex].end <= start {
			visualIndex++
		}
		for i := visualIndex; i < len(visuals) && visuals[i].start < end; i++ {
			structure = max(structure, visuals[i].weight)
		}
		if strings.TrimSpace(before) == "" && strings.TrimSpace(after) == "" {
			structure += 10
		}
		// Evaluate the closest keyword on each side, with a bounded window.
		for wordIndex < len(words) && words[wordIndex][1] <= start {
			wordIndex++
		}
		for i := max(0, wordIndex-1); i < min(wordIndex+1, len(words)); i++ {
			word := words[i]
			var gap string
			if word[1] <= start {
				gap = text[word[1]:start]
			} else if word[0] >= end {
				gap = text[end:word[0]]
			} else {
				continue
			}
			if len(gap) <= 140 && !strings.ContainsAny(gap, ".!?。！？；") {
				distance := utf8.RuneCountInString(gap)
				if distance <= 42 {
					lexical = max(lexical, 70-distance)
				}
			}
		}
		if otpActionBefore.MatchString(before[max(0, len(before)-48):]) && otpActionAfter.MatchString(after) {
			lexical = max(lexical, 72)
		}
		if lexical < 42 && !(subjectContext && structure >= 24) {
			continue
		}
		shape := 0
		if len(code) == 6 {
			shape = 5
		}
		scores[code] = max(scores[code], lexical+structure+shape)
	}
}

func extractOTP(subject, bodyText, bodyHTML, hint string, auth *AuthResults) string {
	if auth != nil && auth.DKIM != "pass" && (auth.DMARC == "fail" || auth.SPF == "fail") {
		return ""
	}
	if hint != "" {
		return hint
	}
	subject = otpPrefix(subject, 1024)
	scores := make(map[string]int)
	scoreOTPs(subject, nil, false, scores)
	if bodyHTML != "" && !strings.HasPrefix(bodyHTML, `<pre style="white-space:pre-wrap;font-family:inherit;margin:0">`) {
		visible, visuals, explicit := readOTPHTML(otpPrefix(bodyHTML, otpHTMLLimit))
		if explicit != "" {
			return explicit
		}
		scoreOTPs(visible, visuals, otpWords.MatchString(subject), scores)
	} else {
		scoreOTPs(otpPrefix(bodyText, otpTextLimit), nil, otpWords.MatchString(subject), scores)
	}

	best, bestScore := "", 0
	for code, score := range scores {
		switch {
		case score > bestScore:
			best, bestScore = code, score
		case score == bestScore:
			best = ""
		}
	}
	return best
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
	if len(threadIDs) == 0 {
		return out, nil
	}
	rows, err := s.db.Query(ctx, `
		SELECT t.id, t.unread_count, latest.id, latest.subject, latest.body_text, latest.body_html, latest.hint,
		       latest.spf, latest.dkim, latest.dmarc
		FROM threads t
		JOIN LATERAL (
			SELECT m.id, left(m.subject, 1025) AS subject, left(m.body_text, $3::int + 1) AS body_text,
			       left(m.body_html_clean, $4::int + 1) AS body_html, COALESCE(m.otp_hint, '') AS hint,
			       COALESCE(m.auth_results->>'spf', '') AS spf, COALESCE(m.auth_results->>'dkim', '') AS dkim,
			       COALESCE(m.auth_results->>'dmarc', '') AS dmarc, f.role
			FROM messages m
			JOIN folders f ON f.id = m.folder_id
			WHERE m.thread_id = t.id AND m.user_id = t.user_id AND NOT m.is_draft
			      AND f.role NOT IN ('sent', 'drafts') AND m.send_status IS DISTINCT FROM 'sent'
			ORDER BY m.sent_at DESC, m.received_at DESC, m.id DESC
			LIMIT 1
		) latest ON latest.role NOT IN ('spam', 'trash')
		WHERE t.user_id = $1 AND t.id = ANY($2) AND t.primary_role NOT IN ('spam', 'trash')
		  AND NOT EXISTS (SELECT FROM folders WHERE id = $5 AND user_id = $1 AND role IN ('spam', 'trash'))
	`, userID, threadIDs, otpTextLimit, otpHTMLLimit, viewFolderID)
	if err != nil {
		return nil, fmt.Errorf("mail.ThreadOTPs: user %s: query latest messages: %w", userID, err)
	}
	defer rows.Close()
	for rows.Next() {
		var id uuid.UUID
		var otp ThreadOTP
		var subject, body, markup, hint string
		var auth AuthResults
		if err := rows.Scan(&id, &otp.UnreadCount, &otp.MessageID, &subject, &body, &markup, &hint, &auth.SPF, &auth.DKIM, &auth.DMARC); err != nil {
			return nil, fmt.Errorf("mail.ThreadOTPs: user %s: scan latest messages: %w", userID, err)
		}
		if otp.Code = extractOTP(subject, body, markup, hint, &auth); otp.Code != "" {
			out[id] = otp
		}
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("mail.ThreadOTPs: user %s: read latest messages: %w", userID, err)
	}
	return out, nil
}
