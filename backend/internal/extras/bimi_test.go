package extras

import (
	"net"
	"testing"
)

func TestNormalizeDomain(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{"Gmail.COM", "gmail.com"},
		{"  user@sub.Example.Org  ", "sub.example.org"},
		{"alice@qq.com", "qq.com"},
		{"localhost", ""},
		{"127.0.0.1", "127.0.0.1"}, // IP string matches label regex, blocked by isPrivateOrReservedIP at dial time
		{"../etc/passwd", ""},
		{"bad domain.com", ""},
		{"", ""},
	}
	for _, tc := range cases {
		if got := NormalizeDomain(tc.in); got != tc.want {
			t.Errorf("NormalizeDomain(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestIsPrivateOrReservedIP(t *testing.T) {
	blocked := []string{
		"127.0.0.1",
		"10.0.0.1",
		"172.16.5.1",
		"192.168.1.100",
		"169.254.169.254",
		"0.0.0.0",
		"::1",
		"fc00::1",
		"fe80::1",
	}
	for _, raw := range blocked {
		ip := net.ParseIP(raw)
		if ip == nil {
			t.Fatalf("failed to parse ip %s", raw)
		}
		if !isPrivateOrReservedIP(ip) {
			t.Errorf("expected %s to be blocked as private/reserved", raw)
		}
	}

	allowed := []string{
		"8.8.8.8",
		"1.1.1.1",
		"2606:4700:4700::1111",
	}
	for _, raw := range allowed {
		ip := net.ParseIP(raw)
		if ip == nil {
			t.Fatalf("failed to parse ip %s", raw)
		}
		if isPrivateOrReservedIP(ip) {
			t.Errorf("expected public ip %s to be allowed", raw)
		}
	}
}

func TestIsSafeBIMISVGAndCandidateDetection(t *testing.T) {
	cleanSVG := []byte(`<svg xmlns="http://www.w3.org/2000/svg" version="1.2" baseProfile="tiny-ps" viewBox="0 0 64 64"><title>Acme</title><circle cx="32" cy="32" r="28" fill="#2563eb"/></svg>`)
	if !isCandidateSVG(cleanSVG, "image/svg+xml") || !isSafeBIMISVG(cleanSVG) {
		t.Fatal("expected clean static BIMI SVG to pass validation")
	}

	attackPayloads := []struct {
		name string
		raw  string
	}{
		{"script-tag", `<svg xmlns="http://www.w3.org/2000/svg"><script>alert(1)</script></svg>`},
		{"foreign-object", `<svg xmlns="http://www.w3.org/2000/svg"><foreignObject><body xmlns="http://www.w3.org/1999/xhtml"><iframe src="https://evil.example"/></body></foreignObject></svg>`},
		{"event-handler", `<svg xmlns="http://www.w3.org/2000/svg" onload="alert(1)"><rect width="10" height="10"/></svg>`},
		{"external-href", `<svg xmlns="http://www.w3.org/2000/svg"><image href="https://tracker.example/pixel.png"/></svg>`},
		{"external-css-url", `<svg xmlns="http://www.w3.org/2000/svg"><rect style="fill:url(https://tracker.example/x)"/></svg>`},
		{"xxe-entity", `<?xml version="1.0"?><!DOCTYPE svg [<!ENTITY xxe SYSTEM "file:///etc/passwd">]><svg>&xxe;</svg>`},
		{"animate-set", `<svg xmlns="http://www.w3.org/2000/svg"><set attributeName="onload" to="alert(1)"/></svg>`},
		{"not-svg-html", `<!doctype html><html><body>not an image</body></html>`},
		{"null-byte", "<svg xmlns=\"http://www.w3.org/2000/svg\">\x00</svg>"},
	}
	for _, tc := range attackPayloads {
		if isSafeBIMISVG([]byte(tc.raw)) {
			t.Errorf("expected malicious BIMI SVG (%s) to be rejected", tc.name)
		}
	}
}
