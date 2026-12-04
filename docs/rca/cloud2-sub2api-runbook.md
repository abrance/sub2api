# cloud2 sub2api 排障与感知 Runbook

适用：`ai.xiaoyxq.top`（cloud2 上 `weishaw/sub2api`，Postgres 容器 `sub2api-postgres`）
凭据：admin key 在 `~/.llm.env` 的 `AI_XIAOYXQ_ADMIN_KEY`

```bash
set -a; . ~/.llm.env; set +a
```

## 一、先分清"哪个健康"

`sub2api` 至少有 4 个健康层，任一层的绿色都不代表其他层：

| 层 | 手段 | 能发现什么 | 发现不了什么 |
|----|------|-----------|-------------|
| 进程 | `docker ps` 的 `(healthy)` | 容器挂了/卡死 | 上游全挂 |
| HTTP | `GET /health` → `{"status":"ok"}` | 进程能响应 | 选号失败、上游 429、流截断 |
| 业务 | 真实 `/v1/chat/completions` 1 次 | 账号池、上游、计费链路全通 | 长流问题 |
| 质量 | `ops_error_logs` / `usage_logs` / 告警事件 | 错误分类、上游归属、趋势 | 未被请求覆盖的分组 |

`/metrics` 返回的是前端 SPA（200 + HTML），**不是** Prometheus 指标，别拿它做监控。

## 二、感知 sub2api 的 5 条路

### 1. 管理 API（最快）

```bash
# 仪表盘快照（用户/请求/成本）
curl -s -H "x-api-key: $AI_XIAOYXQ_ADMIN_KEY" \
  'https://ai.xiaoyxq.top/api/v1/admin/dashboard/snapshot-v2'

# 错误列表：默认 view=errors 会藏掉业务限流，排查一律 view=all
curl -s -G -H "x-api-key: $AI_XIAOYXQ_ADMIN_KEY" \
  'https://ai.xiaoyxq.top/api/v1/admin/ops/errors' \
  --data-urlencode 'start_time=2026-11-30T17:00:00+08:00' \
  --data-urlencode 'view=all' --data-urlencode 'page_size=100'

# 告警事件、规则
curl -s -H "x-api-key: $AI_XIAOYXQ_ADMIN_KEY" \
  'https://ai.xiaoyxq.top/api/v1/admin/ops/alert-events?page_size=20'
curl -s -H "x-api-key: $AI_XIAOYXQ_ADMIN_KEY" \
  'https://ai.xiaoyxq.top/api/v1/admin/ops/alert-rules'
```

### 2. 数据库（最准）

```bash
ssh cloud2 "sudo -n docker exec -i sub2api-postgres psql -U sub2api -d sub2api" <<'SQL'
-- 近 1 小时错误分布
select status_code, error_type, error_phase, count(*)
from ops_error_logs where created_at > now() - interval '1 hour'
group by 1,2,3 order by 4 desc;

-- 近 5 分钟成功率（按账号）
select account_id,
       count(*) filter (where status_code < 400) * 100.0 / count(*) as ok_pct,
       count(*) as n
from usage_logs where created_at > now() - interval '5 minutes'
group by 1 order by ok_pct;

-- 上游错误归属：连接层 vs 业务层
select date_trunc('hour', created_at) h, account_id,
       left(upstream_error_message, 80) msg, count(*)
from ops_error_logs
where created_at > now() - interval '6 hours' and upstream_error_message <> ''
group by 1,2,3 order by 1 desc, 4 desc;
SQL
```

关键表：
- `ops_error_logs`：错误归类（`error_phase` / `error_source` / `error_owner` / `upstream_*` / `upstream_errors`）
- `usage_logs`：成功请求与用量（判定成功率分母）
- `ops_alert_events` / `ops_alert_rules`：内置告警
- `account_groups`、`groups.rpm_limit`、`accounts.concurrency`：容量与限流配置
- `channel_monitor_*`：渠道监控（当前 4 个 monitor）

### 3. 容器日志（看请求级细节）

```bash
ssh cloud2 'docker logs --since 2026-11-30T17:00:00+08:00 sub2api 2>&1 \
  | grep "http request completed" \
  | grep -oE "\"status_code\": [0-9]+|\"path\": \"[^\"]+\"" \
  | paste - - | sort | uniq -c | sort -rn'
```

**必须带 `+08:00`**。不带时区的 `--since 2026-11-30T17:00:00` 曾把窗口读成 09:00，统计全错。

### 4. 主动探针（补上 /health 的空洞）

定时用专用 key 打一次最小请求，校验 200 + 非空 content：

```bash
curl -s -m 30 -o /tmp/canary.json -w '%{http_code}' \
  -H "Authorization: Bearer $CANARY_KEY" -H 'Content-Type: application/json' \
  -d '{"model":"deepseek-v4.1-flash","messages":[{"role":"user","content":"ping"}],"max_tokens":4}' \
  https://ai.xiaoyxq.top/v1/chat/completions
```

至少覆盖每个在售分组一个 key；只探一个分组会漏掉别的分组整组 503。

### 5. 内置告警（当前有洞）

8 条规则全启用（错误率、成功率、P95/P99、CPU、内存、队列积压），60s 评估，
但 `settings.ops_email_notification_config` 的 `alert.recipients` 是 **空数组**，
所以 `ops_alert_events.email_sent` 全是 `false` —— 事件在产生，没人收到。

修法：管理后台填告警收件人（或直接改该 setting），`min_severity` 建议 `P1`。

## 三、高频坑（都是实际踩过的）

1. **`excluded=1` 不等于被限流**。可能只是选号循环里账号被临时排除（如 WS 传输不兼容），
   外层 `excluded_account_count=0` 与错误文本矛盾就是信号。
2. **`view=errors` 默认隐藏 `is_business_limited=true`** 的错误（分组 RPM 429 等），
   用 `view=all`。
3. **单账号分组没有 failover**：`account_groups` 只有一个成员时，上游一次 RST/429 就直接 502/503。
4. **WS ingress 只支持 `platform=openai`**：deepseek 分组走 `/v1/responses` WebSocket 必然
   "no available account"，客户端必须用 `/v1/chat/completions` 或非 WS 的 `/v1/responses`。
5. **`group.rpm_limit` 按 (user, group) 计数**；`users.rpm_limit=0` 是"不限"，不是"禁用"。
6. **502 至少有三种**：池空（routing）、上游连接断（upstream_http）、流截断
   （`client_output_started=true`，无法换号）。看 `error_phase`/`error_source`/`upstream_errors` 再下结论。
7. **上游错误要分供应商**：`api.a6api.vip` 的 RST/TLS/http2 丢连接是连接层；
   `api.f-api.site` 的 `SUBSCRIPTION_CONCURRENCY_LIMIT_EXCEEDED`、长流无终止帧是业务层。
8. **`/health` 绿 ≠ 业务可用**：它不查数据库、不选号、不打上游。

## 四、当前已知缺口

- 告警收件人为空 → 只有事件，没有通知。
- 没有 `/metrics`，外部监控只能靠探针或 DB 查询。
- 单账号分组（DS-015、DS-03、DS-01-test-f）都是单点。
- `/v1/responses` WS 的失败只出现在容器日志，不进 `ops_error_logs`（101 状态码不算错误），
  只能靠日志或探针发现。

---

## 附录 A：清理渠道监控历史错误

场景：多次上游变更后成功率已变好，旧的 `error`/`failed` 记录仍压在可用率窗口里拉低数字。

```sql
-- 1) 备份（务必先做，channel_monitor_histories 无 deleted_at，DELETE 是物理删除）
create table channel_monitor_histories_errbak_<YYYYMMDD> as
  select * from channel_monitor_histories
   where status in ('error','failed') and checked_at < timestamptz '<cutoff>';

-- 2) 清理
delete from channel_monitor_histories
 where status in ('error','failed') and checked_at < timestamptz '<cutoff>';

-- 3) 回滚
insert into channel_monitor_histories
select * from channel_monitor_histories_errbak_<YYYYMMDD> on conflict do nothing;
```

**只删 `error` / `failed`，不要删 `degraded`。** `ComputeAvailability` 的判定是
`status IN ('operational','degraded')`，`degraded` 算成功，删掉反而降低成功率。

2026-12-01 实测：删 697 行（`< 12-01 00:00+08`）后 7 天可用率
#1 85.3%→98.4%、#2 84.1%→99.1%、#6 86.5%→95.6%。

日常 30 天后 `cleanupOldHistory`（`monitorHistoryRetentionDays = 30`）会自动清，手动清理只是提前。

---

## 附录 B：注册邮箱域名白名单（挡一次性邮箱）

设置项：`registration_email_suffix_whitelist`（JSON 数组，库里 key 同名）。
界面：`管理 → 设置 → 注册 → 邮箱域名白名单`（tag 输入框，逗号/空格分隔）。
API：`PUT /api/v1/admin/settings`，**只发这一个字段即可**——未出现的字段走
`OmittedSettingKeys` 逻辑保持原值，不会把其它 306 个设置清空（已实测：改前改后都是 307 个 key，diff 只有 1 个）。

写法：

| 写法 | 含义 |
|---|---|
| `@163.com` | 精确匹配该域名 |
| `*.edu.cn` | 匹配 `edu.cn` 及其所有子域（`tsinghua.edu.cn` 等） |
| 空数组 | 不限制（默认） |

`*.edu` 这类单标签后缀**不合法**（域名校验要求至少一个点），要写成 `*.edu.cn` / `*.ac.uk`。

行为：

- 白名单非空 = **严格模式**，非白名单域名直接拒绝，错误码 `EMAIL_SUFFIX_NOT_ALLOWED`，
  message 里会回显完整白名单。
- `registration_email_domain_quota_enabled = true` 时改为**限量模式**：非白名单域名每个域名只允许注册 1 个账号。
- **只拦新建账号和绑定邮箱**，不影响已注册用户登录（`validateRegistrationEmailPolicy` 只在创建/绑定时调用）。

2026-12-01 配置：85 条，覆盖国内主流（163/126/yeah/qq/foxmail/sina/sohu/aliyun/139/189/wo）、
国际主流（gmail/outlook/hotmail/icloud/yahoo/proton/gmx/yandex）、常见企业域名、
`*.edu.cn` `*.ac.uk` `*.edu.hk` 等 12 个教育域通配、以及自有域 `@xiaoyxq.top`。

验证过的行为：

```bash
curl -X POST -H 'Content-Type: application/json' \
  -d '{"email":"xq9z3k@guerrillamailblock.com","type":"register"}' \
  https://ai.xiaoyxq.top/api/v1/auth/send-verify-code
# → 400 EMAIL_SUFFIX_NOT_ALLOWED

curl -X POST -H 'Content-Type: application/json' \
  -d '{"email":"zzx9p2@tsinghua.edu.cn","type":"register"}' \
  https://ai.xiaoyxq.top/api/v1/auth/send-verify-code
# → 200（*.edu.cn 通配生效）
```

回滚：`PUT /api/v1/admin/settings` 带 `{"registration_email_suffix_whitelist": []}`，即恢复不限制。

**注意**：白名单不追溯，之前那批一次性邮箱账号（#3–#10）仍在库里，能正常登录，要清得另外禁用。

---

## 附录 C：nginx 必须对 SSE 关闭缓冲

`ai.xiaoyxq.top.conf` 的 `location /` 里必须有这几行，否则长流会被代理层攒批/提前结束：

```nginx
proxy_buffering off;
proxy_request_buffering off;
proxy_cache off;
chunked_transfer_encoding on;
```

- 默认 `proxy_buffering on` 会让 SSE 攒批转发，表现为「上游发完了，下游只收到几百字节然后断」，
  客户端报 `unexpected EOF`。
- 备份：`/root/ai.xiaoyxq.top.conf.bak1`；改完 `nginx -t && nginx -s reload`。
- 事故复盘见 [pi 长回复 EOF RCA](./2026-12-01-pi-stream-unexpected-eof.md)。

## 附录 D：用慢速上游桩复现流式问题

真实上游「偶发慢/偶发断」不可控，复现流式缺陷用桩更靠谱。
桩：[`tools/slow_sse_stub.py`](./tools/slow_sse_stub.py)，先吐 1 个 chunk → 静默 N 秒 → 正常收尾或直接断连。

```bash
python3 docs/rca/tools/slow_sse_stub.py &     # 监听 :18080
```

- 静默秒数 / 行为用请求体透传：`{"stub_silent":14,"stub_mode":"ok"}`，`mode=cut` 则不写终止 chunk 直接断。
- 挂到 dev k3s 的 sub2api（`10.193.0.2:30080`）当上游账号：`base_url` 指向 `http://10.193.0.2:18080`。
- 详见 [pi 长回复 EOF RCA](./2026-12-01-pi-stream-unexpected-eof.md) §4。

**核心判据：**

| 客户端收到 | 断点 |
|---|---|
| `event: error` + `{"code":"upstream_stream_read_error"}` | 上游（sub2api 会补这个帧） |
| 裸 EOF / `unexpected EOF`，**没有** error 帧 | 网关之外的代理层（nginx / CDN / 中间盒） |

**状态码 + 字节数也能区分：**

| nginx 记录 | 含义 |
|---|---|
| `499 0` | 响应头都没发出，客户端先放弃 → 纯慢（上游/网关）。查上游耗时。 |
| `200` + 几百字节 | 响应头已出、中途被切 → 代理层问题（缓冲/超时）。 |
| `200` + 正常大字节 | 正常。 |

### 排查案例：监控一直报 404 `model_not_found`

DS-03（monitor 2）从 15:11 起每 5 分钟一条：

```
upstream HTTP 404: Model "deepseek-v4.1-flash-1017" is not supported by any configured account in this group
```

根因是**组内账号和监控模型脱节**：

- 组 `DS-03` 唯一支持 `-1017` 的账号被设为 `schedulable=false`（15:07）
- 剩下那个账号的上游（codekey）`/v1/models` 只有 `deepseek-v4-flash / deepseek-v4-pro / deepseek-v4.1-flash`
- 监控 `primary_model` 仍是 `-1017` → 必然 404

**监控没有误报，它准确反映了「这个组现在服务不了这个模型」。**

修法：把监控的 `primary_model` 改成组里真实支持的模型（本次改成 `deepseek-v4.1-flash`），
或把支持该模型的账号重新调度。

**教训**：换账号 model_mapping、关账号调度之后，要顺手核对依赖该模型的监控探针模型，
否则会长期假红（这次红了 9 小时、110 条记录）。

### 执行记录

| 时间 | 截止点 | 删除 | 备份表 |
|---|---|---|---|
| 2026-12-01 19:3x | `< 12-01 00:00+08` | 697 行 | `channel_monitor_histories_errbak_20261201` |
| 2026-12-01 22:2x | `< 12-01 21:57+08`（nginx buffering 修复时刻） | 154 行 | `channel_monitor_histories_errbak_20261201_2157` |
| 2026-12-03 00:2x | monitor 2，`< 12-03 00:11+08`（监控改模型时刻） | 110 行 | `channel_monitor_histories_errbak_20261203_0011` |
| 2026-12-03 23:3x | monitor 3 (GPT-015) 全部 `error`（其中 57 条 `API_KEY_QUOTA_EXHAUSTED` 是我方额度用尽，56 条 timeout/502） | 113 行 | `channel_monitor_histories_errbak_20261203_gpt015` |

第二次只清到修复时刻为止，**保留修复后仍在报错的记录**（当时剩 2 条），
否则会把仍存在问题的渠道刷成满血。

清理后 7 天可用率：#1 100%、#2 100%、#3 99.7%、#6 100%、#7 96.2%。
剩余 2 条 error 都是探针打自己域名时的 `read tcp … connection reset`（见「高频坑」第 9 条），不代表上游故障。

---

## 附录 E：先搞清楚流量经过哪几层（CDN！）

`ai.xiaoyxq.top` **不是直连 cloud2**：

```
$ dig +short ai.xiaoyxq.top
ai.xiaoyxq.top.cdn.dnsv1.com.
hv74o32p.slt.sched.tdnsv8.com.
125.77.146.191 / 125.77.146.74 / 223.215.189.85
```

真实链路：`客户端 → 腾讯云 CDN → cloud2 nginx (10.0.0.7:443) → sub2api:8080 → 上游`

CDN 指纹（响应头）：`X-NWS-LOG-UUID`、`X-Cache-Lookup`、`Age`。

**CDN 回源首字节超时约 10 秒。** 源站超过 10s 没写出响应头，CDN 直接 reset：

| 路径 | 20s 延迟的上游 |
|---|---|
| 源站直连（124.223.48.195） | 20.16s 出首字节，正常完成 |
| 经 CDN | **10.17s 被 reset，0 字节** |

排查「客户端拿到半截/裸 EOF」时，先 `dig` 确认解析目标，再决定怀疑谁。
绕 CDN 对比验证：

```bash
# 源站公网 IP：124.223.48.195

curl --resolve ai.xiaoyxq.top:443:124.223.48.195 -N \
  -H "Authorization: Bearer $KEY" -H "Content-Type: application/json" \
  -d "{\"model\":\"deepseek-v4.1-flash-1017\",\"stream\":true,\"messages\":[{\"role\":\"user\",\"content\":\"hi\"}]}" \
  https://ai.xiaoyxq.top/v1/chat/completions
```

改 CDN 侧：腾讯云 CDN → 域名 → 回源配置 → 「回源超时时间」默认 10s，长流场景需调到 60s+；
或把 `/v1/` 拆到不经 CDN 的子域名。

---

## 附录 F：部署走 cops GitOps，不要上机手搓

cloud2 上 sub2api 的部署由 **cops** 仓库（`/opt/mystorage/github/cops`）管控：

```
apps/sub2api/.env          # SUB2API_IMAGE / SUB2API_IMAGE_TAG / 其他期望状态
apps/sub2api/compose.yaml  # 容器定义与环境变量
apps/sub2api/app.conf      # 健康检查、必需密钥（SECRET_ENV / REQUIRED_ENV）
```

上线 = 改 `.env` 里的 tag → push `main` → `Deploy` workflow 同步到 cloud2。
**不要**在主机上 `docker compose up` 手改，下次部署或每天 03:17 UTC 全量纠偏会覆盖。

完整步骤、版本 tag 约定、GHCR 拉不动的绕法见
[2026-12-02 opt 发版与部署](./2026-12-02-opt-release-and-deploy.md)。

关键前提：

- `hosts.yaml` 的 `registries` 按主机白名单（default = `ghcr.chenby.cn ghcr.io docker.io`）
- compose 是 `pull_policy: missing`，部署前先把镜像弄到 cloud2 上更稳

---

## 附录 G：nginx 站点配置（权威文件、真实客户端 IP）

### G.1 权威文件是 sites-enabled，不是 sites-available

cloud2 上：

```
/etc/nginx/sites-enabled/ai.xiaoyxq.top.conf      ← nginx 实际加载（普通文件，不是软链）
/etc/nginx/sites-available/ai.xiaoyxq.top.conf    ← 另一份副本，改了不生效
```

**踩过的坑**：只改 `sites-available` 并 `nginx -s reload`，`nginx -t` 也会通过，但改动完全没生效。
核对方式永远是看实际加载的配置，而不是看文件：

```bash
sudo nginx -T | grep -E 'proxy_buffering|X-Real-IP|<你改的项>'
```

改完记得把两份对齐（`cp sites-enabled/... sites-available/...`），否则下次谁改了 available
还以为生效了。备份放 `/root/ai.xiaoyxq.top.conf.<用途>.bak`。

> 这套站点大概率由 dockpanel 面板生成，面板保存可能覆盖手工改动，改完要在面板里确认。

### G.2 真实客户端 IP：origin 在 CDN 后面

事实（实测）：

```
$remote_addr          = 219.144.88.197      # 腾讯云 CDN 回源节点
$http_x_forwarded_for = 14.154.36.164       # 真实客户端
$http_x_tencent_ua    = Qcloud              # CDN 回源固定头
```

不开 real_ip 时，nginx 日志、sub2api 的 `usage_logs.ip_address` / `audit_logs.client_ip`
记的全是 CDN 节点 IP，按 IP 的风控、审计、API Key IP 白名单全部失真。

**不能直接用 `set_real_ip_from 0.0.0.0/0`**：源站公网 IP 可直连，客户端能自己塞 XFF 伪造。
腾讯云 CDN 的回源 IP 段没有公开静态列表（控制台「服务查询 → 回源节点查询」可下载），
所以采用「CDN 固定头 + 取 XFF 最后一跳」的方案，不依赖 CIDR 清单：

```nginx
# 只有带 X-Tencent-Ua: Qcloud 的请求（= 真的从 CDN 回源）才认 XFF，
# 且取最后一个 hop（CDN 追加的那个），客户端自己塞的 XFF 影响不到结果。
map "$http_x_tencent_ua|$http_x_forwarded_for" $real_client_ip {
    "~*^Qcloud\|(?:.*,\s*)?(\d{1,3}(?:\.\d{1,3}){3})$"  $1;
    default                                             $remote_addr;
}

location / {
    proxy_set_header X-Real-IP       $real_client_ip;
    proxy_set_header X-Forwarded-For $real_client_ip;   # 只传真实 IP，不把客户端自带链带下去
}
```

配套：`access_log` 用自定义 `log_format` 追加 `real=$real_client_ip`。

实测验证（两条都要对）：

| 场景 | 期望 |
|---|---|
| 经 CDN | `remote=<CDN节点> real=<真实IP> ua=Qcloud` |
| 直连源站 + 伪造 `X-Forwarded-For: 9.9.9.9` | `ua=-` → `real=$remote_addr`（伪造被忽略） |

### G.3 腾讯云 CDN 的回源超时默认值（官方文档）

- **回源 TCP 连接超时：5 秒**
- **回源加载时间（等首字节）：10 秒**

这就是 [pi 长回复 EOF RCA](./2026-12-01-pi-stream-unexpected-eof.md) §10 里那个「10.17s 被 reset」
的来源。长流场景必须在 CDN 控制台把「回源超时时间」调大（我们调到 60s+）。

### G.4 现在这套配置还缺什么（未做）

| 项 | 说明 |
|---|---|
| 限流 | 没有 `limit_req_zone` / `limit_conn_zone`。开了 §G.2 之后可以按 `$real_client_ip` 加，否则限流会把所有用户当成同一个 CDN IP |
| `client_max_body_size` | 当前 64m，官方基线建议 256m（长上下文/图片场景先统计 p99） |
| 请求头缓冲 | `large_client_header_buffers` 默认 4×8k，建议显式 16k |
| `proxy_read_timeout` | 当前 86400s，官方基线 1800s（SSE 有早发帧 + 网关 10s keepalive，不会被误杀） |
| HTTP/2 | 未开 |
| 上游 keepalive | `Connection: close`（无 Upgrade 时），每个请求新建到 8080 的 TCP |
| 配置纳管 | nginx 配置不在 cops 仓库里，属于 GitOps 之外的漂移区 |

## 附录 H：A6 上游渠道排错（统计 → 黑名单 → 熔断）

链路：`GET /api/log/self` 明细同步到本地 → 与 `usage_logs` / `ops_error_logs` 按
`upstream_request_id` 关联 → 按「账户 + 渠道 + 模型」聚合。

### H.1 看什么

管理后台「上游管理 → 上游错误统计」。过滤只有四个，够用：

| 过滤 | 用途 |
|---|---|
| 上游账户 / 时间窗（1/6/24h） | 基础范围 |
| 模型 | 定位到具体模型 |
| 最小请求数（≥5/10/50） | 滤掉「3 个请求 1 个错 = 33%」的噪声 |
| 黑名单状态（全部 / 仅已拉黑 / 排除已拉黑） | 只看待处理或已处理的 |

指标与判读：

- `质量错误率` = 质量错误 / 请求数（5xx、超时、网络、能力外的失败）
- `含429错误率` = 质量错误 + 429，**按请求去重**，同一请求先 502 后 429 不会重复计
- `流中断` / `流中断率`：A6 提交流之后商家断流（`smart_route_stream_commit_failure`）。
  A6 把它记成成功并计费，所以这个数**只能**从 sub2api 自己的 `ops_error_logs` 反查 request_id 得到
- `错误集中度` = 该渠道质量错误 / 同账户同模型全部质量错误；接近 100% 说明问题集中在这一个渠道
- `已关联/总数`：能对上 sub2api 请求记录的占比。关联率低（例如 <50%）时，这行数据不要下结论

排序：点表头（请求数 / 质量错误 / 质量错误率 / 流中断 / 流中断率 / 含429错误率）切换升降序。

### H.2 处置

1. **人工黑名单**（长期、硬排除）：统计行点「加入黑名单」，键是 `账户 + 渠道 + 模型`。
   下一轮规则（≤5 分钟）生效；规则详情里出现 `blacklisted:N` 告警。
   撤销：黑名单页把 `enabled` 关掉。
2. **自动熔断**（短期、软降级）：`a6_channel_breaker` 表。30 分钟窗口内 1 个流中断 → 优先级降到最低 2 小时；
   ≥2 个 → 6 小时；到期后规则下一轮重算自动恢复。规则结果里显示 `breaker:N`。
3. **对用户隐藏上游细节**：错误透传规则（管理后台「错误透传」），关键词
   `smart_route_stream_commit_failure`，`passthrough_body=false` + 自定义文案，
   `skip_monitoring=false` 保证原始信息仍进 `ops_error_logs`。

### H.3 常见查询

```sql
-- 近 24h 各渠道流中断
select e.channel_id, e.model_name, count(distinct e.request_id) aborts
from a6_upstream_log_attempt e
join ops_error_logs o
  on o.upstream_errors::text like '%smart_route_stream_commit_failure%'
 and substring(o.upstream_error_message from 'request_id: ([^ ]+)') = e.request_id
where e.created_at > now() - interval '24 hours'
group by 1,2 order by 3 desc;

-- 当前生效的熔断
select account_id, channel_id, model_name, hits, until
from a6_channel_breaker where until > now() order by until desc;

-- 规则是否被日变更上限卡住（默认 500）
select id, model_name, last_run_status, left(last_run_message, 60)
from a6_pool_rule order by id;
```

### H.4 判据：`noop` 有两种

- `pool already matches the rule` = 真的健康
- `no write; pending removal confirmation` 长期不变 + `a6_pool_member` 为 0 行 = **本地成员表空**
  （非紧急移除永远确认不了，池子只能加不能减），见
  [A6 池切换 RCA](./2026-12-03-a6pool-cloud2-takeover.md)
