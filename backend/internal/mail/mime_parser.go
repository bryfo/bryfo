package mail

import (
	"bytes"
	"fmt"
	"html"
	netmail "net/mail"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jhillyerd/enmime/v2"
	"github.com/microcosm-cc/bluemonday"
)

type Address struct {
	Name  string `json:"name"`
	Email string `json:"email"`
}

type AuthResults struct {
	SPF   string `json:"spf,omitempty"`
	DKIM  string `json:"dkim,omitempty"`
	DMARC string `json:"dmarc,omitempty"`
	Raw   string `json:"raw,omitempty"`
}

type ParsedAttachment struct {
	Filename    string
	ContentType string
	ContentID   string
	IsInline    bool
	Content     []byte
}

type ParsedEmail struct {
	RFCMessageID        string
	InReplyTo           string
	References          []string
	From                Address
	To                  []Address
	Cc                  []Address
	ReplyTo             []Address
	Subject             string
	Snippet             string
	BodyText            string
	BodyHTML            string
	SearchText          string
	SentAt              time.Time
	Attachments         []ParsedAttachment
	ListUnsubscribeURL  string
	ListUnsubscribePost bool
	AuthResults         *AuthResults
	OTPHint             string
	CalendarEvent       *CalendarEvent
}

var (
	htmlPolicy             = buildEmailHTMLPolicy()
	whitespaceRegex        = regexp.MustCompile(`\s+`)
	safeBackgroundURLRegex = regexp.MustCompile(`(?i)^cid:[^\s"'<>]+$`)

	// Single-pass extraction: skips HTML comments / script / textarea so <style> inside
	// conditional comments or scripts is never lifted, while genuine <style> blocks are extracted.
	styleScanRegex     = regexp.MustCompile(`(?is)<!--[\s\S]*?-->|<script\b[^>]*>[\s\S]*?</script>|<textarea\b[^>]*>[\s\S]*?</textarea>|<style\b[^>]*>([\s\S]*?)</style>`)
	styleTagStrip      = regexp.MustCompile(`(?is)<style\b[^>]*>[\s\S]*?</style>`)
	blockTagBreakRegex = regexp.MustCompile(`(?i)<\s*/?\s*(?:br|p|div|tr|td|th|li|ul|ol|h[1-6]|blockquote|pre|section|article|header|footer|hr)\b[^>]*>`)

	cssCommentRegex   = regexp.MustCompile(`(?s)/\*.*?\*/`)
	cssHexEscapeRegex = regexp.MustCompile(`\\([0-9a-fA-F]{1,6})[ \t\r\n\f]?`)
	cssCharEscapeRe   = regexp.MustCompile(`\\([a-zA-Z0-9:_@()-])`)
	cssImportRegex    = regexp.MustCompile(`(?i)@import\b[^;{}]*(?:;|$)`)
	cssBehaviorRegex  = regexp.MustCompile(`(?i)(?:\bbehavior|-moz-binding)\s*:[^;{}]*;?`)
	cssScriptURLRegex = regexp.MustCompile(`(?i)\b(?:javascript|vbscript|livescript)\s*:[^;{}]*`)
	cssURLFuncRegex   = regexp.MustCompile(`(?i)url\s*\(([^)]*)\)`)

	cidAttrRegex = regexp.MustCompile(`(?i)\bcid:([^"'\s<>)]+)`)

	unsubAngleRegex = regexp.MustCompile(`<([^>]+)>`)
	authSPFRegex    = regexp.MustCompile(`(?i)\bspf=(pass|fail|softfail|neutral|none|temperror|permerror)\b`)
	authDKIMRegex   = regexp.MustCompile(`(?i)\bdkim=(pass|fail|neutral|none|temperror|permerror|policy)\b`)
	authDMARCRegex  = regexp.MustCompile(`(?i)\bdmarc=(pass|fail|bestguesspass|none|temperror|permerror)\b`)
)

var safeEmailCSSProperties = []string{
	"color", "background", "background-color", "background-image",
	"background-position", "background-repeat", "background-size",
	"font", "font-family", "font-size", "font-weight", "font-style", "font-variant",
	"line-height", "letter-spacing", "word-spacing", "word-break", "word-wrap", "overflow-wrap",
	"text-align", "text-decoration", "text-indent", "text-transform", "vertical-align",
	"white-space", "direction", "hyphens",
	"margin", "margin-top", "margin-right", "margin-bottom", "margin-left",
	"padding", "padding-top", "padding-right", "padding-bottom", "padding-left",
	"border", "border-top", "border-right", "border-bottom", "border-left",
	"border-color", "border-top-color", "border-right-color", "border-bottom-color", "border-left-color",
	"border-style", "border-top-style", "border-right-style", "border-bottom-style", "border-left-style",
	"border-width", "border-top-width", "border-right-width", "border-bottom-width", "border-left-width",
	"border-radius", "border-top-left-radius", "border-top-right-radius", "border-bottom-left-radius", "border-bottom-right-radius",
	"border-collapse", "border-spacing",
	"width", "min-width", "max-width", "height", "min-height", "max-height",
	"display", "visibility", "opacity", "overflow", "overflow-x", "overflow-y",
	"float", "clear", "box-sizing", "box-shadow", "outline",
	"table-layout", "empty-cells",
	"list-style", "list-style-type", "list-style-position",
	"flex", "flex-direction", "flex-wrap", "flex-grow", "flex-shrink", "flex-basis",
	"justify-content", "align-items", "align-self", "gap", "row-gap", "column-gap",
	"object-fit", "object-position", "aspect-ratio",
	"mso-table-lspace", "mso-table-rspace", "mso-line-height-rule",
	"-webkit-text-size-adjust", "-ms-text-size-adjust",
}

func buildEmailHTMLPolicy() *bluemonday.Policy {
	p := bluemonday.UGCPolicy()
	p.AllowAttrs(
		"class", "id", "dir", "lang", "role",
		"align", "valign", "width", "height",
		"bgcolor", "color", "cellpadding", "cellspacing", "border",
	).Globally()
	p.AllowAttrs("background").Matching(safeBackgroundURLRegex).Globally()
	p.AllowAttrs("src", "alt", "title", "width", "height").OnElements("img")
	p.AllowAttrs("colspan", "rowspan", "headers", "scope").OnElements("td", "th")
	p.AllowAttrs("span", "width").OnElements("col", "colgroup")
	p.AllowStyles(safeEmailCSSProperties...).MatchingHandler(isSafeInlineCSSValue).Globally()
	p.AllowURLSchemes("http", "https", "mailto", "cid")
	p.AllowDataURIImages()
	p.AllowElements("center", "font", "header", "footer", "section", "article", "main", "aside", "nav", "figure", "figcaption")
	return p
}

func normalizeCSSEscapes(css string) string {
	s := strings.ReplaceAll(css, "\x00", "\uFFFD")
	s = cssCommentRegex.ReplaceAllString(s, "")
	s = cssHexEscapeRegex.ReplaceAllStringFunc(s, func(m string) string {
		sub := cssHexEscapeRegex.FindStringSubmatch(m)
		if len(sub) < 2 {
			return m
		}
		v, err := strconv.ParseInt(sub[1], 16, 32)
		if err != nil {
			return m
		}
		if v <= 0 || v > 0x10ffff || (v >= 0xd800 && v <= 0xdfff) {
			return "\uFFFD"
		}
		// Decode ASCII control/printable characters (except quotes and backslash)
		// so obfuscated keywords like e\78 pression, @\69 mport, or data\09: are revealed.
		if (v >= 0x01 && v <= 0x1f) || v == 0x7f || (v >= 0x20 && v <= 0x7e && v != '"' && v != '\'' && v != '\\') || v > 0x7f {
			return string(rune(v))
		}
		return m
	})
	s = cssCharEscapeRe.ReplaceAllString(s, "$1")
	return s
}

func isSafeCSSURL(rawInner string) bool {
	u := strings.TrimSpace(rawInner)
	u = strings.Trim(u, `"'`)
	u = strings.TrimSpace(u)
	if u == "" {
		return false
	}
	if strings.ContainsAny(u, `\<>`) {
		return false
	}
	lower := strings.ToLower(u)
	// Strip whitespace/control chars that browsers ignore inside scheme prefixes.
	compact := strings.Map(func(r rune) rune {
		if r <= 0x20 || r == 0x7f {
			return -1
		}
		return r
	}, lower)
	if strings.HasPrefix(compact, "javascript:") ||
		strings.HasPrefix(compact, "vbscript:") ||
		strings.HasPrefix(compact, "livescript:") ||
		strings.HasPrefix(compact, "http:") ||
		strings.HasPrefix(compact, "https:") ||
		strings.HasPrefix(compact, "//") ||
		strings.HasPrefix(compact, "/api/v1/proxy/image") {
		return false
	}
	if strings.HasPrefix(compact, "cid:") {
		return len(compact) > len("cid:") && !strings.ContainsAny(u, " \t\r\n\f\"'")
	}
	if strings.HasPrefix(compact, "data:") {
		// Allow only safe raster image data URIs; explicitly reject data:text/html, data:image/svg+xml, etc.
		allowed := []string{
			"data:image/png",
			"data:image/jpeg",
			"data:image/jpg",
			"data:image/gif",
			"data:image/webp",
			"data:image/bmp",
			"data:image/x-icon",
			"data:image/vnd.microsoft.icon",
		}
		for _, prefix := range allowed {
			if strings.HasPrefix(compact, prefix) {
				nextIdx := len(prefix)
				if nextIdx < len(compact) && (compact[nextIdx] == ';' || compact[nextIdx] == ',') {
					return true
				}
			}
		}
		return false
	}
	// Reject all other external, relative, or proxy CSS URLs so CSS rules cannot trigger network beacons.
	return false
}

func isCSSIdentByte(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') || (b >= '0' && b <= '9') || b == '-' || b == '_'
}

func isCSSWhitespace(b byte) bool {
	return b == ' ' || b == '\t' || b == '\r' || b == '\n' || b == '\f'
}

func advanceMalformedCSSValue(css string, start int) int {
	k := start
	for k < len(css) {
		if css[k] == ';' || css[k] == '}' {
			break
		}
		k++
	}
	return k
}

// parseSingleCSSURLCall parses one url(...) token starting at 'u' of "url".
// Returns (endIndex, innerURL, wellFormedAndSafe). Any unclosed quote or unclosed parenthesis
// is rejected as unsafe so CSS EOF recovery cannot smuggle external or script URLs.
func parseSingleCSSURLCall(css string, pos int) (endIdx int, safe bool) {
	j := pos + 3
	for j < len(css) && isCSSWhitespace(css[j]) {
		j++
	}
	if j >= len(css) || css[j] != '(' {
		return pos + 3, true
	}
	k := j + 1
	for k < len(css) && isCSSWhitespace(css[k]) {
		k++
	}
	if k >= len(css) {
		return len(css), false
	}

	if css[k] == '"' || css[k] == '\'' {
		quote := css[k]
		contentStart := k + 1
		k = contentStart
		closedQuote := false
		var unescaped strings.Builder
		for k < len(css) {
			if css[k] == '\r' || css[k] == '\n' {
				return advanceMalformedCSSValue(css, k), false
			}
			if css[k] == '\\' {
				if k+1 >= len(css) {
					return len(css), false
				}
				unescaped.WriteByte(css[k+1])
				k += 2
				continue
			}
			if css[k] == quote {
				closedQuote = true
				k++
				break
			}
			unescaped.WriteByte(css[k])
			k++
		}
		if !closedQuote {
			return advanceMalformedCSSValue(css, k), false
		}
		for k < len(css) && isCSSWhitespace(css[k]) {
			k++
		}
		if k >= len(css) || css[k] != ')' {
			return advanceMalformedCSSValue(css, k), false
		}
		return k + 1, isSafeCSSURL(unescaped.String())
	}

	innerStart := k
	for k < len(css) {
		ch := css[k]
		if ch == ')' {
			inner := css[innerStart:k]
			return k + 1, isSafeCSSURL(inner)
		}
		// Unquoted CSS url() tokens must not contain quotes, '(' or unescaped newlines.
		if ch == '"' || ch == '\'' || ch == '(' || ch == '\r' || ch == '\n' {
			return advanceMalformedCSSValue(css, k), false
		}
		if ch == '\\' {
			if k+1 >= len(css) {
				return len(css), false
			}
			k += 2
			continue
		}
		k++
	}
	// Reached EOF without closing ')'.
	return len(css), false
}

func isSafeInlineCSSValue(val string) bool {
	for i := 0; i < len(val); i++ {
		b := val[i]
		if b == '\\' || b < 0x20 || b == 0x7f {
			return false
		}
	}
	norm := strings.ToLower(normalizeCSSEscapes(val))
	if strings.Contains(norm, "expression(") ||
		strings.Contains(norm, "expression (") ||
		strings.Contains(norm, "image-set") ||
		strings.Contains(norm, "javascript:") ||
		strings.Contains(norm, "vbscript:") ||
		strings.Contains(norm, "livescript:") ||
		strings.Contains(norm, "@import") ||
		strings.Contains(norm, "behavior:") ||
		strings.Contains(norm, "-moz-binding") ||
		strings.Contains(norm, "<") {
		return false
	}
	for i := 0; i < len(norm); {
		idx := strings.Index(norm[i:], "url")
		if idx < 0 {
			break
		}
		pos := i + idx
		if pos > 0 && isCSSIdentByte(norm[pos-1]) {
			i = pos + 3
			continue
		}
		j := pos + 3
		for j < len(norm) && isCSSWhitespace(norm[j]) {
			j++
		}
		if j >= len(norm) || norm[j] != '(' {
			// Reject bare trailing "url" tricks or continue scanning if just a word like "url-path"
			i = pos + 3
			continue
		}
		endIdx, ok := parseSingleCSSURLCall(norm, pos)
		if !ok {
			return false
		}
		if endIdx <= pos {
			i = pos + 3
		} else {
			i = endIdx
		}
	}
	return true
}

// stripCSSImageSets replaces CSS image-set(...) and -webkit-image-set(...) calls (including
// unclosed parentheses) with "none" so bare string URLs cannot bypass url() sanitization.
func stripCSSImageSets(css string) string {
	lower := strings.ToLower(css)
	var out strings.Builder
	i := 0
	for i < len(css) {
		idx := strings.Index(lower[i:], "image-set")
		if idx < 0 {
			out.WriteString(css[i:])
			break
		}
		pos := i + idx
		startPos := pos
		const webkitPrefix = "-webkit-"
		if pos >= len(webkitPrefix) && lower[pos-len(webkitPrefix):pos] == webkitPrefix {
			startPos = pos - len(webkitPrefix)
		}
		if startPos > 0 && isCSSIdentByte(lower[startPos-1]) {
			out.WriteString(css[i : pos+len("image-set")])
			i = pos + len("image-set")
			continue
		}
		j := pos + len("image-set")
		for j < len(css) && isCSSWhitespace(css[j]) {
			j++
		}
		if j >= len(css) || css[j] != '(' {
			out.WriteString(css[i : pos+len("image-set")])
			i = pos + len("image-set")
			continue
		}
		out.WriteString(css[i:startPos])
		out.WriteString("none")
		depth := 1
		k := j + 1
		var inQuote byte
		for k < len(css) && depth > 0 {
			ch := css[k]
			if inQuote != 0 {
				if ch == '\\' && k+1 < len(css) {
					k += 2
					continue
				}
				if ch == inQuote {
					inQuote = 0
				}
				k++
				continue
			}
			switch ch {
			case '"', '\'':
				inQuote = ch
			case '(':
				depth++
			case ')':
				depth--
			case ';', '}':
				if depth > 0 {
					// Unclosed image-set( before declaration/block boundary: stop before ';' or '}'
					depth = 0
					continue
				}
			}
			k++
		}
		i = k
	}
	return out.String()
}

// stripCSSExpressions removes IE `expression(...)` calls, handling nested parentheses.
func stripCSSExpressions(css string) string {
	lower := strings.ToLower(css)
	var out strings.Builder
	i := 0
	for i < len(css) {
		idx := strings.Index(lower[i:], "expression")
		if idx < 0 {
			out.WriteString(css[i:])
			break
		}
		pos := i + idx
		// Ensure word boundary before "expression"
		if pos > 0 && isCSSIdentByte(lower[pos-1]) {
			out.WriteString(css[i : pos+len("expression")])
			i = pos + len("expression")
			continue
		}
		j := pos + len("expression")
		for j < len(css) && isCSSWhitespace(css[j]) {
			j++
		}
		if j < len(css) && css[j] == '(' {
			out.WriteString(css[i:pos])
			depth := 1
			j++
			for j < len(css) && depth > 0 {
				switch css[j] {
				case '(':
					depth++
				case ')':
					depth--
				}
				j++
			}
			i = j
			continue
		}
		out.WriteString(css[i : pos+len("expression")])
		i = pos + len("expression")
	}
	return out.String()
}

// sanitizeCSSURLCalls parses url(...) calls with strict quote and closing-parenthesis validation,
// replacing any unsafe or unclosed URL (javascript:, vbscript:, data:text/html, data:image/svg+xml,
// unclosed quotes/parens) with "none".
func sanitizeCSSURLCalls(css string) string {
	lower := strings.ToLower(css)
	var out strings.Builder
	i := 0
	for i < len(css) {
		idx := strings.Index(lower[i:], "url")
		if idx < 0 {
			out.WriteString(css[i:])
			break
		}
		pos := i + idx
		// Require boundary before "url" (e.g. not "curl(")
		if pos > 0 && isCSSIdentByte(lower[pos-1]) {
			out.WriteString(css[i : pos+3])
			i = pos + 3
			continue
		}
		j := pos + 3
		for j < len(css) && isCSSWhitespace(css[j]) {
			j++
		}
		if j >= len(css) || css[j] != '(' {
			out.WriteString(css[i : pos+3])
			i = pos + 3
			continue
		}

		out.WriteString(css[i:pos])
		endIdx, ok := parseSingleCSSURLCall(css, pos)
		if ok {
			out.WriteString(css[pos:endIdx])
		} else {
			out.WriteString("none")
		}
		if endIdx <= pos {
			i = pos + 3
		} else {
			i = endIdx
		}
	}
	return out.String()
}

// SanitizeCSS strips dangerous CSS constructs (@import, expression, image-set, javascript/vbscript,
// behavior, -moz-binding, unsafe/unclosed url(...), and tag-breakout characters) while keeping
// normal email layout and responsive @media rules intact.
func SanitizeCSS(css string) string {
	s := normalizeCSSEscapes(css)
	// Strip HTML comment wrappers frequently placed inside <style> blocks.
	s = strings.ReplaceAll(s, "<!--", "")
	s = strings.ReplaceAll(s, "-->", "")
	// Eliminate any '<' to make </style> breakout impossible while preserving '>' child combinators.
	s = strings.ReplaceAll(s, "<", "")

	s = cssImportRegex.ReplaceAllString(s, "")
	s = stripCSSExpressions(s)
	s = stripCSSImageSets(s)
	s = cssBehaviorRegex.ReplaceAllString(s, "")
	s = sanitizeCSSURLCalls(s)
	s = cssScriptURLRegex.ReplaceAllString(s, "")
	return strings.TrimSpace(s)
}

// SanitizeEmailHTML safely preserves sanitized <style> blocks alongside bluemonday-cleaned HTML.
func SanitizeEmailHTML(rawHTML string) string {
	rawHTML = sanitizeUTF8(strings.TrimSpace(rawHTML))
	if rawHTML == "" {
		return ""
	}

	var styles []string
	stripped := styleScanRegex.ReplaceAllStringFunc(rawHTML, func(match string) string {
		sub := styleScanRegex.FindStringSubmatch(match)
		if len(sub) >= 2 && sub[1] != "" {
			if cleaned := SanitizeCSS(sub[1]); cleaned != "" {
				styles = append(styles, cleaned)
			}
			return ""
		}
		return match
	})

	cleanBody := htmlPolicy.Sanitize(stripped)
	if len(styles) == 0 {
		return cleanBody
	}
	return "<style type=\"text/css\">\n" + strings.Join(styles, "\n") + "\n</style>\n" + cleanBody
}

func normalizeCID(raw string) string {
	s := strings.TrimSpace(raw)
	s = strings.ReplaceAll(s, "&lt;", "<")
	s = strings.ReplaceAll(s, "&gt;", ">")
	s = strings.Trim(s, "<> \t\r\n")
	if decoded, err := url.PathUnescape(s); err == nil {
		s = strings.Trim(strings.TrimSpace(decoded), "<>")
	} else if decoded, err := url.QueryUnescape(s); err == nil {
		s = strings.Trim(strings.TrimSpace(decoded), "<>")
	}
	return strings.ToLower(strings.TrimSpace(s))
}

// ReplaceCIDReferences replaces cid:/CID: references in HTML with attachment URLs,
// supporting case-insensitive matching, URL decoding, and angle-bracket cleanup.
func ReplaceCIDReferences(bodyHTML string, atts []AttachmentMeta) string {
	if bodyHTML == "" || len(atts) == 0 {
		return bodyHTML
	}
	byCID := make(map[string]string, len(atts)*2)
	for _, a := range atts {
		if strings.TrimSpace(a.ContentID) == "" {
			continue
		}
		target := "/api/v1/attachments/" + a.ID.String()
		norm := normalizeCID(a.ContentID)
		if norm != "" {
			byCID[norm] = target
		}
		rawLower := strings.ToLower(strings.Trim(strings.TrimSpace(a.ContentID), "<>"))
		if rawLower != "" {
			byCID[rawLower] = target
		}
	}
	if len(byCID) == 0 {
		return bodyHTML
	}

	return cidAttrRegex.ReplaceAllStringFunc(bodyHTML, func(match string) string {
		sub := cidAttrRegex.FindStringSubmatch(match)
		if len(sub) < 2 {
			return match
		}
		key := normalizeCID(sub[1])
		if target, ok := byCID[key]; ok {
			return target
		}
		rawLower := strings.ToLower(strings.Trim(strings.TrimSpace(sub[1]), "<>"))
		if target, ok := byCID[rawLower]; ok {
			return target
		}
		return match
	})
}

// ParseListUnsubscribe extracts preferred unsubscribe URL (https > mailto > http)
// and whether RFC 8058 one-click POST is supported.
func ParseListUnsubscribe(listUnsub, listUnsubPost string) (string, bool) {
	listUnsub = strings.TrimSpace(listUnsub)
	if listUnsub == "" {
		return "", false
	}
	candidates := make([]string, 0, 4)
	for _, m := range unsubAngleRegex.FindAllStringSubmatch(listUnsub, -1) {
		if len(m) >= 2 {
			if c := strings.TrimSpace(m[1]); c != "" {
				candidates = append(candidates, c)
			}
		}
	}
	if len(candidates) == 0 {
		for _, part := range strings.Split(listUnsub, ",") {
			if c := strings.TrimSpace(strings.Trim(part, "<>")); c != "" {
				candidates = append(candidates, c)
			}
		}
	}

	var httpsURL, mailtoURL, httpURL string
	for _, c := range candidates {
		u, err := url.Parse(c)
		if err != nil {
			continue
		}
		switch strings.ToLower(u.Scheme) {
		case "https":
			if httpsURL == "" && u.Host != "" {
				httpsURL = c
			}
		case "mailto":
			if mailtoURL == "" && (u.Opaque != "" || u.Path != "") {
				mailtoURL = c
			}
		case "http":
			if httpURL == "" && u.Host != "" {
				httpURL = c
			}
		}
	}

	chosen := httpsURL
	if chosen == "" {
		chosen = mailtoURL
	}
	if chosen == "" {
		chosen = httpURL
	}
	if chosen == "" {
		return "", false
	}

	oneClick := strings.HasPrefix(strings.ToLower(chosen), "https://") &&
		strings.Contains(strings.ToLower(listUnsubPost), "list-unsubscribe=one-click")
	return chosen, oneClick
}

// ParseAuthenticationResults extracts SPF/DKIM/DMARC verdicts from Authentication-Results headers.
func ParseAuthenticationResults(headers []string) *AuthResults {
	var cleaned []string
	res := &AuthResults{}
	for _, h := range headers {
		h = sanitizeUTF8(strings.TrimSpace(whitespaceRegex.ReplaceAllString(h, " ")))
		if h == "" {
			continue
		}
		cleaned = append(cleaned, h)
		if res.SPF == "" {
			if m := authSPFRegex.FindStringSubmatch(h); len(m) >= 2 {
				res.SPF = strings.ToLower(m[1])
			}
		}
		if res.DKIM == "" {
			if m := authDKIMRegex.FindStringSubmatch(h); len(m) >= 2 {
				res.DKIM = strings.ToLower(m[1])
			}
		}
		if res.DMARC == "" {
			if m := authDMARCRegex.FindStringSubmatch(h); len(m) >= 2 {
				res.DMARC = strings.ToLower(m[1])
			}
		}
	}
	if len(cleaned) == 0 {
		return nil
	}
	raw := strings.Join(cleaned, " | ")
	if runes := []rune(raw); len(runes) > 2000 {
		raw = string(runes[:2000])
	}
	res.Raw = raw
	return res
}

func ParseRawEmail(raw []byte, fallbackDate time.Time) (*ParsedEmail, error) {
	env, err := enmime.ReadEnvelope(bytes.NewReader(raw))
	if err != nil {
		return nil, fmt.Errorf("mail.ParseRawEmail: enmime read: %w", err)
	}

	out := &ParsedEmail{
		RFCMessageID: NormalizeMessageID(env.GetHeader("Message-ID")),
		InReplyTo:    NormalizeMessageID(env.GetHeader("In-Reply-To")),
		References:   ParseReferences(env.GetHeader("References")),
		To:           []Address{},
		Cc:           []Address{},
		ReplyTo:      []Address{},
		Subject:      sanitizeUTF8(strings.TrimSpace(env.GetHeader("Subject"))),
		SentAt:       fallbackDate,
	}

	if dt, err := env.Date(); err == nil && !dt.IsZero() {
		out.SentAt = dt.UTC()
	} else if out.SentAt.IsZero() {
		out.SentAt = time.Now().UTC()
	}

	if addrs, err := env.AddressList("From"); err == nil && len(addrs) > 0 {
		out.From = toAddress(addrs[0])
	} else if rawFrom := env.GetHeader("From"); rawFrom != "" {
		out.From = parseSingleAddressFallback(rawFrom)
	}
	if addrs, err := env.AddressList("To"); err == nil {
		out.To = toAddressSlice(addrs)
	}
	if addrs, err := env.AddressList("Cc"); err == nil {
		out.Cc = toAddressSlice(addrs)
	}
	if addrs, err := env.AddressList("Reply-To"); err == nil {
		out.ReplyTo = toAddressSlice(addrs)
	}

	out.ListUnsubscribeURL, out.ListUnsubscribePost = ParseListUnsubscribe(
		env.GetHeader("List-Unsubscribe"),
		env.GetHeader("List-Unsubscribe-Post"),
	)
	authHeaders := env.GetHeaderValues("Authentication-Results")
	if len(authHeaders) == 0 {
		authHeaders = env.GetHeaderValues("ARC-Authentication-Results")
	}
	out.AuthResults = ParseAuthenticationResults(authHeaders)
	out.OTPHint = readOTPHeader(env.GetHeaderValues("OTP-Token"))

	out.BodyText = sanitizeUTF8(strings.TrimSpace(env.Text))
	rawHTML := sanitizeUTF8(strings.TrimSpace(env.HTML))
	if rawHTML != "" {
		out.BodyHTML = SanitizeEmailHTML(rawHTML)
		if out.OTPHint == "" && strings.Contains(strings.ToLower(otpPrefix(rawHTML, otpHTMLLimit)), "one-time-code") {
			_, _, out.OTPHint = readOTPHTML(otpPrefix(rawHTML, otpHTMLLimit))
		}
	} else if out.BodyText != "" {
		out.BodyHTML = "<pre style=\"white-space:pre-wrap;font-family:inherit;margin:0\">" +
			htmlEscape(out.BodyText) + "</pre>"
	}

	out.Snippet = buildSnippet(out.BodyText, out.BodyHTML)
	searchBodyText := effectiveSearchBodyText(out.BodyText, out.BodyHTML)
	out.SearchText = buildSearchText(out.Subject, out.From, out.To, searchBodyText)

	for _, att := range env.Attachments {
		out.Attachments = append(out.Attachments, ParsedAttachment{
			Filename:    fallbackFilename(sanitizeUTF8(att.FileName), att.ContentType),
			ContentType: att.ContentType,
			ContentID:   strings.Trim(strings.TrimSpace(att.ContentID), "<>"),
			IsInline:    false,
			Content:     att.Content,
		})
	}
	for _, inl := range env.Inlines {
		out.Attachments = append(out.Attachments, ParsedAttachment{
			Filename:    fallbackFilename(sanitizeUTF8(inl.FileName), inl.ContentType),
			ContentType: inl.ContentType,
			ContentID:   strings.Trim(strings.TrimSpace(inl.ContentID), "<>"),
			IsInline:    true,
			Content:     inl.Content,
		})
	}

	out.CalendarEvent = extractCalendarEventFromEnvelope(env)

	return out, nil
}

// ParseOversizedEmailSummary parses headers/prefix of an oversized raw email without loading full attachments.
func ParseOversizedEmailSummary(prefix []byte, totalBytes int64, fallbackDate time.Time) *ParsedEmail {
	if parsed, err := ParseRawEmail(prefix, fallbackDate); err == nil {
		parsed.Attachments = nil
		notice := fmt.Sprintf("\n\n[Original message size (%.1f MiB) exceeds the per-message limit; raw body and attachments were skipped and only the summary was retained. Please view the full message in your original mail client.]", float64(totalBytes)/(1024*1024))
		parsed.BodyText = strings.TrimSpace(parsed.BodyText) + notice
		parsed.BodyHTML = "<pre style=\"white-space:pre-wrap;font-family:inherit;margin:0\">" + htmlEscape(parsed.BodyText) + "</pre>"
		parsed.Snippet = buildSnippet(parsed.BodyText, parsed.BodyHTML)
		return parsed
	}

	out := &ParsedEmail{
		To:         []Address{},
		Cc:         []Address{},
		ReplyTo:    []Address{},
		References: []string{},
		SentAt:     fallbackDate,
	}
	if out.SentAt.IsZero() {
		out.SentAt = time.Now().UTC()
	}
	if msg, err := netmail.ReadMessage(bytes.NewReader(prefix)); err == nil {
		out.RFCMessageID = NormalizeMessageID(msg.Header.Get("Message-ID"))
		out.InReplyTo = NormalizeMessageID(msg.Header.Get("In-Reply-To"))
		out.References = ParseReferences(msg.Header.Get("References"))
		out.Subject = sanitizeUTF8(strings.TrimSpace(msg.Header.Get("Subject")))
		if from := msg.Header.Get("From"); from != "" {
			out.From = parseSingleAddressFallback(from)
		}
		if addrs, err := msg.Header.AddressList("To"); err == nil {
			out.To = toAddressSlice(addrs)
		}
		if addrs, err := msg.Header.AddressList("Cc"); err == nil {
			out.Cc = toAddressSlice(addrs)
		}
		if addrs, err := msg.Header.AddressList("Reply-To"); err == nil {
			out.ReplyTo = toAddressSlice(addrs)
		}
		if dt, err := msg.Header.Date(); err == nil && !dt.IsZero() {
			out.SentAt = dt.UTC()
		}
		out.ListUnsubscribeURL, out.ListUnsubscribePost = ParseListUnsubscribe(
			msg.Header.Get("List-Unsubscribe"),
			msg.Header.Get("List-Unsubscribe-Post"),
		)
		authHeaders := msg.Header["Authentication-Results"]
		if len(authHeaders) == 0 {
			authHeaders = msg.Header["Arc-Authentication-Results"]
		}
		out.AuthResults = ParseAuthenticationResults(authHeaders)
		out.OTPHint = readOTPHeader(msg.Header["Otp-Token"])
	}
	out.BodyText = fmt.Sprintf("[Original message size (%.1f MiB) exceeds the per-message limit; raw body and attachments were skipped and only the summary was retained.]", float64(totalBytes)/(1024*1024))
	out.BodyHTML = "<p>" + htmlEscape(out.BodyText) + "</p>"
	out.Snippet = buildSnippet(out.BodyText, out.BodyHTML)
	searchBodyText := effectiveSearchBodyText(out.BodyText, out.BodyHTML)
	out.SearchText = buildSearchText(out.Subject, out.From, out.To, searchBodyText)
	return out
}

func toAddress(a *netmail.Address) Address {
	return Address{
		Name:  sanitizeUTF8(strings.TrimSpace(a.Name)),
		Email: strings.ToLower(strings.TrimSpace(a.Address)),
	}
}

func toAddressSlice(list []*netmail.Address) []Address {
	out := make([]Address, 0, len(list))
	for _, a := range list {
		if a == nil {
			continue
		}
		out = append(out, toAddress(a))
	}
	return out
}

func parseSingleAddressFallback(raw string) Address {
	raw = sanitizeUTF8(strings.TrimSpace(raw))
	if a, err := netmail.ParseAddress(raw); err == nil {
		return toAddress(a)
	}
	return Address{Email: strings.ToLower(strings.Trim(raw, "<> "))}
}

func extractPlainTextFromHTML(bodyHTML string) string {
	if bodyHTML == "" {
		return ""
	}
	noStyle := styleTagStrip.ReplaceAllString(bodyHTML, " ")
	spaced := blockTagBreakRegex.ReplaceAllString(noStyle, " ")
	stripped := bluemonday.StrictPolicy().Sanitize(spaced)
	unescaped := html.UnescapeString(stripped)
	unescaped = strings.ReplaceAll(unescaped, "\u00a0", " ")
	return sanitizeUTF8(strings.TrimSpace(whitespaceRegex.ReplaceAllString(unescaped, " ")))
}

func effectiveSearchBodyText(bodyText, bodyHTML string) string {
	if strings.TrimSpace(bodyText) != "" {
		return bodyText
	}
	if strings.TrimSpace(bodyHTML) != "" {
		return extractPlainTextFromHTML(bodyHTML)
	}
	return ""
}

func buildSnippet(bodyText, bodyHTML string) string {
	src := bodyText
	if src == "" && bodyHTML != "" {
		src = extractPlainTextFromHTML(bodyHTML)
	}
	src = strings.TrimSpace(whitespaceRegex.ReplaceAllString(src, " "))
	runes := []rune(src)
	if len(runes) > 180 {
		return string(runes[:180]) + "…"
	}
	return string(runes)
}

func buildSearchText(subject string, from Address, to []Address, bodyText string) string {
	var b strings.Builder
	b.WriteString(subject)
	b.WriteByte(' ')
	b.WriteString(from.Name)
	b.WriteByte(' ')
	b.WriteString(from.Email)
	for _, t := range to {
		b.WriteByte(' ')
		b.WriteString(t.Name)
		b.WriteByte(' ')
		b.WriteString(t.Email)
	}
	if bodyText != "" {
		b.WriteByte(' ')
		runes := []rune(bodyText)
		if len(runes) > 8000 {
			b.WriteString(string(runes[:8000]))
		} else {
			b.WriteString(bodyText)
		}
	}
	return strings.TrimSpace(whitespaceRegex.ReplaceAllString(b.String(), " "))
}

func fallbackFilename(name, contentType string) string {
	if name != "" {
		return name
	}
	if strings.HasPrefix(contentType, "image/") {
		return "inline." + strings.TrimPrefix(contentType, "image/")
	}
	return "attachment.bin"
}

func htmlEscape(s string) string {
	r := strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;", `"`, "&quot;")
	return r.Replace(s)
}

func sanitizeUTF8(s string) string {
	if utf8.ValidString(s) {
		return strings.ReplaceAll(s, "\x00", "")
	}
	return strings.ReplaceAll(strings.ToValidUTF8(s, ""), "\x00", "")
}
