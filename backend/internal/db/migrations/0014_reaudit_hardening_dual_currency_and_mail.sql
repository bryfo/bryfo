-- 0014_reaudit_hardening_dual_currency_and_mail.sql
-- Post-reaudit v2 hardening:
-- 1) Immutable security_audit_logs DELETE/TRUNCATE + full forensic column protection & indexes
-- 2) Dual-currency (CNY + USD) plan/package pricing, proration locking, and pre-upgrade rollback snapshots
-- 3) Mail schedule_token, draft from_alias, virtual \All folder marker, raw on-demand cache TTL, and push locale

-- 1. Harden security_audit_logs immutability trigger (block DELETE, TRUNCATE, and forensic column tampering)
CREATE OR REPLACE FUNCTION enforce_security_audit_logs_immutable()
RETURNS TRIGGER AS $$
BEGIN
    IF TG_OP = 'DELETE' OR TG_OP = 'TRUNCATE' THEN
        RAISE EXCEPTION 'security_audit_logs rows are immutable and cannot be deleted or truncated';
    END IF;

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
           AND NEW.created_at = OLD.created_at
           AND NEW.request_id = OLD.request_id
           AND NEW.session_id_hash = OLD.session_id_hash
           AND NEW.token_id IS NOT DISTINCT FROM OLD.token_id THEN
            RETURN NEW;
        END IF;
        RAISE EXCEPTION 'security_audit_logs rows are immutable and cannot be updated';
    END IF;

    RETURN NULL;
END;
$$ LANGUAGE plpgsql;

DROP TRIGGER IF EXISTS trg_security_audit_logs_immutable ON security_audit_logs;
CREATE TRIGGER trg_security_audit_logs_immutable
    BEFORE UPDATE OR DELETE ON security_audit_logs
    FOR EACH ROW
    EXECUTE FUNCTION enforce_security_audit_logs_immutable();

DROP TRIGGER IF EXISTS trg_security_audit_logs_no_truncate ON security_audit_logs;
CREATE TRIGGER trg_security_audit_logs_no_truncate
    BEFORE TRUNCATE ON security_audit_logs
    FOR EACH STATEMENT
    EXECUTE FUNCTION enforce_security_audit_logs_immutable();

CREATE INDEX IF NOT EXISTS idx_security_audit_session_created
    ON security_audit_logs (session_id_hash, created_at DESC)
    WHERE session_id_hash != '';

CREATE INDEX IF NOT EXISTS idx_security_audit_token_created
    ON security_audit_logs (token_id, created_at DESC)
    WHERE token_id IS NOT NULL;

-- 2. Dual-currency pricing (CNY + USD), pending-order proration guard & pre-upgrade rollback snapshot
ALTER TABLE plans
    ADD COLUMN IF NOT EXISTS monthly_usd_cents INT NOT NULL DEFAULT 0,
    ADD COLUMN IF NOT EXISTS yearly_usd_cents  INT NOT NULL DEFAULT 0;

UPDATE plans SET monthly_usd_cents = 500,  yearly_usd_cents = 5000  WHERE id = 'pro'   AND monthly_usd_cents = 0;
UPDATE plans SET monthly_usd_cents = 1200, yearly_usd_cents = 12000 WHERE id = 'ultra' AND monthly_usd_cents = 0;
UPDATE plans
SET monthly_usd_cents = GREATEST(100, ROUND(monthly_price_cents / 7.0)::INT),
    yearly_usd_cents  = CASE WHEN yearly_price_cents > 0 THEN GREATEST(100, ROUND(yearly_price_cents / 7.0)::INT) ELSE 0 END
WHERE monthly_price_cents > 0 AND monthly_usd_cents = 0;

ALTER TABLE credit_packages
    ADD COLUMN IF NOT EXISTS usd_price_cents INT NOT NULL DEFAULT 100;

UPDATE credit_packages SET usd_price_cents = 200  WHERE id = 'pack_starter' AND usd_price_cents = 100;
UPDATE credit_packages SET usd_price_cents = 900  WHERE id = 'pack_plus'    AND usd_price_cents = 100;
UPDATE credit_packages SET usd_price_cents = 3500 WHERE id = 'pack_max'     AND usd_price_cents = 100;
UPDATE credit_packages
SET usd_price_cents = GREATEST(100, ROUND(price_cents / 7.0)::INT)
WHERE id NOT IN ('pack_starter', 'pack_plus', 'pack_max') AND usd_price_cents = 100 AND price_cents > 0;

ALTER TABLE user_subscriptions
    ADD COLUMN IF NOT EXISTS paid_amount_cents INT  NOT NULL DEFAULT 0,
    ADD COLUMN IF NOT EXISTS paid_currency     TEXT NOT NULL DEFAULT 'CNY';

ALTER TABLE payment_orders
    ADD COLUMN IF NOT EXISTS expected_from_plan_id    TEXT,
    ADD COLUMN IF NOT EXISTS expected_period_end      TIMESTAMPTZ,
    ADD COLUMN IF NOT EXISTS prev_plan_snapshot       JSONB,
    ADD COLUMN IF NOT EXISTS stripe_payment_intent_id TEXT NOT NULL DEFAULT '';

CREATE INDEX IF NOT EXISTS idx_payment_orders_stripe_pi
    ON payment_orders (stripe_payment_intent_id)
    WHERE stripe_payment_intent_id != '';

ALTER TABLE ai_usage_logs
    ADD COLUMN IF NOT EXISTS route_mode TEXT NOT NULL DEFAULT 'site';

-- 3. Mail engine & Web Push schema enhancements
ALTER TABLE folders
    ADD COLUMN IF NOT EXISTS is_all_mail BOOLEAN NOT NULL DEFAULT FALSE;

UPDATE folders
SET is_all_mail = TRUE
WHERE is_all_mail = FALSE
  AND (
      lower(remote_path) IN ('[gmail]/all mail', '[gmail]/所有邮件', '[google mail]/all mail')
      OR lower(remote_path) LIKE '%/all mail'
  );

ALTER TABLE messages
    ADD COLUMN IF NOT EXISTS schedule_token   TEXT,
    ADD COLUMN IF NOT EXISTS from_alias       TEXT NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS raw_cached_until TIMESTAMPTZ;

ALTER TABLE user_push_preferences
    ADD COLUMN IF NOT EXISTS locale TEXT NOT NULL DEFAULT '';
