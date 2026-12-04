# RCA：A6 `smart_route_stream_commit_failure`（流式已提交后商家断流）

> 状态：断点已定位（A6 已提交流 → 商家侧中断）；商家为何中断待补证
> 影响面：经 A6 的**长上下文流式**请求（pi 为主）。24h 内 5 次，全部命中 >150k 上下文
> 首次发现：2026-12-03 20:09（用户侧表现为 pi 回复中途失败，可重试恢复）
> 相关：[pi 长回复 EOF](./2026-12-01-pi-stream-unexpected-eof.md)、[cloud2 runbook](./cloud2-sub2api-runbook.md)、A6 错误码文档 `https://a6api.vip/#/docs?topic=errors`

## 一、结论速览

1. 报错**不是我们这层**（nginx/CDN/sub2api）产生的。文案来自 A6，错误码是 A6 自己的
   `smart_route_stream_commit_failure`；A6 文档明确写了「只对还没有返回内容的失败自动重试，
   流式输出到一半出错不重试」，所以它此时只能直接给客户端一个失败事件。
2. 因果链：A6 路由池选到某个**个人池商家** → 已经把流提交给客户端（`stream_committed`）→
   商家在吐字过程中断开 → A6 无法在提交后换商家 → 返回 `code=smart_route_stream_commit_failure`。
3. 我们自己的池子参与了选路：失败请求的 `other.smart_route_subscription_id` 是我们
   `a6_pool_rule` 里 rule 11（gpt-5.6-sol）/ rule 14（gpt-6.1-sol）的池 ID。
   也就是说**池选得对不对，直接决定撞上哪个商家**。
4. 关键盲区：A6 把这类请求记成 `request_final_status=success` + `usage_unknown_reason=stream_committed`
   并按估算计费（我们付了钱）。所以 A6 的渠道成功率、以及我们基于 A6 日志建的
   「上游错误统计」都**看不到**这类失败。
5. 数据特征：24h 内 766 条流式请求，其中 >150k 上下文的 43 条里挂了 5 条（≈11.6%）；
   <150k 的 723 条里真实用户失败 0 条。**只打长上下文流式**。

## 二、原始证据

### 2.1 sub2api 侧（`ops_error_logs`，按你给的 request_id 查）

5 条 `status_code=200`（响应头已发）+ `error_type=upstream_error` + `upstream_status_code=502`：

```
error_message      Recovered upstream error 502: 智能路由流式响应中途失败。…request_id: 202612030009195396555348268d9d62rKrldVs
error_source       upstream_http      error_owner  provider
upstream_errors    [{"kind":"http_error","account_id":2,"upstream_status_code":502,
                     "detail":"{\"error\":{\"code\":\"smart_route_stream_commit_failure\",…},\"type\":\"response.failed\"}"}]
```

`detail` 里是 A6 的响应体（`response.failed` 事件），这是**判定断点在 A6 与商家之间**的第一手证据。

### 2.2 A6 侧（`/api/log/self?request_id=…`，用系统访问令牌反查）

| request_id | 渠道 | 模型 | supplier / listing | prompt | comp | use | attempts | quota |
|---|---|---|---|---|---|---|---|---|
| …rKrldVs | 3737 | gpt-5.6-sol | 690 / 44652 | 244280 | 0 | 23s | 3 | 882 |
| …LSUGwZo | 3737 | gpt-5.6-sol | 690 / 44652 | 341710 | 636 | 19s | 3 | 2582 |
| …NSU6s7wr | 3737 | gpt-6.1-sol | 690 / 44656 | 181143 | 97 | 16s | 2 | 137 |
| …8ZI7BEA | 6107 | gpt-6.1-sol | 585 / 35390 | 148011 | 101 | 9s | 2 | 132 |
| …tOtFqOyy | 4735 | gpt-6.1-sol | 636 / 51461 | 300554 | 261 | 13s | 3 | 323 |

共同点：`usage_unknown_reason=stream_committed`、`request_final_status=success`、
`settle_phase=estimate`、`quota>0`（计费了）。

### 2.3 对照组：同样长上下文、成功的那批

同 24h、同样 >150k 上下文、成功的请求（抽 10 条反查 A6）：

```
20261203095337…  ch=3737 sup=690 prompt=335157 comp=743  use=36s  attempts=1 quota=4897
20261203095219…  ch=3737 sup=690 prompt=330676 comp=508  use=71s  attempts=1 quota=4815
20261203092029…  ch=7266 sup=697 prompt=325293 comp=149  use=17s  attempts=1 quota=5869
20261203090018…  ch=3737 sup=690 prompt=232122 comp=2941 use=115s attempts=1 quota=3567
```

**同一个渠道 3737、同一个供应商 690，几十分钟前后是成功的**。所以不是「这个渠道坏透了」，
是「偶发、且和长上下文流式相关」。

失败 vs 成功的可区分点：失败 `attempt_count` 2–3（池里回退过候选），成功 `attempt_count=1`。

### 2.4 上下文规模分布（24h，流式）

```
<50k      717
50-100k     4
100-150k    2
150-200k   14
200-300k   21
300k+       8
```

TTFT 不是判据：成功长请求 p50 6.0s / p90 15.9s / max 131s，失败 TTFT 4.0–21.5s，都在正常区间内。

### 2.5 另外 4 条「噪声」

24h 里还有 4 条同类报错，对应 A6 日志 `prompt=50、comp=0、quota=0/5`，且
`usage_logs` 里查不到对应 api_key（没有我们的请求 ID 对得上）。
形态上是**探针/重试残留**，不是用户请求，排查统计时要单独排掉。

## 二点五、A6 工单回复（2026-12-04，H1 得到官方确认）

我们对 `202612030009195396555348268d9d62rKrldVs` 提了工单，A6 回复（原文要点）：

> 已核实本次请求因渠道 3737 的上游服务器过载，在流式响应开始后中断，因此未能继续切换渠道。
> 本次实际扣费为 $0.001764，是平台在上游未返回用量时按输入估算产生的费用。
> 当前记录不足以确认有效正文交付，我们需要对这笔失败扣费进一步复核。
> 建议先切换其他商户再重新发起请求。

对应与推断：

| 我们观测到的 | 工单确认的 |
|---|---|
| `smart_route_stream_commit_failure`、`stream_committed` | 提交流之后中断，无法切渠道 |
| `settle_phase=estimate`、`gateway_estimate` | 按输入估算扣费（$0.001764） |
| 同渠道其它时段成功、失败集中在长上下文 | 渠道 3737 上游**过载**（偶发） |

**「A6 那台机器故障」不准确**：故障点是**被路由到的那个商家渠道的上游**，不是 A6 的路由集群
本身。A6 的路由/提交逻辑按设计正常工作（提交后不切），所以平台侧不会因此整体降级——
换一个商户就恢复了。这也解释了为什么同一渠道十几分钟前还成功。

工单同时说明了一件事：**A6 认可这是「无效交付的扣费」**，需要复核。所以我们除了止损，
还应该量化「失败但被计费」的金额，作为向平台追偿/复核的依据。

## 三、为什么 A6 不 failover

A6 文档（错误码与排查 → 重试原则）：

> 只对还没有返回内容的失败自动重试。流式输出到一半出错、或结果不明时，先到「调用日志」核对是否已经扣费。

对应实现就是 `smart_route_stream_commit_failure`：提交后没有「换商家 + 重放」的能力
（重放会产生重复计费/重复输出）。这也是所有聚合网关的通病，不是 A6 独有。

## 四、已排除

| 假设 | 排除依据 |
|---|---|
| 腾讯云 CDN 回源首字节超时（上次那个病） | 客户端收到的是 A6 的**结构化 error 事件**（`response.failed` + 错误码），不是裸 EOF；且 TTFT 4–21s 时流量已经在流动 |
| nginx `proxy_buffering` 攒批 | 同上：能拿到 A6 的错误体说明链路是通的 |
| sub2api 自己断的 | `upstream_errors.detail` 是 A6 返回的正文；sub2api 只在真断流时补 `upstream_stream_read_error`，这里不是 |
| 我们的池把坏渠道选进来了 | 不是选错，是选进来的渠道**偶发**中断；同一渠道几十秒前还成功 |
| 长上下文超模型上限 | 同样的 300k+ 上下文有成功记录（comp 743 / 2941 tokens） |
| 上游慢导致客户端先放弃 | 失败请求的 use_time 9–23s，远低于成功案例的 115s |

## 五、待验证假设 + 各自的验证手段

按「信息量 / 成本」排序。每条都要能给出**可区分**的证据，否则别下结论。

### H1（最可能）商家侧对长 prompt + 流式有超时/预算限制

商家的上游（他们转售的原厂/中转）可能在「生成长时间无输出」或「总时长超阈值」时直接切连接。

验证：

1. 拿同样的长请求（150k–340k 上下文）**直连 A6 非流式**跑几次 → 若稳定成功，
   说明失败只发生在流式（商家流式实现/超时），而不是模型或上下文问题。
2. 直连 A6 流式，但把 `max_tokens` 压到很小 → 若仍然在首包后断，排除「输出太长」，
   指向「长 prefill 期间的连接管理」。
3. 记录断点时刻：`pi` 侧从首包到 error 帧的秒数，与 A6 `use_time`、
   sub2api `first_token_ms`/`duration_ms` 三方对齐，看是否落在某个固定阈值
   （如 10s / 20s / 30s / 60s）。当前 5 条 9–23s 分布松散，暂不支持固定阈值。

### H2 池的候选回退把流量推给了边缘商家

失败样本 `attempt_count` 都是 2–3，成功样本都是 1。可能是：首选（便宜）渠道不可用 →
A6 回退到质量更差的候选 → 提交后断流。

验证：

1. 我们侧**没有存** `attempt_count/supplier/listing`，只在 A6 `other` 里有 →
   先给 `a6_upstream_log_attempt` 加这几个字段（见 §六.1），否则永远只能手工反查。
2. 加完后统计「attempt_count≥2 的请求」与「commit failure」的列联表。若强相关，
   说明需要限制「一次请求最多回退几次」，或对回退到的候选要求更高的历史成功率。

### H3 某个 listing 系统性偏差

商家 690 挂了两次（gpt-5.6-sol / gpt-6.1-sol 各一次），但也成功了很多次。

验证：按 `(supplier_id, listing_id, model)` 聚合失败率与请求量（需要 §六.1 的字段），
至少积累 3–7 天再判定；单日 1–2 次的样本量不足以下黑名单。

### H4 A6 平台层/边缘层不稳定

验证：同一时间窗内用**短 prompt** 流式（如 100 tokens）高频打，看是否有同类
`smart_route_stream_commit_failure`。当前 24h 短请求 717 条 0 次 → 暂不支持。

### H5 模型特性（推理模型长时间无输出）

gpt-5.6-sol / gpt-6.1-sol 是推理型，prefill 后可能长时间在 reasoning 阶段不出 token。

验证：对比 `reasoning_effort` 不同的请求；对比非推理模型（deepseek-v4.1-flash）
相同上下文规模的流式表现（我们 24h 内 deepseek 长请求少，需要主动造流量）。

## 六、排查思路（下次照这个顺序走）

1. **先拿 request_id 定位层级**（30 秒）
   ```sql
   -- cloud2
   select created_at, status_code, error_type, error_source, upstream_status_code,
          upstream_errors::text
   from ops_error_logs
   where upstream_error_message like '%流式响应中途失败%'
   order by created_at desc limit 20;
   ```
   有 `upstream_errors.detail` 带 A6 错误码 → 断点在 A6/商家，别翻我们的代码。
   只有裸 EOF、没有 error 帧 → 走 [pi EOF RCA](./2026-12-01-pi-stream-unexpected-eof.md) 的代理层判据。

2. **区分真实请求与探针**：`usage_logs` 里按 `upstream_request_id` 反查 `api_key_id`/`user_agent`；
   查不到 + A6 侧 `prompt=50、comp=0` 的都是噪声。

3. **反查 A6 拿到渠道/商家**（用系统访问令牌，`New-Api-User` 头必带）
   ```bash
   curl -s -H "Authorization: Bearer $A6_SYS_TOKEN" -H "New-Api-User: $A6_USER_ID" \
     "https://api.a6api.vip/api/log/self?request_id=<RID>&p=1&page_size=5"
   ```
   看 `channel` / `other.marketplace_supplier_id` / `other.usage_unknown_reason` /
   `other.smart_route_subscription_id`（能对上我们哪条池规则）。

4. **看规模而不是单点**：24h 内同类失败数 ÷ 同规模流式请求数（当前 5/43）。
   同时看上下文分桶，确认是不是只在长上下文。

5. **对照组**：同渠道、同时段、同模型，成功的请求 `attempt_count` 是多少？
   如果失败都是 `attempt_count≥2`、成功都是 1，往「回退质量」方向查。

6. **直连 A6 复现**：非流式 vs 流式、`max_tokens` 大小、`reasoning_effort` 三组对照。
   仓库里有可控慢速上游桩 [`tools/slow_sse_stub.py`](./tools/slow_sse_stub.py)，
   要模拟「首包后静默再断」可以在本地验证 sub2api 的转发行为（这层我们已经确认没问题）。

7. **止损而不是等根因**：池子里对 `(listing, model)` 做滑动窗口熔断
   （例如 15 分钟内 2 次 commit failure 就临时摘除 30 分钟），比人工黑名单更合适——
   商家是偶发失败，永久拉黑样本不够。

## 七、建议动作（未执行，等确认）

1. **落库字段**：`a6_upstream_log_attempt` 增加 `supplier_id`、`listing_id`、
   `attempt_count`、`usage_unknown_reason`（数据都在 A6 `other` 里，同步时顺手存）。
2. **统计加一列「流中断」**：`ops_error_logs` 的 commit failure（按 request_id）
   关联到渠道/商家，独立于 A6 口径展示；否则这类故障永远不进报表。
3. **熔断**：在 `a6pool` 规则里对 `(listing_id, model)` 做窗口内失败熔断（临时移出候选，
   到期自动回归）。和人工黑名单并存：黑名单=人工长期、熔断=自动短期。
4. **给 A6 提工单**：附 request_id 清单，问三件事
   - 商家侧为什么中断（他们能看自己到商家的日志）
   - 这种请求是否可以向商家追偿/标记（我们被计费了）
   - 平台是否支持「提交前探测」（发送首包前先确认商家可用）

## 七点五、已落地的处理（2026-12-04）

上面四条建议里 2/3/4 已经做完，1 未做。落地形态与操作方式：

### 1. 统计：新增「流中断」列（`0.2.28-5`）

`ChannelErrorStats` 增加 `stream_aborts` 与 `stream_abort_rate`：

```sql
WITH stream_aborts AS (
  SELECT e.account_id, e.channel_id, e.model_name,
         substring(o.upstream_error_message from 'request_id: ([^ ]+)') rid
  FROM ops_error_logs o
  JOIN attempts e ON e.request_id = substring(o.upstream_error_message from 'request_id: ([^ ]+)')
  WHERE o.created_at >= NOW()-make_interval(secs=>$1)-interval '1 hour'
    AND o.upstream_errors::text LIKE '%smart_route_stream_commit_failure%'
)
```

页面上「上游错误统计」可直接按「流中断 / 流中断率」排序、按最小请求数与黑名单状态筛选，
然后点该行「加入黑名单」。

> 关键点：A6 侧把这类请求记成功，所以**不能**从 A6 日志口径统计；
> 必须用 sub2api 自己的 `ops_error_logs` 反查 request_id 再归因到渠道。

### 2. 人工黑名单：真正参与选路（`0.2.28-5`）

之前黑名单只落库、不影响选路。现在：

- `Runner.Run` 在评分前按 `(账户, 渠道, 模型)` 剔除，`Result.blacklisted` + `blacklisted:N` 告警
- 试算/预览同口径剔除并标 `rejected=blacklisted`，避免「页面说能入池、实际不会」
- 候选全被剔除时规则 `skipped`，不发写请求
- 撤销 = 黑名单页把 `enabled` 关掉，下一轮生效

### 3. 自动熔断：只降优先级，不踢出池（`0.2.28-7`，迁移 261）

`a6_channel_breaker(account_id, channel_id, model_name, until, hits, last_reason)`。

| 触发（30 分钟窗口） | 动作 |
|---|---|
| 1 个流中断请求 | 优先级降到最低，2 小时 |
| ≥2 个 | 6 小时 |
| 到期 | 规则下一轮重算优先级自动回正，无需清理任务 |

实现要点（踩过的坑都在这）：

- **幂等**：每轮同步取「窗口内不同 request_id 数」快照，用 `GREATEST` 合并；
  否则 5 分钟跑一次会把 hits 越加越大
- **只降优先级**：命中渠道排到 `final` 队尾 → `Priorities()` 给最低值。
  踢出池会缩小池、可能撞 `min_pool_size` 或单轮幅度限制
- **必须补写回**：池成员不变时原来不写池，优先级改了等于没改 →
  加 `prioritiesDrifted()` 判定，走 `replacePool` 并记 `ActionEnforce / priority_drift`
- **不占日变更配额**：`CountChangesSince` 只统计 `add`/`remove`，优先级写回不计入
- **日变更上限**：默认与存量都从 200 提到 500（`ALTER COLUMN ... SET DEFAULT 500` + `UPDATE`）

验证方式（不制造真实故障）：

```bash
# 1) 用线上数据确认信号能命中（只读）
#    SELECT ... GROUP BY account_id,model_name,channel_id
# 2) 手工插一条 breaker，然后跑规则试算（dry-run 不写池）
INSERT INTO a6_channel_breaker(account_id,channel_id,model_name,until,hits,last_reason)
VALUES (1,3737,'gpt-6.1-sol', NOW()+interval '10 minutes', 2, 'manual-verify');
POST /api/v1/admin/a6pool/rules/14/preview
#   期望：breaker_active=1、warnings 含 breaker:1、message=would rewrite channel priorities
DELETE FROM a6_channel_breaker WHERE last_reason='manual-verify';
```

### 4. 对用户隐藏上游细节（配置，无需改代码）

sub2api 已有「错误透传规则」，且**流内 `response.failed` 也会走它**
（`applyOpenAIStreamFailedErrorPassthroughRule`，chat/completions 与 responses 两条路径都有），
所以不用改代码，配一条规则即可：

```
platforms        openai
keywords         smart_route_stream_commit_failure, 智能路由流式响应中途失败   （match_mode=any）
passthrough_body false
passthrough_code true
custom_message   上游服务在流式响应中中断，请重新发起本次请求。
skip_monitoring  false    ← 原始文案仍写进 ops_error_logs，排障不受影响
```

注意关键词匹配的是**归一化后**的 body（`response.error` 会被拉平成 `error`），
所以既能匹配 A6 的英文错误码，也能匹配中文文案；用错误码更稳（文案会变）。

回归测试：`internal/service/a6_stream_failure_passthrough_test.go`
（命中 → 客户端文案被替换且不含 `request_id`；`response.completed` 不误伤）。

## 八、未做 / 风险

- 没有对商家侧打断原因做实测复现（需要长上下文请求 + 多轮直连 A6，成本高、会消耗额度）。
- 样本太少（5 次/24h），任何「按商家下结论」的动作都不可靠；先加字段攒数据。
- 这类失败是**聚合网关的固有失败模式**：只要走「已提交流不可切换」，就一定会遇到。
  短期只能靠降低概率（熔断 + 池子候选质量），不能彻底消除。
