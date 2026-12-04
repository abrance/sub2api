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

## 四、WebSocket 参数

代码侧（`gateway.openai_ws.*`，本项目默认值）：

| 参数 | 默认 | 含义 |
|---|---|---|
| `enabled` | `true` | 全局开关 |
| `apikey_enabled` | `true` | 允许 APIKey 账号走 WS |
| `client_first_message_timeout_seconds` | `30` | 握手后等首帧 `response.create` |
| **`ingress_inter_turn_idle_timeout_seconds`** | **`300`** | ★ 两轮之间允许的空闲 |
| `max_ingress_connections_per_api_key` | `64` | 每 key 并发 WS 连接上限 |
| `mode_router_v2_enabled` | `false` | 关时只看账号级开关 |
| `ingress_mode_default` | `ctx_pool` | 入站模式 |

CDN 侧应配：

| 参数 | 建议值 | 理由 |
|---|---|---|
| WebSocket 开关 | **开启** | 关闭时平台仍支持 WS，但**空闲超时默认只有 15s** |
| WebSocket 超时 | **300s** | 与 `ingress_inter_turn_idle_timeout_seconds=300` 对齐；CDN 产品上限即 300s |
| 回源 HTTP 版本 | **HTTP/1.1** | WS 在 h2 上要 RFC 8441，CDN 基本不实现 |

注意事项（官方文档）：

1. WebSocket 属于**动态资源**，无需配任何缓存规则，同时要求源站支持 WS。
2. WS 原是 **ECDN 全站加速**的功能；「CDN 网页小文件加速 / 大文件下载 / 音视频点播」
   加速类型下 WS 连接容易断或失败。生产用整站加速更稳。
3. 若控制台只允许 65s（部分 ECDN API 的参数上限），就把应用侧
   `ingress_inter_turn_idle_timeout_seconds` 调到 **60**，让应用先主动关，
   而不是被 CDN 无预警拆掉。

### 但 WS 当前实际上不可用（与 CDN 无关）

所有 openai 账号的 WS v2 都是关闭的：

```sql
select id, extra->>'openai_apikey_responses_websocket_v2_enabled'
from accounts where platform='openai';
-- 1/2/3/10/11 全部 false，mode=off
```

`service/openai_ws_protocol_resolver.go` 里 `IsOpenAIResponsesWebSocketV2Enabled()==false`
→ 返回 `account_disabled` → 调度阶段就被排除，握手成功后立刻下发关闭帧：

```
no available OpenAI accounts supporting model: gpt-5.6-sol (pool=1, filtered: excluded=1)
```

**结论：CDN 的 WS 参数先按 300s 配好放着即可。** 在开启账号级开关前，配了也没流量。
开启前需确认上游（a6api / codekey）是否真有 Responses WebSocket 端点——它们是第三方兼容上游，
大概率没有，开了只会多一条 path 没有收益。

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

### 5.2 主 location（SSE / WS 必需项）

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
  缺了会退化成普通 HTTP 请求。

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
