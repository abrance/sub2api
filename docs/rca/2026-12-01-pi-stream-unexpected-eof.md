# RCA：pi 长回复中途 `connection lost mid-reply (unexpected EOF)`

> **2026-12-02 09:30 更正（已实验证明）**：真正的根因是**腾讯云 CDN 的回源首字节超时 ≈ 10 秒**，
> 不是 nginx buffering。二者表现相同（都是「几百字节后连接被切」），但只有前者能解释「客户端连响应头都拿不到」。
> 详见[§十、已验证的根因](#十已验证的根因腾讯云-cdn-回源首字节超时-10s)。
> 下面 §一~§九 保留当时的推理过程（含被推翻的 ping 假设），§六 的 nginx 改动本身是对的但不是本问题的解。

> 状态：根因已定位（CDN 层），修复需在 CDN 控制台或源站代码侧
> 影响面：所有经过 `https://ai.xiaoyxq.top` 的流式长回复（pi / magpie 自动重试，用户感知为「回复被截断」）
> 首次发现：2026-12-01 20:38
> 相关：[iNai 502](./2026-12-01-ds-inai-upstream-502.md)、[cloud2 runbook](./cloud2-sub2api-runbook.md)

## 一、结论速览

链路：`pi → magpie(127.0.0.1:3425) → https://ai.xiaoyxq.top (cloud2 nginx) → sub2api:8080 → 上游`

根因是**中间那层 nginx 对 SSE 开启了响应缓冲**（`proxy_buffering` 默认 `on`），
在上游慢/长流场景下把响应攒批，客户端侧表现为「收到几百字节后连接被结束」，
pi 的 HTTP 客户端就报 `unexpected EOF`。

修复：`ai.xiaoyxq.top.conf` 的 `location /` 里关掉缓冲，即

```nginx
proxy_buffering off;
proxy_request_buffering off;
proxy_cache off;
chunked_transfer_encoding on;
```

修复后同样 provider 的 `unexpected EOF` 归零（见 §3.5）。

## 二、关键证据：三方日志对不上

同一批失败请求，三个视角看到的东西完全不同，拼起来才定位到断点。

| 视角 | 看到什么 |
|---|---|
| pi | `content: [{"type":"text","text":"Now"}]` —— 只收到 2 个字符，然后 EOF；`stopReason: error` |
| nginx | `200`，但只发出了 **631~830 字节**（成功请求能到 200 KB，最大记录 208 KB） |
| sub2api | `200`，`latency_ms` 20–22s，`usage_logs` 记了 **4412 output tokens** |

矛盾点：网关算出了 4412 token，nginx 只给下游发了 631 字节。

原因在 `backend/internal/service/gateway_upstream_response.go` 的 keepalive/断开分支：

> 客户端断开时仍然继续 drain 上游以便计费

所以顺序是 **下游在 ~15s 断开 → 网关继续读完上游到 20s → 记 200 + 满额 token**。
nginx 状态留 200（响应头已发出后连接结束不会记 499），只有 499 才是「响应头还没发就断了」。

耗时分布也是线索：失败的都 >10s（15.1 / 15.2 / 15.7 / 16.0 / 18.0 / 19.3s），成功多在 <10s 或数据连续流动。

## 三、被证伪的假设：10 秒 keepalive ping

一开始怀疑网关的 `gateway.stream_keepalive_interval = 10`（`config.go:2651` 默认 10）：
上游静默 10s 就会往 OpenAI chat 流里插一条

```
event: ping
data: {"type": "ping"}
```

这不是合法的 `chat.completion.chunk`，怀疑客户端解析器把它判死。

**在 dev k3s 上验证后证伪**（见 §4）：上游静默 14s / 22s，网关**完全不插 ping**，流正常走完。

所以这条假设不成立。记录在此，避免下次再走一遍。

## 四、验证方法：dev k3s + 可控慢速上游桩

dev k3s 里有一套 sub2api（namespace `sub2api`，NodePort `10.193.0.2:30080`，镜像 tag 0.0.1），
用**可控上游桩**替代真实上游来复现，比拿真实上游碰运气可靠得多。

桩：[`tools/slow_sse_stub.py`](./tools/slow_sse_stub.py)。行为：

- 先吐 1 个 chunk（`"Now"`）
- 静默 N 秒（`stub_silent`，请求体里传，可经网关透传）
- 然后按 `stub_mode`：`ok` 正常收尾（含 usage + `[DONE]`）/ `cut` 不写终止 chunk 直接关 socket

接入 dev 网关（全部走 admin API，结束后清理）：

```bash
# 1) 桩跑在宿主上，pod 可达 10.193.0.2:18080
python3 docs/rca/tools/slow_sse_stub.py &

# 2) 建分组 / 账号 / key
POST /api/v1/admin/groups   {"name":"stub-ke","platform":"openai",...}
POST /api/v1/admin/accounts {"platform":"openai","type":"apikey",
  "credentials":{"api_key":"stub","base_url":"http://10.193.0.2:18080",
                 "model_mapping":{"deepseek-v4.1-flash-1017":"deepseek-v4.1-flash-1017"}},
  "group_ids":[<gid>]}
POST /api/v1/keys           {"name":"k","group_id":<gid>}

# 3) 打流
curl -N -H "Authorization: Bearer $KEY" -H 'Content-Type: application/json' \
  -d '{"model":"deepseek-v4.1-flash-1017","stream":true,
       "stub_silent":14,"stub_mode":"ok","messages":[{"role":"user","content":"hi"}]}' \
  http://10.193.0.2:30080/v1/chat/completions
```

三个结果：

| 场景 | 结果 |
|---|---|
| 上游静默 14s / 22s | `http=200 t=14.0s/22.0s ping=0 blocks=6` —— **无 keepalive 帧**，正常收尾 |
| 上游中途硬断（`mode=cut`） | 网关补一个结构化错误帧（见下） |
| pi 的报错 | `unexpected EOF`，**没有收到任何 error 帧** |

上游真断时网关会补的帧：

```
event: error
data: {"error":{"code":"upstream_stream_read_error","message":"Upstream response stream was interrupted","type":"upstream_error"}}
```

## 五、判据：有 error 帧 = 上游断；没有 = 代理层断

这是这次最有价值的排查规则：

- **收到 `event: error` + `upstream_stream_read_error`** → 断点在上游，查上游。
- **裸 EOF / `unexpected EOF` / 只收到半截然后断，且没有 error 帧** → 断点在网关之外的代理层
  （nginx / CDN / 云厂商中间盒），去查那一层的缓冲与超时。

本次属于后者，所以矛头指向 nginx，而不是 sub2api 也不是上游。

## 六、修复

`/etc/nginx/sites-available/ai.xiaoyxq.top.conf`，`location /` 内新增 4 行
（超时与 WebSocket 的 `Connection` 映射都没动）：

```nginx
proxy_buffering off;
proxy_request_buffering off;
proxy_cache off;
chunked_transfer_encoding on;
```

- 备份 `/root/ai.xiaoyxq.top.conf.bak1`
- `nginx -t` → `nginx -s reload`
- 回滚：还原备份后 reload

## 七、修复效果

按 provider 统计 magpie 的失败（`journalctl --user -u magpie-web`）：

| 时间窗 | 失败 |
|---|---|
| 21:24 之前（改前） | `xiaoy/...`（group 8 / A6）多次 `200 after 15~19s: connection lost mid-reply (unexpected EOF)` |
| 21:57 之后（改后） | **`xiaoy/...` 归零**，只剩 `xiaoy-ds-035/...`（group 11 / iNai，另一个问题，见[该 RCA](./2026-12-01-ds-inai-upstream-502.md)） |

长流复核：34.4s / 402 KB 收到 `[DONE]`；11.4s / 126 KB；8.4s / 77 KB。

## 八、遗留

1. **`xiaoy-ds-035` 的 `502 Post ...: EOF`** 是另一回事：iNai 单账号、20–37s 一次、
   客户端 78s 就放弃 → nginx 记 `499 0`。换 provider 即恢复（用户实测 ds015 正常）。
2. **偶发「恰好 10.2s / 0 字节 / http=000」硬切断**，约 1/10，nginx error log 干净，未定位。
3. **`reasoning_effort` 映射隐患**：pi 的 `models.json` 里 `xiaoy/deepseek-v4.1-flash-1017`
   和 `xiaoy-ds-035/...` 把 `off` 映射成 `"none"`，而 iNai 合法值是
   `off|low|medium|high|xhigh|max`，会返回
   `400 Invalid option: expected one of "off"|"low"|"medium"|"high"|"xhigh"|"max"`。
   应在 magpie 的 provider 源头改成 `off → "off"`（直接改 `models.json` 会被下次刷新覆盖）。

## 九、与参考配置的差（未改）

对照另一套 SSE 友好的 nginx 配置，我们还有两处不同：

1. **上游长连接**：我们用 `Connection $connection_upgrade`，无 Upgrade 时是 `close`，
   即每个 API 请求都新建上游 TCP。参考配置用 `Connection ""` + `upstream keepalive 32`。
   要改需给 `/v1/` 单开 location，但 sub2api 的 WebSocket 也在 `/v1` 下，先确认 WS 路径。
2. **日志格式**：参考配置带 `rt / urt / uaddr / cf`。这次排障最费劲的就是对齐 nginx 与网关时间戳，
   加上会省很多事，且可用独立 `log_format` + 单独 access_log，不影响现有日志。

---

## 十、已验证的根因：腾讯云 CDN 回源首字节超时 10s

### 10.1 先纠正一个前置事实：域名走的不是直连

```
$ dig +short ai.xiaoyxq.top
ai.xiaoyxq.top.cdn.dnsv1.com.
hv74o32p.slt.sched.tdnsv8.com.
125.77.146.191 / 125.77.146.74 / 223.215.189.85
```

响应头带腾讯云 CDN 指纹：

```
X-Cache-Lookup: Cache Miss
X-NWS-LOG-UUID: 12814145139719601191
Age: 0
```

真实链路是：

```
magpie → 腾讯云 CDN（回源 IP 183.56.148.x）→ cloud2 nginx (10.0.0.7:443) → sub2api:8080 → 上游
```

之前所有排查（包括我加的 `proxy_buffering off`）都只覆盖了 `nginx → sub2api` 这一段，**把 CDN 漏掉了**。

### 10.2 判定实验（决定性）

在 prod 临时挂一个「延迟 N 秒才回响应头」的上游桩（`tools/slow_sse_stub.py` 的 `stub_delay`），
新建临时 group/account/key 指向它，然后同一个请求分别打 CDN 和源站公网 IP（124.223.48.195）：

| 路径 | 结果 |
|---|---|
| **源站直连**（20s 延迟） | `first=20.16s total=32.17s bytes=1725` ✅ 正常 |
| **经 CDN**（同一请求） | `ERR after 10.17s ConnectionResetError: [Errno 104] Connection reset by peer`，**0 字节** ❌ |

同一时刻 nginx access log：

```
183.56.148.119 - - [02/Dec/2026:09:24:32 +0800] "POST /v1/chat/completions HTTP/1.1" 499 0 "-" "-"
```

`499 0` = nginx 的客户端（CDN）在响应头发出前就断了。

**结论：CDN 的回源首字节超时约 10 秒。** 源站超过 10s 没写出响应头，CDN 直接 reset。

### 10.3 这个根因能解释全部现象

| 现象 | 解释 |
|---|---|
| `499 0` 约每 10–12s 一条 | 每次尝试都被 CDN 在 10s 处切断 |
| `Post ...: EOF` 在 78–90s | magpie 重试 6–8 次，每次 10s，预算耗尽后报 EOF |
| `unexpected EOF` 只收到 2 个字符 | 上游首 token 慢 → 源站 10s 未出字节 → CDN 切断 |
| nginx 只发出 631~830 字节 | 响应头已发出后中途静默 >10s，CDN 切断剩余部分 |
| 网关记 200 + 4412 token | 网关在 CDN 断开后继续 drain 上游计费 |
| 服务端 error log 干净 | 断点在 CDN，源站没看到错误 |
| 「恰好 10.2s / 0 字节」硬切断 | 就是这条超时，只是当时不知道是 CDN |

### 10.4 修复选项

1. **CDN 控制台（首选）**：腾讯云 CDN → 域名 `ai.xiaoyxq.top` → 回源配置 →
   「回源超时时间」从默认 10s 调到 60s 或更长；同时确认没有开「回源分片」之类的优化。
2. **把 `/v1/` 摘出 CDN**：用单独子域名（如 `api.xiaoyxq.top`）直连源站，静态资源继续走 CDN。
   长连接/SSE 本来就不适合 CDN。
3. **源站侧根治**：stream 请求**先回响应头再等上游**，让 TTFB 与上游首 token 解耦。
   这是代码改动，能彻底免疫任何「首字节超时」。
4. **降低触发概率**：上游首 token 慢是导火索（A6 在 08:06–08:12 是 10–25s）。同组加兜底账号 + \
   缩短 `gateway.openai_response_header_timeout`，能减少「慢到 10s 以上」的比例。

### 10.5 教训

排查「客户端拿到半截/裸 EOF」时，**第一步应该是 `dig` 看域名到底解析到哪**，
而不是默认「域名 → 我们自己的 nginx」。这次因为漏了 CDN，多花了一整轮排障。

---

## 十一、源站治理：stream 早发帧（已实现并回归）

CDN 的超时已经调大，但那只是外部依赖。源站自己也要保证**首字节不依赖上游首 token**。

### 11.1 做法

新增配置 `gateway.stream_early_ping_seconds`（环境变量 `GATEWAY_STREAM_EARLY_PING_SECONDS`）：

- `0`（默认）= 保持原行为，一行代码都不影响
- `N > 0` = 等上游响应头超过 N 秒时，先给客户端写 SSE 响应头 + 一行 SSE 注释 `: keepalive`

判定用的是 **`c.Writer.Size() > 0`（有没有响应体字节）**，不是「有没有写过响应头」——
很多转发路径一进来就把 200 + `text/event-stream` 写好了，但 body 要等上游首 token，
CDN 判的是首字节（body），所以「头已发、body 为空」也必须补帧。这条是踩过的坑。

写入点（覆盖 chat completions 的三条主要转发路径）：

| 文件 | 函数 |
|---|---|
| `service/gateway_forward.go` | `GatewayService.Forward` |
| `service/openai_gateway_cc_pipeline.go` | `sendCCUpstreamRequest` |
| `service/openai_gateway_chat_completions.go` | `forwardAsChatCompletions` |
| `service/openai_gateway_forward.go` | `OpenAIGatewayService.Forward` |
| `service/openai_gateway_passthrough.go` | OpenAI passthrough |

公共实现在 `gateway_forward.go` 的 `doUpstreamWithEarlyPing`：把 `Do()` 放进 goroutine，
主 goroutine 用 `select` + `time.After` 等，到点就写帧——**写操作始终在请求自己的 goroutine 里**，
避免和后续流式写入并发。

### 11.2 代价（已知）

一旦提前写了帧，就不能再靠「换账号」改写 HTTP 状态码。但**不同失败路径的表现并不一样**，
早发帧之后的各种上游结果实测如下（2026-12-04，`StreamEarlyPingSeconds=1` + 上游延迟 1.2s）：

| 上游结果 | 客户端实际收到 | 是否合法 |
|---|---|---|
| 429 / 5xx（可换号） | `: keepalive` 后接新账号的正常事件流 | ✅ |
| 传输层重置 / 超时（可换号） | 同上 | ✅ |
| 换号耗尽 | `: keepalive` 后接 `event: error` | ✅ |
| 非换号 4xx（400/403/cyber_policy） | `: keepalive` 后接裸 JSON `{"error":{...}}` | ❌ 见下 |

**已知缺陷（未修，暂记录）：** 最后一行不合法。这类错误走
`service/openai_gateway_upstream_errors.go` 的 `handleErrorResponse`，那里用 `c.JSON` /
`c.Data` 写响应；此时 200 头已发出，`WriteHeader` 变成空操作，JSON body 被直接追加
到 SSE 流尾部。

实际影响**不是数据损坏**：SSE 规范下不带 `event:`/`data:` 前缀的行会被客户端丢弃，所以
客户端看到的是「200 + 注释帧 → 流结束」，严格 SDK（Codex CLI / Pi）报
`stream closed before response.completed`。真正的损失是**上游的真实错误（400 + 具体 message）
被吞掉**，排查时只剩一个「空流」。计费与账号状态不受影响。

触发需三个条件同时成立：stream 请求 + 上游响应头耗时超过阈值 + 上游返回非换号 4xx。
4xx 通常立刻返回，慢响应基本都是可换号的 429/503，所以命中率低。

修复方向：`doUpstreamWithEarlyPing` 写完帧后打一个 context 标记，
`handleErrorResponse` 据此把 `c.JSON` 改写成 SSE `event: error` 帧（约 10 行 + 一个
「慢 + 400」回归用例）。

所以默认 `0` 关闭，按需开启。

### 11.3 本机 k3s 回归结果

用 `tools/slow_sse_stub.py`（`STUB_DELAY=20`，即上游 20 秒才回响应头），原始 socket 测首字节：

| `GATEWAY_STREAM_EARLY_PING_SECONDS` | 线上首字节 | 结果 |
|---|---|---|
| `3`（开启） | **3.02s** | 完整收完 `[DONE]`，客户端首帧是 `: keepalive` |
| `0`（关闭，原行为） | **20.02s** | 10s 的 CDN 回源超时会直接 reset |

日志：`[stream] early ping sent after 3s while waiting for upstream headers (account=2)`

### 11.4 与上游 #8933「重置重试」的共存（2026-12-04 修复）

上游新增了「连接在首字节前被 reset → 同账号重放一次」的逻辑（#8933，
`openai_upstream_connection_reset.go`）。它用 `OpenAICompactKeepaliveAdjustedWrittenSize(c)`
与「本次尝试开始前的快照」比对，相等才允许重放；该函数会把心跳字节从 `c.Writer.Size()`
里减掉，只剩心跳时归一化成 `-1`（gin 的 `noWritten` 哨兵）。

早发帧写出的 `": keepalive\n\n"`（12 字节）必须计入
`recordOpenAIStreamKeepaliveBytes(c, n)`，否则：

```
快照（早发帧前） = -1
此刻（早发帧后） = 12     ← 12 - 0，未减任何心跳
-1 == 12 ?      → false   ← 重放被永久禁用
```

登记后两边的值都归一化为 `-1`，重放窗口恢复。回归用例：
`TestOpenAIForwardRetriesConnectionResetAfterEarlyPingKeepalive`
（去掉那一行调用则用例失败）。

### 11.5 怎么复现这套回归

```bash
# 1) 起桩（20s 才回头）
STUB_DELAY=20 python3 docs/rca/tools/slow_sse_stub.py &

# 2) dev k3s 里建 group/account/key，account.base_url 指向 http://10.193.0.2:18080
# 3) 打开开关
kubectl -n sub2api set env deploy/sub2api GATEWAY_STREAM_EARLY_PING_SECONDS=3
# 4) 原始 socket 测首字节（脚本见 §11.3 的一次性命令）
```

---

## 十二、上线验证（2026-12-02 14:06 部署 opt-v0.2.26-1）

`GATEWAY_STREAM_EARLY_PING_SECONDS=3` 随 `ghcr.io/abrance/sub2api:0.2.26-1` 上线 cloud2。

### 12.1 部署后 55 分钟实测

| 指标 | 部署前（13:06–14:06） | 部署后（14:06–15:00） |
|---|---|---|
| nginx **499**（响应头未发出就被掐） | 0 | **0** |
| nginx 200 | 225 | 352 |
| nginx 502 | 12 | 25 |
| magpie `unexpected EOF` | — | **0 次** |
| 网关 `stream read error` / `upstream stream disconnected` | — | **0 次** |
| `[stream] early ping sent` | — | **50 次** |

- 裸 EOF 完全消失。magpie 的报错形态从 `Post "...": EOF` 变成
  `{"message":"Upstream service temporarily unavailable","type":"upstream_error"}`，
  说明客户端能撑到网关把真实错误吐出来，而不是半路被 CDN 掐断。
- 早发帧 50 次触发，无一次引发协议错误（`: keepalive` 是 SSE 注释行，客户端必须忽略）。
- failover 正常：group 9 出现 5 条 `Recovered upstream error 502`，换号后对外 200。

**注意：499 其实在「CDN 回源超时调大」时就已经归零**（13:06–14:06 也是 0），
早发帧是第二层保险，让源站不再依赖 CDN 配置。

### 12.2 副作用：慢上游会「更久才报错」

早发帧保住了连接，客户端不再在 ~78s 被掐断，而是陪网关把重试跑完：

```
502 after 3m18s / 3m53s / 4m00s    ← iNai（group 11 / 账号 #7）
```

错误信息更真实了（能看到上游原因），但等待从 ~78s 变成 3~4 分钟。
对这类慢上游应二选一：

- 关掉账号调度（`管理 → 账号 → #N → 调度`）；
- 或加兜底账号 + 把 `gateway.openai_response_header_timeout` 设到 30s 左右，
  让它 30s 就判死换号，而不是拖满重试预算。

### 12.3 上线后怎么确认它在工作

```bash
ssh cloud2 "sudo docker logs --since 30m sub2api 2>&1 | grep -c 'early ping sent'"
ssh cloud2 "sudo docker logs --since 30m sub2api 2>&1 | grep -icE 'unexpected EOF|stream read error'"
# 期望：前者 > 0，后者 = 0
```

再配合 nginx 状态码分布确认 499 归零：

```bash
ssh cloud2 'sudo awk "\$4 ~ /02\/Dec\/2026:14:/ {print \$9}" \
  /var/log/nginx/ai.xiaoyxq.top.access.log | sort | uniq -c | sort -rn'
```
