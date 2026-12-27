-- 0001_core_init.sql (SQLite): Bryfo core personal schema (33 core tables + FTS5 trigram index + local_jobs)
-- Strict column-for-column parity with PostgreSQL migrations 0001..0021 for all personal/core domains.

CREATE TABLE IF NOT EXISTS users (
    id                      TEXT PRIMARY KEY,
    email                   TEXT NOT NULL UNIQUE,
    display_name            TEXT NOT NULL,
    avatar_url              TEXT,
    password_hash           TEXT,
    role                    TEXT NOT NULL DEFAULT 'member' CHECK (role IN ('admin', 'member')),
    totp_secret_enc         BLOB,
    totp_enabled            INTEGER NOT NULL DEFAULT 0,
    is_active               INTEGER NOT NULL DEFAULT 1,
    settings_json           TEXT NOT NULL DEFAULT '{}',
    storage_used_bytes      INTEGER NOT NULL DEFAULT 0,
    email_verified_at       TEXT,
    last_active_at          TEXT,
    tos_version             TEXT,
    tos_accepted_at         TEXT,
    welcome_credits_claimed INTEGER NOT NULL DEFAULT 0,
    screener_enabled        INTEGER NOT NULL DEFAULT 0,
    created_at              TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%f000000Z', 'now')),
    updated_at              TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%f000000Z', 'now'))
);

CREATE TABLE IF NOT EXISTS api_tokens (
    id                   TEXT PRIMARY KEY,
    user_id              TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    name                 TEXT NOT NULL,
    token_prefix         TEXT NOT NULL,
    token_hash           TEXT NOT NULL UNIQUE,
    scope                TEXT NOT NULL DEFAULT 'draft_only'
                         CHECK (scope IN ('read_only', 'draft_only', 'confirm_write', 'full')),
    allowed_account_ids  TEXT,
    apply_privacy_filter INTEGER NOT NULL DEFAULT 1,
    created_ip           TEXT NOT NULL DEFAULT '',
    last_used_ip         TEXT NOT NULL DEFAULT '',
    last_used_ua         TEXT NOT NULL DEFAULT '',
    last_used_at         TEXT,
    expires_at           TEXT,
    revoked_at           TEXT,
    created_at           TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%f000000Z', 'now'))
);
CREATE INDEX IF NOT EXISTS idx_api_tokens_user ON api_tokens(user_id);

CREATE TABLE IF NOT EXISTS mail_accounts (
    id                 TEXT PRIMARY KEY,
    user_id            TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    email              TEXT NOT NULL,
    display_name       TEXT NOT NULL,
    provider_preset    TEXT NOT NULL DEFAULT 'custom',
    auth_type          TEXT NOT NULL DEFAULT 'password' CHECK (auth_type IN ('password', 'xoauth2_google', 'xoauth2_microsoft')),
    imap_host          TEXT NOT NULL,
    imap_port          INTEGER NOT NULL DEFAULT 993,
    imap_security      TEXT NOT NULL DEFAULT 'tls' CHECK (imap_security IN ('tls', 'starttls')),
    smtp_host          TEXT NOT NULL,
    smtp_port          INTEGER NOT NULL DEFAULT 465,
    smtp_security      TEXT NOT NULL DEFAULT 'tls' CHECK (smtp_security IN ('tls', 'starttls')),
    username           TEXT NOT NULL,
    secret_key_version INTEGER NOT NULL DEFAULT 1,
    secret_enc         BLOB NOT NULL,
    server_saves_sent  INTEGER NOT NULL DEFAULT 0,
    color_hex          TEXT NOT NULL DEFAULT '#6366f1',
    sync_status        TEXT NOT NULL DEFAULT 'idle' CHECK (sync_status IN ('idle', 'syncing', 'error', 'auth_required', 'paused')),
    last_error         TEXT,
    last_sync_at       TEXT,
    signature_html     TEXT NOT NULL DEFAULT '',
    signature_text     TEXT NOT NULL DEFAULT '',
    send_as_aliases    TEXT NOT NULL DEFAULT '[]',
    undo_send_seconds  INTEGER NOT NULL DEFAULT 8,
    is_managed         INTEGER NOT NULL DEFAULT 0,
    created_at         TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%f000000Z', 'now')),
    updated_at         TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%f000000Z', 'now')),
    UNIQUE (user_id, email)
);
CREATE INDEX IF NOT EXISTS idx_mail_accounts_user ON mail_accounts(user_id);

CREATE TABLE IF NOT EXISTS folders (
    id           TEXT PRIMARY KEY,
    user_id      TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    account_id   TEXT NOT NULL REFERENCES mail_accounts(id) ON DELETE CASCADE,
    remote_path  TEXT NOT NULL,
    display_name TEXT NOT NULL,
    role         TEXT NOT NULL DEFAULT 'custom'
                 CHECK (role IN ('inbox', 'sent', 'drafts', 'trash', 'spam', 'archive', 'starred', 'custom')),
    delimiter    TEXT NOT NULL DEFAULT '/',
    uid_validity INTEGER NOT NULL DEFAULT 0,
    last_uid     INTEGER NOT NULL DEFAULT 0,
    unread_count INTEGER NOT NULL DEFAULT 0,
    total_count  INTEGER NOT NULL DEFAULT 0,
    is_all_mail  INTEGER NOT NULL DEFAULT 0,
    synced_at    TEXT,
    UNIQUE (account_id, remote_path)
);
CREATE INDEX IF NOT EXISTS idx_folders_user_account ON folders(user_id, account_id);

CREATE TABLE IF NOT EXISTS threads (
    id                 TEXT PRIMARY KEY,
    user_id            TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    account_id         TEXT NOT NULL REFERENCES mail_accounts(id) ON DELETE CASCADE,
    thread_key         TEXT NOT NULL,
    subject            TEXT NOT NULL DEFAULT '',
    snippet            TEXT NOT NULL DEFAULT '',
    participants_json  TEXT NOT NULL DEFAULT '[]',
    primary_sender     TEXT,
    message_count      INTEGER NOT NULL DEFAULT 0,
    unread_count       INTEGER NOT NULL DEFAULT 0,
    is_starred         INTEGER NOT NULL DEFAULT 0,
    has_attachments    INTEGER NOT NULL DEFAULT 0,
    primary_role       TEXT NOT NULL DEFAULT 'inbox',
    ai_category        TEXT,
    snoozed_until      TEXT,
    followup_at        TEXT,
    followup_triggered INTEGER NOT NULL DEFAULT 0,
    screener_status    TEXT NOT NULL DEFAULT 'approved',
    last_message_at    TEXT NOT NULL,
    created_at         TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%f000000Z', 'now')),
    updated_at         TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%f000000Z', 'now')),
    UNIQUE (account_id, thread_key)
);
CREATE INDEX IF NOT EXISTS idx_threads_unified_inbox ON threads(user_id, primary_role, snoozed_until, last_message_at DESC);
CREATE INDEX IF NOT EXISTS idx_threads_account_inbox ON threads(account_id, primary_role, last_message_at DESC);
CREATE INDEX IF NOT EXISTS idx_threads_snoozed ON threads(snoozed_until) WHERE snoozed_until IS NOT NULL;
CREATE INDEX IF NOT EXISTS idx_threads_followup ON threads(followup_at) WHERE followup_at IS NOT NULL;

CREATE TABLE IF NOT EXISTS messages (
    id                    TEXT PRIMARY KEY,
    user_id               TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    account_id            TEXT NOT NULL REFERENCES mail_accounts(id) ON DELETE CASCADE,
    thread_id             TEXT NOT NULL REFERENCES threads(id) ON DELETE CASCADE,
    folder_id             TEXT NOT NULL REFERENCES folders(id) ON DELETE CASCADE,
    imap_uid              INTEGER,
    rfc_message_id        TEXT,
    in_reply_to           TEXT,
    references_ids        TEXT NOT NULL DEFAULT '[]',
    from_name             TEXT NOT NULL DEFAULT '',
    from_email            TEXT NOT NULL DEFAULT '',
    to_json               TEXT NOT NULL DEFAULT '[]',
    cc_json               TEXT NOT NULL DEFAULT '[]',
    bcc_json              TEXT NOT NULL DEFAULT '[]',
    reply_to_json         TEXT NOT NULL DEFAULT '[]',
    subject               TEXT NOT NULL DEFAULT '',
    snippet               TEXT NOT NULL DEFAULT '',
    body_text             TEXT NOT NULL DEFAULT '',
    body_html_clean       TEXT NOT NULL DEFAULT '',
    search_text           TEXT NOT NULL DEFAULT '',
    raw_blob_key          TEXT,
    size_bytes            INTEGER NOT NULL DEFAULT 0,
    is_read               INTEGER NOT NULL DEFAULT 0,
    is_starred            INTEGER NOT NULL DEFAULT 0,
    is_draft              INTEGER NOT NULL DEFAULT 0,
    send_status           TEXT CHECK (send_status IS NULL OR send_status IN ('draft', 'scheduled', 'queued', 'sending', 'sent', 'failed')),
    scheduled_send_at     TEXT,
    sent_at               TEXT NOT NULL,
    received_at           TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%f000000Z', 'now')),
    attachment_ids        TEXT NOT NULL DEFAULT '[]',
    send_error            TEXT,
    list_unsubscribe_url  TEXT,
    list_unsubscribe_post INTEGER NOT NULL DEFAULT 0,
    auth_results          TEXT,
    undo_token            TEXT,
    from_alias            TEXT NOT NULL DEFAULT '',
    raw_stored_remotely   INTEGER NOT NULL DEFAULT 0,
    raw_size_bytes        INTEGER NOT NULL DEFAULT 0,
    raw_blob_sha256       TEXT,
    calendar_event_json   TEXT,
    schedule_token        TEXT,
    raw_cached_until      TEXT,
    is_ai_predraft        INTEGER NOT NULL DEFAULT 0,
    otp_hint              TEXT,
    otp_code              TEXT,
    otp_checked           INTEGER NOT NULL DEFAULT 0,
    UNIQUE (folder_id, imap_uid)
);
CREATE INDEX IF NOT EXISTS idx_messages_thread ON messages(thread_id, sent_at ASC);
CREATE INDEX IF NOT EXISTS idx_messages_user_rfc ON messages(account_id, rfc_message_id);
CREATE INDEX IF NOT EXISTS idx_messages_scheduled_send ON messages(scheduled_send_at) WHERE send_status = 'scheduled';
CREATE INDEX IF NOT EXISTS idx_messages_user_sent ON messages(user_id, sent_at DESC);

CREATE TABLE IF NOT EXISTS attachments (
    id              TEXT PRIMARY KEY,
    user_id         TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    message_id      TEXT NOT NULL REFERENCES messages(id) ON DELETE CASCADE,
    filename        TEXT NOT NULL,
    content_type    TEXT NOT NULL,
    size_bytes      INTEGER NOT NULL DEFAULT 0,
    content_id      TEXT,
    is_inline       INTEGER NOT NULL DEFAULT 0,
    blob_key        TEXT NOT NULL,
    blob_sha256     TEXT,
    stored_remotely INTEGER NOT NULL DEFAULT 0,
    imap_part_spec  TEXT NOT NULL DEFAULT '',
    cached_until    TEXT,
    extracted_text  TEXT NOT NULL DEFAULT '',
    created_at      TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%f000000Z', 'now'))
);
CREATE INDEX IF NOT EXISTS idx_attachments_message ON attachments(message_id);

CREATE TABLE IF NOT EXISTS labels (
    id           TEXT PRIMARY KEY,
    user_id      TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    name         TEXT NOT NULL,
    color_hex    TEXT NOT NULL DEFAULT '#64748b',
    imap_keyword TEXT,
    created_at   TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%f000000Z', 'now')),
    UNIQUE (user_id, name)
);

CREATE TABLE IF NOT EXISTS message_labels (
    message_id TEXT NOT NULL REFERENCES messages(id) ON DELETE CASCADE,
    label_id   TEXT NOT NULL REFERENCES labels(id) ON DELETE CASCADE,
    PRIMARY KEY (message_id, label_id)
);

CREATE TABLE IF NOT EXISTS mail_notes (
    id         TEXT PRIMARY KEY,
    user_id    TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    thread_id  TEXT NOT NULL REFERENCES threads(id) ON DELETE CASCADE,
    content    TEXT NOT NULL,
    color      TEXT NOT NULL DEFAULT 'default',
    is_pinned  INTEGER NOT NULL DEFAULT 0,
    created_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%f000000Z', 'now')),
    updated_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%f000000Z', 'now'))
);
CREATE INDEX IF NOT EXISTS idx_mail_notes_thread ON mail_notes(user_id, thread_id);

CREATE TABLE IF NOT EXISTS mail_templates (
    id         TEXT PRIMARY KEY,
    user_id    TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    name       TEXT NOT NULL,
    subject    TEXT NOT NULL DEFAULT '',
    body_html  TEXT NOT NULL DEFAULT '',
    created_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%f000000Z', 'now')),
    updated_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%f000000Z', 'now'))
);
CREATE INDEX IF NOT EXISTS idx_mail_templates_user ON mail_templates(user_id);

CREATE TABLE IF NOT EXISTS push_subscriptions (
    id         TEXT PRIMARY KEY,
    user_id    TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    endpoint   TEXT NOT NULL UNIQUE,
    p256dh_key TEXT NOT NULL,
    auth_key   TEXT NOT NULL,
    user_agent TEXT,
    created_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%f000000Z', 'now'))
);
CREATE INDEX IF NOT EXISTS idx_push_subs_user ON push_subscriptions(user_id);

CREATE TABLE IF NOT EXISTS user_push_preferences (
    user_id              TEXT PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
    enabled              INTEGER NOT NULL DEFAULT 1,
    primary_only         INTEGER NOT NULL DEFAULT 0,
    hide_preview         INTEGER NOT NULL DEFAULT 0,
    quiet_hours_start    TEXT,
    quiet_hours_end      TEXT,
    disabled_account_ids TEXT NOT NULL DEFAULT '[]',
    timezone             TEXT NOT NULL DEFAULT 'UTC',
    locale               TEXT NOT NULL DEFAULT '',
    updated_at           TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%f000000Z', 'now'))
);

CREATE TABLE IF NOT EXISTS bimi_cache (
    domain       TEXT PRIMARY KEY,
    status       TEXT NOT NULL CHECK (status IN ('bimi', 'favicon', 'none')),
    blob_key     TEXT,
    content_type TEXT,
    expires_at   TEXT NOT NULL,
    updated_at   TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%f000000Z', 'now'))
);

CREATE TABLE IF NOT EXISTS embedding_models (
    id             INTEGER PRIMARY KEY AUTOINCREMENT,
    base_url       TEXT NOT NULL,
    model_name     TEXT NOT NULL,
    dimensions     INTEGER NOT NULL CHECK (dimensions > 0 AND dimensions <= 16000),
    index_name     TEXT NOT NULL UNIQUE,
    status         TEXT NOT NULL DEFAULT 'building' CHECK (status IN ('building', 'active', 'deprecated', 'failed')),
    total_messages INTEGER NOT NULL DEFAULT 0,
    done_messages  INTEGER NOT NULL DEFAULT 0,
    last_error     TEXT,
    activated_at   TEXT,
    created_at     TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%f000000Z', 'now')),
    updated_at     TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%f000000Z', 'now'))
);
CREATE UNIQUE INDEX IF NOT EXISTS idx_embedding_models_single_active
    ON embedding_models(status) WHERE status = 'active';

CREATE TABLE IF NOT EXISTS message_embeddings (
    id          TEXT PRIMARY KEY,
    user_id     TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    account_id  TEXT NOT NULL REFERENCES mail_accounts(id) ON DELETE CASCADE,
    message_id  TEXT NOT NULL REFERENCES messages(id) ON DELETE CASCADE,
    model_id    INTEGER NOT NULL REFERENCES embedding_models(id) ON DELETE CASCADE,
    chunk_index INTEGER NOT NULL DEFAULT 0,
    chunk_text  TEXT NOT NULL,
    embedding   BLOB NOT NULL,
    created_at  TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%f000000Z', 'now')),
    UNIQUE (message_id, chunk_index, model_id)
);
CREATE INDEX IF NOT EXISTS idx_msg_embeddings_user_model ON message_embeddings(user_id, model_id, account_id);

CREATE TABLE IF NOT EXISTS ai_conversations (
    id                TEXT PRIMARY KEY,
    user_id           TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    title             TEXT NOT NULL DEFAULT '',
    context_thread_id TEXT REFERENCES threads(id) ON DELETE SET NULL,
    created_at        TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%f000000Z', 'now')),
    updated_at        TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%f000000Z', 'now'))
);
CREATE INDEX IF NOT EXISTS idx_ai_convs_user ON ai_conversations(user_id, updated_at DESC);

CREATE TABLE IF NOT EXISTS ai_messages (
    id              TEXT PRIMARY KEY,
    conversation_id TEXT NOT NULL REFERENCES ai_conversations(id) ON DELETE CASCADE,
    role            TEXT NOT NULL CHECK (role IN ('user', 'assistant', 'tool')),
    content         TEXT NOT NULL DEFAULT '',
    tool_calls_json TEXT,
    created_at      TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%f000000Z', 'now'))
);
CREATE INDEX IF NOT EXISTS idx_ai_msgs_conv ON ai_messages(conversation_id, created_at ASC);

CREATE TABLE IF NOT EXISTS ai_digests (
    id               TEXT PRIMARY KEY,
    user_id          TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    period_label     TEXT NOT NULL DEFAULT '',
    window_start     TEXT NOT NULL,
    window_end       TEXT NOT NULL,
    thread_count     INTEGER NOT NULL DEFAULT 0,
    summary_markdown TEXT NOT NULL DEFAULT '',
    highlights_json  TEXT NOT NULL DEFAULT '[]',
    created_at       TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%f000000Z', 'now'))
);
CREATE INDEX IF NOT EXISTS idx_ai_digests_user ON ai_digests(user_id, created_at DESC);

CREATE TABLE IF NOT EXISTS ai_usage_logs (
    id                INTEGER PRIMARY KEY AUTOINCREMENT,
    user_id           TEXT REFERENCES users(id) ON DELETE SET NULL,
    feature           TEXT NOT NULL,
    model             TEXT NOT NULL DEFAULT '',
    prompt_tokens     INTEGER NOT NULL DEFAULT 0,
    completion_tokens INTEGER NOT NULL DEFAULT 0,
    total_tokens      INTEGER NOT NULL DEFAULT 0,
    privacy_hits      INTEGER NOT NULL DEFAULT 0,
    status            TEXT NOT NULL DEFAULT 'ok',
    error_code        TEXT NOT NULL DEFAULT '',
    latency_ms        INTEGER NOT NULL DEFAULT 0,
    route_mode        TEXT NOT NULL DEFAULT 'site',
    created_at        TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%f000000Z', 'now'))
);
CREATE INDEX IF NOT EXISTS idx_ai_usage_user ON ai_usage_logs(user_id, created_at DESC);

CREATE TABLE IF NOT EXISTS mcp_pending_actions (
    id           TEXT PRIMARY KEY,
    user_id      TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    token_id     TEXT REFERENCES api_tokens(id) ON DELETE SET NULL,
    tool_name    TEXT NOT NULL,
    payload_json TEXT NOT NULL,
    status       TEXT NOT NULL DEFAULT 'pending' CHECK (status IN ('pending', 'approved', 'rejected', 'executed', 'expired', 'failed')),
    result_text  TEXT,
    expires_at   TEXT NOT NULL,
    decided_at   TEXT,
    created_at   TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%f000000Z', 'now'))
);
CREATE INDEX IF NOT EXISTS idx_mcp_pending_user ON mcp_pending_actions(user_id, status, created_at DESC);

CREATE TABLE IF NOT EXISTS system_settings (
    key        TEXT PRIMARY KEY,
    value_text TEXT,
    is_secret  INTEGER NOT NULL DEFAULT 0,
    secret_ver INTEGER NOT NULL DEFAULT 0,
    secret_enc BLOB,
    updated_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%f000000Z', 'now'))
);

CREATE TABLE IF NOT EXISTS upload_blobs (
    id           TEXT PRIMARY KEY,
    user_id      TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    filename     TEXT NOT NULL,
    content_type TEXT NOT NULL,
    size_bytes   INTEGER NOT NULL DEFAULT 0,
    blob_key     TEXT NOT NULL,
    created_at   TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%f000000Z', 'now'))
);
CREATE INDEX IF NOT EXISTS idx_upload_blobs_user ON upload_blobs(user_id, created_at DESC);

CREATE TABLE IF NOT EXISTS blob_objects (
    sha256             TEXT PRIMARY KEY,
    storage_backend    TEXT NOT NULL DEFAULT 'local',
    storage_key        TEXT NOT NULL,
    size_bytes         INTEGER NOT NULL DEFAULT 0,
    ref_count          INTEGER NOT NULL DEFAULT 0,
    is_ephemeral_cache INTEGER NOT NULL DEFAULT 0,
    last_accessed_at   TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%f000000Z', 'now')),
    zeroed_at          TEXT,
    created_at         TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%f000000Z', 'now'))
);
CREATE INDEX IF NOT EXISTS idx_blob_objects_zeroed ON blob_objects(zeroed_at) WHERE zeroed_at IS NOT NULL;

CREATE TABLE IF NOT EXISTS trusted_senders (
    id             TEXT PRIMARY KEY,
    user_id        TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    sender_pattern TEXT NOT NULL,
    created_at     TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%f000000Z', 'now')),
    UNIQUE (user_id, sender_pattern)
);

CREATE TABLE IF NOT EXISTS mail_rules (
    id         TEXT PRIMARY KEY,
    user_id    TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    name       TEXT NOT NULL,
    priority   INTEGER NOT NULL DEFAULT 100,
    enabled    INTEGER NOT NULL DEFAULT 1,
    match_mode TEXT NOT NULL DEFAULT 'all' CHECK (match_mode IN ('all', 'any')),
    conditions TEXT NOT NULL DEFAULT '[]',
    actions    TEXT NOT NULL DEFAULT '[]',
    created_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%f000000Z', 'now')),
    updated_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%f000000Z', 'now'))
);
CREATE INDEX IF NOT EXISTS idx_mail_rules_user ON mail_rules(user_id, priority ASC);

CREATE TABLE IF NOT EXISTS privacy_alias_configs (
    user_id         TEXT PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
    provider        TEXT NOT NULL,
    endpoint        TEXT NOT NULL DEFAULT '',
    api_key_version INTEGER NOT NULL DEFAULT 1,
    api_key_enc     BLOB NOT NULL,
    updated_at      TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%f000000Z', 'now'))
);

CREATE TABLE IF NOT EXISTS privacy_filter_stats (
    stat_date     TEXT NOT NULL,
    kind          TEXT NOT NULL,
    feature       TEXT NOT NULL,
    hit_count     INTEGER NOT NULL DEFAULT 0,
    request_count INTEGER NOT NULL DEFAULT 0,
    updated_at    TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%f000000Z', 'now')),
    PRIMARY KEY (stat_date, kind, feature)
);

CREATE TABLE IF NOT EXISTS user_privacy_configs (
    user_id           TEXT PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
    enabled           INTEGER NOT NULL DEFAULT 1,
    mode              TEXT NOT NULL DEFAULT 'obfuscate',
    allowlist_json    TEXT NOT NULL DEFAULT '[]',
    custom_rules_json TEXT NOT NULL DEFAULT '[]',
    updated_at        TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%f000000Z', 'now'))
);

CREATE TABLE IF NOT EXISTS user_ai_configs (
    user_id                 TEXT PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
    mode                    TEXT NOT NULL DEFAULT 'site' CHECK (mode IN ('site', 'byok')),
    site_chat_model         TEXT NOT NULL DEFAULT '',
    byok_base_url           TEXT NOT NULL DEFAULT '',
    byok_api_key_version    INTEGER NOT NULL DEFAULT 0,
    byok_api_key_enc        BLOB,
    byok_chat_model         TEXT NOT NULL DEFAULT '',
    byok_classify_model     TEXT NOT NULL DEFAULT '',
    byok_user_agent         TEXT NOT NULL DEFAULT '',
    writing_style_enabled   INTEGER NOT NULL DEFAULT 0,
    writing_style_profile   TEXT NOT NULL DEFAULT '',
    writing_style_updated_at TEXT,
    auto_predraft_enabled   INTEGER NOT NULL DEFAULT 0,
    digest_enabled          INTEGER NOT NULL DEFAULT 0,
    updated_at              TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%f000000Z', 'now'))
);

CREATE TABLE IF NOT EXISTS contacts (
    id                TEXT PRIMARY KEY,
    user_id           TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    email             TEXT NOT NULL,
    display_name      TEXT NOT NULL DEFAULT '',
    interaction_count INTEGER NOT NULL DEFAULT 0,
    last_contacted_at TEXT,
    notes             TEXT NOT NULL DEFAULT '',
    created_at        TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%f000000Z', 'now')),
    updated_at        TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%f000000Z', 'now')),
    UNIQUE (user_id, email)
);

CREATE TABLE IF NOT EXISTS screener_senders (
    id           TEXT PRIMARY KEY,
    user_id      TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    sender_match TEXT NOT NULL,
    decision     TEXT NOT NULL CHECK (decision IN ('allow', 'block')),
    display_name TEXT NOT NULL DEFAULT '',
    sample_subj  TEXT NOT NULL DEFAULT '',
    created_at   TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%f000000Z', 'now')),
    updated_at   TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%f000000Z', 'now')),
    UNIQUE (user_id, sender_match)
);

CREATE TABLE IF NOT EXISTS unsubscribed_senders (
    user_id         TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    sender_email    TEXT NOT NULL,
    method          TEXT NOT NULL DEFAULT 'one_click',
    unsubscribed_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%f000000Z', 'now')),
    PRIMARY KEY (user_id, sender_email)
);

-- SQLite FTS5 trigram full-text index for fast CJK + Latin substring search (replaces pg_trgm).
CREATE VIRTUAL TABLE IF NOT EXISTS messages_fts USING fts5(
    message_id UNINDEXED,
    user_id UNINDEXED,
    subject,
    search_text,
    tokenize='trigram'
);

CREATE TRIGGER IF NOT EXISTS trg_messages_fts_ai AFTER INSERT ON messages BEGIN
    INSERT INTO messages_fts (message_id, user_id, subject, search_text)
    VALUES (NEW.id, NEW.user_id, NEW.subject, NEW.search_text);
END;

CREATE TRIGGER IF NOT EXISTS trg_messages_fts_ad AFTER DELETE ON messages BEGIN
    DELETE FROM messages_fts WHERE message_id = OLD.id;
END;

CREATE TRIGGER IF NOT EXISTS trg_messages_fts_au AFTER UPDATE OF subject, search_text ON messages BEGIN
    DELETE FROM messages_fts WHERE message_id = OLD.id;
    INSERT INTO messages_fts (message_id, user_id, subject, search_text)
    VALUES (NEW.id, NEW.user_id, NEW.subject, NEW.search_text);
END;

-- Persistent local job queue table (used by SQLiteWorker in single-process local mode).
CREATE TABLE IF NOT EXISTS local_jobs (
    id           TEXT PRIMARY KEY,
    queue        TEXT NOT NULL DEFAULT 'default',
    task_type    TEXT NOT NULL,
    payload_json TEXT NOT NULL,
    dedup_key    TEXT,
    run_at       TEXT NOT NULL,
    status       TEXT NOT NULL DEFAULT 'pending' CHECK (status IN ('pending', 'running', 'done', 'failed', 'cancelled')),
    attempts     INTEGER NOT NULL DEFAULT 0,
    max_retries  INTEGER NOT NULL DEFAULT 3,
    last_error   TEXT,
    created_at   TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%f000000Z', 'now')),
    updated_at   TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%f000000Z', 'now'))
);
CREATE INDEX IF NOT EXISTS idx_local_jobs_due ON local_jobs(status, run_at ASC);
CREATE UNIQUE INDEX IF NOT EXISTS idx_local_jobs_dedup ON local_jobs(dedup_key) WHERE dedup_key IS NOT NULL AND status IN ('pending', 'running');
