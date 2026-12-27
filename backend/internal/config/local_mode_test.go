package config

import (
	"crypto/rand"
	"encoding/base64"
	"testing"
)

func randomTestEncKey(t *testing.T) string {
	t.Helper()
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		t.Fatalf("rand.Read: %v", err)
	}
	return "v1:" + base64.StdEncoding.EncodeToString(b)
}

func TestLoadLocalModeDefaultsAndGuards(t *testing.T) {
	encKey := randomTestEncKey(t)

	t.Run("local defaults without redis or explicit database url", func(t *testing.T) {
		t.Setenv("DEPLOYMENT_MODE", "local")
		t.Setenv("CREDENTIALS_ENCRYPTION_KEYS", encKey)
		t.Setenv("DATABASE_URL", "")
		t.Setenv("PGHOST", "")
		t.Setenv("PGUSER", "")
		t.Setenv("PGDATABASE", "")
		t.Setenv("REDIS_ADDR", "")
		t.Setenv("LISTEN_ADDR", "")
		t.Setenv("BRYFO_LISTEN_HOST", "")
		t.Setenv("BRYFO_HTTP_PORT", "")
		t.Setenv("APP_PUBLIC_URL", "")
		t.Setenv("BILLING_ENABLED", "true")
		t.Setenv("BRYFO_LOCAL_BOOT_TOKEN", "boot-secret-token")

		cfg, err := Load()
		if err != nil {
			t.Fatalf("Load local mode: %v", err)
		}
		if !cfg.IsLocal() || !cfg.IsSQLite() {
			t.Fatalf("expected IsLocal && IsSQLite, got mode=%q db=%q", cfg.DeploymentMode, cfg.DatabaseURL)
		}
		if cfg.ListenAddr != "127.0.0.1:18470" {
			t.Fatalf("ListenAddr = %q, want 127.0.0.1:18470", cfg.ListenAddr)
		}
		if cfg.AppPublicURL != "http://127.0.0.1:18470" {
			t.Fatalf("AppPublicURL = %q, want http://127.0.0.1:18470", cfg.AppPublicURL)
		}
		if cfg.RedisAddr != "" {
			t.Fatalf("RedisAddr = %q, want empty in local mode", cfg.RedisAddr)
		}
		if cfg.IsBillingEnabled() {
			t.Fatal("billing must always be disabled in local mode")
		}
		if !cfg.MailAllowPrivateServers || !cfg.AIAllowPrivateEndpoints {
			t.Fatal("local mode must allow private mail/AI endpoints by default")
		}
		if cfg.LocalBootToken != "boot-secret-token" {
			t.Fatalf("LocalBootToken = %q, want boot-secret-token", cfg.LocalBootToken)
		}
	})

	t.Run("local rejects postgres dsn", func(t *testing.T) {
		t.Setenv("DEPLOYMENT_MODE", "local")
		t.Setenv("CREDENTIALS_ENCRYPTION_KEYS", encKey)
		t.Setenv("DATABASE_URL", "postgres://bryfo:pass@127.0.0.1:5432/bryfo")

		if _, err := Load(); err == nil {
			t.Fatal("expected local mode with postgres DATABASE_URL to fail")
		}
	})

	t.Run("cloud rejects sqlite dsn", func(t *testing.T) {
		t.Setenv("DEPLOYMENT_MODE", "cloud")
		t.Setenv("CREDENTIALS_ENCRYPTION_KEYS", encKey)
		t.Setenv("DATABASE_URL", "sqlite:///tmp/cloud-bad.db")

		if _, err := Load(); err == nil {
			t.Fatal("expected cloud mode with sqlite DATABASE_URL to fail")
		}
	})
}
