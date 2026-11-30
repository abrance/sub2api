-- 上游管理：排名波动需要连续多轮确认才移出（防抖）。
-- pending_remove_rounds 记录某渠道连续被判"该移出"的轮数；
-- 非紧急原因（rank_out / 样本不足）需连续 2 轮才真正移除。
-- 幂等：可重复执行。

ALTER TABLE a6_pool_member
    ADD COLUMN IF NOT EXISTS pending_remove_rounds INT NOT NULL DEFAULT 0;

COMMENT ON COLUMN a6_pool_member.pending_remove_rounds IS '连续被判应移除的轮数；达到阈值才真正移出（紧急原因不受限）';
