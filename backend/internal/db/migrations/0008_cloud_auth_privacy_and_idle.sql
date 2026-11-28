-- 0008_cloud_auth_privacy_and_idle.sql
-- Cloud open registration email verification / password reset tokens,
-- user activity tracking for tiered IMAP IDLE, and per-user personal privacy overlays.

CREATE TABLE IF NOT EXISTS auth_verification_tokens (
    id            UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    email         TEXT NOT NULL,
    purpose       TEXT NOT NULL CHECK (purpose IN ('register', 'reset_password')),
    code_hash     TEXT NOT NULL,
    attempts      INT NOT NULL DEFAULT 0,
    max_attempts  INT NOT NULL DEFAULT 5,
    expires_at    TIMESTAMPTZ NOT NULL,
    consumed_at   TIMESTAMPTZ,
    created_at    TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX IF NOT EXISTS idx_auth_verification_tokens_lookup
    ON auth_verification_tokens (email, purpose, created_at DESC)
    WHERE consumed_at IS NULL;

ALTER TABLE users
    ADD COLUMN IF NOT EXISTS email_verified_at TIMESTAMPTZ,
    ADD COLUMN IF NOT EXISTS last_active_at    TIMESTAMPTZ;

CREATE TABLE IF NOT EXISTS user_privacy_configs (
    user_id           UUID PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
    enabled           BOOLEAN NOT NULL DEFAULT FALSE,
    mode              TEXT NOT NULL DEFAULT '' CHECK (mode IN ('', 'obfuscate', 'placeholder')),
    allowlist_json    JSONB NOT NULL DEFAULT '[]'::jsonb,
    custom_rules_json JSONB NOT NULL DEFAULT '[]'::jsonb,
    updated_at        TIMESTAMPTZ NOT NULL DEFAULT now()
);
