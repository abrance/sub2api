# 运行时配置与资产现状

采集时间：2026-12-04

## 一、环境变量（cops `apps/sub2api/.env`，非敏感）

| 变量 | 值 | 说明 |
|---|---|---|
| `SUB2API_IMAGE` | `ghcr.io/abrance/sub2api` | 本 fork 的镜像 |
| `SUB2API_IMAGE_TAG` | `0.2.28-8` | 部署即改这一行 |
| **`GATEWAY_STREAM_EARLY_PING_SECONDS`** | **`3`** | 等上游响应头超 3s 就先写 SSE 注释帧，绕开 CDN 回源首字节超时 |
| `A6POOL_ENABLED` | `true` | A6 上游路由池调度由 cloud2 接管 |
| `SUB2API_RUN_MODE` | `standard` | 完整 SaaS（含分组倍率/余额/充值） |
| `SUB2API_PORT` | `8080` | 只绑 `127.0.0.1` |
| `ADMIN_EMAIL` | `xiaoy@xiaoyxq.top` | 登录用 |
| `UPDATE_PROXY_URL` | `http://10.193.0.9:3128` | cloud2 直连 GitHub 不稳，价格表/版本同步走出站代理 |
| `SUB2API_DB_IMAGE_TAG` | `18-alpine` | postgres |
| `SUB2API_REDIS_IMAGE_TAG` | `8-alpine` | redis |
| `TZ` | `Asia/Shanghai` | |

敏感项在 `/opt/cops/secrets/sub2api.env`（600，不入库）：
`POSTGRES_PASSWORD` / `REDIS_PASSWORD` / `JWT_SECRET` / `TOTP_ENCRYPTION_KEY` /
`ADMIN_PASSWORD`，另外 `A6POOL_ENC_KEY` 也在此下发。

> 五个必需项缺一不可：缺库口令=起不来；缺 JWT=重启掉线；缺 TOTP=2FA 失效；
> 缺管理员密码=首启随机生成、登录不上。

compose 里另外固定的：`AUTO_SETUP: "true"`、`SERVER_MODE: release`、`OPS_ENABLED: "true"`。

### 早发帧的意义

`GATEWAY_STREAM_EARLY_PING_SECONDS=3` 是应对
[CDN 回源首字节超时](../rca/2026-12-01-pi-stream-unexpected-eof.md) 的源站侧根治：

- `stream=true` 且上游超过 3s 没给响应头 → 先写 `200 + text/event-stream + ": keepalive\n\n"`
- 让链路上有字节流动，CDN 不会 reset
- 代价：一旦写了头，就不能靠换账号改写 HTTP 状态码

**只对流式请求生效。非流式请求完全依赖 CDN 的「回源加载时间」参数。**

## 二、分组与账号现状（快照，2026-12-04）

### 分组

| id | 名称 | platform | 状态 | 绑定账号 |
|---|---|---|---|---|
| 1 | default | anthropic | active | — |
| 2 | deepseek | openai | active | **无** |
| 3 | gpt | openai | active | **无** |
| 4 | DS-015 | openai | active | **无** |
| 5 | GPT-015 | openai | active | `A6-GPT-015--低延迟` |
| 6 | DS-030 | openai | active | **无** |
| 7 | DS-015 (Copy) | openai | inactive | **无** |
| 8 | DS-015 | deepseek | active | `DS-008--低价优先` |
| 9 | DS-03 | deepseek | active | `DS-008-请求成功率优先`、`DS-codekey` |
| 10 | DS-01-test-f | deepseek | active | `FAPI-DS-01` |
| 11 | DS-04（98缓 官Key） | deepseek | active | — |
| 12 | rca-cdn-test | openai | active | **无**（`rca-slow-stub`，探针 `responses_supported=false`） |
| 13 | GPT-02全模稳定不降智 | openai | active | `codekey-gpt-01` |
| 14 | GPT-007 | anthropic | active | — |
| 15 | GPT-007 | openai | active | `codekey-GPT-006` |

> **9 个 openai 分组里有 6 个没绑账号**（2/3/4/6/7/12）。打到这些分组会直接报
> `no available account`，跟协议无关。要卖就得先绑账号。

### 账号（上游）

| id | 名称 | platform | base_url | responses 探针 | WS v2 |
|---|---|---|---|---|---|
| 1 | 国模008--低延迟 | openai | api.a6api.vip | `true` | off |
| 2 | A6-GPT-015--低延迟 | openai | api.a6api.vip | `true` | off |
| 3 | 国模008-2--低延迟 | openai | api.a6api.vip | `true` | off |
| 4 | DS-008--低价优先 | deepseek | api.a6api.vip | mode=auto | — |
| 5 | DS-008-请求成功率优先 | deepseek | api.a6api.vip | mode=auto | — |
| 6 | FAPI-DS-01 | deepseek | api.f-api.site | mode=force_responses | — |
| 7 | DS-INAI-04 | deepseek | api.inai.top | mode=auto | — |
| 8 | DS-codekey | deepseek | api.codekey.ai | mode=auto | — |
| 9 | rca-slow-stub | openai | 172.28.0.1:18080 | `false` | — |
| 10 | codekey-gpt-01 | openai | api.codekey.ai | `true` | off |
| 11 | codekey-GPT-006 | openai | api.codekey.ai | `true` | off |

`openai_responses_supported` 由探针在创建/修改账号时一次性落标，
缺失时按「现状即证据」默认走 Responses（`internal/pkg/openai_compat/upstream_capability.go`）。

**所有 openai 账号 WS v2 均为 off**，所以 WebSocket ingress 当前不可用，
见 [cdn-nginx.md](./cdn-nginx.md) §四。

## 三、Responses 协议可用性（实测 2026-12-04）

用 `GPT-007` 分组（账号 `codekey-GPT-006`）实打：

| 场景 | 结果 |
|---|---|
| 源站 `POST /v1/responses` stream | `200`，11 事件，含 `response.completed` |
| 经 CDN stream | `200`，11 事件，`X-Cache-Lookup: Cache Miss` |
| 经 CDN 非流式（长输出） | `200`，TTFB 17.94s，5617 字节 |
| 经 CDN WS 握手 | `101 Switching Protocols`（CDN 透传） |
| WS 空闲 15s | ❌ CDN 静默拆连（15.00s，不可调） |
| WS 首帧 `response.create` | ❌ `no available OpenAI accounts … (filtered: excluded=1)` |

`usage_logs` 落库确认路由正确：

```
inbound_endpoint | upstream_endpoint | stream | first_token_ms
/v1/responses    | /v1/responses     | t      | 1434
/v1/responses    | /v1/responses     | f      |   —
```

**结论：HTTP 版 Responses（流式 + 非流式）可用；WS 版三重不可用**（CDN 15s 硬断 +
账号开关全 off + 上游大概率无 WS 端点），详见 [cdn-nginx.md §四](./cdn-nginx.md)。

## 三之二、协议支持矩阵（现状总览）

一句话：**支持 OpenAI Responses（HTTP），不支持 Responses WebSocket；全程 HTTP/1.1。**

### 能力矩阵

| 能力 | 状态 | 说明 |
|---|---|---|
| `POST /v1/responses` 流式（SSE） | ✅ | 实测 11 事件含 `response.completed` |
| `POST /v1/responses` 非流式 | ✅ | 实测 TTFB 17.94s / 5617 字节 |
| `/v1/chat/completions` → 上游 `/v1/responses`（协议转换） | ✅ | 近两周 1665 次 |
| `/v1/responses` → 上游 `/v1/chat/completions`（降级） | ✅ | 8 次（`force_chat_completions` 账号） |
| `GET /v1/responses` **WebSocket** | ❌ | CDN 15s 空闲硬断 + 账号开关全 off + 上游大概率无端点，见 [cdn-nginx.md §四](./cdn-nginx.md) |
| `POST /v1/responses/compact`、`/input_tokens` | ✅ 路由存在 | 子路径有安全白名单，未实测 |
| `GET /v1/models`（Codex 客户端清单） | ✅ | 实测 `Cache Miss`，不缓存 |

### HTTP 版本（三段全部 1.1，实测 2026-12-04）

| 链路 | 版本 | 依据 |
|---|---|---|
| 客户端 → CDN | **1.1** | `curl --http2` 强制仍协商到 `1.1`，CDN 未宣告 h2 ALPN |
| CDN → nginx | **1.1** | nginx `listen 443 ssl` 无 `http2` 参数 |
| nginx → sub2api | **1.1** | `proxy_http_version 1.1` |

**SSE 不需要 h2**，1.1 的 chunked 足够，实测长流正常。h2 只对「多路复用减少连接数」有意义，
当前不是瓶颈。

WS 需要 `proxy_http_version 1.1` + `Upgrade`/`Connection` 头，nginx 侧已配好且能回 101；
卡点在 CDN 那一跳，不在版本。

## 四、已知问题

### P1 — 早发帧 + 非换号 4xx 会吞掉上游错误信息

早发帧已写出 `200` 后，上游返回**非换号** 4xx（400/403/cyber_policy）时走
`handleErrorResponse` 的 `c.JSON`，`WriteHeader` 变空操作，裸 JSON 被追加到 SSE 尾部。

实际影响不是数据损坏（无 `data:` 前缀的行会被客户端丢弃），而是**上游真实错误被掩埋**，
客户端看到「空流」，严格 SDK 报 `stream closed before response.completed`。

可换号的 429/5xx、传输层重置、换号耗尽三条路径都是**对的**。
详见 [RCA §11.2](../rca/2026-12-01-pi-stream-unexpected-eof.md)。代码未修。

### P2 — 没有测试门禁

CI 只剩发版流水线，单元/集成/lint 全删。类型和编译错误由
`pnpm run build` + Go 编译兜底，**逻辑回归没有任何拦截**。

### P3 — 告警只有事件没有通知

`settings.ops_email_notification_config` 的 `alert.recipients` 是空数组，
`ops_alert_events.email_sent` 全 `false`。8 条规则在跑，没人收到。
修法：后台填告警收件人，`min_severity` 建议 `P1`。

### P4 — 单账号分组无 failover

`DS-015`(8)、`DS-01-test-f`(10)、`GPT-015`(5)、`GPT-02…`(13)、`GPT-007`(15) 都是单点，
上游一次 RST/429 就直接 502/503。

### P5 — `:latest` 停在旧版本

registry 上的 `latest` = `0.2.28-6`，流水线不再更新它。任何 `docker pull …:latest`
会拿到 12-03 的旧代码。cloud2 用明确版本号，不受影响。

### P6 — nginx 配置在 GitOps 之外

`/etc/nginx/sites-enabled/ai.xiaoyxq.top.conf` 不在 cops 仓库，
且大概率由 dockpanel 面板生成，面板保存可能覆盖手工改动。

## 五、常用核查

```bash
# 健康
ssh cloud2 'curl -s localhost:8080/health'

# 版本（看 label，不看 tag 名）
ssh cloud2 'sudo docker inspect sub2api \
  --format "{{index .Config.Labels \"org.opencontainers.image.version\"}}"'

# 近 6 小时错误归属
ssh cloud2 "sudo docker exec sub2api-postgres psql -U sub2api -d sub2api -c \"
  select account_id, left(coalesce(error_message,''),60), count(*)
  from ops_error_logs where created_at > now() - interval '6 hours'
  group by 1,2 order by 3 desc limit 10\""

# 流式首字节分布（判断 CDN/上游谁慢）
ssh cloud2 "sudo docker exec sub2api-postgres psql -U sub2api -d sub2api -c \"
  select date_trunc('day',created_at) d, count(*) n,
         round(avg(first_token_ms)) avg_ms, max(first_token_ms) max_ms
  from usage_logs where stream=true and created_at > now() - interval '4 days'
  group by 1 order by 1 desc\""
```

排障手法见 [`../rca/cloud2-sub2api-runbook.md`](../rca/cloud2-sub2api-runbook.md)。
