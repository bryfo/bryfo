package ai

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/url"
	"strings"
	"sync"
	"time"

	"bryfo/internal/billing"
	"bryfo/internal/dbx"
	"bryfo/internal/netguard"
	"bryfo/internal/settings"

	"github.com/google/uuid"
)

// localModeServices tracks *Service instances configured for desktop/local mode without modifying
// the core Service struct layout in embeddings.go. Default (absent) is false.
var localModeServices sync.Map

// SetLocalMode enables or disables local desktop mode semantics on this AI service.
// Private BYOK endpoints (e.g. local Ollama/vLLM at 127.0.0.1:11434) are permitted ONLY when
// both SetLocalMode(true) and SetAllowPrivateEndpoints(true) are active; cloud and self_hosted
// modes unconditionally enforce ForcePublicOnly for user BYOK endpoints.
func (s *Service) SetLocalMode(local bool) {
	if s == nil {
		return
	}
	if local {
		localModeServices.Store(s, true)
	} else {
		localModeServices.Delete(s)
	}
}

// IsLocalMode reports whether this AI service is running in local desktop mode.
func (s *Service) IsLocalMode() bool {
	if s == nil {
		return false
	}
	v, ok := localModeServices.Load(s)
	return ok && v.(bool)
}

func (s *Service) allowPrivateBYOK() bool {
	return s != nil && s.IsLocalMode() && s.allowPrivateEndpoints
}

func validateBYOKURLContext(ctx context.Context, rawURL string, allowPrivate bool) error {
	if !allowPrivate {
		return billing.ValidatePublicURLContext(ctx, rawURL)
	}
	trimmed := strings.TrimSpace(rawURL)
	if trimmed == "" {
		return fmt.Errorf("%w: empty URL", billing.ErrBYOKSSRFBlocked)
	}
	u, err := url.Parse(trimmed)
	if err != nil {
		return fmt.Errorf("%w: %v", billing.ErrBYOKSSRFBlocked, err)
	}
	if u.User != nil {
		return fmt.Errorf("%w: URL userinfo is not allowed", billing.ErrBYOKSSRFBlocked)
	}
	if _, err := netguard.ValidateEndpointURL(ctx, trimmed, false, true); err != nil {
		if errors.Is(err, netguard.ErrBlockedAddress) || errors.Is(err, netguard.ErrInvalidTarget) {
			return fmt.Errorf("%w: %v", billing.ErrBYOKSSRFBlocked, err)
		}
		var dnsErr *net.DNSError
		if !errors.As(err, &dnsErr) {
			return fmt.Errorf("%w: %v", billing.ErrBYOKSSRFBlocked, err)
		}
	}
	return nil
}

// GetPersonalAIConfig loads a user's personal AI/BYOK configuration directly from dbx.DB
// (PostgreSQL or SQLite) without requiring billing.Service.
func (s *Service) GetPersonalAIConfig(ctx context.Context, userID uuid.UUID, includeSecret bool) (*billing.UserAIConfig, error) {
	cfg := &billing.UserAIConfig{
		UserID:    userID,
		Mode:      "site",
		AllowBYOK: true,
	}
	if s == nil || s.db == nil || userID == uuid.Nil {
		return cfg, nil
	}

	var keyVer int
	var keyEnc []byte
	var autoPreDraft, digestEnabled bool
	err := s.db.QueryRow(ctx, `
		SELECT mode, site_chat_model, byok_base_url, byok_api_key_version, byok_api_key_enc,
		       byok_chat_model, byok_classify_model, byok_user_agent,
		       writing_style_enabled, writing_style_profile, writing_style_updated_at,
		       COALESCE(auto_predraft_enabled, FALSE), COALESCE(digest_enabled, FALSE),
		       updated_at
		FROM user_ai_configs
		WHERE user_id = $1
	`, userID).Scan(
		&cfg.Mode, &cfg.SiteChatModel, &cfg.BYOKBaseURL, &keyVer, &keyEnc,
		&cfg.BYOKChatModel, &cfg.BYOKClassifyModel, &cfg.BYOKUserAgent,
		&cfg.WritingStyleEnabled, &cfg.WritingStyleProfile, &cfg.WritingStyleUpdatedAt,
		&autoPreDraft, &digestEnabled,
		&cfg.UpdatedAt,
	)
	if dbx.IsNoRows(err) {
		return cfg, nil
	}
	if err != nil {
		return nil, fmt.Errorf("ai.GetPersonalAIConfig: %w", err)
	}
	cfg.AutoPreDraftEnabled = autoPreDraft
	cfg.DigestEnabled = digestEnabled
	cfg.BYOKHasAPIKey = len(keyEnc) > 0
	if includeSecret && len(keyEnc) > 0 && s.keyring != nil {
		plain, derr := s.keyring.Decrypt(keyVer, keyEnc)
		if derr != nil {
			return nil, fmt.Errorf("ai.GetPersonalAIConfig: decrypt api key: %w", derr)
		}
		cfg.BYOKAPIKeyPlain = string(plain)
	}
	return cfg, nil
}

// SavePersonalAIConfig persists a user's personal AI/BYOK configuration directly to dbx.DB
// (PostgreSQL or SQLite). It enforces API_KEY_REQUIRED_ON_ORIGIN_CHANGE when changing
// byok_base_url origin without supplying a new API key, and applies netguard SSRF validation
// (allowing private endpoints ONLY when both localMode and allowPrivateEndpoints are enabled).
func (s *Service) SavePersonalAIConfig(ctx context.Context, userID uuid.UUID, upd billing.UserAIConfigUpdate) (*billing.UserAIConfig, error) {
	if s == nil || s.db == nil {
		return nil, fmt.Errorf("ai.SavePersonalAIConfig: database unavailable")
	}
	if userID == uuid.Nil {
		return nil, fmt.Errorf("ai.SavePersonalAIConfig: invalid user_id")
	}

	// Read existing row up front for portable nil-field preservation and origin-change enforcement.
	var (
		oldMode           string
		oldSiteChatModel  string
		oldBaseURL        string
		oldKeyVer         int
		oldKeyEnc         []byte
		oldChatModel      string
		oldClassifyModel  string
		oldUserAgent      string
		oldStyleEnabled   bool
		oldStyleProfile   string
		oldStyleUpdatedAt *time.Time
		oldAutoPreDraft   bool
		oldDigestEnabled  bool
		hasExistingRow    bool
	)
	err := s.db.QueryRow(ctx, `
		SELECT mode, site_chat_model, byok_base_url, byok_api_key_version, byok_api_key_enc,
		       byok_chat_model, byok_classify_model, byok_user_agent,
		       writing_style_enabled, writing_style_profile, writing_style_updated_at,
		       COALESCE(auto_predraft_enabled, FALSE), COALESCE(digest_enabled, FALSE)
		FROM user_ai_configs
		WHERE user_id = $1
	`, userID).Scan(
		&oldMode, &oldSiteChatModel, &oldBaseURL, &oldKeyVer, &oldKeyEnc,
		&oldChatModel, &oldClassifyModel, &oldUserAgent,
		&oldStyleEnabled, &oldStyleProfile, &oldStyleUpdatedAt,
		&oldAutoPreDraft, &oldDigestEnabled,
	)
	if err == nil {
		hasExistingRow = true
	} else if !dbx.IsNoRows(err) {
		return nil, fmt.Errorf("ai.SavePersonalAIConfig: load existing: %w", err)
	}

	now := dbx.NowUTC()

	// Partial feature-preferences-only update preserves routing/BYOK fields identically to billing.SaveUserAIConfig.
	prefsOnly := strings.TrimSpace(upd.Mode) == "" &&
		strings.TrimSpace(upd.SiteChatModel) == "" &&
		strings.TrimSpace(upd.BYOKBaseURL) == "" &&
		strings.TrimSpace(upd.BYOKAPIKey) == "" &&
		strings.TrimSpace(upd.BYOKChatModel) == "" &&
		strings.TrimSpace(upd.BYOKClassifyModel) == "" &&
		strings.TrimSpace(upd.BYOKUserAgent) == "" &&
		(upd.WritingStyleEnabled != nil || upd.WritingStyleProfile != nil || upd.AutoPreDraftEnabled != nil || upd.DigestEnabled != nil)

	styleEnabled := oldStyleEnabled
	styleProfile := oldStyleProfile
	styleUpdatedAt := oldStyleUpdatedAt
	styleChanged := false
	if upd.WritingStyleEnabled != nil {
		if !hasExistingRow || *upd.WritingStyleEnabled != oldStyleEnabled {
			styleChanged = true
		}
		styleEnabled = *upd.WritingStyleEnabled
	}
	if upd.WritingStyleProfile != nil {
		clean := billing.SanitizeWritingStyleProfile(*upd.WritingStyleProfile)
		if !hasExistingRow || clean != oldStyleProfile {
			styleChanged = true
		}
		styleProfile = clean
	}
	if styleChanged {
		t := now
		styleUpdatedAt = &t
	}
	autoPreDraft := oldAutoPreDraft
	if upd.AutoPreDraftEnabled != nil {
		autoPreDraft = *upd.AutoPreDraftEnabled
	}
	digestEnabled := oldDigestEnabled
	if upd.DigestEnabled != nil {
		digestEnabled = *upd.DigestEnabled
	}

	if prefsOnly {
		mode := oldMode
		if mode == "" {
			mode = "site"
		}
		_, err = s.db.Exec(ctx, `
			INSERT INTO user_ai_configs (
				user_id, mode, site_chat_model, byok_base_url, byok_api_key_version, byok_api_key_enc,
				byok_chat_model, byok_classify_model, byok_user_agent,
				writing_style_enabled, writing_style_profile, writing_style_updated_at,
				auto_predraft_enabled, digest_enabled, updated_at
			) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15)
			ON CONFLICT (user_id) DO UPDATE SET
				writing_style_enabled = EXCLUDED.writing_style_enabled,
				writing_style_profile = EXCLUDED.writing_style_profile,
				writing_style_updated_at = EXCLUDED.writing_style_updated_at,
				auto_predraft_enabled = EXCLUDED.auto_predraft_enabled,
				digest_enabled = EXCLUDED.digest_enabled,
				updated_at = EXCLUDED.updated_at
		`, userID, mode, oldSiteChatModel, oldBaseURL, oldKeyVer, oldKeyEnc,
			oldChatModel, oldClassifyModel, oldUserAgent,
			styleEnabled, styleProfile, styleUpdatedAt,
			autoPreDraft, digestEnabled, now)
		if err != nil {
			return nil, fmt.Errorf("ai.SavePersonalAIConfig(prefs): %w", err)
		}
		return s.GetPersonalAIConfig(ctx, userID, false)
	}

	mode := strings.ToLower(strings.TrimSpace(upd.Mode))
	if mode == "" {
		mode = "site"
	}
	if mode != "site" && mode != "byok" {
		return nil, fmt.Errorf("invalid mode %q (expected site|byok)", mode)
	}

	baseURL := strings.TrimRight(strings.TrimSpace(upd.BYOKBaseURL), "/")
	if baseURL != "" {
		if err := validateBYOKURLContext(ctx, baseURL, s.allowPrivateBYOK()); err != nil {
			return nil, err
		}
	} else if mode == "byok" {
		return nil, fmt.Errorf("%w: byok_base_url is required in byok mode", billing.ErrBYOKSSRFBlocked)
	}

	keyVer := oldKeyVer
	keyEnc := oldKeyEnc
	trimmedKey := strings.TrimSpace(upd.BYOKAPIKey)
	if trimmedKey != "" {
		if s.keyring == nil {
			return nil, fmt.Errorf("ai.SavePersonalAIConfig: keyring unavailable")
		}
		v, ct, eerr := s.keyring.Encrypt([]byte(trimmedKey))
		if eerr != nil {
			return nil, fmt.Errorf("ai.SavePersonalAIConfig: encrypt api key: %w", eerr)
		}
		keyVer = v
		keyEnc = ct
	} else {
		if baseURL == "" {
			keyVer = 0
			keyEnc = nil
		} else if len(keyEnc) > 0 {
			if strings.TrimSpace(oldBaseURL) == "" || !billing.SameEndpointOrigin(oldBaseURL, baseURL) {
				return nil, fmt.Errorf("%w: byok_base_url origin changed; please re-enter byok_api_key for the new endpoint", settings.ErrAPIKeyRequiredOnOriginChange)
			}
		} else if mode == "byok" {
			return nil, fmt.Errorf("byok_api_key is required in byok mode")
		}
	}

	_, err = s.db.Exec(ctx, `
		INSERT INTO user_ai_configs (
			user_id, mode, site_chat_model, byok_base_url, byok_api_key_version, byok_api_key_enc,
			byok_chat_model, byok_classify_model, byok_user_agent,
			writing_style_enabled, writing_style_profile, writing_style_updated_at,
			auto_predraft_enabled, digest_enabled, updated_at
		) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15)
		ON CONFLICT (user_id) DO UPDATE SET
			mode = EXCLUDED.mode,
			site_chat_model = EXCLUDED.site_chat_model,
			byok_base_url = EXCLUDED.byok_base_url,
			byok_api_key_version = EXCLUDED.byok_api_key_version,
			byok_api_key_enc = EXCLUDED.byok_api_key_enc,
			byok_chat_model = EXCLUDED.byok_chat_model,
			byok_classify_model = EXCLUDED.byok_classify_model,
			byok_user_agent = EXCLUDED.byok_user_agent,
			writing_style_enabled = EXCLUDED.writing_style_enabled,
			writing_style_profile = EXCLUDED.writing_style_profile,
			writing_style_updated_at = EXCLUDED.writing_style_updated_at,
			auto_predraft_enabled = EXCLUDED.auto_predraft_enabled,
			digest_enabled = EXCLUDED.digest_enabled,
			updated_at = EXCLUDED.updated_at
	`, userID, mode, strings.TrimSpace(upd.SiteChatModel), baseURL, keyVer, keyEnc,
		strings.TrimSpace(upd.BYOKChatModel), strings.TrimSpace(upd.BYOKClassifyModel), strings.TrimSpace(upd.BYOKUserAgent),
		styleEnabled, styleProfile, styleUpdatedAt,
		autoPreDraft, digestEnabled, now)
	if err != nil {
		return nil, fmt.Errorf("ai.SavePersonalAIConfig: %w", err)
	}
	return s.GetPersonalAIConfig(ctx, userID, false)
}

// ResolvePersonalBYOKProbeCredentials resolves and validates BYOK /models probe credentials
// directly from dbx.DB, preventing cross-origin leakage of saved API keys.
func (s *Service) ResolvePersonalBYOKProbeCredentials(ctx context.Context, userID uuid.UUID, rawBaseURL, rawKey string) (baseURL, apiKey, userAgent string, err error) {
	reqBase := strings.TrimRight(strings.TrimSpace(rawBaseURL), "/")
	reqKey := strings.TrimSpace(rawKey)
	var reqUA string

	if s != nil && s.db != nil && userID != uuid.Nil {
		cur, gerr := s.GetPersonalAIConfig(ctx, userID, true)
		if gerr != nil {
			return "", "", "", gerr
		}
		savedBase := strings.TrimRight(strings.TrimSpace(cur.BYOKBaseURL), "/")
		if reqBase == "" {
			reqBase = savedBase
		}
		reqUA = strings.TrimSpace(cur.BYOKUserAgent)
		if reqKey == "" {
			if reqBase != "" && cur.BYOKHasAPIKey && (savedBase == "" || !billing.SameEndpointOrigin(reqBase, savedBase)) {
				return "", "", "", fmt.Errorf("%w: base_url origin differs from saved BYOK endpoint; please enter the API key for the new endpoint", settings.ErrAPIKeyRequiredOnOriginChange)
			}
			reqKey = strings.TrimSpace(cur.BYOKAPIKeyPlain)
		}
	}

	if err := validateBYOKURLContext(ctx, reqBase, s.allowPrivateBYOK()); err != nil {
		return "", "", "", err
	}
	if reqKey == "" {
		return "", "", "", fmt.Errorf("API Key is required to probe models")
	}
	return reqBase, reqKey, reqUA, nil
}
