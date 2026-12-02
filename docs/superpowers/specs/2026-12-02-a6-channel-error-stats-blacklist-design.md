# A6 上游渠道错误统计与模型黑名单设计

## 1. 目标

在现有“上游管理 / 智能入池”模块中增加：

1. 从 A6 `GET /api/log/self` 增量同步上游请求日志。
2. 使用 A6 请求编号关联 sub2api 的成功与错误记录。
3. 按 `A6 账户 + 渠道 ID + 模型` 统计渠道错误情况。
4. 提供人工维护的 `渠道 ID + 模型` 黑名单。
5. 智能入池时跳过黑名单项。

第一版不自动加入黑名单，不自动恢复黑名单，不直接修改 A6 渠道状态。

## 2. 已验证现状

sub2api 已有两类事实数据：

- `usage_logs`：成功请求，包含 `account_id`、`requested_model`、`upstream_model`、`upstream_request_id`、耗时和 TTFT。
- `ops_error_logs`：失败请求，包含账号、模型、错误分类、上游状态码，并在 `upstream_errors` JSON 中记录每次上游尝试的 `upstream_request_id`。

A6 推理接口实测返回：

- `X-Oneapi-Request-Id`
- `X-Request-Id`

但不直接返回渠道 ID 或路由池 ID。因此渠道归属必须通过 A6 日志接口按请求编号补全。

`GET /api/log/self` 使用上游管理账户的系统访问令牌和 `New-Api-User`，不能使用推理 API key。

## 3. 数据流

```text
A6 /api/log/self
       |
       | 增量分页 + 请求编号补查
       v
a6_upstream_request_log
       |
       | upstream request ID
       +---------------------------+
       |                           |
usage_logs                 ops_error_logs.upstream_errors
成功事实                    错误/重试事实
       |                           |
       +------------+--------------+
                    v
         渠道 × 模型统计查询
                    |
                    v
        上游错误统计管理页面
                    |
                    v
       人工加入/移除模型黑名单
                    |
                    v
         a6pool 入池候选过滤
```

A6 日志是“请求最终命中哪个上游渠道”的权威来源。sub2api 日志是客户端结果、重试过程和错误归因的权威来源。

## 4. A6 日志同步

### 4.1 客户端

在现有 `backend/internal/a6pool/client.go` 增加 A6 自有日志查询能力，沿用现有鉴权、超时、限流和重试机制。

需支持：

- 分页查询 `GET /api/log/self`
- 按一个或多个请求编号查询
- 将上游字段解码为最小内部结构

实现前必须用有效系统访问令牌确认接口的实际查询参数和响应字段。字段命名应封装在 A6 客户端内，不扩散到统计和 UI 层。

### 4.2 同步方式

每个 A6 账户保存独立同步游标：

- 最近成功同步时间或上游日志 ID
- 最近同步状态和错误信息
- 最近同步时间

同步任务：

1. 从游标位置开始分页读取。
2. 每页在一个本地事务内幂等写入。
3. 成功写入整页后推进游标。
4. 某页失败时停止该账户同步，不影响其他账户。
5. 下次从未完成位置继续。

另提供按请求编号补查能力，用于补齐近期 sub2api 已记录、但尚未被增量分页覆盖的请求。

### 4.3 本地明细表

新增最小明细表 `a6_upstream_request_log`，建议字段：

- `id`
- `account_id`
- `upstream_log_id`
- `upstream_request_id`
- `channel_id`
- `channel_name`（若 A6 返回）
- `model_name`
- `status_code` 或上游结果类型
- `success`
- `created_at`
- `synced_at`
- `raw_error_code`（可空）

唯一约束优先使用：

```text
(account_id, upstream_log_id)
```

若上游无稳定日志 ID，则使用：

```text
(account_id, upstream_request_id, channel_id)
```

不保存提示词、消息正文、API key、完整请求体或完整响应体。

## 5. 关联规则

关联键为：

```text
A6 account ID + upstream request ID
```

### 5.1 成功请求

关联：

```text
a6_upstream_request_log.upstream_request_id
= usage_logs.upstream_request_id
```

并要求该 `usage_logs.account_id` 对应当前 A6 上游账户所管理的 sub2api 账号。

### 5.2 错误请求

从 `ops_error_logs.upstream_errors` 数组展开每次尝试，使用事件中的 `upstream_request_id` 关联 A6 日志。

一个客户端请求可能产生多个上游尝试。统计时：

- “请求错误率”按最终客户端请求去重。
- “上游尝试错误数”按尝试计数。
- UI 同时展示两者，避免重试导致错误数看似放大。

### 5.3 未关联数据

未关联记录不强行归属某渠道。统计页面单独展示：

- A6 日志总数
- 已关联数
- 未关联数
- 关联率

关联率过低时显示数据质量警告。

## 6. 错误口径

### 6.1 渠道质量错误

默认计入质量错误率：

- A6 或最终上游 5xx
- 408 / 504
- 连接失败、连接重置、TLS、EOF
- 流中断、缺失终止事件
- 上游容量或过载错误
- 上游 429（单独展示，并计入“含限流错误率”）

页面同时给出：

- 不含 429 的质量错误率
- 含 429 的错误率

### 6.2 默认不计入渠道质量错误

以下仍展示，但不进入默认质量错误率：

- 客户端取消
- 本地鉴权、余额、套餐、并发限制
- 非法请求参数
- 模型白名单或本地配置错误
- 内容安全拒绝
- 明确的能力不支持，如 `capability_not_supported`

这样避免把请求内容或本地策略问题误判为渠道故障。

## 7. 统计接口

按以下维度聚合：

```text
A6 account + channel_id + model_name
```

支持时间窗口：

- 1 小时
- 6 小时
- 24 小时

每行返回：

- 渠道 ID、渠道名称
- 模型
- 客户端请求总数
- 成功请求数
- 质量错误数
- 不含 429 错误率
- 429 数
- 含 429 错误率
- 5xx 数
- 上游错误尝试数
- 错误集中度：该渠道质量错误数 / 同账户同模型全部质量错误数
- 主要错误分类
- 最近错误时间
- 关联率
- 黑名单状态

第一版直接从本地明细和已有日志聚合；暂不新增定时聚合表。数据量证明查询过慢后再增加 rollup。

## 8. 黑名单

### 8.1 键与范围

按用户确认，黑名单键为：

```text
A6 account ID + channel ID + model
```

账户 ID 必须参与唯一键，避免不同 A6 环境使用相同渠道编号时互相影响。

### 8.2 表结构

新增 `a6_channel_model_blacklist`：

- `id`
- `account_id`
- `channel_id`
- `model_name`
- `channel_name_snapshot`
- `reason`
- `notes`
- `enabled`
- `created_by`
- `created_at`
- `updated_at`

唯一约束：

```text
(account_id, channel_id, model_name)
```

删除操作使用禁用或审计删除，不丢失历史原因。

### 8.3 入池行为

正式执行和规则试算都在评分前加载该账户、该模型的启用黑名单。

命中后候选拒绝原因：

```text
channel_model_blacklisted
```

要求：

- 新候选不得入池。
- 已在池内的黑名单渠道按现有移出保护和变更上限处理，不绕过现有安全边界。
- 试算结果明确显示黑名单淘汰原因。
- 不调用 A6 的全局“屏蔽商家/渠道”能力，仅影响本地智能入池规则。

## 9. 管理界面

在“上游管理”下新增“上游错误统计”。

页面包含：

1. A6 账户选择。
2. 时间窗口选择：1h / 6h / 24h。
3. 模型过滤。
4. 渠道统计表。
5. 同步状态和手动同步按钮。
6. “加入黑名单”操作。
7. 黑名单记录标签页，支持编辑原因、备注、启用和停用。

加入黑名单确认框展示：

- 渠道 ID / 名称
- 模型
- 当前样本数
- 当前错误率
- 当前错误集中度
- 原因和备注输入

不提供“自动拉黑”开关。

## 10. API

建议增加管理端接口：

- `GET /api/v1/admin/a6pool/channel-error-stats`
- `POST /api/v1/admin/a6pool/log-sync`
- `GET /api/v1/admin/a6pool/log-sync-status`
- `GET /api/v1/admin/a6pool/blacklist`
- `POST /api/v1/admin/a6pool/blacklist`
- `PUT /api/v1/admin/a6pool/blacklist/:id`

接口沿用现有管理员权限和响应格式。

## 11. 错误处理与安全

- A6 日志同步失败不影响网关转发和现有入池调度。
- 一个 A6 账户失败不阻断其他账户。
- 同步任务应有账户级互斥，避免重复分页。
- 所有上游错误正文进入本地前继续执行现有脱敏策略。
- 不记录管理令牌、推理 key、请求提示词和响应正文。
- 统计查询必须限定时间范围，避免无界扫描。
- 同步与统计 API 仅管理员可访问。

## 12. 测试

### 后端

- A6 日志分页解码和请求编号查询。
- 同步游标、分页失败恢复、幂等写入。
- 成功日志关联。
- `upstream_errors` 多尝试展开及请求去重。
- 错误分类：5xx、429、网络错误、客户端错误、能力错误。
- 错误率和错误集中度。
- 黑名单 CRUD 与唯一约束。
- 规则试算及正式执行跳过黑名单。
- 黑名单已在池内时仍遵循现有移出保护。

### 前端

- 统计筛选与空状态。
- 同步失败提示。
- 加入黑名单确认框。
- 黑名单启用/停用。
- 试算显示 `channel_model_blacklisted`。

### 集成验证

使用有效 A6 系统访问令牌：

1. 调用推理接口获得 `X-Oneapi-Request-Id`。
2. 用 `/api/log/self` 查询该编号。
3. 确认返回渠道 ID、模型和状态字段。
4. 同步到本地并关联对应 `usage_logs` 或 `ops_error_logs`。
5. 加入黑名单后运行规则试算，确认渠道被跳过。

## 13. 非目标

第一版不做：

- 自动拉黑或自动恢复
- 修改 A6 全局渠道状态
- 对 A6 发起请求重放
- 长期趋势图或告警通知
- 新增预聚合/rollup 表
- 保存完整 A6 请求或响应正文
