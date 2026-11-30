-- 上游管理：规则支持"上下限"（倍率/成功率/首字延迟/缓存命中率）。
-- 全部可空：NULL 表示该方向不限制，兼容已有规则行。
-- 幂等：可重复执行。

ALTER TABLE a6_pool_rule
    ADD COLUMN IF NOT EXISTS min_ratio_cny          NUMERIC(12,6),
    ADD COLUMN IF NOT EXISTS max_success_rate_bp    INTEGER,
    ADD COLUMN IF NOT EXISTS min_ttft_ms            INTEGER,
    ADD COLUMN IF NOT EXISTS max_cache_hit_rate_bps INTEGER;

COMMENT ON COLUMN a6_pool_rule.min_ratio_cny IS '倍率下限（CNY 口径，含）；NULL = 不限';
COMMENT ON COLUMN a6_pool_rule.max_success_rate_bp IS '成功率上限（万分比，含）；NULL = 不限';
COMMENT ON COLUMN a6_pool_rule.min_ttft_ms IS '首字延迟下限（毫秒，含）；NULL = 不限';
COMMENT ON COLUMN a6_pool_rule.max_cache_hit_rate_bps IS '缓存命中率上限（万分比，含）；NULL = 不限';
