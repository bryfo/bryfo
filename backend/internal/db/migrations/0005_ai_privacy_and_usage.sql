-- 0005_ai_privacy_and_usage.sql
-- AI 出站隐私过滤命中统计、AI Token 用量与成本护栏日志，以及向量重建任务更新时间

CREATE TABLE IF NOT EXISTS ai_usage_logs (
    id                UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id           UUID REFERENCES users(id) ON DELETE SET NULL,
    feature           TEXT NOT NULL CHECK (feature IN ('chat', 'classify', 'summarize', 'compose', 'embedding')),
    model             TEXT NOT NULL DEFAULT '',
    prompt_tokens     BIGINT NOT NULL DEFAULT 0,
    completion_tokens BIGINT NOT NULL DEFAULT 0,
    total_tokens      BIGINT NOT NULL DEFAULT 0,
    privacy_hits      INT NOT NULL DEFAULT 0,
    created_at        TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS idx_ai_usage_logs_created
    ON ai_usage_logs(created_at DESC);
CREATE INDEX IF NOT EXISTS idx_ai_usage_logs_feature_created
    ON ai_usage_logs(feature, created_at DESC);
CREATE INDEX IF NOT EXISTS idx_ai_usage_logs_user_feature_created
    ON ai_usage_logs(user_id, feature, created_at DESC);

CREATE TABLE IF NOT EXISTS privacy_filter_stats (
    stat_date         DATE NOT NULL DEFAULT CURRENT_DATE,
    kind              TEXT NOT NULL,
    feature           TEXT NOT NULL DEFAULT 'all',
    hit_count         BIGINT NOT NULL DEFAULT 0,
    request_count     BIGINT NOT NULL DEFAULT 0,
    updated_at        TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (stat_date, kind, feature)
);
CREATE INDEX IF NOT EXISTS idx_privacy_filter_stats_date
    ON privacy_filter_stats(stat_date DESC);

-- 为 embedding_models 补充 updated_at 以支持卡死在 building 状态的超时巡检与自动恢复
ALTER TABLE embedding_models
    ADD COLUMN IF NOT EXISTS updated_at TIMESTAMPTZ NOT NULL DEFAULT now();
