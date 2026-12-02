## ADDED Requirements

### Requirement: 管理员必须能列出与筛选工单

系统 SHALL 提供管理端工单列表接口，支持按状态、分类、用户 ID、关键字（主题或正文）筛选，按最后消息时间倒序分页。

#### Scenario: 按状态筛选待处理工单
- **WHEN** 管理员请求 `GET /admin/tickets?status=open&page=1&page_size=20`
- **THEN** 响应 MUST 只包含状态为 `open` 的工单
- **THEN** 响应 MUST 包含分页元信息与每项的用户名、邮箱、分类、状态、未读数、最后消息时间

#### Scenario: 关键字搜索
- **WHEN** 管理员请求 `keyword=充值`
- **THEN** 系统 MUST 匹配主题或任一消息正文包含该关键字的工单

### Requirement: 管理员必须能回复并闭环工单

系统 SHALL 允许管理员对非 `closed` 工单追加回复或内部备注，并可将状态流转为 `processing`、`resolved`、`closed`。标记 `resolved` MUST 记录 `resolved_at` 与 `resolved_by`。

#### Scenario: 管理员回复并标记已解决
- **WHEN** 管理员追加一条 `is_internal=false` 的消息并请求状态 `resolved`
- **THEN** 系统 MUST 在同一事务内写入消息、更新状态、递增 `user_unread_count`、记录 `resolved_at` 与 `resolved_by`
- **THEN** 任一写入失败时 MUST 整体回滚

#### Scenario: 管理员写内部备注
- **WHEN** 管理员追加 `is_internal=true` 的消息
- **THEN** 该消息 MUST 只在管理端可见
- **THEN** 工单状态 MUST NOT 因此变化

#### Scenario: 管理员认领工单
- **WHEN** 管理员把 `open` 工单状态改为 `processing`
- **THEN** 状态 MUST 变为 `processing`

#### Scenario: 关闭工单
- **WHEN** 管理员把非 `closed` 工单状态改为 `closed`
- **THEN** 状态 MUST 变为 `closed` 且 `closed_at` MUST 被设置

### Requirement: 管理端工单接口必须受权限点约束

系统 SHALL 要求读取接口具备 `tickets.read`，写入接口具备 `tickets.write`。全权限管理员 MUST 默认通过；无权限的自定义管理密钥 MUST 被拒绝。

#### Scenario: 只读密钥尝试回复
- **WHEN** 持有 `tickets.read` 但没有 `tickets.write` 的管理密钥调用回复接口
- **THEN** 系统 MUST 返回 403

#### Scenario: 无权限密钥读取列表
- **WHEN** 管理密钥不含 `tickets.read`
- **THEN** 系统 MUST 返回 403

### Requirement: 管理端必须提供状态计数

系统 SHALL 提供 `GET /admin/tickets/stats`，返回各状态工单数量，用于侧栏待处理徽标。

#### Scenario: 查询状态计数
- **WHEN** 管理员请求状态计数
- **THEN** 响应 MUST 包含 `open`、`processing`、`resolved`、`closed` 与 `total` 的数量
- **THEN** 查询 MUST 走 `status` 索引，不得全表扫描消息表

### Requirement: 管理操作必须留痕

系统 SHALL 对管理员的工单状态变更与回复记录结构化日志，包含 `ticket_id`、`admin_id`、`from_status`、`to_status`。

#### Scenario: 状态变更日志
- **WHEN** 管理员将工单从 `processing` 改为 `resolved`
- **THEN** 系统 MUST 输出一条包含 `ticket_id`、`admin_id`、`from_status=processing`、`to_status=resolved` 的结构化日志
