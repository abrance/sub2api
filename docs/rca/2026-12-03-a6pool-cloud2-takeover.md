# RCA：A6 上游路由池从 k3s 切到 cloud2（含两个隐藏 bug）

> 时间：2026-12-03
> 结论：切换成功，只有 cloud2 写 A6 路由池；过程中踩到两个**不报错、只静默失效**的 bug。
> 相关：[cloud2 runbook](./cloud2-sub2api-runbook.md)、[发版与部署](./2026-12-02-opt-release-and-deploy.md)、[A6 流中断](./2026-12-03-a6-stream-commit-failure.md)

## 一、为什么切换

原状态：本机 k3s 的 sub2api 开着 `A6POOL_ENABLED=true`，cloud2（生产 `ai.xiaoyxq.top`）没开。
A6 路由池调度跟着一台测试机跑，生产请求的上游路由却由它管，属于反向依赖。
目标：cloud2 接管，k3s 关掉；顺带把「渠道错误统计 + 人工黑名单」一起上线。

## 二、切换顺序（顺序错了会两个实例同时写一个池）

1. 备份 k3s 与 cloud2 两边的 `a6_*` 表
2. cloud2 升级到含 a6pool 模块的镜像（当时 `0.2.28-2`），**先保持 `A6POOL_ENABLED=false`**
3. 从 k3s 导出 `a6_account` / `a6_token` / `a6_pool_rule`，导入 cloud2
   - **不迁** `a6_pool_member` / `a6_pool_snapshot` / `a6_decision_log`
   - 理由：避免继承 rule #9 的 `192/200` 日变更计数，也避免旧快照把「本地以为是 active」带进去
4. k3s 置 `A6POOL_ENABLED=false` + rollout，确认日志出现
   `[a6pool] scheduler disabled via A6POOL_ENABLED=false`
5. cloud2 置 `A6POOL_ENABLED=true` + 配 `A6POOL_ENC_KEY`（**必须与 k3s 同值**，否则 `a6_token.access_token` 解不开）
6. 观察一轮：只有 cloud2 写远端池

验证「只有一个写入方」的方法（直接查两边库的最后写入时间）：

```sql
-- k3s 库（10.193.0.2/sub2api_k3s）与 cloud2 库各查一次
select (select max(last_run_at) from a6_pool_rule) last_rule_run,
       (select max(created_at) from a6_decision_log) last_decision;
```

切换后 k3s 的时间戳必须停在关闭动作之前。

## 三、坑 1：`A6POOL_ENC_KEY` 放不进 `/opt/cops/secrets/sub2api.env`

手工往 `secrets/sub2api.env` 追加 `A6POOL_ENC_KEY=...`，**下一次部署就被冲掉**：
`deploy.yml` 的「下发运行期密钥」会按 `apps/sub2api/app.conf` 里的 `SECRET_ENV`
**整份重写**该文件。现象是容器里 `A6POOL_ENC_KEY=` 为空、日志刷：

```
[a6pool] A6POOL_ENC_KEY not set: credential encryption disabled
[a6pool] scheduler disabled: no encryption key configured
```

正确做法（走仓库既有机制）：

1. `gh secret set SUB2API_A6POOL_ENC_KEY --repo abrance/cops --body "<32字节hex>"`
2. `apps/sub2api/app.conf` 的 `SECRET_ENV` 加 `A6POOL_ENC_KEY`
3. `.github/workflows/deploy.yml` 的「下发运行期密钥」env 块加
   `A6POOL_ENC_KEY: ${{ secrets.SUB2API_A6POOL_ENC_KEY }}`
4. `apps/sub2api/compose.yaml` 的 environment 加
   `A6POOL_ENC_KEY: ${A6POOL_ENC_KEY:-}`

## 四、坑 2（静默 bug）：本地成员表为空 → 池子只能加不能减

### 现象

cloud2 接管后 11 条规则每轮都 `noop`，message 恒为
`no write; pending removal confirmation`，`a6_pool_member` 一直是 **0 行**。
规则看起来"正常跑"，实际永远不会移除任何渠道。

### 判据

非紧急移除（`rank_out` / `score_below_exit` / `ratio_drift`）需要连续
`ConfirmRounds=2` 轮确认，确认计数存在 `a6_pool_member.pending_remove_rounds`。
新库里没有成员行 → `BumpPendingRemove` 的 `UPDATE ... WHERE state='active'` 命中 0 行
→ 计数永远停在 1/2 → 永远不执行移除。

只有「不可用 / 被拒」这类 urgent 原因能立即移除，所以表面上还能干活。

### 修复（`0.2.28-3`）

`Runner.Run` 在本地无成员、远端池有成员时先 `AdoptMembers` 登记为 `active`
（`ON CONFLICT DO NOTHING`，joined_at 记本轮，仍要走防抖保护期与两轮确认）。

修复后实测：成员表 200 active，决策日志恢复正常的 add/remove。

### 测试

- `reconcile_adopt_test.go`：sqlmock 验证「空表触发登记」「已有成员不重复登记」「dry-run 不写库」
- `store_members_integration_test.go`：disposable PG 验证幂等与 pending 计数可达 `ConfirmRounds`

## 五、坑 3（静默 bug）：A6 日志的 `id` 不是稳定主键

### 现象

上游日志同步每次都"成功"（`last_log_at` 一路前进），但 `a6_upstream_log_attempt`
停留在首次同步的 1364 行，`max(created_at)` 卡住不动。统计页永远看不到新数据。

### 判据

实测 `/api/log/self` 返回的 `id` 是**当前查询结果集内的序号**（同一窗口里连续 `1..N`），
窗口一滑动同一个请求的 `id` 就变。用它做幂等键：

```sql
ON CONFLICT (account_id, log_id, attempt_index) DO NOTHING  -- 错
```

新日志的 `log_id` 会和旧行相撞被丢掉。**稳定标识是 `request_id`**（每次请求唯一）。

### 修复（`0.2.28-4`，迁移 260）

- 先清掉空 `request_id` 行与历史重复行
- 主键改为 `(account_id, request_id, attempt_index)`，删掉冗余的请求号索引
- upsert 冲突键同步改；无 `request_id` 的日志直接跳过（无法去重）
- `log_id` 保留作参考，加注释说明不可用于幂等

修复后：1364 → 持续增长，`max(created_at)` 跟上当前时间。

### 测试

- `error_stats_test.go`：无 `request_id` 必须丢弃
- `request_key_integration_test.go`：同一请求换 `log_id` 仍算重复；新请求才新增行

## 六、验收清单（切换后逐条核对）

```bash
ssh cloud2 'sudo docker inspect sub2api --format "{{.Config.Image}} {{.State.Status}}"'   # 镜像 + healthy
ssh cloud2 'sudo docker exec sub2api sh -c "env | grep A6POOL"'                            # ENABLED=true 且 ENC_KEY 有值
ssh cloud2 'sudo docker logs --since 10m sub2api 2>&1 | grep -i a6pool | tail'             # executed N rule(s) / synced upstream logs
```

```sql
-- cloud2
select count(*) filter (where state='active'), count(*) from a6_pool_member;
select last_run_status, count(*) from a6_pool_rule group by 1;
select count(*), max(created_at) from a6_upstream_log_attempt;
select account_id,last_log_at,last_sync_status from a6_upstream_log_sync;
```

期望：active 成员接近池实际规模、规则状态只有 `ok`/`noop`/`skipped`、
日志表持续增长、`last_log_at` 跟得上。再加一条：k3s 侧的 `last_run_at` 不再变化。

## 七、教训

1. **迁移"配置与规则"，不要迁移"状态"**：成员、快照、变更计数都是可从远端重建的，
   带过去只会把旧问题（日变更计数接近上限）一并继承。
2. **"规则跑了但什么都没写"要当故障看**。`noop` 有正常与异常两种：正常是"池子已符合"，
   异常是"要写但写不动"。区分方法是看本地成员表是否有行、`pending_remove_rounds` 是否在涨。
3. **上游给的 ID 先验证语义再当主键**。`id` 可能只是分页序号，`request_id` 才是身份。
   验证方法：同一次查询翻到第 2 页，看 `id` 是否从 1 重新开始。
4. **密钥类配置不要手工写进会被 CI 维护的文件**。`/opt/cops/secrets/*.env` 是生成物，
   必须走 GitHub secret + `SECRET_ENV`。
