-- 0001_init.sql: Bryfo core schema (multi-tenant isolation, unified inbox, dynamic-dimension pgvector search, and MCP approval)

CREATE EXTENSION IF NOT EXISTS pgcrypto;
CREATE EXTENSION IF NOT EXISTS vector;
CREATE EXTENSION IF NOT EXISTS pg_trgm;

-- 1. 用户、认证与 MCP Token
CREATE TABLE IF NOT EXISTS users (
    id              UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    email           TEXT NOT NULL UNIQUE,
    display_name    TEXT NOT NULL,
    avatar_url      TEXT,
    password_hash   TEXT,
    role            TEXT NOT NULL DEFAULT 'member' CHECK (role IN ('admin', 'member')),
    totp_secret_enc BYTEA,
    totp_enabled    BOOLEAN NOT NULL DEFAULT FALSE,
    is_active       BOOLEAN NOT NULL DEFAULT TRUE,
    settings_json   JSONB NOT NULL DEFAULT '{}'::jsonb,
    created_at      TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at      TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE TABLE IF NOT EXISTS user_identities (
    id              UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id         UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    provider        TEXT NOT NULL,
    subject         TEXT NOT NULL,
    email           TEXT,
    created_at      TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (provider, subject)
);

CREATE TABLE IF NOT EXISTS invite_codes (
    id              UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    code_hash       TEXT NOT NULL UNIQUE,
    code_hint       TEXT NOT NULL DEFAULT '',
    created_by      UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    max_uses        INT NOT NULL DEFAULT 1,
    used_count      INT NOT NULL DEFAULT 0,
    expires_at      TIMESTAMPTZ,
    revoked_at      TIMESTAMPTZ,
    created_at      TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE TABLE IF NOT EXISTS api_tokens (
    id                  UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id             UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    name                TEXT NOT NULL,
    token_prefix        TEXT NOT NULL,
    token_hash          TEXT NOT NULL UNIQUE,
    scope               TEXT NOT NULL DEFAULT 'draft_only'
                        CHECK (scope IN ('read_only', 'draft_only', 'confirm_write', 'full')),
    allowed_account_ids UUID[],
    last_used_at        TIMESTAMPTZ,
    expires_at          TIMESTAMPTZ,
    revoked_at          TIMESTAMPTZ,
    created_at          TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS idx_api_tokens_user ON api_tokens(user_id);

-- 2. 邮箱连接、文件夹、线程、邮件、附件与标签
CREATE TABLE IF NOT EXISTS mail_accounts (
    id                    UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id               UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    email                 TEXT NOT NULL,
    display_name          TEXT NOT NULL,
    provider_preset       TEXT NOT NULL DEFAULT 'custom',
    auth_type             TEXT NOT NULL DEFAULT 'password' CHECK (auth_type IN ('password', 'xoauth2_google', 'xoauth2_microsoft')),
    imap_host             TEXT NOT NULL,
    imap_port             INT NOT NULL DEFAULT 993,
    imap_security         TEXT NOT NULL DEFAULT 'tls' CHECK (imap_security IN ('tls', 'starttls')),
    smtp_host             TEXT NOT NULL,
    smtp_port             INT NOT NULL DEFAULT 465,
    smtp_security         TEXT NOT NULL DEFAULT 'tls' CHECK (smtp_security IN ('tls', 'starttls')),
    username              TEXT NOT NULL,
    secret_key_version    INT NOT NULL DEFAULT 1,
    secret_enc            BYTEA NOT NULL,
    server_saves_sent     BOOLEAN NOT NULL DEFAULT FALSE,
    color_hex             TEXT NOT NULL DEFAULT '#6366f1',
    sync_status           TEXT NOT NULL DEFAULT 'idle' CHECK (sync_status IN ('idle', 'syncing', 'error', 'auth_required', 'paused')),
    last_error            TEXT,
    last_sync_at          TIMESTAMPTZ,
    created_at            TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at            TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (user_id, email)
);
CREATE INDEX IF NOT EXISTS idx_mail_accounts_user ON mail_accounts(user_id);

CREATE TABLE IF NOT EXISTS folders (
    id              UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id         UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    account_id      UUID NOT NULL REFERENCES mail_accounts(id) ON DELETE CASCADE,
    remote_path     TEXT NOT NULL,
    display_name    TEXT NOT NULL,
    role            TEXT NOT NULL DEFAULT 'custom'
                    CHECK (role IN ('inbox', 'sent', 'drafts', 'trash', 'spam', 'archive', 'starred', 'custom')),
    delimiter       TEXT NOT NULL DEFAULT '/',
    uid_validity    BIGINT NOT NULL DEFAULT 0,
    last_uid        BIGINT NOT NULL DEFAULT 0,
    unread_count    INT NOT NULL DEFAULT 0,
    total_count     INT NOT NULL DEFAULT 0,
    synced_at       TIMESTAMPTZ,
    UNIQUE (account_id, remote_path)
);
CREATE INDEX IF NOT EXISTS idx_folders_user_account ON folders(user_id, account_id);

CREATE TABLE IF NOT EXISTS threads (
    id                UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id           UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    account_id        UUID NOT NULL REFERENCES mail_accounts(id) ON DELETE CASCADE,
    thread_key        TEXT NOT NULL,
    subject           TEXT NOT NULL DEFAULT '',
    snippet           TEXT NOT NULL DEFAULT '',
    participants_json JSONB NOT NULL DEFAULT '[]'::jsonb,
    primary_sender    TEXT,
    message_count     INT NOT NULL DEFAULT 0,
    unread_count      INT NOT NULL DEFAULT 0,
    is_starred        BOOLEAN NOT NULL DEFAULT FALSE,
    has_attachments   BOOLEAN NOT NULL DEFAULT FALSE,
    primary_role      TEXT NOT NULL DEFAULT 'inbox',
    ai_category       TEXT,
    snoozed_until     TIMESTAMPTZ,
    last_message_at   TIMESTAMPTZ NOT NULL,
    created_at        TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at        TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (account_id, thread_key)
);
CREATE INDEX IF NOT EXISTS idx_threads_unified_inbox
    ON threads(user_id, primary_role, snoozed_until, last_message_at DESC);
CREATE INDEX IF NOT EXISTS idx_threads_account_inbox
    ON threads(account_id, primary_role, last_message_at DESC);
CREATE INDEX IF NOT EXISTS idx_threads_snoozed
    ON threads(snoozed_until) WHERE snoozed_until IS NOT NULL;

CREATE TABLE IF NOT EXISTS messages (
    id                UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id           UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    account_id        UUID NOT NULL REFERENCES mail_accounts(id) ON DELETE CASCADE,
    thread_id         UUID NOT NULL REFERENCES threads(id) ON DELETE CASCADE,
    folder_id         UUID NOT NULL REFERENCES folders(id) ON DELETE CASCADE,
    imap_uid          BIGINT,
    rfc_message_id    TEXT,
    in_reply_to       TEXT,
    references_ids    TEXT[] NOT NULL DEFAULT '{}',
    from_name         TEXT NOT NULL DEFAULT '',
    from_email        TEXT NOT NULL DEFAULT '',
    to_json           JSONB NOT NULL DEFAULT '[]'::jsonb,
    cc_json           JSONB NOT NULL DEFAULT '[]'::jsonb,
    bcc_json          JSONB NOT NULL DEFAULT '[]'::jsonb,
    reply_to_json     JSONB NOT NULL DEFAULT '[]'::jsonb,
    subject           TEXT NOT NULL DEFAULT '',
    snippet           TEXT NOT NULL DEFAULT '',
    body_text         TEXT NOT NULL DEFAULT '',
    body_html_clean   TEXT NOT NULL DEFAULT '',
    search_text       TEXT NOT NULL DEFAULT '',
    raw_blob_key      TEXT,
    size_bytes        BIGINT NOT NULL DEFAULT 0,
    is_read           BOOLEAN NOT NULL DEFAULT FALSE,
    is_starred        BOOLEAN NOT NULL DEFAULT FALSE,
    is_draft          BOOLEAN NOT NULL DEFAULT FALSE,
    send_status       TEXT CHECK (send_status IN ('draft', 'scheduled', 'queued', 'sent', 'failed')),
    scheduled_send_at TIMESTAMPTZ,
    sent_at           TIMESTAMPTZ NOT NULL,
    received_at       TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (folder_id, imap_uid)
);
CREATE INDEX IF NOT EXISTS idx_messages_thread ON messages(thread_id, sent_at ASC);
CREATE INDEX IF NOT EXISTS idx_messages_user_rfc ON messages(account_id, rfc_message_id);
CREATE INDEX IF NOT EXISTS idx_messages_search_trgm ON messages USING GIN (search_text gin_trgm_ops);
CREATE INDEX IF NOT EXISTS idx_messages_scheduled_send
    ON messages(scheduled_send_at) WHERE send_status = 'scheduled';

CREATE TABLE IF NOT EXISTS attachments (
    id              UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id         UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    message_id      UUID NOT NULL REFERENCES messages(id) ON DELETE CASCADE,
    filename        TEXT NOT NULL,
    content_type    TEXT NOT NULL,
    size_bytes      BIGINT NOT NULL DEFAULT 0,
    content_id      TEXT,
    is_inline       BOOLEAN NOT NULL DEFAULT FALSE,
    blob_key        TEXT NOT NULL,
    created_at      TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS idx_attachments_message ON attachments(message_id);

CREATE TABLE IF NOT EXISTS labels (
    id              UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id         UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    name            TEXT NOT NULL,
    color_hex       TEXT NOT NULL DEFAULT '#64748b',
    imap_keyword    TEXT,
    created_at      TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (user_id, name)
);

CREATE TABLE IF NOT EXISTS message_labels (
    message_id      UUID NOT NULL REFERENCES messages(id) ON DELETE CASCADE,
    label_id        UUID NOT NULL REFERENCES labels(id) ON DELETE CASCADE,
    PRIMARY KEY (message_id, label_id)
);

-- 3. 效率与附加功能
CREATE TABLE IF NOT EXISTS mail_notes (
    id              UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id         UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    thread_id       UUID NOT NULL REFERENCES threads(id) ON DELETE CASCADE,
    content         TEXT NOT NULL,
    color           TEXT NOT NULL DEFAULT 'default',
    is_pinned       BOOLEAN NOT NULL DEFAULT FALSE,
    created_at      TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at      TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS idx_mail_notes_thread ON mail_notes(user_id, thread_id);

CREATE TABLE IF NOT EXISTS mail_templates (
    id              UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id         UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    name            TEXT NOT NULL,
    subject         TEXT NOT NULL DEFAULT '',
    body_html       TEXT NOT NULL DEFAULT '',
    created_at      TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at      TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS idx_mail_templates_user ON mail_templates(user_id);

CREATE TABLE IF NOT EXISTS push_subscriptions (
    id              UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id         UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    endpoint        TEXT NOT NULL UNIQUE,
    p256dh_key      TEXT NOT NULL,
    auth_key        TEXT NOT NULL,
    user_agent      TEXT,
    created_at      TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS idx_push_subs_user ON push_subscriptions(user_id);

CREATE TABLE IF NOT EXISTS bimi_cache (
    domain          TEXT PRIMARY KEY,
    status          TEXT NOT NULL CHECK (status IN ('bimi', 'favicon', 'none')),
    blob_key        TEXT,
    content_type    TEXT,
    expires_at      TIMESTAMPTZ NOT NULL,
    updated_at      TIMESTAMPTZ NOT NULL DEFAULT now()
);

-- 4. AI 可变维度向量检索、对话与 MCP 写操作审批
CREATE TABLE IF NOT EXISTS embedding_models (
    id              SERIAL PRIMARY KEY,
    base_url        TEXT NOT NULL,
    model_name      TEXT NOT NULL,
    dimensions      INT NOT NULL CHECK (dimensions > 0 AND dimensions <= 16000),
    index_name      TEXT NOT NULL UNIQUE,
    status          TEXT NOT NULL DEFAULT 'building'
                    CHECK (status IN ('active', 'building', 'deprecated', 'failed')),
    total_messages  INT NOT NULL DEFAULT 0,
    done_messages   INT NOT NULL DEFAULT 0,
    last_error      TEXT,
    activated_at    TIMESTAMPTZ,
    created_at      TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE UNIQUE INDEX IF NOT EXISTS idx_embedding_models_single_active
    ON embedding_models(status) WHERE status = 'active';

CREATE TABLE IF NOT EXISTS message_embeddings (
    id              UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id         UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    account_id      UUID NOT NULL REFERENCES mail_accounts(id) ON DELETE CASCADE,
    message_id      UUID NOT NULL REFERENCES messages(id) ON DELETE CASCADE,
    model_id        INT NOT NULL REFERENCES embedding_models(id) ON DELETE CASCADE,
    chunk_index     INT NOT NULL DEFAULT 0,
    chunk_text      TEXT NOT NULL,
    embedding       vector NOT NULL,
    created_at      TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (message_id, chunk_index, model_id)
);
CREATE INDEX IF NOT EXISTS idx_msg_emb_user_model ON message_embeddings(user_id, model_id, account_id);

CREATE TABLE IF NOT EXISTS ai_conversations (
    id                UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id           UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    title             TEXT NOT NULL DEFAULT 'New Chat',
    context_thread_id UUID REFERENCES threads(id) ON DELETE SET NULL,
    created_at        TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at        TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS idx_ai_conv_user ON ai_conversations(user_id, updated_at DESC);

CREATE TABLE IF NOT EXISTS ai_messages (
    id              UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    conversation_id UUID NOT NULL REFERENCES ai_conversations(id) ON DELETE CASCADE,
    role            TEXT NOT NULL CHECK (role IN ('user', 'assistant', 'tool')),
    content         TEXT NOT NULL DEFAULT '',
    tool_calls_json JSONB,
    created_at      TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS idx_ai_msg_conv ON ai_messages(conversation_id, created_at ASC);

CREATE TABLE IF NOT EXISTS mcp_pending_actions (
    id              UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id         UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    token_id        UUID NOT NULL REFERENCES api_tokens(id) ON DELETE CASCADE,
    tool_name       TEXT NOT NULL,
    payload_json    JSONB NOT NULL,
    status          TEXT NOT NULL DEFAULT 'pending'
                    CHECK (status IN ('pending', 'approved', 'rejected', 'executed', 'expired', 'failed')),
    result_text     TEXT,
    expires_at      TIMESTAMPTZ NOT NULL,
    decided_at      TIMESTAMPTZ,
    created_at      TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS idx_mcp_pending_user ON mcp_pending_actions(user_id, status, created_at DESC);
