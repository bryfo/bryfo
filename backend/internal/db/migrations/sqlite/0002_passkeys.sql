-- 0002_passkeys.sql (SQLite): WebAuthn / Passkeys credentials (exact column parity with PG 0022_passkeys.sql).
-- public_key uses unbounded BLOB to accommodate classical and multi-KB post-quantum ML-DSA COSE keys.

CREATE TABLE IF NOT EXISTS user_passkeys (
    id               TEXT PRIMARY KEY,
    user_id          TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    credential_id    TEXT NOT NULL UNIQUE,
    public_key       BLOB NOT NULL,
    attestation_type TEXT NOT NULL DEFAULT 'none',
    aaguid           TEXT NOT NULL DEFAULT '00000000-0000-0000-0000-000000000000',
    name             TEXT NOT NULL DEFAULT 'Passkey',
    transports_json  TEXT NOT NULL DEFAULT '[]',
    sign_count       INTEGER NOT NULL DEFAULT 0,
    clone_warning    INTEGER NOT NULL DEFAULT 0,
    backup_eligible  INTEGER NOT NULL DEFAULT 0,
    backup_state     INTEGER NOT NULL DEFAULT 0,
    last_used_at     TEXT,
    created_at       TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%f000000Z', 'now')),
    updated_at       TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%f000000Z', 'now'))
);

CREATE INDEX IF NOT EXISTS idx_user_passkeys_user ON user_passkeys(user_id, created_at DESC);
