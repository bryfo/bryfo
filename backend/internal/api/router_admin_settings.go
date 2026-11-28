package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"bryfo/internal/netguard"
	"bryfo/internal/settings"
	"bryfo/internal/storage"
)

func (s *Server) appPublicURL() string {
	if s != nil && s.authSvc != nil && s.authSvc.Config() != nil {
		if u := strings.TrimRight(strings.TrimSpace(s.authSvc.Config().AppPublicURL), "/"); u != "" {
			return u
		}
	}
	return "http://localhost:8080"
}

func (s *Server) isCloudMode() bool {
	return s != nil && s.authSvc != nil && s.authSvc.Config() != nil && s.authSvc.Config().IsCloud()
}

func (s *Server) allowAdminPrivateEndpoints() bool {
	if s.isCloudMode() {
		return false
	}
	if s != nil && s.authSvc != nil && s.authSvc.Config() != nil {
		return s.authSvc.Config().AIAllowPrivateEndpoints || s.authSvc.Config().MailAllowPrivateServers
	}
	return true
}

func (s *Server) oidcSeed() settings.OIDCSeed {
	if s == nil || s.authSvc == nil || s.authSvc.Config() == nil {
		return settings.OIDCSeed{}
	}
	cfg := s.authSvc.Config()
	return settings.OIDCSeed{
		Enabled:      cfg.OIDCEnabled,
		AutoRegister: cfg.OIDCAutoRegister,
		ProviderName: cfg.OIDCProviderName,
		IssuerURL:    cfg.OIDCIssuerURL,
		ClientID:     cfg.OIDCClientID,
		ClientSecret: cfg.OIDCClientSecret,
	}
}

func (s *Server) mailOAuthSeed() settings.MailOAuthSeed {
	if s == nil || s.authSvc == nil || s.authSvc.Config() == nil {
		return settings.MailOAuthSeed{}
	}
	cfg := s.authSvc.Config()
	return settings.MailOAuthSeed{
		GoogleClientID:        cfg.GoogleOAuthClientID,
		GoogleClientSecret:    cfg.GoogleOAuthClientSecret,
		MicrosoftClientID:     cfg.MicrosoftOAuthClientID,
		MicrosoftClientSecret: cfg.MicrosoftOAuthClientSecret,
	}
}

func (s *Server) objectStorageSeed() settings.ObjectStorageSeed {
	if s == nil || s.authSvc == nil || s.authSvc.Config() == nil {
		return settings.ObjectStorageSeed{Backend: "local", S3Region: "auto"}
	}
	cfg := s.authSvc.Config()
	return settings.ObjectStorageSeed{
		Backend:                cfg.StorageBackend,
		S3Endpoint:             cfg.S3Endpoint,
		S3Bucket:               cfg.S3Bucket,
		S3Region:               cfg.S3Region,
		S3AccessKeyID:          cfg.S3AccessKeyID,
		S3SecretAccessKey:      cfg.S3SecretAccessKey,
		S3ForcePathStyle:       cfg.S3ForcePathStyle,
		S3PresignDownload:      cfg.S3PresignDownload,
		OnDemandThresholdBytes: cfg.StorageOnDemandThresholdBytes,
	}
}

func (s *Server) observabilitySeed() settings.ObservabilitySeed {
	if s == nil || s.authSvc == nil || s.authSvc.Config() == nil {
		return settings.ObservabilitySeed{
			LogLevel:                       "info",
			IDLEActiveWindowMinutes:        30,
			IDLEOfflinePollIntervalMinutes: 15,
		}
	}
	cfg := s.authSvc.Config()
	return settings.ObservabilitySeed{
		LogLevel:                       cfg.LogLevel,
		SentryDSN:                      cfg.SentryDSN,
		MetricsToken:                   cfg.MetricsToken,
		IDLEActiveWindowMinutes:        cfg.IDLEActiveWindowMinutes,
		IDLEOfflinePollIntervalMinutes: cfg.IDLEOfflinePollIntervalMinutes,
	}
}

func writeSettingsSaveError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, settings.ErrAPIKeyRequiredOnOriginChange):
		writeAPIError(w, http.StatusBadRequest, "API_KEY_REQUIRED_ON_ORIGIN_CHANGE", err.Error(), nil)
	case errors.Is(err, netguard.ErrBlockedAddress):
		writeAPIError(w, http.StatusBadRequest, "SSRF_BLOCKED", err.Error(), nil)
	default:
		writeErr(w, http.StatusBadRequest, err.Error())
	}
}

// ============================================================
// 1. OIDC SSO (/api/v1/admin/security/oidc)
// ============================================================

type adminOIDCResponse struct {
	Enabled      bool   `json:"enabled"`
	AutoRegister bool   `json:"auto_register"`
	ProviderName string `json:"provider_name"`
	IssuerURL    string `json:"issuer_url"`
	ClientID     string `json:"client_id"`
	SecretSet    bool   `json:"secret_set"`
	Source       string `json:"source"`
	CallbackURL  string `json:"callback_url"`
}

func (s *Server) toAdminOIDCResponse(cfg settings.OIDCConfig) adminOIDCResponse {
	return adminOIDCResponse{
		Enabled:      cfg.Enabled,
		AutoRegister: cfg.AutoRegister,
		ProviderName: cfg.ProviderName,
		IssuerURL:    cfg.IssuerURL,
		ClientID:     cfg.ClientID,
		SecretSet:    cfg.SecretSet,
		Source:       cfg.Source,
		CallbackURL:  s.appPublicURL() + "/api/v1/auth/oidc/callback",
	}
}

func (s *Server) handleAdminGetOIDCConfig(w http.ResponseWriter, r *http.Request) {
	if s.settingsSt == nil {
		writeJSON(w, http.StatusOK, map[string]any{"config": s.toAdminOIDCResponse(settings.OIDCConfig{ProviderName: "SSO", Source: "none"})})
		return
	}
	cfg, err := s.settingsSt.ResolveOIDCConfig(r.Context(), s.oidcSeed())
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"config": s.toAdminOIDCResponse(cfg)})
}

func (s *Server) handleAdminSaveOIDCConfig(w http.ResponseWriter, r *http.Request) {
	if s.settingsSt == nil {
		writeAPIError(w, http.StatusServiceUnavailable, "SERVICE_UNAVAILABLE", "settings store unavailable", nil)
		return
	}
	var body struct {
		Enabled      bool   `json:"enabled"`
		AutoRegister bool   `json:"auto_register"`
		ProviderName string `json:"provider_name"`
		IssuerURL    string `json:"issuer_url"`
		ClientID     string `json:"client_id"`
		ClientSecret string `json:"client_secret"`
		ClearSecret  bool   `json:"clear_secret"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeDecodeErr(w, err)
		return
	}
	upd := settings.OIDCConfig{
		Enabled:      body.Enabled,
		AutoRegister: body.AutoRegister,
		ProviderName: body.ProviderName,
		IssuerURL:    body.IssuerURL,
		ClientID:     body.ClientID,
		ClientSecret: body.ClientSecret,
	}
	if err := s.settingsSt.SaveOIDCConfig(r.Context(), upd, body.ClearSecret, s.allowAdminPrivateEndpoints()); err != nil {
		s.recordAudit(r, "admin.oidc_config.update", "system_settings", "oidc_config", "failure", map[string]any{"reason": err.Error()})
		writeSettingsSaveError(w, err)
		return
	}
	saved, err := s.settingsSt.ResolveOIDCConfig(r.Context(), s.oidcSeed())
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.recordAudit(r, "admin.oidc_config.update", "system_settings", "oidc_config", "success", map[string]any{
		"enabled":       saved.Enabled,
		"auto_register": saved.AutoRegister,
		"issuer_url":    saved.IssuerURL,
		"secret_set":    saved.SecretSet,
	})
	writeJSON(w, http.StatusOK, map[string]any{"config": s.toAdminOIDCResponse(saved)})
}

func (s *Server) handleAdminTestOIDCDiscovery(w http.ResponseWriter, r *http.Request) {
	var body struct {
		IssuerURL string `json:"issuer_url"`
	}
	if r.Body != nil && r.ContentLength != 0 {
		if err := decodeJSON(r, &body); err != nil {
			writeDecodeErr(w, err)
			return
		}
	}
	issuerURL := strings.TrimRight(strings.TrimSpace(body.IssuerURL), "/")
	if issuerURL == "" && s.settingsSt != nil {
		if cur, err := s.settingsSt.ResolveOIDCConfig(r.Context(), s.oidcSeed()); err == nil {
			issuerURL = strings.TrimRight(strings.TrimSpace(cur.IssuerURL), "/")
		}
	}
	if issuerURL == "" {
		writeErr(w, http.StatusBadRequest, "issuer_url is required")
		return
	}

	allowPrivate := s.allowAdminPrivateEndpoints()
	discoveryURL := issuerURL + "/.well-known/openid-configuration"
	if _, err := netguard.ValidateEndpointURL(r.Context(), discoveryURL, s.isCloudMode(), allowPrivate); err != nil {
		s.recordAudit(r, "admin.oidc_config.test", "system_settings", "oidc_config", "failure", map[string]any{
			"issuer_url": issuerURL,
			"reason":     err.Error(),
		})
		writeSettingsSaveError(w, err)
		return
	}

	probeCtx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	cli := &http.Client{
		Timeout: 10 * time.Second,
		Transport: &http.Transport{
			DialContext:         netguard.NewSafeDialContext(8*time.Second, allowPrivate),
			TLSHandshakeTimeout: 8 * time.Second,
		},
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 3 {
				return fmt.Errorf("too many redirects")
			}
			_, err := netguard.ValidateEndpointURL(req.Context(), req.URL.String(), s.isCloudMode(), allowPrivate)
			return err
		},
	}

	req, err := http.NewRequestWithContext(probeCtx, http.MethodGet, discoveryURL, nil)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	req.Header.Set("Accept", "application/json")

	resp, err := cli.Do(req)
	if err != nil {
		s.recordAudit(r, "admin.oidc_config.test", "system_settings", "oidc_config", "failure", map[string]any{
			"issuer_url": issuerURL,
			"reason":     err.Error(),
		})
		writeErr(w, http.StatusBadGateway, "oidc discovery request failed: "+err.Error())
		return
	}
	defer resp.Body.Close()

	rawBytes, _ := io.ReadAll(io.LimitReader(resp.Body, 256*1024))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		s.recordAudit(r, "admin.oidc_config.test", "system_settings", "oidc_config", "failure", map[string]any{
			"issuer_url": issuerURL,
			"status":     resp.StatusCode,
		})
		writeErr(w, http.StatusBadGateway, fmt.Sprintf("oidc discovery returned HTTP %d", resp.StatusCode))
		return
	}

	var doc struct {
		Issuer                string `json:"issuer"`
		AuthorizationEndpoint string `json:"authorization_endpoint"`
		TokenEndpoint         string `json:"token_endpoint"`
	}
	if err := json.Unmarshal(rawBytes, &doc); err != nil || strings.TrimSpace(doc.Issuer) == "" || strings.TrimSpace(doc.AuthorizationEndpoint) == "" {
		s.recordAudit(r, "admin.oidc_config.test", "system_settings", "oidc_config", "failure", map[string]any{
			"issuer_url": issuerURL,
			"reason":     "invalid openid-configuration document",
		})
		writeErr(w, http.StatusBadGateway, "invalid openid-configuration document")
		return
	}

	s.recordAudit(r, "admin.oidc_config.test", "system_settings", "oidc_config", "success", map[string]any{
		"issuer": doc.Issuer,
	})
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":                     true,
		"issuer":                 doc.Issuer,
		"authorization_endpoint": doc.AuthorizationEndpoint,
		"token_endpoint":         doc.TokenEndpoint,
	})
}

// ============================================================
// 2. Mail XOAUTH2 (/api/v1/admin/security/oauth)
// ============================================================

type adminMailOAuthResponse struct {
	GoogleClientID       string `json:"google_client_id"`
	GoogleSecretSet      bool   `json:"google_secret_set"`
	GoogleRedirectURL    string `json:"google_redirect_url"`
	MicrosoftClientID    string `json:"microsoft_client_id"`
	MicrosoftSecretSet   bool   `json:"microsoft_secret_set"`
	MicrosoftRedirectURL string `json:"microsoft_redirect_url"`
	Source               string `json:"source"`
}

func (s *Server) toAdminMailOAuthResponse(cfg settings.MailOAuthConfig) adminMailOAuthResponse {
	pub := s.appPublicURL()
	return adminMailOAuthResponse{
		GoogleClientID:       cfg.GoogleClientID,
		GoogleSecretSet:      cfg.GoogleSecretSet,
		GoogleRedirectURL:    pub + "/api/v1/accounts/oauth/google/callback",
		MicrosoftClientID:    cfg.MicrosoftClientID,
		MicrosoftSecretSet:   cfg.MicrosoftSecretSet,
		MicrosoftRedirectURL: pub + "/api/v1/accounts/oauth/microsoft/callback",
		Source:               cfg.Source,
	}
}

func (s *Server) handleAdminGetMailOAuthConfig(w http.ResponseWriter, r *http.Request) {
	if s.settingsSt == nil {
		writeJSON(w, http.StatusOK, map[string]any{"config": s.toAdminMailOAuthResponse(settings.MailOAuthConfig{Source: "none"})})
		return
	}
	cfg, err := s.settingsSt.ResolveMailOAuthConfig(r.Context(), s.mailOAuthSeed())
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"config": s.toAdminMailOAuthResponse(cfg)})
}

func (s *Server) handleAdminSaveMailOAuthConfig(w http.ResponseWriter, r *http.Request) {
	if s.settingsSt == nil {
		writeAPIError(w, http.StatusServiceUnavailable, "SERVICE_UNAVAILABLE", "settings store unavailable", nil)
		return
	}
	var body struct {
		GoogleClientID        string `json:"google_client_id"`
		GoogleClientSecret    string `json:"google_client_secret"`
		ClearGoogleSecret     bool   `json:"clear_google_secret"`
		MicrosoftClientID     string `json:"microsoft_client_id"`
		MicrosoftClientSecret string `json:"microsoft_client_secret"`
		ClearMicrosoftSecret  bool   `json:"clear_microsoft_secret"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeDecodeErr(w, err)
		return
	}
	upd := settings.MailOAuthConfig{
		GoogleClientID:        body.GoogleClientID,
		GoogleClientSecret:    body.GoogleClientSecret,
		MicrosoftClientID:     body.MicrosoftClientID,
		MicrosoftClientSecret: body.MicrosoftClientSecret,
	}
	if err := s.settingsSt.SaveMailOAuthConfig(r.Context(), upd, body.ClearGoogleSecret, body.ClearMicrosoftSecret); err != nil {
		s.recordAudit(r, "admin.oauth_config.update", "system_settings", "mail_oauth_config", "failure", map[string]any{"reason": err.Error()})
		writeSettingsSaveError(w, err)
		return
	}
	saved, err := s.settingsSt.ResolveMailOAuthConfig(r.Context(), s.mailOAuthSeed())
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.recordAudit(r, "admin.oauth_config.update", "system_settings", "mail_oauth_config", "success", map[string]any{
		"google_configured":    saved.GoogleClientID != "" && saved.GoogleSecretSet,
		"microsoft_configured": saved.MicrosoftClientID != "" && saved.MicrosoftSecretSet,
	})
	writeJSON(w, http.StatusOK, map[string]any{"config": s.toAdminMailOAuthResponse(saved)})
}

// ============================================================
// 3. Cloudflare Turnstile (/api/v1/admin/security/turnstile)
// ============================================================

func (s *Server) handleAdminGetTurnstileConfig(w http.ResponseWriter, r *http.Request) {
	if s.settingsSt == nil {
		writeJSON(w, http.StatusOK, map[string]any{"config": settings.TurnstileConfig{Source: "none"}})
		return
	}
	var seedSite, seedSec string
	if s.authSvc != nil && s.authSvc.Config() != nil {
		seedSite = s.authSvc.Config().TurnstileSiteKey
		seedSec = s.authSvc.Config().TurnstileSecretKey
	}
	cfg, err := s.settingsSt.ResolveTurnstileConfig(r.Context(), seedSite, seedSec)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	cfg.SecretKey = ""
	writeJSON(w, http.StatusOK, map[string]any{"config": cfg})
}

func (s *Server) handleAdminSaveTurnstileConfig(w http.ResponseWriter, r *http.Request) {
	if s.settingsSt == nil {
		writeAPIError(w, http.StatusServiceUnavailable, "SERVICE_UNAVAILABLE", "settings store unavailable", nil)
		return
	}
	var body struct {
		SiteKey     string `json:"site_key"`
		SecretKey   string `json:"secret_key"`
		ClearSecret bool   `json:"clear_secret"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeDecodeErr(w, err)
		return
	}
	if err := s.settingsSt.SaveTurnstileConfig(r.Context(), body.SiteKey, body.SecretKey, body.ClearSecret); err != nil {
		s.recordAudit(r, "admin.turnstile_config.update", "system_settings", "turnstile_config", "failure", map[string]any{"reason": err.Error()})
		writeSettingsSaveError(w, err)
		return
	}
	var seedSite, seedSec string
	if s.authSvc != nil && s.authSvc.Config() != nil {
		seedSite = s.authSvc.Config().TurnstileSiteKey
		seedSec = s.authSvc.Config().TurnstileSecretKey
	}
	saved, err := s.settingsSt.ResolveTurnstileConfig(r.Context(), seedSite, seedSec)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	saved.SecretKey = ""
	s.recordAudit(r, "admin.turnstile_config.update", "system_settings", "turnstile_config", "success", map[string]any{
		"configured": saved.SiteKey != "" && saved.SecretSet,
	})
	writeJSON(w, http.StatusOK, map[string]any{"config": saved})
}

// ============================================================
// 4. Object Storage (/api/v1/admin/infra/storage-config)
// ============================================================

func sameEndpointOriginSimple(rawA, rawB string) bool {
	parseOrig := func(raw string) (string, bool) {
		u, err := url.Parse(strings.TrimSpace(raw))
		if err != nil || u.Scheme == "" || u.Hostname() == "" {
			return "", false
		}
		port := u.Port()
		if port == "" {
			if strings.EqualFold(u.Scheme, "https") {
				port = "443"
			} else {
				port = "80"
			}
		}
		return strings.ToLower(u.Scheme) + "://" + strings.ToLower(u.Hostname()) + ":" + port, true
	}
	oa, oka := parseOrig(rawA)
	ob, okb := parseOrig(rawB)
	return oka && okb && oa == ob
}

func (s *Server) handleAdminGetStorageConfig(w http.ResponseWriter, r *http.Request) {
	if s.settingsSt == nil {
		writeJSON(w, http.StatusOK, map[string]any{"config": settings.ObjectStorageConfig{Backend: "local", S3Region: "auto", Source: "env"}})
		return
	}
	cfg, err := s.settingsSt.ResolveObjectStorageConfig(r.Context(), s.objectStorageSeed())
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	cfg.S3SecretAccessKey = ""
	writeJSON(w, http.StatusOK, map[string]any{"config": cfg})
}

func (s *Server) handleAdminSaveStorageConfig(w http.ResponseWriter, r *http.Request) {
	if s.settingsSt == nil {
		writeAPIError(w, http.StatusServiceUnavailable, "SERVICE_UNAVAILABLE", "settings store unavailable", nil)
		return
	}
	var body struct {
		Backend                string `json:"backend"`
		S3Endpoint             string `json:"s3_endpoint"`
		S3Bucket               string `json:"s3_bucket"`
		S3Region               string `json:"s3_region"`
		S3AccessKeyID          string `json:"s3_access_key_id"`
		S3SecretAccessKey      string `json:"s3_secret_access_key"`
		ClearSecret            bool   `json:"clear_secret"`
		S3ForcePathStyle       bool   `json:"s3_force_path_style"`
		S3PresignDownload      bool   `json:"s3_presign_download"`
		OnDemandThresholdBytes int64  `json:"ondemand_threshold_bytes"`
		Force                  bool   `json:"force"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeDecodeErr(w, err)
		return
	}

	cur, err := s.settingsSt.ResolveObjectStorageConfig(r.Context(), s.objectStorageSeed())
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	targetBackend := strings.ToLower(strings.TrimSpace(body.Backend))
	if targetBackend == "" {
		targetBackend = "local"
	}
	targetBucket := strings.TrimSpace(body.S3Bucket)
	targetEndpoint := strings.TrimRight(strings.TrimSpace(body.S3Endpoint), "/")

	// Block accidental S3 bucket/endpoint change or S3 credential wipe on s3->local switch when S3 blobs exist unless Force=true.
	if !body.Force && s.dbPool != nil && cur.Backend == "s3" {
		changingS3Target := targetBackend == "s3" && (targetBucket != cur.S3Bucket || targetEndpoint != cur.S3Endpoint)
		wipingS3Reader := targetBackend == "local" && body.ClearSecret
		if changingS3Target || wipingS3Reader {
			if activeS3, cErr := storage.CountActiveBlobsByBackend(r.Context(), s.dbPool, "s3"); cErr == nil && activeS3 > 0 {
				writeAPIError(w, http.StatusConflict, "STORAGE_BUCKET_IN_USE", "existing S3 blobs reference the current bucket; migrate objects first or confirm force switch", map[string]any{
					"active_s3_blobs": activeS3,
				})
				return
			}
		}
	}

	upd := settings.ObjectStorageConfig{
		Backend:                targetBackend,
		S3Endpoint:             targetEndpoint,
		S3Bucket:               targetBucket,
		S3Region:               body.S3Region,
		S3AccessKeyID:          body.S3AccessKeyID,
		S3SecretAccessKey:      body.S3SecretAccessKey,
		S3ForcePathStyle:       body.S3ForcePathStyle,
		S3PresignDownload:      body.S3PresignDownload,
		OnDemandThresholdBytes: body.OnDemandThresholdBytes,
	}
	allowPrivate := s.allowAdminPrivateEndpoints()
	if err := s.settingsSt.SaveObjectStorageConfig(r.Context(), upd, body.ClearSecret, allowPrivate); err != nil {
		s.recordAudit(r, "admin.storage_config.update", "system_settings", "storage_config", "failure", map[string]any{"reason": err.Error()})
		writeSettingsSaveError(w, err)
		return
	}

	saved, err := s.settingsSt.ResolveObjectStorageConfig(r.Context(), s.objectStorageSeed())
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	if s.opsSvc != nil {
		s.opsSvc.SetBlobStorageMode(saved.Backend)
	}
	if s.dedupStore != nil {
		if dyn := s.dedupStore.DynamicInner(); dyn != nil {
			if saved.Backend == "s3" {
				s3Cfg := storage.S3Config{
					Endpoint:        saved.S3Endpoint,
					Bucket:          saved.S3Bucket,
					Region:          saved.S3Region,
					AccessKeyID:     saved.S3AccessKeyID,
					SecretAccessKey: saved.S3SecretAccessKey,
					ForcePathStyle:  saved.S3ForcePathStyle,
					PresignDownload: saved.S3PresignDownload,
				}
				if s3St, sErr := storage.NewSafeS3Store(r.Context(), s3Cfg, allowPrivate); sErr == nil {
					dyn.SetS3(s3St, s3Cfg, true)
				}
			} else {
				dyn.SetLocal(!saved.S3SecretSet)
			}
		}
	}

	saved.S3SecretAccessKey = ""
	s.recordAudit(r, "admin.storage_config.update", "system_settings", "storage_config", "success", map[string]any{
		"backend":                  saved.Backend,
		"s3_bucket":                saved.S3Bucket,
		"ondemand_threshold_bytes": saved.OnDemandThresholdBytes,
	})
	writeJSON(w, http.StatusOK, map[string]any{"config": saved})
}

func (s *Server) handleAdminTestStorageConfig(w http.ResponseWriter, r *http.Request) {
	var body struct {
		S3Endpoint        string `json:"s3_endpoint"`
		S3Bucket          string `json:"s3_bucket"`
		S3Region          string `json:"s3_region"`
		S3AccessKeyID     string `json:"s3_access_key_id"`
		S3SecretAccessKey string `json:"s3_secret_access_key"`
		S3ForcePathStyle  *bool  `json:"s3_force_path_style"`
	}
	hasPayload := false
	if r.Body != nil && r.ContentLength != 0 {
		if err := decodeJSON(r, &body); err != nil {
			writeDecodeErr(w, err)
			return
		}
		hasPayload = body.S3Bucket != "" || body.S3AccessKeyID != "" || body.S3Endpoint != "" ||
			body.S3Region != "" || body.S3SecretAccessKey != "" || body.S3ForcePathStyle != nil
	}

	var cur settings.ObjectStorageConfig
	if s.settingsSt != nil {
		cur, _ = s.settingsSt.ResolveObjectStorageConfig(r.Context(), s.objectStorageSeed())
	}

	endpoint := strings.TrimRight(strings.TrimSpace(body.S3Endpoint), "/")
	if !hasPayload && endpoint == "" {
		endpoint = cur.S3Endpoint
	}
	bucket := strings.TrimSpace(body.S3Bucket)
	if bucket == "" {
		bucket = cur.S3Bucket
	}
	region := strings.TrimSpace(body.S3Region)
	if region == "" {
		region = cur.S3Region
	}
	if region == "" {
		region = "auto"
	}
	ak := strings.TrimSpace(body.S3AccessKeyID)
	if ak == "" {
		ak = cur.S3AccessKeyID
	}
	sk := strings.TrimSpace(body.S3SecretAccessKey)
	if sk == "" && cur.S3SecretSet {
		oldEndpoint := strings.TrimRight(strings.TrimSpace(cur.S3Endpoint), "/")
		if endpoint != "" && (oldEndpoint == "" || !sameEndpointOriginSimple(oldEndpoint, endpoint)) {
			writeAPIError(w, http.StatusBadRequest, "API_KEY_REQUIRED_ON_ORIGIN_CHANGE", settings.ErrAPIKeyRequiredOnOriginChange.Error(), nil)
			return
		}
		if endpoint == "" && oldEndpoint != "" {
			writeAPIError(w, http.StatusBadRequest, "API_KEY_REQUIRED_ON_ORIGIN_CHANGE", settings.ErrAPIKeyRequiredOnOriginChange.Error(), nil)
			return
		}
		sk = cur.S3SecretAccessKey
	}
	forcePath := cur.S3ForcePathStyle
	if body.S3ForcePathStyle != nil {
		forcePath = *body.S3ForcePathStyle
	}

	if bucket == "" || ak == "" || sk == "" {
		writeErr(w, http.StatusBadRequest, "s3_bucket, s3_access_key_id, and s3_secret_access_key are required")
		return
	}

	allowPrivate := s.allowAdminPrivateEndpoints()
	if endpoint != "" {
		if _, err := netguard.ValidateEndpointURL(r.Context(), endpoint, s.isCloudMode(), allowPrivate); err != nil {
			s.recordAudit(r, "admin.storage_config.test", "system_settings", "storage_config", "failure", map[string]any{
				"s3_endpoint": endpoint,
				"reason":      err.Error(),
			})
			writeSettingsSaveError(w, err)
			return
		}
	}

	probeCtx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()
	s3Store, err := storage.NewSafeS3Store(probeCtx, storage.S3Config{
		Endpoint:        endpoint,
		Bucket:          bucket,
		Region:          region,
		AccessKeyID:     ak,
		SecretAccessKey: sk,
		ForcePathStyle:  forcePath,
	}, allowPrivate)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	if err := storage.ProbeS3Store(probeCtx, s3Store); err != nil {
		s.recordAudit(r, "admin.storage_config.test", "system_settings", "storage_config", "failure", map[string]any{
			"s3_bucket": bucket,
			"reason":    err.Error(),
		})
		writeErr(w, http.StatusBadGateway, err.Error())
		return
	}
	s.recordAudit(r, "admin.storage_config.test", "system_settings", "storage_config", "success", map[string]any{
		"s3_bucket": bucket,
	})
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

// ============================================================
// 5. Observability & IDLE Tuning (/api/v1/admin/infra/observability)
// ============================================================

func (s *Server) handleAdminGetObservabilityConfig(w http.ResponseWriter, r *http.Request) {
	if s.settingsSt == nil {
		writeJSON(w, http.StatusOK, map[string]any{"config": settings.ObservabilityConfig{
			LogLevel:                       "info",
			IDLEActiveWindowMinutes:        30,
			IDLEOfflinePollIntervalMinutes: 15,
			Source:                         "env",
		}})
		return
	}
	cfg, err := s.settingsSt.ResolveObservabilityConfig(r.Context(), s.observabilitySeed())
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	cfg.SentryDSN = ""
	cfg.MetricsToken = ""
	writeJSON(w, http.StatusOK, map[string]any{"config": cfg})
}

func (s *Server) handleAdminSaveObservabilityConfig(w http.ResponseWriter, r *http.Request) {
	if s.settingsSt == nil {
		writeAPIError(w, http.StatusServiceUnavailable, "SERVICE_UNAVAILABLE", "settings store unavailable", nil)
		return
	}
	var body struct {
		LogLevel                       string `json:"log_level"`
		SentryDSN                      string `json:"sentry_dsn"`
		ClearSentryDSN                 bool   `json:"clear_sentry_dsn"`
		MetricsToken                   string `json:"metrics_token"`
		RotateMetricsToken             bool   `json:"rotate_metrics_token"`
		ClearMetricsToken              bool   `json:"clear_metrics_token"`
		IDLEActiveWindowMinutes        int    `json:"idle_active_window_minutes"`
		IDLEOfflinePollIntervalMinutes int    `json:"idle_offline_poll_interval_minutes"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeDecodeErr(w, err)
		return
	}
	upd := settings.ObservabilityConfig{
		LogLevel:                       body.LogLevel,
		SentryDSN:                      body.SentryDSN,
		MetricsToken:                   body.MetricsToken,
		IDLEActiveWindowMinutes:        body.IDLEActiveWindowMinutes,
		IDLEOfflinePollIntervalMinutes: body.IDLEOfflinePollIntervalMinutes,
	}
	genTok, err := s.settingsSt.SaveObservabilityConfig(
		r.Context(),
		upd,
		body.RotateMetricsToken,
		body.ClearMetricsToken,
		body.ClearSentryDSN,
		s.allowAdminPrivateEndpoints(),
	)
	if err != nil {
		s.recordAudit(r, "admin.observability.update", "system_settings", "observability_config", "failure", map[string]any{"reason": err.Error()})
		writeSettingsSaveError(w, err)
		return
	}

	saved, err := s.settingsSt.ResolveObservabilityConfig(r.Context(), s.observabilitySeed())
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	if s.opsSvc != nil {
		s.opsSvc.SetMetricsToken(saved.MetricsToken)
	}
	saved.SentryDSN = ""
	saved.MetricsToken = ""

	s.recordAudit(r, "admin.observability.update", "system_settings", "observability_config", "success", map[string]any{
		"log_level":                       saved.LogLevel,
		"sentry_configured":               saved.SentryConfigured,
		"metrics_token_set":               saved.MetricsTokenSet,
		"metrics_token_rotated":           genTok != "",
		"idle_active_window_minutes":      saved.IDLEActiveWindowMinutes,
		"idle_offline_poll_interval_mins": saved.IDLEOfflinePollIntervalMinutes,
	})

	resp := map[string]any{"config": saved}
	if genTok != "" {
		resp["generated_metrics_token"] = genTok
	}
	writeJSON(w, http.StatusOK, resp)
}
