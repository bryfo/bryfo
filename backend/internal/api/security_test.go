package api

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"bryfo/internal/auth"
	"bryfo/internal/config"

	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"
)

// ============================================================
// [2.1 P0] 附件下载与 BIMI 代理防同源存储型 XSS & 文件名注入测试
// ============================================================

func TestAttachmentSandboxAndInlinePolicy(t *testing.T) {
	unsafeTypes := []string{
		"text/html",
		"text/html; charset=utf-8",
		"image/svg+xml",
		"application/pdf",
		"application/xhtml+xml",
		"application/javascript",
		"text/xml",
		"",
	}
	for _, ct := range unsafeTypes {
		rec := httptest.NewRecorder()
		applySandboxDownloadHeaders(rec, ct, "evil.html", true)

		if got := rec.Header().Get("Content-Security-Policy"); got != SandboxMediaCSP {
			t.Errorf("ct=%q: CSP=%q want %q", ct, got, SandboxMediaCSP)
		}
		if got := rec.Header().Get("X-Content-Type-Options"); got != "nosniff" {
			t.Errorf("ct=%q: X-Content-Type-Options=%q want nosniff", ct, got)
		}
		cd := rec.Header().Get("Content-Disposition")
		if !strings.HasPrefix(cd, "attachment;") {
			t.Errorf("ct=%q: unsafe type with allowInline=true must force attachment, got %q", ct, cd)
		}
	}

	safeTypes := []string{
		"image/png",
		"image/jpeg",
		"image/gif",
		"image/webp",
		"image/x-icon",
		"image/vnd.microsoft.icon",
		"image/png; charset=binary",
	}
	for _, ct := range safeTypes {
		rec := httptest.NewRecorder()
		applySandboxDownloadHeaders(rec, ct, "photo.png", true)

		if got := rec.Header().Get("Content-Security-Policy"); got != SandboxMediaCSP {
			t.Errorf("safe ct=%q: CSP=%q want %q", ct, got, SandboxMediaCSP)
		}
		if got := rec.Header().Get("X-Content-Type-Options"); got != "nosniff" {
			t.Errorf("safe ct=%q: X-Content-Type-Options=%q want nosniff", ct, got)
		}
		cd := rec.Header().Get("Content-Disposition")
		if !strings.HasPrefix(cd, "inline;") {
			t.Errorf("safe ct=%q: expected inline disposition, got %q", ct, cd)
		}
	}

	// allowInline=false 时即便是安全位图也必须 attachment
	rec := httptest.NewRecorder()
	applySandboxDownloadHeaders(rec, "image/png", "photo.png", false)
	if cd := rec.Header().Get("Content-Disposition"); !strings.HasPrefix(cd, "attachment;") {
		t.Fatalf("allowInline=false must use attachment, got %q", cd)
	}
}

func TestContentDispositionSanitizationAndRFC5987(t *testing.T) {
	// 1. 防 CRLF 头注入与路径穿越
	injected := "report.pdf\r\nSet-Cookie: hacked=1\nX-Evil: yes"
	cd := formatContentDisposition("attachment", injected)
	if strings.ContainsAny(cd, "\r\n") {
		t.Fatalf("Content-Disposition must strip CR/LF, got %q", cd)
	}

	// 2. 中文文件名 RFC 5987 编码
	cn := "财务报表 2026.pdf"
	cdCN := formatContentDisposition("attachment", cn)
	wantUTF8 := "filename*=UTF-8''%E8%B4%A2%E5%8A%A1%E6%8A%A5%E8%A1%A8%202026.pdf"
	if !strings.Contains(cdCN, wantUTF8) {
		t.Fatalf("expected RFC 5987 UTF-8 filename %q in %q", wantUTF8, cdCN)
	}
	if !strings.Contains(cdCN, `filename="`) {
		t.Fatalf("expected ASCII fallback filename in %q", cdCN)
	}

	// 3. BIMI SVG 强制 sandbox CSP + nosniff
	bimiRec := httptest.NewRecorder()
	applySandboxBIMIHeaders(bimiRec, "image/svg+xml")
	if bimiRec.Header().Get("Content-Security-Policy") != SandboxMediaCSP {
		t.Fatalf("BIMI must set sandbox CSP, got %q", bimiRec.Header().Get("Content-Security-Policy"))
	}
	if bimiRec.Header().Get("X-Content-Type-Options") != "nosniff" {
		t.Fatalf("BIMI must set nosniff")
	}
}

// ============================================================
// [2.2 P0] 全局 CSRF 防护中间件测试
// ============================================================

func TestCSRFMiddleware(t *testing.T) {
	mw := CSRFMiddleware("https://mail.example.com")
	okHandler := mw(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))

	cases := []struct {
		name         string
		method       string
		path         string
		host         string
		origin       string
		referer      string
		secFetchSite string
		wantStatus   int
	}{
		{"GET safe method ignores cross-site origin", http.MethodGet, "/api/v1/threads", "mail.example.com", "https://evil.com", "", "cross-site", http.StatusOK},
		{"/mcp POST excluded for bearer clients", http.MethodPost, "/mcp", "mail.example.com", "https://evil.com", "", "cross-site", http.StatusOK},
		{"/mcp/sub POST excluded", http.MethodPost, "/mcp/events", "mail.example.com", "https://evil.com", "", "cross-site", http.StatusOK},
		{"/healthz excluded", http.MethodPost, "/healthz", "mail.example.com", "https://evil.com", "", "cross-site", http.StatusOK},
		{"/readyz excluded", http.MethodPost, "/readyz", "mail.example.com", "https://evil.com", "", "cross-site", http.StatusOK},
		{"/webhooks/stripe excluded", http.MethodPost, "/api/v1/webhooks/stripe", "mail.example.com", "https://evil.com", "", "cross-site", http.StatusOK},
		{"POST matching APP_PUBLIC_URL origin allowed", http.MethodPost, "/api/v1/messages/send", "internal:8080", "https://mail.example.com", "", "same-origin", http.StatusOK},
		{"POST matching request Host allowed", http.MethodPost, "/api/v1/messages/send", "localhost:8080", "http://localhost:8080", "", "same-origin", http.StatusOK},
		{"POST cross-origin Origin blocked 403", http.MethodPost, "/api/v1/attachments", "mail.example.com", "https://evil.com", "", "", http.StatusForbidden},
		{"DELETE null Origin blocked 403", http.MethodDelete, "/api/v1/accounts/1", "mail.example.com", "null", "", "", http.StatusForbidden},
		{"PATCH matching Referer allowed when no Origin", http.MethodPatch, "/api/v1/threads/batch", "mail.example.com", "", "https://mail.example.com/inbox", "", http.StatusOK},
		{"PUT cross-origin Referer blocked 403", http.MethodPut, "/api/v1/drafts/1", "mail.example.com", "", "https://evil.com/phish", "", http.StatusForbidden},
		{"POST Sec-Fetch-Site cross-site blocked 403", http.MethodPost, "/api/v1/accounts/1/sync", "mail.example.com", "", "", "cross-site", http.StatusForbidden},
		{"POST Sec-Fetch-Site same-site without Origin blocked 403", http.MethodPost, "/api/v1/accounts/1/sync", "mail.example.com", "", "", "same-site", http.StatusForbidden},
		{"POST Sec-Fetch-Site same-origin allowed", http.MethodPost, "/api/v1/accounts/1/sync", "mail.example.com", "", "", "same-origin", http.StatusOK},
		{"POST non-browser curl without fetch headers allowed", http.MethodPost, "/api/v1/auth/login", "localhost:8080", "", "", "", http.StatusOK},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(tc.method, tc.path, nil)
			req.Host = tc.host
			if tc.origin != "" {
				req.Header.Set("Origin", tc.origin)
			}
			if tc.referer != "" {
				req.Header.Set("Referer", tc.referer)
			}
			if tc.secFetchSite != "" {
				req.Header.Set("Sec-Fetch-Site", tc.secFetchSite)
			}
			rec := httptest.NewRecorder()
			okHandler.ServeHTTP(rec, req)
			if rec.Code != tc.wantStatus {
				t.Fatalf("status=%d want %d (body=%s)", rec.Code, tc.wantStatus, rec.Body.String())
			}
		})
	}

	t.Run("untrusted peer X-Forwarded-Proto blocked while trusted proxy allowed", func(t *testing.T) {
		dynHandler := CSRFMiddleware("")(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusOK)
		}))

		spoofReq := httptest.NewRequest(http.MethodPost, "http://mail.example.com/api/v1/auth/login", nil)
		spoofReq.Host = "mail.example.com"
		spoofReq.RemoteAddr = "203.0.113.10:12345"
		spoofReq.Header.Set("X-Forwarded-Proto", "https")
		spoofReq.Header.Set("Origin", "https://mail.example.com")
		spoofRec := httptest.NewRecorder()
		dynHandler.ServeHTTP(spoofRec, spoofReq)
		if spoofRec.Code != http.StatusForbidden {
			t.Fatalf("untrusted X-Forwarded-Proto expected 403, got %d", spoofRec.Code)
		}

		trustedHandler := TrustedRealIPMiddleware([]string{"10.0.0.0/8"})(dynHandler)
		proxyReq := httptest.NewRequest(http.MethodPost, "http://mail.example.com/api/v1/auth/login", nil)
		proxyReq.Host = "mail.example.com"
		proxyReq.RemoteAddr = "10.1.2.3:4567"
		proxyReq.Header.Set("X-Forwarded-Proto", "https")
		proxyReq.Header.Set("Origin", "https://mail.example.com")
		proxyRec := httptest.NewRecorder()
		trustedHandler.ServeHTTP(proxyRec, proxyReq)
		if proxyRec.Code != http.StatusOK {
			t.Fatalf("trusted proxy X-Forwarded-Proto expected 200, got %d (body=%s)", proxyRec.Code, proxyRec.Body.String())
		}
	})
}

// ============================================================
// [2.5 P0] 可信代理 IP 解析（防伪造 X-Forwarded-For）
// ============================================================

func TestTrustedRealIPMiddleware(t *testing.T) {
	cases := []struct {
		name           string
		trustedProxies []string
		remoteAddr     string
		xff            string
		xRealIP        string
		wantIP         string
	}{
		{
			name:           "empty trusted proxies ignores forged XFF and X-Real-IP",
			trustedProxies: nil,
			remoteAddr:     "203.0.113.10:54321",
			xff:            "1.2.3.4",
			xRealIP:        "5.6.7.8",
			wantIP:         "203.0.113.10",
		},
		{
			name:           "untrusted peer ignores forged XFF",
			trustedProxies: []string{"10.0.0.0/8", "127.0.0.1"},
			remoteAddr:     "203.0.113.10:12345",
			xff:            "9.9.9.9",
			wantIP:         "203.0.113.10",
		},
		{
			name:           "trusted proxy picks rightmost untrusted IP defeating client XFF spoofing",
			trustedProxies: []string{"10.0.0.0/8"},
			remoteAddr:     "10.0.0.5:43210",
			xff:            "1.1.1.1, 198.51.100.77",
			wantIP:         "198.51.100.77",
		},
		{
			name:           "trusted multi-hop proxy chain skips trusted inner hops",
			trustedProxies: []string{"10.0.0.0/8", "172.16.0.0/12"},
			remoteAddr:     "10.0.0.5:43210",
			xff:            "198.51.100.88, 172.16.1.2, 10.0.0.2",
			wantIP:         "198.51.100.88",
		},
		{
			name:           "trusted proxy falls back to X-Real-IP when no XFF",
			trustedProxies: []string{"127.0.0.1"},
			remoteAddr:     "127.0.0.1:30000",
			xRealIP:        "198.51.100.42",
			wantIP:         "198.51.100.42",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var captured string
			mw := TrustedRealIPMiddleware(tc.trustedProxies)
			h := mw(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				captured = clientIPFromRequest(r)
				w.WriteHeader(http.StatusOK)
			}))
			req := httptest.NewRequest(http.MethodPost, "/api/v1/auth/login", nil)
			req.RemoteAddr = tc.remoteAddr
			if tc.xff != "" {
				req.Header.Set("X-Forwarded-For", tc.xff)
			}
			if tc.xRealIP != "" {
				req.Header.Set("X-Real-IP", tc.xRealIP)
			}
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)
			if captured != tc.wantIP {
				t.Fatalf("resolved IP=%q want %q", captured, tc.wantIP)
			}
		})
	}
}

// ============================================================
// [2.7 P1] 全局安全响应头 + 2 MiB JSON 请求体上限 + Redis 限流
// ============================================================

func TestSecurityHeadersAndJSONBodyLimit(t *testing.T) {
	h := SecurityHeadersMiddleware(JSONBodyLimitMiddleware(MaxJSONBodyBytes)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		if err := decodeJSON(r, &body); err != nil {
			writeDecodeErr(w, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true})
	})))

	// 1. 正常小请求通过并带齐全局安全响应头
	reqOK := httptest.NewRequest(http.MethodPost, "/api/v1/drafts", strings.NewReader(`{"subject":"hello"}`))
	recOK := httptest.NewRecorder()
	h.ServeHTTP(recOK, reqOK)
	if recOK.Code != http.StatusOK {
		t.Fatalf("small JSON expected 200, got %d (%s)", recOK.Code, recOK.Body.String())
	}
	if recOK.Header().Get("X-Content-Type-Options") != "nosniff" {
		t.Errorf("missing nosniff header")
	}
	if recOK.Header().Get("X-Frame-Options") != "DENY" {
		t.Errorf("missing X-Frame-Options: DENY")
	}
	if recOK.Header().Get("Referrer-Policy") != "strict-origin-when-cross-origin" {
		t.Errorf("missing Referrer-Policy")
	}
	csp := recOK.Header().Get("Content-Security-Policy")
	if !strings.Contains(csp, "style-src 'self' 'unsafe-inline'") ||
		!strings.Contains(csp, "script-src 'self' https://challenges.cloudflare.com") ||
		strings.Contains(csp, "script-src 'self' 'unsafe-inline'") ||
		!strings.Contains(csp, "img-src 'self' data: blob: https:;") ||
		strings.Contains(csp, "img-src 'self' data: blob: https: http:") ||
		!strings.Contains(csp, "connect-src 'self' https://challenges.cloudflare.com") ||
		!strings.Contains(csp, "frame-src 'self' blob: data: https://challenges.cloudflare.com") ||
		!strings.Contains(csp, "frame-ancestors 'none'") {
		t.Errorf("unexpected global CSP: %q", csp)
	}

	// 2. 超过 2 MiB 的 JSON 请求体必须被拦截返回 413
	huge := `{"data":"` + strings.Repeat("a", int(MaxJSONBodyBytes)+1024) + `"}`
	reqBig := httptest.NewRequest(http.MethodPost, "/api/v1/drafts", strings.NewReader(huge))
	recBig := httptest.NewRecorder()
	h.ServeHTTP(recBig, reqBig)
	if recBig.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("oversized JSON expected 413, got %d (%s)", recBig.Code, recBig.Body.String())
	}

	// 3. /api/v1/attachments multipart 上传不受 2 MiB JSON 限制阻断
	multipartHit := false
	uploadH := JSONBodyLimitMiddleware(MaxJSONBodyBytes)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n, err := io.Copy(io.Discard, r.Body)
		if err != nil {
			writeErr(w, http.StatusRequestEntityTooLarge, err.Error())
			return
		}
		if n > MaxJSONBodyBytes {
			multipartHit = true
		}
		w.WriteHeader(http.StatusCreated)
	}))
	reqUp := httptest.NewRequest(http.MethodPost, "/api/v1/attachments", bytes.NewReader(bytes.Repeat([]byte("x"), int(MaxJSONBodyBytes)+4096)))
	reqUp.Header.Set("Content-Type", "multipart/form-data; boundary=abc")
	recUp := httptest.NewRecorder()
	uploadH.ServeHTTP(recUp, reqUp)
	if recUp.Code != http.StatusCreated || !multipartHit {
		t.Fatalf("multipart attachment upload should bypass 2MiB JSON limit: code=%d hit=%v", recUp.Code, multipartHit)
	}
}

func TestRedisRateLimitMiddleware(t *testing.T) {
	rdb, cleanup := startAPIMiniRedis(t)
	defer cleanup()

	uid := uuid.New()
	mw := NewRateLimitMiddleware(rdb, "ai", 3, time.Minute)
	h := mw(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))

	for i := 1; i <= 3; i++ {
		req := httptest.NewRequest(http.MethodPost, "/api/v1/ai/compose", nil)
		req = req.WithContext(auth.WithSession(req.Context(), &auth.SessionData{UserID: uid}))
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("request %d expected 200, got %d", i, rec.Code)
		}
		if rec.Header().Get("X-RateLimit-Limit") != "3" {
			t.Fatalf("expected X-RateLimit-Limit=3, got %q", rec.Header().Get("X-RateLimit-Limit"))
		}
	}

	// 第 4 次触发 429
	req4 := httptest.NewRequest(http.MethodPost, "/api/v1/ai/compose", nil)
	req4 = req4.WithContext(auth.WithSession(req4.Context(), &auth.SessionData{UserID: uid}))
	rec4 := httptest.NewRecorder()
	h.ServeHTTP(rec4, req4)
	if rec4.Code != http.StatusTooManyRequests {
		t.Fatalf("4th request expected 429, got %d", rec4.Code)
	}
	if rec4.Header().Get("Retry-After") == "" {
		t.Fatalf("expected Retry-After header on 429 response")
	}

	// 验证 routeRateLimitMiddleware 自动覆盖 /api/v1/messages/send（20次/分）并放行 GET
	srv := &Server{authSvc: auth.NewService(nil, rdb, nil, &config.Config{}, nil)}
	routeH := srv.routeRateLimitMiddleware(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	sendUID := uuid.New()
	for i := 1; i <= 20; i++ {
		req := httptest.NewRequest(http.MethodPost, "/api/v1/messages/send", nil)
		req = req.WithContext(auth.WithSession(req.Context(), &auth.SessionData{UserID: sendUID}))
		rec := httptest.NewRecorder()
		routeH.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("send request %d expected 200, got %d", i, rec.Code)
		}
	}
	req21 := httptest.NewRequest(http.MethodPost, "/api/v1/messages/send", nil)
	req21 = req21.WithContext(auth.WithSession(req21.Context(), &auth.SessionData{UserID: sendUID}))
	rec21 := httptest.NewRecorder()
	routeH.ServeHTTP(rec21, req21)
	if rec21.Code != http.StatusTooManyRequests {
		t.Fatalf("21st send request expected 429, got %d", rec21.Code)
	}
}

// ============================================================
// Router 路由挂载与安全基线集成校验
// ============================================================

func TestNewRouterSecurityRoutesAndMiddlewareWiring(t *testing.T) {
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	cfg := &config.Config{
		AppPublicURL:   "https://mail.example.com",
		TrustedProxies: []string{"10.0.0.0/8"},
	}
	authSvc := auth.NewService(nil, nil, nil, cfg, logger)
	router := NewRouter(authSvc, nil, nil, nil, nil, nil, nil, nil, nil, nil, "", logger)

	// 1. /healthz 带全局安全响应头
	req := httptest.NewRequest(http.MethodGet, "/healthz", nil)
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("healthz expected 200, got %d", rec.Code)
	}
	if rec.Header().Get("X-Frame-Options") != "DENY" || rec.Header().Get("X-Content-Type-Options") != "nosniff" {
		t.Fatalf("missing global security headers on /healthz")
	}

	// 2. 跨站 POST 被 CSRF 拦截返回 403
	csrfReq := httptest.NewRequest(http.MethodPost, "/api/v1/auth/login", strings.NewReader(`{}`))
	csrfReq.Header.Set("Origin", "https://attacker.invalid")
	csrfRec := httptest.NewRecorder()
	router.ServeHTTP(csrfRec, csrfReq)
	if csrfRec.Code != http.StatusForbidden {
		t.Fatalf("cross-site POST to /api/v1/auth/login expected 403, got %d", csrfRec.Code)
	}

	// 3. /mcp POST 跳过 CSRF，进入 MCP Bearer 鉴权并返回合法 JSON 401
	mcpReq := httptest.NewRequest(http.MethodPost, "/mcp", strings.NewReader(`{}`))
	mcpReq.Header.Set("Origin", "https://external-agent.invalid")
	mcpRec := httptest.NewRecorder()
	router.ServeHTTP(mcpRec, mcpReq)
	if mcpRec.Code != http.StatusUnauthorized {
		t.Fatalf("/mcp without Bearer expected 401 (bypassing CSRF), got %d", mcpRec.Code)
	}
	var mcpErr map[string]string
	if err := json.Unmarshal(mcpRec.Body.Bytes(), &mcpErr); err != nil {
		t.Fatalf("/mcp error body not valid JSON: %v", err)
	}

	// 4. 所有新增安全与管理端路由均已正确挂载且受 RequireAuth 保护（无 Cookie 返回 401，而非 404）
	uidStr := uuid.New().String()
	tokStr := uuid.New().String()
	protectedEndpoints := []struct {
		method string
		path   string
	}{
		{http.MethodPatch, "/api/v1/auth/password"},
		{http.MethodPost, "/api/v1/auth/totp/recovery-codes"},
		{http.MethodGet, "/api/v1/security/sessions"},
		{http.MethodDelete, "/api/v1/security/sessions/deadbeef"},
		{http.MethodPost, "/api/v1/admin/users"},
		{http.MethodDelete, "/api/v1/admin/users/" + uidStr},
		{http.MethodPost, "/api/v1/admin/users/" + uidStr + "/verify-email"},
		{http.MethodPost, "/api/v1/admin/users/" + uidStr + "/status"},
		{http.MethodPost, "/api/v1/admin/users/" + uidStr + "/reset-password"},
		{http.MethodPost, "/api/v1/admin/users/" + uidStr + "/revoke-sessions"},
		{http.MethodPost, "/api/v1/admin/users/" + uidStr + "/disable-totp"},
		{http.MethodPatch, "/api/v1/admin/users/" + uidStr + "/role"},
		{http.MethodGet, "/api/v1/admin/users/" + uidStr + "/sessions"},
		{http.MethodDelete, "/api/v1/admin/users/" + uidStr + "/sessions/deadbeef"},
		{http.MethodGet, "/api/v1/admin/users/" + uidStr + "/mcp-tokens"},
		{http.MethodDelete, "/api/v1/admin/users/" + uidStr + "/mcp-tokens/" + tokStr},
		{http.MethodGet, "/api/v1/admin/users/" + uidStr + "/mail-accounts"},
		{http.MethodPost, "/api/v1/admin/users/" + uidStr + "/mail-accounts/" + tokStr + "/sync"},
		{http.MethodGet, "/api/v1/admin/smtp/config"},
		{http.MethodPut, "/api/v1/admin/smtp/config"},
		{http.MethodPost, "/api/v1/admin/smtp/test"},
		{http.MethodGet, "/api/v1/admin/security/alerts"},
		{http.MethodPut, "/api/v1/admin/security/alerts"},
		{http.MethodGet, "/api/v1/admin/security/blocklist"},
		{http.MethodPost, "/api/v1/admin/security/blocklist"},
		{http.MethodDelete, "/api/v1/admin/security/blocklist/" + tokStr},
		{http.MethodGet, "/api/v1/admin/security/posture"},
		{http.MethodGet, "/api/v1/admin/audit-logs"},
		{http.MethodGet, "/api/v1/admin/audit-logs/actions"},
		{http.MethodGet, "/api/v1/admin/audit-logs/export"},
		{http.MethodPost, "/api/v1/privacy/test"},
		{http.MethodPost, "/api/v1/auth/account/delete"},
		{http.MethodGet, "/api/v1/account/export"},
	}
	for _, ep := range protectedEndpoints {
		r := httptest.NewRequest(ep.method, ep.path, strings.NewReader(`{}`))
		r.Header.Set("Origin", "https://mail.example.com")
		w := httptest.NewRecorder()
		router.ServeHTTP(w, r)
		if w.Code != http.StatusUnauthorized {
			t.Errorf("%s %s without session expected 401, got %d (body=%s)", ep.method, ep.path, w.Code, w.Body.String())
		}
	}
}

func TestIPBlocklistAndIDORScanMiddleware(t *testing.T) {
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	authSvc := auth.NewService(nil, nil, nil, &config.Config{}, logger)

	var alertMu sync.Mutex
	var alerts []auth.AuditEvent
	authSvc.SetAlertObserver(func(_ context.Context, evt auth.AuditEvent) {
		alertMu.Lock()
		alerts = append(alerts, evt)
		alertMu.Unlock()
	})

	entry, err := authSvc.AddBlocklistEntry(context.Background(), auth.AddBlocklistInput{
		BlockType: auth.BlockTypeIP,
		Target:    "198.51.100.0/24",
		Reason:    "credential stuffing",
	})
	if err != nil {
		t.Fatalf("AddBlocklistEntry: %v", err)
	}

	router := NewRouter(authSvc, nil, nil, nil, nil, nil, nil, nil, nil, nil, "", logger)

	// 1. Blocked IP hits /api/v1/auth/providers -> 403 IP_BLOCKED and emits security.blocklist.hit
	blockedReq := httptest.NewRequest(http.MethodGet, "/api/v1/auth/providers", nil)
	blockedReq.RemoteAddr = "198.51.100.25:54321"
	blockedRec := httptest.NewRecorder()
	router.ServeHTTP(blockedRec, blockedReq)
	if blockedRec.Code != http.StatusForbidden || !strings.Contains(blockedRec.Body.String(), "IP_BLOCKED") {
		t.Fatalf("blocked IP expected 403 IP_BLOCKED, got %d (%s)", blockedRec.Code, blockedRec.Body.String())
	}
	alertMu.Lock()
	blockHitAudited := false
	for _, a := range alerts {
		if a.Action == "security.blocklist.hit" {
			blockHitAudited = true
		}
	}
	alertMu.Unlock()
	if !blockHitAudited {
		t.Fatalf("expected security.blocklist.hit audit event on blocked IP hit")
	}

	// 2. /healthz and /readyz remain accessible even from blocked IP
	for _, probePath := range []string{"/healthz", "/readyz"} {
		probeReq := httptest.NewRequest(http.MethodGet, probePath, nil)
		probeReq.RemoteAddr = "198.51.100.25:54321"
		probeRec := httptest.NewRecorder()
		router.ServeHTTP(probeRec, probeReq)
		if probeRec.Code != http.StatusOK {
			t.Fatalf("%s from blocked IP expected 200, got %d", probePath, probeRec.Code)
		}
	}

	// 3. Removing blocklist rule immediately restores access
	if err := authSvc.RemoveBlocklistEntry(context.Background(), entry.ID); err != nil {
		t.Fatalf("RemoveBlocklistEntry: %v", err)
	}
	unblockedReq := httptest.NewRequest(http.MethodGet, "/api/v1/auth/providers", nil)
	unblockedReq.RemoteAddr = "198.51.100.25:54321"
	unblockedRec := httptest.NewRecorder()
	router.ServeHTTP(unblockedRec, unblockedReq)
	if unblockedRec.Code != http.StatusOK {
		t.Fatalf("unblocked IP expected 200, got %d (%s)", unblockedRec.Code, unblockedRec.Body.String())
	}

	// 4. 15 consecutive 404s on monitored prefix trigger security.idor_scan.suspected once (with cooldown)
	srv := &Server{authSvc: authSvc, logger: logger}
	idorHandler := srv.accessLogAndIDORMiddleware(nil)(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNotFound)
	}))
	for i := 0; i < 18; i++ {
		req := httptest.NewRequest(http.MethodGet, "/api/v1/threads/"+uuid.NewString(), nil)
		req.RemoteAddr = "203.0.113.77:40000"
		rec := httptest.NewRecorder()
		idorHandler.ServeHTTP(rec, req)
	}

	alertMu.Lock()
	idorAlerts := 0
	for _, a := range alerts {
		if a.Action == "security.idor_scan.suspected" {
			idorAlerts++
		}
	}
	alertMu.Unlock()
	if idorAlerts != 1 {
		t.Fatalf("expected exactly 1 security.idor_scan.suspected alert (with 5m cooldown), got %d", idorAlerts)
	}
}

// 轻量 RESP2 测试服务器（供 api 限流单测使用）
type apiMiniRedis struct {
	ln  net.Listener
	mu  sync.Mutex
	kv  map[string]int
	exp map[string]time.Time
}

func startAPIMiniRedis(t *testing.T) (*redis.Client, func()) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen apiMiniRedis: %v", err)
	}
	srv := &apiMiniRedis{
		ln:  ln,
		kv:  make(map[string]int),
		exp: make(map[string]time.Time),
	}
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go srv.serve(conn)
		}
	}()
	rdb := redis.NewClient(&redis.Options{
		Addr:            ln.Addr().String(),
		Protocol:        2,
		DisableIdentity: true,
	})
	if err := rdb.Ping(context.Background()).Err(); err != nil {
		_ = ln.Close()
		t.Fatalf("ping apiMiniRedis: %v", err)
	}
	return rdb, func() {
		_ = rdb.Close()
		_ = ln.Close()
	}
}

func (m *apiMiniRedis) serve(conn net.Conn) {
	defer conn.Close()
	r := bufio.NewReader(conn)
	w := bufio.NewWriter(conn)
	for {
		line, err := r.ReadString('\n')
		if err != nil {
			return
		}
		line = strings.TrimRight(line, "\r\n")
		if !strings.HasPrefix(line, "*") {
			continue
		}
		n, _ := strconv.Atoi(line[1:])
		args := make([]string, 0, n)
		for i := 0; i < n; i++ {
			hdr, err := r.ReadString('\n')
			if err != nil {
				return
			}
			sz, _ := strconv.Atoi(strings.TrimPrefix(strings.TrimRight(hdr, "\r\n"), "$"))
			buf := make([]byte, sz+2)
			if _, err := io.ReadFull(r, buf); err != nil {
				return
			}
			args = append(args, string(buf[:sz]))
		}
		if len(args) == 0 {
			continue
		}
		cmd := strings.ToUpper(args[0])
		m.mu.Lock()
		switch cmd {
		case "PING":
			_, _ = w.WriteString("+PONG\r\n")
		case "INCR":
			k := args[1]
			if exp, ok := m.exp[k]; ok && time.Now().After(exp) {
				delete(m.kv, k)
				delete(m.exp, k)
			}
			m.kv[k]++
			_, _ = fmt.Fprintf(w, ":%d\r\n", m.kv[k])
		case "EXPIRE":
			k := args[1]
			secs, _ := strconv.Atoi(args[2])
			m.exp[k] = time.Now().Add(time.Duration(secs) * time.Second)
			_, _ = w.WriteString(":1\r\n")
		case "TTL":
			k := args[1]
			if exp, ok := m.exp[k]; ok {
				rem := int(time.Until(exp).Seconds())
				if rem < 0 {
					rem = 0
				}
				_, _ = fmt.Fprintf(w, ":%d\r\n", rem)
			} else {
				_, _ = w.WriteString(":-1\r\n")
			}
		case "CLIENT":
			_, _ = w.WriteString("+OK\r\n")
		default:
			_, _ = fmt.Fprintf(w, "-ERR unknown command %s\r\n", cmd)
		}
		m.mu.Unlock()
		if err := w.Flush(); err != nil {
			return
		}
	}
}

func TestPublicCatalogCORS_SiblingApexAllowed(t *testing.T) {
	mw := PublicCatalogCORSMiddleware("https://app.bryfo.com")
	handler := mw(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))

	// 1. Sibling apex GET is allowed without credentials header
	reqApex := httptest.NewRequest(http.MethodGet, "/api/v1/public/plans", nil)
	reqApex.Header.Set("Origin", "https://bryfo.com")
	recApex := httptest.NewRecorder()
	handler.ServeHTTP(recApex, reqApex)
	if recApex.Code != http.StatusOK {
		t.Fatalf("expected 200 on apex GET, got %d", recApex.Code)
	}
	if got := recApex.Header().Get("Access-Control-Allow-Origin"); got != "https://bryfo.com" {
		t.Fatalf("expected ACAO https://bryfo.com, got %q", got)
	}
	if got := recApex.Header().Get("Access-Control-Allow-Credentials"); got != "" {
		t.Fatalf("expected empty Access-Control-Allow-Credentials, got %q", got)
	}

	// 2. Sibling www preflight OPTIONS returns 204
	reqOpt := httptest.NewRequest(http.MethodOptions, "/api/v1/public/plans", nil)
	reqOpt.Header.Set("Origin", "https://www.bryfo.com")
	recOpt := httptest.NewRecorder()
	handler.ServeHTTP(recOpt, reqOpt)
	if recOpt.Code != http.StatusNoContent {
		t.Fatalf("expected 204 on www OPTIONS, got %d", recOpt.Code)
	}
	if got := recOpt.Header().Get("Access-Control-Allow-Origin"); got != "https://www.bryfo.com" {
		t.Fatalf("expected ACAO https://www.bryfo.com, got %q", got)
	}

	// 3. Untrusted origin receives no ACAO header
	reqEvil := httptest.NewRequest(http.MethodGet, "/api/v1/public/plans", nil)
	reqEvil.Header.Set("Origin", "https://attacker.invalid")
	recEvil := httptest.NewRecorder()
	handler.ServeHTTP(recEvil, reqEvil)
	if got := recEvil.Header().Get("Access-Control-Allow-Origin"); got != "" {
		t.Fatalf("expected empty ACAO for untrusted origin, got %q", got)
	}
}
