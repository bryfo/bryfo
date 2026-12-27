package config

import (
	"bufio"
	"encoding/hex"
	"fmt"
	"net"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"

	"bryfo/internal/crypto"
)

type Config struct {
	AppMode                   string
	DeploymentMode            string // "self_hosted" (default) | "cloud" | "local"
	BillingEnabled            bool
	LocalBootToken            string // Optional loopback-only desktop sidecar bootstrap token (DEPLOYMENT_MODE=local)
	ListenAddr                string
	WebDistDir                string
	AppPublicURL              string
	DatabaseURL               string
	DBMaxConns                int32
	AutoMigrate               bool
	RedisAddr                 string
	RedisPassword             string
	RedisDB                   int
	BlobDir                   string
	SessionSecret             string
	CredentialsEncryptionKeys string
	CookieSecure              bool
	TrustedProxies            []string
	PublicCORSOrigins         []string
	BootstrapAdminEmail       string
	BootstrapAdminPassword    string
	BootstrapAdminName        string
	LogLevel                  string
	LogFormat                 string // "text" (default) | "json"

	// 异步队列与独立 Worker 运行参数
	AsynqTaskRetention time.Duration
	WorkerConcurrency  int
	WorkerMetricsAddr  string

	// 对象存储与按需拉取配置（支持 LocalStore 与 S3/R2/OSS/Garage/SeaweedFS）
	StorageBackend                string // "local" (default) | "s3"
	S3Endpoint                    string
	S3Bucket                      string
	S3Region                      string
	S3AccessKeyID                 string
	S3SecretAccessKey             string
	S3ForcePathStyle              bool
	S3PresignDownload             bool
	StorageOnDemandThresholdBytes int64 // >0 时超过阈值的附件/原文按需从 IMAP 拉取

	// 邮箱协议连接安全策略（cloud 默认 false 禁止内网/回环，self_hosted 默认 true 允许内网邮局）
	MailAllowPrivateServers bool

	// OIDC SSO（可选）
	OIDCEnabled      bool
	OIDCAutoRegister bool
	OIDCProviderName string
	OIDCIssuerURL    string
	OIDCClientID     string
	OIDCClientSecret string

	// WebAuthn / Passkeys RP 配置（留空时自动从 APP_PUBLIC_URL 推导）
	WebAuthnRPID      string
	WebAuthnRPOrigins []string

	// Cloud 开放注册、事务邮件 SMTP 与 Cloudflare Turnstile（可选）
	SystemSMTPHost     string
	SystemSMTPPort     int
	SystemSMTPUsername string
	SystemSMTPPassword string
	SystemSMTPFrom     string
	SystemSMTPSecurity string // "starttls" | "tls" | "none"
	TurnstileSiteKey   string
	TurnstileSecretKey string

	// Cloud 分级 IMAP IDLE 调度参数
	IDLEActiveWindowMinutes        int
	IDLEOfflinePollIntervalMinutes int

	// Google / Microsoft XOAUTH2 邮箱接入（可选）
	GoogleOAuthClientID        string
	GoogleOAuthClientSecret    string
	MicrosoftOAuthClientID     string
	MicrosoftOAuthClientSecret string

	// AI 默认配置（亦可在管理员设置页热修改并落库覆盖；对话与 Embedding 独立配置）
	AIBaseURL               string
	AIAPIKey                string
	AIChatModel             string
	AIClassifyModel         string
	AIUserAgent             string
	AIEmbeddingBaseURL      string
	AIEmbeddingAPIKey       string
	AIEmbeddingModel        string
	AIEmbeddingUserAgent    string
	AIJevEnabled            bool
	AIJevBaseURL            string
	AIJevAPIKey             string
	AIJevModel              string
	AIAllowPrivateEndpoints bool
	AIEmbeddingSidecarHosts string
	MailserverSidecarHosts  string

	// Stripe 支付种子配置（优先由管理后台加密持久化至 system_settings）
	StripeSecretKey      string
	StripeWebhookSecret  string
	StripePublishableKey string
	StripeCurrency       string

	// Web Push VAPID（留空时启动自动生成并持久化至 system_settings）
	VAPIDPublicKey  string
	VAPIDPrivateKey string
	VAPIDSubject    string

	// 可观测性与错误追踪
	MetricsToken string
	SentryDSN    string
}

func (c *Config) IsCloud() bool {
	return c != nil && c.DeploymentMode == "cloud"
}

func (c *Config) IsLocal() bool {
	return c != nil && c.DeploymentMode == "local"
}

func (c *Config) IsBillingEnabled() bool {
	if c == nil || c.DeploymentMode == "local" {
		return false
	}
	return c.DeploymentMode == "cloud" || c.BillingEnabled
}

func (c *Config) IsSQLite() bool {
	if c == nil {
		return false
	}
	lower := strings.ToLower(strings.TrimSpace(c.DatabaseURL))
	return strings.HasPrefix(lower, "sqlite://") || strings.HasPrefix(lower, "sqlite3://") || strings.HasPrefix(lower, "sqlite:") || strings.HasPrefix(lower, "file:") || lower == ":memory:"
}

func Load() (*Config, error) {
	if !strings.EqualFold(strings.TrimSpace(os.Getenv("DEPLOYMENT_MODE")), "local") {
		loadDotEnv(".env")
		loadDotEnv("../deploy/.env")
	}

	deployMode := strings.ToLower(envOr("DEPLOYMENT_MODE", "self_hosted"))
	defaultAllowPrivate := deployMode != "cloud"
	var defaultOnDemandThreshold int64
	if deployMode == "cloud" {
		defaultOnDemandThreshold = 2 << 20 // 2 MiB
	}

	databaseURL, err := resolveDatabaseURL()
	if err != nil {
		return nil, err
	}
	if databaseURL == "" && deployMode == "local" {
		databaseURL = "sqlite://./data/bryfo.db"
	}

	dbMaxConns, err := parseInt32Env("DB_MAX_CONNS", os.Getenv("DB_MAX_CONNS"), 16, 1)
	if err != nil {
		return nil, err
	}
	autoMigrate, err := parseBoolEnvDefault("AUTO_MIGRATE", os.Getenv("AUTO_MIGRATE"), true)
	if err != nil {
		return nil, err
	}
	mailAllowPrivate, err := parseBoolEnvDefault("MAIL_ALLOW_PRIVATE_SERVERS", os.Getenv("MAIL_ALLOW_PRIVATE_SERVERS"), defaultAllowPrivate)
	if err != nil {
		return nil, err
	}
	asynqRetention, err := parseDurationEnv("ASYNQ_TASK_RETENTION", os.Getenv("ASYNQ_TASK_RETENTION"), 24*time.Hour)
	if err != nil {
		return nil, err
	}
	workerConcurrency, err := parseIntEnv("WORKER_CONCURRENCY", os.Getenv("WORKER_CONCURRENCY"), 4, 1)
	if err != nil {
		return nil, err
	}

	listenAddr, err := resolveListenAddrForMode(deployMode)
	if err != nil {
		return nil, err
	}
	defaultPublicURL := "http://localhost:8080"
	if deployMode == "local" {
		defaultPublicURL = deriveLocalPublicURL(listenAddr)
	}
	appPublicURL := strings.TrimRight(envOr("APP_PUBLIC_URL", defaultPublicURL), "/")
	defaultCookieSecure := strings.HasPrefix(strings.ToLower(strings.TrimSpace(appPublicURL)), "https://")
	defaultRedisAddr := "127.0.0.1:6379"
	if deployMode == "local" {
		defaultRedisAddr = ""
	}
	cfg := &Config{
		AppMode:                   envOr("APP_MODE", "all"),
		DeploymentMode:            deployMode,
		BillingEnabled:            parseBoolDefault(os.Getenv("BILLING_ENABLED"), deployMode == "cloud"),
		LocalBootToken:            strings.TrimSpace(os.Getenv("BRYFO_LOCAL_BOOT_TOKEN")),
		ListenAddr:                listenAddr,
		WebDistDir:                strings.TrimSpace(os.Getenv("WEB_DIST_DIR")),
		AppPublicURL:              appPublicURL,
		DatabaseURL:               databaseURL,
		DBMaxConns:                dbMaxConns,
		AutoMigrate:               autoMigrate,
		RedisAddr:                 envOr("REDIS_ADDR", defaultRedisAddr),
		RedisPassword:             os.Getenv("REDIS_PASSWORD"),
		BlobDir:                   envOr("BLOB_DIR", "./data/blobs"),
		SessionSecret:             os.Getenv("SESSION_SECRET"),
		CredentialsEncryptionKeys: os.Getenv("CREDENTIALS_ENCRYPTION_KEYS"),
		CookieSecure:              parseBoolDefault(os.Getenv("COOKIE_SECURE"), defaultCookieSecure),
		TrustedProxies:            parseCSV(os.Getenv("TRUSTED_PROXIES")),
		PublicCORSOrigins:         parseCSV(os.Getenv("PUBLIC_CORS_ORIGINS")),
		BootstrapAdminEmail:       strings.TrimSpace(strings.ToLower(os.Getenv("BOOTSTRAP_ADMIN_EMAIL"))),
		BootstrapAdminPassword:    os.Getenv("BOOTSTRAP_ADMIN_PASSWORD"),
		BootstrapAdminName:        envOr("BOOTSTRAP_ADMIN_NAME", "Admin"),
		LogLevel:                  strings.ToLower(envOr("LOG_LEVEL", "info")),
		LogFormat:                 strings.ToLower(envOr("LOG_FORMAT", "text")),

		AsynqTaskRetention: asynqRetention,
		WorkerConcurrency:  workerConcurrency,
		WorkerMetricsAddr:  strings.TrimSpace(os.Getenv("WORKER_METRICS_ADDR")),

		StorageBackend:                strings.ToLower(envOr("STORAGE_BACKEND", "local")),
		S3Endpoint:                    strings.TrimRight(strings.TrimSpace(os.Getenv("S3_ENDPOINT")), "/"),
		S3Bucket:                      strings.TrimSpace(os.Getenv("S3_BUCKET")),
		S3Region:                      envOr("S3_REGION", "auto"),
		S3AccessKeyID:                 strings.TrimSpace(os.Getenv("S3_ACCESS_KEY_ID")),
		S3SecretAccessKey:             strings.TrimSpace(os.Getenv("S3_SECRET_ACCESS_KEY")),
		S3ForcePathStyle:              parseBool(os.Getenv("S3_FORCE_PATH_STYLE")),
		S3PresignDownload:             parseBool(os.Getenv("S3_PRESIGN_DOWNLOAD")),
		StorageOnDemandThresholdBytes: parseInt64Default(os.Getenv("STORAGE_ONDEMAND_THRESHOLD_BYTES"), defaultOnDemandThreshold),

		MailAllowPrivateServers: mailAllowPrivate,

		OIDCEnabled:      parseBool(os.Getenv("OIDC_ENABLED")),
		OIDCAutoRegister: parseBool(os.Getenv("OIDC_AUTO_REGISTER")),
		OIDCProviderName: envOr("OIDC_PROVIDER_NAME", "SSO"),
		OIDCIssuerURL:    strings.TrimRight(strings.TrimSpace(os.Getenv("OIDC_ISSUER_URL")), "/"),
		OIDCClientID:     strings.TrimSpace(os.Getenv("OIDC_CLIENT_ID")),
		OIDCClientSecret: strings.TrimSpace(os.Getenv("OIDC_CLIENT_SECRET")),

		WebAuthnRPID:      strings.TrimSpace(os.Getenv("WEBAUTHN_RP_ID")),
		WebAuthnRPOrigins: parseCSV(os.Getenv("WEBAUTHN_RP_ORIGINS")),

		SystemSMTPHost:     strings.TrimSpace(os.Getenv("SYSTEM_SMTP_HOST")),
		SystemSMTPPort:     parseIntDefault(os.Getenv("SYSTEM_SMTP_PORT"), 587),
		SystemSMTPUsername: strings.TrimSpace(os.Getenv("SYSTEM_SMTP_USERNAME")),
		SystemSMTPPassword: os.Getenv("SYSTEM_SMTP_PASSWORD"),
		SystemSMTPFrom:     strings.TrimSpace(os.Getenv("SYSTEM_SMTP_FROM")),
		SystemSMTPSecurity: strings.ToLower(envOr("SYSTEM_SMTP_SECURITY", "starttls")),
		TurnstileSiteKey:   strings.TrimSpace(os.Getenv("TURNSTILE_SITE_KEY")),
		TurnstileSecretKey: strings.TrimSpace(os.Getenv("TURNSTILE_SECRET_KEY")),

		IDLEActiveWindowMinutes:        parseIntDefault(os.Getenv("IDLE_ACTIVE_WINDOW_MINUTES"), 30),
		IDLEOfflinePollIntervalMinutes: parseIntDefault(os.Getenv("IDLE_OFFLINE_POLL_INTERVAL_MINUTES"), 15),

		GoogleOAuthClientID:        strings.TrimSpace(os.Getenv("GOOGLE_OAUTH_CLIENT_ID")),
		GoogleOAuthClientSecret:    strings.TrimSpace(os.Getenv("GOOGLE_OAUTH_CLIENT_SECRET")),
		MicrosoftOAuthClientID:     strings.TrimSpace(os.Getenv("MICROSOFT_OAUTH_CLIENT_ID")),
		MicrosoftOAuthClientSecret: strings.TrimSpace(os.Getenv("MICROSOFT_OAUTH_CLIENT_SECRET")),

		AIBaseURL:               strings.TrimRight(envOr("AI_BASE_URL", "https://openrouter.ai/api/v1"), "/"),
		AIAPIKey:                strings.TrimSpace(os.Getenv("AI_API_KEY")),
		AIChatModel:             envOr("AI_CHAT_MODEL", "openai/gpt-4.1-mini"),
		AIClassifyModel:         envOr("AI_CLASSIFY_MODEL", "openai/gpt-4.1-nano"),
		AIUserAgent:             strings.TrimSpace(os.Getenv("AI_USER_AGENT")),
		AIEmbeddingBaseURL:      strings.TrimRight(strings.TrimSpace(os.Getenv("AI_EMBEDDING_BASE_URL")), "/"),
		AIEmbeddingAPIKey:       strings.TrimSpace(os.Getenv("AI_EMBEDDING_API_KEY")),
		AIEmbeddingModel:        envOr("AI_EMBEDDING_MODEL", "openai/text-embedding-3-small"),
		AIEmbeddingUserAgent:    strings.TrimSpace(os.Getenv("AI_EMBEDDING_USER_AGENT")),
		AIJevEnabled:            parseBoolDefault(os.Getenv("AI_JEV_ENABLED"), false),
		AIJevBaseURL:            strings.TrimRight(envOr("AI_JEV_BASE_URL", "https://api.typesafe.ai/v1"), "/"),
		AIJevAPIKey:             strings.TrimSpace(os.Getenv("AI_JEV_API_KEY")),
		AIJevModel:              envOr("AI_JEV_MODEL", "jev-latest"),
		AIAllowPrivateEndpoints: parseBoolDefault(os.Getenv("AI_ALLOW_PRIVATE_ENDPOINTS"), defaultAllowPrivate),
		AIEmbeddingSidecarHosts: envOr("AI_EMBEDDING_SIDECAR_HOSTS", "embedding,ollama"),
		MailserverSidecarHosts:  envOr("MAILSERVER_SIDECAR_HOSTS", "stalwart"),

		StripeSecretKey:      strings.TrimSpace(os.Getenv("STRIPE_SECRET_KEY")),
		StripeWebhookSecret:  strings.TrimSpace(os.Getenv("STRIPE_WEBHOOK_SECRET")),
		StripePublishableKey: strings.TrimSpace(os.Getenv("STRIPE_PUBLISHABLE_KEY")),
		StripeCurrency:       strings.TrimSpace(os.Getenv("STRIPE_CURRENCY")),

		VAPIDPublicKey:  strings.TrimSpace(os.Getenv("VAPID_PUBLIC_KEY")),
		VAPIDPrivateKey: strings.TrimSpace(os.Getenv("VAPID_PRIVATE_KEY")),
		VAPIDSubject:    envOr("VAPID_SUBJECT", deriveDefaultVAPIDSubject(appPublicURL)),
		MetricsToken:    strings.TrimSpace(os.Getenv("METRICS_TOKEN")),
		SentryDSN:       strings.TrimSpace(os.Getenv("SENTRY_DSN")),
	}

	// Cloud 部署模式下硬强制关闭私网/环回连接白名单（忽略环境变量覆写），防止多租户 SSRF 打穿基础设施。
	if cfg.DeploymentMode == "cloud" {
		cfg.MailAllowPrivateServers = false
		cfg.AIAllowPrivateEndpoints = false
	}
	if cfg.DeploymentMode == "local" {
		cfg.BillingEnabled = false
	}

	if dbStr := os.Getenv("REDIS_DB"); dbStr != "" {
		dbNum, err := strconv.Atoi(dbStr)
		if err != nil {
			return nil, fmt.Errorf("config: invalid REDIS_DB %q: %w", dbStr, err)
		}
		cfg.RedisDB = dbNum
	}

	switch cfg.AppMode {
	case "all", "api", "worker":
	default:
		return nil, fmt.Errorf("config: invalid APP_MODE %q (expected all|api|worker)", cfg.AppMode)
	}
	switch cfg.DeploymentMode {
	case "self_hosted", "cloud", "local":
	default:
		return nil, fmt.Errorf("config: invalid DEPLOYMENT_MODE %q (expected self_hosted|cloud|local)", cfg.DeploymentMode)
	}
	if cfg.DeploymentMode == "cloud" && cfg.IsSQLite() {
		return nil, fmt.Errorf("config: DEPLOYMENT_MODE=cloud requires PostgreSQL (SQLite is not supported in cloud mode)")
	}
	if cfg.DeploymentMode == "local" && !cfg.IsSQLite() {
		return nil, fmt.Errorf("config: DEPLOYMENT_MODE=local requires a sqlite:// DATABASE_URL")
	}
	switch cfg.StorageBackend {
	case "local", "s3":
	default:
		return nil, fmt.Errorf("config: invalid STORAGE_BACKEND %q (expected local|s3)", cfg.StorageBackend)
	}
	switch cfg.LogFormat {
	case "text", "json":
	default:
		return nil, fmt.Errorf("config: invalid LOG_FORMAT %q (expected text|json)", cfg.LogFormat)
	}
	if cfg.WorkerMetricsAddr != "" {
		if _, port, err := net.SplitHostPort(cfg.WorkerMetricsAddr); err != nil || port == "" {
			return nil, fmt.Errorf("config: invalid WORKER_METRICS_ADDR %q (expected host:port or :port)", cfg.WorkerMetricsAddr)
		}
	}

	if cfg.DatabaseURL == "" {
		return nil, fmt.Errorf("config: DATABASE_URL is required (or set PGHOST/PGUSER/PGDATABASE)")
	}
	if strings.TrimSpace(cfg.CredentialsEncryptionKeys) == "" {
		return nil, fmt.Errorf("config: CREDENTIALS_ENCRYPTION_KEYS is required (generate via: openssl rand -base64 32)")
	}
	kr, err := crypto.NewKeyRing(cfg.CredentialsEncryptionKeys)
	if err != nil {
		return nil, fmt.Errorf("config: invalid CREDENTIALS_ENCRYPTION_KEYS: %w", err)
	}
	if strings.TrimSpace(cfg.SessionSecret) == "" {
		sub, dErr := kr.DeriveSubKey("bryfo/session-secret/v1", 32)
		if dErr != nil {
			return nil, fmt.Errorf("config: derive SESSION_SECRET: %w", dErr)
		}
		cfg.SessionSecret = hex.EncodeToString(sub)
	}
	if strings.TrimSpace(cfg.BootstrapAdminPassword) == "ChangeMe123!" {
		return nil, fmt.Errorf("config: insecure placeholder BOOTSTRAP_ADMIN_PASSWORD \"ChangeMe123!\" is prohibited")
	}

	return cfg, nil
}

func resolveListenAddr() (string, error) {
	return resolveListenAddrForMode("self_hosted")
}

func resolveListenAddrForMode(deployMode string) (string, error) {
	if raw := strings.TrimSpace(os.Getenv("LISTEN_ADDR")); raw != "" {
		return raw, nil
	}
	host := strings.TrimSpace(os.Getenv("BRYFO_LISTEN_HOST"))
	port := strings.TrimSpace(os.Getenv("BRYFO_HTTP_PORT"))
	if host == "" && port == "" {
		if deployMode == "local" {
			return "127.0.0.1:18470", nil
		}
		return ":8080", nil
	}
	if port == "" {
		if deployMode == "local" {
			port = "18470"
		} else {
			port = "8080"
		}
	}
	portNum, err := strconv.Atoi(port)
	if err != nil || portNum < 1 || portNum > 65535 {
		return "", fmt.Errorf("config: invalid BRYFO_HTTP_PORT %q", port)
	}
	port = strconv.Itoa(portNum)
	if host == "" {
		if deployMode == "local" {
			return net.JoinHostPort("127.0.0.1", port), nil
		}
		return ":" + port, nil
	}
	return net.JoinHostPort(host, port), nil
}

func deriveLocalPublicURL(listenAddr string) string {
	host, port, err := net.SplitHostPort(strings.TrimSpace(listenAddr))
	if err != nil {
		return "http://127.0.0.1:18470"
	}
	if host == "" || host == "0.0.0.0" || host == "::" {
		host = "127.0.0.1"
	}
	return "http://" + net.JoinHostPort(host, port)
}

func resolveDatabaseURL() (string, error) {
	if raw := strings.TrimSpace(os.Getenv("DATABASE_URL")); raw != "" {
		return raw, nil
	}
	pgHost := strings.TrimSpace(os.Getenv("PGHOST"))
	pgUser := strings.TrimSpace(os.Getenv("PGUSER"))
	pgDB := strings.TrimSpace(os.Getenv("PGDATABASE"))
	if pgHost == "" && pgUser == "" && pgDB == "" {
		return "", nil
	}

	if pgHost == "" {
		pgHost = "127.0.0.1"
	}
	pgPort := envOr("PGPORT", "5432")
	portNum, err := strconv.Atoi(pgPort)
	if err != nil || portNum < 1 || portNum > 65535 {
		return "", fmt.Errorf("config: invalid PGPORT %q", pgPort)
	}
	if pgUser == "" {
		pgUser = "bryfo"
	}
	if pgDB == "" {
		pgDB = "bryfo"
	}
	pgPassword := os.Getenv("PGPASSWORD")
	pgSSLMode := envOr("PGSSLMODE", "disable")

	u := &url.URL{
		Scheme: "postgres",
		Host:   net.JoinHostPort(pgHost, pgPort),
		Path:   "/" + pgDB,
	}
	if pgPassword != "" {
		u.User = url.UserPassword(pgUser, pgPassword)
	} else {
		u.User = url.User(pgUser)
	}
	q := url.Values{}
	q.Set("sslmode", pgSSLMode)
	u.RawQuery = q.Encode()
	dsn := u.String()
	// url.UserPassword leaves '+' literal (RFC 3986 userinfo sub-delim); escape it as %2B for strict DSN parity.
	if atIdx := strings.IndexByte(dsn, '@'); atIdx > len("postgres://") {
		dsn = strings.ReplaceAll(dsn[:atIdx], "+", "%2B") + dsn[atIdx:]
	}
	return dsn, nil
}

func deriveDefaultVAPIDSubject(appPublicURL string) string {
	u, err := url.Parse(strings.TrimSpace(appPublicURL))
	if err != nil {
		return "mailto:postmaster@bryfo.local"
	}
	host := strings.ToLower(strings.TrimSuffix(strings.TrimSpace(u.Hostname()), "."))
	if host == "" || host == "localhost" || strings.HasSuffix(host, ".localhost") || net.ParseIP(host) != nil || !strings.Contains(host, ".") {
		return "mailto:postmaster@bryfo.local"
	}
	return "mailto:postmaster@" + host
}

func envOr(key, fallback string) string {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		return v
	}
	return fallback
}

func parseBool(v string) bool {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "1", "true", "yes", "on":
		return true
	default:
		return false
	}
}

func parseCSV(v string) []string {
	if strings.TrimSpace(v) == "" {
		return nil
	}
	parts := strings.Split(v, ",")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		if s := strings.TrimSpace(p); s != "" {
			out = append(out, s)
		}
	}
	return out
}

func parseBoolDefault(v string, fallback bool) bool {
	s := strings.ToLower(strings.TrimSpace(v))
	if s == "" {
		return fallback
	}
	switch s {
	case "1", "true", "yes", "on":
		return true
	case "0", "false", "no", "off":
		return false
	default:
		return fallback
	}
}

func parseBoolEnvDefault(key, v string, fallback bool) (bool, error) {
	s := strings.ToLower(strings.TrimSpace(v))
	if s == "" {
		return fallback, nil
	}
	switch s {
	case "1", "true", "yes", "on":
		return true, nil
	case "0", "false", "no", "off":
		return false, nil
	default:
		return false, fmt.Errorf("config: invalid %s %q (expected boolean)", key, v)
	}
}

func parseIntDefault(v string, fallback int) int {
	s := strings.TrimSpace(v)
	if s == "" {
		return fallback
	}
	n, err := strconv.Atoi(s)
	if err != nil {
		return fallback
	}
	return n
}

func parseInt64Default(v string, fallback int64) int64 {
	s := strings.TrimSpace(v)
	if s == "" {
		return fallback
	}
	n, err := strconv.ParseInt(s, 10, 64)
	if err != nil || n < 0 {
		return fallback
	}
	return n
}

func parseIntEnv(key, v string, fallback, minVal int) (int, error) {
	s := strings.TrimSpace(v)
	if s == "" {
		return fallback, nil
	}
	n, err := strconv.Atoi(s)
	if err != nil || n < minVal {
		return 0, fmt.Errorf("config: invalid %s %q (must be integer >= %d)", key, v, minVal)
	}
	return n, nil
}

func parseInt32Env(key, v string, fallback, minVal int32) (int32, error) {
	s := strings.TrimSpace(v)
	if s == "" {
		return fallback, nil
	}
	n, err := strconv.ParseInt(s, 10, 32)
	if err != nil || int32(n) < minVal {
		return 0, fmt.Errorf("config: invalid %s %q (must be integer >= %d)", key, v, minVal)
	}
	return int32(n), nil
}

func parseDurationEnv(key, v string, fallback time.Duration) (time.Duration, error) {
	s := strings.TrimSpace(v)
	if s == "" {
		return fallback, nil
	}
	d, err := time.ParseDuration(s)
	if err != nil || d < 0 {
		return 0, fmt.Errorf("config: invalid %s %q (expected non-negative duration)", key, v)
	}
	return d, nil
}

func loadDotEnv(path string) {
	f, err := os.Open(path)
	if err != nil {
		return
	}
	defer f.Close()

	scanner := bufio.NewScanner(f)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		k, v, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		k = strings.TrimSpace(k)
		v = strings.TrimSpace(v)
		v = strings.Trim(v, `"'`)
		if k != "" && os.Getenv(k) == "" {
			_ = os.Setenv(k, v)
		}
	}
}
