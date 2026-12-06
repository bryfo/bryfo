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
		{name: "mixed", subject: "Your sign-in code: X3A92B", want: "X3A92B"},
		{name: "long table email", subject: "Your sign-in code", html: "<p>" + strings.Repeat("Welcome to your account. ", 20) + "</p><table><tr><td style='font-size:28px;letter-spacing:6px'>482910</td></tr></table>", want: "482910"},
		{name: "large CSS style block", subject: "Your verification code", html: "<head><style>" + strings.Repeat(".banner-cell{padding:12px 16px;color:#111827;}", 650) + "</style></head><body><p>Your verification code is <strong>482910</strong></p></body>", want: "482910"},
		{name: "hidden preheader", text: "Verification code: 571234", html: "<div style='display:none'>Verification code: 571234</div><p>Your login code is <strong>482910</strong></p>", want: "482910"},
		{name: "hidden and footers", subject: "Verification code", html: "<div style='opacity:0'><strong>482910</strong></div><footer><p style='font-size:28px'>Your OTP: 482910</p></footer><blockquote>Your OTP: 482910</blockquote>"},
		{name: "quoted text", text: "Thanks!\nOn Monday, someone wrote:\nVerification code: 482910"},
		{name: "shape only", html: "<p style='font-size:28px'>482910</p>"},
		{name: "year and placeholder", text: "Verification code: 2026\nVerification code: 2020-2026\nVerification code: 000000"},
		{name: "hyphenated compound tokens", text: "Verification code ticket PROJ-4829\nOTP request: 550E8400-E29B-41D4-A716-446655440000\nSecurity code ref: 123-456-789\nOTP: A1B2-C3D4"},
		{name: "URL, link and email", subject: "Verification code", html: "<p>Verification code: https://example.test/482910</p><p>OTP: 482910@example.com</p><p><a href='https://example.test'><strong>482910</strong></a></p>"},
		{name: "order and CSS color", text: "Verification code: Order No. 482910\nOTP: #482910\n验证码：订单号 482910"},
		{name: "amount and duration", text: "Verification code: ¥482910\nOTP: 482910 USD\n验证码：482910分钟"},
		{name: "phone, date and IP", text: "OTP: +1 415 555 9100\nOTP: 2026-12-06\nOTP: 192.168.21.27"},
		{name: "discount", text: "Verification code: promo code 482910\n验证码：优惠码为 X3A92B"},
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
