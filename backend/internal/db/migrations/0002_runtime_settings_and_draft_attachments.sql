-- 0002_runtime_settings_and_draft_attachments.sql
-- 运行时系统配置（支持后台热修改 AI/Embedding 配置及自动生成的 VAPID 密钥，无需重启容器）
-- 以及发信草稿附件关联支持

CREATE TABLE IF NOT EXISTS system_settings (
    key          TEXT PRIMARY KEY,
    value_text   TEXT NOT NULL DEFAULT '',
    is_secret    BOOLEAN NOT NULL DEFAULT FALSE,
    secret_ver   INT NOT NULL DEFAULT 0,
    secret_enc   BYTEA,
    updated_at   TIMESTAMPTZ NOT NULL DEFAULT now()
);

-- 草稿/待发送附件（尚未绑定到 messages 时先暂存于此，发送后挂到 attachments）
CREATE TABLE IF NOT EXISTS upload_blobs (
    id           UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id      UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    filename     TEXT NOT NULL,
    content_type TEXT NOT NULL,
    size_bytes   BIGINT NOT NULL DEFAULT 0,
    blob_key     TEXT NOT NULL,
    created_at   TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS idx_upload_blobs_user ON upload_blobs(user_id, created_at DESC);

-- 定时发信消息扩展字段：保存关联附件与发信错误原因
ALTER TABLE messages
    ADD COLUMN IF NOT EXISTS attachment_ids UUID[] NOT NULL DEFAULT '{}',
    ADD COLUMN IF NOT EXISTS send_error TEXT;
