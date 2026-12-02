# 2026-12-02 优化版发版与部署（opt-v0.2.26-1）

> 状态：已完成并线上验证
> 范围：本 fork（`abrance/sub2api`）的 tag 约定、Release 流水线、cops GitOps 部署、上线核查
> 相关：[pi 长回复 EOF](./2026-12-01-pi-stream-unexpected-eof.md)、[cloud2 runbook](./cloud2-sub2api-runbook.md)

## 一、结论速览

1. 本仓库是 sub2api 的**上游优化版**，tag 必须用 `opt-v<上游版本>-<序号>`
   （例如 `opt-v0.2.26-1`），**不能用 `v0.2.x`**——那会和上游命名空间撞车。
2. goreleaser **不接受 tag 里的 `/`**，所以 `opt/v0.2.26-1` 这种写法跑不通 Release，
   必须用 `-` 分隔：`opt-v0.2.26-1`。
3. **git tag ≠ 镜像 tag**：镜像/产物里的版本号是去掉 `opt-v` 前缀的 `0.2.26-1`。
4. cloud2 直连 GHCR 极慢（`docker pull` 30 分钟超时），
   用 `docker save \| ssh \| docker load` **15 秒**搞定。
5. 部署走 cops GitOps（`apps/sub2api`，compose，target=`default`），
   不要上机手搓 compose。

## 二、tag 与版本号约定

| 项 | 值 | 说明 |
|---|---|---|
| git tag | `opt-v0.2.26-1` | `opt-v` + 上游版本 + `-` + 本 fork 序号 |
| 版本号（VERSION / 镜像 / 产物名） | `0.2.26-1` | 去掉 `opt-v` 前缀 |
| 镜像 | `ghcr.io/abrance/sub2api:0.2.26-1` | 另有 `0.2` / `0` / `latest` 浮动别名 |
| 产物 | `sub2api_0.2.26-1_<os>_<arch>.tar.gz` | |

- 序号规则：每次在**同一个上游版本**上叠加新改动就 +1；上游 main 升版本并 merge 回来
  后，序号从 1 重新开始。
- 触发条件已改：`release.yml` 的 `on.push.tags` 同时接受 `v*`（上游原生）和 `opt-v*`。

## 三、Release 流水线的三个坑

### 3.1 goreleaser 拒绝含 `/` 的 tag

```
⨯ release failed: version "opt/v0.2.26-1" has invalid characters:
  only letters, digits, '.', '_', '+', and '-' are allowed
```

`--skip=validate` 也绕不过，它在**配置加载阶段**就把 git tag 当版本号校验。
所以 `opt/...` 的方案直接死刑，只有 `-` 分隔可行。

### 3.2 Release 会把 VERSION 提交到 default branch

`release.yml` 末尾的 `sync-version-file` job 会把 `backend/cmd/server/VERSION`
写成发布版本，commit 到 **default branch（main）**。

对 fork 是灾难：main 需要跟上游保持一致，被改成 `0.2.27/0.2.28` 后，
下次同步上游 merge 就会冲突/错乱。

已修：该 job 现在跳过 `opt-v*` tag（`!startsWith(github.ref, 'refs/tags/opt-v')`）。
历史上被污染的两条提交（`chore: sync VERSION to 0.2.27/0.2.28 [skip ci]`）还在 main 上，
需要单独还原。

### 3.3 release-helpers 单测断言了错误文案

`test_release_matrix.py` 里有：

```python
with self.assertRaisesRegex(ValueError, 'version tag'):
    release.plan(args)
```

改错误文案时把 `version tag` 写成 `release tag` 就会把 CI 打红。
改 `release_matrix.py` 的错误信息时务必保留 `version tag` 三个字。

### 3.4 正确的改法（如果要再改一次）

`release_matrix.py` 的 `plan()`：

```python
tag = args.ref
# 两种 tag：上游原生 vX.Y.Z；本 fork 的优化版 opt-vX.Y.Z-N
if tag.startswith('opt-v'):
    version = tag.removeprefix('opt-v')
else:
    version = tag.removeprefix('v')
if not (tag.startswith('v') or tag.startswith('opt-v')) or not VERSION_RE.fullmatch(version):
    raise ValueError('publishing requires a vX.Y.Z or opt-vX.Y.Z-N version tag')
```

## 四、部署：cops GitOps 流程（apps/sub2api）

事实：

| 项 | 值 |
|---|---|
| 仓库 | `/opt/mystorage/github/cops`（`main`，可直接 push） |
| 单元 | `apps/sub2api`（compose，`DEPLOY_TARGET` 未写 = `default` = cloud2） |
| 触发 | push 到 `main` 且改动命中 `apps/**` 等路径 → workflow `Deploy` |
| registry 白名单 | default 主机允许 `ghcr.chenby.cn ghcr.io docker.io`（`hosts.yaml`） |
| 宿主机路径 | `/opt/cops/apps/sub2api`，数据在 `/opt/sub2api/*` |

### 4.1 步骤

```bash
cd /opt/mystorage/github/cops
git switch main && git pull --ff-only

# 1) 备份数据库（有新迁移时必做）
ssh cloud2 'sudo docker exec sub2api-postgres pg_dump -U sub2api -d sub2api \
  --clean --if-exists | gzip > /opt/sub2api/backups/pre_<tag>_$(date +%Y%m%d_%H%M%S).sql.gz'

# 2) 预热镜像（GHCR 在 cloud2 上很慢，见 §5）
#    已在 cloud2 上确认 docker images 能看到目标 tag

# 3) 改期望状态：apps/sub2api/.env 的 SUB2API_IMAGE / SUB2API_IMAGE_TAG
#    + 需要的环境变量（如 GATEWAY_STREAM_EARLY_PING_SECONDS）
#    + compose.yaml 的 environment 里加对应 ${VAR:-default}

# 4) 本地复现 CI 校验
dir=apps/sub2api; bash scripts/check-registries.sh "$dir" default
bash scripts/check-mesh-consistency.sh "$dir"
docker compose --project-directory "$dir" -f "$dir/compose.yaml" config -q

# 5) 提交推送
git add apps/sub2api/.env apps/sub2api/compose.yaml
git commit -m "chore(sub2api): 镜像升 <版本>（一句话说明）"
git push origin main

# 6) 盯流水线
gh run list --workflow Deploy --limit 3
gh run watch "$(gh run list --workflow Deploy --limit 1 --json databaseId -q '.[0].databaseId')"
```

### 4.2 上线后核查

```bash
ssh cloud2 'sudo docker inspect sub2api --format "{{.Config.Image}} {{.State.Status}}"'
ssh cloud2 'curl -s http://127.0.0.1:8080/api/v1/settings/public | head -c 120'   # version
ssh cloud2 'sudo docker exec sub2api sh -c "env | grep -E \"GATEWAY_STREAM|RUN_MODE\""'
ssh cloud2 'sudo docker exec sub2api-postgres psql -U sub2api -d sub2api \
  -c "select filename from schema_migrations order by filename desc limit 6"'
ssh cloud2 'sudo docker ps --filter name=sub2api --format "{{.Names}}\t{{.Status}}"'
```

## 五、GHCR 拉不动的绕法

cloud2 `docker pull ghcr.io/abrance/sub2api:0.2.26-1` **30 分钟没拉完**（本机 `k3s ctr pull` 也报
`TLS handshake timeout`）。而 `ghcr.io` 从 cloud2 `curl` 是通的（401，0.5s），属于大文件传输被卡。

可用绕法（本机已能拉到的情况下，15 秒完成）：

```bash
# 本机（网络能拉 GHCR）
docker save ghcr.io/abrance/sub2api:0.2.26-1 | gzip -1 | ssh cloud2 'sudo docker load'

# 确认
ssh cloud2 'sudo docker images ghcr.io/abrance/sub2api --format "{{.Tag}} {{.ID}}"'
```

`compose.yaml` 里是 `pull_policy: missing`，镜像已在本地就不会再拉，
CI 部署时也不会因为网络卡住。

> 如果目标主机拉不动、本机也拉不动，就得上私有 registry（如 `ghcr.chenby.cn`）中转，
> 并在 `hosts.yaml` 的 `registries` 里确认白名单。

## 六、上线结果（2026-12-02 14:06）

| 项 | 结果 |
|---|---|
| Deploy run | `success`（只有 `apps/sub2api` 一个单元） |
| 镜像 | `ghcr.io/abrance/sub2api:0.2.26-1` |
| 版本 | `0.2.26-1` |
| 环境变量 | `GATEWAY_STREAM_EARLY_PING_SECONDS=3` ✅ |
| 容器 | `Up (healthy)`，`/health` 200 |
| 迁移 | `253_a6pool` ~ `257_a6pool_drop_default_base_url` 全部写入 |
| 新表 | `a6_account / a6_decision_log / a6_pool_member / a6_pool_rule / a6_pool_snapshot / a6_token` |

功能侧验证见 [pi 长回复 EOF RCA](./2026-12-01-pi-stream-unexpected-eof.md) §12：
早发帧触发 50 次、`unexpected EOF` 与网关 `stream read error` 均为 0、nginx 499 为 0。

一条与本次无关的既有告警（可忽略）：

```
ERROR [Pricing] Failed to fetch remote hash on startup:
Get "https://raw.githubusercontent.com/Wei-Shaw/model-price-repo/.../sha256": Forbidden
```

cloud2 访问 `raw.githubusercontent.com` 403，价格表回落到内置表，不影响路由。

## 七、回滚

```bash
cd /opt/mystorage/github/cops
git revert --no-edit <升版本的 commit> && git push origin main
```

旧镜像 `weishaw/sub2api:0.2.26` 仍在 cloud2 上，回滚不需要重新拉。

**数据库注意**：`a6_*` 6 张表和 5 条迁移记录会保留。旧代码不查这些表，回滚安全；
但迁移不会自动降级，要清空得手工 drop（备份里有原始 schema）。

## 八、未做 / 待办

1. **main 的 VERSION 仍是 0.2.28**（历史遗留的两次 sync commit），需要还原到上次 merge 的
   上游版本（当时是 0.2.26）。
2. **GHCR 里还留着 `0.2.27` / `0.2.28` 两个镜像版本**（tag 和 release 已删，package version 还在）。
3. **`latest` / `0.2` / `0` 这些浮动别名会被 opt 版本覆盖**。如果想让「上游稳定版」和
   「本 fork 优化版」分开，需要让 release 流程对 `opt-v*` 不打这些别名。
