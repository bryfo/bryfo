package config

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

// allConfigEnvKeys lists every environment variable read by Load() so each test
// runs in a completely isolated environment without inheriting host values.
var allConfigEnvKeys = []string{
	"APP_MODE",
	"DEPLOYMENT_MODE",
	"BILLING_ENABLED",
	"LISTEN_ADDR",
	"BRYFO_LISTEN_HOST",
	"BRYFO_HTTP_PORT",
	"WEB_DIST_DIR",
	"APP_PUBLIC_URL",
	"DATABASE_URL",
	"PGHOST",
	"PGPORT",
	"PGUSER",
	"PGPASSWORD",
	"PGDATABASE",
	"PGSSLMODE",
	"DB_MAX_CONNS",
	"AUTO_MIGRATE",
	"REDIS_ADDR",
	"REDIS_PASSWORD",
	"REDIS_DB",
	"BLOB_DIR",
	"SESSION_SECRET",
	"CREDENTIALS_ENCRYPTION_KEYS",
	"COOKIE_SECURE",
	"TRUSTED_PROXIES",
	"PUBLIC_CORS_ORIGINS",
	"BOOTSTRAP_ADMIN_EMAIL",
	"BOOTSTRAP_ADMIN_PASSWORD",
	"BOOTSTRAP_ADMIN_NAME",
	"LOG_LEVEL",
	"LOG_FORMAT",
	"ASYNQ_TASK_RETENTION",
	"WORKER_CONCURRENCY",
	"WORKER_METRICS_ADDR",
	"STORAGE_BACKEND",
	"S3_ENDPOINT",
	"S3_BUCKET",
	"S3_REGION",
	"S3_ACCESS_KEY_ID",
	"S3_SECRET_ACCESS_KEY",
	"S3_FORCE_PATH_STYLE",
	"S3_PRESIGN_DOWNLOAD",
	"STORAGE_ONDEMAND_THRESHOLD_BYTES",
	"MAIL_ALLOW_PRIVATE_SERVERS",
	"OIDC_ENABLED",
	"OIDC_AUTO_REGISTER",
	"OIDC_PROVIDER_NAME",
	"OIDC_ISSUER_URL",
	"OIDC_CLIENT_ID",
	"OIDC_CLIENT_SECRET",
	"SYSTEM_SMTP_HOST",
	"SYSTEM_SMTP_PORT",
	"SYSTEM_SMTP_USERNAME",
	"SYSTEM_SMTP_PASSWORD",
	"SYSTEM_SMTP_FROM",
	"SYSTEM_SMTP_SECURITY",
	"TURNSTILE_SITE_KEY",
	"TURNSTILE_SECRET_KEY",
	"IDLE_ACTIVE_WINDOW_MINUTES",
	"IDLE_OFFLINE_POLL_INTERVAL_MINUTES",
	"GOOGLE_OAUTH_CLIENT_ID",
	"GOOGLE_OAUTH_CLIENT_SECRET",
	"MICROSOFT_OAUTH_CLIENT_ID",
	"MICROSOFT_OAUTH_CLIENT_SECRET",
	"AI_BASE_URL",
	"AI_API_KEY",
	"AI_CHAT_MODEL",
	"AI_CLASSIFY_MODEL",
	"AI_USER_AGENT",
	"AI_EMBEDDING_BASE_URL",
	"AI_EMBEDDING_API_KEY",
	"AI_EMBEDDING_MODEL",
	"AI_EMBEDDING_USER_AGENT",
	"AI_ALLOW_PRIVATE_ENDPOINTS",
	"AI_EMBEDDING_SIDECAR_HOSTS",
	"MAILSERVER_SIDECAR_HOSTS",
	"STRIPE_SECRET_KEY",
	"STRIPE_WEBHOOK_SECRET",
	"STRIPE_PUBLISHABLE_KEY",
	"STRIPE_CURRENCY",
	"VAPID_PUBLIC_KEY",
	"VAPID_PRIVATE_KEY",
	"VAPID_SUBJECT",
	"METRICS_TOKEN",
	"SENTRY_DSN",
}

const testValidEncryptionKey = "1:AQEBAQEBAQEBAQEBAQEBAQEBAQEBAQEBAQEBAQEBAQE="

func isolateConfigEnv(t *testing.T) {
	t.Helper()
	t.Chdir(t.TempDir())
	for _, k := range allConfigEnvKeys {
		t.Setenv(k, "")
	}
}

func setRequiredEnv(t *testing.T) {
	t.Helper()
	t.Setenv("DATABASE_URL", "postgres://bryfo:testpass@127.0.0.1:5432/bryfo?sslmode=disable")
	t.Setenv("SESSION_SECRET", "test-session-secret-0123456789abcdef")
	t.Setenv("CREDENTIALS_ENCRYPTION_KEYS", testValidEncryptionKey)
}

func TestLoadDefaults(t *testing.T) {
	isolateConfigEnv(t)
	setRequiredEnv(t)

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load() unexpected error: %v", err)
	}

	if cfg.AppMode != "all" {
		t.Errorf("AppMode = %q, want %q", cfg.AppMode, "all")
	}
	if cfg.ListenAddr != ":8080" {
		t.Errorf("ListenAddr = %q, want %q", cfg.ListenAddr, ":8080")
	}
	if cfg.WebDistDir != "" {
		t.Errorf("WebDistDir = %q, want empty", cfg.WebDistDir)
	}
	if cfg.AppPublicURL != "http://localhost:8080" {
		t.Errorf("AppPublicURL = %q, want %q", cfg.AppPublicURL, "http://localhost:8080")
	}
	if cfg.DBMaxConns != 16 {
		t.Errorf("DBMaxConns = %d, want 16", cfg.DBMaxConns)
	}
	if !cfg.AutoMigrate {
		t.Errorf("AutoMigrate = false, want true")
	}
	if cfg.RedisAddr != "127.0.0.1:6379" {
		t.Errorf("RedisAddr = %q, want %q", cfg.RedisAddr, "127.0.0.1:6379")
	}
	if cfg.RedisDB != 0 {
		t.Errorf("RedisDB = %d, want 0", cfg.RedisDB)
	}
	if cfg.BlobDir != "./data/blobs" {
		t.Errorf("BlobDir = %q, want %q", cfg.BlobDir, "./data/blobs")
	}
	if cfg.CookieSecure {
		t.Errorf("CookieSecure = true, want false")
	}
	if len(cfg.TrustedProxies) != 0 {
		t.Errorf("TrustedProxies = %v, want empty", cfg.TrustedProxies)
	}
	if cfg.BootstrapAdminName != "Admin" {
		t.Errorf("BootstrapAdminName = %q, want %q", cfg.BootstrapAdminName, "Admin")
	}
	if cfg.LogLevel != "info" {
		t.Errorf("LogLevel = %q, want %q", cfg.LogLevel, "info")
	}
	if cfg.LogFormat != "text" {
		t.Errorf("LogFormat = %q, want %q", cfg.LogFormat, "text")
	}
	if cfg.AsynqTaskRetention != 24*time.Hour {
		t.Errorf("AsynqTaskRetention = %v, want 24h", cfg.AsynqTaskRetention)
	}
	if cfg.WorkerConcurrency != 4 {
		t.Errorf("WorkerConcurrency = %d, want 4", cfg.WorkerConcurrency)
	}
	if cfg.WorkerMetricsAddr != "" {
		t.Errorf("WorkerMetricsAddr = %q, want empty", cfg.WorkerMetricsAddr)
	}
	if !cfg.MailAllowPrivateServers {
		t.Errorf("MailAllowPrivateServers = false, want true in self_hosted mode")
	}
	if cfg.OIDCEnabled {
		t.Errorf("OIDCEnabled = true, want false")
	}
	if cfg.OIDCAutoRegister {
		t.Errorf("OIDCAutoRegister = true, want false")
	}
	if cfg.OIDCProviderName != "SSO" {
		t.Errorf("OIDCProviderName = %q, want %q", cfg.OIDCProviderName, "SSO")
	}
	if cfg.AIBaseURL != "https://openrouter.ai/api/v1" {
		t.Errorf("AIBaseURL = %q, want default openrouter URL", cfg.AIBaseURL)
	}
	if cfg.AIChatModel != "openai/gpt-4.1-mini" {
		t.Errorf("AIChatModel = %q, want %q", cfg.AIChatModel, "openai/gpt-4.1-mini")
	}
	if cfg.AIClassifyModel != "openai/gpt-4.1-nano" {
		t.Errorf("AIClassifyModel = %q, want %q", cfg.AIClassifyModel, "openai/gpt-4.1-nano")
	}
	if cfg.AIUserAgent != "" {
		t.Errorf("AIUserAgent = %q, want empty", cfg.AIUserAgent)
	}
	if cfg.AIEmbeddingBaseURL != "" {
		t.Errorf("AIEmbeddingBaseURL = %q, want empty", cfg.AIEmbeddingBaseURL)
	}
	if cfg.AIEmbeddingAPIKey != "" {
		t.Errorf("AIEmbeddingAPIKey = %q, want empty", cfg.AIEmbeddingAPIKey)
	}
	if cfg.AIEmbeddingModel != "openai/text-embedding-3-small" {
		t.Errorf("AIEmbeddingModel = %q, want %q", cfg.AIEmbeddingModel, "openai/text-embedding-3-small")
	}
	if cfg.AIEmbeddingUserAgent != "" {
		t.Errorf("AIEmbeddingUserAgent = %q, want empty", cfg.AIEmbeddingUserAgent)
	}
	if !cfg.AIAllowPrivateEndpoints {
		t.Errorf("AIAllowPrivateEndpoints = false, want true by default")
	}
	if cfg.VAPIDSubject != "mailto:postmaster@bryfo.local" {
		t.Errorf("VAPIDSubject = %q, want default mailto:postmaster@bryfo.local on localhost", cfg.VAPIDSubject)
	}
	if cfg.MetricsToken != "" {
		t.Errorf("MetricsToken = %q, want empty", cfg.MetricsToken)
	}
}

func TestLoadCloudDefaultsAndOverrides(t *testing.T) {
	isolateConfigEnv(t)
	setRequiredEnv(t)
	t.Setenv("DEPLOYMENT_MODE", "cloud")
	t.Setenv("APP_PUBLIC_URL", "https://mail.example.org")

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load() cloud unexpected error: %v", err)
	}
	if cfg.MailAllowPrivateServers {
		t.Errorf("MailAllowPrivateServers = true, want false in cloud mode")
	}
	if cfg.AIAllowPrivateEndpoints {
		t.Errorf("AIAllowPrivateEndpoints = true, want false in cloud mode")
	}
	if cfg.VAPIDSubject != "mailto:postmaster@mail.example.org" {
		t.Errorf("VAPIDSubject = %q, want mailto:postmaster@mail.example.org", cfg.VAPIDSubject)
	}

	// Cloud 模式下即便环境变量设为 true，也必须硬强制覆写为 false
	t.Setenv("MAIL_ALLOW_PRIVATE_SERVERS", "true")
	t.Setenv("AI_ALLOW_PRIVATE_ENDPOINTS", "true")
	cfgOverride, err := Load()
	if err != nil {
		t.Fatalf("Load() cloud override unexpected error: %v", err)
	}
	if cfgOverride.MailAllowPrivateServers {
		t.Errorf("MailAllowPrivateServers = true, want hard-forced false in cloud mode")
	}
	if cfgOverride.AIAllowPrivateEndpoints {
		t.Errorf("AIAllowPrivateEndpoints = true, want hard-forced false in cloud mode")
	}
}

func TestLoadDatabaseURLFromPGEnv(t *testing.T) {
	isolateConfigEnv(t)
	t.Setenv("SESSION_SECRET", "test-session-secret-0123456789abcdef")
	t.Setenv("CREDENTIALS_ENCRYPTION_KEYS", testValidEncryptionKey)
	t.Setenv("PGHOST", "postgres")
	t.Setenv("PGPORT", "5433")
	t.Setenv("PGUSER", "bryfo_user")
	t.Setenv("PGPASSWORD", "p@ss/w+rd#123:abc%")
	t.Setenv("PGDATABASE", "bryfo_prod")

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load() from PG* unexpected error: %v", err)
	}
	want := "postgres://bryfo_user:p%40ss%2Fw%2Brd%23123%3Aabc%25@postgres:5433/bryfo_prod?sslmode=disable"
	if cfg.DatabaseURL != want {
		t.Errorf("DatabaseURL = %q, want %q", cfg.DatabaseURL, want)
	}

	// Explicit DATABASE_URL takes precedence over PG* vars.
	t.Setenv("DATABASE_URL", "postgres://override@db:5432/custom")
	cfg2, err := Load()
	if err != nil {
		t.Fatalf("Load() override DATABASE_URL unexpected error: %v", err)
	}
	if cfg2.DatabaseURL != "postgres://override@db:5432/custom" {
		t.Errorf("DatabaseURL = %q, want explicit DATABASE_URL", cfg2.DatabaseURL)
	}
}

func TestLoadEnvParsingAndOverrides(t *testing.T) {
	isolateConfigEnv(t)
	setRequiredEnv(t)

	t.Setenv("APP_MODE", "api")
	t.Setenv("LISTEN_ADDR", "127.0.0.1:9090")
	t.Setenv("WEB_DIST_DIR", "  /srv/bryfo/web  ")
	t.Setenv("APP_PUBLIC_URL", "https://mail.example.com///")
	t.Setenv("DB_MAX_CONNS", "32")
	t.Setenv("AUTO_MIGRATE", "false")
	t.Setenv("REDIS_ADDR", "valkey:6379")
	t.Setenv("REDIS_PASSWORD", "valkey-pass")
	t.Setenv("REDIS_DB", "4")
	t.Setenv("BLOB_DIR", "/var/lib/bryfo/blobs")
	t.Setenv("COOKIE_SECURE", "true")
	t.Setenv("TRUSTED_PROXIES", " 10.0.0.0/8 , 172.16.0.10, , fc00::/7 ")
	t.Setenv("BOOTSTRAP_ADMIN_EMAIL", "  Admin@Example.COM  ")
	t.Setenv("BOOTSTRAP_ADMIN_PASSWORD", "Str0ngPass!2026")
	t.Setenv("BOOTSTRAP_ADMIN_NAME", "Root Admin")
	t.Setenv("LOG_LEVEL", "DEBUG")
	t.Setenv("LOG_FORMAT", "JSON")
	t.Setenv("ASYNQ_TASK_RETENTION", "48h")
	t.Setenv("WORKER_CONCURRENCY", "12")
	t.Setenv("WORKER_METRICS_ADDR", ":9090")
	t.Setenv("MAIL_ALLOW_PRIVATE_SERVERS", "false")

	t.Setenv("OIDC_ENABLED", "yes")
	t.Setenv("OIDC_AUTO_REGISTER", "1")
	t.Setenv("OIDC_PROVIDER_NAME", "Authentik")
	t.Setenv("OIDC_ISSUER_URL", "  https://sso.example.com/application/o/bryfo/  ")
	t.Setenv("OIDC_CLIENT_ID", "  client-id  ")
	t.Setenv("OIDC_CLIENT_SECRET", "  client-secret  ")

	t.Setenv("GOOGLE_OAUTH_CLIENT_ID", "g-id")
	t.Setenv("GOOGLE_OAUTH_CLIENT_SECRET", "g-sec")
	t.Setenv("MICROSOFT_OAUTH_CLIENT_ID", "ms-id")
	t.Setenv("MICROSOFT_OAUTH_CLIENT_SECRET", "ms-sec")

	t.Setenv("AI_BASE_URL", "https://api.openai.com/v1/")
	t.Setenv("AI_API_KEY", "  sk-chat-key  ")
	t.Setenv("AI_CHAT_MODEL", "gpt-4.1")
	t.Setenv("AI_CLASSIFY_MODEL", "gpt-4.1-mini")
	t.Setenv("AI_USER_AGENT", "  BryfoChat/1.0  ")
	t.Setenv("AI_EMBEDDING_BASE_URL", "  http://ollama.local:11434/v1/  ")
	t.Setenv("AI_EMBEDDING_API_KEY", "  sk-embed-key  ")
	t.Setenv("AI_EMBEDDING_MODEL", "bge-m3")
	t.Setenv("AI_EMBEDDING_USER_AGENT", "  BryfoEmbed/1.0  ")
	t.Setenv("AI_ALLOW_PRIVATE_ENDPOINTS", "false")

	t.Setenv("VAPID_PUBLIC_KEY", "  vapid-pub  ")
	t.Setenv("VAPID_PRIVATE_KEY", "  vapid-priv  ")
	t.Setenv("VAPID_SUBJECT", "mailto:ops@example.com")
	t.Setenv("METRICS_TOKEN", "  prom-bearer-secret  ")

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load() unexpected error: %v", err)
	}

	if cfg.AppMode != "api" || cfg.ListenAddr != "127.0.0.1:9090" {
		t.Errorf("mode/listen mismatch: %q / %q", cfg.AppMode, cfg.ListenAddr)
	}
	if cfg.WebDistDir != "/srv/bryfo/web" {
		t.Errorf("WebDistDir = %q, want trimmed path", cfg.WebDistDir)
	}
	if cfg.AppPublicURL != "https://mail.example.com" {
		t.Errorf("AppPublicURL = %q, want trailing slashes stripped", cfg.AppPublicURL)
	}
	if cfg.DBMaxConns != 32 || cfg.AutoMigrate {
		t.Errorf("DBMaxConns/AutoMigrate mismatch: %d / %v", cfg.DBMaxConns, cfg.AutoMigrate)
	}
	if cfg.RedisAddr != "valkey:6379" || cfg.RedisPassword != "valkey-pass" || cfg.RedisDB != 4 {
		t.Errorf("redis config mismatch: %q / %q / %d", cfg.RedisAddr, cfg.RedisPassword, cfg.RedisDB)
	}
	if !cfg.CookieSecure {
		t.Errorf("CookieSecure = false, want true")
	}
	wantProxies := []string{"10.0.0.0/8", "172.16.0.10", "fc00::/7"}
	if !reflect.DeepEqual(cfg.TrustedProxies, wantProxies) {
		t.Errorf("TrustedProxies = %v, want %v", cfg.TrustedProxies, wantProxies)
	}
	if cfg.BootstrapAdminEmail != "admin@example.com" {
		t.Errorf("BootstrapAdminEmail = %q, want lowercased trimmed email", cfg.BootstrapAdminEmail)
	}
	if cfg.LogLevel != "debug" || cfg.LogFormat != "json" {
		t.Errorf("LogLevel/LogFormat = %q/%q, want debug/json", cfg.LogLevel, cfg.LogFormat)
	}
	if cfg.AsynqTaskRetention != 48*time.Hour || cfg.WorkerConcurrency != 12 || cfg.WorkerMetricsAddr != ":9090" {
		t.Errorf("worker config mismatch: %v / %d / %q", cfg.AsynqTaskRetention, cfg.WorkerConcurrency, cfg.WorkerMetricsAddr)
	}
	if cfg.MailAllowPrivateServers {
		t.Errorf("MailAllowPrivateServers = true, want false")
	}
	if !cfg.OIDCEnabled || !cfg.OIDCAutoRegister {
		t.Errorf("OIDC flags = (%v, %v), want (true, true)", cfg.OIDCEnabled, cfg.OIDCAutoRegister)
	}
	if cfg.OIDCIssuerURL != "https://sso.example.com/application/o/bryfo" {
		t.Errorf("OIDCIssuerURL = %q, want trimmed without trailing slash", cfg.OIDCIssuerURL)
	}
	if cfg.OIDCClientID != "client-id" || cfg.OIDCClientSecret != "client-secret" {
		t.Errorf("OIDC client creds not trimmed properly")
	}
	if cfg.GoogleOAuthClientID != "g-id" || cfg.MicrosoftOAuthClientSecret != "ms-sec" {
		t.Errorf("mail oauth creds mismatch")
	}
	if cfg.AIBaseURL != "https://api.openai.com/v1" || cfg.AIAPIKey != "sk-chat-key" {
		t.Errorf("AI chat config mismatch: %q / %q", cfg.AIBaseURL, cfg.AIAPIKey)
	}
	if cfg.AIChatModel != "gpt-4.1" || cfg.AIClassifyModel != "gpt-4.1-mini" || cfg.AIUserAgent != "BryfoChat/1.0" {
		t.Errorf("AI chat model/UA mismatch: %q / %q / %q", cfg.AIChatModel, cfg.AIClassifyModel, cfg.AIUserAgent)
	}
	if cfg.AIEmbeddingBaseURL != "http://ollama.local:11434/v1" ||
		cfg.AIEmbeddingAPIKey != "sk-embed-key" ||
		cfg.AIEmbeddingModel != "bge-m3" ||
		cfg.AIEmbeddingUserAgent != "BryfoEmbed/1.0" {
		t.Errorf("AI embedding config mismatch: %+v", cfg)
	}
	if cfg.AIAllowPrivateEndpoints {
		t.Errorf("AIAllowPrivateEndpoints = true, want false")
	}
	if cfg.VAPIDPublicKey != "vapid-pub" || cfg.VAPIDPrivateKey != "vapid-priv" || cfg.VAPIDSubject != "mailto:ops@example.com" {
		t.Errorf("VAPID config mismatch")
	}
	if cfg.MetricsToken != "prom-bearer-secret" {
		t.Errorf("MetricsToken = %q, want %q", cfg.MetricsToken, "prom-bearer-secret")
	}
}

func TestLoadValidationErrors(t *testing.T) {
	cases := []struct {
		name    string
		mutate  func(t *testing.T)
		wantErr string
	}{
		{
			name:    "missing DATABASE_URL",
			mutate:  func(t *testing.T) { t.Setenv("DATABASE_URL", "") },
			wantErr: "DATABASE_URL",
		},
		{
			name: "invalid PGPORT",
			mutate: func(t *testing.T) {
				t.Setenv("DATABASE_URL", "")
				t.Setenv("PGHOST", "postgres")
				t.Setenv("PGPORT", "not-a-port")
			},
			wantErr: "invalid PGPORT",
		},
		{
			name:    "missing CREDENTIALS_ENCRYPTION_KEYS",
			mutate:  func(t *testing.T) { t.Setenv("CREDENTIALS_ENCRYPTION_KEYS", "") },
			wantErr: "CREDENTIALS_ENCRYPTION_KEYS",
		},
		{
			name: "all-zero placeholder CREDENTIALS_ENCRYPTION_KEYS",
			mutate: func(t *testing.T) {
				t.Setenv("CREDENTIALS_ENCRYPTION_KEYS", "1:AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA=")
			},
			wantErr: "all-zero",
		},
		{
			name:    "malformed CREDENTIALS_ENCRYPTION_KEYS",
			mutate:  func(t *testing.T) { t.Setenv("CREDENTIALS_ENCRYPTION_KEYS", "1:not-32-bytes") },
			wantErr: "invalid CREDENTIALS_ENCRYPTION_KEYS",
		},
		{
			name: "placeholder BOOTSTRAP_ADMIN_PASSWORD ChangeMe123!",
			mutate: func(t *testing.T) {
				t.Setenv("BOOTSTRAP_ADMIN_EMAIL", "admin@example.com")
				t.Setenv("BOOTSTRAP_ADMIN_PASSWORD", "ChangeMe123!")
			},
			wantErr: "ChangeMe123!",
		},
		{
			name: "invalid BRYFO_HTTP_PORT",
			mutate: func(t *testing.T) {
				t.Setenv("LISTEN_ADDR", "")
				t.Setenv("BRYFO_HTTP_PORT", "99999")
			},
			wantErr: "invalid BRYFO_HTTP_PORT",
		},
		{
			name:    "invalid APP_MODE",
			mutate:  func(t *testing.T) { t.Setenv("APP_MODE", "standalone") },
			wantErr: "invalid APP_MODE",
		},
		{
			name:    "invalid REDIS_DB",
			mutate:  func(t *testing.T) { t.Setenv("REDIS_DB", "abc") },
			wantErr: "invalid REDIS_DB",
		},
		{
			name:    "invalid LOG_FORMAT",
			mutate:  func(t *testing.T) { t.Setenv("LOG_FORMAT", "xml") },
			wantErr: "invalid LOG_FORMAT",
		},
		{
			name:    "invalid DB_MAX_CONNS",
			mutate:  func(t *testing.T) { t.Setenv("DB_MAX_CONNS", "0") },
			wantErr: "invalid DB_MAX_CONNS",
		},
		{
			name:    "invalid ASYNQ_TASK_RETENTION",
			mutate:  func(t *testing.T) { t.Setenv("ASYNQ_TASK_RETENTION", "-5m") },
			wantErr: "invalid ASYNQ_TASK_RETENTION",
		},
		{
			name:    "invalid WORKER_CONCURRENCY",
			mutate:  func(t *testing.T) { t.Setenv("WORKER_CONCURRENCY", "0") },
			wantErr: "invalid WORKER_CONCURRENCY",
		},
		{
			name:    "invalid WORKER_METRICS_ADDR",
			mutate:  func(t *testing.T) { t.Setenv("WORKER_METRICS_ADDR", "invalid-addr") },
			wantErr: "invalid WORKER_METRICS_ADDR",
		},
		{
			name:    "invalid AUTO_MIGRATE",
			mutate:  func(t *testing.T) { t.Setenv("AUTO_MIGRATE", "maybe") },
			wantErr: "invalid AUTO_MIGRATE",
		},
		{
			name:    "invalid MAIL_ALLOW_PRIVATE_SERVERS",
			mutate:  func(t *testing.T) { t.Setenv("MAIL_ALLOW_PRIVATE_SERVERS", "nope") },
			wantErr: "invalid MAIL_ALLOW_PRIVATE_SERVERS",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			isolateConfigEnv(t)
			setRequiredEnv(t)
			tc.mutate(t)

			cfg, err := Load()
			if err == nil {
				t.Fatalf("Load() succeeded with %+v, want error containing %q", cfg, tc.wantErr)
			}
			if !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("error = %q, want substring %q", err.Error(), tc.wantErr)
			}
		})
	}

	// Verify all valid APP_MODE values succeed.
	for _, mode := range []string{"all", "api", "worker"} {
		t.Run("valid APP_MODE "+mode, func(t *testing.T) {
			isolateConfigEnv(t)
			setRequiredEnv(t)
			t.Setenv("APP_MODE", mode)
			cfg, err := Load()
			if err != nil || cfg.AppMode != mode {
				t.Fatalf("APP_MODE=%q failed: cfg=%+v err=%v", mode, cfg, err)
			}
		})
	}
}

func TestLoadDotEnvWithoutOverridingExistingEnv(t *testing.T) {
	isolateConfigEnv(t)
	dir, err := os.Getwd()
	if err != nil {
		t.Fatalf("getwd: %v", err)
	}
	content := strings.Join([]string{
		"# comment line",
		"",
		`DATABASE_URL="postgres://from-dotenv@127.0.0.1:5432/bryfo"`,
		"SESSION_SECRET='dotenv-session-secret'",
		"CREDENTIALS_ENCRYPTION_KEYS=v1:BBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBB=",
		"METRICS_TOKEN=from-dotenv-token",
		"AI_ALLOW_PRIVATE_ENDPOINTS=off",
		"INVALID_LINE_WITHOUT_EQUALS",
	}, "\n")
	if err := os.WriteFile(filepath.Join(dir, ".env"), []byte(content), 0o600); err != nil {
		t.Fatalf("write .env: %v", err)
	}
	// Pre-set METRICS_TOKEN in process env; loadDotEnv must NOT clobber it.
	t.Setenv("METRICS_TOKEN", "from-process-env")

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load() from .env failed: %v", err)
	}
	if cfg.DatabaseURL != "postgres://from-dotenv@127.0.0.1:5432/bryfo" {
		t.Errorf("DatabaseURL = %q, want value from .env", cfg.DatabaseURL)
	}
	if cfg.SessionSecret != "dotenv-session-secret" {
		t.Errorf("SessionSecret = %q, want unquoted value from .env", cfg.SessionSecret)
	}
	if cfg.MetricsToken != "from-process-env" {
		t.Errorf("MetricsToken = %q, existing env var should take precedence over .env", cfg.MetricsToken)
	}
	if cfg.AIAllowPrivateEndpoints {
		t.Errorf("AIAllowPrivateEndpoints = true, want false from .env")
	}
}

func TestParseHelpers(t *testing.T) {
	boolCases := map[string]bool{
		"1": true, "true": true, "TRUE": true, "yes": true, " on ": true,
		"0": false, "false": false, "no": false, "off": false, "": false, "garbage": false,
	}
	for in, want := range boolCases {
		if got := parseBool(in); got != want {
			t.Errorf("parseBool(%q) = %v, want %v", in, got, want)
		}
	}

	if !parseBoolDefault("", true) || parseBoolDefault("", false) {
		t.Errorf("parseBoolDefault empty string should return fallback")
	}
	if !parseBoolDefault("unknown", true) || parseBoolDefault("unknown", false) {
		t.Errorf("parseBoolDefault unknown string should return fallback")
	}
	if parseBoolDefault("0", true) || parseBoolDefault("no", true) || parseBoolDefault("off", true) {
		t.Errorf("parseBoolDefault explicit falsy should override true fallback")
	}
	if !parseBoolDefault("on", false) || !parseBoolDefault("yes", false) || !parseBoolDefault("1", false) {
		t.Errorf("parseBoolDefault explicit truthy should override false fallback")
	}

	if got := parseCSV("   "); got != nil {
		t.Errorf("parseCSV blank = %v, want nil", got)
	}
	if got := parseCSV("a, , b ,c"); !reflect.DeepEqual(got, []string{"a", "b", "c"}) {
		t.Errorf("parseCSV = %v, want [a b c]", got)
	}
}

func TestMinimalBootstrapDerivedDefaultsAndCentralizedFields(t *testing.T) {
	isolateConfigEnv(t)
	t.Setenv("DATABASE_URL", "postgres://bryfo:testpass@127.0.0.1:5432/bryfo?sslmode=disable")
	// Bare 32-byte base64 key without SESSION_SECRET or COOKIE_SECURE
	t.Setenv("CREDENTIALS_ENCRYPTION_KEYS", "AQEBAQEBAQEBAQEBAQEBAQEBAQEBAQEBAQEBAQEBAQE=")
	t.Setenv("APP_PUBLIC_URL", "https://mail.example.com")
	t.Setenv("BRYFO_LISTEN_HOST", "127.0.0.1")
	t.Setenv("BRYFO_HTTP_PORT", "18090")
	t.Setenv("PUBLIC_CORS_ORIGINS", "https://bryfo.com, https://www.bryfo.com")
	t.Setenv("STRIPE_SECRET_KEY", "sk_test_123")
	t.Setenv("STRIPE_PUBLISHABLE_KEY", "pk_test_123")
	t.Setenv("STRIPE_WEBHOOK_SECRET", "whsec_123")
	t.Setenv("STRIPE_CURRENCY", "usd")

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load() minimal bootstrap failed: %v", err)
	}
	if len(cfg.SessionSecret) != 64 {
		t.Errorf("expected 64-char HKDF hex SessionSecret when unset, got len=%d (%q)", len(cfg.SessionSecret), cfg.SessionSecret)
	}
	if !cfg.CookieSecure {
		t.Errorf("expected CookieSecure=true auto-derived from https:// APP_PUBLIC_URL")
	}
	if cfg.ListenAddr != "127.0.0.1:18090" {
		t.Errorf("ListenAddr = %q, want 127.0.0.1:18090", cfg.ListenAddr)
	}
	if !reflect.DeepEqual(cfg.PublicCORSOrigins, []string{"https://bryfo.com", "https://www.bryfo.com"}) {
		t.Errorf("PublicCORSOrigins = %v", cfg.PublicCORSOrigins)
	}
	if cfg.AIEmbeddingSidecarHosts != "embedding,ollama" || cfg.MailserverSidecarHosts != "stalwart" {
		t.Errorf("unexpected sidecar host defaults: %q / %q", cfg.AIEmbeddingSidecarHosts, cfg.MailserverSidecarHosts)
	}
	if cfg.StripeSecretKey != "sk_test_123" || cfg.StripePublishableKey != "pk_test_123" || cfg.StripeWebhookSecret != "whsec_123" || cfg.StripeCurrency != "usd" {
		t.Errorf("unexpected Stripe seed fields: %+v", cfg)
	}

	// Explicit COOKIE_SECURE=false overrides https:// auto-derivation
	t.Setenv("COOKIE_SECURE", "false")
	cfg2, err := Load()
	if err != nil {
		t.Fatalf("Load() explicit COOKIE_SECURE=false failed: %v", err)
	}
	if cfg2.CookieSecure {
		t.Errorf("expected explicit COOKIE_SECURE=false to override https auto-derivation")
	}
	if cfg2.SessionSecret != cfg.SessionSecret {
		t.Errorf("expected deterministic HKDF SessionSecret across restarts")
	}
}
