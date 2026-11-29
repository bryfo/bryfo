-- 0019_proactive_ai_digests_and_feed.sql
-- M6: Proactive AI Auto Pre-Drafts, Twice-Daily & On-Demand AI Briefs (ai_digests),
-- and Newsletter Magazine Stream (The Feed) indexing.

-- 1) AI Pre-Draft marker on draft messages
ALTER TABLE messages
    ADD COLUMN IF NOT EXISTS is_ai_predraft BOOLEAN NOT NULL DEFAULT FALSE;

-- 2) User-level proactive AI switches on user_ai_configs
ALTER TABLE user_ai_configs
    ADD COLUMN IF NOT EXISTS auto_predraft_enabled BOOLEAN NOT NULL DEFAULT FALSE,
    ADD COLUMN IF NOT EXISTS digest_enabled        BOOLEAN NOT NULL DEFAULT FALSE;

-- 3) Twice-daily & manual AI Briefs storage
CREATE TABLE IF NOT EXISTS ai_digests (
    id               UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id          UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    period_label     TEXT NOT NULL DEFAULT 'manual',
    window_start     TIMESTAMPTZ NOT NULL,
    window_end       TIMESTAMPTZ NOT NULL,
    thread_count     INT NOT NULL DEFAULT 0,
    summary_markdown TEXT NOT NULL DEFAULT '',
    highlights_json  JSONB NOT NULL DEFAULT '[]'::jsonb,
    created_at       TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX IF NOT EXISTS idx_ai_digests_user_created
    ON ai_digests (user_id, created_at DESC);

-- 4) Partial index supporting Newsletter Feed (The Feed) chronological stream
CREATE INDEX IF NOT EXISTS idx_threads_feed
    ON threads (user_id, last_message_at DESC)
    WHERE primary_role NOT IN ('trash', 'spam');
