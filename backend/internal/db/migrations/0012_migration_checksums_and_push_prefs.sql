-- 0012_migration_checksums_and_push_prefs.sql
-- 迁移防篡改校验和与细粒度 Web Push 推送偏好设置

ALTER TABLE schema_migrations
    ADD COLUMN IF NOT EXISTS checksum TEXT NOT NULL DEFAULT '';

CREATE TABLE IF NOT EXISTS user_push_preferences (
    user_id              UUID PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
    enabled              BOOLEAN NOT NULL DEFAULT TRUE,
    primary_only         BOOLEAN NOT NULL DEFAULT FALSE,
    hide_preview         BOOLEAN NOT NULL DEFAULT FALSE,
    quiet_hours_start    TEXT NOT NULL DEFAULT '',
    quiet_hours_end      TEXT NOT NULL DEFAULT '',
    disabled_account_ids JSONB NOT NULL DEFAULT '[]'::jsonb,
    updated_at           TIMESTAMPTZ NOT NULL DEFAULT now()
);
