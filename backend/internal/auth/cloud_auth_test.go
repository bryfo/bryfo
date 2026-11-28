package auth

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"bryfo/internal/i18n"
)

func TestTurnstileVerification(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		if r.FormValue("response") == "good-token" && r.FormValue("secret") == "sec-1" {
			_, _ = w.Write([]byte(`{"success":true}`))
			return
		}
		_, _ = w.Write([]byte(`{"success":false,"error-codes":["invalid-input-response"]}`))
	}))
	defer srv.Close()

	if err := verifyTurnstileEndpoint(context.Background(), srv.URL, "sec-1", "good-token", "198.51.100.1"); err != nil {
		t.Fatalf("expected valid turnstile token to pass, got %v", err)
	}
	if err := verifyTurnstileEndpoint(context.Background(), srv.URL, "sec-1", "bad-token", "198.51.100.1"); !errors.Is(err, ErrTurnstileFailed) {
		t.Fatalf("expected ErrTurnstileFailed, got %v", err)
	}
	if err := verifyTurnstileEndpoint(context.Background(), srv.URL, "sec-1", "", "198.51.100.1"); !errors.Is(err, ErrTurnstileFailed) {
		t.Fatalf("expected ErrTurnstileFailed for empty token, got %v", err)
	}
}

func TestBilingualVerificationEmailTemplates(t *testing.T) {
	zhSub, zhBody := formatVerificationEmail(i18n.LocaleZH, "register", "123456")
	if !strings.Contains(zhSub, "验证码") || !strings.Contains(zhBody, "123456") {
		t.Fatalf("unexpected zh template: %q / %q", zhSub, zhBody)
	}
	enSub, enBody := formatVerificationEmail(i18n.LocaleEN, "reset_password", "654321")
	if !strings.Contains(enSub, "Reset") || !strings.Contains(enBody, "654321") {
		t.Fatalf("unexpected en template: %q / %q", enSub, enBody)
	}
}

func TestSixDigitCodeGenerationAndHash(t *testing.T) {
	code, err := generateSixDigitCode()
	if err != nil || len(code) != 6 {
		t.Fatalf("unexpected 6-digit code %q err=%v", code, err)
	}
	h1 := hashVerificationCode("Alice@Example.com", "register", code)
	h2 := hashVerificationCode("alice@example.com", "register", code)
	h3 := hashVerificationCode("alice@example.com", "reset_password", code)
	if h1 != h2 || h1 == h3 {
		t.Fatalf("unexpected verification code hashes: %q %q %q", h1, h2, h3)
	}
}

func TestIsApprovedSidecarSMTPTarget(t *testing.T) {
	if !isApprovedSidecarSMTPTarget("stalwart", 465) {
		t.Fatalf("expected stalwart:465 to be approved")
	}
	if !isApprovedSidecarSMTPTarget("STALWART", 587) {
		t.Fatalf("expected STALWART:587 to be approved")
	}
	for _, tc := range []struct {
		host string
		port int
	}{
		{"stalwart", 8080},
		{"stalwart", 25},
		{"postgres", 5432},
		{"postgres", 465},
		{"169.254.169.254", 465},
		{"127.0.0.1", 465},
	} {
		if isApprovedSidecarSMTPTarget(tc.host, tc.port) {
			t.Fatalf("expected %s:%d to be rejected", tc.host, tc.port)
		}
	}
}
