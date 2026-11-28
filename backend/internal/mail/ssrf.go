package mail

import (
	"fmt"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"bryfo/internal/netguard"
)

// IsBlockedSSRFIP returns true if ip is loopback, private, link-local, CGNAT,
// cloud metadata, NAT64, unspecified, multicast, or reserved documentation space.
func IsBlockedSSRFIP(ip net.IP) bool {
	return netguard.IsBlockedIP(ip)
}

// ValidatePublicHTTPURL ensures rawURL is a valid http/https URL (or https-only when requireHTTPS is true).
func ValidatePublicHTTPURL(rawURL string, requireHTTPS bool) (*url.URL, error) {
	rawURL = strings.TrimSpace(rawURL)
	if rawURL == "" || len(rawURL) > 2048 {
		return nil, fmt.Errorf("invalid url")
	}
	u, err := url.Parse(rawURL)
	if err != nil || u.Host == "" {
		return nil, fmt.Errorf("invalid url")
	}
	scheme := strings.ToLower(u.Scheme)
	if requireHTTPS {
		if scheme != "https" {
			return nil, fmt.Errorf("https url required")
		}
	} else if scheme != "http" && scheme != "https" {
		return nil, fmt.Errorf("only http/https urls are allowed")
	}
	if u.User != nil {
		return nil, fmt.Errorf("url userinfo is not allowed")
	}
	if p := u.Port(); p != "" {
		port, pErr := strconv.Atoi(p)
		if pErr != nil || port < 1 || port > 65535 {
			return nil, fmt.Errorf("invalid url port")
		}
	}
	host := strings.ToLower(strings.TrimSuffix(strings.TrimSpace(u.Hostname()), "."))
	if host == "" ||
		host == "localhost" ||
		strings.HasSuffix(host, ".localhost") ||
		strings.HasSuffix(host, ".local") ||
		strings.HasSuffix(host, ".internal") ||
		host == "metadata.google.internal" {
		return nil, fmt.Errorf("private host is not allowed")
	}
	if ip := net.ParseIP(host); ip != nil && netguard.IsBlockedIP(ip) {
		return nil, fmt.Errorf("private ip address is not allowed")
	}
	return u, nil
}

func isSameHTTPOrigin(a, b *url.URL) bool {
	if a == nil || b == nil {
		return false
	}
	if !strings.EqualFold(a.Scheme, b.Scheme) || !strings.EqualFold(a.Hostname(), b.Hostname()) {
		return false
	}
	portOf := func(u *url.URL) string {
		if p := u.Port(); p != "" {
			return p
		}
		if strings.EqualFold(u.Scheme, "https") {
			return "443"
		}
		if strings.EqualFold(u.Scheme, "http") {
			return "80"
		}
		return ""
	}
	return portOf(a) == portOf(b)
}

func truncateErrorBody(body []byte, maxRunes int) string {
	if maxRunes <= 0 {
		maxRunes = 200
	}
	s := sanitizeUTF8(strings.TrimSpace(string(body)))
	s = strings.NewReplacer("\r", " ", "\n", " ", "\t", " ").Replace(s)
	s = whitespaceRegex.ReplaceAllString(s, " ")
	runes := []rune(s)
	if len(runes) > maxRunes {
		return string(runes[:maxRunes]) + "..."
	}
	return string(runes)
}

// NewSSRFSafeHTTPClient creates an HTTP client backed by netguard.NewSafeDialContext that blocks
// private/reserved IPs on every dial (including DNS rebinding and redirect hops) and strips
// sensitive credentials/headers across cross-origin redirects.
func NewSSRFSafeHTTPClient(timeout time.Duration, requireHTTPS bool) *http.Client {
	if timeout <= 0 {
		timeout = 12 * time.Second
	}
	dialTimeout := timeout
	if dialTimeout > 10*time.Second {
		dialTimeout = 10 * time.Second
	}
	tr := &http.Transport{
		DialContext:           netguard.NewSafeDialContext(dialTimeout, false),
		MaxIdleConns:          16,
		IdleConnTimeout:       30 * time.Second,
		TLSHandshakeTimeout:   10 * time.Second,
		ResponseHeaderTimeout: timeout,
		ExpectContinueTimeout: 1 * time.Second,
		ForceAttemptHTTP2:     true,
	}
	return &http.Client{
		Timeout:   timeout,
		Transport: tr,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 3 {
				return fmt.Errorf("too many redirects")
			}
			if _, err := ValidatePublicHTTPURL(req.URL.String(), requireHTTPS); err != nil {
				return err
			}
			if _, err := netguard.ValidateEndpointURL(req.Context(), req.URL.String(), requireHTTPS, false); err != nil {
				return err
			}
			req.Header.Del("Referer")
			req.Header.Del("Cookie")
			req.Header.Del("Origin")
			if len(via) > 0 && (!isSameHTTPOrigin(via[0].URL, req.URL) || !isSameHTTPOrigin(via[len(via)-1].URL, req.URL)) {
				req.Header.Del("Authorization")
				req.Header.Del("Authentication")
				req.Header.Del("X-API-Key")
				req.Header.Del("Cookie")
			}
			return nil
		},
	}
}
