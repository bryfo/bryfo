-- 0016_route_b_and_hardening.sql
-- 1) Align built-in plans (free, pro, ultra) to Route B pricing & quotas without clobbering custom admin edits.
-- 2) Relax mailserver_domains.min_plan_id check constraint to support custom admin plan slugs.
-- 3) Set user_push_preferences.timezone default to 'UTC'.

-- 1. Update plans table column defaults & seed/upgrade untouched built-in plans to Route B
ALTER TABLE plans
    ALTER COLUMN max_mail_accounts   SET DEFAULT 5,
    ALTER COLUMN storage_quota_bytes SET DEFAULT 1073741824, -- 1 GiB
    ALTER COLUMN allow_byok          SET DEFAULT TRUE;

INSERT INTO plans (
    id, name, description, monthly_price_cents, yearly_price_cents,
    monthly_usd_cents, yearly_usd_cents,
    max_mail_accounts, storage_quota_bytes, monthly_bonus_credits, monthly_free_classifications,
    allow_byok, allow_mcp, allow_personal_privacy, history_backfill_limit,
    max_recipients_per_email, daily_send_limit, is_active, sort_order
) VALUES
    ('free',  'Free',  'Personal starter tier: up to 5 mailboxes, 1 GiB storage, BYOK & monthly AI allowance', 0, 0,
     0, 0, 5, 1073741824, 200, 300, TRUE, FALSE, TRUE, 500, 50, 300, TRUE, 1),
    ('pro',   'Pro',   'Power users: 15 mailboxes, 10 GiB storage, BYOK, MCP access & 600 monthly AI credits', 500, 4800,
     200, 1500, 15, 10737418240, 600, 2000, TRUE, TRUE, TRUE, 5000, 100, 1500, TRUE, 2),
    ('ultra', 'Ultra', 'Heavy workflows & teams: 50 mailboxes, 50 GiB storage, BYOK, MCP & 2,000 monthly AI credits', 1500, 14800,
     400, 3900, 50, 53687091200, 2000, 10000, TRUE, TRUE, TRUE, 50000, 250, 5000, TRUE, 3)
ON CONFLICT (id) DO NOTHING;

-- Upgrade untouched legacy seed rows to Route B (preserves custom admin edits)
UPDATE plans
SET description                  = 'Personal starter tier: up to 5 mailboxes, 1 GiB storage, BYOK & monthly AI allowance',
    monthly_price_cents          = 0,
    yearly_price_cents           = 0,
    monthly_usd_cents            = 0,
    yearly_usd_cents             = 0,
    max_mail_accounts            = 5,
    storage_quota_bytes          = 1073741824,
    monthly_bonus_credits        = 200,
    monthly_free_classifications = 300,
    allow_byok                   = TRUE,
    allow_mcp                    = FALSE,
    allow_personal_privacy       = TRUE,
    updated_at                   = now()
WHERE id = 'free'
  AND monthly_price_cents = 0
  AND yearly_price_cents = 0
  AND max_mail_accounts = 2
  AND storage_quota_bytes = 524288000;

UPDATE plans
SET description                  = 'Power users: 15 mailboxes, 10 GiB storage, BYOK, MCP access & 600 monthly AI credits',
    monthly_price_cents          = 500,
    yearly_price_cents           = 4800,
    monthly_usd_cents            = 200,
    yearly_usd_cents             = 1500,
    max_mail_accounts            = 15,
    storage_quota_bytes          = 10737418240,
    monthly_bonus_credits        = 600,
    monthly_free_classifications = 2000,
    allow_byok                   = TRUE,
    allow_mcp                    = TRUE,
    allow_personal_privacy       = TRUE,
    updated_at                   = now()
WHERE id = 'pro'
  AND monthly_price_cents IN (1900, 2900)
  AND yearly_price_cents IN (19000, 19900, 29000);

UPDATE plans
SET description                  = 'Heavy workflows & teams: 50 mailboxes, 50 GiB storage, BYOK, MCP & 2,000 monthly AI credits',
    monthly_price_cents          = 1500,
    yearly_price_cents           = 14800,
    monthly_usd_cents            = 400,
    yearly_usd_cents             = 3900,
    max_mail_accounts            = 50,
    storage_quota_bytes          = 53687091200,
    monthly_bonus_credits        = 2000,
    monthly_free_classifications = 10000,
    allow_byok                   = TRUE,
    allow_mcp                    = TRUE,
    allow_personal_privacy       = TRUE,
    updated_at                   = now()
WHERE id = 'ultra'
  AND monthly_price_cents IN (4900, 9900)
  AND yearly_price_cents IN (49000, 99900);

-- 2. Relax mailserver_domains.min_plan_id check constraint to allow custom admin plan slugs
DO $$
DECLARE
    con RECORD;
BEGIN
    FOR con IN
        SELECT c.conname
        FROM pg_constraint c
        JOIN pg_class t ON t.oid = c.conrelid
        JOIN pg_namespace n ON n.oid = t.relnamespace
        WHERE n.nspname = 'public'
          AND t.relname = 'mailserver_domains'
          AND c.contype = 'c'
          AND pg_get_constraintdef(c.oid) ILIKE '%min_plan_id%'
    LOOP
        EXECUTE format('ALTER TABLE public.mailserver_domains DROP CONSTRAINT IF EXISTS %I', con.conname);
    END LOOP;

    ALTER TABLE public.mailserver_domains
        ADD CONSTRAINT mailserver_domains_min_plan_id_slug_check
        CHECK (min_plan_id ~ '^[a-z0-9][a-z0-9_-]{0,63}$');
END $$;

-- 3. Default Web Push quiet-hours timezone to UTC
ALTER TABLE user_push_preferences
    ALTER COLUMN timezone SET DEFAULT 'UTC';
