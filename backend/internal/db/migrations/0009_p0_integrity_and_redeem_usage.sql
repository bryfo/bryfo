-- 0009_p0_integrity_and_redeem_usage.sql
-- 两阶段去重 Blob 墓碑字段与卡密按用户幂等防重表

ALTER TABLE blob_objects
    ADD COLUMN IF NOT EXISTS zeroed_at TIMESTAMPTZ;

CREATE INDEX IF NOT EXISTS idx_blob_objects_zeroed_at
    ON blob_objects (zeroed_at ASC)
    WHERE ref_count <= 0 AND zeroed_at IS NOT NULL;

CREATE TABLE IF NOT EXISTS redeem_code_usages (
    code_id     UUID NOT NULL REFERENCES redeem_codes(id) ON DELETE CASCADE,
    user_id     UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    redeemed_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (code_id, user_id)
);

CREATE INDEX IF NOT EXISTS idx_redeem_code_usages_user
    ON redeem_code_usages (user_id, redeemed_at DESC);
