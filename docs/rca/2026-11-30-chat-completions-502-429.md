# RCA：2026-11-30 17:00 后 ai.xiaoyxq.top 大量 502/429/503

> 状态：已定位，部分待上游确认  
> 影响面：`ai.xiaoyxq.top` 的 `/v1/chat/completions`、`/v1/responses`、WebSocket 客户端  
> 相关：上游 A6（`api.a6api.vip`）；账户配置见 [runbook](./cloud2-sub2api-runbook.md)

排查时间：2026-11-30 18:25–18:40 CST
排查对象：cloud2 上的 `sub2api`（镜像 `weishaw/sub2api:0.2.26`，Postgres `sub2api-postgres`）
触发来源：管理员反馈 11-30 17:00 后访问 `v1/chat/complete` 报错

> 说明：`AI_XIAOYXQ_ADMIN_KEY` 在 `~/.llm.env`（`set -a; . ~/.llm.env; set +a` 后使用）。
> 第一轮结论来自 `ssh cloud2` + 容器日志 + Postgres 只读查询；第二轮已用该 key 走 admin API 复核，
> 两条路径结果一致（见第六节）。

## 一、结论速览

17:00 后实际只有 **3 类** 报错，量都不大，但原因完全不同：

| # | 时间 | 现象 | 根因 | 归属 |
|---|------|------|------|------|
| 1 | 17:26:04 | `POST /v1/chat/completions` → **502** | 分组 DS-015 只有 1 个上游账号（#4，`api.a6api.vip`），该次上游 TCP 被重置；失败切换时无第二个账号可切 | 上游网络 + 单账号池 |
| 2 | 17:48–18:20（44 次，约 13s 一次） | `GET /v1/responses`（WebSocket）握手 101 后立即被关闭，日志 `websocket_account_select_failed` | 客户端用 **Responses WebSocket** 接 DS-015，而该分组唯一账号 `platform=deepseek`；WS ingress 只支持 `platform=openai` 账号（代码硬性限制）→ 永远选不到账号 | 客户端传输方式与分组能力不匹配 |
| 3 | 17:51:57 | `/v1/responses` → **429** `group requests-per-minute limit exceeded` | 分组 DS-015 的 `rpm_limit=10`（按 用户1×分组8 计数），17:51 前后 WS 重连抖动 + 正常请求超过 10 次/分 | 限流配置 |

**不是故障的部分**：17:00 后 `/v1/chat/completions` 共 348 次请求，347 次 200、1 次 502；
`/v1/responses` 除上述 WS 选号失败与 1 次 429 外均正常。另有若干 `POST /api/v1/auth/login` 401，是登录尝试，与网关无关。

---

## 二、证据与时间线

### 2.1 总时间线（DB `ops_error_logs`，11:30 起）

| 时间 | 路径 | 状态 | error_type | 说明 |
|------|------|------|-----------|------|
| 14:13:24 | /v1/chat/completions | 403 | billing_error | `insufficient balance`（用户余额，非上游） |
| 15:00:53 | /v1/chat/completions | 502 | upstream_error | `api.a6api.vip` TCP `connection reset by peer` |
| 15:01:15/22 | /v1/chat/completions | 429 | rate_limit_error | 上游 429 `subscription concurrency limit exceeded`（账号 #6 FAPI） |
| 15:01:17/19/23/26 | /v1/chat/completions | 503 | api_error | 选号失败：`no available ... (pool=0)` / `(pool=1, filtered: excluded=1)` |
| 15:46:46 | /v1/chat/completions | 499 | api_error | `api.a6api.vip` `http2: client connection lost` |
| 15:47:05 / 15:52:07 | /v1/chat/completions | 429 | rate_limit_error | 上游 429 并发上限 |
| 16:50:31 | /v1/models | 403 | api_error | `Insufficient account balance`（另一用户） |
| **17:26:04** | **/v1/chat/completions** | **502** | upstream_error | 见 2.2 |
| **17:48–18:20** | **/v1/responses (WS)** | **关闭** | — | 44 次 `websocket_account_select_failed`，见 2.3 |
| **17:51:57** | **/v1/responses** | **429** | api_error | 分组 RPM 超限，见 2.4 |

### 2.2 17:26 的 502：单账号池 + 上游 RST，无 failover

请求 `ba44851f-9894-4151-a988-44131127070e`（user 1 / key 3 / group 8 / model `deepseek-v4.1-flash-1017`）：

```
17:26:04.469 WARN openai_chat_completions.upstream_failover_switching
  account_id=4 upstream_status=502 switch_count=1 max_switches=10
17:26:04.469 WARN openai_chat_completions.account_select_failed
  error="no available OpenAI accounts supporting model: deepseek-v4.1-flash-1017
         (pool=1, filtered: excluded=1)" excluded_account_count=1
```

`ops_error_logs.id=99` 记录的 upstream 原文：

```
Post "https://api.a6api.vip/v1/chat/completions":
read tcp 172.28.0.4:44670->182.16.62.234:443: read: connection reset by peer
```

- 分组 8（DS-015）在 `account_groups` 里只有账号 4 一个成员（pool=1）。
- 上游连接被 RST 后，失败切换把账号 4 放进排除集，重选时无账号可选，最终 502。
- 上游域名 `api.a6api.vip` 解析到 `182.16.62.234` / `172.80.127.126`；18:35 复测根路径返回 403（可连通），说明是间歇性网络/上游抖动，不是持续宕机。
- 账号 4 当前状态 `active/schedulable`，18:28–18:31 仍在正常出流量。

### 2.3 17:48–18:20 的 44 次失败：WS 客户端 + deepseek 分组，结构性不可用

日志特征（17:48:02 起每 ~13 秒一次，共 44 次，最后一条 18:20:51）：

```
openai.websocket_ingress_started          path=/v1/responses  openai_ws_mode=true
openai.websocket_account_select_failed
  model=deepseek-flash group_id=8
  error="no available OpenAI accounts supporting model: deepseek-flash
         (pool=1, filtered: excluded=1)"
  excluded_account_count=0
http request completed status=101  (WS 升级成功后随即被服务端关闭)
```

关键事实：

1. `usage_logs` 中 `openai_ws_mode=true` 的记录数为 **0**（当天 1741 条用量全是 HTTP/SSE），
   即 WS 入口从未成功服务过任何请求。
2. `account_groups` 中分组 8 只有账号 4；账号 4 `platform=deepseek`。
3. 代码路径（`backend/internal/handler/openai_gateway_handler.go:2765`）给 WS ingress 的
   `requiredTransport = responses_websockets_v2_ingress`。
   兼容性判断（`backend/internal/service/openai_account_scheduler.go:1738`）最终走
   `Account.ResolveOpenAIResponsesWebSocketV2Mode()`（`backend/internal/service/account.go:2306`），
   该函数第一行对非 OpenAI 平台直接返回 `off`：

   ```go
   if a == nil || !a.IsOpenAI() { return OpenAIWSIngressModeOff }
   ```

   配置未开启 `gateway.openai_ws.mode_router_v2`（默认 false），因此 compat 落到
   legacy 分支：只有 `Resolve(account).Transport == responses_websockets_v2` 才算通过；
   deepseek 账号解析结果是 `http_sse` → 不通过。
4. legacy 选号循环（`openai_account_scheduler.go:2447-2470`）的写法是：
   选到一个账号 → 检查 transport/capability → 不满足就 `ReleaseFunc()` 并把账号 ID 塞进
   `effectiveExcludedIDs` → 再选一次。第二次因为唯一账号被排除，返回
   `no available ... (pool=1, filtered: excluded=1)`。
   这解释了日志里 `excluded_account_count=0` 与错误文本 `excluded=1` 的不一致：
   外层 `failedAccountIDs` 是空的，`excluded=1` 是选号循环内部临时排除造成的。
   **该错误信息会误导排查方向**（看起来像账号被限流/不可用，实际是传输协议不支持）。

结论：用 WebSocket（OpenAI Responses WS 协议）访问 DS-015 这类 deepseek 分组，在当前版本是
设计上不支持的组合；客户端每次重连都会失败，并被服务端以 “no available account” 关闭。

### 2.4 17:51:57 的 429：分组 RPM 限流

`ops_error_logs.id=100`：

```
path=/v1/responses  user_id=1 api_key_id=3 group_id=8
status=429 error_message="group requests-per-minute limit exceeded"
```

限流实现（`backend/internal/service/billing_cache_service.go:926-1000`）：
按 `(user_id, group_id)` 在 Redis 计数，超过 `group.rpm_limit` 即拒绝。

当前配置：

- `groups.id=8`（DS-015）`rpm_limit = 10`
- `users.id=1` `rpm_limit = 0`（用户级不限）
- `user_group_rate_multipliers` 中 user 1 / group 8 无 `rpm_override`

17:50:30–17:52:30 两分钟内 `/v1/responses` 共 17 次（9×101 WS 升级 + 7×200 + 1×429），
叠加 WS 客户端每 13 秒重连的开销，足以触发 10 次/分的分组上限。

---

## 三、建议处理

按优先级：

1. **让 WS 客户端改回 HTTP/SSE**（立刻消除 44 次失败）
   - 该客户端当前使用 Responses WebSocket；DS-015（deepseek）分组没有 WS 能力。
   - DeepSeek 分组推荐的客户端协议是 `POST /v1/chat/completions`（注意是复数 `completions`；
     `/v1/chat/complete` 不是本服务的路由，直接调用会 404）。
   - `POST /v1/responses` 走普通 HTTP/SSE 也可以（pi 客户端当前就是这么用的，17:48–18:20 全程正常）；
     只有 WebSocket 升级（`GET /v1/responses` + Upgrade）不行。
   - 如果确实需要 WS，只能把请求指向含 `platform=openai` 且开启 WS 的账号的分组，不能指向 DS-015/DS-03 这类 deepseek 分组。

2. **给 DS-015 增加第二个 deepseek 账号**（消除单点 502）
   - 目前 pool=1，账号 4 上游一抖动就直接 502，没有任何 failover 余地。
   - 或者把 DS-015 的 `fallback_group_id` 指向另一个可用 deepseek 分组（注意计费倍率不同）。

3. **视客户端并发调整 `groups.rpm_limit`**
   - DS-015 现在 10 次/分；WS 重连本身会放大请求数。
   - 若客户端确实需要更高并发，可在管理后台调大 group 8 的 `rpm_limit`，或给 user 1 在该分组设 `rpm_override`。

4. **可选：改进错误可读性**
   - `excluded=1` 与 `excluded_account_count=0` 的矛盾，以及 “no available OpenAI accounts” 对非 OpenAI 平台的措辞，容易误导。
   - 可在 legacy 选号循环里把 transport/capability 不匹配单独计入 `filterStats` 原因（例如 `transport_incompatible`），并在错误里显式写出 “WS ingress requires platform=openai”。

## 四、复现用的命令（只读）

```bash
# 容器与状态
ssh cloud2 'docker ps --format "{{.Names}}\t{{.Image}}\t{{.Status}}"'

# 17:00 后 /v1/chat/completions 状态码分布
ssh cloud2 'docker logs --since 2026-11-30T17:00:00+08:00 sub2api 2>&1 \
  | grep "http request completed" | grep "/v1/chat/completions" \
  | grep -oE "\"status_code\": [0-9]+" | sort | uniq -c | sort -rn'

# WS 选号失败
ssh cloud2 'docker logs --since 2026-11-30T17:00:00+08:00 sub2api 2>&1 \
  | grep "websocket_account_select_failed"'

# 错误日志明细
ssh cloud2 "sudo -n docker exec -i sub2api-postgres psql -U sub2api -d sub2api" <<'SQL'
select created_at, request_path, status_code, error_type, error_message,
       upstream_status_code, left(upstream_error_message, 200)
from ops_error_logs
where created_at >= '2026-11-30 17:00+08'
order by created_at;
SQL

# 分组/账号/限流配置
ssh cloud2 "sudo -n docker exec -i sub2api-postgres psql -U sub2api -d sub2api" <<'SQL'
select id, name, platform, rpm_limit, fallback_group_id from groups order by id;
select * from account_groups order by group_id, account_id;
select id, name, platform, type, status, schedulable from accounts order by id;
select id, email, rpm_limit from users where id = 1;
select * from user_group_rate_multipliers where group_id = 8;
SQL
```

## 五、未完成/待确认

- 账号 5（DS-03 分组）与账号 6（DS-01-test-f）在 15:xx 出现上游 `subscription concurrency limit exceeded`，属于 17:00 前的另一段波动，本次未深入追踪。
- WS 失败客户端的 User-Agent 未在访问日志中记录，无法确认具体是哪个客户端（只能确定来自 `183.56.148.119` / `183.56.148.241`，使用 `client_request_id` 重连）。
- 截至 19:00，`account_groups` 中分组 8 仍只有账号 4，`fallback_group_id` 仍为空；如已配置第二账号/回退分组，需确认是否落在其他分组。

## 六、admin API 复核

```bash
set -a; . ~/.llm.env; set +a

# 默认 view=errors 会隐藏业务限流（如分组 RPM 429），用 view=all 看全量
curl -s -G -H "x-api-key: $AI_XIAOYXQ_ADMIN_KEY" \
  'https://ai.xiaoyxq.top/api/v1/admin/ops/errors' \
  --data-urlencode 'start_time=2026-11-30T17:00:00+08:00' \
  --data-urlencode 'end_time=2026-11-30T19:05:00+08:00' \
  --data-urlencode 'view=all' --data-urlencode 'page_size=50'
```

结果与 DB 完全一致：仅 2 条 —— 17:26:04 的 502 与 17:51:57 的 429。
默认 `view=errors` 只返回 502 那条，429 因 `is_business_limited=true` 被归入 excluded 视图。

18:56 之后访问日志中 `/v1/chat/completions` 全部 200，未再出现 WS 选号失败或非 200（唯一 404 是外部扫描 `/api/mcp`）。

---

## 七、19:02–19:11 新一轮报错（客户端切到 chat/completions 之后）

> 追加排查时间：2026-11-30 19:10–19:35

这一轮和 17:26 的 502 不是同一个问题：这次全部集中在
**user 2 / api_key 13 / 分组 10（DS-01-test-f）/ 账号 6（FAPI-DS-01，`https://api.f-api.site`）**，
且 `ops_error_logs` 共 58 条：**22×429 + 31×503 + 5×502**。

### 7.1 5 次 502：上游把长流截断

日志（`openai_gateway_chat_completions_raw.go:436`）：

```
upstream stream truncated before terminal chunk
  error="upstream stream ended before any terminal chunk"
  account_id=6 saw_sse_data=true client_output_started=true
```

对应 `ops_error_logs`：

| id | 时间 | 耗时 | upstream 状态 | 消息 |
|----|------|------|---------------|------|
| 142 | 19:04:44 | 154s | 502 | Upstream Chat Completions stream ended before any terminal chunk |
| 143 | 19:04:44 | — | 502 | 同上 |
| 144 | 19:05:06 | 145s | 502 | 同上 |
| 145 | 19:06:52 | — | 502 | 同上 |
| 146 | 19:07:12 | 137s | 502 | 同上 |

- 三笔能拿到耗时：**137s / 145s / 154s**，都发生在流已经向客户端输出之后
  （`client_output_started=true`），网关无法再换号，只能按 502 收尾。
- 上游是 `api.f-api.site`，模型实际由 `"owned_by":"ollama-cloud"` 提供；直连实测
  一个 4 token 的请求耗时 **3.9s / 24s / 24s / 32s**（4 并发），抖动极大。
- 截断形态是上游干净 EOF，没有 `[DONE]`、没有 `finish_reason`、没有 usage，
  判定为上游中途断流（Cloudflare/worker 边缘断开或供应商主动终止），不是网关超时：
  代码里没有对 SSE 流设固定时长上限。

### 7.2 22 次 429：上游订阅并发上限

`upstream_errors` 原文：

```json
{"code":"SUBSCRIPTION_CONCURRENCY_LIMIT_EXCEEDED",
 "message":"subscription concurrency limit exceeded"}
```

- 账号 6 配置 `concurrency=4`，但 19:02–19:11 客户端并发长请求叠加后仍触发上游订阅级并发上限。
- 触发后账号 6 被写入 `rate_limit_reset_at`（如 19:11:13），期间不再可调度。

### 7.3 31 次 503：分组只有 1 个账号，限流即全挂

`openai_chat_completions.account_select_failed`
`error="no available OpenAI accounts supporting model: deepseek-v4.1-flash (pool=0)"`：

- 分组 10 只有账号 6 一个成员，账号 6 被上游 429 冷却后 pool 直接归零 → 503。
- 与 17:26 的 502 同源问题：**单账号池没有 failover 余地**。

### 7.4 处理建议

1. **降低账号 6 的并发**（`concurrency: 4 → 2`）或限制客户端并行长请求数量，
   避免触发 FAPI 的订阅并发上限（这是本次 429/503 的直接原因）。
2. **给分组 10 加第二个账号，或配置 `fallback_group_id`**，否则账号 6 一被限流就整组 503。
3. **502 截断找上游确认**：`api.f-api.site` 对长流（>2 分钟）会中途断开；
   短期靠客户端重试/缩短单次请求，长期换更稳的上游或把该分组切到账号 4（`api.a6api.vip`）。
4. 19:12 之后同一 key 的请求恢复正常（19:17–19:25 平均 22–37s，全部 200），
   说明是突发并发叠加，不是持续性故障。

---

## 八、A6 工单材料（`api.a6api.vip`）

**结论：属于 A6 的是连接层错误（TCP RST / HTTP2 lost / TLS 超时），
不是 19:0x 的 FAPI 流截断与订阅并发 429（那是 `api.f-api.site`，账号 6）。**

近三天同类错误（`ops_error_logs.upstream_error_message`）：

| 时间 | 状态 | 账号 | 端点 | 上游错误 |
|------|------|------|------|----------|
| 11-28 19:38:11 | 502 | #4 | `/responses` | `http2: client connection lost` |
| 11-29 16:15:59 | 499 | #2 | `/v1/responses` | `net/http: TLS handshake timeout` |
| 11-30 15:00:53 | 502 | #5 | `/v1/chat/completions` | `read tcp 172.28.0.4:37458->182.16.62.234:443: read: connection reset by peer` |
| 11-30 15:46:46 | 499 | #4 | `/v1/chat/completions` | `http2: client connection lost`（已持续 46s） |
| 11-30 17:26:04 | 502 | #4 | `/v1/chat/completions` | `read tcp 172.28.0.4:44670->182.16.62.234:443: read: connection reset by peer` |
| 11-30 19:50:57 | 502 | #5 | `/v1/chat/completions` | `read tcp 172.28.0.4:48550->182.16.62.234:443: read: connection reset by peer` |

补充信息：

- 我方出口 IP：`172.28.0.4`（容器直连，无代理）
- 上游域名解析：`api.a6api.vip` → `182.16.62.234`、`172.80.127.126`（CNAME `main.apisnode.cc`）
- 复测根路径：`https://api.a6api.vip/` 返回 403，TLS 1.1–2.6s，当前可连通
- 受影响模型：`deepseek-v4.1-flash-1017`（deepseek 分组）、`gpt-6.1-sol`（GPT 分组）
- 覆盖 3 个不同账号（#2/#4/#5）、两种端点（`/v1/chat/completions`、`/v1/responses`），
  说明不是单个 key 或单条连接的问题

**建议工单措辞**：请核查 2026-11-30 15:00、15:46、17:26、19:50（CST）前后，
源 IP `172.28.0.4` 到 `182.16.62.234:443` 的连接是否有 RST / HTTP2 GOAWAY / 边缘节点异常；
错误均为连接被对端重置或 HTTP2 连接丢失，非 4xx/5xx 业务响应。

---

## 九、A6 官方排障文档要点（a6api.vip/#/docs?topic=errors）

对本次排查有用的部分：

1. **请求 ID 响应头是 `X-Oneapi-Request-Id`**，文档要求工单提供请求 ID、错误码、时间、接口地址。
   现状：账号 4/5 未配置 `upstream_request_id_header`，账号 6 配的是无意义值 `"f"`，
   所以 `usage_logs.upstream_request_id` 基本拿不到 A6 的 ID。
   **建议**：给 A6 账号的 `extra.upstream_request_id_header` 设为 `X-Oneapi-Request-Id`。
2. **错误分两段**：未开始输出 → HTTP 非 200 + 错误 JSON；已开始输出 → HTTP 200 + 流内 error 事件。
   与我们的日志一致：14:21 的 `smart_route_stream_commit_failure` 就是流内错误事件，
   网关只能转成 502，且文档明确“已产生输出可能已计费，先查调用日志再决定是否重试”。
3. **`503` 在 A6 侧的含义是“无可用商家 / 个人池候选全失败”**；
   我们自己的 503（pool=0）是本地没有可调度账号，两者不要混。
4. **只有 `429 rate_limited` 带 `Retry-After`**；请求频率超限的 429 不带，要指数退避。
   账户并发、商家限流都可能 429。
5. **重试原则**：429/503/504/多数 5xx 可退避重试；400/401/402/403/404 先修正。
   只对“尚未返回内容”的失败自动重试——和网关 `client_output_started` 后不再换号的行为一致。
6. **流式保活**：A6 长时间无内容会发 `: keepalive` 注释行，客户端必须忽略；
   读超时建议设为数分钟，反代需关闭响应缓冲。
   我们的 raw CC 透传会原样转发这些行，不需要额外处理。
7. **`attempt_summary`**：个人路由池全失败时出现，`sent=0` 表示请求根本没发给商家。
   工单里能用来证明“上游未收到”。
8. **`TLS handshake timeout` 不在 A6 错误码表里**：说明请求没到 A6 应用层，
   工单应交由网络/边缘排查，无法提供 `X-Oneapi-Request-Id`。

另：分享链接里的 `ratio_max=0.1&sr_min=90&cache_min=60&ttft_max=30` 是模型市场的筛选条件
（价格比 ≤0.1、成功率 ≥90%、缓存命中 ≥60%、TTFT ≤30s），会决定个人路由池的候选商家；
条件过紧时更容易出现 `smart_route_all_candidates_over_cap` 或 503。

### 9.1 已配置 upstream_request_id_header（2026-12-01 18:03）

通过 admin API（`PUT /api/v1/admin/accounts/:id`，`extra` 全量合并后提交）配置：

| 账号 | 上游 | `upstream_request_id_header` |
|------|------|------------------------------|
| #2 GPT-015 | api.a6api.vip | `X-Oneapi-Request-Id` |
| #4 DS-008 低价优先 | api.a6api.vip | `X-Oneapi-Request-Id` |
| #5 DS-008 成功率优先 | api.a6api.vip | `X-Oneapi-Request-Id` |
| #6 FAPI-DS-01 | api.f-api.site | `x-request-id`（原值为无意义的 `"f"`） |

账号 #1/#3 已软删除，未改。改前 extra 备份在 `/tmp/accounts_before.json`（本地）。

验证（18:05–18:07 的新请求）：

```
account 4  upstream_request_id = 202612011006003884795688268d9d6I4vZbM8K   (A6 格式)
account 2  upstream_request_id = 202612011006007234679538268d9d6BQsHgE8B   (A6 格式)
account 6  upstream_request_id = 8e7e8169-ac2d-43e0-aaa0-4e0b6a3ceb5a       (FAPI uuid)
```

以后 A6/FAPI 工单可直接从 `usage_logs.upstream_request_id` / `ops_error_logs.upstream_errors` 取请求 ID。

### 9.2 顺带发现：新账号 #7 上游 403

18:04 新增账号 `DS-INAI-03`（`api.inai.top`，分组 9），18:06 首次请求即失败：
`499 / upstream 502 / Upstream access forbidden, please contact administrator`。
该账号刚加入时未配置 `upstream_request_id_header`，403 更像是 iNai 侧拒绝（key/IP/白名单）。
18:18 已补配：`api.inai.top` 未授权请求的响应头实测返回 `x-request-id`（uuid），
故 #7 的 `upstream_request_id_header` 设为 `x-request-id`（`extra` 全量合并，改前备份 `/tmp/acct7_before.json`）。
配置后 #7 仍连续失败两次（18:06 `Upstream access forbidden`、18:12 `Upstream service temporarily unavailable`，
两次都是 499 / upstream 502，无成功用量记录），需先解决 iNai 的授权/可用性。

