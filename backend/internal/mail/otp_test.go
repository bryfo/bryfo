package mail

import (
	"strings"
	"testing"
	"time"
)

func TestExtractOTP(t *testing.T) {
	tests := []struct {
		name, subject, text, html, hint, want string
		auth                                  *AuthResults
	}{
		{name: "English", text: "Your verification code is 482-910. It expires in 10 minutes.", want: "482910"},
		{name: "eight-digit grouped", text: "Your verification code is 4829-1038. Do not share it.", want: "48291038"},
		{name: "Chinese", text: "您的校验码为 G-482910，请勿转告他人。", want: "482910"},
		{name: "Chinese action", text: "请使用 482 910 完成绑定。", want: "482910"},
		{name: "sentence-ending lead before standalone card", subject: "确认应用的新邮箱：482910", html: "<h1>确认新邮箱</h1><p>把这个邮箱设为账号的邮箱，请填写这个验证码。</p><table><tr><td><p style='font-size:36px;font-weight:800;letter-spacing:0.14em'>482910</p><p>10 分钟内有效。</p></td></tr></table>", want: "482910"},
		{name: "period-terminated body lead without subject code", text: "确认新邮箱\n\n把这个邮箱设为账号的邮箱，请填写这个验证码。\n\n482910\n\n10 分钟内有效。", want: "482910"},
		{name: "confirm email subject with rem and 600 weight card", subject: "Confirm your new email", html: "<p>Complete setup below:</p><div style='font-size:1.75rem;font-weight:600'>482910</div>", want: "482910"},
		{name: "confirm email subject does not match plain body numbers", subject: "Confirm your new email", html: "<p>Over 5000 developers joined this week.</p>"},
		{name: "multi-sentence gap does not bleed across unrelated lines", text: "Never share your OTP.\nThank you for visiting.\n482910"},
		{name: "mixed", subject: "Your sign-in code: X3A92B", want: "X3A92B"},
		{name: "long table email", subject: "Your sign-in code", html: "<p>" + strings.Repeat("Welcome to your account. ", 20) + "</p><table><tr><td style='font-size:28px;letter-spacing:6px'>482910</td></tr></table>", want: "482910"},
		{name: "large CSS style block", subject: "Your verification code", html: "<head><style>" + strings.Repeat(".banner-cell{padding:12px 16px;color:#111827;}", 650) + "</style></head><body><p>Your verification code is <strong>482910</strong></p></body>", want: "482910"},
		{name: "hidden preheader", text: "Verification code: 571234", html: "<div style='display:none'>Verification code: 571234</div><p>Your login code is <strong>482910</strong></p>", want: "482910"},
		{name: "hidden and footers", subject: "Verification code", html: "<div style='opacity:0'><strong>482910</strong></div><div style='font-size:0'><strong>571234</strong></div><footer><p style='font-size:28px'>Your OTP: 482910</p></footer><blockquote>Your OTP: 482910</blockquote>"},
		{name: "MJML outer font-size 0px wrapper with visible inner text", subject: "Register to App", html: "<table><tr><td style='font-size:0px'><div style='font-size:16px'>Your verification code is:</div><div style='font-size:28px;font-weight:700'>482910</div></td></tr></table>", want: "482910"},
		{name: "segmented 6-cell HTML table boxes", subject: "Your sign-in code", html: "<table><tr><td>4</td><td>8</td><td>2</td><td>9</td><td>1</td><td>0</td></tr></table>", want: "482910"},
		{name: "segmented span boxes with G prefix", subject: "Security verification", html: "<div><span>G</span><span>-</span><span>4</span><span>8</span><span>2</span><span>9</span><span>1</span><span>0</span></div>", want: "482910"},
		{name: "W3C origin-bound one-time code", text: "Enter this code on example.com.\n@app.example.com #482910", want: "482910"},
		{name: "TTL and confidentiality co-occurrence without explicit keyword", text: "登录确认\n\n482910\n\n该代码 10 分钟内有效，请勿泄露给他人。", want: "482910"},
		{name: "multilingual JA KO DE and two-word EN modifier", text: "認証コードは 482910 です。", want: "482910"},
		{name: "temporary sign-in code", text: "Your temporary sign-in code is 482910.", want: "482910"},
		{name: "styled monospace callout box under verify subject", subject: "Verify your account", html: "<div style='background-color:#f4f4f5;padding:12px;font-family:ui-monospace,monospace'>482910</div>", want: "482910"},
		{name: "quoted text", text: "Thanks!\nOn Monday, someone wrote:\nVerification code: 482910"},
		{name: "shape only", html: "<p style='font-size:28px'>482910</p>"},
		{name: "year and placeholder", text: "Verification code: 2026\nVerification code: 2020-2026\nVerification code: 000000"},
		{name: "hyphenated compound tokens", text: "Verification code ticket PROJ-4829\nOTP request: 550E8400-E29B-41D4-A716-446655440000\nSecurity code ref: 123-456-789\nOTP: A1B2-C3D4"},
		{name: "URL, link and email", subject: "Verification code", html: "<p>Verification code: https://example.test/482910</p><p>OTP: 482910@example.com</p><p><a href='https://example.test'><strong>482910</strong></a></p>"},
		{name: "order and CSS color", text: "Verification code: Order No. 482910\nOTP: #482910\n验证码：订单号 482910"},
		{name: "amount and duration", text: "Verification code: ¥482910\nOTP: 482910 USD\n验证码：482910分钟"},
		{name: "phone, date and IP", text: "OTP: +1 415 555 9100\nOTP: 2026-12-06\nOTP: 192.168.21.27"},
		{name: "discount", text: "Verification code: promo code 482910\n验证码：优惠码为 X3A92B"},
		{name: "anti-phishing code and card tail", text: "您的卡片余额较低，尾号 8842。\n防钓鱼码：571234\nAnti-phishing code: 482910\n验证码已发送至您尾号 8842 的手机"},
		{name: "booking parcel and postal codes", text: "Booking confirmation code: X3A92B\n取件码：482910\nZip code: 94107"},
		{name: "real OTP alongside anti-phishing footer", text: "请输入如下验证码完成操作：\n\n482910\n\n防钓鱼码：571234", want: "482910"},
		{name: "competing code and order", text: "订单号：571234。验证码：482910。", want: "482910"},
		{name: "ambiguous", text: "OTP: 482910.\nOTP: 571234."},
		{name: "DMARC failure", hint: "482910", auth: &AuthResults{DMARC: "fail", SPF: "pass"}},
		{name: "SPF failure", text: "OTP: 482910", auth: &AuthResults{SPF: "fail", DKIM: "none"}},
		{name: "passing DKIM", hint: "482910", auth: &AuthResults{SPF: "fail", DKIM: "pass"}, want: "482910"},
		{name: "none", text: "OTP: 482910", auth: &AuthResults{DMARC: "none"}, want: "482910"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := extractOTP(tc.subject, tc.text, tc.html, tc.hint, tc.auth); got != tc.want {
				t.Fatalf("extractOTP = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestParseRawEmailOTPHint(t *testing.T) {
	for _, tc := range []struct{ name, headers, html, want string }{
		{"header precedes HTML", "OTP-Token: \"G-482910\"; token=:YWJj:; origin=\"https://example.test\"\r\n", "<input autocomplete='one-time-code' value='571234'>", "482910"},
		{"explicit HTML value", "", "<input autocomplete='one-time-code' value='482 910'>", "482910"},
		{"hidden explicit HTML value", "", "<div hidden><input autocomplete='one-time-code' value='482910'></div>", ""},
		{"duplicate header", "OTP-Token: \"482910\"; origin=\"https://example.test\"\r\nOTP-Token: \"571234\"; origin=\"https://example.test\"\r\n", "<p>Welcome</p>", ""},
		{"without origin", "OTP-Token: \"482910\"; token=:YWJj:\r\n", "<p>Welcome</p>", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			raw := "From: Example <sender@example.test>\r\nSubject: Account sign-in\r\n" + tc.headers +
				"Content-Type: text/html; charset=UTF-8\r\n\r\n" + tc.html
			parsed, err := ParseRawEmail([]byte(raw), time.Now())
			if err != nil {
				t.Fatal(err)
			}
			if parsed.OTPHint != tc.want {
				t.Fatalf("OTPHint = %q, want %q", parsed.OTPHint, tc.want)
			}
		})
	}
}

func TestRecentOTPArrival(t *testing.T) {
	now := time.Now()
	if !recentOTPArrival(now.Add(-15*time.Minute), now, false) ||
		recentOTPArrival(now.Add(-15*time.Minute-time.Second), now, false) ||
		!recentOTPArrival(now.Add(2*time.Minute), now, false) ||
		recentOTPArrival(now.Add(2*time.Minute+time.Second), now, false) ||
		recentOTPArrival(now, now, true) {
		t.Fatal("only live arrivals within [-2m, +15m] clock window should qualify")
	}
	if got := otpPrefix(strings.Repeat("\x80", 20), 10); got != "x" {
		t.Fatalf("otpPrefix on invalid leading UTF-8 bytes = %q, want %q", got, "x")
	}
}

func TestAnalyzeAndMaskOTPCandidates(t *testing.T) {
	analysis := AnalyzeOTP("Workspace Access", "Here is the secret magic key you requested:\n\n829-104\n\nContact user829104@example.com for help.", "", "", nil)
	if analysis.BestCode != "" {
		t.Fatalf("Tier 1 BestCode = %q, want empty before Tier 2 arbitration", analysis.BestCode)
	}
	if len(analysis.Candidates) != 1 || analysis.Candidates[0].Code != "829104" {
		t.Fatalf("Candidates = %+v, want single candidate 829104", analysis.Candidates)
	}
	masked := MaskOTPCandidates("Contact user829104@example.com with key 829-104 or 829104", analysis.Candidates)
	if !strings.Contains(masked, "user829104@example.com") {
		t.Fatalf("MaskOTPCandidates split email address: %q", masked)
	}
	if strings.Contains(masked, "829-104") || !strings.Contains(masked, "[[CAND_1]]") {
		t.Fatalf("MaskOTPCandidates = %q, want bounded [[CAND_1]] replacement", masked)
	}
	scrubbed := ScrubOTPCandidates("Contact masked@example.com with [[CAND_1]] (leak 829104)", analysis.Candidates)
	if strings.Contains(scrubbed, "829104") || !strings.Contains(scrubbed, "[[CAND_1]]") {
		t.Fatalf("ScrubOTPCandidates = %q, expected residual literal scrubbed", scrubbed)
	}
}
