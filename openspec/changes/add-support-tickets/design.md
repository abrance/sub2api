## Context

动机见 proposal.md。与方案相关的现状：

- 已有完整的「公告」切片可作模板：`ent/schema/announcement.go` → `migrations/0xx_*.sql` → `repository/announcement_repo.go` → `service/announcement_service.go` → `handler/announcement_handler.go` + `handler/admin/announcement_handler.go` → `routes/user.go` / `routes/admin.go` → `service/wire.go` → 前端 `api/announcements.ts` + `views/admin/AnnouncementsView.vue` + `router/index.ts` + `AppSidebar.vue` + `i18n/locales/{en,zh}`。
- 用户端路由组在 `backend/internal/server/routes/user.go`，鉴权后通过 `middleware2.GetAuthSubjectFromContext(c)` 取 `subject.UserID`。
- 管理端路由组在 `backend/internal/server/routes/admin.go`，按功能拆成 `registerXxxRoutes`，已存在 `registerAnnouncementRoutes` 样板。
- 管理密钥权限以字符串点号形式表达（如 `accounts.update`、`groups.models.read`），由 `internal/.../adminaccess` 的 `Principal.Policy.Rules[].Permissions` 承载。
- 前端用户端页面在 `views/user/`，管理端在 `views/admin/`；侧栏为 `components/layout/AppSidebar.vue` 内的静态数组，管理端菜单支持 `featureFlag` 与徽标。
- 前端文案必须同时补 `i18n/locales/zh` 与 `en`，`i18n/__tests__/localeKeyCompleteness.spec.ts` 会校验键完整性。
- 当前迁移最大编号为 `257`。

## Goals / Non-Goals

**Goals:**
- 一条可走通的闭环：用户提问 → 管理员回复并标记已解决 → 用户确认关闭（或回复重新打开）。
- 数据模型只有两张表，状态机集中在一个纯函数里，便于单测。
- 管理端能快速筛出「待处理」工单，用户端能看到「有没有人回我」。
- 复用既有分页、响应、鉴权、i18n 与页面骨架，不新增依赖。

**Non-Goals:**
- 不做附件/截图上传（需要新存储路径与病毒扫描），后续需要时再开独立 change。
- 不做邮件、短信、站内信推送；未读只在页面徽标体现。
- 不做 SLA、超时升级、自动分派、多管理员协作/抢单。
- 不做工单模板、FAQ 自助、知识库。
- 不允许用户删除工单（审计需要保留）。
- 不与外部工单系统（Jira/禅道）同步。

## Decisions

### D1：两张表，消息独立成行

`tickets` 存工单主体与派生状态，`ticket_messages` 存会话。否决「工单表单字段 `admin_reply` + `user_reply`」方案：一旦用户回一句「还是不行」就需要再加一轮字段，且无法保留完整上下文。

```sql
-- 258_support_tickets.sql
CREATE TABLE tickets (
  id               BIGSERIAL PRIMARY KEY,
  user_id          BIGINT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  subject          VARCHAR(200) NOT NULL,
  category         VARCHAR(32)  NOT NULL DEFAULT 'other',
  status           VARCHAR(20)  NOT NULL DEFAULT 'open',
  api_key_id       BIGINT NULL REFERENCES api_keys(id) ON DELETE SET NULL,
  user_unread_count  INT NOT NULL DEFAULT 0,
  admin_unread_count INT NOT NULL DEFAULT 0,
  last_message_at  TIMESTAMPTZ NOT NULL DEFAULT now(),
  last_message_by  VARCHAR(10) NOT NULL DEFAULT 'user',
  resolved_at      TIMESTAMPTZ NULL,
  resolved_by      BIGINT NULL,
  closed_at        TIMESTAMPTZ NULL,
  created_at       TIMESTAMPTZ NOT NULL DEFAULT now(),
  updated_at       TIMESTAMPTZ NOT NULL DEFAULT now(),
  CONSTRAINT tickets_status_check   CHECK (status IN ('open','processing','resolved','closed')),
  CONSTRAINT tickets_category_check CHECK (category IN ('recharge','quota','api_key','api_error','other'))
);

CREATE TABLE ticket_messages (
  id          BIGSERIAL PRIMARY KEY,
  ticket_id   BIGINT NOT NULL REFERENCES tickets(id) ON DELETE CASCADE,
  author_type VARCHAR(10) NOT NULL,
  author_id   BIGINT NOT NULL,
  body        TEXT NOT NULL,
  is_internal BOOLEAN NOT NULL DEFAULT false,
  created_at  TIMESTAMPTZ NOT NULL DEFAULT now(),
  CONSTRAINT ticket_messages_author_check CHECK (author_type IN ('user','admin'))
);

CREATE INDEX idx_tickets_user_last    ON tickets (user_id, last_message_at DESC);
CREATE INDEX idx_tickets_status_last  ON tickets (status, last_message_at DESC);
CREATE INDEX idx_tickets_status_user  ON tickets (status, user_id);
CREATE INDEX idx_ticket_messages_ticket ON ticket_messages (ticket_id, id);
```

`author_id` 不加外键：管理员账号与用户账号是不同来源，且审计要求即使账号删除也保留 `author_type`。`api_key_id` 用 `SET NULL`：密钥删除不应删掉工单，但用户仍能描述问题。

### D2：状态机是纯函数

`internal/domain/ticket.go` 定义常量与 `CanTransition(from, to string) bool`，所有状态变更（用户回复、用户关闭、管理员流转）都必须过这个函数，service 层不允许直接赋值状态。

| from | to | 触发 |
| --- | --- | --- |
| open | processing | 管理员认领 |
| open | resolved | 管理员直接回复解决 |
| open | closed | 用户或管理员关闭 |
| processing | resolved | 管理员回复解决 |
| processing | closed | 用户或管理员关闭 |
| resolved | open | 用户回复（自动重开） |
| resolved | closed | 用户确认或管理员关闭 |
| closed | — | 终态 |

`resolved → open` 由用户追加回复隐式触发，不暴露为显式接口，避免前端忘记调用。重开时清空 `resolved_at`、`resolved_by`。

### D3：未读用计数器，不用每次 COUNT

`user_unread_count` / `admin_unread_count` 是冗余列，写入消息时在同一事务里 `+1`，读取详情时 `=0`。理由：列表页与侧栏徽标是高频请求，`COUNT(*) FROM ticket_messages WHERE ...` 会随消息量增长而变慢；两列的更新点只有两处（追加消息、读取详情），一致性风险可控。

`is_internal=true` 的消息只递增 `admin_unread_count`，不触碰用户侧。

### D4：分类枚举固定 5 项，不做优先级

`recharge`（充值/订单）、`quota`（额度/用量）、`api_key`（密钥）、`api_error`（接口报错）、`other`（其他）。不做 `priority` 字段：单站点运营时管理员按 `last_message_at` 倒序处理已经够用，优先级需要额外的分级标准与前端交互，属于后续迭代。

分类只用于筛选与前端表单下拉，不影响任何后端逻辑分支。

### D5：限流用固定常量 + 现有 Redis

- 单用户未关闭工单上限 10（`status <> 'closed'`）。
- 创建间隔 60 秒：Redis `SET ticket:create:{userID} 1 NX EX 60`，已存在则 429。
- 常量放 `service/ticket_service.go` 顶部，不做后台可配。理由：可配项需要设置页面、校验、默认值与文档，收益低；真要改就改常量发版。

限流在事务外先执行，避免占住连接。

### D6：管理端回复 + 状态变更合并为一个接口

`POST /admin/tickets/:id/messages` 的请求体同时携带 `body`、`is_internal`、可选 `status`。一次请求完成「回复 + 标记已解决」，符合管理员实际操作习惯，也避免前端两次调用导致的中间态（消息已发但状态没改）。

事务边界：写消息、更新状态、更新未读计数、更新 `last_message_at` 在一个 `ent` 事务内完成。

备选：`POST /messages` + `PATCH /:id` 两个接口。否决：需要前端处理部分失败，且两次调用之间会有「已回复但仍是 open」的可见窗口。

### D7：用户端与管理端返回不同 DTO

用户端 DTO 不含 `is_internal` 消息、不含 `admin_unread_count`、不含 `resolved_by`。管理端 DTO 额外包含用户 `username`/`email`、`api_key_name`、`admin_unread_count` 与内部备注。

两者不复用同一个 struct：字段级泄露比多写 20 行 DTO 代价高。

### D8：权限点接入既有 adminaccess

新增 `tickets.read`、`tickets.write`。全权限管理员走现有 bypass 分支；自定义管理密钥需要在策略里显式授予。不新增权限分组，也不改 `adminaccess` 包本身——只在路由注册处套用既有的 `requirePermission("tickets.read")` 之类辅助函数。

### D9：未读徽标挂在侧栏菜单项，不动公告铃铛

`AppSidebar.vue` 的用户菜单项支持徽标样式复用公告未读的实现方式，新增 `nav.tickets` 并显示 `user_unread_count` 汇总；管理端 `nav.adminTickets` 显示 `open` 数量。公告铃铛的语义保持「仅公告」，不混入工单。

### D10：前端页面拆分

- `views/user/TicketsView.vue`：表格 + 状态筛选 + 「新建工单」对话框（主题、分类下拉、关联密钥可选、正文）。
- `views/user/TicketDetailView.vue`：消息流（用户消息右、管理员消息左、内部备注不出现）+ 底部回复框 + 「问题已解决，关闭工单」按钮。
- `views/admin/TicketsView.vue`：筛选栏（状态/分类/关键字/用户 ID）+ 表格 + 右侧抽屉详情（消息流含内部备注、回复框、内部备注开关、状态操作按钮）。
- `api/tickets.ts`：用户端与管理端请求函数放同一文件，管理端走 `adminUIRequest`。

不抽公共消息气泡组件：三处样式差异（内部备注、系统状态事件）会让抽象成本高于重复。

## API 契约

用户端（`/api/v1/tickets`，均需登录）：

| 方法 | 路径 | 说明 |
| --- | --- | --- |
| POST | `/tickets` | 创建：`{subject, category, content, api_key_id?}` |
| GET | `/tickets` | 列表：`?status=&page=&page_size=` |
| GET | `/tickets/:id` | 详情（含消息，读取后用户未读归零） |
| POST | `/tickets/:id/messages` | 追加回复 `{body}` |
| POST | `/tickets/:id/close` | 用户确认关闭 |
| GET | `/tickets/unread-count` | `{count}` |

管理端（`/admin/tickets`）：

| 方法 | 路径 | 权限 | 说明 |
| --- | --- | --- | --- |
| GET | `/admin/tickets` | `tickets.read` | `?status=&category=&user_id=&keyword=&page=&page_size=` |
| GET | `/admin/tickets/stats` | `tickets.read` | `{open,processing,resolved,closed,total}` |
| GET | `/admin/tickets/:id` | `tickets.read` | 详情（含内部备注，读取后管理员未读归零） |
| POST | `/admin/tickets/:id/messages` | `tickets.write` | `{body?, is_internal?, status?}`，至少一个字段 |
| PATCH | `/admin/tickets/:id` | `tickets.write` | 仅状态流转 `{status}` |

错误码：`ticket_not_found`(404)、`ticket_closed`(409)、`invalid_ticket_transition`(409)、`ticket_quota_exceeded`(429)、`ticket_rate_limited`(429)、`invalid_api_key_reference`(400)。

## Risks

- **未读计数器漂移**：任何新增的消息写入路径都必须走同一个 service 方法。缓解：`ticket_messages` 只允许通过 `TicketService.AppendMessage` 写入，repository 不对外暴露裸 `Create`。
- **`users` 删除级联删工单**：删除用户会连同工单与消息消失，审计信息丢失。缓解：管理员删除用户前应先导出或关闭相关工单；本次不改为软删除。
- **管理端列表 N+1**：列表需要显示用户名、密钥名。缓解：repository 用一次 `JOIN`（或 `ent` 的 eager load）取用户与密钥，禁止在循环里查询。
- **长正文**：正文上限 10000 字符，不做 Markdown 渲染（纯文本 + 换行保留），避免 XSS 面。

## Migration Plan

1. 新增 `258_support_tickets.sql`，纯 `CREATE TABLE`，无数据回填，可在线执行。
2. ent schema 与生成代码同步（`make ent` 或项目既有生成命令）。
3. 后端按 domain → repository → service → handler → routes → wire 顺序落地，每步可独立编译。
4. 前端最后接入，功能默认对全部登录用户可见，无开关。
5. 回滚：删除两张表即可，无其他表依赖；前端路由与侧栏入口需同版本回退。

## Verification

- `cd backend && go test -tags=unit ./internal/service -run Ticket` 覆盖状态机与限流。
- `cd backend && go test -tags=unit ./internal/domain -run Ticket` 覆盖 `CanTransition` 全矩阵。
- `cd backend && go test -tags=integration ./internal/repository -run Ticket` 覆盖级联删除与事务回滚。
- 路由契约测试：用户端越权访问返回 404、管理端缺权限返回 403。
- `cd frontend && pnpm test` 覆盖 `api/tickets.ts` 请求形状与 i18n 键完整性。
- 手工验收：用户创建 → 管理员回复并 resolved → 用户收到未读 → 用户回复重开 → 管理员关闭。
