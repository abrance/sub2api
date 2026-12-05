# 分支模型

采集时间：2026-12-05

## 三个东西，别搞混

| 名字 | 是什么 | 规则 |
|---|---|---|
| `Wei-Shaw/sub2api:main` | 上游仓库 | 只读，变更来源 |
| `origin/main`（本 fork 的 main） | **上游纯净镜像** | **永远不在上面提交任何东西** |
| `abrance/dev` | 真正的工作分支 | 所有本 fork 改动都在这里 |

```
Wei-Shaw/sub2api:main ──fast-forward──► origin/main（镜像，零自有提交）
                                              │
                                              └──merge──► abrance/dev（工作分支）
```

## 为什么 main 必须保持纯净

`main` 一旦有自己的提交就与上游**分叉**，GitHub 的「Sync fork」按钮变成
「Cannot sync / has diverged」，只能强制丢弃本地提交。

历史踩过：`release.yml` 早先有个 `sync-version-file` job，每次发版都往 default branch
推 `chore: sync VERSION to 0.2.2x [skip ci]`，攒了 3 个提交 + 1 次手动 merge，
直接让 Sync fork 失效。该 job 已删（上游后来也删了同一个 job）。

**关键推论**：任何 workflow 文件都不能放到 main 上，所以
`schedule` / `workflow_dispatch` / `repository_dispatch` 这类「只读默认分支」的触发器
在本仓库**永远不可能生效**。同步上游只能用 `push` 触发器，
见 [release.md §3.2](./release.md)。

## 操作

### 同步上游镜像（main）

```bash
git fetch upstream main
# 正常情况：GitHub 页面点「Sync fork」即可（fast-forward）
# 仅当 main 已分叉、需要丢弃本地提交时：
git push origin upstream/main:main --force-with-lease
```

### 把上游改动并进工作分支

```bash
# 自动：push 到 abrance/dev 时 sync-upstream.yml 会做
# 手动：
git fetch upstream main && git merge upstream/main
```

### 跳过某次自动同步

提交首行以 `[skip-sync-upstream]` 开头。只匹配首行——
正文里提到这个 token 不会误触发（踩过：提交信息里描述该功能，结果自己被跳过）。

### 回滚 main

本地留了备份 tag：

```bash
git tag -l 'backup/main-before-reset-*'
git push origin backup/main-before-reset-<时间>:main --force-with-lease
```

## 状态（2026-12-05）

```
origin/main       eb413d9b3   = upstream/main（完全一致）
abrance/dev       acc474ab9   上游同步完成，领先 upstream 134 个提交
```

上游一天几十个 PR，`abrance/dev` 常常落后几十个提交，这是正常的——
`sync-upstream.yml` 会在每次 push 到 `abrance/dev` 时自动补齐。
