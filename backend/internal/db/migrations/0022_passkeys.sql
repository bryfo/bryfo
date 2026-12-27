-- 0022_passkeys.sql: WebAuthn / Passkeys credentials for unified passwordless sign-in & Step-Up reauthentication.
-- public_key uses unbounded BYTEA to accommodate both classical (ES256/EdDSA/RS256) and multi-KB post-quantum ML-DSA COSE keys.

CREATE TABLE IF NOT EXISTS user_passkeys (
    id               UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id          UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    credential_id    TEXT NOT NULL UNIQUE,
    public_key       BYTEA NOT NULL,
    attestation_type TEXT NOT NULL DEFAULT 'none',
    aaguid           TEXT NOT NULL DEFAULT '00000000-0000-0000-0000-000000000000',
    name             TEXT NOT NULL DEFAULT 'Passkey',
    transports_json  JSONB NOT NULL DEFAULT '[]'::jsonb,
    sign_count       BIGINT NOT NULL DEFAULT 0,
    clone_warning    BOOLEAN NOT NULL DEFAULT FALSE,
    backup_eligible  BOOLEAN NOT NULL DEFAULT FALSE,
    backup_state     BOOLEAN NOT NULL DEFAULT FALSE,
    last_used_at     TIMESTAMPTZ,
    created_at       TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at       TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX IF NOT EXISTS idx_user_passkeys_user ON user_passkeys(user_id, created_at DESC);
