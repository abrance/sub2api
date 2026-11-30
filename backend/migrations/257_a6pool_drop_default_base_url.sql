-- 不再把具体上游域名写死在 schema 里：base_url 由账户或环境变量提供。
-- 幂等：重复执行无副作用。

ALTER TABLE a6_account ALTER COLUMN base_url DROP DEFAULT;
