-- 0013_security_forensics_blocklist_and_billing.sql
-- HVV Blue-Team forensics (user_sessions, api_tokens IP/UA, immutable audit correlation),
-- dynamic IP/domain security_blocklist, multi-currency order tracking, redeem batch labels,
-- AI usage error/latency telemetry, and timezone-aware Web Push quiet hours.

CREATE TABLE IF NOT EXISTS user_sessions (
    session_id_hash TEXT PRIMARY KEY,
    user_id         UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    ip_address      TEXT NOT NULL DEFAULT '',
    last_used_ip    TEXT NOT NULL DEFAULT '',
    user_agent      TEXT NOT NULL DEFAULT '',
    login_method    TEXT NOT NULL DEFAULT 'password',
    created_at      TIMESTAMPTZ NOT NULL DEFAULT now(),
    last_active_at  TIMESTAMPTZ NOT NULL DEFAULT now(),
    expires_at      TIMESTAMPTZ NOT NULL,
    revoked_at      TIMESTAMPTZ,
    revoke_reason   TEXT NOT NULL DEFAULT ''
);

CREATE INDEX IF NOT EXISTS idx_user_sessions_user_created
    ON user_sessions (user_id, created_at DESC);

CREATE INDEX IF NOT EXISTS idx_user_sessions_active
    ON user_sessions (user_id, expires_at DESC)
    WHERE revoked_at IS NULL;

ALTER TABLE api_tokens
    ADD COLUMN IF NOT EXISTS created_ip   TEXT NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS last_used_ip TEXT NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS last_used_ua TEXT NOT NULL DEFAULT '';

ALTER TABLE security_audit_logs
    ADD COLUMN IF NOT EXISTS request_id      TEXT NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS session_id_hash TEXT NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS token_id        UUID;

CREATE INDEX IF NOT EXISTS idx_security_audit_ip_created
    ON security_audit_logs (ip_address, created_at DESC);

CREATE INDEX IF NOT EXISTS idx_security_audit_status_created
    ON security_audit_logs (status, created_at DESC);

-- Prevent in-place tampering of audit logs while still permitting PostgreSQL's
-- ON DELETE SET NULL cascade on actor_user_id when a user account is deleted.
CREATE OR REPLACE FUNCTION enforce_security_audit_logs_immutable()
RETURNS TRIGGER AS $$
BEGIN
    IF TG_OP = 'UPDATE' THEN
        IF OLD.actor_user_id IS NOT NULL
           AND NEW.actor_user_id IS NULL
           AND NEW.id = OLD.id
           AND NEW.actor_email = OLD.actor_email
           AND NEW.action = OLD.action
           AND NEW.target_type = OLD.target_type
           AND NEW.target_id = OLD.target_id
           AND NEW.ip_address = OLD.ip_address
           AND NEW.user_agent = OLD.user_agent
           AND NEW.status = OLD.status
           AND NEW.metadata_json = OLD.metadata_json
           AND NEW.created_at = OLD.created_at THEN
            RETURN NEW;
        END IF;
        RAISE EXCEPTION 'security_audit_logs rows are immutable and cannot be updated';
    END IF;
    RETURN OLD;
END;
$$ LANGUAGE plpgsql;

DROP TRIGGER IF EXISTS trg_security_audit_logs_immutable ON security_audit_logs;
CREATE TRIGGER trg_security_audit_logs_immutable
    BEFORE UPDATE ON security_audit_logs
    FOR EACH ROW
    EXECUTE FUNCTION enforce_security_audit_logs_immutable();

CREATE TABLE IF NOT EXISTS security_blocklist (
    id          UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    block_type  TEXT NOT NULL CHECK (block_type IN ('ip', 'email_domain')),
    target      TEXT NOT NULL,
    reason      TEXT NOT NULL DEFAULT '',
    expires_at  TIMESTAMPTZ,
    created_by  UUID REFERENCES users(id) ON DELETE SET NULL,
    created_at  TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (block_type, target)
);

CREATE INDEX IF NOT EXISTS idx_security_blocklist_type_expires
    ON security_blocklist (block_type, expires_at);

ALTER TABLE redeem_codes
    ADD COLUMN IF NOT EXISTS batch_label TEXT NOT NULL DEFAULT '';

ALTER TABLE payment_orders
    ADD COLUMN IF NOT EXISTS currency TEXT NOT NULL DEFAULT 'CNY';

ALTER TABLE ai_usage_logs
    ADD COLUMN IF NOT EXISTS status     TEXT NOT NULL DEFAULT 'ok',
    ADD COLUMN IF NOT EXISTS error_code TEXT NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS latency_ms INT NOT NULL DEFAULT 0;

ALTER TABLE user_push_preferences
    ADD COLUMN IF NOT EXISTS timezone TEXT NOT NULL DEFAULT 'Asia/Shanghai';
