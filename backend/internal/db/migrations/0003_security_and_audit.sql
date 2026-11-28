-- 0003_security_and_audit.sql: TOTP 一次性恢复码与安全审计日志表

CREATE TABLE IF NOT EXISTS user_totp_recovery_codes (
    id         UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id    UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    code_hash  TEXT NOT NULL,
    used_at    TIMESTAMPTZ,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS idx_user_totp_recovery_user
    ON user_totp_recovery_codes(user_id);
CREATE UNIQUE INDEX IF NOT EXISTS idx_user_totp_recovery_user_hash
    ON user_totp_recovery_codes(user_id, code_hash);

CREATE TABLE IF NOT EXISTS security_audit_logs (
    id            UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    actor_user_id UUID REFERENCES users(id) ON DELETE SET NULL,
    actor_email   TEXT NOT NULL DEFAULT '',
    action        TEXT NOT NULL,
    target_type   TEXT NOT NULL DEFAULT '',
    target_id     TEXT NOT NULL DEFAULT '',
    ip_address    TEXT NOT NULL DEFAULT '',
    user_agent    TEXT NOT NULL DEFAULT '',
    status        TEXT NOT NULL DEFAULT 'success',
    metadata_json JSONB NOT NULL DEFAULT '{}'::jsonb,
    created_at    TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS idx_security_audit_created
    ON security_audit_logs(created_at DESC);
CREATE INDEX IF NOT EXISTS idx_security_audit_actor
    ON security_audit_logs(actor_user_id, created_at DESC);
CREATE INDEX IF NOT EXISTS idx_security_audit_action
    ON security_audit_logs(action, created_at DESC);
