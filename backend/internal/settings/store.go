package settings

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/mail"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"bryfo/internal/config"
	"bryfo/internal/crypto"
	"bryfo/internal/dbx"
	"bryfo/internal/netguard"
	"bryfo/internal/privacy"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/redis/go-redis/v9"
)

const (
	SettingsChangedChannel = "bryfo:settings:changed"

	PrivacyConfigKey            = "privacy_config"
	SitePolicyConfigKey         = "site_policy_config"
	SystemSMTPConfigKey         = "system_smtp_config"
	SystemSMTPPasswordKey       = "system_smtp_password"
	SecurityAlertWebhookURLKey  = "security_alert_webhook_url"
	SecurityAlertAdminEmailsKey = "security_alert_email"
	SecurityAlertEnabledKey     = "security_alert_enabled"

	OIDCConfigKey        = "oidc_config"
	OIDCClientSecretKey  = "oidc_client_secret"
	MailOAuthConfigKey   = "mail_oauth_config"
	GoogleOAuthSecretKey = "google_oauth_client_secret"
	MSOAuthSecretKey     = "microsoft_oauth_client_secret"
	TurnstileConfigKey   = "turnstile_config"
	TurnstileSecretKey   = "turnstile_secret_key"
	StorageConfigKey     = "storage_config"
	S3SecretAccessKeyKey = "s3_secret_access_key"
	ObservabilityKey     = "observability_config"
	SentryDSNKey         = "sentry_dsn"
	MetricsTokenKey      = "metrics_token"
)

var (
	ErrSMTPPasswordRequiredOnHostChange = errors.New("smtp password is required when changing smtp host")
	ErrInvalidSystemSMTPConfig          = errors.New("invalid system smtp configuration")
	ErrAPIKeyRequiredOnOriginChange     = errors.New("api key must be re-entered when changing endpoint origin")
)

type AIConfig struct {
	BaseURL            string `json:"base_url"`
	APIKey             string `json:"-"`
	HasAPIKey          bool   `json:"has_api_key"`
	ChatModel          string `json:"chat_model"`
	ClassifyModel      string `json:"classify_model"`
	UserAgent          string `json:"user_agent"`
	EmbeddingBaseURL   string `json:"embedding_base_url"`
	EmbeddingAPIKey    string `json:"-"`
	HasEmbeddingAPIKey bool   `json:"has_embedding_api_key"`
	EmbeddingModel     string `json:"embedding_model"`
	EmbeddingUserAgent string `json:"embedding_user_agent"`
	JevEnabled         bool   `json:"jev_enabled"`
	JevBaseURL         string `json:"jev_base_url"`
	JevAPIKey          string `json:"-"`
	HasJevAPIKey       bool   `json:"has_jev_api_key"`
	JevModel           string `json:"jev_model"`
	DailyChatLimit     int    `json:"daily_chat_limit"`
	DailyClassifyLimit int    `json:"daily_classify_limit"`
}

type AIConfigPatch struct {
	BaseURL              *string
	APIKey               *string
	ClearAPIKey          bool
	ChatModel            *string
	ClassifyModel        *string
	UserAgent            *string
	EmbeddingBaseURL     *string
	EmbeddingAPIKey      *string
	ClearEmbeddingAPIKey bool
	EmbeddingModel       *string
	EmbeddingUserAgent   *string
	JevEnabled           *bool
	JevBaseURL           *string
	JevAPIKey            *string
	ClearJevAPIKey       bool
	JevModel             *string
	DailyChatLimit       *int
	DailyClassifyLimit   *int
	ResetToDefaults      bool
}

type VAPIDConfig struct {
	PublicKey  string
	PrivateKey string
	Subject    string
}

type SystemSMTPConfig struct {
	Host        string `json:"host"`
	Port        int    `json:"port"`
	Username    string `json:"username"`
	Password    string `json:"-"`
	HasPassword bool   `json:"has_password"`
	From        string `json:"from"`
	Security    string `json:"security"` // "starttls" | "tls" | "none"
	Source      string `json:"source"`   // "database" | "env" | "none"
}

type SystemSMTPConfigInput struct {
	Host          string `json:"host"`
	Port          int    `json:"port"`
	Username      string `json:"username"`
	Password      string `json:"password"`
	ClearPassword bool   `json:"clear_password,omitempty"`
	From          string `json:"from"`
	Security      string `json:"security"`
}

type storedSystemSMTPMeta struct {
	Host     string `json:"host"`
	Port     int    `json:"port"`
	Username string `json:"username"`
	From     string `json:"from"`
	Security string `json:"security"`
}

type SecurityAlertConfig struct {
	WebhookURL        string `json:"webhook_url"`
	WebhookURLMasked  string `json:"webhook_url_masked,omitempty"`
	WebhookConfigured bool   `json:"webhook_configured"`
	ClearWebhookURL   bool   `json:"clear_webhook_url,omitempty"`
	AlertEmail        string `json:"alert_email"`
	Enabled           bool   `json:"enabled"`
}

type OIDCConfig struct {
	Enabled      bool   `json:"enabled"`
	AutoRegister bool   `json:"auto_register"`
	ProviderName string `json:"provider_name"`
	IssuerURL    string `json:"issuer_url"`
	ClientID     string `json:"client_id"`
	ClientSecret string `json:"client_secret,omitempty"`
	SecretSet    bool   `json:"secret_set"`
	Source       string `json:"source"` // "database" | "env" | "none"
}

type OIDCSeed struct {
	Enabled, AutoRegister                           bool
	ProviderName, IssuerURL, ClientID, ClientSecret string
}

type MailOAuthConfig struct {
	GoogleClientID        string `json:"google_client_id"`
	GoogleClientSecret    string `json:"google_client_secret,omitempty"`
	GoogleSecretSet       bool   `json:"google_secret_set"`
	MicrosoftClientID     string `json:"microsoft_client_id"`
	MicrosoftClientSecret string `json:"microsoft_client_secret,omitempty"`
	MicrosoftSecretSet    bool   `json:"microsoft_secret_set"`
	Source                string `json:"source"` // "database" | "env" | "none"
}

type MailOAuthSeed struct {
	GoogleClientID, GoogleClientSecret, MicrosoftClientID, MicrosoftClientSecret string
}

type TurnstileConfig struct {
	SiteKey   string `json:"site_key"`
	SecretKey string `json:"secret_key,omitempty"`
	SecretSet bool   `json:"secret_set"`
	Source    string `json:"source"` // "database" | "env" | "none"
}

type ObjectStorageConfig struct {
	Backend                string `json:"backend"` // "local" | "s3"
	S3Endpoint             string `json:"s3_endpoint"`
	S3Bucket               string `json:"s3_bucket"`
	S3Region               string `json:"s3_region"`
	S3AccessKeyID          string `json:"s3_access_key_id"`
	S3SecretAccessKey      string `json:"s3_secret_access_key,omitempty"`
	S3SecretSet            bool   `json:"s3_secret_set"`
	S3ForcePathStyle       bool   `json:"s3_force_path_style"`
	S3PresignDownload      bool   `json:"s3_presign_download"`
	OnDemandThresholdBytes int64  `json:"ondemand_threshold_bytes"`
	Source                 string `json:"source"` // "database" | "env"
}

type ObjectStorageSeed struct {
	Backend, S3Endpoint, S3Bucket, S3Region, S3AccessKeyID, S3SecretAccessKey string
	S3ForcePathStyle, S3PresignDownload                                       bool
	OnDemandThresholdBytes                                                    int64
}

type ObservabilityConfig struct {
	LogLevel                       string `json:"log_level"` // "debug" | "info" | "warn" | "error"
	SentryDSN                      string `json:"sentry_dsn,omitempty"`
	SentryDSNMasked                string `json:"sentry_dsn_masked,omitempty"`
	SentryConfigured               bool   `json:"sentry_configured"`
	MetricsToken                   string `json:"metrics_token,omitempty"`
	MetricsTokenSet                bool   `json:"metrics_token_set"`
	IDLEActiveWindowMinutes        int    `json:"idle_active_window_minutes"`
	IDLEOfflinePollIntervalMinutes int    `json:"idle_offline_poll_interval_minutes"`
	Source                         string `json:"source"` // "database" | "env"
}

type ObservabilitySeed struct {
	LogLevel, SentryDSN, MetricsToken                       string
	IDLEActiveWindowMinutes, IDLEOfflinePollIntervalMinutes int
}

const settingsDBCacheTTL = 15 * time.Second

type memEntry struct {
	valueText string
	isSecret  bool
	secretVer int
	secretEnc []byte
}

type cachedSetting struct {
	value     string
	exists    bool
	fetchedAt time.Time
}

type Store struct {
	db      dbx.DB
	keyring *crypto.KeyRing
	cfg     *config.Config

	instOnce   sync.Once
	instanceID string

	rdbMu     sync.RWMutex
	rdb       *redis.Client
	listeners []func(key string)

	memMu sync.RWMutex
	mem   map[string]memEntry

	cacheMu sync.RWMutex
	dbCache map[string]cachedSetting
}

func (s *Store) getInstanceID() string {
	if s == nil {
		return ""
	}
	s.instOnce.Do(func() {
		if tok, err := crypto.RandomToken(8); err == nil && tok != "" {
			s.instanceID = tok
		} else {
			s.instanceID = fmt.Sprintf("pid-%d-%d", os.Getpid(), time.Now().UnixNano())
		}
	})
	return s.instanceID
}

func (s *Store) invalidateCacheKeys(keys ...string) {
	if s == nil {
		return
	}
	s.cacheMu.Lock()
	if len(s.dbCache) > 0 {
		for _, k := range keys {
			if k == "" || k == "*" {
				clear(s.dbCache)
				break
			}
			delete(s.dbCache, k)
		}
	}
	s.cacheMu.Unlock()
}

func (s *Store) putDBCache(key, val string, exists bool) {
	if s == nil || key == "" {
		return
	}
	s.cacheMu.Lock()
	if s.dbCache == nil {
		s.dbCache = make(map[string]cachedSetting)
	}
	s.dbCache[key] = cachedSetting{
		value:     val,
		exists:    exists,
		fetchedAt: time.Now(),
	}
	s.cacheMu.Unlock()
}

func (s *Store) getDBCache(key string, allowStale bool) (string, bool, bool) {
	if s == nil || key == "" {
		return "", false, false
	}
	s.cacheMu.RLock()
	ent, ok := s.dbCache[key]
	s.cacheMu.RUnlock()
	if !ok {
		return "", false, false
	}
	if !allowStale && time.Since(ent.fetchedAt) >= settingsDBCacheTTL {
		return "", false, false
	}
	return ent.value, ent.exists, true
}

// SetRedis 注入 Valkey 客户端以便在配置变更时通过 Pub/Sub 广播跨进程热重载通知。
func (s *Store) SetRedis(rdb *redis.Client) {
	if s == nil {
		return
	}
	s.rdbMu.Lock()
	s.rdb = rdb
	s.rdbMu.Unlock()
}

// OnChange 注册进程内配置变更回调（即使未配置 Valkey 也可在单进程模式下即时触发）。
func (s *Store) OnChange(fn func(key string)) {
	if s == nil || fn == nil {
		return
	}
	s.rdbMu.Lock()
	s.listeners = append(s.listeners, fn)
	s.rdbMu.Unlock()
}

func (s *Store) notifyChange(key string, extraInvalidatedKeys ...string) {
	if s == nil || key == "" {
		return
	}
	s.invalidateCacheKeys(append([]string{key}, extraInvalidatedKeys...)...)

	s.rdbMu.RLock()
	rdb := s.rdb
	listeners := append([]func(string){}, s.listeners...)
	s.rdbMu.RUnlock()

	for _, fn := range listeners {
		fn(key)
	}
	if rdb != nil {
		pubMsg := s.getInstanceID() + "|" + key
		pubCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		_ = rdb.Publish(pubCtx, SettingsChangedChannel, pubMsg).Err()
		cancel()
	}
}

// SubscribeChanges 监听 Valkey bryfo:settings:changed 频道并在收到跨进程配置更新时失效缓存并触发回调，直至 ctx 取消。
// 通过实例前缀过滤本进程自身发布的通知，消除与 OnChange 同时注册时的重复热重载。
func (s *Store) SubscribeChanges(ctx context.Context, onChange func(key string)) {
	if s == nil || onChange == nil {
		return
	}
	s.rdbMu.RLock()
	rdb := s.rdb
	s.rdbMu.RUnlock()
	if rdb == nil {
		return
	}
	selfID := s.getInstanceID()
	go func() {
		for {
			if ctx.Err() != nil {
				return
			}
			pubsub := rdb.Subscribe(ctx, SettingsChangedChannel)
			ch := pubsub.Channel()
		loop:
			for {
				select {
				case <-ctx.Done():
					_ = pubsub.Close()
					return
				case msg, ok := <-ch:
					if !ok {
						break loop
					}
					payload := strings.TrimSpace(msg.Payload)
					changedKey := payload
					if senderID, rest, hasSep := strings.Cut(payload, "|"); hasSep {
						if senderID == selfID {
							continue
						}
						changedKey = strings.TrimSpace(rest)
					}
					// Cross-process updates may touch paired secret + metadata keys; flush all cached entries.
					s.invalidateCacheKeys("*")
					if changedKey != "" {
						onChange(changedKey)
					}
				}
			}
			_ = pubsub.Close()
			select {
			case <-ctx.Done():
				return
			case <-time.After(2 * time.Second):
			}
		}
	}()
}

func NewStore(db *pgxpool.Pool, keyring *crypto.KeyRing, cfg *config.Config) *Store {
	return NewStoreWithDB(dbx.WrapPG(db), keyring, cfg)
}

func NewStoreWithDB(db dbx.DB, keyring *crypto.KeyRing, cfg *config.Config) *Store {
	if cfg == nil {
		cfg = &config.Config{}
	}
	st := &Store{
		db:      db,
		keyring: keyring,
		cfg:     cfg,
		dbCache: make(map[string]cachedSetting),
	}
	_ = st.getInstanceID()
	return st
}

// NewMemoryStore 创建一个纯内存 Store，供无数据库环境下的单测使用。
func NewMemoryStore(cfg *config.Config, keyring *crypto.KeyRing) *Store {
	if cfg == nil {
		cfg = &config.Config{}
	}
	st := &Store{
		keyring: keyring,
		cfg:     cfg,
		mem:     make(map[string]memEntry),
		dbCache: make(map[string]cachedSetting),
	}
	_ = st.getInstanceID()
	return st
}

func (s *Store) Get(ctx context.Context, key string) (string, bool, error) {
	if s.db == nil {
		s.memMu.RLock()
		ent, ok := s.mem[key]
		s.memMu.RUnlock()
		if !ok {
			return "", false, nil
		}
		if ent.isSecret {
			if len(ent.secretEnc) == 0 {
				return "", false, nil
			}
			if s.keyring == nil {
				return string(ent.secretEnc), true, nil
			}
			plain, err := s.keyring.Decrypt(ent.secretVer, ent.secretEnc)
			if err != nil {
				return "", false, fmt.Errorf("settings.Get(%s): decrypt: %w", key, err)
			}
			return string(plain), true, nil
		}
		return ent.valueText, true, nil
	}

	if val, exists, hit := s.getDBCache(key, false); hit {
		return val, exists, nil
	}

	var valText string
	var isSecret bool
	var secretVer int
	var secretEnc []byte
	err := s.db.QueryRow(ctx, `
		SELECT value_text, is_secret, secret_ver, secret_enc
		FROM system_settings
		WHERE key = $1
	`, key).Scan(&valText, &isSecret, &secretVer, &secretEnc)
	if dbx.IsNoRows(err) {
		s.putDBCache(key, "", false)
		return "", false, nil
	}
	if err != nil {
		// Retain last-known-good snapshot across transient DB errors so circuit breakers & billing gates never fail open.
		if val, exists, hasLastGood := s.getDBCache(key, true); hasLastGood {
			return val, exists, nil
		}
		return "", false, fmt.Errorf("settings.Get(%s): %w", key, err)
	}
	if isSecret {
		if len(secretEnc) == 0 {
			s.putDBCache(key, "", false)
			return "", false, nil
		}
		plain, err := s.keyring.Decrypt(secretVer, secretEnc)
		if err != nil {
			return "", false, fmt.Errorf("settings.Get(%s): decrypt: %w", key, err)
		}
		s.putDBCache(key, string(plain), true)
		return string(plain), true, nil
	}
	s.putDBCache(key, valText, true)
	return valText, true, nil
}

type settingsWriteOp struct {
	key      string
	value    string
	isSecret bool
	isDelete bool
}

type settingsWriteBatch struct {
	store *Store
	tx    dbx.Tx
	ops   []settingsWriteOp
}

func (b *settingsWriteBatch) Set(ctx context.Context, key, value string, isSecret bool) error {
	if b.tx == nil {
		b.ops = append(b.ops, settingsWriteOp{key: key, value: value, isSecret: isSecret})
		return nil
	}
	now := dbx.NowUTC()
	if isSecret {
		ver, enc, err := b.store.keyring.Encrypt([]byte(value))
		if err != nil {
			return fmt.Errorf("settings.Set(%s): encrypt: %w", key, err)
		}
		if _, err := b.tx.Exec(ctx, `
			INSERT INTO system_settings (key, value_text, is_secret, secret_ver, secret_enc, updated_at)
			VALUES ($1, '', TRUE, $2, $3, $4)
			ON CONFLICT (key) DO UPDATE
				SET value_text = '', is_secret = TRUE, secret_ver = EXCLUDED.secret_ver,
				    secret_enc = EXCLUDED.secret_enc, updated_at = $4
		`, key, ver, enc, now); err != nil {
			return fmt.Errorf("settings.Set(%s): upsert secret: %w", key, err)
		}
		b.ops = append(b.ops, settingsWriteOp{key: key, value: value, isSecret: true})
		return nil
	}
	if _, err := b.tx.Exec(ctx, `
		INSERT INTO system_settings (key, value_text, is_secret, secret_ver, secret_enc, updated_at)
		VALUES ($1, $2, FALSE, 0, NULL, $3)
		ON CONFLICT (key) DO UPDATE
			SET value_text = EXCLUDED.value_text, is_secret = FALSE, secret_ver = 0,
			    secret_enc = NULL, updated_at = $3
	`, key, value, now); err != nil {
		return fmt.Errorf("settings.Set(%s): upsert: %w", key, err)
	}
	b.ops = append(b.ops, settingsWriteOp{key: key, value: value})
	return nil
}

func (b *settingsWriteBatch) Delete(ctx context.Context, key string) error {
	if b.tx == nil {
		b.ops = append(b.ops, settingsWriteOp{key: key, isDelete: true})
		return nil
	}
	if _, err := b.tx.Exec(ctx, `DELETE FROM system_settings WHERE key = $1`, key); err != nil {
		return fmt.Errorf("settings.Delete(%s): %w", key, err)
	}
	b.ops = append(b.ops, settingsWriteOp{key: key, isDelete: true})
	return nil
}

// withWriteBatch executes multi-key secret + metadata writes atomically inside a single transaction
// and emits exactly one change notification after commit, eliminating split-brain hot-reload races.
func (s *Store) withWriteBatch(ctx context.Context, primaryNotifyKey string, fn func(b *settingsWriteBatch) error) error {
	if s.db == nil {
		batch := &settingsWriteBatch{store: s}
		if err := fn(batch); err != nil {
			return err
		}
		prepared := make(map[string]*memEntry, len(batch.ops))
		touched := make([]string, 0, len(batch.ops))
		for _, op := range batch.ops {
			touched = append(touched, op.key)
			if op.isDelete {
				prepared[op.key] = nil
				continue
			}
			var ent memEntry
			if op.isSecret {
				ent.isSecret = true
				if s.keyring != nil {
					ver, enc, err := s.keyring.Encrypt([]byte(op.value))
					if err != nil {
						return fmt.Errorf("settings.Set(%s): encrypt: %w", op.key, err)
					}
					ent.secretVer = ver
					ent.secretEnc = enc
				} else {
					ent.secretEnc = []byte(op.value)
				}
			} else {
				ent.valueText = op.value
			}
			entCopy := ent
			prepared[op.key] = &entCopy
		}
		s.memMu.Lock()
		if s.mem == nil {
			s.mem = make(map[string]memEntry)
		}
		for k, ent := range prepared {
			if ent == nil {
				delete(s.mem, k)
			} else {
				s.mem[k] = *ent
			}
		}
		s.memMu.Unlock()
		s.notifyChange(primaryNotifyKey, touched...)
		return nil
	}

	tx, err := s.db.BeginWrite(ctx)
	if err != nil {
		return fmt.Errorf("settings.withWriteBatch(%s): begin tx: %w", primaryNotifyKey, err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	batch := &settingsWriteBatch{store: s, tx: tx}
	if err := fn(batch); err != nil {
		return err
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("settings.withWriteBatch(%s): commit tx: %w", primaryNotifyKey, err)
	}
	touched := make([]string, 0, len(batch.ops))
	for _, op := range batch.ops {
		touched = append(touched, op.key)
	}
	s.notifyChange(primaryNotifyKey, touched...)
	return nil
}

func (s *Store) Set(ctx context.Context, key, value string, isSecret bool) error {
	if s.db == nil {
		var ent memEntry
		if isSecret {
			ent.isSecret = true
			if s.keyring != nil {
				ver, enc, err := s.keyring.Encrypt([]byte(value))
				if err != nil {
					return fmt.Errorf("settings.Set(%s): encrypt: %w", key, err)
				}
				ent.secretVer = ver
				ent.secretEnc = enc
			} else {
				ent.secretEnc = []byte(value)
			}
		} else {
			ent.valueText = value
		}
		s.memMu.Lock()
		if s.mem == nil {
			s.mem = make(map[string]memEntry)
		}
		s.mem[key] = ent
		s.memMu.Unlock()
		s.notifyChange(key)
		return nil
	}

	now := dbx.NowUTC()
	if isSecret {
		ver, enc, err := s.keyring.Encrypt([]byte(value))
		if err != nil {
			return fmt.Errorf("settings.Set(%s): encrypt: %w", key, err)
		}
		_, err = s.db.Exec(ctx, `
			INSERT INTO system_settings (key, value_text, is_secret, secret_ver, secret_enc, updated_at)
			VALUES ($1, '', TRUE, $2, $3, $4)
			ON CONFLICT (key) DO UPDATE
				SET value_text = '', is_secret = TRUE, secret_ver = EXCLUDED.secret_ver,
				    secret_enc = EXCLUDED.secret_enc, updated_at = $4
		`, key, ver, enc, now)
		if err != nil {
			return fmt.Errorf("settings.Set(%s): upsert secret: %w", key, err)
		}
		s.putDBCache(key, value, true)
		s.notifyChange(key)
		return nil
	}
	_, err := s.db.Exec(ctx, `
		INSERT INTO system_settings (key, value_text, is_secret, secret_ver, secret_enc, updated_at)
		VALUES ($1, $2, FALSE, 0, NULL, $3)
		ON CONFLICT (key) DO UPDATE
			SET value_text = EXCLUDED.value_text, is_secret = FALSE, secret_ver = 0,
			    secret_enc = NULL, updated_at = $3
	`, key, value, now)
	if err != nil {
		return fmt.Errorf("settings.Set(%s): upsert: %w", key, err)
	}
	s.putDBCache(key, value, true)
	s.notifyChange(key)
	return nil
}

// Delete removes a key from system_settings so configuration falls back to .env defaults.
func (s *Store) Delete(ctx context.Context, key string) error {
	if s.db == nil {
		s.memMu.Lock()
		delete(s.mem, key)
		s.memMu.Unlock()
		s.notifyChange(key)
		return nil
	}
	if _, err := s.db.Exec(ctx, `DELETE FROM system_settings WHERE key = $1`, key); err != nil {
		return fmt.Errorf("settings.Delete(%s): %w", key, err)
	}
	s.putDBCache(key, "", false)
	s.notifyChange(key)
	return nil
}

func (s *Store) GetAIConfig(ctx context.Context) (*AIConfig, error) {
	out := &AIConfig{
		BaseURL:            s.cfg.AIBaseURL,
		APIKey:             s.cfg.AIAPIKey,
		ChatModel:          s.cfg.AIChatModel,
		ClassifyModel:      s.cfg.AIClassifyModel,
		UserAgent:          s.cfg.AIUserAgent,
		EmbeddingBaseURL:   s.cfg.AIEmbeddingBaseURL,
		EmbeddingAPIKey:    s.cfg.AIEmbeddingAPIKey,
		EmbeddingModel:     s.cfg.AIEmbeddingModel,
		EmbeddingUserAgent: s.cfg.AIEmbeddingUserAgent,
		JevEnabled:         s.cfg.AIJevEnabled,
		JevBaseURL:         s.cfg.AIJevBaseURL,
		JevAPIKey:          s.cfg.AIJevAPIKey,
		JevModel:           s.cfg.AIJevModel,
	}
	if out.JevBaseURL == "" {
		out.JevBaseURL = "https://api.typesafe.ai/v1"
	}
	if out.JevModel == "" {
		out.JevModel = "jev-latest"
	}
	if v, ok, err := s.Get(ctx, "ai_base_url"); err == nil && ok && v != "" {
		out.BaseURL = strings.TrimRight(v, "/")
	}
	if v, ok, err := s.Get(ctx, "ai_api_key"); err == nil && ok {
		out.APIKey = v
	}
	if v, ok, err := s.Get(ctx, "ai_chat_model"); err == nil && ok && v != "" {
		out.ChatModel = v
	}
	if v, ok, err := s.Get(ctx, "ai_classify_model"); err == nil && ok && v != "" {
		out.ClassifyModel = v
	}
	if v, ok, err := s.Get(ctx, "ai_user_agent"); err == nil && ok && v != "" {
		out.UserAgent = v
	}
	if v, ok, err := s.Get(ctx, "ai_embedding_base_url"); err == nil && ok && v != "" {
		out.EmbeddingBaseURL = strings.TrimRight(v, "/")
	}
	if v, ok, err := s.Get(ctx, "ai_embedding_api_key"); err == nil && ok {
		out.EmbeddingAPIKey = v
	}
	if v, ok, err := s.Get(ctx, "ai_embedding_model"); err == nil && ok && v != "" {
		out.EmbeddingModel = v
	}
	if v, ok, err := s.Get(ctx, "ai_embedding_user_agent"); err == nil && ok && v != "" {
		out.EmbeddingUserAgent = v
	}
	if v, ok, err := s.Get(ctx, "ai_jev_enabled"); err == nil && ok {
		out.JevEnabled = strings.EqualFold(strings.TrimSpace(v), "true") || strings.TrimSpace(v) == "1"
	}
	if v, ok, err := s.Get(ctx, "ai_jev_base_url"); err == nil && ok && v != "" {
		out.JevBaseURL = strings.TrimRight(v, "/")
	}
	if v, ok, err := s.Get(ctx, "ai_jev_api_key"); err == nil && ok {
		out.JevAPIKey = v
	}
	if v, ok, err := s.Get(ctx, "ai_jev_model"); err == nil && ok && v != "" {
		out.JevModel = v
	}
	if v, ok, err := s.Get(ctx, "ai_daily_chat_limit"); err == nil && ok {
		if n, convErr := strconv.Atoi(strings.TrimSpace(v)); convErr == nil && n >= 0 {
			out.DailyChatLimit = n
		}
	}
	if v, ok, err := s.Get(ctx, "ai_daily_classify_limit"); err == nil && ok {
		if n, convErr := strconv.Atoi(strings.TrimSpace(v)); convErr == nil && n >= 0 {
			out.DailyClassifyLimit = n
		}
	}
	out.HasAPIKey = out.APIKey != ""
	out.HasEmbeddingAPIKey = out.EmbeddingAPIKey != ""
	out.HasJevAPIKey = out.JevAPIKey != ""
	return out, nil
}

func (s *Store) setOrDeleteStringOverride(ctx context.Context, key, val string) error {
	if val == "" {
		return s.Delete(ctx, key)
	}
	return s.Set(ctx, key, val, false)
}

func normalizeSettingsOrigin(rawURL string) (string, error) {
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

func SameEndpointOrigin(rawA, rawB string) bool {
	return sameSettingsEndpointOrigin(rawA, rawB)
}

func sameSettingsEndpointOrigin(rawA, rawB string) bool {
	origA, errA := normalizeSettingsOrigin(rawA)
	origB, errB := normalizeSettingsOrigin(rawB)
	if errA != nil || errB != nil {
		return false
	}
	return origA == origB
}

func validateSettingsEndpointURL(ctx context.Context, rawURL string, allowPrivate bool) error {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil || u.Hostname() == "" || (strings.ToLower(u.Scheme) != "http" && strings.ToLower(u.Scheme) != "https") {
		return fmt.Errorf("%w: invalid endpoint URL", netguard.ErrInvalidTarget)
	}
	if u.User != nil {
		return fmt.Errorf("%w: URL userinfo is not allowed", netguard.ErrInvalidTarget)
	}
	if _, err := netguard.ValidateEndpointURL(ctx, rawURL, false, allowPrivate); err != nil {
		if errors.Is(err, netguard.ErrBlockedAddress) || errors.Is(err, netguard.ErrInvalidTarget) {
			return err
		}
		var dnsErr *net.DNSError
		if !errors.As(err, &dnsErr) {
			return err
		}
	}
	return nil
}

func (s *Store) allowAIPrivateEndpoints() bool {
	if s == nil || s.cfg == nil {
		return true
	}
	if s.cfg.IsCloud() {
		return false
	}
	if s.cfg.DeploymentMode == "self_hosted" {
		return s.cfg.AIAllowPrivateEndpoints
	}
	return true
}

func (s *Store) allowSMTPPrivateServers() bool {
	if s == nil || s.cfg == nil {
		return true
	}
	if s.cfg.IsCloud() {
		return false
	}
	if s.cfg.DeploymentMode == "self_hosted" {
		return s.cfg.MailAllowPrivateServers
	}
	return true
}

func (s *Store) UpdateAIConfig(ctx context.Context, p AIConfigPatch) (*AIConfig, error) {
	if p.DailyChatLimit != nil && *p.DailyChatLimit < 0 {
		return nil, fmt.Errorf("daily_chat_limit must be >= 0")
	}
	if p.DailyClassifyLimit != nil && *p.DailyClassifyLimit < 0 {
		return nil, fmt.Errorf("daily_classify_limit must be >= 0")
	}

	if !p.ResetToDefaults {
		cur, err := s.GetAIConfig(ctx)
		if err != nil {
			return nil, err
		}
		allowPrivate := s.allowAIPrivateEndpoints()

		if p.BaseURL != nil {
			newBase := strings.TrimRight(strings.TrimSpace(*p.BaseURL), "/")
			if newBase != "" {
				if err := validateSettingsEndpointURL(ctx, newBase, allowPrivate); err != nil {
					return nil, fmt.Errorf("invalid ai base_url: %w", err)
				}
				clearingKey := p.ClearAPIKey || (p.APIKey != nil && strings.TrimSpace(*p.APIKey) == "__clear__")
				hasNewKey := p.APIKey != nil && strings.TrimSpace(*p.APIKey) != "" && strings.TrimSpace(*p.APIKey) != "__clear__"
				_, hasStoredDBKey, _ := s.Get(ctx, "ai_api_key")
				oldBase := strings.TrimRight(strings.TrimSpace(cur.BaseURL), "/")
				if !clearingKey && !hasNewKey && (hasStoredDBKey || cur.HasAPIKey) {
					if oldBase == "" || !sameSettingsEndpointOrigin(oldBase, newBase) {
						return nil, fmt.Errorf("%w: base_url origin changed; please re-enter api_key for the new endpoint", ErrAPIKeyRequiredOnOriginChange)
					}
				}
			}
		}

		if p.EmbeddingBaseURL != nil {
			newEmbBase := strings.TrimRight(strings.TrimSpace(*p.EmbeddingBaseURL), "/")
			if newEmbBase != "" {
				allowEmbPrivate := allowPrivate || s.isApprovedEmbeddingSidecarURL(newEmbBase)
				if err := validateSettingsEndpointURL(ctx, newEmbBase, allowEmbPrivate); err != nil {
					return nil, fmt.Errorf("invalid ai embedding_base_url: %w", err)
				}
				clearingEmbKey := p.ClearEmbeddingAPIKey || (p.EmbeddingAPIKey != nil && strings.TrimSpace(*p.EmbeddingAPIKey) == "__clear__")
				hasNewEmbKey := p.EmbeddingAPIKey != nil && strings.TrimSpace(*p.EmbeddingAPIKey) != "" && strings.TrimSpace(*p.EmbeddingAPIKey) != "__clear__"
				_, hasStoredDBEmbKey, _ := s.Get(ctx, "ai_embedding_api_key")
				oldEmbBase := strings.TrimRight(strings.TrimSpace(cur.EmbeddingBaseURL), "/")
				if !clearingEmbKey && !hasNewEmbKey && (hasStoredDBEmbKey || cur.HasEmbeddingAPIKey) {
					if oldEmbBase == "" || !sameSettingsEndpointOrigin(oldEmbBase, newEmbBase) {
						return nil, fmt.Errorf("%w: embedding_base_url origin changed; please re-enter embedding_api_key for the new endpoint", ErrAPIKeyRequiredOnOriginChange)
					}
				}
			}
		}

		if p.JevBaseURL != nil {
			newJevBase := strings.TrimRight(strings.TrimSpace(*p.JevBaseURL), "/")
			if newJevBase != "" {
				if err := validateSettingsEndpointURL(ctx, newJevBase, allowPrivate); err != nil {
					return nil, fmt.Errorf("invalid ai jev_base_url: %w", err)
				}
				clearingJevKey := p.ClearJevAPIKey || (p.JevAPIKey != nil && strings.TrimSpace(*p.JevAPIKey) == "__clear__")
				hasNewJevKey := p.JevAPIKey != nil && strings.TrimSpace(*p.JevAPIKey) != "" && strings.TrimSpace(*p.JevAPIKey) != "__clear__"
				_, hasStoredDBJevKey, _ := s.Get(ctx, "ai_jev_api_key")
				oldJevBase := strings.TrimRight(strings.TrimSpace(cur.JevBaseURL), "/")
				if !clearingJevKey && !hasNewJevKey && (hasStoredDBJevKey || cur.HasJevAPIKey) {
					if oldJevBase == "" || !sameSettingsEndpointOrigin(oldJevBase, newJevBase) {
						return nil, fmt.Errorf("%w: jev_base_url origin changed; please re-enter jev_api_key for the new endpoint", ErrAPIKeyRequiredOnOriginChange)
					}
				}
			}
		}
	}

	if p.ResetToDefaults {
		for _, k := range []string{
			"ai_base_url", "ai_api_key", "ai_chat_model", "ai_classify_model", "ai_user_agent",
			"ai_embedding_base_url", "ai_embedding_api_key", "ai_embedding_model", "ai_embedding_user_agent",
			"ai_jev_enabled", "ai_jev_base_url", "ai_jev_api_key", "ai_jev_model",
		} {
			if err := s.Delete(ctx, k); err != nil {
				return nil, err
			}
		}
	}

	if p.BaseURL != nil {
		v := strings.TrimRight(strings.TrimSpace(*p.BaseURL), "/")
		if err := s.setOrDeleteStringOverride(ctx, "ai_base_url", v); err != nil {
			return nil, err
		}
	}
	if p.ClearAPIKey || (p.APIKey != nil && strings.TrimSpace(*p.APIKey) == "__clear__") {
		if err := s.Delete(ctx, "ai_api_key"); err != nil {
			return nil, err
		}
	} else if p.APIKey != nil {
		if v := strings.TrimSpace(*p.APIKey); v != "" {
			if err := s.Set(ctx, "ai_api_key", v, true); err != nil {
				return nil, err
			}
		}
	}
	if p.ChatModel != nil {
		if err := s.setOrDeleteStringOverride(ctx, "ai_chat_model", strings.TrimSpace(*p.ChatModel)); err != nil {
			return nil, err
		}
	}
	if p.ClassifyModel != nil {
		if err := s.setOrDeleteStringOverride(ctx, "ai_classify_model", strings.TrimSpace(*p.ClassifyModel)); err != nil {
			return nil, err
		}
	}
	if p.UserAgent != nil {
		if err := s.setOrDeleteStringOverride(ctx, "ai_user_agent", strings.TrimSpace(*p.UserAgent)); err != nil {
			return nil, err
		}
	}
	if p.EmbeddingBaseURL != nil {
		v := strings.TrimRight(strings.TrimSpace(*p.EmbeddingBaseURL), "/")
		if err := s.setOrDeleteStringOverride(ctx, "ai_embedding_base_url", v); err != nil {
			return nil, err
		}
	}
	if p.ClearEmbeddingAPIKey || (p.EmbeddingAPIKey != nil && strings.TrimSpace(*p.EmbeddingAPIKey) == "__clear__") {
		if err := s.Delete(ctx, "ai_embedding_api_key"); err != nil {
			return nil, err
		}
	} else if p.EmbeddingAPIKey != nil {
		if v := strings.TrimSpace(*p.EmbeddingAPIKey); v != "" {
			if err := s.Set(ctx, "ai_embedding_api_key", v, true); err != nil {
				return nil, err
			}
		}
	}
	if p.EmbeddingModel != nil {
		if err := s.setOrDeleteStringOverride(ctx, "ai_embedding_model", strings.TrimSpace(*p.EmbeddingModel)); err != nil {
			return nil, err
		}
	}
	if p.EmbeddingUserAgent != nil {
		if err := s.setOrDeleteStringOverride(ctx, "ai_embedding_user_agent", strings.TrimSpace(*p.EmbeddingUserAgent)); err != nil {
			return nil, err
		}
	}
	if p.JevEnabled != nil {
		val := "false"
		if *p.JevEnabled {
			val = "true"
		}
		if err := s.Set(ctx, "ai_jev_enabled", val, false); err != nil {
			return nil, err
		}
	}
	if p.JevBaseURL != nil {
		v := strings.TrimRight(strings.TrimSpace(*p.JevBaseURL), "/")
		if err := s.setOrDeleteStringOverride(ctx, "ai_jev_base_url", v); err != nil {
			return nil, err
		}
	}
	if p.ClearJevAPIKey || (p.JevAPIKey != nil && strings.TrimSpace(*p.JevAPIKey) == "__clear__") {
		if err := s.Delete(ctx, "ai_jev_api_key"); err != nil {
			return nil, err
		}
	} else if p.JevAPIKey != nil {
		if v := strings.TrimSpace(*p.JevAPIKey); v != "" {
			if err := s.Set(ctx, "ai_jev_api_key", v, true); err != nil {
				return nil, err
			}
		}
	}
	if p.JevModel != nil {
		if err := s.setOrDeleteStringOverride(ctx, "ai_jev_model", strings.TrimSpace(*p.JevModel)); err != nil {
			return nil, err
		}
	}
	if p.DailyChatLimit != nil {
		v := *p.DailyChatLimit
		if v < 0 {
			return nil, fmt.Errorf("daily_chat_limit must be >= 0")
		}
		if err := s.Set(ctx, "ai_daily_chat_limit", strconv.Itoa(v), false); err != nil {
			return nil, err
		}
	}
	if p.DailyClassifyLimit != nil {
		v := *p.DailyClassifyLimit
		if v < 0 {
			return nil, fmt.Errorf("daily_classify_limit must be >= 0")
		}
		if err := s.Set(ctx, "ai_daily_classify_limit", strconv.Itoa(v), false); err != nil {
			return nil, err
		}
	}
	return s.GetAIConfig(ctx)
}

// GetSystemSMTPConfig 优先从 system_settings 读取热配置的系统事务 SMTP，未配置时回退 .env。
func (s *Store) GetSystemSMTPConfig(ctx context.Context) (*SystemSMTPConfig, error) {
	if s == nil {
		return &SystemSMTPConfig{Port: 587, Security: "starttls", Source: "none"}, nil
	}
	rawMeta, okMeta, err := s.Get(ctx, SystemSMTPConfigKey)
	if err != nil {
		return nil, err
	}
	if okMeta && strings.TrimSpace(rawMeta) != "" {
		var meta storedSystemSMTPMeta
		if err := json.Unmarshal([]byte(rawMeta), &meta); err == nil && strings.TrimSpace(meta.Host) != "" {
			pass, okPass, err := s.Get(ctx, SystemSMTPPasswordKey)
			if err != nil {
				return nil, err
			}
			port := meta.Port
			if port <= 0 {
				port = 587
			}
			sec := normalizeSMTPSecurity(meta.Security)
			return &SystemSMTPConfig{
				Host:        strings.TrimSpace(meta.Host),
				Port:        port,
				Username:    strings.TrimSpace(meta.Username),
				Password:    pass,
				HasPassword: okPass && pass != "",
				From:        strings.TrimSpace(meta.From),
				Security:    sec,
				Source:      "database",
			}, nil
		}
	}

	envHost := strings.TrimSpace(s.cfg.SystemSMTPHost)
	if envHost != "" {
		port := s.cfg.SystemSMTPPort
		if port <= 0 {
			port = 587
		}
		return &SystemSMTPConfig{
			Host:        envHost,
			Port:        port,
			Username:    strings.TrimSpace(s.cfg.SystemSMTPUsername),
			Password:    s.cfg.SystemSMTPPassword,
			HasPassword: s.cfg.SystemSMTPPassword != "",
			From:        strings.TrimSpace(s.cfg.SystemSMTPFrom),
			Security:    normalizeSMTPSecurity(s.cfg.SystemSMTPSecurity),
			Source:      "env",
		}, nil
	}

	return &SystemSMTPConfig{
		Port:     587,
		Security: "starttls",
		Source:   "none",
	}, nil
}

// HasSystemSMTP 判断系统事务 SMTP（数据库热配置或 .env）是否已可用。
func (s *Store) HasSystemSMTP(ctx context.Context) bool {
	cfg, err := s.GetSystemSMTPConfig(ctx)
	return err == nil && cfg != nil && strings.TrimSpace(cfg.Host) != ""
}

// IsApprovedEmbeddingSidecarURL reports whether rawURL targets a deployment-approved
// internal embedding sidecar host (AI_EMBEDDING_SIDECAR_HOSTS, default "embedding,ollama")
// on standard HTTP embedding ports (80/443/8080/11434) for site-level embedding config only.
func IsApprovedEmbeddingSidecarURL(rawURL string) bool {
	return matchApprovedEmbeddingSidecarURL(rawURL, os.Getenv("AI_EMBEDDING_SIDECAR_HOSTS"))
}

func (s *Store) isApprovedEmbeddingSidecarURL(rawURL string) bool {
	hosts := ""
	if s != nil && s.cfg != nil {
		hosts = strings.TrimSpace(s.cfg.AIEmbeddingSidecarHosts)
	}
	if hosts == "" {
		hosts = os.Getenv("AI_EMBEDDING_SIDECAR_HOSTS")
	}
	return matchApprovedEmbeddingSidecarURL(rawURL, hosts)
}

func matchApprovedEmbeddingSidecarURL(rawURL, configuredHosts string) bool {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil || u.User != nil {
		return false
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme != "http" && scheme != "https" {
		return false
	}
	portStr := u.Port()
	if portStr == "" {
		if scheme == "https" {
			portStr = "443"
		} else {
			portStr = "80"
		}
	}
	if portStr != "80" && portStr != "443" && portStr != "8080" && portStr != "11434" {
		return false
	}
	h := strings.ToLower(strings.TrimSuffix(strings.TrimSpace(u.Hostname()), "."))
	if h == "" {
		return false
	}
	raw := strings.TrimSpace(configuredHosts)
	if raw == "" {
		raw = "embedding,ollama"
	}
	for _, item := range strings.Split(raw, ",") {
		if cand := strings.ToLower(strings.TrimSuffix(strings.TrimSpace(item), ".")); cand != "" && cand == h {
			return true
		}
	}
	return false
}

// IsApprovedSidecarSMTPTarget reports whether host:port targets a deployment-approved
// mailserver sidecar submission endpoint (MAILSERVER_SIDECAR_HOSTS, default "stalwart", ports 465/587).
func IsApprovedSidecarSMTPTarget(host string, port int) bool {
	return matchApprovedSidecarSMTPTarget(host, port, os.Getenv("MAILSERVER_SIDECAR_HOSTS"))
}

func (s *Store) isApprovedSidecarSMTPTarget(host string, port int) bool {
	hosts := ""
	if s != nil && s.cfg != nil {
		hosts = strings.TrimSpace(s.cfg.MailserverSidecarHosts)
	}
	if hosts == "" {
		hosts = os.Getenv("MAILSERVER_SIDECAR_HOSTS")
	}
	return matchApprovedSidecarSMTPTarget(host, port, hosts)
}

func matchApprovedSidecarSMTPTarget(host string, port int, configuredHosts string) bool {
	if port != 465 && port != 587 {
		return false
	}
	h := strings.ToLower(strings.TrimSuffix(strings.TrimSpace(host), "."))
	if h == "" {
		return false
	}
	raw := strings.TrimSpace(configuredHosts)
	if raw == "" {
		raw = "stalwart"
	}
	for _, item := range strings.Split(raw, ",") {
		if cand := strings.ToLower(strings.TrimSuffix(strings.TrimSpace(item), ".")); cand != "" && cand == h {
			return true
		}
	}
	return false
}

// SaveSystemSMTPConfig 保存管理后台热配置的系统事务 SMTP：
// - host 为空时清除数据库热覆盖（回退至 .env）；
// - 留空密码且未显式 ClearPassword 时：若 host 未变则保留原加密密码，若 host 发生变化则拒绝保存，严防旧凭据外泄至第三方服务器。
func (s *Store) SaveSystemSMTPConfig(ctx context.Context, in SystemSMTPConfigInput) (*SystemSMTPConfig, error) {
	host := strings.TrimSpace(in.Host)
	if host == "" {
		if err := s.Delete(ctx, SystemSMTPConfigKey); err != nil {
			return nil, err
		}
		if err := s.Delete(ctx, SystemSMTPPasswordKey); err != nil {
			return nil, err
		}
		return s.GetSystemSMTPConfig(ctx)
	}
	if strings.ContainsAny(host, " \t\r\n\x00/\\") {
		return nil, fmt.Errorf("%w: invalid smtp host %q", ErrInvalidSystemSMTPConfig, host)
	}
	port := in.Port
	if port == 0 {
		port = 587
	}
	if port < 1 || port > 65535 {
		return nil, fmt.Errorf("%w: invalid smtp port %d", ErrInvalidSystemSMTPConfig, port)
	}
	allowPrivate := s.allowSMTPPrivateServers() || s.isApprovedSidecarSMTPTarget(host, port)
	if err := netguard.ValidateHostPort(ctx, host, port, allowPrivate); err != nil {
		if errors.Is(err, netguard.ErrBlockedAddress) || errors.Is(err, netguard.ErrInvalidTarget) {
			return nil, fmt.Errorf("%w: %v", ErrInvalidSystemSMTPConfig, err)
		}
		var dnsErr *net.DNSError
		if !errors.As(err, &dnsErr) {
			return nil, fmt.Errorf("%w: %v", ErrInvalidSystemSMTPConfig, err)
		}
	}

	username := strings.TrimSpace(in.Username)
	from := strings.TrimSpace(in.From)
	if strings.ContainsAny(username, "\r\n\x00") || strings.ContainsAny(from, "\r\n\x00") {
		return nil, fmt.Errorf("%w: header control characters are not allowed", ErrInvalidSystemSMTPConfig)
	}
	if from != "" {
		if _, err := mail.ParseAddress(from); err != nil {
			return nil, fmt.Errorf("%w: invalid from address %q", ErrInvalidSystemSMTPConfig, from)
		}
	}
	sec, ok := validateSMTPSecurity(in.Security)
	if !ok {
		return nil, fmt.Errorf("%w: unsupported security %q (expected starttls|tls|none)", ErrInvalidSystemSMTPConfig, in.Security)
	}

	cur, err := s.GetSystemSMTPConfig(ctx)
	if err != nil {
		return nil, err
	}

	if in.Password == "" && !in.ClearPassword {
		// 密码留空：若此前已有配置且 host 发生变更，必须报错拒绝，防止旧密码被发往新主机外泄！
		if cur.Host != "" && !strings.EqualFold(cur.Host, host) {
			return nil, ErrSMTPPasswordRequiredOnHostChange
		}
		if cur.Host == "" && username != "" {
			return nil, fmt.Errorf("%w: smtp password is required when username is set", ErrInvalidSystemSMTPConfig)
		}
	}

	metaBytes, err := json.Marshal(storedSystemSMTPMeta{
		Host:     host,
		Port:     port,
		Username: username,
		From:     from,
		Security: sec,
	})
	if err != nil {
		return nil, err
	}
	if err := s.withWriteBatch(ctx, SystemSMTPConfigKey, func(b *settingsWriteBatch) error {
		switch {
		case in.Password != "":
			if err := b.Set(ctx, SystemSMTPPasswordKey, in.Password, true); err != nil {
				return err
			}
		case in.ClearPassword:
			if err := b.Delete(ctx, SystemSMTPPasswordKey); err != nil {
				return err
			}
		case cur.Source == "env" && cur.Password != "":
			// 若原配置来自 .env 且 host 未变，将原密码加密迁入 system_settings 保持一致
			if err := b.Set(ctx, SystemSMTPPasswordKey, cur.Password, true); err != nil {
				return err
			}
		}
		return b.Set(ctx, SystemSMTPConfigKey, string(metaBytes), false)
	}); err != nil {
		return nil, err
	}
	return s.GetSystemSMTPConfig(ctx)
}

func normalizeSMTPSecurity(raw string) string {
	s, ok := validateSMTPSecurity(raw)
	if !ok {
		return "starttls"
	}
	return s
}

func validateSMTPSecurity(raw string) (string, bool) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "", "starttls":
		return "starttls", true
	case "tls", "ssl":
		return "tls", true
	case "none":
		return "none", true
	default:
		return "", false
	}
}

// MaskEndpointSecretURL 脱敏含敏感路径段或凭据的 URL（如 Webhook / Sentry DSN），仅保留协议、域名与末位标识。
func MaskEndpointSecretURL(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	u, err := url.Parse(raw)
	if err != nil || u.Scheme == "" || u.Host == "" {
		if len(raw) <= 8 {
			return "****"
		}
		return raw[:4] + "****" + raw[len(raw)-4:]
	}
	base := strings.ToLower(u.Scheme) + "://"
	if u.User != nil {
		uname := u.User.Username()
		if len(uname) > 6 {
			base += uname[:4] + "****@"
		} else {
			base += "****@"
		}
	}
	base += u.Host
	if u.User != nil {
		// Sentry DSN 类 URL 的密钥位于 userinfo，保留项目路径以便运维核对
		return base + u.EscapedPath()
	}
	trimmedPath := strings.Trim(u.EscapedPath(), "/")
	if trimmedPath == "" {
		if u.RawQuery != "" {
			return base + "/?****"
		}
		return base
	}
	segs := strings.Split(trimmedPath, "/")
	last := segs[len(segs)-1]
	maskedLast := "****"
	if len(last) > 6 {
		maskedLast = "****" + last[len(last)-4:]
	}
	if len(segs) == 1 {
		out := base + "/" + maskedLast
		if u.RawQuery != "" {
			out += "?****"
		}
		return out
	}
	out := base + "/.../" + maskedLast
	if u.RawQuery != "" {
		out += "?****"
	}
	return out
}

// GetSecurityAlertConfig 读取安全高危事件异步告警配置（加密存储的 JSON Webhook、管理员告警邮箱与显式开关）。
func (s *Store) GetSecurityAlertConfig(ctx context.Context) (*SecurityAlertConfig, error) {
	if s == nil {
		return &SecurityAlertConfig{}, nil
	}
	webhookURL, _, err := s.Get(ctx, SecurityAlertWebhookURLKey)
	if err != nil {
		return nil, err
	}
	alertEmail, _, err := s.Get(ctx, SecurityAlertAdminEmailsKey)
	if err != nil {
		return nil, err
	}
	rawEnabled, hasEnabled, err := s.Get(ctx, SecurityAlertEnabledKey)
	if err != nil {
		return nil, err
	}
	webhookURL = strings.TrimSpace(webhookURL)
	alertEmail = strings.TrimSpace(alertEmail)
	enabled := webhookURL != "" || alertEmail != ""
	if hasEnabled && strings.TrimSpace(rawEnabled) != "" {
		if parsed, perr := strconv.ParseBool(strings.TrimSpace(rawEnabled)); perr == nil {
			enabled = parsed
		}
	}
	return &SecurityAlertConfig{
		WebhookURL:        webhookURL,
		WebhookURLMasked:  MaskEndpointSecretURL(webhookURL),
		WebhookConfigured: webhookURL != "",
		AlertEmail:        alertEmail,
		Enabled:           enabled,
	}, nil
}

// SaveSecurityAlertConfig 校验并加密持久化安全高危事件告警配置：
// - WebhookURL 以 is_secret=true (AES-256-GCM) 加密落库；
// - 当 WebhookURL 为空且 ClearWebhookURL=false 时保留库内既有加密 Webhook，方便仅切换开关或修改告警邮箱。
func (s *Store) SaveSecurityAlertConfig(ctx context.Context, in SecurityAlertConfig) (*SecurityAlertConfig, error) {
	webhookURL := strings.TrimSpace(in.WebhookURL)
	if webhookURL != "" && !in.ClearWebhookURL {
		allowPrivate := s.cfg == nil || !s.cfg.IsCloud()
		if err := validateSettingsEndpointURL(ctx, webhookURL, allowPrivate); err != nil {
			return nil, fmt.Errorf("invalid security_alert_webhook_url: %w", err)
		}
	}
	alertEmail := strings.TrimSpace(in.AlertEmail)
	if alertEmail != "" {
		for _, part := range strings.Split(alertEmail, ",") {
			addr := strings.TrimSpace(part)
			if addr == "" {
				continue
			}
			if _, err := mail.ParseAddress(addr); err != nil {
				return nil, fmt.Errorf("invalid alert email %q: %w", addr, err)
			}
		}
	}

	var existingWebhook string
	if !in.ClearWebhookURL && webhookURL == "" {
		if existing, ok, err := s.Get(ctx, SecurityAlertWebhookURLKey); err == nil && ok {
			existingWebhook = strings.TrimSpace(existing)
		}
	}
	if err := s.withWriteBatch(ctx, SecurityAlertEnabledKey, func(b *settingsWriteBatch) error {
		switch {
		case in.ClearWebhookURL:
			if err := b.Delete(ctx, SecurityAlertWebhookURLKey); err != nil {
				return err
			}
		case webhookURL != "":
			if err := b.Set(ctx, SecurityAlertWebhookURLKey, webhookURL, true); err != nil {
				return err
			}
		case existingWebhook != "":
			// Preserve existing webhook when omitted; upgrade legacy plaintext row to encrypted if present.
			if err := b.Set(ctx, SecurityAlertWebhookURLKey, existingWebhook, true); err != nil {
				return err
			}
		}
		if alertEmail == "" {
			if err := b.Delete(ctx, SecurityAlertAdminEmailsKey); err != nil {
				return err
			}
		} else {
			if err := b.Set(ctx, SecurityAlertAdminEmailsKey, alertEmail, false); err != nil {
				return err
			}
		}
		return b.Set(ctx, SecurityAlertEnabledKey, strconv.FormatBool(in.Enabled), false)
	}); err != nil {
		return nil, err
	}
	return s.GetSecurityAlertConfig(ctx)
}

func (s *Store) GetPrivacyConfig(ctx context.Context) (*privacy.Config, error) {
	raw, ok, err := s.Get(ctx, PrivacyConfigKey)
	if err != nil {
		return nil, err
	}
	if !ok || strings.TrimSpace(raw) == "" {
		return privacy.DefaultConfig(), nil
	}
	var loaded privacy.Config
	if err := json.Unmarshal([]byte(raw), &loaded); err != nil {
		return privacy.DefaultConfig(), nil
	}
	norm, err := privacy.NormalizeAndValidate(&loaded)
	if err != nil {
		return privacy.DefaultConfig(), nil
	}
	return norm, nil
}

func (s *Store) SavePrivacyConfig(ctx context.Context, cfg *privacy.Config) (*privacy.Config, error) {
	norm, err := privacy.NormalizeAndValidate(cfg)
	if err != nil {
		return nil, err
	}
	raw, err := json.Marshal(norm)
	if err != nil {
		return nil, fmt.Errorf("settings.SavePrivacyConfig: marshal: %w", err)
	}
	if err := s.Set(ctx, PrivacyConfigKey, string(raw), false); err != nil {
		return nil, err
	}
	return norm, nil
}

func (s *Store) PatchPrivacyConfig(ctx context.Context, patch privacy.ConfigPatch) (*privacy.Config, error) {
	cur, err := s.GetPrivacyConfig(ctx)
	if err != nil {
		return nil, err
	}
	merged := privacy.ApplyPatch(cur, patch)
	return s.SavePrivacyConfig(ctx, merged)
}

// EnsureVAPID 优先使用 system_settings 中已持久化的 VAPID 密钥对与 Subject，防止修改或精简 .env 导致全站既有 Web Push 订阅失效；
// 仅当数据库尚未初始化 VAPID 密钥时，才采纳 .env 配置或调用 gen() 生成并持久化落库。
func (s *Store) EnsureVAPID(ctx context.Context, gen func() (priv, pub string, err error)) (*VAPIDConfig, error) {
	subject := strings.TrimSpace(s.cfg.VAPIDSubject)
	if subject == "" {
		subject = "mailto:postmaster@bryfo.local"
	}
	if storedSub, okSub, err := s.Get(ctx, "vapid_subject"); err == nil && okSub && strings.TrimSpace(storedSub) != "" {
		subject = strings.TrimSpace(storedSub)
	}

	pub, okPub, err := s.Get(ctx, "vapid_public_key")
	if err != nil {
		return nil, err
	}
	priv, okPriv, err := s.Get(ctx, "vapid_private_key")
	if err != nil {
		return nil, err
	}
	if okPub && okPriv && strings.TrimSpace(pub) != "" && strings.TrimSpace(priv) != "" {
		if _, okSub, _ := s.Get(ctx, "vapid_subject"); !okSub {
			_ = s.Set(ctx, "vapid_subject", subject, false)
		}
		return &VAPIDConfig{
			PublicKey:  strings.TrimSpace(pub),
			PrivateKey: strings.TrimSpace(priv),
			Subject:    subject,
		}, nil
	}

	if envPub, envPriv := strings.TrimSpace(s.cfg.VAPIDPublicKey), strings.TrimSpace(s.cfg.VAPIDPrivateKey); envPub != "" && envPriv != "" {
		if err := s.Set(ctx, "vapid_public_key", envPub, false); err != nil {
			return nil, err
		}
		if err := s.Set(ctx, "vapid_private_key", envPriv, true); err != nil {
			return nil, err
		}
		if err := s.Set(ctx, "vapid_subject", subject, false); err != nil {
			return nil, err
		}
		return &VAPIDConfig{
			PublicKey:  envPub,
			PrivateKey: envPriv,
			Subject:    subject,
		}, nil
	}

	newPriv, newPub, err := gen()
	if err != nil {
		return nil, fmt.Errorf("settings.EnsureVAPID: generate keys: %w", err)
	}
	if err := s.Set(ctx, "vapid_public_key", newPub, false); err != nil {
		return nil, err
	}
	if err := s.Set(ctx, "vapid_private_key", newPriv, true); err != nil {
		return nil, err
	}
	if err := s.Set(ctx, "vapid_subject", subject, false); err != nil {
		return nil, err
	}
	return &VAPIDConfig{PublicKey: newPub, PrivateKey: newPriv, Subject: subject}, nil
}

type storedOIDCMeta struct {
	Enabled      bool   `json:"enabled"`
	AutoRegister bool   `json:"auto_register"`
	ProviderName string `json:"provider_name"`
	IssuerURL    string `json:"issuer_url"`
	ClientID     string `json:"client_id"`
}

func (s *Store) defaultOIDCSeed() OIDCSeed {
	if s == nil || s.cfg == nil {
		return OIDCSeed{ProviderName: "SSO"}
	}
	return OIDCSeed{
		Enabled:      s.cfg.OIDCEnabled,
		AutoRegister: s.cfg.OIDCAutoRegister,
		ProviderName: s.cfg.OIDCProviderName,
		IssuerURL:    s.cfg.OIDCIssuerURL,
		ClientID:     s.cfg.OIDCClientID,
		ClientSecret: s.cfg.OIDCClientSecret,
	}
}

func (s *Store) ResolveOIDCConfig(ctx context.Context, seed OIDCSeed) (OIDCConfig, error) {
	if seed == (OIDCSeed{}) {
		seed = s.defaultOIDCSeed()
	}
	if s != nil {
		rawMeta, okMeta, err := s.Get(ctx, OIDCConfigKey)
		if err != nil {
			return OIDCConfig{}, err
		}
		if okMeta && strings.TrimSpace(rawMeta) != "" {
			var meta storedOIDCMeta
			if err := json.Unmarshal([]byte(rawMeta), &meta); err == nil {
				sec, okSec, err := s.Get(ctx, OIDCClientSecretKey)
				if err != nil {
					return OIDCConfig{}, err
				}
				provName := strings.TrimSpace(meta.ProviderName)
				if provName == "" {
					provName = "SSO"
				}
				return OIDCConfig{
					Enabled:      meta.Enabled,
					AutoRegister: meta.AutoRegister,
					ProviderName: provName,
					IssuerURL:    strings.TrimRight(strings.TrimSpace(meta.IssuerURL), "/"),
					ClientID:     strings.TrimSpace(meta.ClientID),
					ClientSecret: sec,
					SecretSet:    okSec && sec != "",
					Source:       "database",
				}, nil
			}
		}
	}

	provName := strings.TrimSpace(seed.ProviderName)
	if provName == "" {
		provName = "SSO"
	}
	issuer := strings.TrimRight(strings.TrimSpace(seed.IssuerURL), "/")
	clientID := strings.TrimSpace(seed.ClientID)
	clientSec := strings.TrimSpace(seed.ClientSecret)
	source := "none"
	if seed.Enabled || issuer != "" || clientID != "" || clientSec != "" {
		source = "env"
	}
	return OIDCConfig{
		Enabled:      seed.Enabled,
		AutoRegister: seed.AutoRegister,
		ProviderName: provName,
		IssuerURL:    issuer,
		ClientID:     clientID,
		ClientSecret: clientSec,
		SecretSet:    clientSec != "",
		Source:       source,
	}, nil
}

func (s *Store) SaveOIDCConfig(ctx context.Context, upd OIDCConfig, clearSecret bool, allowPrivate bool) error {
	if s == nil {
		return fmt.Errorf("settings.SaveOIDCConfig: nil store")
	}
	issuer := strings.TrimRight(strings.TrimSpace(upd.IssuerURL), "/")
	clientID := strings.TrimSpace(upd.ClientID)
	provName := strings.TrimSpace(upd.ProviderName)
	if provName == "" {
		provName = "SSO"
	}
	newSec := strings.TrimSpace(upd.ClientSecret)

	cur, err := s.ResolveOIDCConfig(ctx, s.defaultOIDCSeed())
	if err != nil {
		return err
	}
	effAllowPrivate := allowPrivate && (s.cfg == nil || !s.cfg.IsCloud())
	if issuer != "" {
		if err := validateSettingsEndpointURL(ctx, issuer, effAllowPrivate); err != nil {
			return fmt.Errorf("invalid oidc issuer_url: %w", err)
		}
		if !clearSecret && newSec == "" && cur.SecretSet {
			oldIssuer := strings.TrimRight(strings.TrimSpace(cur.IssuerURL), "/")
			if oldIssuer == "" || !sameSettingsEndpointOrigin(oldIssuer, issuer) {
				return fmt.Errorf("%w: issuer_url origin changed; please re-enter client_secret", ErrAPIKeyRequiredOnOriginChange)
			}
		}
	}
	hasSecretAfter := newSec != "" || (!clearSecret && cur.SecretSet)
	if upd.Enabled {
		if issuer == "" || clientID == "" {
			return fmt.Errorf("oidc issuer_url and client_id are required when oidc is enabled")
		}
		if !hasSecretAfter {
			return fmt.Errorf("oidc client_secret is required when oidc is enabled")
		}
	}

	rawMeta, err := json.Marshal(storedOIDCMeta{
		Enabled:      upd.Enabled,
		AutoRegister: upd.AutoRegister,
		ProviderName: provName,
		IssuerURL:    issuer,
		ClientID:     clientID,
	})
	if err != nil {
		return err
	}
	return s.withWriteBatch(ctx, OIDCConfigKey, func(b *settingsWriteBatch) error {
		switch {
		case clearSecret:
			if err := b.Delete(ctx, OIDCClientSecretKey); err != nil {
				return err
			}
		case newSec != "":
			if err := b.Set(ctx, OIDCClientSecretKey, newSec, true); err != nil {
				return err
			}
		case cur.Source == "env" && cur.ClientSecret != "":
			if err := b.Set(ctx, OIDCClientSecretKey, cur.ClientSecret, true); err != nil {
				return err
			}
		}
		return b.Set(ctx, OIDCConfigKey, string(rawMeta), false)
	})
}

type storedMailOAuthMeta struct {
	GoogleClientID    string `json:"google_client_id"`
	MicrosoftClientID string `json:"microsoft_client_id"`
}

func (s *Store) defaultMailOAuthSeed() MailOAuthSeed {
	if s == nil || s.cfg == nil {
		return MailOAuthSeed{}
	}
	return MailOAuthSeed{
		GoogleClientID:        s.cfg.GoogleOAuthClientID,
		GoogleClientSecret:    s.cfg.GoogleOAuthClientSecret,
		MicrosoftClientID:     s.cfg.MicrosoftOAuthClientID,
		MicrosoftClientSecret: s.cfg.MicrosoftOAuthClientSecret,
	}
}

func (s *Store) ResolveMailOAuthConfig(ctx context.Context, seed MailOAuthSeed) (MailOAuthConfig, error) {
	if seed == (MailOAuthSeed{}) {
		seed = s.defaultMailOAuthSeed()
	}
	if s != nil {
		rawMeta, okMeta, err := s.Get(ctx, MailOAuthConfigKey)
		if err != nil {
			return MailOAuthConfig{}, err
		}
		if okMeta && strings.TrimSpace(rawMeta) != "" {
			var meta storedMailOAuthMeta
			if err := json.Unmarshal([]byte(rawMeta), &meta); err == nil {
				gSec, okG, err := s.Get(ctx, GoogleOAuthSecretKey)
				if err != nil {
					return MailOAuthConfig{}, err
				}
				msSec, okMS, err := s.Get(ctx, MSOAuthSecretKey)
				if err != nil {
					return MailOAuthConfig{}, err
				}
				return MailOAuthConfig{
					GoogleClientID:        strings.TrimSpace(meta.GoogleClientID),
					GoogleClientSecret:    gSec,
					GoogleSecretSet:       okG && gSec != "",
					MicrosoftClientID:     strings.TrimSpace(meta.MicrosoftClientID),
					MicrosoftClientSecret: msSec,
					MicrosoftSecretSet:    okMS && msSec != "",
					Source:                "database",
				}, nil
			}
		}
	}

	gID := strings.TrimSpace(seed.GoogleClientID)
	gSec := strings.TrimSpace(seed.GoogleClientSecret)
	msID := strings.TrimSpace(seed.MicrosoftClientID)
	msSec := strings.TrimSpace(seed.MicrosoftClientSecret)
	source := "none"
	if gID != "" || gSec != "" || msID != "" || msSec != "" {
		source = "env"
	}
	return MailOAuthConfig{
		GoogleClientID:        gID,
		GoogleClientSecret:    gSec,
		GoogleSecretSet:       gSec != "",
		MicrosoftClientID:     msID,
		MicrosoftClientSecret: msSec,
		MicrosoftSecretSet:    msSec != "",
		Source:                source,
	}, nil
}

func (s *Store) SaveMailOAuthConfig(ctx context.Context, upd MailOAuthConfig, clearGoogleSecret, clearMicrosoftSecret bool) error {
	if s == nil {
		return fmt.Errorf("settings.SaveMailOAuthConfig: nil store")
	}
	cur, err := s.ResolveMailOAuthConfig(ctx, s.defaultMailOAuthSeed())
	if err != nil {
		return err
	}

	gID := strings.TrimSpace(upd.GoogleClientID)
	gSec := strings.TrimSpace(upd.GoogleClientSecret)
	msID := strings.TrimSpace(upd.MicrosoftClientID)
	msSec := strings.TrimSpace(upd.MicrosoftClientSecret)

	rawMeta, err := json.Marshal(storedMailOAuthMeta{
		GoogleClientID:    gID,
		MicrosoftClientID: msID,
	})
	if err != nil {
		return err
	}
	return s.withWriteBatch(ctx, MailOAuthConfigKey, func(b *settingsWriteBatch) error {
		switch {
		case clearGoogleSecret:
			if err := b.Delete(ctx, GoogleOAuthSecretKey); err != nil {
				return err
			}
		case gSec != "":
			if err := b.Set(ctx, GoogleOAuthSecretKey, gSec, true); err != nil {
				return err
			}
		case cur.Source == "env" && cur.GoogleClientSecret != "":
			if err := b.Set(ctx, GoogleOAuthSecretKey, cur.GoogleClientSecret, true); err != nil {
				return err
			}
		}

		switch {
		case clearMicrosoftSecret:
			if err := b.Delete(ctx, MSOAuthSecretKey); err != nil {
				return err
			}
		case msSec != "":
			if err := b.Set(ctx, MSOAuthSecretKey, msSec, true); err != nil {
				return err
			}
		case cur.Source == "env" && cur.MicrosoftClientSecret != "":
			if err := b.Set(ctx, MSOAuthSecretKey, cur.MicrosoftClientSecret, true); err != nil {
				return err
			}
		}
		return b.Set(ctx, MailOAuthConfigKey, string(rawMeta), false)
	})
}

type storedTurnstileMeta struct {
	SiteKey string `json:"site_key"`
}

func (s *Store) ResolveTurnstileConfig(ctx context.Context, seedSiteKey, seedSecretKey string) (TurnstileConfig, error) {
	if seedSiteKey == "" && seedSecretKey == "" && s != nil && s.cfg != nil {
		seedSiteKey = s.cfg.TurnstileSiteKey
		seedSecretKey = s.cfg.TurnstileSecretKey
	}
	if s != nil {
		rawMeta, okMeta, err := s.Get(ctx, TurnstileConfigKey)
		if err != nil {
			return TurnstileConfig{}, err
		}
		if okMeta && strings.TrimSpace(rawMeta) != "" {
			var meta storedTurnstileMeta
			if err := json.Unmarshal([]byte(rawMeta), &meta); err == nil {
				sec, okSec, err := s.Get(ctx, TurnstileSecretKey)
				if err != nil {
					return TurnstileConfig{}, err
				}
				return TurnstileConfig{
					SiteKey:   strings.TrimSpace(meta.SiteKey),
					SecretKey: sec,
					SecretSet: okSec && sec != "",
					Source:    "database",
				}, nil
			}
		}
	}

	siteKey := strings.TrimSpace(seedSiteKey)
	secretKey := strings.TrimSpace(seedSecretKey)
	source := "none"
	if siteKey != "" || secretKey != "" {
		source = "env"
	}
	return TurnstileConfig{
		SiteKey:   siteKey,
		SecretKey: secretKey,
		SecretSet: secretKey != "",
		Source:    source,
	}, nil
}

func (s *Store) SaveTurnstileConfig(ctx context.Context, siteKey, secretKey string, clearSecret bool) error {
	if s == nil {
		return fmt.Errorf("settings.SaveTurnstileConfig: nil store")
	}
	cur, err := s.ResolveTurnstileConfig(ctx, "", "")
	if err != nil {
		return err
	}
	siteKey = strings.TrimSpace(siteKey)
	secretKey = strings.TrimSpace(secretKey)

	hasSecretAfter := secretKey != "" || (!clearSecret && cur.SecretSet)
	if siteKey != "" && !hasSecretAfter {
		return fmt.Errorf("turnstile secret_key is required when site_key is set")
	}

	rawMeta, err := json.Marshal(storedTurnstileMeta{SiteKey: siteKey})
	if err != nil {
		return err
	}
	return s.withWriteBatch(ctx, TurnstileConfigKey, func(b *settingsWriteBatch) error {
		switch {
		case clearSecret:
			if err := b.Delete(ctx, TurnstileSecretKey); err != nil {
				return err
			}
		case secretKey != "":
			if err := b.Set(ctx, TurnstileSecretKey, secretKey, true); err != nil {
				return err
			}
		case cur.Source == "env" && cur.SecretKey != "":
			if err := b.Set(ctx, TurnstileSecretKey, cur.SecretKey, true); err != nil {
				return err
			}
		}
		return b.Set(ctx, TurnstileConfigKey, string(rawMeta), false)
	})
}

type storedObjectStorageMeta struct {
	Backend                string `json:"backend"`
	S3Endpoint             string `json:"s3_endpoint"`
	S3Bucket               string `json:"s3_bucket"`
	S3Region               string `json:"s3_region"`
	S3AccessKeyID          string `json:"s3_access_key_id"`
	S3ForcePathStyle       bool   `json:"s3_force_path_style"`
	S3PresignDownload      bool   `json:"s3_presign_download"`
	OnDemandThresholdBytes int64  `json:"ondemand_threshold_bytes"`
}

func (s *Store) defaultObjectStorageSeed() ObjectStorageSeed {
	if s == nil || s.cfg == nil {
		return ObjectStorageSeed{Backend: "local", S3Region: "auto"}
	}
	return ObjectStorageSeed{
		Backend:                s.cfg.StorageBackend,
		S3Endpoint:             s.cfg.S3Endpoint,
		S3Bucket:               s.cfg.S3Bucket,
		S3Region:               s.cfg.S3Region,
		S3AccessKeyID:          s.cfg.S3AccessKeyID,
		S3SecretAccessKey:      s.cfg.S3SecretAccessKey,
		S3ForcePathStyle:       s.cfg.S3ForcePathStyle,
		S3PresignDownload:      s.cfg.S3PresignDownload,
		OnDemandThresholdBytes: s.cfg.StorageOnDemandThresholdBytes,
	}
}

func (s *Store) ResolveObjectStorageConfig(ctx context.Context, seed ObjectStorageSeed) (ObjectStorageConfig, error) {
	if seed == (ObjectStorageSeed{}) {
		seed = s.defaultObjectStorageSeed()
	}
	if s != nil {
		rawMeta, okMeta, err := s.Get(ctx, StorageConfigKey)
		if err != nil {
			return ObjectStorageConfig{}, err
		}
		if okMeta && strings.TrimSpace(rawMeta) != "" {
			var meta storedObjectStorageMeta
			if err := json.Unmarshal([]byte(rawMeta), &meta); err == nil {
				sec, okSec, err := s.Get(ctx, S3SecretAccessKeyKey)
				if err != nil {
					return ObjectStorageConfig{}, err
				}
				backend := strings.ToLower(strings.TrimSpace(meta.Backend))
				if backend != "s3" {
					backend = "local"
				}
				region := strings.TrimSpace(meta.S3Region)
				if region == "" {
					region = "auto"
				}
				threshold := meta.OnDemandThresholdBytes
				if threshold < 0 {
					threshold = 0
				}
				return ObjectStorageConfig{
					Backend:                backend,
					S3Endpoint:             strings.TrimRight(strings.TrimSpace(meta.S3Endpoint), "/"),
					S3Bucket:               strings.TrimSpace(meta.S3Bucket),
					S3Region:               region,
					S3AccessKeyID:          strings.TrimSpace(meta.S3AccessKeyID),
					S3SecretAccessKey:      sec,
					S3SecretSet:            okSec && sec != "",
					S3ForcePathStyle:       meta.S3ForcePathStyle,
					S3PresignDownload:      meta.S3PresignDownload,
					OnDemandThresholdBytes: threshold,
					Source:                 "database",
				}, nil
			}
		}
	}

	backend := strings.ToLower(strings.TrimSpace(seed.Backend))
	if backend != "s3" {
		backend = "local"
	}
	region := strings.TrimSpace(seed.S3Region)
	if region == "" {
		region = "auto"
	}
	threshold := seed.OnDemandThresholdBytes
	if threshold < 0 {
		threshold = 0
	}
	sec := strings.TrimSpace(seed.S3SecretAccessKey)
	return ObjectStorageConfig{
		Backend:                backend,
		S3Endpoint:             strings.TrimRight(strings.TrimSpace(seed.S3Endpoint), "/"),
		S3Bucket:               strings.TrimSpace(seed.S3Bucket),
		S3Region:               region,
		S3AccessKeyID:          strings.TrimSpace(seed.S3AccessKeyID),
		S3SecretAccessKey:      sec,
		S3SecretSet:            sec != "",
		S3ForcePathStyle:       seed.S3ForcePathStyle,
		S3PresignDownload:      seed.S3PresignDownload,
		OnDemandThresholdBytes: threshold,
		Source:                 "env",
	}, nil
}

// ResolveOnDemandThresholdBytes reads only the non-secret storage_config metadata row (via in-memory cache)
// so read-only entitlement checks never decrypt s3_secret_access_key.
func (s *Store) ResolveOnDemandThresholdBytes(ctx context.Context, envDefault int64) int64 {
	if envDefault < 0 {
		envDefault = 0
	}
	if s == nil {
		return envDefault
	}
	if ctx == nil {
		ctx = context.Background()
	}
	rawMeta, okMeta, err := s.Get(ctx, StorageConfigKey)
	if err == nil && okMeta && strings.TrimSpace(rawMeta) != "" {
		var meta storedObjectStorageMeta
		if json.Unmarshal([]byte(rawMeta), &meta) == nil {
			if meta.OnDemandThresholdBytes < 0 {
				return 0
			}
			return meta.OnDemandThresholdBytes
		}
	}
	return envDefault
}

func (s *Store) SaveObjectStorageConfig(ctx context.Context, upd ObjectStorageConfig, clearSecret bool, allowPrivate bool) error {
	if s == nil {
		return fmt.Errorf("settings.SaveObjectStorageConfig: nil store")
	}
	backend := strings.ToLower(strings.TrimSpace(upd.Backend))
	if backend == "" {
		backend = "local"
	}
	if backend != "local" && backend != "s3" {
		return fmt.Errorf("invalid storage backend %q (expected local|s3)", upd.Backend)
	}
	if upd.OnDemandThresholdBytes < 0 || upd.OnDemandThresholdBytes > (35<<20) {
		return fmt.Errorf("ondemand_threshold_bytes must be between 0 and %d", 35<<20)
	}

	endpoint := strings.TrimRight(strings.TrimSpace(upd.S3Endpoint), "/")
	bucket := strings.TrimSpace(upd.S3Bucket)
	region := strings.TrimSpace(upd.S3Region)
	if region == "" {
		region = "auto"
	}
	ak := strings.TrimSpace(upd.S3AccessKeyID)
	newSK := strings.TrimSpace(upd.S3SecretAccessKey)

	cur, err := s.ResolveObjectStorageConfig(ctx, s.defaultObjectStorageSeed())
	if err != nil {
		return err
	}
	effAllowPrivate := allowPrivate && (s.cfg == nil || !s.cfg.IsCloud())
	oldEndpoint := strings.TrimRight(strings.TrimSpace(cur.S3Endpoint), "/")
	if endpoint != "" {
		if err := validateSettingsEndpointURL(ctx, endpoint, effAllowPrivate); err != nil {
			return fmt.Errorf("invalid s3_endpoint: %w", err)
		}
		if !clearSecret && newSK == "" && cur.S3SecretSet {
			if oldEndpoint == "" || !sameSettingsEndpointOrigin(oldEndpoint, endpoint) {
				return fmt.Errorf("%w: s3_endpoint origin changed; please re-enter s3_secret_access_key", ErrAPIKeyRequiredOnOriginChange)
			}
		}
	} else if backend == "s3" && oldEndpoint != "" && !clearSecret && newSK == "" && cur.S3SecretSet {
		// Clearing custom s3_endpoint switches AWS SDK v2 to default s3.<region>.amazonaws.com; block reusing old custom secret.
		return fmt.Errorf("%w: s3_endpoint cleared to AWS default; please re-enter s3_secret_access_key", ErrAPIKeyRequiredOnOriginChange)
	}

	hasSKAfter := newSK != "" || (!clearSecret && cur.S3SecretSet)
	if backend == "s3" {
		if bucket == "" {
			return fmt.Errorf("s3_bucket is required when backend is s3")
		}
		if ak == "" || !hasSKAfter {
			return fmt.Errorf("s3_access_key_id and s3_secret_access_key are required when backend is s3")
		}
	}

	rawMeta, err := json.Marshal(storedObjectStorageMeta{
		Backend:                backend,
		S3Endpoint:             endpoint,
		S3Bucket:               bucket,
		S3Region:               region,
		S3AccessKeyID:          ak,
		S3ForcePathStyle:       upd.S3ForcePathStyle,
		S3PresignDownload:      upd.S3PresignDownload,
		OnDemandThresholdBytes: upd.OnDemandThresholdBytes,
	})
	if err != nil {
		return err
	}
	return s.withWriteBatch(ctx, StorageConfigKey, func(b *settingsWriteBatch) error {
		switch {
		case clearSecret:
			if err := b.Delete(ctx, S3SecretAccessKeyKey); err != nil {
				return err
			}
		case newSK != "":
			if err := b.Set(ctx, S3SecretAccessKeyKey, newSK, true); err != nil {
				return err
			}
		case cur.Source == "env" && cur.S3SecretAccessKey != "":
			if err := b.Set(ctx, S3SecretAccessKeyKey, cur.S3SecretAccessKey, true); err != nil {
				return err
			}
		}
		return b.Set(ctx, StorageConfigKey, string(rawMeta), false)
	})
}

type storedObservabilityMeta struct {
	LogLevel                       string `json:"log_level"`
	IDLEActiveWindowMinutes        int    `json:"idle_active_window_minutes"`
	IDLEOfflinePollIntervalMinutes int    `json:"idle_offline_poll_interval_minutes"`
}

func normalizeLogLevel(raw string) (string, bool) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "", "info":
		return "info", true
	case "debug":
		return "debug", true
	case "warn", "warning":
		return "warn", true
	case "error":
		return "error", true
	default:
		return "", false
	}
}

func (s *Store) defaultObservabilitySeed() ObservabilitySeed {
	if s == nil || s.cfg == nil {
		return ObservabilitySeed{
			LogLevel:                       "info",
			IDLEActiveWindowMinutes:        30,
			IDLEOfflinePollIntervalMinutes: 15,
		}
	}
	return ObservabilitySeed{
		LogLevel:                       s.cfg.LogLevel,
		SentryDSN:                      s.cfg.SentryDSN,
		MetricsToken:                   s.cfg.MetricsToken,
		IDLEActiveWindowMinutes:        s.cfg.IDLEActiveWindowMinutes,
		IDLEOfflinePollIntervalMinutes: s.cfg.IDLEOfflinePollIntervalMinutes,
	}
}

func (s *Store) ResolveObservabilityConfig(ctx context.Context, seed ObservabilitySeed) (ObservabilityConfig, error) {
	if seed == (ObservabilitySeed{}) {
		seed = s.defaultObservabilitySeed()
	}
	if s != nil {
		rawMeta, okMeta, err := s.Get(ctx, ObservabilityKey)
		if err != nil {
			return ObservabilityConfig{}, err
		}
		if okMeta && strings.TrimSpace(rawMeta) != "" {
			var meta storedObservabilityMeta
			if err := json.Unmarshal([]byte(rawMeta), &meta); err == nil {
				dsn, okDSN, err := s.Get(ctx, SentryDSNKey)
				if err != nil {
					return ObservabilityConfig{}, err
				}
				tok, okTok, err := s.Get(ctx, MetricsTokenKey)
				if err != nil {
					return ObservabilityConfig{}, err
				}
				lvl, ok := normalizeLogLevel(meta.LogLevel)
				if !ok {
					lvl = "info"
				}
				activeWin := meta.IDLEActiveWindowMinutes
				if activeWin <= 0 {
					activeWin = 30
				}
				pollInt := meta.IDLEOfflinePollIntervalMinutes
				if pollInt <= 0 {
					pollInt = 15
				}
				dsn = strings.TrimSpace(dsn)
				tok = strings.TrimSpace(tok)
				return ObservabilityConfig{
					LogLevel:                       lvl,
					SentryDSN:                      dsn,
					SentryDSNMasked:                MaskEndpointSecretURL(dsn),
					SentryConfigured:               okDSN && dsn != "",
					MetricsToken:                   tok,
					MetricsTokenSet:                okTok && tok != "",
					IDLEActiveWindowMinutes:        activeWin,
					IDLEOfflinePollIntervalMinutes: pollInt,
					Source:                         "database",
				}, nil
			}
		}
	}

	lvl, ok := normalizeLogLevel(seed.LogLevel)
	if !ok {
		lvl = "info"
	}
	activeWin := seed.IDLEActiveWindowMinutes
	if activeWin <= 0 {
		activeWin = 30
	}
	pollInt := seed.IDLEOfflinePollIntervalMinutes
	if pollInt <= 0 {
		pollInt = 15
	}
	dsn := strings.TrimSpace(seed.SentryDSN)
	tok := strings.TrimSpace(seed.MetricsToken)
	return ObservabilityConfig{
		LogLevel:                       lvl,
		SentryDSN:                      dsn,
		SentryDSNMasked:                MaskEndpointSecretURL(dsn),
		SentryConfigured:               dsn != "",
		MetricsToken:                   tok,
		MetricsTokenSet:                tok != "",
		IDLEActiveWindowMinutes:        activeWin,
		IDLEOfflinePollIntervalMinutes: pollInt,
		Source:                         "env",
	}, nil
}

func validateSentryDSNURL(ctx context.Context, rawDSN string, allowPrivate bool) error {
	u, err := url.Parse(strings.TrimSpace(rawDSN))
	if err != nil || u.Hostname() == "" || (strings.ToLower(u.Scheme) != "http" && strings.ToLower(u.Scheme) != "https") {
		return fmt.Errorf("%w: invalid sentry dsn URL", netguard.ErrInvalidTarget)
	}
	// Sentry DSNs carry public/secret project keys in URL userinfo; strip userinfo before netguard host check.
	cleanCopy := *u
	cleanCopy.User = nil
	if _, err := netguard.ValidateEndpointURL(ctx, cleanCopy.String(), false, allowPrivate); err != nil {
		return err
	}
	return nil
}

func (s *Store) SaveObservabilityConfig(ctx context.Context, upd ObservabilityConfig, rotateMetricsToken, clearMetricsToken, clearSentryDSN, allowPrivate bool) (string, error) {
	if s == nil {
		return "", fmt.Errorf("settings.SaveObservabilityConfig: nil store")
	}
	lvl, ok := normalizeLogLevel(upd.LogLevel)
	if !ok {
		return "", fmt.Errorf("invalid log_level %q (expected debug|info|warn|error)", upd.LogLevel)
	}
	activeWin := upd.IDLEActiveWindowMinutes
	if activeWin == 0 {
		activeWin = 30
	}
	if activeWin < 1 || activeWin > 1440 {
		return "", fmt.Errorf("idle_active_window_minutes must be between 1 and 1440")
	}
	pollInt := upd.IDLEOfflinePollIntervalMinutes
	if pollInt == 0 {
		pollInt = 15
	}
	if pollInt < 1 || pollInt > 1440 {
		return "", fmt.Errorf("idle_offline_poll_interval_minutes must be between 1 and 1440")
	}

	cur, err := s.ResolveObservabilityConfig(ctx, s.defaultObservabilitySeed())
	if err != nil {
		return "", err
	}
	effAllowPrivate := allowPrivate && (s.cfg == nil || !s.cfg.IsCloud())
	newDSN := strings.TrimSpace(upd.SentryDSN)
	if !clearSentryDSN && newDSN != "" {
		if err := validateSentryDSNURL(ctx, newDSN, effAllowPrivate); err != nil {
			return "", fmt.Errorf("invalid sentry_dsn: %w", err)
		}
	}

	var generatedToken string
	if !clearMetricsToken && rotateMetricsToken {
		gen, err := crypto.RandomToken(24)
		if err != nil {
			return "", err
		}
		generatedToken = gen
	}
	newTok := strings.TrimSpace(upd.MetricsToken)

	rawMeta, err := json.Marshal(storedObservabilityMeta{
		LogLevel:                       lvl,
		IDLEActiveWindowMinutes:        activeWin,
		IDLEOfflinePollIntervalMinutes: pollInt,
	})
	if err != nil {
		return "", err
	}
	if err := s.withWriteBatch(ctx, ObservabilityKey, func(b *settingsWriteBatch) error {
		switch {
		case clearSentryDSN:
			if err := b.Delete(ctx, SentryDSNKey); err != nil {
				return err
			}
		case newDSN != "":
			if err := b.Set(ctx, SentryDSNKey, newDSN, true); err != nil {
				return err
			}
		case cur.Source == "env" && cur.SentryDSN != "":
			if err := b.Set(ctx, SentryDSNKey, cur.SentryDSN, true); err != nil {
				return err
			}
		}

		switch {
		case clearMetricsToken:
			if err := b.Delete(ctx, MetricsTokenKey); err != nil {
				return err
			}
		case rotateMetricsToken:
			if err := b.Set(ctx, MetricsTokenKey, generatedToken, true); err != nil {
				return err
			}
		case newTok != "":
			if err := b.Set(ctx, MetricsTokenKey, newTok, true); err != nil {
				return err
			}
		case cur.Source == "env" && cur.MetricsToken != "":
			if err := b.Set(ctx, MetricsTokenKey, cur.MetricsToken, true); err != nil {
				return err
			}
		}

		return b.Set(ctx, ObservabilityKey, string(rawMeta), false)
	}); err != nil {
		return "", err
	}
	return generatedToken, nil
}

// IsBillingEnabled 读取 site_policy_config 中的动态商业计费开关，未显式落库时回退至 envDefault；
// 当数据库读取异常且无可用缓存快照时默认 fail-closed 返回 true，防止瞬时 DB 抖动豁免商业配额门禁。
func (s *Store) IsBillingEnabled(ctx context.Context, envDefault bool) bool {
	if s == nil {
		return envDefault
	}
	if ctx == nil {
		ctx = context.Background()
	}
	raw, ok, err := s.Get(ctx, SitePolicyConfigKey)
	if err != nil {
		return true
	}
	if ok && strings.TrimSpace(raw) != "" {
		var parsed struct {
			BillingEnabled *bool `json:"billing_enabled"`
		}
		if json.Unmarshal([]byte(raw), &parsed) == nil && parsed.BillingEnabled != nil {
			return *parsed.BillingEnabled
		}
	}
	return envDefault
}
