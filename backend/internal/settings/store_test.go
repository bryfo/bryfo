package settings

import (
	"context"
	"encoding/base64"
	"errors"
	"testing"

	"bryfo/internal/config"
	"bryfo/internal/crypto"
	"bryfo/internal/privacy"
)

func testKeyRing(t *testing.T) *crypto.KeyRing {
	t.Helper()
	key := make([]byte, 32)
	for i := range key {
		key[i] = byte(i + 7)
	}
	kr, err := crypto.NewKeyRing("1:" + base64.StdEncoding.EncodeToString(key))
	if err != nil {
		t.Fatal(err)
	}
	return kr
}

func TestPrivacyConfigPersistenceAndPatching(t *testing.T) {
	ctx := context.Background()
	st := NewMemoryStore(&config.Config{}, testKeyRing(t))

	// 默认配置验证
	def, err := st.GetPrivacyConfig(ctx)
	if err != nil {
		t.Fatalf("GetPrivacyConfig default failed: %v", err)
	}
	if def.Enabled {
		t.Errorf("expected privacy enabled=false by default")
	}
	if def.Mode != privacy.ModeObfuscate || !def.ApplyToUpstream {
		t.Errorf("unexpected default mode/apply: %+v", def)
	}
	if def.ObservabilityRetention != privacy.RetentionSurrogate || def.ArchiveRetention != privacy.RetentionOriginal {
		t.Errorf("unexpected default retentions: %+v", def)
	}
	if !def.Scopes.Chat || !def.Scopes.Classify || def.Scopes.EmbeddingMode != privacy.EmbeddingModeHighRiskOnly {
		t.Errorf("unexpected default scopes: %+v", def.Scopes)
	}

	// 部分 PATCH：开启总开关并切为 full embedding，保留其余默认值
	tr := true
	embFull := privacy.EmbeddingModeFull
	updated, err := st.PatchPrivacyConfig(ctx, privacy.ConfigPatch{
		Enabled: &tr,
		Scopes:  &privacy.ScopesPatch{EmbeddingMode: &embFull},
	})
	if err != nil {
		t.Fatalf("PatchPrivacyConfig failed: %v", err)
	}
	if !updated.Enabled || !updated.Scopes.Chat || !updated.Scopes.Classify || updated.Scopes.EmbeddingMode != privacy.EmbeddingModeFull {
		t.Fatalf("partial patch unexpectedly altered sibling fields: %+v", updated)
	}

	// 再次只修改 scopes.chat=false，确认 embedding_mode 仍保持 full
	fl := false
	updated2, err := st.PatchPrivacyConfig(ctx, privacy.ConfigPatch{
		Scopes: &privacy.ScopesPatch{Chat: &fl},
	})
	if err != nil {
		t.Fatalf("second PatchPrivacyConfig failed: %v", err)
	}
	if updated2.Scopes.Chat || updated2.Scopes.EmbeddingMode != privacy.EmbeddingModeFull {
		t.Fatalf("expected chat=false & embedding_mode=full preserved, got %+v", updated2.Scopes)
	}

	// 非法自定义 RE2 正则保存前必须被拦截
	badRules := append([]privacy.Rule{}, updated2.Rules...)
	badRules = append(badRules, privacy.Rule{Name: "broken", Kind: "BAD", Pattern: `(unclosed`, Enabled: true})
	if _, err := st.PatchPrivacyConfig(ctx, privacy.ConfigPatch{Rules: &badRules}); err == nil {
		t.Fatal("expected invalid custom regex to be rejected")
	}
}

func TestAIConfigSecretEncryptionClearAndFallbackToEnv(t *testing.T) {
	ctx := context.Background()
	st := NewMemoryStore(&config.Config{
		AIBaseURL:         "https://openrouter.ai/api/v1",
		AIAPIKey:          "env-fallback-key",
		AIChatModel:       "openai/gpt-4.1-mini",
		AIEmbeddingAPIKey: "env-embed-fallback",
	}, testKeyRing(t))

	key := "sk-test-override-secret"
	embKey := "sk-embed-override-secret"
	customBase := "https://api.example.com/v1/"
	chatLimit := 200
	clsLimit := 1000
	cfg, err := st.UpdateAIConfig(ctx, AIConfigPatch{
		BaseURL:            &customBase,
		APIKey:             &key,
		EmbeddingAPIKey:    &embKey,
		DailyChatLimit:     &chatLimit,
		DailyClassifyLimit: &clsLimit,
	})
	if err != nil {
		t.Fatalf("UpdateAIConfig failed: %v", err)
	}
	if !cfg.HasAPIKey || cfg.APIKey != key || cfg.EmbeddingAPIKey != embKey || cfg.BaseURL != "https://api.example.com/v1" {
		t.Fatalf("expected overridden AI config, got %+v", cfg)
	}
	if cfg.DailyChatLimit != 200 || cfg.DailyClassifyLimit != 1000 {
		t.Fatalf("unexpected limits: chat=%d classify=%d", cfg.DailyChatLimit, cfg.DailyClassifyLimit)
	}

	// 清空覆盖项后必须回退至 .env 默认值（修复只增不减问题）
	empty := ""
	reverted, err := st.UpdateAIConfig(ctx, AIConfigPatch{
		BaseURL:              &empty,
		ClearAPIKey:          true,
		ClearEmbeddingAPIKey: true,
	})
	if err != nil {
		t.Fatalf("UpdateAIConfig clear failed: %v", err)
	}
	if reverted.BaseURL != "https://openrouter.ai/api/v1" || reverted.APIKey != "env-fallback-key" || reverted.EmbeddingAPIKey != "env-embed-fallback" {
		t.Fatalf("expected fallback to .env after clearing overrides, got %+v", reverted)
	}

	neg := -1
	if _, err := st.UpdateAIConfig(ctx, AIConfigPatch{DailyChatLimit: &neg}); err == nil {
		t.Fatal("expected negative daily_chat_limit to fail")
	}
}

func TestEnsureVAPIDPrefersDatabaseOverChangedEnv(t *testing.T) {
	ctx := context.Background()
	kr := testKeyRing(t)
	envCfg := &config.Config{
		VAPIDPublicKey:  "env-pub-v1",
		VAPIDPrivateKey: "env-priv-v1",
		VAPIDSubject:    "mailto:postmaster@mail.example.org",
	}
	st := NewMemoryStore(envCfg, kr)

	// 首次初始化将 .env 密钥持久化入库
	v1, err := st.EnsureVAPID(ctx, func() (string, string, error) {
		return "gen-priv", "gen-pub", nil
	})
	if err != nil || v1.PublicKey != "env-pub-v1" || v1.PrivateKey != "env-priv-v1" {
		t.Fatalf("unexpected initial EnsureVAPID: %+v err=%v", v1, err)
	}

	// 随后模拟管理员误改 .env 中的 VAPID 密钥，数据库已有持久化值必须优先保留
	envCfg.VAPIDPublicKey = "env-pub-v2-accidental"
	envCfg.VAPIDPrivateKey = "env-priv-v2-accidental"
	v2, err := st.EnsureVAPID(ctx, func() (string, string, error) {
		t.Fatal("generator must not be called when DB keys exist")
		return "", "", nil
	})
	if err != nil || v2.PublicKey != "env-pub-v1" || v2.PrivateKey != "env-priv-v1" {
		t.Fatalf("expected EnsureVAPID to prefer persisted DB keys, got %+v err=%v", v2, err)
	}
}

func TestSystemSMTPHotConfigHostChangeCredentialProtection(t *testing.T) {
	ctx := context.Background()
	st := NewMemoryStore(&config.Config{
		DeploymentMode: "cloud",
	}, testKeyRing(t))

	saved, err := st.SaveSystemSMTPConfig(ctx, SystemSMTPConfigInput{
		Host:     "smtp.vendor-a.example.com",
		Port:     587,
		Username: "mailer@example.com",
		Password: "smtp-secret-password-1",
		From:     "Bryfo <noreply@example.com>",
		Security: "starttls",
	})
	if err != nil {
		t.Fatalf("SaveSystemSMTPConfig initial failed: %v", err)
	}
	if !saved.HasPassword || saved.Password != "smtp-secret-password-1" || saved.Source != "database" {
		t.Fatalf("unexpected saved SMTP config: %+v", saved)
	}

	// Host 未变时密码留空：保留原加密密码
	unchangedHost, err := st.SaveSystemSMTPConfig(ctx, SystemSMTPConfigInput{
		Host:     "smtp.vendor-a.example.com",
		Port:     465,
		Username: "mailer@example.com",
		Password: "",
		From:     "Bryfo <noreply@example.com>",
		Security: "tls",
	})
	if err != nil {
		t.Fatalf("expected unchanged host with blank password to retain secret: %v", err)
	}
	if unchangedHost.Password != "smtp-secret-password-1" || unchangedHost.Port != 465 || unchangedHost.Security != "tls" {
		t.Fatalf("expected retained password and updated port/tls, got %+v", unchangedHost)
	}

	// Host 改变但密码留空：必须报错拒绝，防止旧凭据发往新服务器泄露
	if _, err := st.SaveSystemSMTPConfig(ctx, SystemSMTPConfigInput{
		Host:     "smtp.attacker.example.org",
		Port:     587,
		Username: "mailer@example.com",
		Password: "",
	}); !errors.Is(err, ErrSMTPPasswordRequiredOnHostChange) {
		t.Fatalf("expected ErrSMTPPasswordRequiredOnHostChange when changing host without password, got %v", err)
	}

	// 云模式下禁止私网 SMTP 主机
	if _, err := st.SaveSystemSMTPConfig(ctx, SystemSMTPConfigInput{
		Host:     "127.0.0.1",
		Port:     25,
		Password: "new-password",
	}); err == nil {
		t.Fatal("expected cloud mode to reject loopback SMTP host")
	}
}

func TestAIConfigCrossOriginChangeRequiresNewKey(t *testing.T) {
	ctx := context.Background()
	st := NewMemoryStore(&config.Config{
		DeploymentMode: "cloud",
	}, testKeyRing(t))

	baseA := "https://api.vendor-a.example.com/v1"
	keyA := "sk-vendor-a-secret"
	embBaseA := "https://embed.vendor-a.example.com/v1"
	embKeyA := "sk-embed-a-secret"
	if _, err := st.UpdateAIConfig(ctx, AIConfigPatch{
		BaseURL:          &baseA,
		APIKey:           &keyA,
		EmbeddingBaseURL: &embBaseA,
		EmbeddingAPIKey:  &embKeyA,
	}); err != nil {
		t.Fatalf("initial UpdateAIConfig failed: %v", err)
	}

	// 同源仅修改路径后缀且留空 api_key：允许保留既有密文
	sameOrigin := "https://api.vendor-a.example.com/openai/v1"
	if cfg, err := st.UpdateAIConfig(ctx, AIConfigPatch{BaseURL: &sameOrigin}); err != nil || cfg.APIKey != keyA {
		t.Fatalf("expected same-origin base_url update to keep secret, err=%v cfg=%+v", err, cfg)
	}

	// 跨源修改 base_url 且未传新 api_key：必须拒绝，防旧密钥泄漏
	otherOrigin := "https://api.vendor-b.example.org/v1"
	if _, err := st.UpdateAIConfig(ctx, AIConfigPatch{BaseURL: &otherOrigin}); !errors.Is(err, ErrAPIKeyRequiredOnOriginChange) {
		t.Fatalf("expected ErrAPIKeyRequiredOnOriginChange on base_url origin change, got %v", err)
	}

	// 跨源修改 embedding_base_url 且未传新 embedding_api_key：同样拒绝
	otherEmbOrigin := "https://embed.vendor-b.example.org/v1"
	if _, err := st.UpdateAIConfig(ctx, AIConfigPatch{EmbeddingBaseURL: &otherEmbOrigin}); !errors.Is(err, ErrAPIKeyRequiredOnOriginChange) {
		t.Fatalf("expected ErrAPIKeyRequiredOnOriginChange on embedding_base_url origin change, got %v", err)
	}
}

func TestSecurityAlertConfigPersistsExplicitDisabledFlag(t *testing.T) {
	ctx := context.Background()
	st := NewMemoryStore(&config.Config{}, testKeyRing(t))

	// 保存非空 Webhook/邮箱但显式关闭 Enabled=false：再次读取不能自动弹回 true
	saved, err := st.SaveSecurityAlertConfig(ctx, SecurityAlertConfig{
		WebhookURL: "https://hooks.example.com/sec-alert",
		AlertEmail: "secops@example.com",
		Enabled:    false,
	})
	if err != nil {
		t.Fatalf("SaveSecurityAlertConfig failed: %v", err)
	}
	if saved.Enabled || saved.WebhookURL != "https://hooks.example.com/sec-alert" || saved.AlertEmail != "secops@example.com" {
		t.Fatalf("expected Enabled=false to persist alongside saved targets, got %+v", saved)
	}

	// 未存 SecurityAlertEnabledKey 的历史数据：回退按非空目标推导 Enabled=true
	if err := st.Delete(ctx, SecurityAlertEnabledKey); err != nil {
		t.Fatalf("Delete SecurityAlertEnabledKey: %v", err)
	}
	legacy, err := st.GetSecurityAlertConfig(ctx)
	if err != nil || !legacy.Enabled {
		t.Fatalf("expected legacy fallback Enabled=true when key missing, got %+v err=%v", legacy, err)
	}
}

func TestDynamicSettingsOIDCOAuthTurnstileStorageObservabilityAndBilling(t *testing.T) {
	ctx := context.Background()
	st := NewMemoryStore(&config.Config{
		DeploymentMode: "cloud",
		VAPIDSubject:   "mailto:ops@mail.example.org",
	}, testKeyRing(t))

	var changedKeys []string
	st.OnChange(func(k string) { changedKeys = append(changedKeys, k) })

	// 1. OIDC: save, preserve secret on same origin, reject cross-origin without secret, reject loopback in cloud
	if err := st.SaveOIDCConfig(ctx, OIDCConfig{
		Enabled:      true,
		AutoRegister: true,
		ProviderName: "Authentik",
		IssuerURL:    "https://sso.example.com/application/o/bryfo/",
		ClientID:     "cid-1",
		ClientSecret: "oidc-super-secret",
	}, false, false); err != nil {
		t.Fatalf("SaveOIDCConfig failed: %v", err)
	}
	oidcCfg, err := st.ResolveOIDCConfig(ctx, OIDCSeed{})
	if err != nil || !oidcCfg.Enabled || !oidcCfg.SecretSet || oidcCfg.ClientSecret != "oidc-super-secret" || oidcCfg.Source != "database" {
		t.Fatalf("unexpected OIDCConfig: %+v err=%v", oidcCfg, err)
	}
	// Same origin path change without re-entering secret succeeds
	if err := st.SaveOIDCConfig(ctx, OIDCConfig{
		Enabled:      true,
		ProviderName: "Authentik",
		IssuerURL:    "https://sso.example.com/application/o/bryfo-v2",
		ClientID:     "cid-1",
	}, false, false); err != nil {
		t.Fatalf("same-origin SaveOIDCConfig failed: %v", err)
	}
	// Cross-origin without new secret must return ErrAPIKeyRequiredOnOriginChange
	if err := st.SaveOIDCConfig(ctx, OIDCConfig{
		Enabled:   true,
		IssuerURL: "https://evil-idp.example.org",
		ClientID:  "cid-1",
	}, false, false); !errors.Is(err, ErrAPIKeyRequiredOnOriginChange) {
		t.Fatalf("expected ErrAPIKeyRequiredOnOriginChange on OIDC origin change, got %v", err)
	}
	// Loopback issuer in cloud mode must fail SSRF check
	if err := st.SaveOIDCConfig(ctx, OIDCConfig{
		Enabled:      true,
		IssuerURL:    "http://127.0.0.1:9000",
		ClientID:     "cid-1",
		ClientSecret: "new-sec",
	}, false, true); err == nil {
		t.Fatal("expected cloud mode to block loopback OIDC issuer")
	}

	// 2. Mail XOAUTH2
	if err := st.SaveMailOAuthConfig(ctx, MailOAuthConfig{
		GoogleClientID:        "gid",
		GoogleClientSecret:    "gsec",
		MicrosoftClientID:     "msid",
		MicrosoftClientSecret: "mssec",
	}, false, false); err != nil {
		t.Fatalf("SaveMailOAuthConfig failed: %v", err)
	}
	oauthCfg, err := st.ResolveMailOAuthConfig(ctx, MailOAuthSeed{})
	if err != nil || !oauthCfg.GoogleSecretSet || !oauthCfg.MicrosoftSecretSet || oauthCfg.Source != "database" {
		t.Fatalf("unexpected MailOAuthConfig: %+v err=%v", oauthCfg, err)
	}

	// 3. Turnstile
	if err := st.SaveTurnstileConfig(ctx, "0x4SiteKey", "0x4SecretKey", false); err != nil {
		t.Fatalf("SaveTurnstileConfig failed: %v", err)
	}
	tsCfg, err := st.ResolveTurnstileConfig(ctx, "", "")
	if err != nil || tsCfg.SiteKey != "0x4SiteKey" || !tsCfg.SecretSet || tsCfg.Source != "database" {
		t.Fatalf("unexpected TurnstileConfig: %+v err=%v", tsCfg, err)
	}

	// 4. Object Storage + origin change guard
	if err := st.SaveObjectStorageConfig(ctx, ObjectStorageConfig{
		Backend:                "s3",
		S3Endpoint:             "https://s3.vendor-a.example.com",
		S3Bucket:               "bryfo-prod",
		S3Region:               "auto",
		S3AccessKeyID:          "AKIA123",
		S3SecretAccessKey:      "SK-SECRET-1",
		S3ForcePathStyle:       true,
		OnDemandThresholdBytes: 2 << 20,
	}, false, false); err != nil {
		t.Fatalf("SaveObjectStorageConfig failed: %v", err)
	}
	if err := st.SaveObjectStorageConfig(ctx, ObjectStorageConfig{
		Backend:       "s3",
		S3Endpoint:    "https://s3.vendor-b.example.org",
		S3Bucket:      "bryfo-prod",
		S3AccessKeyID: "AKIA123",
	}, false, false); !errors.Is(err, ErrAPIKeyRequiredOnOriginChange) {
		t.Fatalf("expected ErrAPIKeyRequiredOnOriginChange on S3 endpoint origin change, got %v", err)
	}
	// Clearing custom S3Endpoint back to "" (AWS default) without re-entering secret must also fail
	if err := st.SaveObjectStorageConfig(ctx, ObjectStorageConfig{
		Backend:       "s3",
		S3Endpoint:    "",
		S3Bucket:      "bryfo-prod",
		S3AccessKeyID: "AKIA123",
	}, false, false); !errors.Is(err, ErrAPIKeyRequiredOnOriginChange) {
		t.Fatalf("expected ErrAPIKeyRequiredOnOriginChange when clearing custom S3 endpoint to AWS default, got %v", err)
	}

	// 5. Observability + MetricsToken rotation + Sentry DSN with userinfo (public IP literal avoids offline DNS flakiness)
	beforeObsChanges := len(changedKeys)
	genTok, err := st.SaveObservabilityConfig(ctx, ObservabilityConfig{
		LogLevel:                       "debug",
		SentryDSN:                      "https://abcdef123456@93.184.216.34/42",
		IDLEActiveWindowMinutes:        45,
		IDLEOfflinePollIntervalMinutes: 20,
	}, true, false, false, false)
	if err != nil || genTok == "" {
		t.Fatalf("SaveObservabilityConfig failed: tok=%q err=%v", genTok, err)
	}
	if got := len(changedKeys) - beforeObsChanges; got != 1 {
		t.Fatalf("expected atomic SaveObservabilityConfig batch to fire 1 OnChange event, got %d", got)
	}
	// Unresolvable / NXDOMAIN Sentry DSN must not bypass netguard validation
	if _, err := st.SaveObservabilityConfig(ctx, ObservabilityConfig{
		LogLevel:  "info",
		SentryDSN: "https://abcdef123456@nxdomain-rebind.invalid/42",
	}, false, false, false, false); err == nil {
		t.Fatal("expected unresolvable Sentry DSN host to fail validation")
	}
	obsCfg, err := st.ResolveObservabilityConfig(ctx, ObservabilitySeed{})
	if err != nil || obsCfg.LogLevel != "debug" || !obsCfg.SentryConfigured || !obsCfg.MetricsTokenSet || obsCfg.MetricsToken != genTok {
		t.Fatalf("unexpected ObservabilityConfig: %+v err=%v", obsCfg, err)
	}
	if obsCfg.SentryDSNMasked == "" || obsCfg.SentryDSNMasked == obsCfg.SentryDSN {
		t.Fatalf("expected masked Sentry DSN, got %q", obsCfg.SentryDSNMasked)
	}

	// 6. SecurityAlertConfig encryption & preserve-when-empty
	savedAlert, err := st.SaveSecurityAlertConfig(ctx, SecurityAlertConfig{
		WebhookURL: "https://hooks.example.com/services/T111/B222/SecretHook9999",
		AlertEmail: "sec@example.com",
		Enabled:    true,
	})
	if err != nil || !savedAlert.WebhookConfigured || savedAlert.WebhookURLMasked == savedAlert.WebhookURL {
		t.Fatalf("SaveSecurityAlertConfig encryption/mask failed: %+v err=%v", savedAlert, err)
	}
	if !st.mem[SecurityAlertWebhookURLKey].isSecret {
		t.Fatal("expected security_alert_webhook_url to be stored encrypted with is_secret=true")
	}
	keptAlert, err := st.SaveSecurityAlertConfig(ctx, SecurityAlertConfig{
		WebhookURL: "",
		AlertEmail: "sec2@example.com",
		Enabled:    false,
	})
	if err != nil || !keptAlert.WebhookConfigured || keptAlert.WebhookURL != "https://hooks.example.com/services/T111/B222/SecretHook9999" {
		t.Fatalf("expected omitted webhook_url without clear flag to preserve encrypted secret, got %+v err=%v", keptAlert, err)
	}
	clearedAlert, err := st.SaveSecurityAlertConfig(ctx, SecurityAlertConfig{
		ClearWebhookURL: true,
		Enabled:         false,
	})
	if err != nil || clearedAlert.WebhookConfigured || clearedAlert.WebhookURL != "" {
		t.Fatalf("expected ClearWebhookURL=true to remove webhook, got %+v err=%v", clearedAlert, err)
	}

	// 7. Persist vapid_subject & IsBillingEnabled
	vCfg, err := st.EnsureVAPID(ctx, func() (string, string, error) { return "priv", "pub", nil })
	if err != nil || vCfg.Subject != "mailto:ops@mail.example.org" {
		t.Fatalf("EnsureVAPID failed: %+v err=%v", vCfg, err)
	}
	st.cfg.VAPIDSubject = "mailto:changed@bryfo.local"
	vCfg2, err := st.EnsureVAPID(ctx, func() (string, string, error) { return "priv2", "pub2", nil })
	if err != nil || vCfg2.Subject != "mailto:ops@mail.example.org" {
		t.Fatalf("expected persisted vapid_subject to survive .env removal, got %+v err=%v", vCfg2, err)
	}

	if err := st.Set(ctx, SitePolicyConfigKey, `{"billing_enabled":true}`, false); err != nil {
		t.Fatalf("set site_policy_config: %v", err)
	}
	if !st.IsBillingEnabled(ctx, false) {
		t.Fatal("expected IsBillingEnabled=true from site_policy_config override")
	}
	if len(changedKeys) == 0 {
		t.Fatal("expected OnChange callbacks to fire on mutations")
	}
}
