package mail

import (
	"bytes"
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/emersion/go-imap/v2"
	"github.com/google/uuid"
	"golang.org/x/oauth2"

	"bryfo/internal/storage"
)

func TestSanitizeEmailHTMLPreservesSafeStyleAndLayoutAttrs(t *testing.T) {
	rawHTML := `
<html>
<head>
<style>
@import url("https://evil.test/leak.css");
@im\70 ort "https://evil.test/obfuscated.css";
body { margin: 0; font-family: Arial, sans-serif; background-color: #f6f8fa; }
table > tbody > tr > td { padding: 12px; }
.evil1 { width: expression(alert(1)); }
.evil2 { width: e\78 pression(alert(2)); }
.evil3 { behavior: url(xss.htc); -moz-binding: url("http://evil.test/xbl.xml#xss"); }
.evil4 { background-image: url("javascript:alert(1)"); }
.evil5 { background-image: url("vbscript:msgbox(1)"); }
.evil6 { background-image: url("data:text/html,<script>alert(1)</script>"); }
.evil7 { background-image: url("data:image/svg+xml,<svg onload=alert(1)>"); }
.evil8 { background-image: url("https://cdn.example.com/bg.png"); }
.evil9 { background-image: url("//cdn.example.com/proto.png"); }
.evil10 { background-image: url("/api/v1/proxy/image?url=https://evil.test/p.png"); }
.safe-cid { background-image: url("cid:bg@example.com"); }
.safe-data { background-image: url("data:image/png;base64,iVBORw0KGgo="); }
@media (max-width: 600px) { .card { width: 100% !important; } }
</style>
<style>/* breakout attempt */ </style><script>alert("xss")</script>
</head>
<body>
<table width="600" cellpadding="8" cellspacing="0" border="0" bgcolor="#ffffff" align="center" background="cid:tile@example.com">
  <tr background="https://cdn.example.com/remote-tile.png">
    <td valign="top" style="color: #222222; background-color: #fafafa; padding: 16px; background-image: url(javascript:alert(1))">
      <p style="background: url(data\09:image/svg+xml;base64,PHN2Zz4=)">Hello styled email</p>
    </td>
    <td background="javascript:alert(9)" style="width: expression(alert(3)); background-image: url(https://evil.test/inline.png); color: green">
      Safe text
    </td>
  </tr>
</table>
</body>
</html>`

	cleaned := SanitizeEmailHTML(rawHTML)

	// Safe <style> rules preserved
	if !strings.Contains(cleaned, "<style") {
		t.Fatalf("expected <style> block to be preserved, got: %s", cleaned)
	}
	if !strings.Contains(cleaned, "background-color: #f6f8fa") {
		t.Errorf("expected body background-color preserved, got: %s", cleaned)
	}
	if !strings.Contains(cleaned, "@media (max-width: 600px)") {
		t.Errorf("expected @media responsive rule preserved, got: %s", cleaned)
	}
	if !strings.Contains(cleaned, "table > tbody > tr > td") {
		t.Errorf("expected CSS child combinator '>' preserved, got: %s", cleaned)
	}
	if !strings.Contains(cleaned, "cid:bg@example.com") {
		t.Errorf("expected safe cid: url() preserved, got: %s", cleaned)
	}
	if !strings.Contains(cleaned, "data:image/png;base64") {
		t.Errorf("expected safe raster data:image/png preserved, got: %s", cleaned)
	}

	// Safe table layout attributes preserved (only cid: allowed on background="...")
	for _, want := range []string{`width="600"`, `cellpadding="8"`, `cellspacing="0"`, `border="0"`, `bgcolor="#ffffff"`, `align="center"`, `valign="top"`, `background="cid:tile@example.com"`} {
		if !strings.Contains(cleaned, want) {
			t.Errorf("expected table layout attribute %s to be preserved in:\n%s", want, cleaned)
		}
	}

	// Dangerous CSS, remote beacons & XSS vectors stripped
	forbidden := []string{
		"@import",
		"evil.test",
		"cdn.example.com",
		"/api/v1/proxy/image",
		`data\09:`,
		"expression(",
		"javascript:",
		"vbscript:",
		"behavior:",
		"-moz-binding",
		"data:text/html",
		"data:image/svg+xml",
		"<script",
		"alert(",
	}
	lower := strings.ToLower(cleaned)
	for _, bad := range forbidden {
		if strings.Contains(lower, strings.ToLower(bad)) {
			t.Errorf("dangerous token %q leaked into sanitized HTML:\n%s", bad, cleaned)
		}
	}
}

func TestSanitizeCSSBreakoutPrevention(t *testing.T) {
	in := `body { color: red; } </style><img src=x onerror=alert(1)> .ok { font-size: 14px; }`
	out := SanitizeCSS(in)
	if strings.Contains(out, "<") {
		t.Fatalf("expected '<' stripped from CSS to prevent tag breakout, got: %s", out)
	}
	if !strings.Contains(out, "color: red") || !strings.Contains(out, "font-size: 14px") {
		t.Fatalf("expected valid rules preserved, got: %s", out)
	}
}

func TestReplaceCIDReferencesCaseInsensitiveAndURLDecoded(t *testing.T) {
	att1 := AttachmentMeta{ID: uuid.New(), ContentID: "<Image001@Example.COM>", IsInline: true}
	att2 := AttachmentMeta{ID: uuid.New(), ContentID: "logo part@mail.test", IsInline: true}

	html := `
		<img src="cid:image001@example.com">
		<img src="CID:IMAGE001@EXAMPLE.COM">
		<img src="cid:%3CImage001%40Example.COM%3E">
		<img src="CiD:logo%20part%40mail.test">
		<img src="cid:unknown@none.test">
	`
	out := ReplaceCIDReferences(html, []AttachmentMeta{att1, att2})
	want1 := "/api/v1/attachments/" + att1.ID.String()
	want2 := "/api/v1/attachments/" + att2.ID.String()

	if count := strings.Count(out, want1); count != 3 {
		t.Fatalf("expected 3 replacements for att1 (%s), got %d in:\n%s", want1, count, out)
	}
	if !strings.Contains(out, want2) {
		t.Fatalf("expected URL-decoded cid replacement for att2 (%s) in:\n%s", want2, out)
	}
	if !strings.Contains(out, "cid:unknown@none.test") {
		t.Fatalf("expected unmatched cid to remain unchanged in:\n%s", out)
	}
}

func TestBuildSMTPMessageMultipartAlternativeOrderRFC2046(t *testing.T) {
	m, err := BuildSMTPMessage(OutgoingMessage{
		FromName:  "Alice",
		FromEmail: "alice@example.com",
		To:        []string{"bob@example.com"},
		Subject:   "RFC 2046 Order Test",
		BodyText:  "Plain text version",
		BodyHTML:  "<h1>HTML version</h1><p>Rich content</p>",
	})
	if err != nil {
		t.Fatalf("BuildSMTPMessage: %v", err)
	}
	var buf bytes.Buffer
	if _, err := m.WriteTo(&buf); err != nil {
		t.Fatalf("WriteTo: %v", err)
	}
	raw := buf.String()
	lower := strings.ToLower(raw)

	if !strings.Contains(lower, "multipart/alternative") {
		t.Fatalf("expected multipart/alternative container, got:\n%s", raw)
	}
	plainIdx := strings.Index(lower, "content-type: text/plain")
	htmlIdx := strings.Index(lower, "content-type: text/html")
	if plainIdx < 0 || htmlIdx < 0 {
		t.Fatalf("expected both text/plain and text/html parts, plainIdx=%d htmlIdx=%d\n%s", plainIdx, htmlIdx, raw)
	}
	if plainIdx >= htmlIdx {
		t.Fatalf("RFC 2046 violation: text/plain (%d) must appear BEFORE text/html (%d)\n%s", plainIdx, htmlIdx, raw)
	}
}

func TestParseListUnsubscribeAndAuthResults(t *testing.T) {
	// Prefer HTTPS over mailto, and detect RFC 8058 one-click
	u, oneClick := ParseListUnsubscribe(
		"<mailto:unsub@news.example.com?subject=unsubscribe>, <https://news.example.com/unsub?tok=abc>",
		"List-Unsubscribe=One-Click",
	)
	if u != "https://news.example.com/unsub?tok=abc" || !oneClick {
		t.Fatalf("unexpected unsubscribe parse: url=%q oneClick=%v", u, oneClick)
	}

	// Mailto-only must not claim oneClick even if post header is set
	u2, oneClick2 := ParseListUnsubscribe("<mailto:leave@lists.example.org>", "List-Unsubscribe=One-Click")
	if u2 != "mailto:leave@lists.example.org" || oneClick2 {
		t.Fatalf("unexpected mailto-only parse: url=%q oneClick=%v", u2, oneClick2)
	}

	// Parse raw email with Authentication-Results & List-Unsubscribe headers
	raw := strings.Join([]string{
		"From: Newsletter <news@stripe.com>",
		"To: user@example.com",
		"Subject: Monthly Digest",
		"List-Unsubscribe: <mailto:unsub@stripe.com>, <https://stripe.com/unsub/123>",
		"List-Unsubscribe-Post: List-Unsubscribe=One-Click",
		"Authentication-Results: mx.google.com; dkim=pass header.i=@stripe.com; spf=pass (google.com: domain of news@stripe.com); dmarc=pass (p=REJECT)",
		"MIME-Version: 1.0",
		"Content-Type: text/html; charset=utf-8",
		"",
		"<style>p { color: #333; }</style><p>Hello Stripe</p>",
	}, "\r\n")

	parsed, err := ParseRawEmail([]byte(raw), time.Now())
	if err != nil {
		t.Fatalf("ParseRawEmail: %v", err)
	}
	if parsed.ListUnsubscribeURL != "https://stripe.com/unsub/123" || !parsed.ListUnsubscribePost {
		t.Fatalf("unexpected parsed unsubscribe: %q %v", parsed.ListUnsubscribeURL, parsed.ListUnsubscribePost)
	}
	if parsed.AuthResults == nil {
		t.Fatal("expected AuthResults to be populated")
	}
	if parsed.AuthResults.SPF != "pass" || parsed.AuthResults.DKIM != "pass" || parsed.AuthResults.DMARC != "pass" {
		t.Fatalf("unexpected AuthResults: %+v", parsed.AuthResults)
	}
	// Snippet should not contain CSS text from <style>
	if strings.Contains(parsed.Snippet, "color: #333") {
		t.Fatalf("style block leaked into snippet: %q", parsed.Snippet)
	}
}

func TestParseSearchQuery(t *testing.T) {
	q := ParseSearchQuery(`from:github.com to:"Alice Smith" subject:"Q4 Budget" has:attachment is:unread is:starred after:2026-01-15 before:2026-02-20 invoice "payment receipt"`)

	if len(q.From) != 1 || q.From[0] != "github.com" {
		t.Fatalf("unexpected From: %+v", q.From)
	}
	if len(q.To) != 1 || q.To[0] != "Alice Smith" {
		t.Fatalf("unexpected To: %+v", q.To)
	}
	if len(q.Subject) != 1 || q.Subject[0] != "Q4 Budget" {
		t.Fatalf("unexpected Subject: %+v", q.Subject)
	}
	if q.HasAttachment == nil || !*q.HasAttachment {
		t.Fatalf("expected HasAttachment=true, got %v", q.HasAttachment)
	}
	if q.IsUnread == nil || !*q.IsUnread {
		t.Fatalf("expected IsUnread=true, got %v", q.IsUnread)
	}
	if q.IsStarred == nil || !*q.IsStarred {
		t.Fatalf("expected IsStarred=true, got %v", q.IsStarred)
	}
	if q.After == nil || q.After.Format("2006-01-02") != "2026-01-15" {
		t.Fatalf("unexpected After: %v", q.After)
	}
	if q.Before == nil || q.Before.Format("2006-01-02") != "2026-02-20" {
		t.Fatalf("unexpected Before: %v", q.Before)
	}
	if len(q.FreeText) != 2 || q.FreeText[0] != "invoice" || q.FreeText[1] != "payment receipt" {
		t.Fatalf("unexpected FreeText: %+v", q.FreeText)
	}

	// Verify SQL parameterization produces expected placeholders & args
	conds, args, nextIdx := appendSearchSQL(q, []string{"t.user_id = $1"}, []any{"u1"}, 2)
	if len(conds) < 9 || len(args) < 8 || nextIdx != len(args)+1 {
		t.Fatalf("unexpected SQL build: conds=%d args=%d nextIdx=%d", len(conds), len(args), nextIdx)
	}
}

func TestEvaluateMailRulesPriorityAndActions(t *testing.T) {
	r1 := MailRule{
		ID:        uuid.New(),
		Name:      "Auto archive newsletters",
		Priority:  20,
		Enabled:   true,
		MatchMode: "all",
		Conditions: []RuleCondition{
			{Field: "from", Operator: "ends_with", Value: "@newsletter.dev"},
			{Field: "subject", Operator: "contains", Value: "weekly"},
		},
		Actions: []RuleAction{
			{Type: "archive"},
			{Type: "mark_read"},
			{Type: "add_label", Value: "Digest"},
			{Type: "skip_ai"},
		},
	}
	r2 := MailRule{
		ID:        uuid.New(),
		Name:      "Disabled rule",
		Priority:  5,
		Enabled:   false,
		MatchMode: "any",
		Conditions: []RuleCondition{
			{Field: "from", Operator: "contains", Value: "@newsletter.dev"},
		},
		Actions: []RuleAction{{Type: "move_trash"}},
	}
	r3 := MailRule{
		ID:        uuid.New(),
		Name:      "Attachment regex rule",
		Priority:  10,
		Enabled:   true,
		MatchMode: "any",
		Conditions: []RuleCondition{
			{Field: "has_attachment", Operator: "is_true"},
			{Field: "subject", Operator: "regex", Value: `invoice\s+#\d+`},
		},
		Actions: []RuleAction{
			{Type: "add_label", Value: "Finance"},
			{Type: "add_label", Value: "Digest"}, // duplicate label should dedupe
		},
	}

	res := EvaluateRules([]MailRule{r1, r2, r3}, RuleEvalInput{
		FromEmail:     "bot@newsletter.dev",
		Subject:       "Weekly Invoice #402",
		FolderRole:    "inbox",
		HasAttachment: false,
	})
	if len(res.MatchedRuleIDs) != 2 {
		t.Fatalf("expected 2 matched rules, got %d", len(res.MatchedRuleIDs))
	}
	if res.MatchedRuleIDs[0] != r3.ID || res.MatchedRuleIDs[1] != r1.ID {
		t.Fatalf("expected priority order [r3, r1], got %v", res.MatchedRuleIDs)
	}
	if !res.Archive || !res.MarkRead || !res.SkipAI || res.MoveTrash {
		t.Fatalf("unexpected rule actions: %+v", res)
	}
	if len(res.AddLabels) != 2 || res.AddLabels[0] != "Finance" || res.AddLabels[1] != "Digest" {
		t.Fatalf("unexpected deduped labels: %+v", res.AddLabels)
	}

	// Invalid regex rejected during validation
	bad := MailRuleInput{
		Name:       "Bad Regex",
		Conditions: []RuleCondition{{Field: "subject", Operator: "regex", Value: "[unclosed"}},
		Actions:    []RuleAction{{Type: "archive"}},
	}
	if err := ValidateMailRuleInput(&bad); err == nil {
		t.Fatal("expected invalid regex to fail validation")
	}
}

func TestSSRFGuardAndImageProxyLimits(t *testing.T) {
	blockedIPs := []string{
		"127.0.0.1", "10.0.0.5", "172.16.1.1", "192.168.1.1",
		"169.254.169.254", "100.64.0.1", "0.0.0.0", "::1", "fe80::1", "fc00::1", "fd00:ec2::254",
	}
	for _, s := range blockedIPs {
		if !IsBlockedSSRFIP(net.ParseIP(s)) {
			t.Errorf("expected IP %s to be blocked", s)
		}
	}
	if IsBlockedSSRFIP(net.ParseIP("93.184.216.34")) {
		t.Errorf("expected public IP 93.184.216.34 to be allowed")
	}

	if _, err := ValidatePublicHTTPURL("http://169.254.169.254/latest/meta-data/", false); err == nil {
		t.Fatal("expected metadata URL blocked")
	}
	if _, err := ValidatePublicHTTPURL("file:///etc/passwd", false); err == nil {
		t.Fatal("expected file:// scheme blocked")
	}

	// Test fetchProxiedImage with local httptest server (bypassing DNS dial guard via direct client)
	pngBytes := []byte("\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR\x00\x00\x00\x01\x00\x00\x00\x01\x08\x06\x00\x00\x00\x1f\x15\xc4\x89")
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Referer") != "" || r.Header.Get("Cookie") != "" {
			t.Errorf("expected Referer and Cookie stripped, got Referer=%q Cookie=%q", r.Header.Get("Referer"), r.Header.Get("Cookie"))
		}
		switch r.URL.Path {
		case "/ok.png":
			w.Header().Set("Content-Type", "image/png")
			_, _ = w.Write(pngBytes)
		case "/html":
			w.Header().Set("Content-Type", "text/html")
			_, _ = w.Write([]byte("<html>not an image</html>"))
		case "/huge":
			w.Header().Set("Content-Type", "image/png")
			_, _ = w.Write(bytes.Repeat([]byte("A"), maxProxyImageBytes+16))
		case "/icon.svg":
			w.Header().Set("Content-Type", "image/svg+xml")
			_, _ = w.Write([]byte(`<svg xmlns="http://www.w3.org/2000/svg"><script>alert(1)</script></svg>`))
		case "/spoof.png":
			w.Header().Set("Content-Type", "image/png")
			_, _ = w.Write([]byte(`<html><body>spoofed</body></html>`))
		}
	}))
	defer ts.Close()

	img, err := fetchProxiedImage(context.Background(), ts.Client(), ts.URL+"/ok.png")
	if err != nil || img.ContentType != "image/png" || !bytes.Equal(img.Data, pngBytes) || !IsSafeInlineRasterImage(img.Data, img.ContentType) {
		t.Fatalf("expected valid inline raster proxied image, got img=%+v err=%v", img, err)
	}
	svgImg, err := fetchProxiedImage(context.Background(), ts.Client(), ts.URL+"/icon.svg")
	if err != nil || svgImg.ContentType != "image/svg+xml" || IsSafeInlineRasterImage(svgImg.Data, svgImg.ContentType) {
		t.Fatalf("expected svg to disallow inline raster rendering, got img=%+v err=%v", svgImg, err)
	}
	if _, err := fetchProxiedImage(context.Background(), ts.Client(), ts.URL+"/spoof.png"); err != ErrUnsupportedMedia {
		t.Fatalf("expected ErrUnsupportedMedia for spoofed HTML with image/png header, got %v", err)
	}
	if _, err := fetchProxiedImage(context.Background(), ts.Client(), ts.URL+"/html"); err != ErrUnsupportedMedia {
		t.Fatalf("expected ErrUnsupportedMedia for text/html, got %v", err)
	}
	if _, err := fetchProxiedImage(context.Background(), ts.Client(), ts.URL+"/huge"); err != ErrImageTooLarge {
		t.Fatalf("expected ErrImageTooLarge for >5MB payload, got %v", err)
	}
}

func TestIDLEBackoffResetAndFolderWhitelist(t *testing.T) {
	// Short drop increases backoff exponentially up to max
	b := nextIDLEBackoff(5*time.Second, 5*time.Second, 2*time.Minute, 10*time.Second, 60*time.Second)
	if b != 10*time.Second {
		t.Fatalf("expected 10s backoff, got %v", b)
	}
	b = nextIDLEBackoff(90*time.Second, 5*time.Second, 2*time.Minute, 5*time.Second, 60*time.Second)
	if b != 2*time.Minute {
		t.Fatalf("expected capped 2m backoff, got %v", b)
	}
	// Healthy connection > 60s resets backoff to 5s
	b = nextIDLEBackoff(2*time.Minute, 5*time.Second, 2*time.Minute, 75*time.Second, 60*time.Second)
	if b != 5*time.Second {
		t.Fatalf("expected reset to 5s after healthy session, got %v", b)
	}

	// Folder whitelist checks
	if !shouldSyncFolder("[Gmail]/All Mail", "archive", []imap.MailboxAttr{imap.MailboxAttrAll}) {
		t.Fatal("expected [Gmail]/All Mail (archive) to be synced")
	}
	if !shouldSyncFolder("Archive", "archive", []imap.MailboxAttr{imap.MailboxAttrArchive}) {
		t.Fatal("expected Archive to be synced")
	}
	if !shouldSyncFolder("Work/Receipts", "custom", nil) {
		t.Fatal("expected custom mail folder Work/Receipts to be synced")
	}
	if shouldSyncFolder("[Gmail]", "custom", []imap.MailboxAttr{imap.MailboxAttrNoSelect}) {
		t.Fatal("expected \\Noselect folder to be skipped")
	}
	if shouldSyncFolder("Calendar", "custom", nil) {
		t.Fatal("expected non-mail folder Calendar to be skipped")
	}
	if got := DetectFolderRole("[Gmail]/所有邮件", []imap.MailboxAttr{imap.MailboxAttrAll}); got != "archive" {
		t.Fatalf("expected \\All attr to map to archive, got %q", got)
	}
}

func TestOAuthConcurrentRefreshSingleFlight(t *testing.T) {
	accID := uuid.New()
	userID := uuid.New()
	var refreshCalls atomic.Int32

	var storeMu sync.Mutex
	storedSecret := AccountSecret{
		AccessToken:  "expired-token",
		RefreshToken: "rotating-rt-1",
		Expiry:       time.Now().Add(-5 * time.Minute),
	}

	svc := &Service{
		oauthReloadSecretFn: func(_ context.Context, _, _ uuid.UUID) (*AccountSecret, error) {
			storeMu.Lock()
			defer storeMu.Unlock()
			cp := storedSecret
			return &cp, nil
		},
		oauthRefreshTokenFn: func(_ context.Context, _ *Account, sec *AccountSecret) (*oauth2.Token, error) {
			refreshCalls.Add(1)
			time.Sleep(40 * time.Millisecond)
			return &oauth2.Token{
				AccessToken:  "fresh-token-v2",
				RefreshToken: "rotating-rt-2",
				Expiry:       time.Now().Add(1 * time.Hour),
			}, nil
		},
		oauthSaveSecretFn: func(_ context.Context, _, _ uuid.UUID, sec AccountSecret) error {
			storeMu.Lock()
			defer storeMu.Unlock()
			storedSecret = sec
			return nil
		},
	}

	acc := &Account{ID: accID, UserID: userID, Email: "user@outlook.com", AuthType: "xoauth2_microsoft"}
	var wg sync.WaitGroup
	tokens := make([]string, 10)
	errs := make([]error, 10)
	for i := 0; i < 10; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			secCopy := AccountSecret{
				AccessToken:  "expired-token",
				RefreshToken: "rotating-rt-1",
				Expiry:       time.Now().Add(-5 * time.Minute),
			}
			tok, err := svc.resolveValidSecret(context.Background(), acc, &secCopy)
			tokens[idx] = tok
			errs[idx] = err
		}(i)
	}
	wg.Wait()

	if got := refreshCalls.Load(); got != 1 {
		t.Fatalf("expected exactly 1 OAuth refresh call under concurrency, got %d", got)
	}
	for i := 0; i < 10; i++ {
		if errs[i] != nil || tokens[i] != "fresh-token-v2" {
			t.Fatalf("goroutine %d got token=%q err=%v", i, tokens[i], errs[i])
		}
	}
}

func TestSendAsAliasesAndPrivacyAliasProviders(t *testing.T) {
	acc := &Account{
		Email:         "me@example.com",
		SendAsAliases: []string{"billing@example.com", "support@example.com"},
	}
	if from, err := resolveSendFromEmail(acc, "BILLING@example.com"); err != nil || from != "billing@example.com" {
		t.Fatalf("expected valid alias, got %q err=%v", from, err)
	}
	if _, err := resolveSendFromEmail(acc, "spoof@evil.com"); err == nil {
		t.Fatal("expected unconfigured alias rejected")
	}

	// Mock SimpleLogin server
	slSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authentication") != "sl-key" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/v2/aliases":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"aliases": []map[string]any{
					{"id": 42, "email": "shop.xyz@slmail.me", "enabled": true, "note": "Shop", "nb_forward": 3, "nb_block": 1},
				},
			})
		case r.Method == http.MethodPost && r.URL.Path == "/api/alias/random/new":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"id": 99, "email": "new.abc@slmail.me", "enabled": true, "note": "New",
			})
		case r.Method == http.MethodPost && r.URL.Path == "/api/aliases/42/toggle":
			_ = json.NewEncoder(w).Encode(map[string]any{"enabled": false})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer slSrv.Close()

	slCreds := &privacyAliasCreds{Provider: "simplelogin", Endpoint: slSrv.URL, APIKey: "sl-key"}
	aliases, err := listAliasesFromProvider(context.Background(), slSrv.Client(), slCreds)
	if err != nil || len(aliases) != 1 || aliases[0].Email != "shop.xyz@slmail.me" || aliases[0].ID != "42" {
		t.Fatalf("SimpleLogin list failed: aliases=%+v err=%v", aliases, err)
	}
	created, err := createAliasWithProvider(context.Background(), slSrv.Client(), slCreds, CreatePrivacyAliasInput{Note: "New"})
	if err != nil || created.Email != "new.abc@slmail.me" {
		t.Fatalf("SimpleLogin create failed: created=%+v err=%v", created, err)
	}
	disabled := false
	updated, err := updateAliasWithProvider(context.Background(), slSrv.Client(), slCreds, "42", UpdatePrivacyAliasInput{Enabled: &disabled})
	if err != nil || updated.Enabled {
		t.Fatalf("SimpleLogin toggle failed: updated=%+v err=%v", updated, err)
	}

	// Mock Addy.io server
	addySrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer addy-key" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/aliases":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"data": []map[string]any{
					{"id": "a1", "email": "promo@user.anonaddy.com", "active": true, "description": "Promo", "emails_forwarded": 5, "emails_blocked": 2},
				},
			})
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/aliases":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"data": map[string]any{"id": "a2", "email": "fresh@user.anonaddy.com", "active": true, "description": "Fresh"},
			})
		case r.Method == http.MethodDelete && r.URL.Path == "/api/v1/active-aliases/a1":
			w.WriteHeader(http.StatusNoContent)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer addySrv.Close()

	addyCreds := &privacyAliasCreds{Provider: "addy", Endpoint: addySrv.URL, APIKey: "addy-key"}
	addyList, err := listAliasesFromProvider(context.Background(), addySrv.Client(), addyCreds)
	if err != nil || len(addyList) != 1 || addyList[0].Email != "promo@user.anonaddy.com" {
		t.Fatalf("Addy list failed: %+v err=%v", addyList, err)
	}
	addyCreated, err := createAliasWithProvider(context.Background(), addySrv.Client(), addyCreds, CreatePrivacyAliasInput{Description: "Fresh"})
	if err != nil || addyCreated.ID != "a2" {
		t.Fatalf("Addy create failed: %+v err=%v", addyCreated, err)
	}
	addyUpdated, err := updateAliasWithProvider(context.Background(), addySrv.Client(), addyCreds, "a1", UpdatePrivacyAliasInput{Enabled: &disabled})
	if err != nil || addyUpdated.Enabled {
		t.Fatalf("Addy deactivate failed: %+v err=%v", addyUpdated, err)
	}
}

func TestOversizedEmailSummaryBackfillRoleAndBlobCleanup(t *testing.T) {
	prefix := strings.Join([]string{
		"From: Big Sender <big@example.com>",
		"To: me@example.com",
		"Subject: Huge Attachment Email",
		"Message-ID: <huge-1@example.com>",
		"MIME-Version: 1.0",
		"Content-Type: text/plain; charset=utf-8",
		"",
		"Summary header text before 40MB attachment.",
	}, "\r\n")

	parsed := ParseOversizedEmailSummary([]byte(prefix), 42<<20, time.Now().UTC())
	if parsed.Subject != "Huge Attachment Email" || parsed.From.Email != "big@example.com" {
		t.Fatalf("unexpected oversized parsed headers: %+v", parsed)
	}
	if len(parsed.Attachments) != 0 {
		t.Fatalf("expected no attachments parsed for oversized mail, got %d", len(parsed.Attachments))
	}
	if !strings.Contains(parsed.BodyText, "exceeds the per-message limit") {
		t.Fatalf("expected oversized notice in BodyText, got: %q", parsed.BodyText)
	}

	// Backfill folder_role normalization
	for _, valid := range []string{"", "inbox", "sent", "archive", "spam", "trash", "all"} {
		if _, err := normalizeBackfillFolderRole(valid); err != nil {
			t.Errorf("expected valid folder_role %q, got err=%v", valid, err)
		}
	}
	if _, err := normalizeBackfillFolderRole("invalid_role"); err == nil {
		t.Error("expected error for invalid folder_role")
	}

	// Deduplicated blob deletion via Service.deleteBlobKeys
	st, err := storage.NewLocalStore(t.TempDir())
	if err != nil {
		t.Fatalf("NewLocalStore: %v", err)
	}
	k1, err := st.Put("u1", "raw", []byte("raw-eml"))
	if err != nil {
		t.Fatalf("Put k1: %v", err)
	}
	k2, err := st.Put("u1", "att", []byte("att-data"))
	if err != nil {
		t.Fatalf("Put k2: %v", err)
	}
	svc := &Service{blobs: st}
	svc.deleteBlobKeys([]string{k1, k1, "", k2})
	if _, err := st.Open(k1); err == nil {
		t.Fatal("expected k1 deleted")
	}
	if _, err := st.Open(k2); err == nil {
		t.Fatal("expected k2 deleted")
	}

	// IDLEManager.WatchAccount after StopAll must be a race-free no-op
	mgr := NewIDLEManager(nil, nil, nil)
	mgr.StopAll()
	mgr.WatchAccount(Account{ID: uuid.New()})
	mgr.StopAll()
}
