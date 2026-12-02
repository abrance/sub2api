## ADDED Requirements

### Requirement: 用户必须能创建工单

系统 SHALL 允许已登录用户创建工单，必填主题与正文，分类与关联 API Key 可选。创建成功后工单状态 MUST 为 `open`，且正文 MUST 作为第一条消息写入消息表。

#### Scenario: 成功创建工单
- **WHEN** 已登录用户提交 `subject`（1-200 字符）、`content`（1-10000 字符）、`category`（合法枚举）
- **THEN** 系统 MUST 创建状态为 `open` 的工单
- **THEN** 系统 MUST 创建一条 `author_type=user` 的消息，内容等于 `content`
- **THEN** 响应 MUST 返回工单 ID、状态与 `created_at`

#### Scenario: 参数非法
- **WHEN** 用户提交空主题、空正文、超长正文或未知分类
- **THEN** 系统 MUST 返回 400 与字段级错误码
- **THEN** 系统 MUST NOT 创建工单或消息

#### Scenario: 关联非本人 API Key
- **WHEN** 用户提交的 `api_key_id` 不存在或不属于该用户
- **THEN** 系统 MUST 返回 400 与 `invalid_api_key_reference`
- **THEN** 系统 MUST NOT 创建工单

### Requirement: 工单状态机必须可预测

系统 SHALL 使用固定状态集合 `open`、`processing`、`resolved`、`closed`，并只允许以下流转：`open → processing`、`open → resolved`、`processing → resolved`、`resolved → open`（用户回复）、`resolved → closed`、`open → closed`、`processing → closed`。

#### Scenario: 用户回复已解决工单
- **WHEN** 用户对 `resolved` 状态的工单追加回复
- **THEN** 状态 MUST 变为 `open`
- **THEN** `resolved_at` MUST 被清空

#### Scenario: 对已关闭工单回复
- **WHEN** 用户或管理员对 `closed` 状态的工单追加回复
- **THEN** 系统 MUST 返回 409 与 `ticket_closed`
- **THEN** 系统 MUST NOT 写入消息

#### Scenario: 非法状态流转
- **WHEN** 管理员请求把 `closed` 工单改为 `processing`
- **THEN** 系统 MUST 返回 409 与 `invalid_ticket_transition`

### Requirement: 用户只能访问自己的工单

系统 SHALL 在所有用户端工单接口按 `user_id` 过滤。跨用户访问 MUST 表现为 404，不得暴露工单是否存在。

#### Scenario: 访问他人工单
- **WHEN** 用户请求不属于自己的工单详情或追加回复
- **THEN** 系统 MUST 返回 404 与 `ticket_not_found`

### Requirement: 工单未读计数必须准确

系统 SHALL 在 `tickets` 表维护 `user_unread_count` 与 `admin_unread_count`。写入一条面向对方的消息 MUST 递增对方计数，对方读取详情 MUST 将其归零。

#### Scenario: 管理员回复后用户未读
- **WHEN** 管理员对工单追加一条非内部备注消息
- **THEN** 该工单 `user_unread_count` MUST 递增 1
- **THEN** `admin_unread_count` MUST 归零

#### Scenario: 用户读取详情
- **WHEN** 用户成功读取本人工单详情
- **THEN** `user_unread_count` MUST 归零

#### Scenario: 内部备注不计入用户未读
- **WHEN** 管理员追加 `is_internal=true` 的消息
- **THEN** `user_unread_count` MUST NOT 变化
- **THEN** 该消息 MUST NOT 出现在用户端详情中

### Requirement: 工单创建必须限流

系统 SHALL 限制单用户同时未关闭工单数与创建频率，超限返回 429。

#### Scenario: 未关闭工单过多
- **WHEN** 用户已有 10 个状态不为 `closed` 的工单，再次创建
- **THEN** 系统 MUST 返回 429 与 `ticket_quota_exceeded`

#### Scenario: 创建过于频繁
- **WHEN** 同一用户在 60 秒内第二次创建工单
- **THEN** 系统 MUST 返回 429 与 `ticket_rate_limited`

### Requirement: 用户必须能确认关闭工单

系统 SHALL 允许用户关闭本人处于 `open`、`processing` 或 `resolved` 的工单，关闭后 MUST 记录 `closed_at`。

#### Scenario: 用户关闭工单
- **WHEN** 用户对本人非 `closed` 工单请求关闭
- **THEN** 状态 MUST 变为 `closed`
- **THEN** `closed_at` MUST 被设置为当前时间
