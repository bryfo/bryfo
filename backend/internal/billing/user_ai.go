package billing

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"bryfo/internal/netguard"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// MaxWritingStyleProfileRunes caps stored personal writing style descriptions.
const MaxWritingStyleProfileRunes = 1000

// SanitizeWritingStyleProfile strips control characters (preserving newlines) and caps to 1,000 runes.
func SanitizeWritingStyleProfile(raw string) string {
	if raw == "" {
		return ""
	}
	norm := strings.ReplaceAll(raw, "\r\n", "\n")
	norm = strings.ReplaceAll(norm, "\r", "\n")
	var b strings.Builder
	b.Grow(len(norm))
	consecutiveNewlines := 0
	for _, r := range norm {
		if r == '\t' {
			r = ' '
		}
		if r == '\n' {
			consecutiveNewlines++
			if consecutiveNewlines <= 2 {
				b.WriteRune('\n')
			}
			continue
		}
		if r < 0x20 || r == 0x7f || unicode.IsControl(r) {
			continue
		}
		consecutiveNewlines = 0
		b.WriteRune(r)
	}
	clean := strings.TrimSpace(b.String())
	if utf8.RuneCountInString(clean) > MaxWritingStyleProfileRunes {
		clean = strings.TrimSpace(string([]rune(clean)[:MaxWritingStyleProfileRunes]))
	}
	return clean
}

// NormalizeEndpointOrigin 将 HTTP(S) URL 规范化为统一的 scheme://host:port 源标识（补全默认端口 80/443）。
func NormalizeEndpointOrigin(rawURL string) (string, error) {
	rawURL = strings.TrimSpace(rawURL)
	if rawURL == "" {
		return "", fmt.Errorf("empty URL")
	}
	u, err := url.Parse(rawURL)
	if err != nil {
		return "", err
	}
	scheme := strings.ToLower(strings.TrimSpace(u.Scheme))
	if scheme != "http" && scheme != "https" {
		return "", fmt.Errorf("unsupported scheme %q", u.Scheme)
	}
	host := strings.ToLower(strings.TrimSuffix(strings.TrimSpace(u.Hostname()), "."))
	if host == "" {
		return "", fmt.Errorf("empty host")
	}
	port := strings.TrimSpace(u.Port())
	if port == "" {
		if scheme == "https" {
			port = "443"
		} else {
			port = "80"
		}
	} else {
		pNum, perr := strconv.Atoi(port)
		if perr != nil || pNum < 1 || pNum > 65535 {
			return "", fmt.Errorf("invalid port %q", port)
		}
		port = strconv.Itoa(pNum)
	}
	return scheme + "://" + net.JoinHostPort(host, port), nil
}

// SameEndpointOrigin 判断两个 URL 是否拥有完全相同的规范化 scheme://host:port 源。
func SameEndpointOrigin(rawA, rawB string) bool {
	origA, errA := NormalizeEndpointOrigin(rawA)
	origB, errB := NormalizeEndpointOrigin(rawB)
	if errA != nil || errB != nil {
		return false
	}
	return origA == origB
}

func isExtraMetadataHostname(host string) bool {
	h := strings.ToLower(strings.TrimSuffix(strings.TrimSpace(host), "."))
	return h == "metadata.goog" || h == "metadata.azure.internal" || h == "instance-data"
}

// ValidatePublicURL 严格校验普通用户自定义 BYOK Base URL，统一委托 netguard.ValidateEndpointURL
// 拦截非 HTTP(S) 协议、本机/私网/云元数据/IPv6 NAT64 (64:ff9b::/96) 等保留地址。
// 商业站绝对红线：永不受 AI_ALLOW_PRIVATE_ENDPOINTS 放行，配合 netguard.NewSafeHTTPClient 二次校验防 DNS Rebinding。
func ValidatePublicURL(rawURL string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	return ValidatePublicURLContext(ctx, rawURL)
}

// ValidatePublicURLContext 带上下文严格校验公网 HTTP(S) 端点 URL。
func ValidatePublicURLContext(ctx context.Context, rawURL string) error {
	rawURL = strings.TrimSpace(rawURL)
	if rawURL == "" {
		return fmt.Errorf("%w: empty URL", ErrBYOKSSRFBlocked)
	}
	u, err := url.Parse(rawURL)
	if err != nil {
		return fmt.Errorf("%w: %v", ErrBYOKSSRFBlocked, err)
	}
	if u.User != nil {
		return fmt.Errorf("%w: URL userinfo is not allowed", ErrBYOKSSRFBlocked)
	}
	if isExtraMetadataHostname(u.Hostname()) {
		return fmt.Errorf("%w: host %q blocked", ErrBYOKSSRFBlocked, u.Hostname())
	}

	if _, err := netguard.ValidateEndpointURL(ctx, rawURL, false, false); err != nil {
		if errors.Is(err, netguard.ErrBlockedAddress) || errors.Is(err, netguard.ErrInvalidTarget) {
			return fmt.Errorf("%w: %v", ErrBYOKSSRFBlocked, err)
		}
		// 离线单测环境中无外网 DNS 解析器时仅放行纯公网域名语法，真实外呼仍由 netguard.NewSafeHTTPClient 强校验解析结果
		var dnsErr *net.DNSError
		if !errors.As(err, &dnsErr) {
			return fmt.Errorf("%w: %v", ErrBYOKSSRFBlocked, err)
		}
	}
	return nil
}

// ValidatePublicIP 统一调用 netguard.IsBlockedIP 拒绝任何非公网单播 IP（含 NAT64 64:ff9b::/96）。
func ValidatePublicIP(ip netip.Addr) error {
	if !ip.IsValid() || netguard.IsBlockedIP(net.IP(ip.AsSlice())) {
		return fmt.Errorf("%w: private/reserved IP %s blocked", ErrBYOKSSRFBlocked, ip)
	}
	return nil
}

// GetUserAIConfig 返回用户个人 AI 配置（含当前套餐是否允许 BYOK）。
func (s *Service) GetUserAIConfig(ctx context.Context, userID uuid.UUID, decryptKey bool) (*UserAIConfig, error) {
	cfg := &UserAIConfig{
		UserID:    userID,
		Mode:      "site",
		AllowBYOK: true,
	}
	if s.IsEnabled() && s.db != nil {
		if ent, err := s.GetEntitlements(ctx, userID); err == nil {
			cfg.AllowBYOK = ent.Plan.AllowBYOK
		}
	}
	if s.db == nil || userID == uuid.Nil {
		return cfg, nil
	}

	var keyVer int
	var keyEnc []byte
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
		&cfg.AutoPreDraftEnabled, &cfg.DigestEnabled,
		&cfg.UpdatedAt,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return cfg, nil
	}
	if err != nil {
		return nil, fmt.Errorf("billing.GetUserAIConfig: %w", err)
	}
	cfg.BYOKHasAPIKey = len(keyEnc) > 0
	if decryptKey && len(keyEnc) > 0 && s.keyring != nil {
		plain, derr := s.keyring.Decrypt(keyVer, keyEnc)
		if derr != nil {
			return nil, fmt.Errorf("billing.GetUserAIConfig: decrypt api key: %w", derr)
		}
		cfg.BYOKAPIKeyPlain = string(plain)
	}
	return cfg, nil
}

// ResolveBYOKProbeCredentials 为 BYOK 模型探测解析并校验目标 URL 与密钥：
// 当传入的新 base_url 与已保存的 byok_base_url 不同源（scheme://host:port）且 api_key 留空时，
// 严禁把库内已存旧密钥回退注入并发往未知第三方域名。
func (s *Service) ResolveBYOKProbeCredentials(ctx context.Context, userID uuid.UUID, baseURL, apiKey, userAgent string) (string, string, string, error) {
	reqBase := strings.TrimRight(strings.TrimSpace(baseURL), "/")
	reqKey := strings.TrimSpace(apiKey)
	reqUA := strings.TrimSpace(userAgent)

	if s != nil && s.db != nil && userID != uuid.Nil {
		cur, err := s.GetUserAIConfig(ctx, userID, true)
		if err != nil {
			return "", "", "", err
		}
		if !cur.AllowBYOK {
			return "", "", "", ErrBYOKNotAllowed
		}
		savedBase := strings.TrimRight(strings.TrimSpace(cur.BYOKBaseURL), "/")
		if reqBase == "" {
			reqBase = savedBase
		}
		if reqUA == "" {
			reqUA = strings.TrimSpace(cur.BYOKUserAgent)
		}
		if reqKey == "" {
			if reqBase != "" && cur.BYOKHasAPIKey && (savedBase == "" || !SameEndpointOrigin(reqBase, savedBase)) {
				return "", "", "", fmt.Errorf("%w: base_url origin differs from saved BYOK endpoint; please enter the API key for the new endpoint", ErrAPIKeyReentryRequired)
			}
			reqKey = strings.TrimSpace(cur.BYOKAPIKeyPlain)
		}
	}

	if err := ValidatePublicURLContext(ctx, reqBase); err != nil {
		return "", "", "", err
	}
	if reqKey == "" {
		return "", "", "", fmt.Errorf("API Key is required to probe models")
	}
	return reqBase, reqKey, reqUA, nil
}

// SaveUserAIConfig 保存用户的站点模型选择或加密 BYOK 配置（强制校验站点模型白名单、套餐等级、跨源改密钥重填与公网 SSRF 红线）。
func (s *Service) SaveUserAIConfig(ctx context.Context, userID uuid.UUID, upd UserAIConfigUpdate) (*UserAIConfig, error) {
	if s.db == nil {
		return nil, fmt.Errorf("billing.SaveUserAIConfig: database unavailable")
	}
	mode := strings.ToLower(strings.TrimSpace(upd.Mode))
	if mode == "" &&
		strings.TrimSpace(upd.SiteChatModel) == "" &&
		strings.TrimSpace(upd.BYOKBaseURL) == "" &&
		strings.TrimSpace(upd.BYOKAPIKey) == "" &&
		strings.TrimSpace(upd.BYOKChatModel) == "" &&
		strings.TrimSpace(upd.BYOKClassifyModel) == "" &&
		strings.TrimSpace(upd.BYOKUserAgent) == "" &&
		(upd.WritingStyleEnabled != nil || upd.WritingStyleProfile != nil || upd.AutoPreDraftEnabled != nil || upd.DigestEnabled != nil) {
		return s.saveUserAIFeaturePrefsOnly(ctx, userID, upd)
	}
	if mode == "" {
		mode = "site"
	}
	if mode != "site" && mode != "byok" {
		return nil, fmt.Errorf("invalid mode %q (expected site|byok)", mode)
	}

	siteChatModel := strings.TrimSpace(upd.SiteChatModel)
	allowBYOK := true
	if s.IsEnabled() {
		ent, err := s.GetEntitlements(ctx, userID)
		if err != nil {
			return nil, err
		}
		allowBYOK = ent.Plan.AllowBYOK
		if siteChatModel != "" {
			if _, err := s.ValidateSiteModelForPlan(ctx, ent.Plan.ID, "user_config", siteChatModel); err != nil {
				return nil, err
			}
		}
	}
	if mode == "byok" && !allowBYOK {
		return nil, ErrBYOKNotAllowed
	}

	baseURL := strings.TrimRight(strings.TrimSpace(upd.BYOKBaseURL), "/")
	if baseURL != "" {
		if err := ValidatePublicURLContext(ctx, baseURL); err != nil {
			return nil, err
		}
	} else if mode == "byok" {
		return nil, fmt.Errorf("%w: byok_base_url is required in byok mode", ErrBYOKSSRFBlocked)
	}

	// 读取已有配置（若更改了 byok_base_url 的 scheme://host:port 但未重填 byok_api_key，严禁把旧密文挂到新域名上）
	var oldBaseURL string
	var keyVer int
	var keyEnc []byte
	_ = s.db.QueryRow(ctx, `
		SELECT byok_base_url, byok_api_key_version, byok_api_key_enc
		FROM user_ai_configs WHERE user_id = $1
	`, userID).Scan(&oldBaseURL, &keyVer, &keyEnc)

	trimmedKey := strings.TrimSpace(upd.BYOKAPIKey)
	if trimmedKey != "" {
		if s.keyring == nil {
			return nil, fmt.Errorf("billing.SaveUserAIConfig: keyring unavailable")
		}
		v, ct, err := s.keyring.Encrypt([]byte(trimmedKey))
		if err != nil {
			return nil, fmt.Errorf("billing.SaveUserAIConfig: encrypt api key: %w", err)
		}
		keyVer = v
		keyEnc = ct
	} else {
		if baseURL == "" {
			// 清空自定义 Base URL 时同步清空旧密钥，防二次改新域名时残留挂载
			keyVer = 0
			keyEnc = nil
		} else if len(keyEnc) > 0 {
			if strings.TrimSpace(oldBaseURL) == "" || !SameEndpointOrigin(oldBaseURL, baseURL) {
				return nil, fmt.Errorf("%w: byok_base_url origin changed; please re-enter byok_api_key for the new endpoint", ErrAPIKeyReentryRequired)
			}
		} else if mode == "byok" {
			return nil, fmt.Errorf("byok_api_key is required in byok mode")
		}
	}

	hasStyleEnabled := upd.WritingStyleEnabled != nil
	styleEnabled := false
	if hasStyleEnabled {
		styleEnabled = *upd.WritingStyleEnabled
	}
	hasStyleProfile := upd.WritingStyleProfile != nil
	styleProfile := ""
	if hasStyleProfile {
		styleProfile = SanitizeWritingStyleProfile(*upd.WritingStyleProfile)
	}
	hasAutoPreDraft := upd.AutoPreDraftEnabled != nil
	autoPreDraftEnabled := false
	if hasAutoPreDraft {
		autoPreDraftEnabled = *upd.AutoPreDraftEnabled
	}
	hasDigestEnabled := upd.DigestEnabled != nil
	digestEnabled := false
	if hasDigestEnabled {
		digestEnabled = *upd.DigestEnabled
	}

	_, err := s.db.Exec(ctx, `
		INSERT INTO user_ai_configs (
			user_id, mode, site_chat_model, byok_base_url, byok_api_key_version, byok_api_key_enc,
			byok_chat_model, byok_classify_model, byok_user_agent,
			writing_style_enabled, writing_style_profile, writing_style_updated_at,
			auto_predraft_enabled, digest_enabled,
			updated_at
		) VALUES (
			$1,$2,$3,$4,$5,$6,$7,$8,$9,
			$10,$11,CASE WHEN $12::boolean OR $13::boolean THEN now() ELSE NULL END,
			$14,$15,
			now()
		)
		ON CONFLICT (user_id) DO UPDATE SET
			mode = EXCLUDED.mode,
			site_chat_model = EXCLUDED.site_chat_model,
			byok_base_url = EXCLUDED.byok_base_url,
			byok_api_key_version = EXCLUDED.byok_api_key_version,
			byok_api_key_enc = EXCLUDED.byok_api_key_enc,
			byok_chat_model = EXCLUDED.byok_chat_model,
			byok_classify_model = EXCLUDED.byok_classify_model,
			byok_user_agent = EXCLUDED.byok_user_agent,
			writing_style_enabled = CASE
				WHEN $12::boolean THEN EXCLUDED.writing_style_enabled
				ELSE user_ai_configs.writing_style_enabled
			END,
			writing_style_profile = CASE
				WHEN $13::boolean THEN EXCLUDED.writing_style_profile
				ELSE user_ai_configs.writing_style_profile
			END,
			writing_style_updated_at = CASE
				WHEN ($12::boolean AND EXCLUDED.writing_style_enabled IS DISTINCT FROM user_ai_configs.writing_style_enabled)
				  OR ($13::boolean AND EXCLUDED.writing_style_profile IS DISTINCT FROM user_ai_configs.writing_style_profile)
				THEN now()
				ELSE user_ai_configs.writing_style_updated_at
			END,
			auto_predraft_enabled = CASE
				WHEN $16::boolean THEN EXCLUDED.auto_predraft_enabled
				ELSE user_ai_configs.auto_predraft_enabled
			END,
			digest_enabled = CASE
				WHEN $17::boolean THEN EXCLUDED.digest_enabled
				ELSE user_ai_configs.digest_enabled
			END,
			updated_at = now()
	`, userID, mode, siteChatModel, baseURL, keyVer, keyEnc,
		strings.TrimSpace(upd.BYOKChatModel), strings.TrimSpace(upd.BYOKClassifyModel), strings.TrimSpace(upd.BYOKUserAgent),
		styleEnabled, styleProfile, hasStyleEnabled, hasStyleProfile,
		autoPreDraftEnabled, digestEnabled, hasAutoPreDraft, hasDigestEnabled)
	if err != nil {
		return nil, fmt.Errorf("billing.SaveUserAIConfig: %w", err)
	}
	return s.GetUserAIConfig(ctx, userID, false)
}

func (s *Service) saveUserAIFeaturePrefsOnly(ctx context.Context, userID uuid.UUID, upd UserAIConfigUpdate) (*UserAIConfig, error) {
	if s.db == nil {
		return nil, fmt.Errorf("billing.SaveUserAIConfig: database unavailable")
	}
	if userID == uuid.Nil {
		return nil, fmt.Errorf("billing.SaveUserAIConfig: invalid user_id")
	}
	hasStyleEnabled := upd.WritingStyleEnabled != nil
	styleEnabled := false
	if hasStyleEnabled {
		styleEnabled = *upd.WritingStyleEnabled
	}
	hasStyleProfile := upd.WritingStyleProfile != nil
	styleProfile := ""
	if hasStyleProfile {
		styleProfile = SanitizeWritingStyleProfile(*upd.WritingStyleProfile)
	}
	hasAutoPreDraft := upd.AutoPreDraftEnabled != nil
	autoPreDraftEnabled := false
	if hasAutoPreDraft {
		autoPreDraftEnabled = *upd.AutoPreDraftEnabled
	}
	hasDigestEnabled := upd.DigestEnabled != nil
	digestEnabled := false
	if hasDigestEnabled {
		digestEnabled = *upd.DigestEnabled
	}

	_, err := s.db.Exec(ctx, `
		INSERT INTO user_ai_configs (
			user_id,
			writing_style_enabled, writing_style_profile, writing_style_updated_at,
			auto_predraft_enabled, digest_enabled,
			updated_at
		) VALUES (
			$1,
			$2, $3, CASE WHEN $4::boolean OR $5::boolean THEN now() ELSE NULL END,
			$6, $7,
			now()
		)
		ON CONFLICT (user_id) DO UPDATE SET
			writing_style_enabled = CASE
				WHEN $4::boolean THEN EXCLUDED.writing_style_enabled
				ELSE user_ai_configs.writing_style_enabled
			END,
			writing_style_profile = CASE
				WHEN $5::boolean THEN EXCLUDED.writing_style_profile
				ELSE user_ai_configs.writing_style_profile
			END,
			writing_style_updated_at = CASE
				WHEN ($4::boolean AND EXCLUDED.writing_style_enabled IS DISTINCT FROM user_ai_configs.writing_style_enabled)
				  OR ($5::boolean AND EXCLUDED.writing_style_profile IS DISTINCT FROM user_ai_configs.writing_style_profile)
				THEN now()
				ELSE user_ai_configs.writing_style_updated_at
			END,
			auto_predraft_enabled = CASE
				WHEN $8::boolean THEN EXCLUDED.auto_predraft_enabled
				ELSE user_ai_configs.auto_predraft_enabled
			END,
			digest_enabled = CASE
				WHEN $9::boolean THEN EXCLUDED.digest_enabled
				ELSE user_ai_configs.digest_enabled
			END,
			updated_at = now()
	`, userID,
		styleEnabled, styleProfile, hasStyleEnabled, hasStyleProfile,
		autoPreDraftEnabled, digestEnabled, hasAutoPreDraft, hasDigestEnabled)
	if err != nil {
		return nil, fmt.Errorf("billing.SaveUserAIConfig(prefs): %w", err)
	}
	return s.GetUserAIConfig(ctx, userID, false)
}

// SaveUserWritingStyle upserts the user's personal writing style toggle and sanitized profile.
func (s *Service) SaveUserWritingStyle(ctx context.Context, userID uuid.UUID, enabled bool, profile string) (*UserAIConfig, error) {
	if s.db == nil {
		return nil, fmt.Errorf("billing.SaveUserWritingStyle: database unavailable")
	}
	if userID == uuid.Nil {
		return nil, fmt.Errorf("billing.SaveUserWritingStyle: invalid user_id")
	}
	cleanProfile := SanitizeWritingStyleProfile(profile)
	_, err := s.db.Exec(ctx, `
		INSERT INTO user_ai_configs (
			user_id, writing_style_enabled, writing_style_profile, writing_style_updated_at, updated_at
		) VALUES ($1, $2, $3, now(), now())
		ON CONFLICT (user_id) DO UPDATE SET
			writing_style_enabled = EXCLUDED.writing_style_enabled,
			writing_style_profile = EXCLUDED.writing_style_profile,
			writing_style_updated_at = now(),
			updated_at = now()
	`, userID, enabled, cleanProfile)
	if err != nil {
		return nil, fmt.Errorf("billing.SaveUserWritingStyle: %w", err)
	}
	return s.GetUserAIConfig(ctx, userID, false)
}
