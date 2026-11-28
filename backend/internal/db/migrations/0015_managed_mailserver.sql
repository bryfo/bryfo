-- 0015_managed_mailserver.sql
-- Admin Self-Hosted Mail Server (Stalwart v1.2.1 Control Plane)
-- Idempotent migration: creates mailserver_domains, managed_mailboxes, mailserver_cleanup_tasks,
-- and extends mail_accounts with is_managed.

ALTER TABLE mail_accounts
    ADD COLUMN IF NOT EXISTS is_managed BOOLEAN NOT NULL DEFAULT FALSE;

CREATE INDEX IF NOT EXISTS idx_mail_accounts_user_managed
    ON mail_accounts (user_id, is_managed);

CREATE TABLE IF NOT EXISTS mailserver_domains (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    provider_id UUID NOT NULL,
    domain TEXT NOT NULL UNIQUE,
    stalwart_domain_id TEXT NOT NULL DEFAULT '',
    dkim_selector TEXT NOT NULL,
    dkim_algorithm TEXT NOT NULL DEFAULT 'ed25519'
        CHECK (dkim_algorithm IN ('ed25519', 'rsa2048')),
    dkim_stalwart_id TEXT NOT NULL DEFAULT '',
    dkim_public_key TEXT NOT NULL DEFAULT '',
    verify_token TEXT NOT NULL,
    allocation_mode TEXT NOT NULL DEFAULT 'admin_only'
        CHECK (allocation_mode IN ('admin_only', 'self_claim')),
    min_plan_id TEXT NOT NULL DEFAULT 'pro'
        CHECK (min_plan_id IN ('free', 'pro', 'ultra')),
    max_mailboxes_per_user INT NOT NULL DEFAULT 1
        CHECK (max_mailboxes_per_user BETWEEN 1 AND 50),
    default_quota_bytes BIGINT NOT NULL DEFAULT 1073741824
        CHECK (default_quota_bytes > 0),
    custom_reserved_localparts JSONB NOT NULL DEFAULT '[]'::jsonb,
    is_active BOOLEAN NOT NULL DEFAULT TRUE,
    status TEXT NOT NULL DEFAULT 'provisioning'
        CHECK (status IN ('provisioning', 'active', 'deleting', 'failed')),
    dns_verified BOOLEAN NOT NULL DEFAULT FALSE,
    dns_verified_at TIMESTAMPTZ,
    dns_checked_at TIMESTAMPTZ,
    last_dns_check JSONB NOT NULL DEFAULT '[]'::jsonb,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX IF NOT EXISTS idx_mailserver_domains_provider
    ON mailserver_domains (provider_id, created_at DESC, id DESC);

CREATE TABLE IF NOT EXISTS managed_mailboxes (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    provider_id UUID NOT NULL,
    domain_id UUID NOT NULL REFERENCES mailserver_domains(id) ON DELETE RESTRICT,
    user_id UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    mail_account_id UUID UNIQUE REFERENCES mail_accounts(id) ON DELETE SET NULL,
    localpart TEXT NOT NULL,
    email TEXT NOT NULL UNIQUE,
    display_name TEXT NOT NULL DEFAULT '',
    color_hex TEXT NOT NULL DEFAULT '#6366f1',
    stalwart_account_id TEXT NOT NULL DEFAULT '',
    primary_credential_id TEXT NOT NULL DEFAULT '',
    external_credential_id TEXT NOT NULL DEFAULT '',
    quota_bytes BIGINT NOT NULL CHECK (quota_bytes > 0),
    status TEXT NOT NULL DEFAULT 'provisioning'
        CHECK (status IN ('provisioning', 'active', 'suspended', 'deleting', 'failed')),
    send_disabled_reasons JSONB NOT NULL DEFAULT '[]'::jsonb,
    external_client_enabled BOOLEAN NOT NULL DEFAULT FALSE,
    state_version BIGINT NOT NULL DEFAULT 1,
    created_by TEXT NOT NULL CHECK (created_by IN ('admin', 'self_claim')),
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX IF NOT EXISTS idx_managed_mailboxes_user_domain
    ON managed_mailboxes (user_id, domain_id);

CREATE INDEX IF NOT EXISTS idx_managed_mailboxes_domain_created
    ON managed_mailboxes (domain_id, created_at DESC, id DESC);

CREATE INDEX IF NOT EXISTS idx_managed_mailboxes_status_created
    ON managed_mailboxes (status, created_at DESC, id DESC);

-- Durable async operation & upstream reconciliation queue.
-- Intentionally has NO foreign-key CASCADE to users or managed_mailboxes so upstream
-- suspension/destruction tasks survive local user deletion even if Stalwart is briefly offline.
CREATE TABLE IF NOT EXISTS mailserver_cleanup_tasks (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    provider_id UUID NOT NULL,
    kind TEXT NOT NULL CHECK (kind IN (
        'domain_create',
        'domain_delete',
        'account_provision',
        'account_update',
        'account_suspend',
        'account_restore',
        'account_destroy',
        'credential_revoke',
        'orphan_reconcile'
    )),
    status TEXT NOT NULL DEFAULT 'pending' CHECK (status IN (
        'pending',
        'running',
        'retrying',
        'succeeded',
        'failed',
        'superseded'
    )),
    actor_user_id UUID,
    target_user_id UUID,
    domain_id UUID,
    mailbox_id UUID,
    mail_account_id UUID,
    stalwart_object_id TEXT NOT NULL DEFAULT '',
    email TEXT NOT NULL DEFAULT '',
    state_version BIGINT NOT NULL DEFAULT 0,
    route_scope TEXT NOT NULL DEFAULT '',
    idempotency_key TEXT NOT NULL DEFAULT '',
    request_hash TEXT NOT NULL DEFAULT '',
    payload JSONB NOT NULL DEFAULT '{}'::jsonb,
    attempts INT NOT NULL DEFAULT 0,
    lease_expires_at TIMESTAMPTZ,
    next_retry_at TIMESTAMPTZ,
    error_code TEXT,
    last_error TEXT,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX IF NOT EXISTS idx_mailserver_cleanup_tasks_due
    ON mailserver_cleanup_tasks (status, next_retry_at, created_at ASC)
    WHERE status IN ('pending', 'retrying');

CREATE INDEX IF NOT EXISTS idx_mailserver_cleanup_tasks_created
    ON mailserver_cleanup_tasks (created_at DESC, id DESC);

CREATE INDEX IF NOT EXISTS idx_mailserver_cleanup_tasks_target_user
    ON mailserver_cleanup_tasks (target_user_id, created_at DESC)
    WHERE target_user_id IS NOT NULL;

CREATE UNIQUE INDEX IF NOT EXISTS idx_mailserver_cleanup_tasks_idempotency
    ON mailserver_cleanup_tasks (actor_user_id, route_scope, idempotency_key)
    WHERE idempotency_key <> '' AND actor_user_id IS NOT NULL;
