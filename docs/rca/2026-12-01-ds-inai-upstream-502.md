# RCA：账号 DS-INAI-03 调用 deepseek-v4.1-flash-1017 持续报错

> 状态：根因已定位在**上游 iNai 侧**，我们侧配置无问题；处置建议待执行
> 影响面：分组 `DS-035（官 98缓）`（group 11）的全部流量
> 首次发现：2026-12-01 18:06
> 相关：[2026-11-30 502/429 事故](./2026-11-30-chat-completions-502-429.md)、[cloud2 runbook](./cloud2-sub2api-runbook.md)

## 一、结论速览

账号 #7 `DS-INAI-03`（上游 `https://api.inai.top`，deepseek 平台）访问 `deepseek-v4.1-flash-1017`
**40%~60% 概率失败**，失败时 4~45 秒后才返回 502，导致客户端先超时断开（记录为 499）。

根因不在我们的网关配置：

1. 账号配置、鉴权、模型映射全部正确，`/v1/models` 带我们的 key 返回 200 且包含该模型。
2. **绕过 sub2api 直连 iNai + 最朴素的 curl 也能复现**（请求体只有 model/stream/max_tokens/messages）。
3. iNai 返回的错误文案 `Upstream access forbidden, please contact administrator` /
   `Upstream service temporarily unavailable` 是**本仓库** `gateway_upstream_response.go` 的原话
   → **iNai 本身也是一套 sub2api**，它把下游上游的 403/5xx 归一化成 502 再吐给我们。
   （若是它拒绝我们的 key，会返回 401，而不是 502。）

同一时刻、同一网关、同一模型，A6 账号 10/10 ~ 16/16 全部成功，秒级返回 → 排除我们这侧。

## 二、时间线

| 时间（CST） | 事件 |
|---|---|
| 12-01 18:04 | 新建账号 #7 `DS-INAI-03`，加入分组 `DS-035（官 98缓）`（group 11，倍率 0.35） |
| 18:06 | 首次请求失败：499 / upstream 502 / `Upstream access forbidden`（耗时 31s） |
| 18:12 | `Upstream service temporarily unavailable`（upstream 502） |
| 18:18 | 补配 `extra.upstream_request_id_header = x-request-id`（探测 `api.inai.top` 未授权响应头得到） |
| 18:3x | iNai 侧依旧失败；同期清理渠道监控历史（见 runbook 附录 A） |
| 19:2x | 系统性排查：直连复现 + 失败率采样 + A6 对照 → 定位为 iNai 上游不稳定 |
| 19:4x | 复测：直连 A6 #4/#5 各 8/8 成功；走网关 group 8/9 6/6 成功；group 11 0/6（5 次超时 + 1 次 502） |

## 三、证据

### 3.1 我们这侧配置全部正常

| 检查项 | 值 |
|---|---|
| `accounts.base_url` | `https://api.inai.top` |
| `credentials.api_protocol` / `account_mode` | deepseek / apikey |
| `credentials.model_mapping` | 含 `deepseek-v4.1-flash-1017` |
| `status` / `schedulable` | active / true |
| `extra.upstream_request_id_header` | `x-request-id` |
| billing probe | 200，`group_rate_multiplier = 0.3` |

### 3.2 直连 iNai 复现（与我们的网关无关）

```bash
curl -s -m 120 -H "Authorization: Bearer $INAI_KEY" -H 'Content-Type: application/json' \
  -d '{"model":"deepseek-v4.1-flash-1017","stream":true,"max_tokens":20,
       "messages":[{"role":"user","content":"say ok"}]}' \
  https://api.inai.top/v1/chat/completions
```

- 成功：2~8s 返回 200
- 失败：**4~45s** 后返回 502，body 两种：

```json
{"error":{"message":"Upstream access forbidden, please contact administrator","type":"upstream_error"}}
{"error":{"message":"Upstream service temporarily unavailable","type":"upstream_error"}}
```

响应头：`server: nginx`、`content-length: 103`，**同时**带 `x-request-id`（uuid）和 `x-client-request-id`。

### 3.3 判定：iNai 是 sub2api 二次分销

上述两句文案在本仓库的位置：

- `backend/internal/service/gateway_upstream_response.go` → `case 403` → `Upstream access forbidden, please contact administrator`
- 同文件 `case 500, 502, 503, 504` → `Upstream service temporarily unavailable`

`{"error":{"message","type":"upstream_error"}}` 信封也是 sub2api `writeGatewayErrorResponse` 的格式。
28~45s 的耗时符合 sub2api 重试预算（`maxRetryAttempts = 5`、`maxRetryElapsed = 10s`）耗尽后才回错的形态。

### 3.4 失败率实测（同 key、同模型）

| 批次 | 成功 | 失败 |
|---|---|---|
| 12 连发 | 7 | 5 |
| 15 连发 | 11 | 4（+2 超时） |
| 10 连发 | 6 | 4 |
| 14 次每 25s 采样 | 5 | 9 |
| 8 连发（3s 间隔） | 1 | 7 |
| 8 并发 | 8 | 0 |
| **合计** | — | **约 40%~60%** |

关键现象：**8 连发全挂之后紧接着 8 并发全通**。这是 sub2api `HandleUpstreamError` 把坏通道临时
摘除、冷却后又放回的表现，也解释了「时好时坏、无稳定时间规律」。

两个模型同样受影响（`deepseek-v4.1-flash` 一轮 5/12 失败，`deepseek-v4.1-flash-1017` 3/12），
不是模型映射问题。

### 3.5 我们网关侧表现（近 2h，account_id=7）

```
http request completed:  200 × 16   |   499 × 43   |   502 × 1
account_upstream_error:  502 × 42
```

iNai 慢 + 502 → 我们等（`gateway.response_header_timeout` 默认 600s）→ 客户端先断 → 记 499。
用户感知就是「访问不通」。

### 3.6 放大因素：group 11 只有 1 个账号

```
id=11  DS-035（官 98缓）  platform=deepseek  rate_multiplier=0.35  active
成员：7:DS-INAI-03   ← 仅此一个
```

调度器只在**组内**账号池里做 failover，组里只有一个账号时 502 直接抛给客户端。

### 3.7 对照组

| 路径 | 结果 |
|---|---|
| 直连 A6 `api.a6api.vip` #4 | 8/8 成功 |
| 直连 A6 `api.a6api.vip` #5 | 8/8 成功 |
| 走网关 group 8（#4） | 6/6 成功，5.9~8.9s |
| 走网关 group 9（#5） | 6/6 成功 |
| 走网关 group 11（#7，iNai） | **0/6**（5 次超时 + 1 次 502） |

## 四、根因

**iNai（`api.inai.top`，本身是另一套 sub2api）对 `deepseek-v4.1-flash-1017` 的上游渠道不可用。**

它收到我们的请求后自己去找上游，上游返回 403 / 5xx，iNai 重试耗尽（4~45s）后归一化成 502 返回；
其内部把坏通道临时摘除又放回，导致失败率在 0%~87% 之间抖动。

我们这侧只是被动承受：单个账号池 + 长 `response_header_timeout` → 全部变成客户端超时。

## 五、处置

### 立即可做（我们侧，不需要上游配合）

1. **给 group 11 加兜底账号**：把 A6 的 #4 / #5 勾进 `DS-035（官 98缓）` 分组。
   界面路径：`管理 → 账号 → 编辑 → 分组`（或列表勾选多行 → `批量编辑` → 分组）。
   注意 A6 账号倍率与 group 的 `0.35` 组合后的实际计费，加之前先确认。
2. **调整优先级**：`优先级`（越小越优先，`filterByMinPriority` 只保留最小那一层参与调度）。
   想 A6 当主力、iNai 当备胎 → #7 设 2，A6 保持 1；想平均分担 → 都设 1。
   界面：账号列表 `优先级` 列可直接点改，或编辑弹窗。
3. **缩短等待**：`gateway.openai_response_header_timeout` 当前为 0（走通用 600s）。
   给这类 4~45s 才回错的上游设 ≤60s，能让 failover 更早发生，减少 499。
4. **彻底止损**：iNai 修好前直接把 #7 的 `调度` 关掉。

### 需要上游配合

提工单给 iNai，材料：

- 请求 ID（我们的 `usage_logs.upstream_request_id` 已能落库）：
  `c76568b8-60c8-40f4-84ac-b72c04a12533`、`21b1e206-f318-434e-83b2-892b844e97d8`、
  `f566a032-e5c7-4b16-8381-bb2031a42fa3`
- 时间点、模型 `deepseek-v4.1-flash-1017`
- 失败形态：502 `Upstream access forbidden` / `Upstream service temporarily unavailable`，4~45s 后才返回
- 失败率 40%~60%，且时好时坏（坏通道被摘除又放回）

## 六、预防 / 后续

1. **「单账号分组」是结构性风险**：`groups` 里若某组 `account_groups` 只有 1 个成员，该账号任何抖动都是全组不可用。
   定期检查：`分组 → 账号数`，为 1 的分组补备胎。
2. **接新上游时先跑可用率抽样**，再挂进分组：直连上游 8~12 连发，成功率 <95% 的先不提优先级。
3. **接新上游时先探测请求 ID 头**：未授权打 `/v1/models`，看响应头里是 `x-request-id`
   还是 `X-Oneapi-Request-Id`（A6 是后者），再配 `extra.upstream_request_id_header`，否则工单给不出 ID。
4. **`upstream_request_id` 必须能落库**，否则下游 502 无法和上游日志对齐。见
   [2026-11-30 事故](./2026-11-30-chat-completions-502-429.md) §9.1。

## 七、未做 / 未确认

- 没确认 iNai 侧是否是余额/套餐/并发限制问题（错误码是 403/5xx，不是 402/429）。
- 没测 iNai 的 `/v1/responses`（`extra.openai_responses_supported = false`，当前不打算走）。
- 本次未执行第五节的任何变更（加账号 / 改优先级 / 改超时 / 停调度），等确认后执行。

---

## 八、2026-12-01 22:00 补充：pi 侧的真实表现与规避结论

pi 用 provider `xiaoy-ds-035`（`api_keys#15` → group 11 → 账号 #7）时，报的是另一种形态：

```
Pi is retrying: xiaoy-ds-035: Post "https://ai.xiaoyxq.top/v1/chat/completions": EOF (502: you can retry your request)
```

magpie 日志里连成一片，每次 1m18s–1m29s：

```
21:29:28 gateway: pi's call to xiaoy-ds-035/deepseek-v4.1-flash-1017 failed:
         502 after 1m28.313s: Post "https://ai.xiaoyxq.top/v1/chat/completions": EOF
21:44:54 ... 502 after 1m29.22s
22:03:25 ... 502 after 1m18.172s
```

### 8.1 三方日志

| 视角 | 记录 |
|---|---|
| magpie | `502 after 1m18.172s: Post ...: EOF` |
| nginx | `22:03:25 ... 499 0 "-" "pi/1.6.1"` ← 客户端先关，**响应头都没发出去，0 字节** |
| sub2api | `22:02:40.723 st 200 lat 33318 req b353f82e acct 7` ← 33 秒后才认为成功 |

nginx error log 干净、没有 `upstream prematurely closed connection` → **不是传输层截断**，是慢到客户端放弃。
这与 §10（本文）的结论一致：iNai 单次 20–37s，组内无兜底，网关重试攒到 78s，超过 pi 的耐心。

**判据**：`499 + 0 字节` = 响应头都没出来（纯慢）；`200 + 少量字节` = 响应头已出、中途被切（那是代理层问题，
见 [pi 长回复 EOF RCA](./2026-12-01-pi-stream-unexpected-eof.md)）。两者别混。

### 8.2 还伴随一个 400

同组在 21:33–21:42 有一批 400：

```
400 Invalid option: expected one of "off"|"low"|"medium"|"high"|"xhigh"|"max"
```

来源是 `reasoning_effort` 的取值不在 iNai 白名单里。pi 的 `models.json` 把 `off` 映射成了 `"none"`：

```
xiaoy-ds-035/deepseek-v4.1-flash-1017   thinkingLevelMap: {..., "off": "none"}
```

而 iNai 的合法值是 `off|low|medium|high|xhigh|max`（见报错原文）。应在 magpie 的 provider 源头改成
`off → "off"`；直接改 `models.json` 会被下次刷新覆盖。实测 `none` 现在也能通，说明只在下游部分渠道校验，
属隐患而非必现。

### 8.3 处置结论（已验证）

**换 provider 即恢复。** 用户实测：把 pi 的模型从 `xiaoy-ds-035/...` 换成 `xiaoy/deepseek-v4.1-flash-1017`
（group 8 / A6）后不再报错。

所以对 iNai 的最终结论是：**在它修好自己的上游之前，不要把它放在任何分组的唯一位置**，
要么加兜底账号，要么不分配流量。§五的处置建议由「待执行」改为「已用规避方案处理」。
