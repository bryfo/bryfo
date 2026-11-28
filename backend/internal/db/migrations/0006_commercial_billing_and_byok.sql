-- 0006_commercial_billing_and_byok.sql
-- Commercial multi-tenant plans, dual-pool credit wallet & immutable ledger,
-- site AI model pricing, encrypted user BYOK AI configs, orders, packages, and redeem codes.

CREATE TABLE IF NOT EXISTS plans (
    id                          TEXT PRIMARY KEY,
    name                        TEXT NOT NULL,
    description                 TEXT NOT NULL DEFAULT '',
    monthly_price_cents         INT NOT NULL DEFAULT 0,
    yearly_price_cents          INT NOT NULL DEFAULT 0,
    max_mail_accounts           INT NOT NULL DEFAULT 2,
    storage_quota_bytes         BIGINT NOT NULL DEFAULT 524288000, -- 500 MiB
    monthly_bonus_credits       BIGINT NOT NULL DEFAULT 200,
    monthly_free_classifications INT NOT NULL DEFAULT 300,
    allow_byok                  BOOLEAN NOT NULL DEFAULT FALSE,
    allow_mcp                   BOOLEAN NOT NULL DEFAULT FALSE,
    allow_personal_privacy      BOOLEAN NOT NULL DEFAULT TRUE,
    history_backfill_limit      INT NOT NULL DEFAULT 500,
    is_active                   BOOLEAN NOT NULL DEFAULT TRUE,
    sort_order                  INT NOT NULL DEFAULT 0,
    created_at                  TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at                  TIMESTAMPTZ NOT NULL DEFAULT now()
);

INSERT INTO plans (
    id, name, description, monthly_price_cents, yearly_price_cents,
    max_mail_accounts, storage_quota_bytes, monthly_bonus_credits, monthly_free_classifications,
    allow_byok, allow_mcp, allow_personal_privacy, history_backfill_limit, is_active, sort_order
) VALUES
    ('free',  'Free',  'Personal starter tier with core multi-account webmail and monthly AI allowance', 0, 0,
     2, 524288000, 200, 300, FALSE, FALSE, TRUE, 500, TRUE, 1),
    ('pro',   'Pro',   'Power users: more accounts, 10 GiB storage, BYOK, MCP access & generous AI credits', 1900, 19000,
     10, 10737418240, 5000, 5000, TRUE, TRUE, TRUE, 5000, TRUE, 2),
    ('ultra', 'Ultra', 'Heavy workflows & teams: 50 accounts, 50 GiB storage, BYOK, MCP & maximum AI credits', 4900, 49000,
     50, 53687091200, 25000, 50000, TRUE, TRUE, TRUE, 50000, TRUE, 3)
ON CONFLICT (id) DO NOTHING;

CREATE TABLE IF NOT EXISTS user_subscriptions (
    user_id                    UUID PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
    plan_id                    TEXT NOT NULL REFERENCES plans(id) DEFAULT 'free',
    status                     TEXT NOT NULL DEFAULT 'active' CHECK (status IN ('active', 'expired', 'cancelled')),
    current_period_start       TIMESTAMPTZ NOT NULL DEFAULT now(),
    current_period_end         TIMESTAMPTZ,
    monthly_classify_used      INT NOT NULL DEFAULT 0,
    monthly_classify_reset_at  TIMESTAMPTZ NOT NULL DEFAULT (now() + INTERVAL '30 days'),
    updated_at                 TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE TABLE IF NOT EXISTS credit_wallets (
    user_id        UUID PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
    paid_credits   BIGINT NOT NULL DEFAULT 0,
    bonus_credits  BIGINT NOT NULL DEFAULT 0,
    updated_at     TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE TABLE IF NOT EXISTS credit_buckets (
    id                 UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id            UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    remaining_credits  BIGINT NOT NULL CHECK (remaining_credits >= 0),
    expires_at         TIMESTAMPTZ NOT NULL,
    source             TEXT NOT NULL DEFAULT 'plan_grant',
    created_at         TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX IF NOT EXISTS idx_credit_buckets_user_active
    ON credit_buckets (user_id, expires_at ASC)
    WHERE remaining_credits > 0;

CREATE TABLE IF NOT EXISTS credit_ledger (
    id               UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id          UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    delta_credits    BIGINT NOT NULL,
    balance_after    BIGINT NOT NULL,
    pool             TEXT NOT NULL CHECK (pool IN ('bonus', 'paid', 'mixed')),
    reason           TEXT NOT NULL,
    ref_id           TEXT NOT NULL DEFAULT '',
    idempotency_key  TEXT NOT NULL UNIQUE,
    meta_json        JSONB NOT NULL DEFAULT '{}'::jsonb,
    created_at       TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX IF NOT EXISTS idx_credit_ledger_user_created
    ON credit_ledger (user_id, created_at DESC);

CREATE TABLE IF NOT EXISTS ai_model_pricing (
    model_id                 TEXT PRIMARY KEY,
    display_name             TEXT NOT NULL,
    enabled                  BOOLEAN NOT NULL DEFAULT TRUE,
    min_plan_id              TEXT NOT NULL DEFAULT 'free',
    input_credits_per_1m     BIGINT NOT NULL DEFAULT 150,
    output_credits_per_1m    BIGINT NOT NULL DEFAULT 600,
    min_charge_credits       BIGINT NOT NULL DEFAULT 1,
    classify_fixed_credits   BIGINT NOT NULL DEFAULT 1,
    is_default_chat          BOOLEAN NOT NULL DEFAULT FALSE,
    is_default_classify      BOOLEAN NOT NULL DEFAULT FALSE,
    updated_at               TIMESTAMPTZ NOT NULL DEFAULT now()
);

INSERT INTO ai_model_pricing (
    model_id, display_name, enabled, min_plan_id,
    input_credits_per_1m, output_credits_per_1m, min_charge_credits, classify_fixed_credits,
    is_default_chat, is_default_classify
) VALUES
    ('*', 'Default Site Model', TRUE, 'free', 150, 600, 1, 1, TRUE, TRUE)
ON CONFLICT (model_id) DO NOTHING;

CREATE TABLE IF NOT EXISTS user_ai_configs (
    user_id              UUID PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
    mode                 TEXT NOT NULL DEFAULT 'site' CHECK (mode IN ('site', 'byok')),
    site_chat_model      TEXT NOT NULL DEFAULT '',
    byok_base_url        TEXT NOT NULL DEFAULT '',
    byok_api_key_version INT NOT NULL DEFAULT 0,
    byok_api_key_enc     BYTEA,
    byok_chat_model      TEXT NOT NULL DEFAULT '',
    byok_classify_model  TEXT NOT NULL DEFAULT '',
    byok_user_agent      TEXT NOT NULL DEFAULT '',
    updated_at           TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE TABLE IF NOT EXISTS credit_packages (
    id              TEXT PRIMARY KEY,
    name            TEXT NOT NULL,
    description     TEXT NOT NULL DEFAULT '',
    price_cents     INT NOT NULL CHECK (price_cents > 0),
    credits_amount  BIGINT NOT NULL CHECK (credits_amount > 0),
    bonus_credits   BIGINT NOT NULL DEFAULT 0,
    is_active       BOOLEAN NOT NULL DEFAULT TRUE,
    sort_order      INT NOT NULL DEFAULT 0,
    created_at      TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at      TIMESTAMPTZ NOT NULL DEFAULT now()
);

INSERT INTO credit_packages (id, name, description, price_cents, credits_amount, bonus_credits, is_active, sort_order) VALUES
    ('pack_starter', '1,000 Credits',  'Starter AI credit pack (never expires)', 1000, 1000, 0, TRUE, 1),
    ('pack_plus',    '6,000 Credits',  'Popular AI credit pack (+20% value)',    5000, 6000, 0, TRUE, 2),
    ('pack_max',     '28,000 Credits', 'Best value credit pack (+40% value)',   20000, 28000, 0, TRUE, 3)
ON CONFLICT (id) DO NOTHING;

CREATE TABLE IF NOT EXISTS payment_orders (
    id                 UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    order_no           TEXT NOT NULL UNIQUE,
    user_id            UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    provider           TEXT NOT NULL,
    channel            TEXT NOT NULL,
    product_type       TEXT NOT NULL CHECK (product_type IN ('credits_pack', 'plan_monthly', 'plan_yearly')),
    product_id         TEXT NOT NULL,
    amount_cents       INT NOT NULL CHECK (amount_cents > 0),
    credits_granted    BIGINT NOT NULL DEFAULT 0,
    plan_days          INT NOT NULL DEFAULT 0,
    status             TEXT NOT NULL DEFAULT 'pending' CHECK (status IN ('pending', 'paid', 'expired', 'refunded')),
    provider_trade_no  TEXT NOT NULL DEFAULT '',
    pay_url            TEXT NOT NULL DEFAULT '',
    qr_code            TEXT NOT NULL DEFAULT '',
    paid_at            TIMESTAMPTZ,
    expires_at         TIMESTAMPTZ NOT NULL DEFAULT (now() + INTERVAL '30 minutes'),
    created_at         TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX IF NOT EXISTS idx_payment_orders_user_created
    ON payment_orders (user_id, created_at DESC);

CREATE INDEX IF NOT EXISTS idx_payment_orders_status_created
    ON payment_orders (status, created_at DESC);

CREATE TABLE IF NOT EXISTS redeem_codes (
    id              UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    code_hash       TEXT NOT NULL UNIQUE,
    code_hint       TEXT NOT NULL DEFAULT '',
    reward_type     TEXT NOT NULL CHECK (reward_type IN ('credits', 'plan_days')),
    credits_amount  BIGINT NOT NULL DEFAULT 0,
    plan_id         TEXT NOT NULL DEFAULT '',
    plan_days       INT NOT NULL DEFAULT 0,
    max_uses        INT NOT NULL DEFAULT 1 CHECK (max_uses > 0),
    used_count      INT NOT NULL DEFAULT 0 CHECK (used_count >= 0),
    expires_at      TIMESTAMPTZ,
    revoked_at      TIMESTAMPTZ,
    created_by      UUID REFERENCES users(id) ON DELETE SET NULL,
    created_at      TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX IF NOT EXISTS idx_redeem_codes_created
    ON redeem_codes (created_at DESC);
