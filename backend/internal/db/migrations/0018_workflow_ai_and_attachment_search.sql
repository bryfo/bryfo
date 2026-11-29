-- 0018_workflow_ai_and_attachment_search.sql
-- M5: Bulk Unsubscriber, Follow-up & Awaiting Reply, The Screener Gatekeeper,
-- Personal Writing Style (Voice Matching), and Bounded Attachment Search Indexing.

-- 1) Follow-up & Awaiting Reply + The Screener status on threads
ALTER TABLE threads
    ADD COLUMN IF NOT EXISTS followup_at        TIMESTAMPTZ,
    ADD COLUMN IF NOT EXISTS followup_triggered BOOLEAN NOT NULL DEFAULT FALSE,
    ADD COLUMN IF NOT EXISTS screener_status    TEXT NOT NULL DEFAULT 'approved'
        CHECK (screener_status IN ('approved', 'pending', 'blocked'));

CREATE INDEX IF NOT EXISTS idx_threads_followup_pending
    ON threads (followup_at ASC)
    WHERE followup_at IS NOT NULL AND followup_triggered = FALSE;

CREATE INDEX IF NOT EXISTS idx_threads_user_awaiting
    ON threads (user_id, followup_at ASC)
    WHERE followup_at IS NOT NULL;

CREATE INDEX IF NOT EXISTS idx_threads_screener_pending
    ON threads (user_id, last_message_at DESC)
    WHERE screener_status = 'pending';

-- 2) User-level Screener gatekeeper toggle & sender allow/block rules
ALTER TABLE users
    ADD COLUMN IF NOT EXISTS screener_enabled BOOLEAN NOT NULL DEFAULT FALSE;

CREATE TABLE IF NOT EXISTS screener_senders (
    id            UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id       UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    sender_match  TEXT NOT NULL, -- lowercase exact email user@example.com or domain @example.com
    decision      TEXT NOT NULL CHECK (decision IN ('allow', 'block')),
    display_name  TEXT NOT NULL DEFAULT '',
    sample_subj   TEXT NOT NULL DEFAULT '',
    created_at    TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at    TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (user_id, sender_match)
);

CREATE INDEX IF NOT EXISTS idx_screener_senders_user
    ON screener_senders (user_id, decision);

-- 3) Bulk Unsubscriber index & unsubscribed senders ledger
CREATE INDEX IF NOT EXISTS idx_messages_user_unsub
    ON messages (user_id, from_email, sent_at DESC)
    WHERE list_unsubscribe_url IS NOT NULL AND list_unsubscribe_url != '';

CREATE TABLE IF NOT EXISTS unsubscribed_senders (
    user_id          UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    sender_email     TEXT NOT NULL,
    method           TEXT NOT NULL DEFAULT '',
    unsubscribed_at  TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (user_id, sender_email)
);

-- 4) Personal Writing Style (Voice & Tone Matching) columns on user_ai_configs
ALTER TABLE user_ai_configs
    ADD COLUMN IF NOT EXISTS writing_style_enabled    BOOLEAN NOT NULL DEFAULT FALSE,
    ADD COLUMN IF NOT EXISTS writing_style_profile    TEXT NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS writing_style_updated_at TIMESTAMPTZ;

-- 5) Bounded attachment extracted text cache for keyword & embedding search
ALTER TABLE attachments
    ADD COLUMN IF NOT EXISTS extracted_text TEXT NOT NULL DEFAULT '';
