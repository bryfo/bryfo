package netguard

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
)

var (
	ErrBlockedAddress = errors.New("netguard: target resolves to a disallowed private or reserved address")
	ErrInvalidTarget  = errors.New("netguard: invalid network target")
)

// BlockedObserver is invoked whenever ValidateEndpointURL, LookupPublicIPs, or NewSafeDialContext
// blocks an outbound connection to a loopback, private, metadata, NAT64, or reserved target.
type BlockedObserver func(ctx context.Context, target, ip string)

type observerCtxKey struct{}

var (
	observerMu     sync.RWMutex
	globalObserver BlockedObserver
)

// SetBlockedObserver registers a process-wide callback invoked whenever SSRF protection blocks a target.
func SetBlockedObserver(fn func(ctx context.Context, target, ip string)) {
	observerMu.Lock()
	globalObserver = fn
	observerMu.Unlock()
}

// WithBlockedObserver attaches a request-scoped SSRF block observer to ctx.
func WithBlockedObserver(ctx context.Context, fn func(ctx context.Context, target, ip string)) context.Context {
	if ctx == nil {
		ctx = context.Background()
	}
	if fn == nil {
		return ctx
	}
	return context.WithValue(ctx, observerCtxKey{}, BlockedObserver(fn))
}

func notifyBlocked(ctx context.Context, target, ip string) {
	if ctx == nil {
		ctx = context.Background()
	}
	observerMu.RLock()
	gfn := globalObserver
	observerMu.RUnlock()
	if gfn != nil {
		gfn(ctx, target, ip)
	}
	if cfn, ok := ctx.Value(observerCtxKey{}).(BlockedObserver); ok && cfn != nil {
		cfn(ctx, target, ip)
	}
}

var blockedPrefixes = mustParsePrefixes(
	"0.0.0.0/8",       // Current network
	"10.0.0.0/8",      // RFC 1918
	"100.64.0.0/10",   // CGNAT & Alibaba Cloud metadata 100.100.100.200
	"127.0.0.0/8",     // Loopback
	"169.254.0.0/16",  // Link-local & AWS/GCP/Azure metadata 169.254.169.254
	"172.16.0.0/12",   // RFC 1918
	"192.0.0.0/24",    // IETF protocol assignments
	"192.0.2.0/24",    // TEST-NET-1
	"192.88.99.0/24",  // 6to4 relay anycast
	"192.168.0.0/16",  // RFC 1918
	"198.18.0.0/15",   // Benchmarking
	"198.51.100.0/24", // TEST-NET-2
	"203.0.113.0/24",  // TEST-NET-3
	"224.0.0.0/4",     // Multicast
	"240.0.0.0/4",     // Reserved & broadcast
	"::/128",          // Unspecified
	"::1/128",         // Loopback
	"64:ff9b::/96",    // NAT64 well-known prefix (RFC 6052)
	"64:ff9b:1::/48",  // NAT64 local-use (RFC 8215)
	"100::/64",        // Discard prefix
	"2001:2::/48",     // Benchmarking
	"2001:db8::/32",   // Documentation
	"fc00::/7",        // ULA (includes fd00:ec2::254 AWS IPv6 metadata)
	"fe80::/10",       // Link-local
	"fec0::/10",       // Deprecated site-local
	"ff00::/8",        // Multicast
)

var (
	nat64WellKnownPrefix = netip.MustParsePrefix("64:ff9b::/96")
	cloudMetadataAddrs   = []netip.Addr{
		netip.MustParseAddr("169.254.169.254"),
		netip.MustParseAddr("169.254.170.2"),
		netip.MustParseAddr("169.254.169.253"),
		netip.MustParseAddr("100.100.100.200"),
		netip.MustParseAddr("fd00:ec2::254"),
	}
)

// IsCloudMetadataAddr reports whether addr (including IPv4-mapped IPv6 or RFC 6052 NAT64 64:ff9b::/96)
// targets a cloud instance metadata endpoint, which must be blocked even when allowPrivate is true.
func IsCloudMetadataAddr(addr netip.Addr) bool {
	if !addr.IsValid() {
		return false
	}
	u := addr.Unmap()
	if u.Is6() && nat64WellKnownPrefix.Contains(u) {
		raw := u.As16()
		u = netip.AddrFrom4([4]byte{raw[12], raw[13], raw[14], raw[15]})
	}
	for _, m := range cloudMetadataAddrs {
		if u == m {
			return true
		}
	}
	return false
}

func isCloudMetadataHostname(host string) bool {
	h := strings.ToLower(strings.TrimSuffix(strings.TrimSpace(host), "."))
	switch h {
	case "metadata.google.internal", "metadata.goog", "metadata.azure.internal", "instance-data":
		return true
	default:
		return false
	}
}
func mustParsePrefixes(cidrs ...string) []netip.Prefix {
	out := make([]netip.Prefix, 0, len(cidrs))
	for _, s := range cidrs {
		out = append(out, netip.MustParsePrefix(s))
	}
	return out
}

// IsBlockedIP reports whether ip falls inside any loopback, private, CGNAT, link-local,
// cloud metadata, NAT64, multicast, or reserved network range. IPv4-mapped IPv6 addresses are unmapped first.
func IsBlockedIP(ip net.IP) bool {
	if ip == nil {
		return true
	}
	addr, ok := netip.AddrFromSlice(ip)
	if !ok {
		return true
	}
	addr = addr.Unmap()
	if !addr.IsValid() || addr.IsLoopback() || addr.IsPrivate() || addr.IsLinkLocalUnicast() || addr.IsLinkLocalMulticast() || addr.IsInterfaceLocalMulticast() || addr.IsMulticast() || addr.IsUnspecified() {
		return true
	}
	for _, p := range blockedPrefixes {
		if p.Contains(addr) {
			return true
		}
	}
	return false
}

// LookupPublicIPs resolves host and validates every returned IP when allowPrivate is false.
func LookupPublicIPs(ctx context.Context, host string, allowPrivate bool) ([]net.IP, error) {
	return lookupPublicIPsForTarget(ctx, strings.TrimSpace(host), host, allowPrivate)
}

func lookupPublicIPsForTarget(ctx context.Context, target, host string, allowPrivate bool) ([]net.IP, error) {
	host = strings.TrimSpace(host)
	if target == "" {
		target = host
	}
	if host == "" {
		return nil, fmt.Errorf("%w: empty host", ErrInvalidTarget)
	}
	if isCloudMetadataHostname(host) || (!allowPrivate && isBlockedHostname(host)) {
		notifyBlocked(ctx, target, "")
		return nil, fmt.Errorf("%w: blocked hostname %q", ErrBlockedAddress, host)
	}
	if ip := net.ParseIP(host); ip != nil {
		addr, _ := netip.AddrFromSlice(ip)
		if IsCloudMetadataAddr(addr) || (!allowPrivate && IsBlockedIP(ip)) {
			notifyBlocked(ctx, target, ip.String())
			return nil, fmt.Errorf("%w: %s", ErrBlockedAddress, ip.String())
		}
		return []net.IP{ip}, nil
	}
	ips, err := net.DefaultResolver.LookupIP(ctx, "ip", host)
	if err != nil {
		return nil, err
	}
	if len(ips) == 0 {
		return nil, fmt.Errorf("%w: no A/AAAA records for %s", ErrInvalidTarget, host)
	}
	for _, ip := range ips {
		addr, _ := netip.AddrFromSlice(ip)
		if IsCloudMetadataAddr(addr) || (!allowPrivate && IsBlockedIP(ip)) {
			notifyBlocked(ctx, target, ip.String())
			return nil, fmt.Errorf("%w: %s resolved to %s", ErrBlockedAddress, host, ip.String())
		}
	}
	return ips, nil
}

func isBlockedHostname(host string) bool {
	h := strings.ToLower(strings.TrimSuffix(strings.TrimSpace(host), "."))
	return h == "localhost" ||
		strings.HasSuffix(h, ".localhost") ||
		strings.HasSuffix(h, ".local") ||
		strings.HasSuffix(h, ".internal") ||
		h == "metadata.google.internal"
}

// ValidateHostPort validates a host and TCP port for outbound connections such as IMAP/SMTP.
func ValidateHostPort(ctx context.Context, host string, port int, allowPrivate bool) error {
	if port < 1 || port > 65535 {
		return fmt.Errorf("%w: invalid port %d", ErrInvalidTarget, port)
	}
	target := net.JoinHostPort(strings.TrimSpace(host), strconv.Itoa(port))
	_, err := lookupPublicIPsForTarget(ctx, target, host, allowPrivate)
	return err
}

// ValidateEndpointURL verifies URL syntax, scheme, optional HTTPS enforcement, and target IP safety.
func ValidateEndpointURL(ctx context.Context, rawURL string, requireHTTPS, allowPrivate bool) (*url.URL, error) {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil || u.Hostname() == "" {
		return nil, fmt.Errorf("%w: invalid url", ErrInvalidTarget)
	}
	scheme := strings.ToLower(u.Scheme)
	if requireHTTPS {
		if scheme != "https" {
			return nil, fmt.Errorf("%w: https required", ErrInvalidTarget)
		}
	} else if scheme != "http" && scheme != "https" {
		return nil, fmt.Errorf("%w: unsupported scheme %q", ErrInvalidTarget, u.Scheme)
	}
	if p := u.Port(); p != "" {
		port, err := strconv.Atoi(p)
		if err != nil || port < 1 || port > 65535 {
			return nil, fmt.Errorf("%w: invalid port", ErrInvalidTarget)
		}
	}
	if _, err := lookupPublicIPsForTarget(ctx, u.Redacted(), u.Hostname(), allowPrivate); err != nil {
		return nil, err
	}
	return u, nil
}

// NewSafeDialContext returns a DialContext that resolves the target host, verifies all returned IPs
// against IsBlockedIP (unless allowPrivate is true), and dials the validated IP literal directly
// so DNS rebinding between validation and connect cannot bypass the check.
func NewSafeDialContext(timeout time.Duration, allowPrivate bool) func(ctx context.Context, network, addr string) (net.Conn, error) {
	if timeout <= 0 {
		timeout = 10 * time.Second
	}
	baseDialer := &net.Dialer{Timeout: timeout, KeepAlive: 30 * time.Second}
	return func(ctx context.Context, network, addr string) (net.Conn, error) {
		host, portStr, err := net.SplitHostPort(addr)
		if err != nil {
			return nil, fmt.Errorf("%w: %v", ErrInvalidTarget, err)
		}
		port, err := strconv.Atoi(portStr)
		if err != nil || port < 1 || port > 65535 {
			return nil, fmt.Errorf("%w: invalid port %q", ErrInvalidTarget, portStr)
		}
		ips, err := lookupPublicIPsForTarget(ctx, addr, host, allowPrivate)
		if err != nil {
			return nil, err
		}
		var lastErr error
		for _, ip := range ips {
			target := net.JoinHostPort(ip.String(), portStr)
			conn, dialErr := baseDialer.DialContext(ctx, network, target)
			if dialErr == nil {
				return conn, nil
			}
			lastErr = dialErr
		}
		if lastErr != nil {
			return nil, lastErr
		}
		return nil, fmt.Errorf("%w: no reachable ip for %s", ErrInvalidTarget, host)
	}
}

// NewSafeHTTPClient builds an http.Client using NewSafeDialContext and redirect validation.
func NewSafeHTTPClient(timeout time.Duration, allowPrivate bool, maxRedirects int) *http.Client {
	if timeout <= 0 {
		timeout = 10 * time.Second
	}
	if maxRedirects <= 0 {
		maxRedirects = 3
	}
	dialCtx := NewSafeDialContext(minDuration(timeout, 10*time.Second), allowPrivate)
	tr := &http.Transport{
		DialContext:           dialCtx,
		TLSHandshakeTimeout:   10 * time.Second,
		ResponseHeaderTimeout: timeout,
		MaxIdleConns:          16,
		IdleConnTimeout:       30 * time.Second,
		ForceAttemptHTTP2:     true,
	}
	return &http.Client{
		Timeout:   timeout,
		Transport: tr,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= maxRedirects {
				return fmt.Errorf("%w: too many redirects", ErrInvalidTarget)
			}
			_, err := ValidateEndpointURL(req.Context(), req.URL.String(), false, allowPrivate)
			return err
		},
	}
}

func minDuration(a, b time.Duration) time.Duration {
	if a < b {
		return a
	}
	return b
}
