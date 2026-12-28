//go:build !mobile && !local_lite

package api

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"bryfo/internal/ai"
	"bryfo/internal/auth"
	"bryfo/internal/config"
	"bryfo/internal/db"
	"bryfo/internal/mail"
	"bryfo/internal/ops"
	"bryfo/internal/privacy"
	"bryfo/internal/settings"
	"bryfo/internal/storage"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/redis/go-redis/v9"
)

const (
	testPublicOrigin = "https://mail.example.com"
	testMetricsToken = "integration-metrics-bearer-token"
)

type integrationEnv struct {
	router       http.Handler
	rdb          *redis.Client
	adminSID     string
	userSID      string
	disabledSID  string
	adminUserID  uuid.UUID
	normalUserID uuid.UUID
}

func newIntegrationEnv(t *testing.T) *integrationEnv {
	t.Helper()
	rdb, cleanup := startIntegrationMiniRedis(t)
	t.Cleanup(cleanup)

	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	cfg := &config.Config{
		AppPublicURL:   testPublicOrigin,
		TrustedProxies: []string{"10.0.0.0/8"},
		MetricsToken:   testMetricsToken,
	}
	authSvc := auth.NewService(nil, rdb, nil, cfg, logger)
	st := settings.NewMemoryStore(cfg, nil)
	aiSvc := ai.NewService(nil, st, nil, logger)
	opsSvc := ops.NewService(nil, nil, t.TempDir(), testMetricsToken, nil)

	router := NewRouter(
		authSvc,
		nil, // mailSvc
		nil, // extSvc
		nil, // bimiSvc
		nil, // pushSvc
		aiSvc,
		nil, // toolSvc
		st,
		nil, // queueCli
		nil, // sseHub
		"",  // webDistDir
		logger,
		WithOpsService(opsSvc),
	)

	env := &integrationEnv{
		router:       router,
		rdb:          rdb,
		adminUserID:  uuid.New(),
		normalUserID: uuid.New(),
	}
	env.adminSID = env.seedSession(t, env.adminUserID, "admin@example.com", "Admin User", "admin", true)
	env.userSID = env.seedSession(t, env.normalUserID, "user@example.com", "Regular User", "member", true)
	env.disabledSID = env.seedSession(t, uuid.New(), "disabled@example.com", "Disabled User", "member", false)
	return env
}

func (e *integrationEnv) seedSession(t *testing.T, uid uuid.UUID, email, name, role string, active bool) string {
	t.Helper()
	sid := "sid_" + uuid.NewString()
	sessRaw, err := json.Marshal(auth.SessionData{
		SessionID:   sid,
		UserID:      uid,
		Email:       email,
		DisplayName: name,
		Role:        role,
		CreatedAt:   time.Now().UTC(),
	})
	if err != nil {
		t.Fatalf("marshal session: %v", err)
	}
	stateRaw, err := json.Marshal(map[string]any{
		"is_active":    active,
		"role":         role,
		"email":        email,
		"display_name": name,
	})
	if err != nil {
		t.Fatalf("marshal user state: %v", err)
	}
	ctx := context.Background()
	if err := e.rdb.Set(ctx, "sess:"+sid, sessRaw, time.Hour).Err(); err != nil {
		t.Fatalf("seed sess key: %v", err)
	}
	if err := e.rdb.Set(ctx, "user_state:"+uid.String(), stateRaw, time.Hour).Err(); err != nil {
		t.Fatalf("seed user_state key: %v", err)
	}
	return sid
}

func (e *integrationEnv) seedStepUpToken(t *testing.T, uid uuid.UUID) string {
	t.Helper()
	raw := "stepup_" + uuid.NewString()
	sid := ""
	switch uid {
	case e.adminUserID:
		sid = e.adminSID
	case e.normalUserID:
		sid = e.userSID
	}
	var sum [32]byte
	if sid != "" {
		sum = sha256.Sum256([]byte(uid.String() + ":" + auth.HashSessionID(sid) + ":" + raw))
	} else {
		sum = sha256.Sum256([]byte(uid.String() + ":" + raw))
	}
	key := "stepup:" + hex.EncodeToString(sum[:])
	if err := e.rdb.Set(context.Background(), key, "1", time.Minute).Err(); err != nil {
		t.Fatalf("seed stepup token: %v", err)
	}
	return raw
}

func (e *integrationEnv) doRequest(method, path, body, sid string, headers map[string]string) *httptest.ResponseRecorder {
	var bodyReader io.Reader
	if body != "" {
		bodyReader = strings.NewReader(body)
	}
	req := httptest.NewRequest(method, path, bodyReader)
	req.Host = "mail.example.com"
	if method == http.MethodPost || method == http.MethodPatch || method == http.MethodPut || method == http.MethodDelete {
		req.Header.Set("Origin", testPublicOrigin)
		req.Header.Set("Content-Type", "application/json")
	}
	if sid != "" {
		req.AddCookie(&http.Cookie{Name: auth.SessionCookieName, Value: sid})
	}
	for k, v := range headers {
		if v == "" {
			req.Header.Del(k)
		} else {
			req.Header.Set(k, v)
		}
	}
	rec := httptest.NewRecorder()
	e.router.ServeHTTP(rec, req)
	return rec
}

func TestIntegrationHealthzAndSecurityHeaders(t *testing.T) {
	env := newIntegrationEnv(t)

	// /healthz returns 200 {"status":"ok"} with all global security headers.
	rec := env.doRequest(http.MethodGet, "/healthz", "", "", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("/healthz status = %d, want 200 (body=%s)", rec.Code, rec.Body.String())
	}
	var body map[string]string
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("/healthz invalid json: %v", err)
	}
	if body["status"] != "ok" {
		t.Fatalf("/healthz status field = %q, want ok", body["status"])
	}

	assertSecurityHeaders(t, "/healthz", rec)

	// Security headers must also be present on authenticated admin endpoints and /metrics.
	recStatus := env.doRequest(http.MethodGet, "/api/v1/admin/system/status", "", env.adminSID, nil)
	if recStatus.Code != http.StatusOK {
		t.Fatalf("admin system status = %d, want 200 (body=%s)", recStatus.Code, recStatus.Body.String())
	}
	assertSecurityHeaders(t, "/api/v1/admin/system/status", recStatus)
}

func assertSecurityHeaders(t *testing.T, label string, rec *httptest.ResponseRecorder) {
	t.Helper()
	if got := rec.Header().Get("X-Content-Type-Options"); got != "nosniff" {
		t.Errorf("%s: X-Content-Type-Options = %q, want nosniff", label, got)
	}
	if got := rec.Header().Get("X-Frame-Options"); got != "DENY" {
		t.Errorf("%s: X-Frame-Options = %q, want DENY", label, got)
	}
	if got := rec.Header().Get("Referrer-Policy"); got != "strict-origin-when-cross-origin" {
		t.Errorf("%s: Referrer-Policy = %q, want strict-origin-when-cross-origin", label, got)
	}
	csp := rec.Header().Get("Content-Security-Policy")
	if csp == "" || !strings.Contains(csp, "frame-ancestors 'none'") || !strings.Contains(csp, "object-src 'none'") {
		t.Errorf("%s: unexpected Content-Security-Policy: %q", label, csp)
	}
}

func TestIntegrationUnauthenticatedReturns401(t *testing.T) {
	env := newIntegrationEnv(t)
	targetID := uuid.NewString()

	endpoints := []struct {
		method string
		path   string
		body   string
	}{
		{http.MethodGet, "/api/v1/threads", ""},
		{http.MethodGet, "/api/v1/auth/me", ""},
		{http.MethodGet, "/api/v1/admin/privacy/config", ""},
		{http.MethodPatch, "/api/v1/admin/privacy/config", `{"enabled":true}`},
		{http.MethodPost, "/api/v1/admin/privacy/test", `{"text":"hello"}`},
		{http.MethodGet, "/api/v1/admin/system/status", ""},
		{http.MethodGet, "/api/v1/admin/audit-logs", ""},
		{http.MethodGet, "/api/v1/admin/users", ""},
		{http.MethodPost, "/api/v1/admin/users/" + targetID + "/status", `{"is_active":false}`},
		{http.MethodPost, "/api/v1/admin/users/" + targetID + "/reset-password", `{"new_password":"NewPassword123"}`},
		{http.MethodPost, "/api/v1/admin/users/" + targetID + "/revoke-sessions", `{}`},
		{http.MethodGet, "/api/v1/admin/ai/usage", ""},
	}

	for _, ep := range endpoints {
		t.Run(ep.method+" "+ep.path, func(t *testing.T) {
			rec := env.doRequest(ep.method, ep.path, ep.body, "", nil)
			if rec.Code != http.StatusUnauthorized {
				t.Fatalf("unauthenticated %s %s = %d, want 401 (body=%s)", ep.method, ep.path, rec.Code, rec.Body.String())
			}
		})
	}

	// Disabled user session must also be rejected with 401 and revoked.
	recDisabled := env.doRequest(http.MethodGet, "/api/v1/threads", "", env.disabledSID, nil)
	if recDisabled.Code != http.StatusUnauthorized {
		t.Fatalf("disabled user /api/v1/threads = %d, want 401", recDisabled.Code)
	}
}

func TestIntegrationRegularUserForbiddenOnAdminRoutes(t *testing.T) {
	env := newIntegrationEnv(t)
	targetID := uuid.NewString()

	adminEndpoints := []struct {
		name   string
		method string
		path   string
		body   string
	}{
		{"privacy get config", http.MethodGet, "/api/v1/admin/privacy/config", ""},
		{"privacy patch config", http.MethodPatch, "/api/v1/admin/privacy/config", `{"enabled":true}`},
		{"privacy try-it test", http.MethodPost, "/api/v1/admin/privacy/test", `{"text":"alice@example.com"}`},
		{"privacy export rules", http.MethodGet, "/api/v1/admin/privacy/rules/export", ""},
		{"privacy import rules", http.MethodPost, "/api/v1/admin/privacy/rules/import", `{"rules":[]}`},
		{"system status", http.MethodGet, "/api/v1/admin/system/status", ""},
		{"admin metrics", http.MethodGet, "/api/v1/admin/metrics", ""},
		{"audit logs", http.MethodGet, "/api/v1/admin/audit-logs", ""},
		{"list users", http.MethodGet, "/api/v1/admin/users", ""},
		{"user set status", http.MethodPost, "/api/v1/admin/users/" + targetID + "/status", `{"is_active":false}`},
		{"user reset password", http.MethodPost, "/api/v1/admin/users/" + targetID + "/reset-password", `{"new_password":"NewPassword123"}`},
		{"user revoke sessions", http.MethodPost, "/api/v1/admin/users/" + targetID + "/revoke-sessions", `{}`},
		{"list invites", http.MethodGet, "/api/v1/admin/invites", ""},
		{"ai usage", http.MethodGet, "/api/v1/admin/ai/usage", ""},
	}

	for _, ep := range adminEndpoints {
		t.Run(ep.name, func(t *testing.T) {
			rec := env.doRequest(ep.method, ep.path, ep.body, env.userSID, nil)
			if rec.Code != http.StatusForbidden {
				t.Fatalf("regular user %s %s = %d, want 403 (body=%s)", ep.method, ep.path, rec.Code, rec.Body.String())
			}
		})
	}
}

func TestIntegrationCSRFProtectionAndMCPExemption(t *testing.T) {
	env := newIntegrationEnv(t)

	// 1. Cross-site Origin on mutating API routes returns 403.
	recOrigin := env.doRequest(http.MethodPost, "/api/v1/admin/privacy/test", `{"text":"hi"}`, env.adminSID, map[string]string{
		"Origin": "https://evil.attacker.invalid",
	})
	if recOrigin.Code != http.StatusForbidden {
		t.Fatalf("cross-site Origin expected 403, got %d (body=%s)", recOrigin.Code, recOrigin.Body.String())
	}

	// 2. Sec-Fetch-Site: cross-site without Origin returns 403.
	recFetchSite := env.doRequest(http.MethodPatch, "/api/v1/admin/privacy/config", `{"enabled":true}`, env.adminSID, map[string]string{
		"Origin":         "",
		"Sec-Fetch-Site": "cross-site",
	})
	if recFetchSite.Code != http.StatusForbidden {
		t.Fatalf("Sec-Fetch-Site: cross-site expected 403, got %d (body=%s)", recFetchSite.Code, recFetchSite.Body.String())
	}

	// 3. Cross-site Origin + Sec-Fetch-Site on /mcp and /mcp/* must NOT be blocked by Cookie CSRF
	// (reaches MCP Bearer auth and returns JSON 401 instead of 403).
	for _, mcpPath := range []string{"/mcp", "/mcp/stream"} {
		recMCP := env.doRequest(http.MethodPost, mcpPath, `{"jsonrpc":"2.0","method":"ping"}`, "", map[string]string{
			"Origin":         "https://external-mcp-client.invalid",
			"Sec-Fetch-Site": "cross-site",
		})
		if recMCP.Code != http.StatusUnauthorized {
			t.Fatalf("%s with cross-site headers expected 401 (bypassing CSRF), got %d (body=%s)", mcpPath, recMCP.Code, recMCP.Body.String())
		}
		var errPayload map[string]string
		if err := json.Unmarshal(recMCP.Body.Bytes(), &errPayload); err != nil {
			t.Fatalf("%s returned invalid JSON error body: %v", mcpPath, err)
		}
	}
}

func TestIntegrationOversizedJSONBodyReturns413(t *testing.T) {
	env := newIntegrationEnv(t)
	oversized := `{"email":"` + strings.Repeat("a", int(MaxJSONBodyBytes)+2048) + `"}`

	// Public route using writeDecodeErr -> 413
	recLogin := env.doRequest(http.MethodPost, "/api/v1/auth/login", oversized, "", nil)
	if recLogin.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("oversized POST /api/v1/auth/login = %d, want 413 (body=%s)", recLogin.Code, recLogin.Body.String())
	}

	// Authenticated route using writeDecodeErr -> 413
	recPwd := env.doRequest(http.MethodPatch, "/api/v1/auth/password", oversized, env.userSID, nil)
	if recPwd.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("oversized PATCH /api/v1/auth/password = %d, want 413 (body=%s)", recPwd.Code, recPwd.Body.String())
	}

	// Admin route using writeDecodeErr -> 413 (with valid Step-Up token)
	stepUp := env.seedStepUpToken(t, env.adminUserID)
	recAdmin := env.doRequest(http.MethodPost, "/api/v1/admin/users/"+uuid.NewString()+"/status", oversized, env.adminSID, map[string]string{
		auth.StepUpHeaderName: stepUp,
	})
	if recAdmin.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("oversized admin user status = %d, want 413 (body=%s)", recAdmin.Code, recAdmin.Body.String())
	}
}

func TestIntegrationPrivacyTestAndInvalidRegexRejection(t *testing.T) {
	env := newIntegrationEnv(t)

	// 1. Admin Try-It with valid draft config masks & restores round-trip.
	sampleText := "请联系 dev@corp.example，验证码 842910，工单 TKT-202699"
	validPayload, _ := json.Marshal(map[string]any{
		"text": sampleText,
		"config": map[string]any{
			"enabled": true,
			"mode":    "placeholder",
			"rules": []map[string]any{
				{
					"id":      "custom_ticket",
					"name":    "工单号",
					"kind":    "TICKET",
					"pattern": `TKT-\d{6}`,
					"enabled": true,
				},
			},
		},
	})
	rec := env.doRequest(http.MethodPost, "/api/v1/admin/privacy/test", string(validPayload), env.adminSID, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("POST /api/v1/admin/privacy/test = %d, want 200 (body=%s)", rec.Code, rec.Body.String())
	}
	var tryRes privacy.TryItResult
	if err := json.Unmarshal(rec.Body.Bytes(), &tryRes); err != nil {
		t.Fatalf("decode TryItResult: %v", err)
	}
	if len(tryRes.Hits) < 3 {
		t.Fatalf("expected >=3 privacy hits (EMAIL, OTP, TICKET), got %d (%+v)", len(tryRes.Hits), tryRes.Hits)
	}
	if tryRes.RestoredText != sampleText {
		t.Fatalf("RestoredText = %q, want %q", tryRes.RestoredText, sampleText)
	}
	if strings.Contains(tryRes.MaskedText, "dev@corp.example") || strings.Contains(tryRes.MaskedText, "TKT-202699") {
		t.Fatalf("MaskedText leaked original values: %q", tryRes.MaskedText)
	}

	// 2. Invalid RE2 custom regex rejected on both Try-It and PATCH config (400).
	invalidRegexes := []string{
		`[unclosed-group`,
		`(?<=lookbehind)\d+`,
	}
	for _, pat := range invalidRegexes {
		badTry, _ := json.Marshal(map[string]any{
			"text": "test 1234",
			"config": map[string]any{
				"enabled": true,
				"mode":    "obfuscate",
				"rules": []map[string]any{
					{"id": "bad_rule", "name": "Bad", "kind": "CUSTOM", "pattern": pat, "enabled": true},
				},
			},
		})
		recTryBad := env.doRequest(http.MethodPost, "/api/v1/admin/privacy/test", string(badTry), env.adminSID, nil)
		if recTryBad.Code != http.StatusBadRequest {
			t.Errorf("POST privacy/test with invalid RE2 %q = %d, want 400 (body=%s)", pat, recTryBad.Code, recTryBad.Body.String())
		}

		badPatch, _ := json.Marshal(map[string]any{
			"rules": []map[string]any{
				{"id": "bad_rule", "name": "Bad", "kind": "CUSTOM", "pattern": pat, "enabled": true},
			},
		})
		stepUp := env.seedStepUpToken(t, env.adminUserID)
		recPatchBad := env.doRequest(http.MethodPatch, "/api/v1/admin/privacy/config", string(badPatch), env.adminSID, map[string]string{
			auth.StepUpHeaderName: stepUp,
		})
		if recPatchBad.Code != http.StatusBadRequest {
			t.Errorf("PATCH privacy/config with invalid RE2 %q = %d, want 400 (body=%s)", pat, recPatchBad.Code, recPatchBad.Body.String())
		}
	}
}

func TestIntegrationMetricsAuthMatrix(t *testing.T) {
	env := newIntegrationEnv(t)

	// 1. Anonymous request -> 401
	recAnon := env.doRequest(http.MethodGet, "/metrics", "", "", nil)
	if recAnon.Code != http.StatusUnauthorized {
		t.Fatalf("anonymous /metrics = %d, want 401", recAnon.Code)
	}

	// 2. Regular (non-admin) user session -> 403
	recUser := env.doRequest(http.MethodGet, "/metrics", "", env.userSID, nil)
	if recUser.Code != http.StatusForbidden {
		t.Fatalf("non-admin /metrics = %d, want 403", recUser.Code)
	}

	// 3. Wrong METRICS_TOKEN bearer -> 401
	recWrong := env.doRequest(http.MethodGet, "/metrics", "", "", map[string]string{
		"Authorization": "Bearer wrong-token",
	})
	if recWrong.Code != http.StatusUnauthorized {
		t.Fatalf("wrong bearer /metrics = %d, want 401", recWrong.Code)
	}

	// 4. Valid METRICS_TOKEN bearer -> 200 Prometheus text format + security headers
	recToken := env.doRequest(http.MethodGet, "/metrics", "", "", map[string]string{
		"Authorization": "Bearer " + testMetricsToken,
	})
	if recToken.Code != http.StatusOK {
		t.Fatalf("valid bearer /metrics = %d, want 200 (body=%s)", recToken.Code, recToken.Body.String())
	}
	if ct := recToken.Header().Get("Content-Type"); ct != ops.PrometheusContentType {
		t.Fatalf("/metrics Content-Type = %q, want %q", ct, ops.PrometheusContentType)
	}
	if !strings.Contains(recToken.Body.String(), "go_goroutines ") || !strings.Contains(recToken.Body.String(), "bryfo_uptime_seconds ") {
		t.Fatalf("/metrics missing expected prometheus gauges:\n%s", recToken.Body.String())
	}
	assertSecurityHeaders(t, "/metrics", recToken)

	// 5. Admin session cookie -> 200
	recAdmin := env.doRequest(http.MethodGet, "/metrics", "", env.adminSID, nil)
	if recAdmin.Code != http.StatusOK {
		t.Fatalf("admin session /metrics = %d, want 200", recAdmin.Code)
	}
}

func TestIntegrationBlueTeamKillSwitchesAndStepUpGuards(t *testing.T) {
	env := newIntegrationEnv(t)
	stepUp := env.seedStepUpToken(t, env.adminUserID)

	// 1. Deadlock prevention: require_email_verify=true without system SMTP -> 400 SMTP_REQUIRED
	recDeadlock := env.doRequest(http.MethodPut, "/api/v1/admin/site-policy", `{"require_email_verify":true}`, env.adminSID, map[string]string{
		auth.StepUpHeaderName: stepUp,
	})
	if recDeadlock.Code != http.StatusBadRequest || !strings.Contains(recDeadlock.Body.String(), "SMTP_REQUIRED") {
		t.Fatalf("require_email_verify without SMTP = %d, want 400 SMTP_REQUIRED (body=%s)", recDeadlock.Code, recDeadlock.Body.String())
	}

	// 2. Partial merge of all 5 kill-switches + maintenance_banner truncation + reflection on /api/v1/auth/providers
	longBanner := strings.Repeat("维", 520)
	recSave := env.doRequest(http.MethodPut, "/api/v1/admin/site-policy", fmt.Sprintf(`{
		"emergency_read_only": true,
		"outbound_smtp_paused": true,
		"mcp_disabled": true,
		"ai_disabled": true,
		"invite_and_oidc_register_paused": true,
		"maintenance_banner": %q
	}`, longBanner), env.adminSID, map[string]string{
		auth.StepUpHeaderName: stepUp,
	})
	if recSave.Code != http.StatusOK {
		t.Fatalf("PUT site-policy = %d, want 200 (body=%s)", recSave.Code, recSave.Body.String())
	}

	recProv := env.doRequest(http.MethodGet, "/api/v1/auth/providers", "", "", nil)
	if recProv.Code != http.StatusOK ||
		!strings.Contains(recProv.Body.String(), `"emergency_read_only":true`) ||
		!strings.Contains(recProv.Body.String(), `"invite_and_oidc_register_paused":true`) {
		t.Fatalf("auth/providers missing kill-switch flags: %s", recProv.Body.String())
	}
	var provPayload struct {
		MaintenanceBanner string `json:"maintenance_banner"`
	}
	if err := json.Unmarshal(recProv.Body.Bytes(), &provPayload); err != nil {
		t.Fatalf("decode auth/providers: %v", err)
	}
	if len([]rune(provPayload.MaintenanceBanner)) != 500 {
		t.Fatalf("expected maintenance_banner truncated to 500 runes, got %d", len([]rune(provPayload.MaintenanceBanner)))
	}

	// 3. emergency_read_only blocks regular user writes & mail OAuth callback (503 EMERGENCY_READ_ONLY) while allowing logout & admin writes
	recUserWrite := env.doRequest(http.MethodPost, "/api/v1/drafts", `{"subject":"hi"}`, env.userSID, nil)
	if recUserWrite.Code != http.StatusServiceUnavailable || !strings.Contains(recUserWrite.Body.String(), "EMERGENCY_READ_ONLY") {
		t.Fatalf("emergency_read_only user POST /drafts = %d, want 503 EMERGENCY_READ_ONLY (body=%s)", recUserWrite.Code, recUserWrite.Body.String())
	}
	recMailOAuth := env.doRequest(http.MethodGet, "/api/v1/accounts/oauth/google/callback?state=s&code=c", "", "", nil)
	if recMailOAuth.Code != http.StatusServiceUnavailable || !strings.Contains(recMailOAuth.Body.String(), "EMERGENCY_READ_ONLY") {
		t.Fatalf("emergency_read_only /accounts/oauth/google/callback = %d, want 503 EMERGENCY_READ_ONLY (body=%s)", recMailOAuth.Code, recMailOAuth.Body.String())
	}

	// 4. mcp_disabled returns 503 MCP_DISABLED on /mcp and mutating token/approve routes, while allowing token revocation & pending rejection
	recMCP := env.doRequest(http.MethodPost, "/mcp", `{}`, "", nil)
	if recMCP.Code != http.StatusServiceUnavailable || !strings.Contains(recMCP.Body.String(), "MCP_DISABLED") {
		t.Fatalf("mcp_disabled /mcp = %d, want 503 MCP_DISABLED (body=%s)", recMCP.Code, recMCP.Body.String())
	}
	userStepUp := env.seedStepUpToken(t, env.normalUserID)
	recMCPCreateToken := env.doRequest(http.MethodPost, "/api/v1/mcp/tokens", `{"name":"cli"}`, env.userSID, map[string]string{
		auth.StepUpHeaderName: userStepUp,
	})
	if recMCPCreateToken.Code != http.StatusServiceUnavailable || !strings.Contains(recMCPCreateToken.Body.String(), "MCP_DISABLED") {
		t.Fatalf("mcp_disabled POST /api/v1/mcp/tokens = %d, want 503 MCP_DISABLED (body=%s)", recMCPCreateToken.Code, recMCPCreateToken.Body.String())
	}
	// GET /api/v1/mcp/tokens passes through authenticatedKillSwitchMiddleware (not 503 MCP_DISABLED)
	recMCPListTokens := env.doRequest(http.MethodGet, "/api/v1/mcp/tokens", "", env.userSID, nil)
	if recMCPListTokens.Code == http.StatusServiceUnavailable && strings.Contains(recMCPListTokens.Body.String(), "MCP_DISABLED") {
		t.Fatalf("mcp_disabled GET /api/v1/mcp/tokens must NOT be blocked by MCP_DISABLED, got %d (%s)", recMCPListTokens.Code, recMCPListTokens.Body.String())
	}

	// 5. ai_disabled returns 503 AI_DISABLED on AI execution endpoints while allowing GET /api/v1/ai/status (with ai_disabled=true), GET/PUT /api/v1/ai/my-config, and admin /api/v1/admin/ai/usage
	recAIStatus := env.doRequest(http.MethodGet, "/api/v1/ai/status", "", env.userSID, nil)
	if recAIStatus.Code != http.StatusOK || !strings.Contains(recAIStatus.Body.String(), `"ai_disabled":true`) {
		t.Fatalf("ai_disabled GET /api/v1/ai/status = %d, want 200 with ai_disabled:true (body=%s)", recAIStatus.Code, recAIStatus.Body.String())
	}
	recAIMyCfg := env.doRequest(http.MethodGet, "/api/v1/ai/my-config", "", env.userSID, nil)
	if recAIMyCfg.Code != http.StatusOK {
		t.Fatalf("ai_disabled GET /api/v1/ai/my-config = %d, want 200 (body=%s)", recAIMyCfg.Code, recAIMyCfg.Body.String())
	}
	recAISearch := env.doRequest(http.MethodGet, "/api/v1/ai/search?q=hello", "", env.userSID, nil)
	if recAISearch.Code != http.StatusServiceUnavailable || !strings.Contains(recAISearch.Body.String(), "AI_DISABLED") {
		t.Fatalf("ai_disabled GET /api/v1/ai/search = %d, want 503 AI_DISABLED (body=%s)", recAISearch.Code, recAISearch.Body.String())
	}
	recAdminUsage := env.doRequest(http.MethodGet, "/api/v1/admin/ai/usage?days=7", "", env.adminSID, nil)
	if recAdminUsage.Code != http.StatusOK || !strings.Contains(recAdminUsage.Body.String(), `"summary"`) {
		t.Fatalf("admin /ai/usage = %d, want 200 with summary (body=%s)", recAdminUsage.Code, recAdminUsage.Body.String())
	}

	// 6. Turn off emergency_read_only so we can isolate outbound_smtp_paused & registration_paused & user Step-Up
	recUpdate := env.doRequest(http.MethodPut, "/api/v1/admin/site-policy", `{"emergency_read_only":false,"mcp_disabled":false}`, env.adminSID, map[string]string{
		auth.StepUpHeaderName: stepUp,
	})
	if recUpdate.Code != http.StatusOK {
		t.Fatalf("PUT site-policy partial update = %d (body=%s)", recUpdate.Code, recUpdate.Body.String())
	}

	recSend := env.doRequest(http.MethodPost, "/api/v1/messages/send", `{}`, env.userSID, nil)
	if recSend.Code != http.StatusServiceUnavailable || !strings.Contains(recSend.Body.String(), "OUTBOUND_SMTP_PAUSED") {
		t.Fatalf("outbound_smtp_paused /messages/send = %d, want 503 OUTBOUND_SMTP_PAUSED (body=%s)", recSend.Code, recSend.Body.String())
	}

	recReg := env.doRequest(http.MethodPost, "/api/v1/auth/register", `{"email":"new@example.com","password":"Password123"}`, "", nil)
	if recReg.Code != http.StatusServiceUnavailable || !strings.Contains(recReg.Body.String(), "REGISTRATION_PAUSED") {
		t.Fatalf("invite_and_oidc_register_paused /auth/register = %d, want 503 REGISTRATION_PAUSED (body=%s)", recReg.Code, recReg.Body.String())
	}

	recOIDC := env.doRequest(http.MethodGet, "/api/v1/auth/oidc/callback?state=s&code=c", "", "", nil)
	if recOIDC.Code != http.StatusServiceUnavailable || !strings.Contains(recOIDC.Body.String(), "REGISTRATION_PAUSED") {
		t.Fatalf("invite_and_oidc_register_paused /auth/oidc/callback = %d, want 503 REGISTRATION_PAUSED (body=%s)", recOIDC.Code, recOIDC.Body.String())
	}

	recOIDCTOTP := env.doRequest(http.MethodPost, "/api/v1/auth/oidc/totp", `{"challenge_token":"invalid","totp_code":"123456"}`, "", nil)
	if recOIDCTOTP.Code != http.StatusUnauthorized {
		t.Fatalf("POST /auth/oidc/totp with invalid challenge = %d, want 401 (body=%s)", recOIDCTOTP.Code, recOIDCTOTP.Body.String())
	}

	// 7. Newly Step-Up guarded endpoints reject missing/invalid X-Bryfo-Step-Up with 403 STEP_UP_REQUIRED
	stepUpGuarded := []struct {
		method string
		path   string
		sid    string
	}{
		{http.MethodPost, "/api/v1/admin/invites", env.adminSID},
		{http.MethodDelete, "/api/v1/admin/invites/" + uuid.NewString(), env.adminSID},
		{http.MethodPost, "/api/v1/admin/users", env.adminSID},
		{http.MethodDelete, "/api/v1/admin/users/" + uuid.NewString(), env.adminSID},
		{http.MethodPost, "/api/v1/admin/users/" + uuid.NewString() + "/verify-email", env.adminSID},
		{http.MethodDelete, "/api/v1/admin/users/" + uuid.NewString() + "/sessions/deadbeef", env.adminSID},
		{http.MethodPost, "/api/v1/admin/users/" + uuid.NewString() + "/mail-accounts/" + uuid.NewString() + "/sync", env.adminSID},
		{http.MethodPost, "/api/v1/admin/ai/classify", env.adminSID},
		{http.MethodPost, "/api/v1/admin/ai/models/probe", env.adminSID},
		{http.MethodPost, "/api/v1/admin/ai/embeddings/reindex", env.adminSID},
		{http.MethodDelete, "/api/v1/admin/ai/embeddings/1", env.adminSID},
		{http.MethodPost, "/api/v1/admin/privacy/rules/import", env.adminSID},
		{http.MethodPatch, "/api/v1/admin/ai/limits", env.adminSID},
		{http.MethodGet, "/api/v1/admin/audit-logs/export", env.adminSID},
		{http.MethodPost, "/api/v1/admin/users/" + uuid.NewString() + "/revoke-sessions", env.adminSID},
		{http.MethodPost, "/api/v1/admin/system/queues/archived/retry", env.adminSID},
		{http.MethodPost, "/api/v1/admin/system/queues/archived/clear", env.adminSID},
		{http.MethodPost, "/api/v1/admin/system/queues/tasks/action", env.adminSID},
		{http.MethodPost, "/api/v1/admin/infra/gc", env.adminSID},
		{http.MethodPost, "/api/v1/auth/totp/recovery-codes", env.userSID},
		{http.MethodPost, "/api/v1/mcp/tokens", env.userSID},
		{http.MethodPatch, "/api/v1/mcp/tokens/" + uuid.NewString(), env.userSID},
		{http.MethodGet, "/api/v1/account/export", env.userSID},
	}
	for _, tc := range stepUpGuarded {
		rec := env.doRequest(tc.method, tc.path, `{}`, tc.sid, map[string]string{
			auth.StepUpHeaderName: "forged-step-up-token",
		})
		if rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), "STEP_UP_REQUIRED") {
			t.Errorf("%s %s with invalid step-up = %d, want 403 STEP_UP_REQUIRED (body=%s)", tc.method, tc.path, rec.Code, rec.Body.String())
		}
	}
}

// ============================================================
// Lightweight RESP2 server supporting session validation & sets
// ============================================================

type integrationMiniRedis struct {
	ln   net.Listener
	mu   sync.Mutex
	kv   map[string]string
	sets map[string]map[string]struct{}
	exp  map[string]time.Time
}

func startIntegrationMiniRedis(t *testing.T) (*redis.Client, func()) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen integrationMiniRedis: %v", err)
	}
	srv := &integrationMiniRedis{
		ln:   ln,
		kv:   make(map[string]string),
		sets: make(map[string]map[string]struct{}),
		exp:  make(map[string]time.Time),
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
		t.Fatalf("ping integrationMiniRedis: %v", err)
	}
	return rdb, func() {
		_ = rdb.Close()
		_ = ln.Close()
	}
}

func (m *integrationMiniRedis) evictIfExpiredLocked(k string) {
	if exp, ok := m.exp[k]; ok && time.Now().After(exp) {
		delete(m.kv, k)
		delete(m.sets, k)
		delete(m.exp, k)
	}
}

func (m *integrationMiniRedis) serve(conn net.Conn) {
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
		case "CLIENT":
			_, _ = w.WriteString("+OK\r\n")
		case "GET":
			k := args[1]
			m.evictIfExpiredLocked(k)
			if val, ok := m.kv[k]; ok {
				_, _ = fmt.Fprintf(w, "$%d\r\n%s\r\n", len(val), val)
			} else {
				_, _ = w.WriteString("$-1\r\n")
			}
		case "SET":
			k, v := args[1], args[2]
			nx := false
			var expDur time.Duration
			for i := 3; i < len(args); i++ {
				opt := strings.ToUpper(args[i])
				switch opt {
				case "NX":
					nx = true
				case "EX":
					if i+1 < len(args) {
						dur, _ := strconv.Atoi(args[i+1])
						expDur = time.Duration(dur) * time.Second
						i++
					}
				case "PX":
					if i+1 < len(args) {
						dur, _ := strconv.Atoi(args[i+1])
						expDur = time.Duration(dur) * time.Millisecond
						i++
					}
				}
			}
			m.evictIfExpiredLocked(k)
			if nx {
				if _, exists := m.kv[k]; exists {
					_, _ = w.WriteString("$-1\r\n")
					break
				}
			}
			m.kv[k] = v
			delete(m.exp, k)
			if expDur > 0 {
				m.exp[k] = time.Now().Add(expDur)
			}
			_, _ = w.WriteString("+OK\r\n")
		case "DEL":
			removed := 0
			for _, k := range args[1:] {
				if _, ok := m.kv[k]; ok {
					delete(m.kv, k)
					removed++
				}
				if _, ok := m.sets[k]; ok {
					delete(m.sets, k)
					removed++
				}
				delete(m.exp, k)
			}
			_, _ = fmt.Fprintf(w, ":%d\r\n", removed)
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
		case "EXISTS":
			found := 0
			for _, k := range args[1:] {
				m.evictIfExpiredLocked(k)
				if _, ok := m.kv[k]; ok {
					found++
				} else if _, ok := m.sets[k]; ok {
					found++
				}
			}
			_, _ = fmt.Fprintf(w, ":%d\r\n", found)
		case "INCR":
			k := args[1]
			m.evictIfExpiredLocked(k)
			cur, _ := strconv.Atoi(m.kv[k])
			cur++
			m.kv[k] = strconv.Itoa(cur)
			_, _ = fmt.Fprintf(w, ":%d\r\n", cur)
		case "SADD":
			k := args[1]
			if m.sets[k] == nil {
				m.sets[k] = make(map[string]struct{})
			}
			added := 0
			for _, member := range args[2:] {
				if _, exists := m.sets[k][member]; !exists {
					m.sets[k][member] = struct{}{}
					added++
				}
			}
			_, _ = fmt.Fprintf(w, ":%d\r\n", added)
		case "SREM":
			k := args[1]
			removed := 0
			if set, ok := m.sets[k]; ok {
				for _, member := range args[2:] {
					if _, exists := set[member]; exists {
						delete(set, member)
						removed++
					}
				}
			}
			_, _ = fmt.Fprintf(w, ":%d\r\n", removed)
		case "SMEMBERS":
			k := args[1]
			m.evictIfExpiredLocked(k)
			var buf bytes.Buffer
			set := m.sets[k]
			fmt.Fprintf(&buf, "*%d\r\n", len(set))
			for member := range set {
				fmt.Fprintf(&buf, "$%d\r\n%s\r\n", len(member), member)
			}
			_, _ = w.Write(buf.Bytes())
		default:
			_, _ = fmt.Fprintf(w, "-ERR unknown command %s\r\n", cmd)
		}
		m.mu.Unlock()
		if err := w.Flush(); err != nil {
			return
		}
	}
}

func TestHybridSearchVectorOTPEnrichmentPostgres(t *testing.T) {
	dsn := strings.TrimSpace(os.Getenv("BRYFO_TEST_DATABASE_URL"))
	if dsn == "" {
		t.Skip("BRYFO_TEST_DATABASE_URL not set; skipping pgvector semantic search OTP integration test")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()

	schemaName := "test_vec_otp_" + strings.ReplaceAll(uuid.NewString()[:8], "-", "")
	adminPool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatalf("connect admin pool: %v", err)
	}
	defer adminPool.Close()

	if err := db.Migrate(ctx, adminPool, nil); err != nil {
		t.Fatalf("migrate base schema: %v", err)
	}
	if _, err := adminPool.Exec(ctx, "CREATE SCHEMA "+schemaName); err != nil {
		t.Fatalf("create schema: %v", err)
	}
	defer func() {
		_, _ = adminPool.Exec(context.Background(), "DROP SCHEMA IF EXISTS "+schemaName+" CASCADE")
	}()

	poolCfg, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		t.Fatalf("parse dsn: %v", err)
	}
	if poolCfg.ConnConfig.RuntimeParams == nil {
		poolCfg.ConnConfig.RuntimeParams = map[string]string{}
	}
	poolCfg.ConnConfig.RuntimeParams["search_path"] = schemaName + ",public"
	pool, err := pgxpool.NewWithConfig(ctx, poolCfg)
	if err != nil {
		t.Fatalf("open scoped pool: %v", err)
	}
	defer pool.Close()

	if err := db.Migrate(ctx, pool, nil); err != nil {
		t.Fatalf("db.Migrate: %v", err)
	}

	mockEmbSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasSuffix(r.URL.Path, "/embeddings") {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"object": "list",
			"model":  "text-embedding-3-small",
			"data": []map[string]any{{
				"object":    "embedding",
				"index":     0,
				"embedding": []float64{0.25, 0.5, 0.75, 0.5},
			}},
			"usage": map[string]any{"prompt_tokens": 8, "total_tokens": 8},
		})
	}))
	defer mockEmbSrv.Close()

	rdb, cleanupRedis := startIntegrationMiniRedis(t)
	t.Cleanup(cleanupRedis)

	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	cfg := &config.Config{
		AppPublicURL:       testPublicOrigin,
		AIEmbeddingBaseURL: mockEmbSrv.URL,
		AIEmbeddingAPIKey:  "sk-test-embed",
		AIEmbeddingModel:   "text-embedding-3-small",
	}
	st := settings.NewMemoryStore(cfg, nil)
	blobStore, err := storage.NewLocalStore(t.TempDir())
	if err != nil {
		t.Fatalf("NewLocalStore: %v", err)
	}
	authSvc := auth.NewService(pool, rdb, nil, cfg, logger)
	mailSvc := mail.NewService(pool, rdb, nil, blobStore, nil, logger)
	aiSvc := ai.NewService(pool, st, nil, logger)
	aiSvc.SetAllowPrivateEndpoints(true)

	router := NewRouter(authSvc, mailSvc, nil, nil, nil, aiSvc, nil, st, nil, nil, "", logger)
	env := &integrationEnv{router: router, rdb: rdb}

	var userID, accID, inboxID uuid.UUID
	if err := pool.QueryRow(ctx, `
		INSERT INTO users (email, display_name, role, is_active)
		VALUES ('vector-user@example.com', 'Vector User', 'member', TRUE)
		RETURNING id
	`).Scan(&userID); err != nil {
		t.Fatalf("insert user: %v", err)
	}
	env.normalUserID = userID
	env.userSID = env.seedSession(t, userID, "vector-user@example.com", "Vector User", "member", true)

	if err := pool.QueryRow(ctx, `
		INSERT INTO mail_accounts (user_id, email, display_name, color_hex, provider_preset, auth_type, imap_host, imap_port, imap_security, smtp_host, smtp_port, smtp_security, username, secret_key_version, secret_enc)
		VALUES ($1, 'vector-user@example.com', 'Vector Mail', '#3b82f6', 'custom', 'password', 'imap.example.com', 993, 'tls', 'smtp.example.com', 465, 'tls', 'vector-user@example.com', 1, '\x00')
		RETURNING id
	`, userID).Scan(&accID); err != nil {
		t.Fatalf("insert mail account: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO folders (user_id, account_id, role, remote_path, display_name)
		VALUES ($1, $2, 'inbox', 'INBOX', 'Inbox')
		RETURNING id
	`, userID, accID).Scan(&inboxID); err != nil {
		t.Fatalf("insert inbox folder: %v", err)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO folders (user_id, account_id, role, remote_path, display_name)
		VALUES ($1, $2, 'trash', 'Trash', 'Trash')
	`, userID, accID); err != nil {
		t.Fatalf("insert trash folder: %v", err)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO embedding_models (base_url, model_name, dimensions, index_name, status, total_messages, done_messages, activated_at)
		VALUES ($1, 'text-embedding-3-small', 4, 'idx_test_vec_otp', 'active', 1, 1, now())
	`, mockEmbSrv.URL); err != nil {
		t.Fatalf("insert active embedding model: %v", err)
	}

	now := time.Now().UTC().Truncate(time.Second)
	var threadID, msgID uuid.UUID
	if err := pool.QueryRow(ctx, `
		INSERT INTO threads (user_id, account_id, thread_key, subject, snippet, primary_sender, primary_role, screener_status, unread_count, message_count, last_message_at)
		VALUES ($1, $2, 'vec-otp-1', 'Account Sign-In', 'Use your code below', 'security@service.example', 'inbox', 'approved', 1, 1, $3)
		RETURNING id
	`, userID, accID, now).Scan(&threadID); err != nil {
		t.Fatalf("insert thread: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO messages (user_id, account_id, thread_id, folder_id, rfc_message_id, from_name, from_email, subject, snippet, body_text, body_html_clean, search_text, is_read, is_draft, sent_at)
		VALUES ($1, $2, $3, $4, 'vec-otp-msg@service.example', 'Security', 'security@service.example', 'Account Sign-In', 'Use your code below', 'Your verification code is G-482910.', '<p>Your verification code is <strong>G-482910</strong>.</p>', 'account sign-in verification code', FALSE, FALSE, $5)
		RETURNING id
	`, userID, accID, threadID, inboxID, now).Scan(&msgID); err != nil {
		t.Fatalf("insert message: %v", err)
	}

	if err := aiSvc.EmbedSingleMessage(ctx, msgID); err != nil {
		t.Fatalf("EmbedSingleMessage: %v", err)
	}

	// Query with zero keyword overlap ("passphrase") so the hit must come purely from pgvector semantic search.
	rec := env.doRequest(http.MethodGet, "/api/v1/ai/search?q=passphrase", "", env.userSID, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/v1/ai/search = %d: %s", rec.Code, rec.Body.String())
	}
	var resp struct {
		Hits []struct {
			ThreadID    uuid.UUID `json:"thread_id"`
			MatchSource string    `json:"match_source"`
			OTPCode     string    `json:"otp_code"`
			UnreadCount int       `json:"unread_count"`
		} `json:"hits"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("unmarshal search response: %v", err)
	}
	if len(resp.Hits) != 1 || resp.Hits[0].ThreadID != threadID || resp.Hits[0].MatchSource != "semantic" ||
		resp.Hits[0].OTPCode != "482910" || resp.Hits[0].UnreadCount != 1 {
		t.Fatalf("unexpected semantic search hit: %+v", resp.Hits)
	}

	// Internal HybridSearch (used by AI/MCP tools, which apply privacy masking separately on snippet) must never attach raw otp_code.
	rawHits, err := aiSvc.HybridSearch(ctx, userID, "passphrase", nil, 5)
	if err != nil {
		t.Fatalf("aiSvc.HybridSearch: %v", err)
	}
	rawJSON, _ := json.Marshal(rawHits)
	if strings.Contains(string(rawJSON), `"otp_code"`) {
		t.Fatalf("internal HybridSearch leaked otp_code field into tool payload: %s", rawJSON)
	}

	// Marking read omits unread_count (0) while keeping otp_code available; moving to trash suppresses otp_code.
	if err := mailSvc.BatchUpdateThreads(ctx, userID, []uuid.UUID{threadID}, "mark_read"); err != nil {
		t.Fatalf("mark_read: %v", err)
	}
	recRead := env.doRequest(http.MethodGet, "/api/v1/ai/search?q=passphrase", "", env.userSID, nil)
	resp.Hits = nil
	if err := json.Unmarshal(recRead.Body.Bytes(), &resp); err != nil || len(resp.Hits) != 1 ||
		resp.Hits[0].OTPCode != "482910" || resp.Hits[0].UnreadCount != 0 {
		t.Fatalf("after mark_read semantic hit = %+v (err=%v)", resp.Hits, err)
	}

	if err := mailSvc.BatchUpdateThreads(ctx, userID, []uuid.UUID{threadID}, "trash"); err != nil {
		t.Fatalf("move to trash: %v", err)
	}
	recTrash := env.doRequest(http.MethodGet, "/api/v1/ai/search?q=passphrase", "", env.userSID, nil)
	resp.Hits = nil
	if err := json.Unmarshal(recTrash.Body.Bytes(), &resp); err != nil || len(resp.Hits) != 1 || resp.Hits[0].OTPCode != "" {
		t.Fatalf("trashed semantic hit should suppress otp_code, got %+v (err=%v)", resp.Hits, err)
	}
}
