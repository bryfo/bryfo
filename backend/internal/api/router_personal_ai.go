package api

import (
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"bryfo/internal/ai"
	"bryfo/internal/auth"
	"bryfo/internal/billing"
	"bryfo/internal/dbx"
	"bryfo/internal/mail"
	"bryfo/internal/privacy"
	"bryfo/internal/settings"
	"bryfo/internal/storage"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/redis/go-redis/v9"
)

// RouterOption allows injecting optional service dependencies into NewRouter.
type RouterOption func(*Server)

// WithDedupStore injects the deduplicating object store stats source (used by /admin/infra).
func WithDedupStore(d *storage.DedupStore) RouterOption {
	return func(s *Server) {
		s.dedupStore = d
	}
}

// WithBlobStore injects the blob storage backend (used for account deletion / GC references).
func WithBlobStore(b storage.Store) RouterOption {
	return func(s *Server) {
		s.blobs = b
	}
}

// WithReadinessDependencies injects Postgres, Valkey, and shutdown status callbacks for /readyz.
func WithReadinessDependencies(pool *pgxpool.Pool, rdb *redis.Client, isShuttingDown func() bool) RouterOption {
	return func(s *Server) {
		s.dbPool = pool
		s.rdb = rdb
		s.isShuttingDown = isShuttingDown
	}
}

// WithDBReadiness injects the dual-DB handle (zero-Redis SQLite local mode) and shutdown callback for /readyz.
func WithDBReadiness(database dbx.DB, isShuttingDown func() bool) RouterOption {
	return func(s *Server) {
		s.dbxDB = database
		s.isShuttingDown = isShuttingDown
	}
}

func (s *Server) activityTrackingMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if sess := auth.SessionFromContext(r.Context()); sess != nil {
			setRequestActorSession(r.Context(), sess)
			if s.authSvc != nil {
				s.authSvc.TouchUserActivity(r.Context(), sess.UserID)
			}
		}
		next.ServeHTTP(w, r)
	})
}

func (s *Server) deploymentMode() string {
	if s != nil && s.authSvc != nil {
		if cfg := s.authSvc.Config(); cfg != nil && strings.TrimSpace(cfg.DeploymentMode) != "" {
			return strings.ToLower(strings.TrimSpace(cfg.DeploymentMode))
		}
	}
	return "self_hosted"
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

type SitePolicy struct {
	OpenRegistration            bool   `json:"open_registration"`
	RequireEmailVerify          bool   `json:"require_email_verify"`
	EmergencyReadOnly           bool   `json:"emergency_read_only"`
	OutboundSMTPPaused          bool   `json:"outbound_smtp_paused"`
	MCPDisabled                 bool   `json:"mcp_disabled"`
	AIDisabled                  bool   `json:"ai_disabled"`
	InviteAndOIDCRegisterPaused bool   `json:"invite_and_oidc_register_paused"`
	MaintenanceBanner           string `json:"maintenance_banner"`
	DeploymentMode              string `json:"deployment_mode"`
	BillingEnabled              bool   `json:"billing_enabled"`
	TurnstileConfigured         bool   `json:"turnstile_configured"`
	SystemSMTPConfigured        bool   `json:"system_smtp_configured"`
	SentryConfigured            bool   `json:"sentry_configured"`
	OIDCEnabled                 bool   `json:"oidc_enabled"`
	OIDCAutoRegister            bool   `json:"oidc_auto_register"`
	IDLEActiveWindowMinutes     int    `json:"idle_active_window_minutes"`
}

type storedSitePolicyConfig struct {
	BillingEnabled              *bool   `json:"billing_enabled"`
	OpenRegistration            *bool   `json:"open_registration"`
	RequireEmailVerify          *bool   `json:"require_email_verify"`
	EmergencyReadOnly           *bool   `json:"emergency_read_only"`
	OutboundSMTPPaused          *bool   `json:"outbound_smtp_paused"`
	MCPDisabled                 *bool   `json:"mcp_disabled"`
	AIDisabled                  *bool   `json:"ai_disabled"`
	InviteAndOIDCRegisterPaused *bool   `json:"invite_and_oidc_register_paused"`
	MaintenanceBanner           *string `json:"maintenance_banner"`
}

const (
	sitePolicySettingsKey    = "site_policy_config"
	maxMaintenanceBannerRune = 500
)

func sanitizeMaintenanceBanner(raw string) string {
	s := strings.TrimSpace(raw)
	if utf8.RuneCountInString(s) > maxMaintenanceBannerRune {
		s = string([]rune(s)[:maxMaintenanceBannerRune])
	}
	return s
}

func (s *Server) hasSystemSMTPConfigured(r *http.Request) bool {
	if s == nil {
		return false
	}
	if s.authSvc != nil {
		return s.authSvc.HasSystemSMTP(r.Context())
	}
	if s.settingsSt != nil {
		return s.settingsSt.HasSystemSMTP(r.Context())
	}
	return false
}

func (s *Server) loadSitePolicy(r *http.Request) SitePolicy {
	pol := SitePolicy{
		DeploymentMode:          "self_hosted",
		IDLEActiveWindowMinutes: 30,
	}
	if s == nil {
		return pol
	}
	hasSMTP := s.hasSystemSMTPConfigured(r)
	pol.SystemSMTPConfigured = hasSMTP
	if s.authSvc != nil {
		if cfg := s.authSvc.Config(); cfg != nil {
			pol.DeploymentMode = cfg.DeploymentMode
			pol.BillingEnabled = cfg.IsBillingEnabled()
			pol.OpenRegistration = cfg.IsCloud()
			pol.RequireEmailVerify = cfg.IsCloud() && hasSMTP
			pol.TurnstileConfigured = cfg.TurnstileSiteKey != "" && cfg.TurnstileSecretKey != ""
			pol.SentryConfigured = cfg.SentryDSN != ""
			pol.OIDCEnabled = cfg.OIDCEnabled
			pol.OIDCAutoRegister = cfg.OIDCAutoRegister
			pol.IDLEActiveWindowMinutes = cfg.IDLEActiveWindowMinutes
		}
	}
	if s.settingsSt != nil {
		var seedSite, seedSec string
		if s.authSvc != nil && s.authSvc.Config() != nil {
			seedSite = s.authSvc.Config().TurnstileSiteKey
			seedSec = s.authSvc.Config().TurnstileSecretKey
		}
		if oidcCfg, err := s.settingsSt.ResolveOIDCConfig(r.Context(), s.oidcSeed()); err == nil {
			pol.OIDCEnabled = oidcCfg.Enabled && oidcCfg.IssuerURL != "" && oidcCfg.ClientID != "" && oidcCfg.SecretSet
			pol.OIDCAutoRegister = oidcCfg.AutoRegister
		}
		if tsCfg, err := s.settingsSt.ResolveTurnstileConfig(r.Context(), seedSite, seedSec); err == nil {
			pol.TurnstileConfigured = tsCfg.SiteKey != "" && tsCfg.SecretSet
		}
		if obsCfg, err := s.settingsSt.ResolveObservabilityConfig(r.Context(), s.observabilitySeed()); err == nil {
			pol.SentryConfigured = obsCfg.SentryConfigured
			pol.IDLEActiveWindowMinutes = obsCfg.IDLEActiveWindowMinutes
		}
		raw, ok, err := s.settingsSt.Get(r.Context(), sitePolicySettingsKey)
		if err != nil {
			// Fail closed when database read fails and no last-known-good snapshot exists in settings cache.
			pol.BillingEnabled = true
			pol.EmergencyReadOnly = true
			pol.OutboundSMTPPaused = true
			pol.MCPDisabled = true
			pol.AIDisabled = true
			pol.InviteAndOIDCRegisterPaused = true
		} else if ok && raw != "" {
			var stored storedSitePolicyConfig
			if json.Unmarshal([]byte(raw), &stored) == nil {
				if stored.BillingEnabled != nil {
					pol.BillingEnabled = *stored.BillingEnabled
				}
				if stored.OpenRegistration != nil {
					pol.OpenRegistration = *stored.OpenRegistration
				}
				if stored.RequireEmailVerify != nil {
					pol.RequireEmailVerify = *stored.RequireEmailVerify
				}
				if stored.EmergencyReadOnly != nil {
					pol.EmergencyReadOnly = *stored.EmergencyReadOnly
				}
				if stored.OutboundSMTPPaused != nil {
					pol.OutboundSMTPPaused = *stored.OutboundSMTPPaused
				}
				if stored.MCPDisabled != nil {
					pol.MCPDisabled = *stored.MCPDisabled
				}
				if stored.AIDisabled != nil {
					pol.AIDisabled = *stored.AIDisabled
				}
				if stored.InviteAndOIDCRegisterPaused != nil {
					pol.InviteAndOIDCRegisterPaused = *stored.InviteAndOIDCRegisterPaused
				}
				if stored.MaintenanceBanner != nil {
					pol.MaintenanceBanner = sanitizeMaintenanceBanner(*stored.MaintenanceBanner)
				}
			}
		}
	}
	return pol
}

// ============================================================
// Step-Up Auth & User Session Management
// ============================================================

func (s *Server) requireStepUp(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sess := auth.SessionFromContext(r.Context())
		if sess == nil || s.authSvc == nil {
			writeAPIError(w, http.StatusUnauthorized, "UNAUTHORIZED", "unauthorized", nil)
			return
		}
		tok := r.Header.Get(auth.StepUpHeaderName)
		if !s.authSvc.ValidateStepUpToken(r.Context(), sess.UserID, tok) {
			if strings.TrimSpace(tok) != "" {
				s.recordAudit(r, "auth.step_up.token_rejected", "user", sess.UserID.String(), "failure", map[string]any{
					"path":   r.URL.Path,
					"method": r.Method,
				})
			}
			writeAPIError(w, http.StatusForbidden, "STEP_UP_REQUIRED", "security re-verification required", nil)
			return
		}
		next.ServeHTTP(w, r.WithContext(auth.WithStepUpVerified(r.Context())))
	})
}

func (s *Server) handleStepUpVerify(w http.ResponseWriter, r *http.Request) {
	sess := auth.SessionFromContext(r.Context())
	var body struct {
		Password string `json:"password"`
		TOTPCode string `json:"totp_code"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeAPIError(w, http.StatusBadRequest, "BAD_REQUEST", "invalid json", nil)
		return
	}
	token, ttl, err := s.authSvc.VerifyStepUpWithIP(r.Context(), sess.UserID, body.Password, body.TOTPCode, clientIPFromRequest(r))
	if err != nil {
		s.recordAudit(r, "auth.step_up", "user", sess.UserID.String(), "failure", map[string]any{"reason": err.Error()})
		switch {
		case errors.Is(err, auth.ErrRateLimited):
			writeAPIError(w, http.StatusTooManyRequests, "RATE_LIMITED", err.Error(), nil)
		case errors.Is(err, auth.ErrTOTPReplayed):
			writeAPIError(w, http.StatusUnauthorized, "TOTP_REPLAYED", err.Error(), nil)
		case errors.Is(err, auth.ErrTOTPRequired):
			writeAPIError(w, http.StatusUnauthorized, "TOTP_REQUIRED", err.Error(), nil)
		case errors.Is(err, auth.ErrStepUpReauthRequired):
			writeAPIError(w, http.StatusForbidden, "STEP_UP_REAUTH_REQUIRED", err.Error(), nil)
		default:
			writeAPIError(w, http.StatusUnauthorized, "INVALID_CREDENTIALS", "password or 2FA verification failed", nil)
		}
		return
	}
	s.recordAudit(r, "auth.step_up", "user", sess.UserID.String(), "success", nil)
	writeJSON(w, http.StatusOK, map[string]any{"token": token, "expires_in": ttl})
}

func (s *Server) handleListMySessions(w http.ResponseWriter, r *http.Request) {
	sess := auth.SessionFromContext(r.Context())
	sessions, err := s.authSvc.ListUserSessions(r.Context(), sess.UserID)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"sessions": sessions})
}

func (s *Server) handleRevokeMySession(w http.ResponseWriter, r *http.Request) {
	sess := auth.SessionFromContext(r.Context())
	hash := strings.ToLower(strings.TrimSpace(chi.URLParam(r, "hash")))
	if hash == "" {
		writeErr(w, http.StatusBadRequest, "session hash is required")
		return
	}
	if err := s.authSvc.RevokeUserSessionByHash(r.Context(), sess.UserID, hash); err != nil {
		s.recordAudit(r, "auth.session.revoke", "session", hash, "failure", map[string]any{"reason": err.Error()})
		if errors.Is(err, auth.ErrSessionNotFound) {
			writeErr(w, http.StatusNotFound, err.Error())
			return
		}
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.recordAudit(r, "auth.session.revoke", "session", hash, "success", nil)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

// ============================================================
// Personal AI BYOK, Writing Style, Rules, Digests & Privacy
// ============================================================

func (s *Server) handleGetMyAIConfig(w http.ResponseWriter, r *http.Request) {
	sess := auth.SessionFromContext(r.Context())
	if cfg, models, handled, err := s.getMyAIConfigBilling(r.Context(), sess.UserID); handled {
		if err != nil {
			writeErr(w, http.StatusInternalServerError, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"config":      cfg,
			"site_models": models,
		})
		return
	}
	if s.aiSvc != nil {
		cfg, err := s.aiSvc.GetPersonalAIConfig(r.Context(), sess.UserID, false)
		if err != nil {
			writeErr(w, http.StatusInternalServerError, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"config":      cfg,
			"site_models": []billing.AIModelPricing{},
		})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"config":      billing.UserAIConfig{UserID: sess.UserID, Mode: "site", AllowBYOK: true},
		"site_models": []billing.AIModelPricing{},
	})
}

func (s *Server) handleSaveMyAIConfig(w http.ResponseWriter, r *http.Request) {
	sess := auth.SessionFromContext(r.Context())
	var upd billing.UserAIConfigUpdate
	if err := decodeJSON(r, &upd); err != nil {
		writeAPIError(w, http.StatusBadRequest, "BAD_REQUEST", "invalid json", nil)
		return
	}
	cfg, handled, err := s.saveMyAIConfigBilling(r.Context(), sess.UserID, upd)
	if !handled {
		if s.aiSvc == nil {
			writeAPIError(w, http.StatusServiceUnavailable, "SERVICE_UNAVAILABLE", "AI service unavailable", nil)
			return
		}
		cfg, err = s.aiSvc.SavePersonalAIConfig(r.Context(), sess.UserID, upd)
	}
	if err != nil {
		if writeBillingDomainError(w, err) {
			return
		}
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	s.recordAudit(r, "ai.my_config.update", "user_ai_config", sess.UserID.String(), "success", map[string]any{
		"mode":                  cfg.Mode,
		"writing_style_enabled": cfg.WritingStyleEnabled,
		"auto_predraft_enabled": cfg.AutoPreDraftEnabled,
		"digest_enabled":        cfg.DigestEnabled,
	})
	writeJSON(w, http.StatusOK, map[string]any{"config": cfg})
}

func (s *Server) handleLearnMyWritingStyle(w http.ResponseWriter, r *http.Request) {
	if !enforceRateLimit(w, r, s.effectiveRedis(), "ai_style_learn", 10, 10*time.Minute) {
		return
	}
	if s.aiSvc == nil {
		writeAPIError(w, http.StatusServiceUnavailable, "SERVICE_UNAVAILABLE", "AI service unavailable", nil)
		return
	}
	sess := auth.SessionFromContext(r.Context())
	res, err := s.aiSvc.LearnWritingStyle(r.Context(), sess.UserID)
	if err != nil {
		if errors.Is(err, ai.ErrInsufficientSentSamples) {
			writeAPIError(w, http.StatusBadRequest, "INSUFFICIENT_SENT_SAMPLES", err.Error(), nil)
			return
		}
		if writeAIDomainError(w, err) {
			return
		}
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	s.recordAudit(r, "ai.writing_style.learn", "user_ai_config", sess.UserID.String(), "success", map[string]any{
		"sample_count": res.SampleCount,
	})
	writeJSON(w, http.StatusOK, map[string]any{
		"writing_style_profile": res.Profile,
		"sample_count":          res.SampleCount,
		"writing_style_enabled": true,
	})
}

func (s *Server) handleGenerateMailRule(w http.ResponseWriter, r *http.Request) {
	if !enforceRateLimit(w, r, s.effectiveRedis(), "ai_rule_gen", 30, time.Minute) {
		return
	}
	if s.aiSvc == nil {
		writeAPIError(w, http.StatusServiceUnavailable, "SERVICE_UNAVAILABLE", "AI service unavailable", nil)
		return
	}
	sess := auth.SessionFromContext(r.Context())
	var req struct {
		Prompt string `json:"prompt"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeAPIError(w, http.StatusBadRequest, "BAD_REQUEST", "invalid json", nil)
		return
	}
	prompt := strings.TrimSpace(req.Prompt)
	if prompt == "" {
		writeAPIError(w, http.StatusBadRequest, "VALIDATION_ERROR", "prompt is required", nil)
		return
	}

	var existingLabels []string
	if s.mailSvc != nil {
		if labels, lErr := s.mailSvc.ListLabels(r.Context(), sess.UserID); lErr == nil {
			existingLabels = make([]string, 0, len(labels))
			for _, l := range labels {
				if name := strings.TrimSpace(l.Name); name != "" {
					existingLabels = append(existingLabels, name)
				}
			}
		}
	}

	rule, err := s.aiSvc.GenerateMailRuleFromPrompt(r.Context(), sess.UserID, prompt, existingLabels)
	if err != nil {
		if errors.Is(err, ai.ErrInvalidGeneratedRule) {
			writeAPIError(w, http.StatusBadRequest, "VALIDATION_ERROR", err.Error(), nil)
			return
		}
		if writeAIDomainError(w, err) {
			return
		}
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"rule": rule})
}

func (s *Server) handleListAIDigests(w http.ResponseWriter, r *http.Request) {
	sess := auth.SessionFromContext(r.Context())
	if s.aiSvc == nil {
		writeJSON(w, http.StatusOK, map[string]any{
			"digests":        []ai.DigestRecord{},
			"digest_enabled": false,
		})
		return
	}
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	list, enabled, err := s.aiSvc.ListDigests(r.Context(), sess.UserID, limit)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"digests":        list,
		"digest_enabled": enabled,
	})
}

func (s *Server) handleGenerateAIDigest(w http.ResponseWriter, r *http.Request) {
	if !enforceRateLimit(w, r, s.effectiveRedis(), "ai_digest_gen", 10, 10*time.Minute) {
		return
	}
	if s.aiSvc == nil {
		writeAPIError(w, http.StatusServiceUnavailable, "SERVICE_UNAVAILABLE", "AI service unavailable", nil)
		return
	}
	sess := auth.SessionFromContext(r.Context())
	rec, err := s.aiSvc.GenerateDigest(r.Context(), sess.UserID, "manual")
	if err != nil {
		if writeAIDomainError(w, err) {
			return
		}
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"digest": rec})
}

func (s *Server) handleArchiveDigestLowPriority(w http.ResponseWriter, r *http.Request) {
	if s.aiSvc == nil || s.mailSvc == nil {
		writeAPIError(w, http.StatusServiceUnavailable, "SERVICE_UNAVAILABLE", "service unavailable", nil)
		return
	}
	sess := auth.SessionFromContext(r.Context())
	digestID, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeAPIError(w, http.StatusBadRequest, "VALIDATION_ERROR", "invalid digest id", nil)
		return
	}

	lowIDs, err := s.aiSvc.GetDigestLowPriorityThreadIDs(r.Context(), sess.UserID, digestID)
	if err != nil {
		if errors.Is(err, mail.ErrNotFound) {
			writeAPIError(w, http.StatusNotFound, "NOT_FOUND", "digest not found", nil)
			return
		}
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	if len(lowIDs) == 0 {
		writeJSON(w, http.StatusOK, map[string]any{
			"ok":               true,
			"archived_threads": 0,
		})
		return
	}

	inboxIDs, err := s.aiSvc.FilterInboxThreadIDs(r.Context(), sess.UserID, lowIDs)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	if len(inboxIDs) == 0 {
		writeJSON(w, http.StatusOK, map[string]any{
			"ok":               true,
			"archived_threads": 0,
		})
		return
	}

	if err := s.mailSvc.BatchUpdateThreads(r.Context(), sess.UserID, inboxIDs, "mark_read"); err != nil {
		if writeMailSendDomainError(w, err) {
			return
		}
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	if err := s.mailSvc.BatchUpdateThreads(r.Context(), sess.UserID, inboxIDs, "archive"); err != nil {
		if writeMailSendDomainError(w, err) {
			return
		}
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"ok":               true,
		"archived_threads": len(inboxIDs),
	})
}

func (s *Server) handleProbeMyBYOKModels(w http.ResponseWriter, r *http.Request) {
	sess := auth.SessionFromContext(r.Context())
	var req struct {
		BaseURL   string `json:"base_url"`
		APIKey    string `json:"api_key"`
		UserAgent string `json:"user_agent"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeAPIError(w, http.StatusBadRequest, "BAD_REQUEST", "invalid json", nil)
		return
	}
	res, err := s.aiSvc.ProbeBYOKModels(r.Context(), sess.UserID, req.BaseURL, req.APIKey, req.UserAgent)
	if err != nil {
		if writeAIDomainError(w, err) {
			return
		}
		writeErr(w, http.StatusBadGateway, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleBillingSummary(w http.ResponseWriter, r *http.Request) {
	sess := auth.SessionFromContext(r.Context())
	if resp, handled, err := s.billingSummaryBilling(r.Context(), sess.UserID); handled {
		if err != nil {
			writeErr(w, http.StatusInternalServerError, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, resp)
		return
	}
	mode := s.deploymentMode()
	resp := map[string]any{
		"deployment_mode":   mode,
		"billing_enabled":   false,
		"payment_providers": []any{},
	}
	if mode == "local" {
		var connectedAccounts int
		if s.mailSvc != nil {
			if accs, err := s.mailSvc.ListAccounts(r.Context(), sess.UserID); err == nil {
				connectedAccounts = len(accs)
			}
		} else if s.dbxDB != nil {
			_ = s.dbxDB.QueryRow(r.Context(), `SELECT COUNT(*) FROM mail_accounts WHERE user_id = $1`, sess.UserID).Scan(&connectedAccounts)
		}
		var storageUsedBytes int64
		if s.dbxDB != nil {
			_ = s.dbxDB.QueryRow(r.Context(), `SELECT COALESCE(storage_used_bytes, 0) FROM users WHERE id = $1`, sess.UserID).Scan(&storageUsedBytes)
		}
		resp["entitlements"] = &billing.UserEntitlements{
			DeploymentMode:         mode,
			BillingEnabled:         false,
			ConnectedAccountsCount: connectedAccounts,
			StorageUsedBytes:       storageUsedBytes,
			Buckets:                []billing.CreditBucket{},
		}
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) handleGetMyPrivacyConfig(w http.ResponseWriter, r *http.Request) {
	sess := auth.SessionFromContext(r.Context())
	overlay, err := s.aiSvc.GetUserPrivacyOverlay(r.Context(), sess.UserID)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	billingEnabled, allowPersonalPrivacy, _ := s.privacyBillingAllowed(r.Context(), sess.UserID)
	writeJSON(w, http.StatusOK, map[string]any{
		"config":                 overlay,
		"allow_personal_privacy": allowPersonalPrivacy,
		"billing_enabled":        billingEnabled,
	})
}

func (s *Server) handleSaveMyPrivacyConfig(w http.ResponseWriter, r *http.Request) {
	sess := auth.SessionFromContext(r.Context())
	if _, _, err := s.privacyBillingAllowed(r.Context(), sess.UserID); err != nil {
		if !writeBillingDomainError(w, err) {
			writeErr(w, http.StatusInternalServerError, err.Error())
		}
		return
	}
	var body privacy.UserPrivacyOverlay
	if err := decodeJSON(r, &body); err != nil {
		writeAPIError(w, http.StatusBadRequest, "BAD_REQUEST", "invalid json", nil)
		return
	}
	saved, err := s.aiSvc.SaveUserPrivacyOverlay(r.Context(), sess.UserID, body)
	if err != nil {
		writeAPIError(w, http.StatusBadRequest, "BAD_REQUEST", err.Error(), nil)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"config": saved})
}

func (s *Server) handleTestMyPrivacyFilter(w http.ResponseWriter, r *http.Request) {
	sess := auth.SessionFromContext(r.Context())
	if _, _, err := s.privacyBillingAllowed(r.Context(), sess.UserID); err != nil {
		if !writeBillingDomainError(w, err) {
			writeErr(w, http.StatusInternalServerError, err.Error())
		}
		return
	}
	var body struct {
		Text         string                      `json:"text"`
		Overlay      *privacy.UserPrivacyOverlay `json:"overlay"`
		HighRiskOnly bool                        `json:"high_risk_only"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeAPIError(w, http.StatusBadRequest, "BAD_REQUEST", "invalid json", nil)
		return
	}
	baseline, err := s.settingsSt.GetPrivacyConfig(r.Context())
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	overlay := body.Overlay
	if overlay == nil {
		overlay, _ = s.aiSvc.GetUserPrivacyOverlay(r.Context(), sess.UserID)
	}
	merged := privacy.MergeWithUserOverlay(baseline, overlay)
	res, err := privacy.TryIt(r.Context(), merged, body.Text, body.HighRiskOnly)
	if err != nil {
		writeAPIError(w, http.StatusBadRequest, "BAD_REQUEST", err.Error(), nil)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func parseAuditLogFilter(r *http.Request) (auth.AuditLogFilter, string) {
	q := r.URL.Query()
	limit, _ := strconv.Atoi(q.Get("limit"))
	offset, _ := strconv.Atoi(q.Get("offset"))

	action := strings.TrimSpace(q.Get("action"))
	if strings.EqualFold(action, "all") {
		action = ""
	}
	status := strings.TrimSpace(q.Get("status"))
	if strings.EqualFold(status, "all") {
		status = ""
	}
	ipAddr := strings.TrimSpace(q.Get("ip_address"))
	if ipAddr == "" {
		ipAddr = strings.TrimSpace(q.Get("ip"))
	}
	searchQ := strings.TrimSpace(q.Get("q"))
	if searchQ == "" {
		searchQ = strings.TrimSpace(q.Get("query"))
	}

	filter := auth.AuditLogFilter{
		Action:        action,
		Status:        status,
		IPAddress:     ipAddr,
		Query:         searchQ,
		SessionIDHash: strings.ToLower(strings.TrimSpace(q.Get("session_id_hash"))),
		Limit:         limit,
		Offset:        offset,
	}

	if rawActor := strings.TrimSpace(q.Get("actor_user_id")); rawActor != "" {
		uid, err := uuid.Parse(rawActor)
		if err != nil {
			return filter, "invalid actor_user_id"
		}
		filter.ActorUserID = &uid
	}
	if rawTokenID := strings.TrimSpace(q.Get("token_id")); rawTokenID != "" {
		tid, err := uuid.Parse(rawTokenID)
		if err != nil {
			return filter, "invalid token_id"
		}
		filter.TokenID = &tid
	}
	if rawFrom := strings.TrimSpace(q.Get("from")); rawFrom != "" {
		ts, ok := parseFlexibleAuditTime(rawFrom, false)
		if !ok {
			return filter, "invalid from timestamp"
		}
		filter.From = &ts
	}
	if rawTo := strings.TrimSpace(q.Get("to")); rawTo != "" {
		ts, ok := parseFlexibleAuditTime(rawTo, true)
		if !ok {
			return filter, "invalid to timestamp"
		}
		filter.To = &ts
	}
	return filter, ""
}

func parseFlexibleAuditTime(raw string, endOfDay bool) (time.Time, bool) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return time.Time{}, false
	}
	for _, layout := range []string{time.RFC3339Nano, time.RFC3339, "2006-01-02T15:04:05", "2006-01-02T15:04"} {
		if t, err := time.Parse(layout, raw); err == nil {
			return t.UTC(), true
		}
	}
	if d, err := time.Parse("2006-01-02", raw); err == nil {
		if endOfDay {
			return d.UTC().Add(24*time.Hour - time.Nanosecond), true
		}
		return d.UTC(), true
	}
	if unixVal, err := strconv.ParseInt(raw, 10, 64); err == nil && unixVal > 0 {
		if unixVal > 1_000_000_000_000 {
			return time.UnixMilli(unixVal).UTC(), true
		}
		return time.Unix(unixVal, 0).UTC(), true
	}
	return time.Time{}, false
}
