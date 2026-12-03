-- A6 的 /api/log/self 里 `id` 只是当前查询结果集内的序号，窗口滑动后同一个
-- 请求会拿到不同的 id。拿它做幂等键会让新日志与旧行相撞被丢弃，改用
-- request_id 作为稳定标识（每次请求唯一）。
--
-- 先清掉无法稳定去重的空 request_id 行与历史重复行，再换主键。

DELETE FROM a6_upstream_log_attempt WHERE request_id = '';

DELETE FROM a6_upstream_log_attempt a
USING a6_upstream_log_attempt b
WHERE a.account_id = b.account_id
  AND a.request_id = b.request_id
  AND a.attempt_index = b.attempt_index
  AND a.ctid < b.ctid;

ALTER TABLE a6_upstream_log_attempt DROP CONSTRAINT IF EXISTS a6_upstream_log_attempt_pkey;
ALTER TABLE a6_upstream_log_attempt ADD PRIMARY KEY (account_id, request_id, attempt_index);

-- 新主键已覆盖 (account_id, request_id) 前缀，原按请求号建的索引冗余。
DROP INDEX IF EXISTS idx_a6_upstream_attempt_request;

COMMENT ON COLUMN a6_upstream_log_attempt.log_id IS 'A6 日志在当次查询结果集里的序号，仅作参考，不可用作幂等键';
