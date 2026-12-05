# sub2api 运维工作目录

本目录放**当前生效的运维事实**：拓扑、CDN/nginx 配置、发版流程、运行时配置。
时间敏感的事故复盘放 [`../rca/`](../rca/)，排障手法放
[`../rca/cloud2-sub2api-runbook.md`](../rca/cloud2-sub2api-runbook.md)。

| 文档 | 内容 |
|---|---|
| [topology.md](./topology.md) | 生产拓扑、域名、端口、数据目录、当前版本 |
| [branches.md](./branches.md) | 分支模型：main 必须是上游纯净镜像，以及由此推出的触发器限制 |
| [cdn-nginx.md](./cdn-nginx.md) | 腾讯云 CDN 缓存规则 + 回源/WS 参数 + nginx 站点配置全文 |
| [release.md](./release.md) | tag 约定 → CI → GHCR → cops 部署全流程 |
| [runtime.md](./runtime.md) | 运行时环境变量、分组/账号现状、已知问题 |

## 维护约定

- 改完 CDN / nginx / 环境变量，**同一次提交里更新对应文档**，否则文档会先于现实过期。
- 带日期的事实（版本号、分组快照、实测数字）注明采集时间。
- 不确定的写「未验证」，不要写成结论。

最近更新：2026-12-04（随 `opt-v0.2.28-8` 上线整理）
