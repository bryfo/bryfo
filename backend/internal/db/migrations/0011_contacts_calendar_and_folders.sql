-- 0011_contacts_calendar_and_folders.sql
-- 自动通讯录索引、日历邀请结构化缓存与邮件往来联系人采集

CREATE TABLE IF NOT EXISTS contacts (
    id                UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id           UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    email             TEXT NOT NULL,
    display_name      TEXT NOT NULL DEFAULT '',
    interaction_count INT NOT NULL DEFAULT 1,
    last_contacted_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    notes             TEXT NOT NULL DEFAULT '',
    created_at        TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at        TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (user_id, email)
);

CREATE INDEX IF NOT EXISTS idx_contacts_user_freq
    ON contacts (user_id, interaction_count DESC, last_contacted_at DESC);

ALTER TABLE messages
    ADD COLUMN IF NOT EXISTS calendar_event_json JSONB;

DO $$
DECLARE
    cname TEXT;
BEGIN
    SELECT conname INTO cname
    FROM pg_constraint
    WHERE conrelid = 'messages'::regclass
      AND contype = 'c'
      AND pg_get_constraintdef(oid) ILIKE '%send_status%';
    IF cname IS NOT NULL THEN
        EXECUTE format('ALTER TABLE messages DROP CONSTRAINT %I', cname);
    END IF;
    ALTER TABLE messages
        ADD CONSTRAINT messages_send_status_check
        CHECK (send_status IN ('draft', 'scheduled', 'queued', 'sending', 'sent', 'failed'));
END $$;
