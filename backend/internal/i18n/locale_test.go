package i18n

import (
	"context"
	"testing"
)

func TestParseAcceptLanguage(t *testing.T) {
	cases := []struct {
		header string
		want   string
	}{
		{"", LocaleEN},
		{"zh-CN,zh;q=0.9,en;q=0.8", LocaleZH},
		{"zh-TW,zh;q=0.9", LocaleZH},
		{"zh-HK", LocaleZH},
		{"en-US,en;q=0.9,zh-CN;q=0.8", LocaleEN},
		{"ja-JP,zh-CN;q=0.7", LocaleZH},
		{"fr-FR,de;q=0.8", LocaleEN},
		{"*", LocaleEN},
	}
	for _, tc := range cases {
		if got := ParseAcceptLanguage(tc.header); got != tc.want {
			t.Errorf("ParseAcceptLanguage(%q) = %q, want %q", tc.header, got, tc.want)
		}
	}
}

func TestContextLocale(t *testing.T) {
	if got := FromContext(context.Background()); got != LocaleEN {
		t.Fatalf("expected default %q, got %q", LocaleEN, got)
	}
	ctx := WithLocale(context.Background(), "zh-SG")
	if got := FromContext(ctx); got != LocaleZH {
		t.Fatalf("expected %q, got %q", LocaleZH, got)
	}
}
