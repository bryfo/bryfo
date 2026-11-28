-- 0007_storage_dedupe_ondemand_and_quotas.sql
-- Content-addressed SHA-256 blob deduplication, on-demand IMAP attachment/raw fetch metadata,
-- ephemeral cache tracking, and per-user storage quota usage cache.

CREATE TABLE IF NOT EXISTS blob_objects (
    sha256              TEXT PRIMARY KEY,
    storage_backend     TEXT NOT NULL DEFAULT 'local',
    storage_key         TEXT NOT NULL UNIQUE,
    size_bytes          BIGINT NOT NULL CHECK (size_bytes >= 0),
    ref_count           INT NOT NULL DEFAULT 1 CHECK (ref_count >= 0),
    is_ephemeral_cache  BOOLEAN NOT NULL DEFAULT FALSE,
    last_accessed_at    TIMESTAMPTZ NOT NULL DEFAULT now(),
    created_at          TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX IF NOT EXISTS idx_blob_objects_ephemeral
    ON blob_objects (last_accessed_at ASC)
    WHERE is_ephemeral_cache = TRUE;

ALTER TABLE attachments
    ADD COLUMN IF NOT EXISTS blob_sha256     TEXT,
    ADD COLUMN IF NOT EXISTS stored_remotely BOOLEAN NOT NULL DEFAULT FALSE,
    ADD COLUMN IF NOT EXISTS imap_part_spec  TEXT NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS cached_until    TIMESTAMPTZ;

CREATE INDEX IF NOT EXISTS idx_attachments_ephemeral_cache
    ON attachments (cached_until ASC)
    WHERE stored_remotely = TRUE AND cached_until IS NOT NULL;

ALTER TABLE messages
    ADD COLUMN IF NOT EXISTS raw_stored_remotely BOOLEAN NOT NULL DEFAULT FALSE,
    ADD COLUMN IF NOT EXISTS raw_size_bytes      BIGINT NOT NULL DEFAULT 0,
    ADD COLUMN IF NOT EXISTS raw_blob_sha256     TEXT;

ALTER TABLE users
    ADD COLUMN IF NOT EXISTS storage_used_bytes BIGINT NOT NULL DEFAULT 0;
