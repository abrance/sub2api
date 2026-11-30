-- 上游管理：智能入池（渠道路由池）模块。
-- 与网关解耦：本模块只管理上游侧的「令牌 × 模型」路由池，不参与请求转发。
-- 表全部使用 a6_ 前缀，避免与业务表混用。
-- 必须是幂等的：可重复执行。

CREATE TABLE IF NOT EXISTS a6_account (
    id            BIGSERIAL PRIMARY KEY,
    name          TEXT        NOT NULL UNIQUE,
    base_url      TEXT        NOT NULL,
    access_token  BYTEA       NOT NULL,
    user_id       BIGINT      NOT NULL,
    enabled       BOOLEAN     NOT NULL DEFAULT TRUE,
    last_check_at TIMESTAMPTZ,
    last_check_ok BOOLEAN,
    created_at    TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at    TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

COMMENT ON TABLE a6_account IS '上游账户凭据（系统访问令牌，AES-GCM 加密存储）';
COMMENT ON COLUMN a6_account.access_token IS 'AES-GCM(nonce||ciphertext)，密钥来自环境变量 A6POOL_ENC_KEY';

CREATE TABLE IF NOT EXISTS a6_token (
    id                 BIGINT PRIMARY KEY,
    account_id         BIGINT      NOT NULL REFERENCES a6_account(id) ON DELETE CASCADE,
    name               TEXT,
    status             INTEGER,
    unlimited_quota    BOOLEAN,
    remain_quota       BIGINT,
    expired_time       BIGINT,
    routing_preference TEXT,
    managed            BOOLEAN     NOT NULL DEFAULT FALSE,
    synced_at          TIMESTAMPTZ,
    raw                JSONB
);

COMMENT ON TABLE a6_token IS '上游转发令牌的本地缓存（非权威，定期从 /api/token/ 同步）';

CREATE TABLE IF NOT EXISTS a6_pool_rule (
    id                      BIGSERIAL PRIMARY KEY,
    account_id              BIGINT       NOT NULL REFERENCES a6_account(id) ON DELETE CASCADE,
    token_id                BIGINT       NOT NULL,
    model_name              TEXT         NOT NULL,
    enabled                 BOOLEAN      NOT NULL DEFAULT TRUE,
    interval_minutes        INTEGER      NOT NULL DEFAULT 5,
    max_ratio_cny           NUMERIC(12,6),
    max_ratio_usd           NUMERIC(12,6),
    min_success_rate_bp     INTEGER      DEFAULT 9500,
    max_ttft_ms             INTEGER      DEFAULT 8000,
    min_cache_hit_rate_bps  INTEGER,
    max_concurrency_ratio   NUMERIC(4,3) DEFAULT 0.85,
    min_sample_count        INTEGER      DEFAULT 10,
    required_tags           TEXT[]       DEFAULT '{}',
    excluded_tags           TEXT[]       DEFAULT '{}',
    w_ratio                 NUMERIC(4,3) DEFAULT 0.40,
    w_success               NUMERIC(4,3) DEFAULT 0.30,
    w_latency               NUMERIC(4,3) DEFAULT 0.10,
    w_cache                 NUMERIC(4,3) DEFAULT 0.20,
    top_n                   INTEGER      DEFAULT 3,
    score_enter             NUMERIC(4,3) DEFAULT 0.70,
    score_exit              NUMERIC(4,3) DEFAULT 0.55,
    max_ratio_drift_pct     INTEGER      DEFAULT 20,
    max_change_ratio        NUMERIC(4,3) DEFAULT 0.30,
    daily_change_limit      INTEGER      DEFAULT 200,
    min_pool_size           INTEGER      NOT NULL DEFAULT 1,
    last_run_at             TIMESTAMPTZ,
    next_run_at             TIMESTAMPTZ,
    last_run_status         TEXT,
    last_run_message        TEXT,
    created_at              TIMESTAMPTZ  NOT NULL DEFAULT NOW(),
    updated_at              TIMESTAMPTZ  NOT NULL DEFAULT NOW(),
    UNIQUE (account_id, token_id, model_name),
    CONSTRAINT a6_pool_rule_weights_sum
        CHECK (abs(w_ratio + w_success + w_latency + w_cache - 1.0) < 0.001),
    CONSTRAINT a6_pool_rule_interval_range CHECK (interval_minutes BETWEEN 1 AND 60),
    CONSTRAINT a6_pool_rule_min_pool_size CHECK (min_pool_size >= 1)
);

COMMENT ON TABLE a6_pool_rule IS '一个 (account, token, model) 对应一个池的筛选/评分/执行参数';
COMMENT ON COLUMN a6_pool_rule.max_ratio_cny IS '倍率上限（国产模型口径），仅在筛选阶段使用，不写入池';
COMMENT ON COLUMN a6_pool_rule.min_cache_hit_rate_bps IS '缓存命中率下限（万分比），NULL 表示不限';

CREATE TABLE IF NOT EXISTS a6_pool_member (
    id                     BIGSERIAL PRIMARY KEY,
    rule_id                BIGINT      NOT NULL REFERENCES a6_pool_rule(id) ON DELETE CASCADE,
    subscription_id        BIGINT      NOT NULL,
    channel_id             BIGINT      NOT NULL,
    listing_id             BIGINT,
    channel_name           TEXT,
    state                  TEXT        NOT NULL,
    priority               INTEGER,
    joined_at              TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    removed_at             TIMESTAMPTZ,
    remove_reason          TEXT,
    snap_ratio_cny         NUMERIC(12,6),
    snap_ratio_usd         NUMERIC(12,6),
    snap_success_rate_bp   INTEGER,
    snap_ttft_ms           INTEGER,
    snap_cache_hit_rate_bps INTEGER,
    snap_score             NUMERIC(4,3),
    last_seen_at           TIMESTAMPTZ,
    last_ratio_cny         NUMERIC(12,6),
    last_score             NUMERIC(4,3),
    UNIQUE (rule_id, channel_id)
);

COMMENT ON TABLE a6_pool_member IS '本地池成员与入池时指标快照（用于倍率漂移与评分对比）';
COMMENT ON COLUMN a6_pool_member.state IS 'active/removed/unavailable/deferred';

CREATE TABLE IF NOT EXISTS a6_pool_snapshot (
    id              BIGSERIAL PRIMARY KEY,
    rule_id         BIGINT      NOT NULL REFERENCES a6_pool_rule(id) ON DELETE CASCADE,
    subscription_id BIGINT      NOT NULL,
    config_version  BIGINT      NOT NULL,
    body            JSONB       NOT NULL,
    channels        JSONB       NOT NULL,
    reason          TEXT,
    created_at      TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

COMMENT ON TABLE a6_pool_snapshot IS '每次真实写入前的池配置快照，保留最近 10 个用于回滚';

CREATE INDEX IF NOT EXISTS idx_a6_pool_snapshot_rule_created
    ON a6_pool_snapshot (rule_id, created_at DESC);

CREATE TABLE IF NOT EXISTS a6_decision_log (
    id                    BIGSERIAL PRIMARY KEY,
    run_id                UUID        NOT NULL,
    rule_id               BIGINT,
    account_id            BIGINT,
    subscription_id       BIGINT,
    channel_id            BIGINT,
    action                TEXT        NOT NULL,
    reason                TEXT,
    score                 NUMERIC(4,3),
    metrics               JSONB,
    config_version_before BIGINT,
    config_version_after  BIGINT,
    http_status           INTEGER,
    error_code            TEXT,
    request_id            TEXT,
    duration_ms           INTEGER,
    created_at            TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

COMMENT ON TABLE a6_decision_log IS '每次 reconcile 的逐条动作审计（add/remove/keep/skip/defer/error）';

CREATE INDEX IF NOT EXISTS idx_a6_decision_log_created
    ON a6_decision_log (created_at DESC);
CREATE INDEX IF NOT EXISTS idx_a6_decision_log_rule_created
    ON a6_decision_log (rule_id, created_at DESC);

CREATE INDEX IF NOT EXISTS idx_a6_pool_rule_due
    ON a6_pool_rule (next_run_at)
    WHERE enabled;
