# RCA：`abrance/sub2api` 的 GitHub Actions 被禁用（fork）+ 手工出镜像兜底

> 时间：2026-12-04
> 影响：tag → Release → GHCR 这条发版链完全失效（push 与 workflow_dispatch 都不触发）
> 处理：本机构建二进制 → 复用上一版镜像底座 → 手动 push GHCR → cops 照常部署

## 一、现象

push 了普通提交后，`gh run list` 没有新 run：

```bash
git push origin abrance/dev          # 成功
gh run list --limit 3                # 最新仍然是上一个 commit 的 run
```

用 workflow_dispatch 主动触发，拿到明确错误：

```bash
$ gh workflow run Release --repo abrance/sub2api -f tag=abrance/dev -f dry_run=true
could not create workflow dispatch event: HTTP 422:
Actions has been disabled for this repository.
```

## 二、排查过程（哪些排除掉了）

| 检查 | 结果 | 说明 |
|---|---|---|
| `gh api /repos/abrance/sub2api/actions/workflows` | 全部 `active` | 单个 workflow 没被单独禁 |
| `gh api /repos/abrance/sub2api/actions/permissions` | `{"enabled":true,...}` | API 说开着，但 dispatch 仍 422 —— 这两个信号不一致 |
| workflow 文件 `on:` 配置 | `on: push:` 无 path/branch 过滤 | 不是过滤器把事件吃掉 |
| 提交是否真的到了远端 | `gh api /repos/.../commits/<sha>` 有 | 不是推送失败 |
| 计费/额度 | 12 月 Actions 用量 Linux 881 min / macOS 17 min，`netAmount=0` | 不是额度打满 |
| 仓库状态 | `fork: true`、`private: false`、`archived: false` | **公开 fork** |
| 同一账号的另一个仓库 `abrance/cops` | Deploy 正常触发 | 排除账号级封禁，问题只在这个仓库 |

结论：GitHub 对这个 **public fork** 关掉了 Actions（fork 默认不跑工作流，
历史上开过、后来被重置/禁用）。这只能在 GitHub 网页上重新开启，API 改不动。

恢复：打开 `https://github.com/abrance/sub2api/actions`，
页面顶部有「Workflows aren't being run on this forked repository」的提示，
点 **I understand my workflows, go ahead and enable them**。
或者 Settings → Actions → General → 允许仓库使用 Actions。

## 三、兜底：Actions 不可用时怎么发版

前提：仓库里已经有一版可用镜像（本次是 `0.2.28-6`），且云端能 `docker load`。

### 3.1 本机构建二进制（带内嵌前端）

前端产物由 Vite 直接输出到 `backend/internal/web/dist`（不是 `frontend/dist`），
所以先构建前端，再用 `-tags embed` 编译后端：

```bash
cd frontend && pnpm build           # 产物落到 ../backend/internal/web/dist
cd ../backend
CGO_ENABLED=0 go build -tags embed \
  -ldflags="-s -w -X main.Version=0.2.28-7" -trimpath \
  -o /tmp/server-0.2.28-7 ./cmd/server
/tmp/server-0.2.28-7 --version      # 必须打印出目标版本号
```

### 3.2 复用上一版镜像底座（不重跑多阶段构建）

镜像布局：`/app/sub2api`（二进制）、`/app/docker-entrypoint.sh`、`/app/resources`、`/app/data`。
前端已内嵌进二进制，所以只需要替换二进制：

```bash
mkdir -p /tmp/imgctx && cp /tmp/server-0.2.28-7 /tmp/imgctx/sub2api
docker build -t ghcr.io/abrance/sub2api:0.2.28-7 -f - /tmp/imgctx <<'EOF'
FROM ghcr.io/abrance/sub2api:0.2.28-6
COPY sub2api /app/sub2api
RUN chmod +x /app/sub2api
EOF
```

> 注意 `COPY` 的源路径必须在构建上下文内（写 `/tmp/xxx` 绝对路径会
> `failed to compute cache key: not found`）。

### 3.3 手工推到 GHCR

本地 `gh` token 带 `write:packages` 时可以直接推：

```bash
echo "$(gh auth token)" | docker login ghcr.io -u abrance --password-stdin
docker push ghcr.io/abrance/sub2api:0.2.28-7     # 26 秒，123MB 层
```

推完记下 digest，用于和云端实际运行的镜像对齐。

### 3.4 照常走 cops 部署

```bash
cd /opt/mystorage/github/cops
# 改 apps/sub2api/.env 的 SUB2API_IMAGE_TAG
bash scripts/check-registries.sh apps/sub2api default
bash scripts/check-mesh-consistency.sh apps/sub2api
docker compose --project-directory apps/sub2api -f apps/sub2api/compose.yaml config -q
git add apps/sub2api/.env && git commit -m "chore(sub2api): 镜像升 <版本>" && git push origin main
gh run watch "$(gh run list --workflow Deploy --limit 1 --json databaseId -q '.[0].databaseId')"
```

`abrance/cops` 的 Actions 是正常的，所以部署链不受影响。
`compose.yaml` 里是 `pull_policy: missing`，镜像已在云端本地时不会重复拉。

## 四、这次与流水线产物的差异（要写进发布记录）

| 项 | Release 流水线 | 本次手工兜底 |
|---|---|---|
| 平台 | multi-arch（amd64 + arm64） | 只有 **linux/amd64** |
| 附带产物 | 各平台二进制、checksums | 无 |
| 镜像内 `commit` / `built` 元数据 | 由流水线注入 | 未注入（`--version` 显示 `commit: unknown`） |
| git tag | `opt-v<版本>-<序号>` 触发构建 | 未打（打了也不会构建） |

所以：**Actions 恢复后应补一个 tag**（`opt-v0.2.28-7`），让流水线产出正式的
multi-arch 镜像与产物；届时云端重新部署一次即可，行为无差异。

## 五、验证清单

```bash
# 镜像版本来自我们自己编译的二进制
ssh cloud2 'sudo docker inspect sub2api --format "{{.Config.Image}} {{.State.Status}}"'
ssh cloud2 'sudo docker run --rm --entrypoint /app/sub2api <image> --version'

# 迁移与配置
ssh cloud2 "sudo docker exec sub2api-postgres psql -U sub2api -d sub2api -tAc \
  \"select filename from schema_migrations order by filename desc limit 2\""
```

本次实测：`ghcr.io/abrance/sub2api:0.2.28-7` running healthy，
迁移 `261_a6_channel_breaker.sql` 已写入，11 条规则 `daily_change_limit` 全部 500。

## 六、教训

1. **`push` 后没有新 run，第一步就用 `workflow_dispatch` 拿明确报错**，
   比翻 workflow 配置、翻计费快得多。
2. **`actions/permissions` API 说 enabled 不代表真的能用**，两者会不一致；
   以 dispatch 的 422 为准。
3. **"同一个账号另一个仓库 Actions 正常"能立刻把问题范围缩到仓库级**（fork 状态）。
4. **镜像里前端是内嵌的**，所以纯后端改动可以用「换二进制」的 overlay 方式发布，
   不必重跑 node + go 的多阶段构建；但要确认 `-tags embed` 且 `web/dist` 是最新的。
5. **兜底产物必须标注差异**（单架构、无 checksums、无 commit 元数据），
   否则后面排查「为什么 0.2.28-7 和 0.2.28-8 行为不一致」时会被坑。
