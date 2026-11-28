-- 0010_billing_proration_stripe_and_gdpr.sql
-- 订阅升降级折算与宽限期、可选 Stripe Billing 字段、收据/退款扩展、GDPR 条款与风控开关

ALTER TABLE plans
    ADD COLUMN IF NOT EXISTS max_recipients_per_email INT NOT NULL DEFAULT 50,
    ADD COLUMN IF NOT EXISTS daily_send_limit         INT NOT NULL DEFAULT 300;

UPDATE plans SET max_recipients_per_email = 100, daily_send_limit = 1500 WHERE id = 'pro' AND max_recipients_per_email = 50;
UPDATE plans SET max_recipients_per_email = 250, daily_send_limit = 5000 WHERE id = 'ultra' AND max_recipients_per_email = 50;

ALTER TABLE user_subscriptions
    ADD COLUMN IF NOT EXISTS scheduled_plan_id      TEXT,
    ADD COLUMN IF NOT EXISTS grace_period_end       TIMESTAMPTZ,
    ADD COLUMN IF NOT EXISTS stripe_customer_id     TEXT,
    ADD COLUMN IF NOT EXISTS stripe_subscription_id TEXT,
    ADD COLUMN IF NOT EXISTS expiry_reminded_stage  INT NOT NULL DEFAULT 0;

CREATE INDEX IF NOT EXISTS idx_user_subs_stripe_sub
    ON user_subscriptions (stripe_subscription_id)
    WHERE stripe_subscription_id IS NOT NULL;

ALTER TABLE payment_orders
    ADD COLUMN IF NOT EXISTS proration_credit_cents BIGINT NOT NULL DEFAULT 0,
    ADD COLUMN IF NOT EXISTS refunded_at            TIMESTAMPTZ,
    ADD COLUMN IF NOT EXISTS refund_reason          TEXT,
    ADD COLUMN IF NOT EXISTS invoice_no             TEXT;

DO $$
BEGIN
    IF EXISTS (
        SELECT 1 FROM pg_constraint WHERE conname = 'payment_orders_status_check'
    ) THEN
        ALTER TABLE payment_orders DROP CONSTRAINT payment_orders_status_check;
    END IF;
    ALTER TABLE payment_orders
        ADD CONSTRAINT payment_orders_status_check
        CHECK (status IN ('pending', 'paid', 'expired', 'refunded', 'cancelled', 'failed'));
END $$;

CREATE UNIQUE INDEX IF NOT EXISTS idx_payment_orders_invoice_no
    ON payment_orders (invoice_no)
    WHERE invoice_no IS NOT NULL;

ALTER TABLE users
    ADD COLUMN IF NOT EXISTS tos_version             TEXT,
    ADD COLUMN IF NOT EXISTS tos_accepted_at         TIMESTAMPTZ,
    ADD COLUMN IF NOT EXISTS welcome_credits_claimed BOOLEAN NOT NULL DEFAULT FALSE;

UPDATE users
SET welcome_credits_claimed = TRUE
WHERE welcome_credits_claimed = FALSE
  AND EXISTS (SELECT 1 FROM credit_wallets cw WHERE cw.user_id = users.id);

ALTER TABLE api_tokens
    ADD COLUMN IF NOT EXISTS apply_privacy_filter BOOLEAN NOT NULL DEFAULT TRUE;
