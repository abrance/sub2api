-- 渠道熔断：A6 提交流之后商家断流（smart_route_stream_commit_failure）时，
-- 把该 (账户, 渠道, 模型) 临时降到最低优先级，而不是直接踢出池——
-- 过载通常是暂时的，留在池里还能当兜底，到期后规则下一轮自动恢复优先级。

CREATE TABLE IF NOT EXISTS a6_channel_breaker (
    account_id  BIGINT      NOT NULL REFERENCES a6_account(id) ON DELETE CASCADE,
    channel_id  BIGINT      NOT NULL,
    model_name  TEXT        NOT NULL,
    until       TIMESTAMPTZ NOT NULL,
    hits        INTEGER     NOT NULL DEFAULT 1,
    last_reason TEXT        NOT NULL DEFAULT '',
    created_at  TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at  TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    PRIMARY KEY (account_id, channel_id, model_name)
);

CREATE INDEX IF NOT EXISTS idx_a6_channel_breaker_active
    ON a6_channel_breaker (account_id, model_name, until);

COMMENT ON TABLE a6_channel_breaker IS '渠道级临时熔断（降优先级），到期自动失效';
COMMENT ON COLUMN a6_channel_breaker.hits IS '窗口内命中的不同 request_id 数';

-- 熔断会带来优先级写回，池变更频率比之前高；默认单日变更上限 200 → 500。
ALTER TABLE a6_pool_rule ALTER COLUMN daily_change_limit SET DEFAULT 500;
UPDATE a6_pool_rule SET daily_change_limit = 500 WHERE daily_change_limit = 200;
