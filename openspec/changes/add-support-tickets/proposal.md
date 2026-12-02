## Why

当前用户遇到问题（充值不到账、密钥失效、接口报错、额度异常）只能靠外部渠道（群、邮件）联系管理员，管理员也没有可追溯的处理记录，问题是否真的解决无法确认。平台已有用户体系、管理员后台、公告铃铛和分页/筛选组件，但没有任何「用户提交问题 → 管理员处理 → 状态闭环」的载体。

本变更引入最小可用的工单系统：用户提交工单并追加回复，管理员在后台查看、回复、标记已解决并关闭，用户可确认关闭或重新打开。

## What Changes

- 新增 `tickets` 与 `ticket_messages` 两张表及迁移 `258_support_tickets.sql`，ent schema 与生成代码同步。
- 新增工单状态机：`open`（待处理）→ `processing`（处理中）→ `resolved`（已解决）→ `closed`（已关闭）；`closed` 为终态，用户回复 `resolved` 工单自动回到 `open`。
- 新增用户端 API：创建工单、我的工单列表、详情、追加回复、确认关闭、未读总数。
- 新增管理端 API：工单列表（状态/分类/用户/关键字筛选）、详情、回复、内部备注、状态流转（认领/标记已解决/关闭）、状态计数。
- 新增用户端页面 `/tickets`（列表 + 新建）与 `/tickets/:id`（会话详情），管理端页面 `/admin/tickets`（列表 + 详情抽屉）。
- 侧栏新增「我的工单」入口并展示未读徽标，管理端新增「工单管理」入口并展示待处理计数。
- 新增管理端权限点 `tickets.read` / `tickets.write`，接入既有 custom admin key 权限策略。
- 复用现有分页、筛选、i18n、响应封装、管理操作审计与鉴权中间件；不引入附件、邮件推送、SLA、多管理员分配。

## Capabilities

### New Capabilities

- `support-ticket`：用户提交工单、追加回复、确认关闭；工单状态机、未读计数、滥用限流。
- `support-ticket-admin`：管理员工单列表与筛选、回复、内部备注、状态流转与闭环、状态计数、权限点。

### Modified Capabilities

<!-- 无既有能力需要修改：公告、通知铃铛、用户与管理端现有路由均保持不变。 -->

## Impact

- **数据库**：新增 `tickets`、`ticket_messages` 两张表；`users.id` 级联删除工单，`ticket_messages` 随工单级联删除。
- **后端**：`internal/domain/ticket.go`（状态/分类常量与状态机）、`ent/schema/ticket.go`、`ent/schema/ticket_message.go`、`internal/repository/ticket_repo.go`、`internal/service/ticket_service.go`、`internal/handler/ticket_handler.go`、`internal/handler/admin/ticket_handler.go`、DTO、路由注册、wire 注入。
- **管理端 API**：新增 `/admin/tickets*` 路由组，受 `tickets.read` / `tickets.write` 权限约束。
- **用户端 API**：新增 `/api/v1/tickets*` 路由组，仅可访问本人数据。
- **前端**：`api/tickets.ts`、`views/user/TicketsView.vue`、`views/user/TicketDetailView.vue`、`views/admin/TicketsView.vue`、`router/index.ts`、`components/layout/AppSidebar.vue`、`types/index.ts`、中英文 i18n。
- **运维**：无新增外部依赖；不改变现有请求链路与计费逻辑。
