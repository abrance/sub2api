# 发版与部署

采集时间：2026-12-04（随 `opt-v0.2.28-8` 整理）

## 一、一句话流程

```
git tag opt-v0.2.28-8 → push → CI 构建 GHCR 镜像 → 改 cops 的 .env → push main → Deploy
```

## 二、tag 与镜像 tag 的对应

| 项 | 值 | 说明 |
|---|---|---|
| git tag | `opt-v<上游版本>-<序号>` | 例 `opt-v0.2.28-8` |
| 镜像 tag | `<上游版本>-<序号>` | 例 `0.2.28-8`（`plan` 剥掉 `opt-v`） |
| 镜像地址 | `ghcr.io/abrance/sub2api:<version>` | 只有 amd64，**无 `:latest`** |

- **不要用 `v0.2.x`**：会和上游命名空间撞车，Release 也会改上游的 VERSION 语义。
- **序号规则**：同一个上游版本上叠加新改动就 +1；上游 main 升版本并 merge 回来后从 1 重新开始。
- **不能重发同名 tag**：cloud2 的 compose 是 `pull_policy: missing`，重推同名 tag 后
  本地已有同名镜像，不会重新拉，等于没升级。要么换序号，要么先删本地镜像。

## 三、CI（两个工作流）

| 工作流 | 触发 | 作用 |
|---|---|---|
| `release.yml` | tag `v*` / `opt-v*` | 构建并推 GHCR 镜像 |
| `sync-upstream.yml` | push 到 `abrance/dev` | 合并 `upstream/main` 进 `abrance/dev` |

### 3.1 release.yml

只在 tag push 时运行。普通 push / PR 不跑任何 workflow。

```
prepare          解析 tag → version + sha + 矩阵（固定 linux/amd64）
  ↓
build-frontend   pnpm run build（含 vue-tsc 类型检查 + i18n 完整性）
  ↓
build-binaries   Go 编译 → sub2api_<ver>_linux_amd64.tar.gz + manifest（含 sha256）
  ↓
image            校验归档 → 抽二进制造 Docker 上下文 → buildx → 推 GHCR
```

总耗时约 **5 分钟**（实测 `opt-v0.2.28-8` 4 分 51 秒）。

没有的东西（有意删除，别以为挂了）：
- 单元测试 / 集成测试 / golangci-lint —— **没有门禁，后端逻辑回归只能靠线上发现**
- `sync-version-file` —— 不会回写 VERSION 到 main
- GitHub Release 归档、DockerHub、Telegram 通知 —— 只发 GHCR 镜像

因为不回写 VERSION，`release_matrix.py plan` 会因「VERSION 与 tag 不符」报错，
所以 `prepare` 里固定带了 `--allow-version-mismatch`。

### 3.2 sync-upstream.yml（为什么不是定时任务）

**GitHub 的 `schedule` / `workflow_dispatch` / `repository_dispatch` 只读默认分支上的
workflow 文件。** 本仓库默认分支是 `main`，而 `main` 必须保持上游纯净镜像
（在 main 上加任何文件都会让「Sync fork」无法 fast-forward）。
所以这个工作流只能放在 `abrance/dev`，能用它的触发器只有 `push`。

行为：

- 每次 push 到 `abrance/dev` → 检查 `upstream/main` 是否有新提交
- 有新提交且**能干净合并** → 自动 merge 并 push（提交者是 `github-actions[bot]`）
- 有冲突 → **不推送**，job 失败，冲突文件列在 run summary 里
- 不产生自激循环：`GITHUB_TOKEN` 推送的提交不会触发后续 workflow

手动同步：推一个空提交

```bash
git commit --allow-empty -m "chore: sync upstream" && git push
```

跳过某次同步：提交**首行**以 `[skip-sync-upstream]` 开头（只匹配首行，正文提到不会误触发）

> 历史坑：早期版本用了 `schedule`，结果**一次都没跑过**（`gh run list --workflow
> sync-upstream.yml` 返回 404，因为它不在默认分支上）。

### 手动 dry run（不推送）

```bash
gh workflow run release.yml --ref abrance/dev -f tag=abrance/dev -f dry_run=true
```

镜像以 `type=oci` 存进 `release-dry-run-images` artifact，不登录 registry。

## 四、部署（cops GitOps）

**权威仓库**：`/opt/mystorage/github/cops` 的 `main` 分支。

```
apps/sub2api/.env          # SUB2API_IMAGE / SUB2API_IMAGE_TAG + 非敏感期望状态
apps/sub2api/compose.yaml  # 容器定义与环境变量
apps/sub2api/app.conf      # 健康检查、必需密钥（SECRET_ENV / REQUIRED_ENV）
```

### 步骤

```bash
cd /opt/mystorage/github/cops
git pull

# 1) 改镜像 tag（.env 里同时把上一版的变更说明补成注释，方便回溯）
sed -i 's/^SUB2API_IMAGE_TAG=.*/SUB2API_IMAGE_TAG=0.2.28-8/' apps/sub2api/.env

# 2) 可选但推荐：先把镜像弄到 cloud2，避开 GHCR 直连超时
```

```bash
# 预载镜像：GHCR 直连 30 分钟超时，docker save | ssh | docker load 约 40 秒
docker save ghcr.io/abrance/sub2api:0.2.28-8 | zstd -3 -T8 -o /tmp/img.tar.zst
zstd -dc /tmp/img.tar.zst | ssh cloud2 'sudo -n docker load'
```

```bash
# 3) 提交并推送，Deploy workflow 自动同步到 cloud2
git add apps/sub2api/.env && git commit -m "chore(sub2api): 镜像升 0.2.28-8（…）"
git push origin main
gh run list --repo abrance/cops --limit 1
```

**不要**上机手搓 `docker compose up`：下次部署或每天 03:17 UTC 的全量纠偏会覆盖。

### ⚠️ 不要从 bot worktree 推 cops

`/home/xiaoy/orca/projects/{tim,sor,ted}/cops` 三个 worktree 都在 `bot/*` 分支，
`apps/sub2api/.env` 还写着 `weishaw/sub2api:latest`（上游镜像）。
从那里推会把 cloud2 换成上游镜像。**只从 `/opt/mystorage/github/cops` 的 main 推。**

## 五、上线前后核查清单

```bash
# 上线前：镜像内容对不对（看 label，不看 tag 名）
docker inspect ghcr.io/abrance/sub2api:0.2.28-8 \
  --format 'ver={{index .Config.Labels "org.opencontainers.image.version"}} rev={{index .Config.Labels "org.opencontainers.image.revision"}}'

# 上线后：容器与版本
ssh cloud2 'docker ps --format "{{.Names}}\t{{.Image}}\t{{.Status}}" | grep sub2api'

# 健康 + 迁移是否应用
ssh cloud2 'curl -s localhost:8080/health'
ssh cloud2 "sudo docker exec sub2api-postgres psql -U sub2api -d sub2api \
  -tAc 'select filename from schema_migrations order by filename desc limit 2'"

# 前后错误量对比
ssh cloud2 "sudo docker exec sub2api-postgres psql -U sub2api -d sub2api -tAc \"
  select case when created_at >= '<部署时刻>+08' then 'after' else 'before' end b,
         count(*) from ops_error_logs where created_at > now() - interval '90 minutes' group by 1\""
```

k3s 冒烟（更彻底，见 [topology.md](./topology.md)）：把同一镜像导入 k3s，
验证启动 / 迁移 / 健康 / 前端 / 管理 API 都通，再上生产。
**手工构建镜像时必须带 `CGO_ENABLED=0`**，否则 alpine 里报 `/app/sub2api: not found`。

## 六、发布记录

| 日期 | git tag | 镜像 | 主要内容 |
|---|---|---|---|
| 2026-12-02 | `opt-v0.2.26-1` | `0.2.26-1` | 早发帧、a6pool 引入 |
| 2026-12-03 | `opt-v0.2.28-2..6` | 同 | A6 工单/错误统计/黑名单、日志 request_id 幂等 |
| 2026-12-04 | `opt-v0.2.28-8` | `0.2.28-8` | 同步上游 0.2.27→0.2.28（140 提交）、A6 流中断熔断（迁移 261）、早发帧 keepalive 计入字节（修 #8933 重置重试被静默禁用）、CI 精简为单发镜像 |

> `0.2.28-7` 是手工 push 的镜像，label 显示 `version=0.2.28-6`、`revision=82acb2975`，
> **不含** A6 熔断。它曾在 cloud2 上跑过一段，别把它的行为当成 `-7` 的特性。
