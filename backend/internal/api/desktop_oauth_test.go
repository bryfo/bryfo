package api

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"bryfo/internal/auth"
	"bryfo/internal/config"
)

func TestAuthProvidersReportsDesktopDiscoveryMetadata(t *testing.T) {
	cfg := &config.Config{
		DeploymentMode: "self_hosted",
		AppPublicURL:   "https://mail.example.com",
	}
	authSvc := auth.NewService(nil, nil, nil, cfg, nil)
	router := NewRouter(authSvc, nil, nil, nil, nil, nil, nil, nil, nil, nil, "", nil)

	req := httptest.NewRequest(http.MethodGet, "/api/v1/auth/providers", nil)
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body.String())
	}
	var payload struct {
		SiteName            string              `json:"site_name"`
		ServerVersion       string              `json:"server_version"`
		DesktopCapabilities DesktopCapabilities `json:"desktop_capabilities"`
		DeploymentMode      string              `json:"deployment_mode"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
		t.Fatalf("decode response failed: %v", err)
	}
	if payload.SiteName != "Bryfo" {
		t.Fatalf("expected site_name=Bryfo, got %q", payload.SiteName)
	}
	if payload.ServerVersion == "" {
		t.Fatalf("expected non-empty server_version")
	}
	if !payload.DesktopCapabilities.OAuthExchange || !payload.DesktopCapabilities.MailOAuthDesktop {
		t.Fatalf("expected desktop capabilities enabled, got %+v", payload.DesktopCapabilities)
	}
}

func TestDesktopOIDCStartAndExchangeValidation(t *testing.T) {
	cfg := &config.Config{
		DeploymentMode: "self_hosted",
		AppPublicURL:   "https://mail.example.com",
	}
	authSvc := auth.NewService(nil, nil, nil, cfg, nil)
	router := NewRouter(authSvc, nil, nil, nil, nil, nil, nil, nil, nil, nil, "", nil)

	// Invalid PKCE challenge must return 400 INVALID_PKCE.
	reqStart := httptest.NewRequest(http.MethodGet, "/api/v1/auth/oidc/start?client=desktop&code_challenge=bad", nil)
	recStart := httptest.NewRecorder()
	router.ServeHTTP(recStart, reqStart)
	if recStart.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for invalid code_challenge, got %d: %s", recStart.Code, recStart.Body.String())
	}
	if !strings.Contains(recStart.Body.String(), "INVALID_PKCE") {
		t.Fatalf("expected INVALID_PKCE code, got %s", recStart.Body.String())
	}

	// Desktop exchange with short verifier returns 400 INVALID_PKCE (same-origin CSRF headers).
	body := bytes.NewBufferString(`{"ticket":"abc","code_verifier":"short"}`)
	reqEx := httptest.NewRequest(http.MethodPost, "/api/v1/auth/desktop/exchange", body)
	reqEx.Header.Set("Content-Type", "application/json")
	reqEx.Header.Set("Origin", "https://mail.example.com")
	recEx := httptest.NewRecorder()
	router.ServeHTTP(recEx, reqEx)
	if recEx.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for invalid verifier, got %d: %s", recEx.Code, recEx.Body.String())
	}
	if !strings.Contains(recEx.Body.String(), "INVALID_PKCE") {
		t.Fatalf("expected INVALID_PKCE code, got %s", recEx.Body.String())
	}
}

func TestWriteDesktopOAuthHandoffHTMLIsCSPSafe(t *testing.T) {
	rec := httptest.NewRecorder()
	writeDesktopOAuthHandoffHTML(
		rec,
		`bryfo://oauth-done?provider=google&status=ok`,
		`Connected <script>alert(1)</script>`,
		`Done & returning`,
	)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", rec.Code)
	}
	htmlOut := rec.Body.String()
	if strings.Contains(htmlOut, "<script>") {
		t.Fatalf("handoff HTML must not contain inline scripts: %s", htmlOut)
	}
	if !strings.Contains(htmlOut, `url=bryfo://oauth-done?provider=google&amp;status=ok`) {
		t.Fatalf("expected escaped meta refresh deep link in HTML: %s", htmlOut)
	}
	if rec.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("expected Cache-Control: no-store")
	}
}
