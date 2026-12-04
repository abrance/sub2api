# CDN 与 nginx 配置

采集时间：2026-12-04

## 一、先分清「缓存」和「转发」

这是最容易误解的一点：**CDN 不缓存，不等于 CDN 不处理。**

```
客户端 ──TLS──► CDN 边缘节点 ──TLS 回源──► nginx ──► sub2api
                 ↑                  ↑
            在这里终止连接      在这里新建连接
```

CDN 是**反向代理**，不是旁路：

- 「不缓存」只意味着 CDN 不把响应存在自己磁盘上，**每个请求照样要经它转发**。
- 协议层面的东西（HTTP 版本、`Upgrade`、`Transfer-Encoding`、超时、连接复用）
  全部由 CDN 那一跳决定，源站看不到也管不了。
- 所以「WS 不需要缓存 → CDN 不处理 → nginx 处理」这个推论是错的。WS 不需要缓存是对的，
  但 WS 恰恰是**协议升级**，必须由 CDN 在它自己那一跳放行并维持双向字节隧道。CDN 不支持，
  请求在边缘就断了，nginx 根本收不到 `101`。

实测佐证（2026-12-04，经 CDN 打 `GET /v1/responses` + `Upgrade: websocket`）：

```
HTTP/1.1 101 Switching Protocols
Upgrade: websocket
Connection: upgrade
Sec-Websocket-Accept: s3pPLMBiTxaQ9kYGzzhZRbK+xOo=
```

说明这条 CDN 当前**确实**放行 WS 升级。配额只体现在「空闲多久被拆」。

## 二、缓存规则

当前配置（腾讯云 CDN → 域名 `ai.xiaoyxq.top` → 缓存配置）：

| 优先级 | 类型 | 内容 | 缓存行为 |
|---|---|---|---|
| 1 | 全部文件 | 全部文件 | **不缓存** |
| 2 | 文件目录 | `/assets` | 缓存 30 天 |
| 3 | 全路径文件 | `/favicon.ico;/favicon.png;/favicon.svg` | 缓存 30 天 |
| 4 | 全路径文件 | `/index.html` | 遵循源站 |

`/v1/` 没有单独规则，落到优先级 1「全部文件 不缓存」。这是对的——
**API 路径永远不能缓存**，否则会把上一个用户的响应发给下一个。

### 实测验证（2026-12-04）

| 路径 | 第 1 次 | 第 2/3 次 | 结论 |
|---|---|---|---|
| `/assets/index-*.js` | `Cache Miss` | `Cache Hit` | ✅ 静态资源命中缓存 |
| `/v1/models` | `Cache Miss` | `Cache Miss` | ✅ API 不被缓存 |
| `/index.html` | `Cache Miss` | `Cache Miss` | ✅ 遵循源站 |

判断方法：看响应头 `X-Cache-Lookup`（`Cache Hit` / `Cache Miss`）、`Age`、
`X-NWS-LOG-UUID`（腾讯云指纹）。

```bash
for i in 1 2 3; do
  curl -s -o /dev/null -D /tmp/h "https://ai.xiaoyxq.top/assets/index-xxx.js"
  grep -iE 'x-cache-lookup|^age:' /tmp/h
done
```

## 三、回源参数

腾讯云 CDN 默认值（官方文档）：

| 参数 | 默认 | 说明 |
|---|---|---|
| 回源 TCP 连接超时 | **5s** | 建连超时 |
| 回源加载时间（等首字节） | **10s** | **长流必调** |

10s 这个默认值是
[pi 长回复 EOF 事故](../rca/2026-12-01-pi-stream-unexpected-eof.md) §10 的根因：
源站超过 10s 没写出响应头，CDN 直接 reset，客户端拿到 0 字节。

**现状：已调大。** 实测非流式 `/v1/responses` 经 CDN 拿到 **TTFB 17.94s** 并正常返回 5617 字节，
说明「等首字节」已 >18s。

建议值：

| 参数 | 建议 | 理由 |
|---|---|---|
| 回源 TCP 连接超时 | 5–10s | 建连不需要太长 |
| 回源加载时间（等首字节） | **≥ 60s** | reasoning 模型首字节可达 60s+（`usage_logs.first_token_ms` 最大记录 69.9s） |

> 双保险：即使 CDN 超时没调，源站侧 `GATEWAY_STREAM_EARLY_PING_SECONDS=3` 也会在 3s
> 写出 SSE 注释帧，让字节先流动起来。但**非流式请求没有这层保护**，它完全依赖 CDN 这个参数。

## 四、WebSocket：这条 CDN 实际不可用

### 4.1 实测结论

| 项 | 结果 | 来源 |
|---|---|---|
| 握手 `101 Switching Protocols` | **能透传** | 实测 2026-12-04 |
| 空闲超时 | **15.00s，硬编码不可调** | 实测 + 官方文档 |
| 控制台配置项 | **不存在** | 腾讯云 CDN 产品已把 WS 配置迁至 EdgeOne |

实测（握手后不发任何帧）：

```
[0.32s] 握手: HTTP/1.1 101 Switching Protocols
[0.32s] 握手完成，之后不发任何帧，看多久被断
[15.32s] ★ TCP 关闭      ← 15.32 - 0.32 = 空闲正好 15.00s，且无关闭帧
```

**没有服务端关闭帧、TCP 被静默切断** → 断点在 CDN，不在 nginx 或网关。

官方原文（[CDN WebSocket 配置](https://cloud.tencent.com/document/product/228/75043)）：

> CDN 原全站加速 WebSocket 配置功能已经全部迁移到腾讯云 EdgeOne 控制台。
> WebSocket 超时配置开关为 off 时，平台仍支持 WebSocket 连接，此时超时时间默认为 15 秒。
> 在加速类型为 CDN 网页小文件加速 / 大文件下载加速 / 音视频点播加速时，使用 websocket 连接容易断开或失败。

所以「不支持」的准确含义是：**透传握手，但不提供任何保障，15s 空闲硬断且无法调整**。
调超时要 ECDN 全站加速域名（上限 300s）或 EdgeOne。

### 4.2 为什么 15s 对 sub2api 是致命的

应用侧 `gateway.openai_ws.ingress_inter_turn_idle_timeout_seconds = 300`（默认），
设计上允许两轮之间空闲 5 分钟。而人在两轮对话之间停顿轻松超过 15s。

CDN 先拆 → 客户端表现为「莫名断线」，且**查不到**：nginx 只有一条 101 记录，
之后什么都没了（字节根本没到源站）。

### 4.3 三重不可用，目前全面放弃 WS

| 障碍 | 现状 |
|---|---|
| CDN | 15s 空闲硬断，不可调 |
| 账号级开关 | 所有 openai 账号 `openai_apikey_responses_websocket_v2_enabled = false`，`mode=off` |
| 上游 | `api.a6api.vip` / `api.codekey.ai` 是第三方兼容上游，大概率无 Responses WS 端点 |

`service/openai_ws_protocol_resolver.go` 里开关为 false 时返回 `account_disabled`，
调度阶段就排除，握手成功后立刻下发关闭帧：

```
no available OpenAI accounts supporting model: gpt-5.6-sol (pool=1, filtered: excluded=1)
```

### 4.4 三条路（建议 A）

| 方案 | 代价 | 评价 |
|---|---|---|
| **A. 只用 HTTP SSE** | 0 | ✅ 已实测全通（含 69.9s 慢首字节）。Codex / Pi 走 HTTP 完全可用 |
| B. WS 走独立子域绕过 CDN | 一条 DNS + nginx server 块，`proxy_read_timeout` 已够 | 仅当确认上游真有 WS 端点且确需长连接时 |
| C. 迁移 EdgeOne | 换 CDN 产品，全套配置重做 | 为一个形态不明的特性换 CDN，不值 |

**当前结论：不配 CDN 的 WS 参数（没有这个参数），也不开账号级 WS 开关。**
若将来要用 B，需确认：上游有真实 WS 端点 → 勾账号开关 →
WS 子域上的 `proxy_read_timeout` 与应用侧 idle 超时对齐。

### 4.5 代码侧参数（留着备查）

| 参数 | 默认 | 含义 |
|---|---|---|
| `openai_ws.enabled` | `true` | 全局开关 |
| `openai_ws.apikey_enabled` | `true` | 允许 APIKey 账号走 WS |
| `openai_ws.client_first_message_timeout_seconds` | `30` | 握手后等首帧 `response.create` |
| `openai_ws.ingress_inter_turn_idle_timeout_seconds` | `300` | 两轮之间允许的空闲 |
| `openai_ws.max_ingress_connections_per_api_key` | `64` | 每 key 并发 WS 连接上限 |
| `openai_ws.mode_router_v2_enabled` | `false` | 关时只看账号级开关 |
| `openai_ws.ingress_mode_default` | `ctx_pool` | 入站模式 |

## 五、nginx 站点配置

权威文件：`/etc/nginx/sites-enabled/ai.xiaoyxq.top.conf`
（`sites-available` 下还有一份，改了**不生效**，两处要手工对齐。）

### 5.1 真实客户端 IP

源站在 CDN 后面，不开 real_ip 时日志和 `usage_logs.ip_address` 记的全是 CDN 节点 IP。

不用 `set_real_ip_from 0.0.0.0/0`（源站公网可直连，客户端能伪造 XFF），
改用「CDN 固定头 + 取 XFF 最后一个 hop」：

```nginx
map "$http_x_tencent_ua|$http_x_forwarded_for" $real_client_ip {
    "~*^Qcloud\|(?:.*,\s*)?(\d{1,3}(?:\.\d{1,3}){3})$"  $1;
    default                                             $remote_addr;
}

log_format site_realip '$remote_addr - $remote_user [$time_local] "$host" "$request" '
                       '$status $body_bytes_sent "$http_referer" '
                       '"$http_user_agent" rt=$request_time real=$real_client_ip';

map $http_upgrade $connection_upgrade {
    default upgrade;
    ''      close;
}
```

判定：只有带 `X-Tencent-Ua: Qcloud`（真的从 CDN 回源）才认 XFF，且取最后一跳。
直连源站伪造 `X-Forwarded-For: 9.9.9.9` 时 `ua=-`，`real=$remote_addr`，伪造被忽略。

### 5.2 主 location（SSE 必需项；WS 头留着备用）

```nginx
client_max_body_size 64m;

location / {
    proxy_pass http://127.0.0.1:8080;
    proxy_http_version 1.1;

    # SSE/流式：不缓冲，避免响应被代理层攒批或截断
    proxy_buffering off;
    proxy_request_buffering off;
    proxy_cache off;
    chunked_transfer_encoding on;

    proxy_set_header Host $host;
    proxy_set_header X-Real-IP $real_client_ip;
    proxy_set_header X-Forwarded-For $real_client_ip;   # 只传真实 IP
    proxy_set_header X-Forwarded-Proto $scheme;

    # WebSocket 升级
    proxy_set_header Upgrade $http_upgrade;
    proxy_set_header Connection $connection_upgrade;

    proxy_read_timeout 86400;
}
```

- `proxy_buffering on`（默认）会让 SSE 攒批，表现为「上游发完了，下游只收到几百字节然后断」，
  客户端报 `unexpected EOF`。
- `proxy_http_version 1.1` 是 WS 和 keepalive 的前提。
- `Upgrade` + `Connection $connection_upgrade` 两行是 `GET /responses` WS 的关键，
  缺了会退化成普通 HTTP 请求。nginx 这侧是好的（能回 101），但上游 CDN 15s 拆连
  （见 §四），所以这两行目前**只对直连源站的客户端有用**。

另有 gzip（`gzip_min_length 256`）、HSTS、`X-Frame-Options: SAMEORIGIN` 等安全头。
注意响应头里会出现**两组** `X-Content-Type-Options` / `X-Frame-Options`（nginx 和 sub2api 各一组），
无害。

### 5.3 修改流程

```bash
sudo cp /etc/nginx/sites-enabled/ai.xiaoyxq.top.conf /root/ai.xiaoyxq.top.conf.bak.<用途>
sudo vim /etc/nginx/sites-enabled/ai.xiaoyxq.top.conf
sudo nginx -t && sudo nginx -s reload
sudo cp /etc/nginx/sites-enabled/ai.xiaoyxq.top.conf /etc/nginx/sites-available/ai.xiaoyxq.top.conf

# 永远核对「实际加载」的配置，而不是核对文件
sudo nginx -T | grep -E 'proxy_buffering|X-Real-IP|<你改的项>'
```

> 这套站点大概率由 dockpanel 面板生成，面板保存可能覆盖手工改动，改完去面板确认一遍。

### 5.4 当前缺口

| 项 | 现状 | 建议 |
|---|---|---|
| 限流 | 无 `limit_req_zone` / `limit_conn_zone` | 可按 `$real_client_ip` 加 |
| `client_max_body_size` | 64m | 长上下文/图片场景先统计 p99 再定，官方基线 256m |
| `large_client_header_buffers` | 默认 4×8k | 显式 16k |
| `proxy_read_timeout` | 86400 | 偏大；有早发帧 + 网关 keepalive，1800 够用 |
| HTTP/2 | 未开 | 需要时开，注意 WS 走 h1 |
| 到 8080 的连接复用 | 无 Upgrade 时 `Connection: close` | 每请求新建 TCP，可用 upstream keepalive 优化 |
| 配置纳管 | 不在 cops 仓库 | 属 GitOps 之外的漂移区 |
