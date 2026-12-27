-- 0003_push_prefs_notnull.sql (SQLite): Normalize NULL quiet_hours_* rows and enforce NOT NULL DEFAULT ''
-- to match PostgreSQL schema parity (0012_migration_checksums_and_push_prefs.sql).

CREATE TABLE IF NOT EXISTS user_push_preferences_new (
    user_id              TEXT PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
    enabled              INTEGER NOT NULL DEFAULT 1,
    primary_only         INTEGER NOT NULL DEFAULT 0,
    hide_preview         INTEGER NOT NULL DEFAULT 0,
    quiet_hours_start    TEXT NOT NULL DEFAULT '',
    quiet_hours_end      TEXT NOT NULL DEFAULT '',
    disabled_account_ids TEXT NOT NULL DEFAULT '[]',
    timezone             TEXT NOT NULL DEFAULT 'UTC',
    locale               TEXT NOT NULL DEFAULT '',
    updated_at           TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%f000000Z', 'now'))
);

INSERT INTO user_push_preferences_new (
    user_id, enabled, primary_only, hide_preview,
    quiet_hours_start, quiet_hours_end,
    disabled_account_ids, timezone, locale, updated_at
)
SELECT
    user_id,
    enabled,
    primary_only,
    hide_preview,
    COALESCE(quiet_hours_start, ''),
    COALESCE(quiet_hours_end, ''),
    COALESCE(disabled_account_ids, '[]'),
    COALESCE(NULLIF(timezone, ''), 'UTC'),
    COALESCE(locale, ''),
    updated_at
FROM user_push_preferences;

DROP TABLE user_push_preferences;
ALTER TABLE user_push_preferences_new RENAME TO user_push_preferences;
