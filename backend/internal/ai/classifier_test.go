package ai

import "testing"

func TestParseCategory(t *testing.T) {
	cases := []struct {
		in      string
		wantCat string
		wantOK  bool
	}{
		{"primary", "primary", true},
		{"  Updates. \n", "updates", true},
		{"`newsletters`", "newsletters", true},
		{"Category: **promotions**", "promotions", true},
		{"social!", "social", true},
		{"unknown-bucket", "primary", false},
		{"", "primary", false},
	}

	for _, tc := range cases {
		got, ok := parseCategory(tc.in)
		if got != tc.wantCat || ok != tc.wantOK {
			t.Errorf("parseCategory(%q) = (%q, %v), want (%q, %v)", tc.in, got, ok, tc.wantCat, tc.wantOK)
		}
	}
}
