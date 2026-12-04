# Release matrix

Release 工作流只在两种情况下运行：推送 `v*` / `opt-v*` tag，或手动 `workflow_dispatch`。
它同时只服务一个目标：**linux/amd64 的 GHCR 镜像**。

流程：`prepare` 解析一个提交和矩阵（`release_matrix.py plan --simple`，矩阵固定为
`[{"goos":"linux","goarch":"amd64"}]`）→ `build-frontend` 构建前端到
`backend/internal/web/dist/` → `build-binaries` 用 GoReleaser snapshot 模式编出单个
`sub2api_<version>_linux_amd64.tar.gz`，连同 `manifest-linux-amd64.json`（含 sha、
version、target、archive、sha256）作为 artifact 上传 → `image` 校验归档、
抽取其中的 `sub2api` 二进制构造 Docker 上下文，再由 `release-images.sh` 用 buildx
构建并推送 `ghcr.io/<owner>/sub2api`，标签为 `<version>-amd64`、`<version>`、`latest`。

不再发布 GitHub Release 资产、校验和文件、DockerHub 镜像或多架构 manifest，
因此没有 QEMU、没有 DockerHub secrets、也没有发布后的 VERSION 回写；`CGO_ENABLED=0`
让交叉编译不依赖 CGO。

矩阵每个目标有独立 Go cache，键包含提交 SHA，保存时复用原始 restore key（即使
build hook 改了 `go.sum`）。build 与 image 之间只用 artifact 传递，不重复编译。

helper 脚本来自工作流所在 revision，并通过 artifact 传入运行环境，因此发布老的
application tag 时不需要该 tag 里已有这些脚本。工作流按仓库串行，避免并发改
`latest` 这类移动 tag。

## 不发布地验证

```bash
gh workflow run release.yml --ref <branch> -f tag=<branch> -f dry_run=true
```

dry run 会完整编译、校验 provenance 并构建镜像，但镜像以
`type=oci,dest=$RUNNER_TEMP/sub2api-amd64.oci.tar` 输出到 `release-dry-run-images`
artifact，不登录 registry、不推送。

## helper 自检

```bash
python -m pip install -r .github/release-tools/requirements-release.txt
python -c "import sys;sys.path.insert(0,'.github/release-tools');import release_matrix as r;print(r.targets(True))"
bash -n .github/release-tools/release-images.sh
```

第二条应输出 `[{'goos': 'linux', 'goarch': 'amd64'}]`。
