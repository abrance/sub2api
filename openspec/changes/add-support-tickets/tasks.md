## 1. 数据层

- [x] 1.1 新增 `backend/migrations/258_support_tickets.sql`：`tickets`、`ticket_messages` 两表、CHECK 约束与 4 个索引，与 design D1 一致
- [x] 1.2 新增 `backend/ent/schema/ticket.go` 与 `backend/ent/schema/ticket_message.go`，字段类型对齐迁移（`timestamptz`、`text`），`ticket_message` 通过 edge 关联 `ticket`
- [x] 1.3 运行 ent 代码生成，确认生成代码只新增文件，不改动既有实体
- [x] 1.4 新增 `backend/internal/domain/ticket.go`：状态/分类常量、`CanTransition(from,to)`、分类合法性校验

## 2. 仓储

- [x] 2.1 `backend/internal/repository/ticket_repo.go`：`Create`、`GetByID`、`GetByIDForUser`、`ListByUser`、`ListAdmin`（含用户/密钥 JOIN）、`CountByStatus`、`CountOpenByUser`
- [x] 2.2 消息写入只暴露 `AppendMessage(ctx, tx, ...)` 供 service 事务调用，不提供裸 `Create`
- [x] 2.3 列表查询一次性取用户与密钥信息，禁止循环内查询（design Risks）
- [x] 2.4 集成测试：`ON DELETE CASCADE`（删工单删消息、删用户删工单）、`api_key_id` 的 `SET NULL`

## 3. 服务

- [x] 3.1 `backend/internal/service/ticket_service.go`：`Create`、`ListForUser`、`GetForUser`、`AppendUserMessage`、`CloseByUser`、`UnreadCount`
- [x] 3.2 `ListForAdmin`、`GetForAdmin`、`AdminAppend`、`UpdateStatus`、`Stats`
- [x] 3.3 状态流转全部走 `domain.CanTransition`，非法流转返回 `ErrInvalidTicketTransition`
- [x] 3.4 事务：写消息 + 状态 + 未读计数 + `last_message_at` 同事务，任一步失败整体回滚
- [x] 3.5 用户回复 `resolved` 工单自动重开并清空 `resolved_at`/`resolved_by`
- [x] 3.6 限流：未关闭工单 ≤10、创建间隔 60s（Redis `SET NX EX`），常量放文件顶部
- [x] 3.7 校验 `api_key_id` 归属，非本人密钥返回 `invalid_api_key_reference`
- [x] 3.8 单测：状态机全矩阵、限流两条路径、内部备注不影响用户未读、`closed` 工单拒绝回复

## 4. 接口与路由

- [x] 4.1 `backend/internal/handler/dto/ticket.go`：用户端与管理端两套 DTO（design D7），内部备注不出现在用户端
- [x] 4.2 `backend/internal/handler/ticket_handler.go`：6 个用户端接口
- [x] 4.3 `backend/internal/handler/admin/ticket_handler.go`：5 个管理端接口，`PATCH` 与 `POST /messages` 分离
- [x] 4.4 `routes/user.go` 注册 `tickets` 路由组；`routes/admin.go` 新增 `registerTicketRoutes`
- [x] 4.5 管理端路由套用 `tickets.read` / `tickets.write` 权限
- [x] 4.6 错误码映射到 404/409/429/400（design API 契约表）
- [x] 4.7 `service/wire.go` 注入 `TicketService` 与 repository
- [x] 4.8 路由契约测试：跨用户访问 404、缺权限 403、`closed` 工单回复 409

## 5. 前端

- [x] 5.1 `frontend/src/api/tickets.ts`：用户端 + 管理端请求函数，管理端走 `adminUIRequest`
- [x] 5.2 `frontend/src/types/index.ts` 增加 `Ticket`、`TicketMessage`、`TicketStatus`、`TicketCategory` 类型
- [x] 5.3 `frontend/src/views/user/TicketsView.vue`：列表、状态筛选、新建对话框
- [x] 5.4 `frontend/src/views/user/TicketDetailView.vue`：消息流、回复框、确认关闭
- [x] 5.5 `frontend/src/views/admin/TicketsView.vue`：筛选栏、表格、详情抽屉（回复 + 内部备注 + 状态操作）
- [x] 5.6 `frontend/src/router/index.ts` 注册 `/tickets`、`/tickets/:id`、`/admin/tickets`
- [x] 5.7 `AppSidebar.vue` 增加「我的工单」与「工单管理」入口及未读/待处理徽标
- [x] 5.8 补齐 `i18n/locales/zh` 与 `en` 全部新增键，保持 `localeKeyCompleteness` 通过
- [x] 5.9 Vitest：api 请求形状、i18n 键完整性

## 6. 验收

- [x] 6.1 `cd backend && go test -tags=unit ./internal/domain ./internal/service -run Ticket`
- [x] 6.2 `cd backend && go test -tags=integration ./internal/repository -run Ticket`
- [x] 6.3 `cd backend && golangci-lint run ./...`
- [x] 6.4 `cd frontend && pnpm test && pnpm build`
- [ ] 6.5 手工闭环：创建 → 管理员回复并 resolved → 用户看到未读 → 用户回复重开 → 管理员关闭
