package billing

import (
	"encoding/json"
	"strings"
	"testing"
	"unicode/utf8"
)

func TestSanitizeWritingStyleProfile(t *testing.T) {
	raw := "  Concise, direct tone.\r\n\x00\x07\x1bBullets\tpreferred.\n\n\n\nSign off with 'Best'.  "
	got := SanitizeWritingStyleProfile(raw)
	want := "Concise, direct tone.\nBullets preferred.\n\nSign off with 'Best'."
	if got != want {
		t.Fatalf("unexpected sanitized profile:\ngot:  %q\nwant: %q", got, want)
	}

	// Verify 1,000-rune cap handles multi-byte UTF-8 safely without splitting runes.
	longZH := strings.Repeat("简洁直接、条理清晰的邮件语气。", 100) // 1,500 runes
	capped := SanitizeWritingStyleProfile(longZH)
	if !utf8.ValidString(capped) {
		t.Fatal("expected valid UTF-8 string after rune truncation")
	}
	if n := utf8.RuneCountInString(capped); n != MaxWritingStyleProfileRunes {
		t.Fatalf("expected %d runes after truncation, got %d", MaxWritingStyleProfileRunes, n)
	}
}

func TestSaveUserAIConfigInputNilPreservationSemantics(t *testing.T) {
	// Callers omitting writing_style_* fields must decode as nil pointers so existing DB state is preserved.
	var upd SaveUserAIConfigInput
	if err := json.Unmarshal([]byte(`{"mode":"site","site_chat_model":"gpt-4.1-mini"}`), &upd); err != nil {
		t.Fatalf("unmarshal failed: %v", err)
	}
	if upd.WritingStyleEnabled != nil || upd.WritingStyleProfile != nil {
		t.Fatalf("expected nil writing style pointers when omitted, got enabled=%v profile=%v", upd.WritingStyleEnabled, upd.WritingStyleProfile)
	}

	// Callers explicitly passing writing_style_* must populate non-nil pointers.
	var upd2 UserAIConfigUpdate
	if err := json.Unmarshal([]byte(`{"mode":"site","writing_style_enabled":true,"writing_style_profile":"Warm and brief"}`), &upd2); err != nil {
		t.Fatalf("unmarshal with style fields failed: %v", err)
	}
	if upd2.WritingStyleEnabled == nil || !*upd2.WritingStyleEnabled {
		t.Fatalf("expected writing_style_enabled=true, got %v", upd2.WritingStyleEnabled)
	}
	if upd2.WritingStyleProfile == nil || *upd2.WritingStyleProfile != "Warm and brief" {
		t.Fatalf("expected writing_style_profile='Warm and brief', got %v", upd2.WritingStyleProfile)
	}
}
