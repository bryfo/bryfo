-- 0004_mail_ux_and_rules.sql
-- Proton 级邮箱体验：退订头、SPF/DKIM/DMARC 验签摘要、撤回发送、签名与别名、
-- 追踪防护信任发件人、服务端分拣规则与隐私别名服务集成。

ALTER TABLE messages
    ADD COLUMN IF NOT EXISTS list_unsubscribe_url  TEXT,
    ADD COLUMN IF NOT EXISTS list_unsubscribe_post BOOLEAN NOT NULL DEFAULT FALSE,
    ADD COLUMN IF NOT EXISTS auth_results          JSONB,
    ADD COLUMN IF NOT EXISTS undo_token            TEXT,
    ADD COLUMN IF NOT EXISTS from_alias            TEXT;

CREATE INDEX IF NOT EXISTS idx_messages_undo_token
    ON messages(user_id, undo_token) WHERE undo_token IS NOT NULL;

ALTER TABLE mail_accounts
    ADD COLUMN IF NOT EXISTS signature_html    TEXT NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS signature_text    TEXT NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS send_as_aliases   JSONB NOT NULL DEFAULT '[]'::jsonb,
    ADD COLUMN IF NOT EXISTS undo_send_seconds INT NOT NULL DEFAULT 8;

CREATE TABLE IF NOT EXISTS trusted_senders (
    id             UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id        UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    sender_pattern TEXT NOT NULL,
    created_at     TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (user_id, sender_pattern)
);
CREATE INDEX IF NOT EXISTS idx_trusted_senders_user ON trusted_senders(user_id);

CREATE TABLE IF NOT EXISTS mail_rules (
    id         UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id    UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    name       TEXT NOT NULL,
    priority   INT NOT NULL DEFAULT 100,
    enabled    BOOLEAN NOT NULL DEFAULT TRUE,
    match_mode TEXT NOT NULL DEFAULT 'all' CHECK (match_mode IN ('all', 'any')),
    conditions JSONB NOT NULL DEFAULT '[]'::jsonb,
    actions    JSONB NOT NULL DEFAULT '[]'::jsonb,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS idx_mail_rules_user_priority
    ON mail_rules(user_id, enabled, priority ASC, created_at ASC);

CREATE TABLE IF NOT EXISTS privacy_alias_configs (
    user_id         UUID PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
    provider        TEXT NOT NULL CHECK (provider IN ('simplelogin', 'addy')),
    endpoint        TEXT NOT NULL,
    api_key_version INT NOT NULL DEFAULT 1,
    api_key_enc     BYTEA NOT NULL,
    updated_at      TIMESTAMPTZ NOT NULL DEFAULT now()
);
