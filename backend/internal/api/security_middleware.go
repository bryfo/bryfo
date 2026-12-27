package api

import (
	"context"
	"fmt"
	"log/slog"
	"mime"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"

	"bryfo/internal/auth"

	"github.com/go-chi/chi/v5/middleware"
	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"
)

const (
	// SandboxMediaCSP 用于附件下载与 BIMI 代理，强制沙箱隔离防同源存储型 XSS。
	SandboxMediaCSP = "sandbox; default-src 'none'; img-src 'self' data:; style-src 'unsafe-inline'"

	// GlobalSecurityCSP 全局安全策略：主题初始化脚本已外置为 /theme-init.js，移除 script-src 'unsafe-inline' 与明文 http: 图源。
	GlobalSecurityCSP = "default-src 'self'; script-src 'self' https://challenges.cloudflare.com; style-src 'self' 'unsafe-inline'; img-src 'self' data: blob: https:; font-src 'self' data:; connect-src 'self' https://challenges.cloudflare.com; frame-src 'self' blob: data: https://challenges.cloudflare.com; worker-src 'self'; manifest-src 'self'; frame-ancestors 'none'; base-uri 'self'; form-action 'self'; object-src 'none'"

	// MaxJSONBodyBytes 普通 JSON 请求体上限（2 MiB）。
	MaxJSONBodyBytes int64 = 2 << 20

	idorScanWindow       = 60 * time.Second
	idorScanThreshold    = 15
	idorScanCooldown     = 5 * time.Minute
	ipBlockedAuditWindow = time.Minute
)

var safeInlineMediaTypes = map[string]bool{
	"image/png":                true,
	"image/jpeg":               true,
	"image/gif":                true,
	"image/webp":               true,
	"image/x-icon":             true,
	"image/vnd.microsoft.icon": true,
}

func isSafeInlineMediaType(contentType string) bool {
	ct := strings.TrimSpace(contentType)
	if ct == "" {
		return false
	}
	mediaType, _, err := mime.ParseMediaType(ct)
	if err != nil {
		if semi := strings.IndexByte(ct, ';'); semi >= 0 {
			ct = ct[:semi]
		}
		mediaType = strings.ToLower(strings.TrimSpace(ct))
	} else {
		mediaType = strings.ToLower(strings.TrimSpace(mediaType))
	}
	return safeInlineMediaTypes[mediaType]
}

func sanitizeContentType(contentType string) string {
	ct := strings.TrimSpace(contentType)
	if ct == "" || strings.ContainsAny(ct, "\r\n\x00") {
		return "application/octet-stream"
	}
	return ct
}

// formatContentDisposition 安全格式化 Content-Disposition：彻底防御 \r\n 头注入并用 RFC 5987 兼容中文文件名。
func formatContentDisposition(disposition, filename string) string {
	var clean strings.Builder
	for _, r := range filename {
		if r < 0x20 || r == 0x7f {
			continue
		}
		if r == '/' || r == '\\' {
			clean.WriteByte('_')
			continue
		}
		clean.WriteRune(r)
	}
	safeName := strings.TrimSpace(clean.String())
	if safeName == "" {
		safeName = "attachment"
	}

	var asciiFallback strings.Builder
	for _, r := range safeName {
		if r >= 0x20 && r <= 0x7e && r != '"' && r != '\\' {
			asciiFallback.WriteRune(r)
		} else {
			asciiFallback.WriteByte('_')
		}
	}
	fallback := strings.TrimSpace(asciiFallback.String())
	if fallback == "" {
		fallback = "attachment"
	}

	encoded := encodeRFC5987Value(safeName)
	return fmt.Sprintf(`%s; filename="%s"; filename*=UTF-8''%s`, disposition, fallback, encoded)
}

func encodeRFC5987Value(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		c := s[i]
		if isRFC5987AttrChar(c) {
			b.WriteByte(c)
		} else {
			fmt.Fprintf(&b, "%%%02X", c)
		}
	}
	return b.String()
}

func isRFC5987AttrChar(c byte) bool {
	if (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') {
		return true
	}
	switch c {
	case '!', '#', '$', '&', '+', '-', '.', '^', '_', '`', '|', '~':
		return true
	default:
		return false
	}
}

func applySandboxDownloadHeaders(w http.ResponseWriter, contentType, filename string, allowInline bool) {
	w.Header().Set("Content-Type", sanitizeContentType(contentType))
	w.Header().Set("Content-Security-Policy", SandboxMediaCSP)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	if allowInline && isSafeInlineMediaType(contentType) {
		w.Header().Set("Content-Disposition", formatContentDisposition("inline", filename))
		w.Header().Set("Cache-Control", "private, max-age=86400")
		return
	}
	w.Header().Set("Content-Disposition", formatContentDisposition("attachment", filename))
}

func applySandboxBIMIHeaders(w http.ResponseWriter, contentType string) {
	cleanCT := sanitizeContentType(contentType)
	w.Header().Set("Content-Type", cleanCT)
	w.Header().Set("Cache-Control", "public, max-age=86400")
	w.Header().Set("Content-Security-Policy", SandboxMediaCSP)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	if isSafeInlineMediaType(cleanCT) {
		w.Header().Set("Content-Disposition", formatContentDisposition("inline", "bimi-logo"))
		return
	}
	w.Header().Set("Content-Disposition", formatContentDisposition("attachment", "bimi-logo.svg"))
}

// ============================================================
// 全局安全响应头 & JSON 请求体上限
// ============================================================

func SecurityHeadersMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("X-Frame-Options", "DENY")
		w.Header().Set("Referrer-Policy", "strict-origin-when-cross-origin")
		w.Header().Set("Content-Security-Policy", GlobalSecurityCSP)
		next.ServeHTTP(w, r)
	})
}

func JSONBodyLimitMiddleware(maxBytes int64) func(http.Handler) http.Handler {
	if maxBytes <= 0 {
		maxBytes = MaxJSONBodyBytes
	}
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Body != nil && isMutatingMethod(r.Method) {
				ct := strings.ToLower(r.Header.Get("Content-Type"))
				// 附件与导入接口使用 multipart/form-data，拥有独立的流式体积上限
				if !strings.HasPrefix(ct, "multipart/form-data") && r.URL.Path != "/api/v1/attachments" && r.URL.Path != "/api/v1/account/import" && r.URL.Path != "/api/v1/account/restore" {
					r.Body = http.MaxBytesReader(w, r.Body, maxBytes)
				}
			}
			next.ServeHTTP(w, r)
		})
	}
}

// ============================================================
// 可信代理 IP 解析（替代无条件信任 X-Forwarded-For 的 middleware.RealIP）
// ============================================================

func parseTrustedProxies(entries []string) []netip.Prefix {
	out := make([]netip.Prefix, 0, len(entries))
	for _, raw := range entries {
		raw = strings.TrimSpace(raw)
		if raw == "" {
			continue
		}
		if strings.Contains(raw, "/") {
			if p, err := netip.ParsePrefix(raw); err == nil {
				out = append(out, p.Masked())
			}
			continue
		}
		if addr, err := netip.ParseAddr(raw); err == nil {
			unmapped := addr.Unmap()
			bits := 32
			if unmapped.Is6() {
				bits = 128
			}
			out = append(out, netip.PrefixFrom(unmapped, bits))
		}
	}
	return out
}

func isTrustedProxyAddr(addr netip.Addr, trusted []netip.Prefix) bool {
	if !addr.IsValid() || len(trusted) == 0 {
		return false
	}
	u := addr.Unmap()
	for _, p := range trusted {
		if p.Contains(u) {
			return true
		}
	}
	return false
}

func extractPeerAddr(remoteAddr string) (netip.Addr, bool) {
	host := strings.TrimSpace(remoteAddr)
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	host = strings.Trim(host, "[]")
	addr, err := netip.ParseAddr(host)
	if err != nil {
		return netip.Addr{}, false
	}
	return addr.Unmap(), true
}

func (s *Server) clientIP(r *http.Request) string {
	return clientIPFromRequest(r)
}

func clientIPFromRequest(r *http.Request) string {
	if r == nil {
		return ""
	}
	if addr, ok := extractPeerAddr(r.RemoteAddr); ok {
		return addr.String()
	}
	ip, _, err := net.SplitHostPort(r.RemoteAddr)
	if err == nil && ip != "" {
		return ip
	}
	return strings.TrimSpace(r.RemoteAddr)
}

type apiMiddlewareCtxKey int

const (
	trustedProxyCtxKey apiMiddlewareCtxKey = 1
	actorMetaCtxKey    apiMiddlewareCtxKey = 2
)

type requestActorMeta struct {
	userID uuid.UUID
	email  string
}

func attachRequestActorMeta(ctx context.Context) (context.Context, *requestActorMeta) {
	if ctx == nil {
		ctx = context.Background()
	}
	if existing, ok := ctx.Value(actorMetaCtxKey).(*requestActorMeta); ok && existing != nil {
		return ctx, existing
	}
	meta := &requestActorMeta{}
	return context.WithValue(ctx, actorMetaCtxKey, meta), meta
}

func setRequestActorSession(ctx context.Context, sess *auth.SessionData) {
	if ctx == nil || sess == nil {
		return
	}
	if meta, ok := ctx.Value(actorMetaCtxKey).(*requestActorMeta); ok && meta != nil {
		meta.userID = sess.UserID
		meta.email = sess.Email
	}
}

func isTrustedProxyFromContext(ctx context.Context) bool {
	if ctx == nil {
		return false
	}
	v, _ := ctx.Value(trustedProxyCtxKey).(bool)
	return v
}

// ClientMetaMiddleware 在 TrustedRealIPMiddleware 解析真实来源 IP 后，将客户端 IP 与 User-Agent 注入请求上下文。
func ClientMetaMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ctx := auth.WithClientMeta(r.Context(), clientIPFromRequest(r), r.UserAgent())
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

// IPBlocklistMiddleware 执行动态 IP/CIDR 封禁墙拦截（放行 /healthz 与 /readyz），命中返回 403 IP_BLOCKED 并按单 IP 1 分钟限频记录审计。
func (s *Server) IPBlocklistMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path := r.URL.Path
		if path == "/healthz" || path == "/readyz" || s == nil || s.authSvc == nil {
			next.ServeHTTP(w, r)
			return
		}
		ip := clientIPFromRequest(r)
		if ip != "" {
			if err := s.authSvc.CheckIPBlocked(r.Context(), ip); err != nil {
				if s.shouldAuditBlockedIPHit(ip) {
					s.recordAuditWithActor(r, nil, "", "security.blocklist.hit", "ip", ip, "blocked", map[string]any{
						"path":   path,
						"method": r.Method,
						"reason": err.Error(),
					})
				}
				writeAPIError(w, http.StatusForbidden, "IP_BLOCKED", err.Error(), nil)
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}

func (s *Server) shouldAuditBlockedIPHit(ip string) bool {
	ip = strings.TrimSpace(ip)
	if s == nil || ip == "" {
		return false
	}
	now := time.Now()
	s.ipBlockAuditMu.Lock()
	defer s.ipBlockAuditMu.Unlock()
	if s.ipBlockAuditDedup == nil {
		s.ipBlockAuditDedup = make(map[string]time.Time)
	}
	if exp, exists := s.ipBlockAuditDedup[ip]; exists && now.Before(exp) {
		return false
	}
	if len(s.ipBlockAuditDedup) > 1024 {
		for k, exp := range s.ipBlockAuditDedup {
			if !now.Before(exp) {
				delete(s.ipBlockAuditDedup, k)
			}
		}
	}
	s.ipBlockAuditDedup[ip] = now.Add(ipBlockedAuditWindow)
	return true
}

// TrustedRealIPMiddleware 仅当直连来源属于 trustedProxies 时，才按从右向左原则解析 X-Forwarded-For / X-Real-IP。
// 当 trustedProxies 为空时，绝不信任客户端伪造的转发头。
func TrustedRealIPMiddleware(trustedProxies []string) func(http.Handler) http.Handler {
	trusted := parseTrustedProxies(trustedProxies)
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if len(trusted) > 0 {
				if peer, ok := extractPeerAddr(r.RemoteAddr); ok && isTrustedProxyAddr(peer, trusted) {
					r = r.WithContext(context.WithValue(r.Context(), trustedProxyCtxKey, true))
					if resolved, found := resolveForwardedClientIP(r, trusted); found {
						r.RemoteAddr = resolved.String()
					}
				}
			}
			next.ServeHTTP(w, r)
		})
	}
}

func resolveForwardedClientIP(r *http.Request, trusted []netip.Prefix) (netip.Addr, bool) {
	if xff := strings.TrimSpace(r.Header.Get("X-Forwarded-For")); xff != "" {
		parts := strings.Split(xff, ",")
		var leftmostValid netip.Addr
		for i := len(parts) - 1; i >= 0; i-- {
			addr, ok := extractPeerAddr(parts[i])
			if !ok {
				continue
			}
			leftmostValid = addr
			if !isTrustedProxyAddr(addr, trusted) {
				return addr, true
			}
		}
		if leftmostValid.IsValid() {
			return leftmostValid, true
		}
	}
	if xri := strings.TrimSpace(r.Header.Get("X-Real-IP")); xri != "" {
		if addr, ok := extractPeerAddr(xri); ok {
			return addr, true
		}
	}
	return netip.Addr{}, false
}

// ============================================================
// 全局 CSRF 同源防护中间件
// ============================================================

func isMutatingMethod(method string) bool {
	switch method {
	case http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete:
		return true
	default:
		return false
	}
}

func normalizeOriginURL(raw string) (string, bool) {
	raw = strings.TrimSpace(raw)
	if raw == "" || strings.EqualFold(raw, "null") {
		return "", false
	}
	u, err := url.Parse(raw)
	if err != nil {
		return "", false
	}
	scheme := strings.ToLower(u.Scheme)
	if (scheme != "http" && scheme != "https") || u.Host == "" {
		return "", false
	}
	return scheme + "://" + normalizeHostPort(scheme, u.Host), true
}

func normalizeHostPort(scheme, host string) string {
	h := strings.ToLower(strings.TrimSpace(host))
	hostname, port, err := net.SplitHostPort(h)
	if err != nil {
		return h
	}
	if (scheme == "http" && port == "80") || (scheme == "https" && port == "443") {
		if strings.Contains(hostname, ":") {
			return "[" + hostname + "]"
		}
		return hostname
	}
	return net.JoinHostPort(hostname, port)
}

func isLoopbackHostname(rawHost string) bool {
	h := strings.TrimSpace(rawHost)
	if host, _, err := net.SplitHostPort(h); err == nil {
		h = host
	}
	h = strings.Trim(strings.ToLower(strings.TrimSpace(h)), "[]")
	return h == "localhost" || h == "127.0.0.1" || h == "::1"
}

func isOriginAllowed(rawOrigin string, r *http.Request, publicOrigin string) bool {
	normOrigin, ok := normalizeOriginURL(rawOrigin)
	if !ok {
		return false
	}
	if publicOrigin != "" {
		if normOrigin == publicOrigin {
			return true
		}
		// Only permit falling back to request Host when APP_PUBLIC_URL is set if Host is strictly local loopback.
		if !isLoopbackHostname(r.Host) {
			return false
		}
	}
	reqHost := strings.TrimSpace(r.Host)
	if reqHost == "" {
		return false
	}
	reqScheme := "http"
	if r.TLS != nil || (isTrustedProxyFromContext(r.Context()) && strings.EqualFold(strings.TrimSpace(r.Header.Get("X-Forwarded-Proto")), "https")) {
		reqScheme = "https"
	}
	reqOrigin := reqScheme + "://" + normalizeHostPort(reqScheme, reqHost)
	return normOrigin == reqOrigin
}

// CSRFMiddleware 对 POST/PUT/PATCH/DELETE（排除 /mcp 与 /healthz）执行同源 Origin / Referer / Sec-Fetch-Site 校验。
func CSRFMiddleware(appPublicURL string) func(http.Handler) http.Handler {
	publicOrigin, _ := normalizeOriginURL(appPublicURL)
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if !isMutatingMethod(r.Method) {
				next.ServeHTTP(w, r)
				return
			}
			path := r.URL.Path
			if path == "/healthz" || path == "/readyz" || path == "/mcp" || strings.HasPrefix(path, "/mcp/") ||
				strings.HasPrefix(path, "/api/v1/payments/callback/") || path == "/api/v1/webhooks/stripe" {
				next.ServeHTTP(w, r)
				return
			}

			fetchSite := strings.ToLower(strings.TrimSpace(r.Header.Get("Sec-Fetch-Site")))
			if fetchSite == "cross-site" {
				writeErr(w, http.StatusForbidden, "csrf validation failed: cross-site request blocked")
				return
			}

			origin := strings.TrimSpace(r.Header.Get("Origin"))
			if origin != "" {
				if !isOriginAllowed(origin, r, publicOrigin) {
					writeErr(w, http.StatusForbidden, "csrf validation failed: origin mismatch")
					return
				}
				next.ServeHTTP(w, r)
				return
			}

			referer := strings.TrimSpace(r.Header.Get("Referer"))
			if referer != "" {
				if !isOriginAllowed(referer, r, publicOrigin) {
					writeErr(w, http.StatusForbidden, "csrf validation failed: referer mismatch")
					return
				}
				next.ServeHTTP(w, r)
				return
			}

			// 无 Origin / Referer：仅允许浏览器显式声明 same-origin 或非浏览器无 Sec-Fetch-Site 客户端；拦截 same-site / none 等所有未知来源
			if fetchSite != "" && fetchSite != "same-origin" {
				writeErr(w, http.StatusForbidden, "csrf validation failed: cross-origin fetch site")
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}

func parseOriginCSV(raw string) []string {
	var out []string
	for _, part := range strings.Split(raw, ",") {
		if norm, ok := normalizeOriginURL(part); ok {
			out = append(out, norm)
		}
	}
	return out
}

func buildPublicCatalogAllowedOrigins(appPublicURL string, extraOrigins ...string) map[string]struct{} {
	allowed := make(map[string]struct{})
	if norm, ok := normalizeOriginURL(appPublicURL); ok {
		allowed[norm] = struct{}{}
		if u, err := url.Parse(norm); err == nil {
			host := strings.ToLower(strings.TrimSpace(u.Hostname()))
			parts := strings.Split(host, ".")
			if len(parts) >= 3 && (parts[0] == "app" || parts[0] == "mail") {
				apex := strings.Join(parts[1:], ".")
				if apexOrigin, ok := normalizeOriginURL(u.Scheme + "://" + apex); ok {
					allowed[apexOrigin] = struct{}{}
				}
				if wwwOrigin, ok := normalizeOriginURL(u.Scheme + "://www." + apex); ok {
					allowed[wwwOrigin] = struct{}{}
				}
			}
		}
	}
	if len(extraOrigins) > 0 {
		for _, item := range extraOrigins {
			for _, extra := range parseOriginCSV(item) {
				allowed[extra] = struct{}{}
			}
		}
	} else {
		for _, extra := range parseOriginCSV(os.Getenv("PUBLIC_CORS_ORIGINS")) {
			allowed[extra] = struct{}{}
		}
	}
	return allowed
}

// PublicCatalogCORSMiddleware 仅对无凭据公开只读端点（/api/v1/public/plans、/api/v1/auth/providers）
// 放行官网根域与 www 同源族 Origin 的 GET/OPTIONS 跨域读取。
func PublicCatalogCORSMiddleware(appPublicURL string, extraOrigins ...string) func(http.Handler) http.Handler {
	allowedSet := buildPublicCatalogAllowedOrigins(appPublicURL, extraOrigins...)
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			rawOrigin := strings.TrimSpace(r.Header.Get("Origin"))
			if rawOrigin != "" {
				w.Header().Add("Vary", "Origin")
				if r.Method == http.MethodGet || r.Method == http.MethodOptions {
					if normOrigin, ok := normalizeOriginURL(rawOrigin); ok {
						if _, allowed := allowedSet[normOrigin]; allowed {
							w.Header().Set("Access-Control-Allow-Origin", normOrigin)
							w.Header().Set("Access-Control-Allow-Methods", "GET, OPTIONS")
							w.Header().Set("Access-Control-Allow-Headers", "Accept, Content-Type")
							w.Header().Set("Access-Control-Max-Age", "86400")
							if r.Method == http.MethodOptions {
								w.WriteHeader(http.StatusNoContent)
								return
							}
						}
					}
				}
			}
			next.ServeHTTP(w, r)
		})
	}
}

// ============================================================
// Redis 限流中间件（高开销写接口与 AI 接口）
// ============================================================

func NewRateLimitMiddleware(rdb *redis.Client, scope string, limit int, window time.Duration) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if !enforceRateLimit(w, r, rdb, scope, limit, window) {
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}

func enforceRateLimit(w http.ResponseWriter, r *http.Request, rdb *redis.Client, scope string, limit int, window time.Duration) bool {
	if rdb == nil || limit <= 0 || window <= 0 {
		return true
	}
	actor := clientIPFromRequest(r)
	if sess := auth.SessionFromContext(r.Context()); sess != nil {
		actor = sess.UserID.String()
	}
	if actor == "" {
		actor = "anonymous"
	}

	key := fmt.Sprintf("rl:api:%s:%s", scope, actor)
	ctx := r.Context()
	cnt, err := rdb.Incr(ctx, key).Result()
	if err != nil {
		// Redis 瞬时异常时降级放行，避免影响可用性
		return true
	}
	if cnt == 1 {
		_ = rdb.Expire(ctx, key, window).Err()
	} else if ttl, ttlErr := rdb.TTL(ctx, key).Result(); ttlErr == nil && ttl < 0 {
		_ = rdb.Expire(ctx, key, window).Err()
	}

	remaining := limit - int(cnt)
	if remaining < 0 {
		remaining = 0
	}
	w.Header().Set("X-RateLimit-Limit", strconv.Itoa(limit))
	w.Header().Set("X-RateLimit-Remaining", strconv.Itoa(remaining))

	if int(cnt) > limit {
		retryAfter := int(window.Seconds())
		if ttl, ttlErr := rdb.TTL(ctx, key).Result(); ttlErr == nil && ttl > 0 {
			retryAfter = int(ttl.Seconds()) + 1
		}
		w.Header().Set("Retry-After", strconv.Itoa(retryAfter))
		writeErr(w, http.StatusTooManyRequests, "rate limit exceeded, please retry later")
		return false
	}
	return true
}

// RequestIDAndAccessLogMiddleware 为每个响应附加 X-Request-Id 并输出脱敏结构化访问日志（含已认证 user_id）。
func RequestIDAndAccessLogMiddleware(logger *slog.Logger) func(http.Handler) http.Handler {
	var nilServer *Server
	return nilServer.accessLogAndIDORMiddleware(logger)
}

type idorActorWindow struct {
	hits          []time.Time
	cooldownUntil time.Time
}

func isIDORMonitoredPath(path string) bool {
	return strings.HasPrefix(path, "/api/v1/threads/") ||
		strings.HasPrefix(path, "/api/v1/attachments/") ||
		strings.HasPrefix(path, "/api/v1/billing/orders/") ||
		strings.HasPrefix(path, "/api/v1/admin/") ||
		path == "/api/v1/admin" ||
		strings.HasPrefix(path, "/api/v1/drafts/") ||
		strings.HasPrefix(path, "/api/v1/notes/") ||
		strings.HasPrefix(path, "/api/v1/screener/senders/") ||
		strings.HasPrefix(path, "/api/v1/ai/digests/")
}

func (s *Server) accessLogAndIDORMiddleware(logger *slog.Logger) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			reqID := middleware.GetReqID(r.Context())
			if reqID != "" {
				w.Header().Set("X-Request-Id", reqID)
			}
			ctxWithMeta, actorMeta := attachRequestActorMeta(r.Context())
			if sess := auth.SessionFromContext(ctxWithMeta); sess != nil {
				actorMeta.userID = sess.UserID
				actorMeta.email = sess.Email
			}
			r = r.WithContext(ctxWithMeta)

			if logger == nil && (s == nil || s.authSvc == nil) {
				next.ServeHTTP(w, r)
				return
			}
			start := time.Now()
			ww := middleware.NewWrapResponseWriter(w, r.ProtoMajor)
			next.ServeHTTP(ww, r)

			path := r.URL.Path
			if path == "/healthz" || path == "/readyz" {
				return
			}
			status := ww.Status()
			if status == 0 {
				status = http.StatusOK
			}
			uidStr := ""
			if actorMeta.userID != uuid.Nil {
				uidStr = actorMeta.userID.String()
			}
			if logger != nil {
				attrs := []any{
					"request_id", reqID,
					"method", r.Method,
					"path", path,
					"status", status,
					"bytes", ww.BytesWritten(),
					"duration_ms", time.Since(start).Milliseconds(),
					"remote_ip", clientIPFromRequest(r),
				}
				if uidStr != "" {
					attrs = append(attrs, "user_id", uidStr)
				}
				logger.Info("http request", attrs...)
			}
			if s != nil && s.authSvc != nil && (status == http.StatusForbidden || status == http.StatusNotFound) && isIDORMonitoredPath(path) {
				s.observePotentialIDORScan(r, actorMeta, path, status)
			}
		})
	}
}

func (s *Server) observePotentialIDORScan(r *http.Request, actorMeta *requestActorMeta, path string, status int) {
	if s == nil || s.authSvc == nil {
		return
	}
	ip := clientIPFromRequest(r)
	actorKey := ""
	var actorUID *uuid.UUID
	actorEmail := ""
	if actorMeta != nil && actorMeta.userID != uuid.Nil {
		uid := actorMeta.userID
		actorUID = &uid
		actorEmail = actorMeta.email
		actorKey = "uid:" + uid.String()
	} else if ip != "" {
		actorKey = "ip:" + ip
	}
	if actorKey == "" {
		return
	}

	now := time.Now()
	cutoff := now.Add(-idorScanWindow)
	triggeredCount := 0

	s.idorScanMu.Lock()
	if s.idorScanWindows == nil {
		s.idorScanWindows = make(map[string]*idorActorWindow)
	}
	if len(s.idorScanWindows) > 2048 {
		for k, st := range s.idorScanWindows {
			if st == nil || (len(st.hits) == 0 && !now.Before(st.cooldownUntil)) {
				delete(s.idorScanWindows, k)
				continue
			}
			lastHit := st.hits[len(st.hits)-1]
			if lastHit.Before(cutoff) && !now.Before(st.cooldownUntil) {
				delete(s.idorScanWindows, k)
			}
		}
	}
	win := s.idorScanWindows[actorKey]
	if win == nil {
		win = &idorActorWindow{}
		s.idorScanWindows[actorKey] = win
	}
	kept := win.hits[:0]
	for _, t := range win.hits {
		if !t.Before(cutoff) {
			kept = append(kept, t)
		}
	}
	win.hits = append(kept, now)
	if len(win.hits) >= idorScanThreshold && !now.Before(win.cooldownUntil) {
		win.cooldownUntil = now.Add(idorScanCooldown)
		triggeredCount = len(win.hits)
	}
	s.idorScanMu.Unlock()

	if triggeredCount > 0 {
		s.recordAuditWithActor(r, actorUID, actorEmail, "security.idor_scan.suspected", "api_route", path, "failure", map[string]any{
			"actor_key":   actorKey,
			"count_60s":   triggeredCount,
			"status_code": status,
			"method":      r.Method,
			"path":        path,
		})
	}
}

func (s *Server) isRequestFromAdmin(r *http.Request) bool {
	if s == nil || r == nil {
		return false
	}
	if sess := auth.SessionFromContext(r.Context()); sess != nil {
		return sess.Role == "admin"
	}
	if s.authSvc == nil {
		return false
	}
	c, err := r.Cookie(auth.SessionCookieName)
	if err != nil || strings.TrimSpace(c.Value) == "" {
		return false
	}
	sess, err := s.authSvc.ValidateSession(r.Context(), c.Value)
	return err == nil && sess != nil && sess.Role == "admin"
}

func (s *Server) mcpEndpointGuardMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		pol := s.loadSitePolicy(r)
		if pol.MCPDisabled {
			writeAPIError(w, http.StatusServiceUnavailable, "MCP_DISABLED", "MCP service is temporarily disabled by administrator", nil)
			return
		}
		if pol.EmergencyReadOnly && isMutatingMethod(r.Method) && !s.isRequestFromAdmin(r) {
			writeAPIError(w, http.StatusServiceUnavailable, "EMERGENCY_READ_ONLY", "site is currently in emergency read-only mode", nil)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func (s *Server) publicWriteKillSwitchMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if isMutatingMethod(r.Method) {
			p := r.URL.Path
			if p != "/api/v1/auth/login" && p != "/api/v1/auth/logout" && p != "/api/v1/auth/oidc/totp" && p != "/api/v1/auth/desktop/exchange" && p != "/api/v1/auth/local/bootstrap" && p != "/api/v1/auth/local/shutdown" &&
				p != "/api/v1/auth/passkeys/login/begin" && p != "/api/v1/auth/passkeys/login/finish" {
				pol := s.loadSitePolicy(r)
				if pol.EmergencyReadOnly && !s.isRequestFromAdmin(r) {
					writeAPIError(w, http.StatusServiceUnavailable, "EMERGENCY_READ_ONLY", "site is currently in emergency read-only mode", nil)
					return
				}
			}
		}
		next.ServeHTTP(w, r)
	})
}

func isAllowedDuringMCPDisabled(method, p string) bool {
	if method == http.MethodGet && (p == "/api/v1/mcp/tokens" || p == "/api/v1/mcp/pending") {
		return true
	}
	if method == http.MethodDelete && strings.HasPrefix(p, "/api/v1/mcp/tokens/") {
		return true
	}
	if method == http.MethodPost && strings.HasPrefix(p, "/api/v1/mcp/pending/") && strings.HasSuffix(p, "/reject") {
		return true
	}
	return false
}

func isAllowedDuringAIDisabled(method, p string) bool {
	if method == http.MethodGet && p == "/api/v1/ai/status" {
		return true
	}
	if (method == http.MethodGet || method == http.MethodPut) && p == "/api/v1/ai/my-config" {
		return true
	}
	return false
}

func (s *Server) authenticatedKillSwitchMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p := r.URL.Path
		pol := s.loadSitePolicy(r)
		if (p == "/api/v1/mcp" || strings.HasPrefix(p, "/api/v1/mcp/")) && pol.MCPDisabled && !isAllowedDuringMCPDisabled(r.Method, p) {
			writeAPIError(w, http.StatusServiceUnavailable, "MCP_DISABLED", "MCP service is temporarily disabled by administrator", nil)
			return
		}
		if (p == "/api/v1/ai" || strings.HasPrefix(p, "/api/v1/ai/")) && pol.AIDisabled && !isAllowedDuringAIDisabled(r.Method, p) {
			writeAPIError(w, http.StatusServiceUnavailable, "AI_DISABLED", "AI features are temporarily disabled by administrator", nil)
			return
		}
		if pol.EmergencyReadOnly && isMutatingMethod(r.Method) {
			if p != "/api/v1/auth/step-up" && p != "/api/v1/auth/passkeys/step-up/begin" && p != "/api/v1/auth/passkeys/step-up/finish" && p != "/api/v1/admin" && !strings.HasPrefix(p, "/api/v1/admin/") {
				sess := auth.SessionFromContext(r.Context())
				if sess == nil || sess.Role != "admin" {
					writeAPIError(w, http.StatusServiceUnavailable, "EMERGENCY_READ_ONLY", "site is currently in emergency read-only mode", nil)
					return
				}
			}
		}
		next.ServeHTTP(w, r)
	})
}

// publicAuthRateLimitMiddleware 对公开注册、重置密码、OIDC 二次验证等高频风险接口实施按 IP 滑动频控。
func (s *Server) publicAuthRateLimitMiddleware(next http.Handler) http.Handler {
	var rdb *redis.Client
	if s.authSvc != nil {
		rdb = s.authSvc.Redis()
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && rdb != nil {
			switch r.URL.Path {
			case "/api/v1/auth/register":
				if !enforceRateLimit(w, r, rdb, "pub_register", 10, time.Hour) {
					return
				}
			case "/api/v1/auth/reset-password":
				if !enforceRateLimit(w, r, rdb, "pub_reset_pwd", 10, time.Hour) {
					return
				}
			case "/api/v1/auth/oidc/totp":
				if !enforceRateLimit(w, r, rdb, "pub_oidc_totp", 15, time.Minute) {
					return
				}
			case "/api/v1/auth/desktop/exchange":
				if !enforceRateLimit(w, r, rdb, "pub_desktop_exchange", 15, time.Minute) {
					return
				}
			}
		}
		next.ServeHTTP(w, r)
	})
}

// routeRateLimitMiddleware 对 AI、发信、附件上传、卡密核销、下单及图片代理等高开销接口统一实施基于 Redis 的频控。
func (s *Server) routeRateLimitMiddleware(next http.Handler) http.Handler {
	var rdb *redis.Client
	if s.authSvc != nil {
		rdb = s.authSvc.Redis()
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if rdb != nil {
			p := r.URL.Path
			switch {
			case r.Method == http.MethodGet && p == "/api/v1/proxy/image":
				if !enforceRateLimit(w, r, rdb, "proxy_img", 120, time.Minute) {
					return
				}
			case r.Method == http.MethodPost && p == "/api/v1/messages/send":
				if !enforceRateLimit(w, r, rdb, "send", 20, time.Minute) {
					return
				}
			case r.Method == http.MethodPost && p == "/api/v1/attachments":
				if !enforceRateLimit(w, r, rdb, "upload", 30, time.Minute) {
					return
				}
			case r.Method == http.MethodPost && p == "/api/v1/billing/redeem":
				if !enforceRateLimit(w, r, rdb, "redeem", 5, 10*time.Minute) {
					return
				}
			case r.Method == http.MethodPost && (p == "/api/v1/billing/orders" || p == "/api/v1/billing/stripe/checkout"):
				if !enforceRateLimit(w, r, rdb, "orders", 10, 10*time.Minute) {
					return
				}
			case r.Method == http.MethodPost && p == "/api/v1/auth/step-up":
				if !enforceRateLimit(w, r, rdb, "stepup", 10, 15*time.Minute) {
					return
				}
			case r.Method == http.MethodPost && p == "/api/v1/auth/passkeys/step-up/begin":
				if !enforceRateLimit(w, r, rdb, "passkey_stepup_begin", 15, 15*time.Minute) {
					return
				}
			case r.Method == http.MethodPost && p == "/api/v1/auth/passkeys/register/begin":
				if !enforceRateLimit(w, r, rdb, "passkey_register_begin", 15, 15*time.Minute) {
					return
				}
			case r.Method == http.MethodPost && p == "/api/v1/account/import":
				if !enforceRateLimit(w, r, rdb, "account_import", 5, 10*time.Minute) {
					return
				}
			case (r.Method == http.MethodGet || r.Method == http.MethodPost) && p == "/api/v1/account/export":
				if !enforceRateLimit(w, r, rdb, "account_export", 5, 10*time.Minute) {
					return
				}
			case r.Method == http.MethodPost && p == "/api/v1/account/restore":
				if !enforceRateLimit(w, r, rdb, "account_restore", 5, 10*time.Minute) {
					return
				}
			case r.Method == http.MethodPost && isExpensiveAIRoute(p):
				if !enforceRateLimit(w, r, rdb, "ai", 30, time.Minute) {
					return
				}
			}
		}
		next.ServeHTTP(w, r)
	})
}

func isExpensiveAIRoute(path string) bool {
	switch path {
	case "/api/v1/ai/compose", "/api/v1/ai/classify", "/api/v1/ai/my-style/learn", "/api/v1/ai/rules/generate", "/api/v1/ai/digests/generate", "/api/v1/admin/ai/classify", "/api/v1/admin/ai/embeddings/reindex":
		return true
	}
	if strings.HasPrefix(path, "/api/v1/ai/summarize/") {
		return true
	}
	if strings.HasPrefix(path, "/api/v1/ai/conversations/") && strings.HasSuffix(path, "/messages") {
		return true
	}
	return false
}
