# RCA 索引与通用排障方法

`docs/rca/` 存放 `ai.xiaoyxq.top`（cloud2 上自建 sub2api）的真实故障复盘与排障经验。
所有内容来自实机排查，不是框架文档。

> 这里只放**已发生的事故复盘**与排障手法。当前生效的配置事实（拓扑、CDN/nginx、
> 发版流程、运行时环境变量与分组账号现状）在 [`../work/`](../work/README.md)，
> 别在两处各写一份。

## 文档索引

| 文档 | 内容 |
|---|---|
| [cloud2-sub2api-runbook.md](./cloud2-sub2api-runbook.md) | 怎么感知 sub2api：管理 API / 数据库 / 容器日志 / 主动探针 / 告警；高频坑；清理渠道监控历史的 SQL |
| [2026-11-30-chat-completions-502-429.md](./2026-11-30-chat-completions-502-429.md) | 17:00 后 502/429/503 三类报错，A6 工单材料，`upstream_request_id_header` 配置 |
| [2026-12-01-ds-inai-upstream-502.md](./2026-12-01-ds-inai-upstream-502.md) | 账号 #7 iNai 持续 502，根因在上游；单账号分组的结构性风险；`499 + 0 字节` 判据 |
| [2026-12-01-pi-stream-unexpected-eof.md](./2026-12-01-pi-stream-unexpected-eof.md) | pi 长回复中途 `unexpected EOF`；根因 nginx `proxy_buffering` → 真因腾讯云 CDN 回源首字节超时 10s；早发帧修复与上线验证 |
| [2026-12-03-a6-stream-commit-failure.md](./2026-12-03-a6-stream-commit-failure.md) | A6 `smart_route_stream_commit_failure`：流式已提交后商家断流；只打 >150k 上下文；A6 记成功计费的盲区；分层判据与待验证假设；A6 工单已确认「渠道 3737 上游过载」 |
| [2026-12-03-a6pool-cloud2-takeover.md](./2026-12-03-a6pool-cloud2-takeover.md) | A6 路由池从 k3s 切到 cloud2 的顺序与验证；两个静默 bug（本地成员表为空导致池子只能加不能减、A6 日志 `id` 不是稳定主键导致增量同步只进不出）；`A6POOL_ENC_KEY` 走 `SECRET_ENV` |
| [2026-12-04-github-actions-disabled-fork.md](./2026-12-04-github-actions-disabled-fork.md) | public fork 的 Actions 被 GitHub 禁用：push 不触发、dispatch 422；排查（计费/权限/fork 状态）；手工出镜像（内嵌前端二进制 + overlay 上一版镜像 + 手动 push GHCR）仍可走 cops 部署 |
| [2026-12-02-opt-release-and-deploy.md](./2026-12-02-opt-release-and-deploy.md) | 本 fork 的 tag 约定 `opt-v<上游版本>-<序号>`；goreleaser 不接受 `/`；Release 污染 main 的 VERSION；cops GitOps 部署 sub2api；GHCR 拉不动的绕法 |

工具：[`tools/slow_sse_stub.py`](./tools/slow_sse_stub.py) —— 可控慢速上游桩（先吐一个 chunk，静默 N 秒，再正常收尾或直接断连），用来复现流式截断类问题。

## 通用排查流程

按顺序走，每一层都能排除掉一批假设：

1. **先分清「哪个健康」**：是网关本身、还是某个上游、还是某个分组。
   - 本地 `/health` 通 = 进程活着，不代表上游活着。
2. **看请求级事实，不看总量**：`usage_logs`（成功的、有计费的行）+ `ops_error_logs`（错误）。
   - `ops_error_logs` 默认 `view=errors` 会**隐藏业务限流（如分组 RPM 429）**，排查一律加 `view=all`。
3. **看容器日志拿错误正文**：状态码本身没有信息量，`upstream_error_message` / 上游 body 才有。
4. **绕过网关直连上游复现**：拿账号自己的 key，最朴素的请求体直接打上游。
   - 能复现 → 问题在上游，跟我们配置无关，别再翻我们的代码。
   - 不能复现 → 问题在我们的请求构造 / 分组 / 限流，回来查。
5. **做对照**：同模型、同时间、另一个上游账号跑同样的请求。
   - 对照组全成功 → 定位锁定。
6. **查分组账号数**：`groups` 里只有 1 个成员的组，任何账号抖动都是全组不可用（没有 failover）。
7. **查失败的时间分布**：连发几批 + 等间隔采样，看是稳定失败还是抖动。
   - 抖动 + 短暂全通，通常是上游把坏通道临时摘除又放回（sub2api `HandleUpstreamError` 行为）。
8. **能复现就拿请求 ID**：`usage_logs.upstream_request_id`。拿不到就是 `extra.upstream_request_id_header`
   没配或配错，见下面「高频坑」。

## 高频坑

1. **先确认流量到底经过哪几层**：`dig +short ai.xiaoyxq.top`。
   它解析到 `*.cdn.dnsv1.com` / `*.sched.tdnsv8.com`，**经过腾讯云 CDN**，不是直连 cloud2。
   响应头 `X-NWS-LOG-UUID` / `X-Cache-Lookup` 是 CDN 指纹。漏掉这一层会排错方向。
2. **`ops_error_logs` 默认隐藏业务限流**。只看 `view=errors` 会漏掉分组 RPM 429，误判为「没有报错」。
3. **`upstream_request_id_header` 不配 = 工单没法提**。不同上游头名不同：
   - A6 `api.a6api.vip` → `X-Oneapi-Request-Id`（new-api）
   - FAPI `api.f-api.site` → `x-request-id`
   - iNai `api.inai.top` → `x-request-id`
   - 探测方法：不带鉴权打 `/v1/models`，看响应头里有哪个。
   - 走 `PUT /api/v1/admin/accounts/:id` 时必须 **`extra` 全量合并提交**，否则其它键会被清掉。
4. **单账号分组 = 没有 failover**。`filterByMinPriority` 只在**组内**账号池里选，
   组里一个账号时 502 直接给客户端。
5. **`priority` 是「越小越优先」**，不是越大越优先。调度器先取最小优先级那一层，再按负载/随机挑。
6. **界面没有「failover」开关**。等价配置 = 把多个账号勾进同一个分组 + 调 `优先级`。
   分组里的 `组合路由（composite routes）` 的 priority 是**跨平台模型映射**，跟账号故障转移无关。
7. **`response_header_timeout` 默认 600s**。上游 4~45s 才回错时，客户端早就断了，
   日志里全是 499，看起来像「我们挂了」，其实是上游慢。给慢上游单独设小值能让 failover 更早发生。
8. **CDN 回源首字节超时 ≈ 10 秒**。源站超过 10s 没写出响应头，CDN 直接 reset，
   表现为 nginx 记 `499 0`、客户端拿裸 EOF、服务端 error log 干净。
   实测：20s 延迟的上游，源站直连正常（20.16s 出首字节），经 CDN 在 **10.17s** 被 reset。
   所以任何「等上游首 token」的 stream 接口，首 token >10s 就会被切。
9. **上游错误文案能反推对方技术栈**。`Upstream access forbidden, please contact administrator` /
   `Upstream service temporarily unavailable` / `{"error":{"message","type":"upstream_error"}}`
   都是 **sub2api 自己的话**。看到它就说明对面也是一套 sub2api（二次分销），
   502 是它自己的上游失败，不是它拒绝我们的 key（那会是 401）。
10. **`channel_monitor_histories` 的 `degraded` 算成功**。清理旧错误记录时只删 `error`/`failed`，
   删 `degraded` 反而降低成功率。详见 runbook 附录 A。
11. **渠道监控探针打的是我们自己的域名**。探针历史里会出现 `https://ai.xiaoyxq.top/v1/chat/completions`
   和 `connection reset by peer`，这是探针请求被自己的网关路由走了，不代表上游故障，别误判。
12. **流式截断先分「有没有 error 帧」**。sub2api 在上游中途断开时会补
    `event: error` + `{"code":"upstream_stream_read_error"}`；
    如果客户端拿到的是**裸 EOF 而没有 error 帧**，断点在网关之外的代理层（nginx/CDN），别去翻上游。
    详见 [pi 长回复 EOF RCA](./2026-12-01-pi-stream-unexpected-eof.md)。
13. **nginx 必须对 SSE 关 buffering**。`proxy_buffering` 默认 `on`，会把长流攒批，
    表现为「上游发完了、下游只收到几百字节就断」，客户端报 `unexpected EOF`。见 runbook 附录 C。
14. **`499 0` 与 `200 + 几百字节` 是两种病**。前者是响应头都没发出、客户端先放弃（纯慢）；
    后者是响应头已出、中途被切（代理层）。别混为一谈。
15. **A6 提交流后断流是「记成功 + 计费」的**。错误码 `smart_route_stream_commit_failure`，
    请求在 A6 侧是 `request_final_status=success`、`usage_unknown_reason=stream_committed`、
    `settle_phase=estimate`。所以 A6 的渠道成功率和我们基于 A6 日志的错误统计都看不到它，
    只能靠 sub2api `ops_error_logs` 的 502 + request_id 反查。
    详见 [A6 流提交失败 RCA](./2026-12-03-a6-stream-commit-failure.md)。
16. **网关记的 `200` + 满额 token 不代表客户端拿到了**。客户端断开后网关会继续 drain 上游以便计费，
    所以 `usage_logs` 有几千 output tokens 时，客户端可能只收到 2 个字符。
17. **本 fork 的 tag 必须用 `opt-v<上游版本>-<序号>`**（如 `opt-v0.2.26-1`），不能用 `v0.2.x`。
    goreleaser 不接受 tag 里的 `/`（`opt/v...` 会在配置加载阶段就报错），
    且 **git tag ≠ 镜像 tag**（镜像是 `0.2.26-1`）。详见 [发版与部署](./2026-12-02-opt-release-and-deploy.md)。
18. **Release 会把 VERSION 提交到 default branch**。fork 的 main 需要与上游同步，
    这条 step 必须对 `opt-v*` 跳过，否则 main 的 VERSION 被改成 fork 版本号，
    下次同步上游就冲突。
19. **cloud2 拉 GHCR 镜像极慢**（大文件卡住，`docker pull` 30min 超时，`curl` 却是通的）。
    用 `docker save \| gzip \| ssh cloud2 'sudo docker load'`，15 秒完成。
20. **早发帧会让慢上游「更久才报错」**。连接保住了，客户端会陪网关跑完重试，
    iNai 那种上游从 ~78s 变成 3~4 分钟才收到 502。慢上游应配更短的上游超时或直接停调度。
21. **cloud2 的 nginx 权威配置是 `sites-enabled/`，不是 `sites-available/`**（两份独立文件，不是软链）。
    只改 available + reload，`nginx -t` 照样通过但改动不生效。核对永远用
    `nginx -T | grep <你改的项>`。详见 runbook 附录 G。
22. **origin 在 CDN 后面，`$remote_addr` 是 CDN 节点 IP**。`X-Forwarded-For` 末位才是真实客户端，
    CDN 回源固定带 `X-Tencent-Ua: Qcloud`。源站公网 IP 可直连，所以不能无脑信任 XFF，
    要「带 Qcloud 头才认 + 取最后一跳」。腾讯云 CDN 回源超时默认 TCP 5s / 首字节 10s。

23. **`a6_pool_rule` 每轮 `noop` 不一定是健康**。`no write; pending removal confirmation` 恒久不变
    且 `a6_pool_member` 为 0 行 = 本地成员表空，非紧急移除永远确认不了，池子只能加不能减。
    详见 [A6 池切换 RCA](./2026-12-03-a6pool-cloud2-takeover.md)。
24. **上游日志的 `id` 可能只是分页序号**。A6 `/api/log/self` 的 `id` 是当前结果集内序号，
    窗口滑动就变；幂等键必须用 `request_id`，否则增量同步"成功但一行也写不进"。
25. **`push` 后没有新 workflow run，先用 `workflow_dispatch` 拿明确报错**。
    `HTTP 422: Actions has been disabled for this repository` = 仓库级禁用（public fork 常见），
    `actions/permissions` API 显示 enabled 也不可信。详见
    [Actions 被禁用 RCA](./2026-12-04-github-actions-disabled-fork.md)。
26. **`/opt/cops/secrets/*.env` 是 CI 生成物**，手工追加的变量会在下次部署被整份重写覆盖；
    新密钥必须走 GitHub secret + `app.conf` 的 `SECRET_ENV` + `compose.yaml` 的 environment。

## 复现用的基础命令

```bash
# 容器与状态
ssh cloud2 'sudo -n docker ps --format "{{.Names}}\t{{.Image}}\t{{.Status}}" | grep sub2api'

# 请求级事实（数据库最准）
ssh cloud2 "sudo -n docker exec -i sub2api-postgres psql -U sub2api -d sub2api" <<'SQL'
select id, created_at, requested_model, upstream_model, inbound_endpoint,
       upstream_endpoint, duration_ms, upstream_request_id
from usage_logs where account_id = :acct order by created_at desc limit 20;
SQL

# 容器日志里的请求级错误
ssh cloud2 "docker logs --since 2h sub2api 2>&1 | grep 'http request completed' | grep '\"account_id\": N'"

# 直连上游复现（key 从库里取，不落盘、不打印）
ssh cloud2 'K=$(sudo -n docker exec -i sub2api-postgres psql -U sub2api -d sub2api \
  -tAc "select credentials->>'"'"'api_key'"'"' from accounts where id=N");
curl -s -m 120 -H "Authorization: Bearer $K" -H "Content-Type: application/json" \
  -d "{\"model\":\"...\",\"stream\":true,\"max_tokens\":20,\"messages\":[{\"role\":\"user\",\"content\":\"say ok\"}]}" \
  https://<upstream>/v1/chat/completions'
```

> 注意：搜索仓库/日志用 `rg` 且限定路径；不要对 `/`、`/opt`、`/home` 做无边界递归全文搜索（见全局约定）。
