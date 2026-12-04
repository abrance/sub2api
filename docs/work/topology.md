# 生产拓扑

采集时间：2026-12-04

## 链路

```
客户端
  │  HTTPS
  ▼
腾讯云 CDN（ai.xiaoyxq.top.cdn.dnsv1.com，回源 IP 段不公开）
  │  HTTPS 回源，带 X-Tencent-Ua: Qcloud
  ▼
cloud2 nginx  10.0.0.7:443  (/etc/nginx/sites-enabled/ai.xiaoyxq.top.conf)
  │  HTTP/1.1 → 127.0.0.1:8080
  ▼
sub2api 容器（compose，cops 纳管）
  ├─ sub2api-postgres  postgres:18-alpine   8 天
  └─ sub2api-redis     redis:8-alpine
  │
  ▼
上游（api.a6api.vip / api.codekey.ai / api.f-api.site / api.inai.top …）
```

源站公网 IP `124.223.48.195`，可直连绕过 CDN 做对比验证：

```bash
curl --resolve ai.xiaoyxq.top:443:124.223.48.195 ...
```

## 关键位置

| 项 | 值 |
|---|---|
| 公网域名 | `https://ai.xiaoyxq.top` |
| 容器监听 | `127.0.0.1:8080`（只绑回环，公网由 nginx 反代） |
| nginx 站点配置 | `/etc/nginx/sites-enabled/ai.xiaoyxq.top.conf`（**权威**，不是 `sites-available`） |
| nginx 日志 | `/var/log/nginx/ai.xiaoyxq.top.{access,error}.log` |
| 数据目录 | `/opt/sub2api/data`（宿主机绝对路径，不用命名卷） |
| 部署定义 | `/opt/mystorage/github/cops/apps/sub2api/{.env,compose.yaml,app.conf}` |
| 运行期密钥 | `/opt/cops/secrets/sub2api.env`（600，不入库） |
| 当前镜像 | `ghcr.io/abrance/sub2api:0.2.28-8` |
| 运行模式 | `RUN_MODE=standard` |

## 开发环境（k3s，同机）

| 项 | 值 |
|---|---|
| 节点 | `10.193.0.2`（debian12，k3s v1.33.5） |
| 命名空间 | `sub2api` |
| 入口 | `10.193.0.2:30080` → svc 80 → pod 8080 |
| 数据库 | 宿主机 PG `10.193.0.2:5432`，库 `sub2api_k3s` |
| 部署清单 | `deploy/k3s/sub2api.yaml` |

k3s 用于**上线前冒烟**，尤其验证镜像能否在 `CGO_ENABLED=0` 下启动：

```bash
# 手工构建镜像时务必带 CGO_ENABLED=0，否则 alpine 里报 /app/sub2api: not found
CGO_ENABLED=0 go build -tags=embed -trimpath -ldflags="-s -w -X main.Version=…" -o sub2api ./cmd/server
```

## 版本事实（容易搞错的）

- **git tag ≠ 镜像 tag**：`opt-v0.2.28-8` 对应的镜像是 `0.2.28-8`（`plan` 会剥掉 `opt-v` 前缀）。
- 镜像只发 **linux/amd64**，**不再推 `:latest`**。registry 上的 `latest` 停在 `0.2.28-6`，别再依赖它。
- 每个镜像都带 `org.opencontainers.image.revision` 标签，可用它反查构建源码：

```bash
ssh cloud2 'sudo docker inspect ghcr.io/abrance/sub2api:0.2.28-8 \
  --format "{{index .Config.Labels \"org.opencontainers.image.revision\"}}"'
# → 4e8939bf23d486f3acd283ac5b681e1dd301d657
```

> 历史坑：`0.2.28-7` 这个镜像标签写的是 `version=0.2.28-6`、`revision=82acb2975`，
> 是手工 push 的，**不含** A6 熔断特性。别按 tag 名推断内容，永远看 label。
