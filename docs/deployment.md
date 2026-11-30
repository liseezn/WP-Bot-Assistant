# 部署指南

**版本：1.1.0｜文档修订：2026-11-29｜状态：单机 Compose 方案已就绪（未在生产环境验收）**

从零开始的分步操作见 [部署教程](deploy-tutorial.md)（含 1Panel 编排模板），本文是 Relay 的单机部署与运维手册。仓库已提供 `deploy/Dockerfile`、`deploy/docker-compose.yml` 与 `wpbot-relay backup` 命令；**镜像构建由 CI 校验，但整套部署尚未在真实生产环境验收**，`docs/testing.md` 的 P0 用例未全部通过前不得对外服务。

## 1. 拓扑与边界

- 单实例 Go Relay + 单个 SQLite 文件（`/data/wpbot.db`），SQLite 使用持久化卷。
- WordPress 站点在外部主机或独立容器；Relay 主动出站访问站点 REST API 与模型端点。
- 管理端点（`/healthz`、`/readyz`、`/metrics`）默认只监听环回地址，对外必须经反向代理提供 TLS。
- **不支持多实例共享同一个 SQLite 文件**：任务 Worker 与事件轮询假设单写者。需要横向扩展属后续版本范围。

## 2. 构建镜像

```bash
# 在仓库根目录执行；版本号写入 version 子命令输出
docker build -f deploy/Dockerfile \
  --build-arg VERSION=1.0.0 \
  --build-arg COMMIT=$(git rev-parse --short HEAD) \
  -t wpbot-relay:1.0.0 .
```

- 多阶段构建：`golang:1.26-alpine` 编译（`CGO_ENABLED=0`，纯 Go SQLite），运行镜像为 `alpine:3.22`。
- 运行镜像不含 shell 工具与 curl；健康检查使用二进制自带的 `wpbot-relay healthcheck`。
- 镜像内不写任何密钥、`.env` 或数据库文件；`VERSION`/`COMMIT`/`BUILD_TIME` 只作为构建参数。
- CI 工作流 `.github/workflows/docker.yml` 会在 `deploy/**` 或 `relay/**` 变更时构建镜像并执行 `version` 冒烟。

## 3. 配置与密钥

完整清单见 [配置参考](config-reference.md)。生产必需项：

| 变量 | 说明 |
|---|---|
| `APP_ENV` | 固定 `prod`；控制默认策略与风险告警 |
| `DATABASE_PATH` | 容器内固定 `/data/wpbot.db` |
| `HTTP_LISTEN_ADDR` | 容器内 `0.0.0.0:8080`（Compose 只把端口发布到 `127.0.0.1`） |
| `ENCRYPTION_KEY` 或 `ENCRYPTION_KEY_FILE` | 二选一；base64(std) 的 32 字节密钥。丢失等于站点凭据与审计数据不可恢复 |
| `LOG_LEVEL` / `LOG_FORMAT` | 建议 `info` + `json` |
| `SSRF_ALLOW_PRIVATE_NETWORKS` | 默认 `false`；仅自托管网络模式显式开启并留评审依据 |
| `AI_ENABLED` 及 `AI_*` | 需要自然语言编排时开启；关闭时只走固定命令 |
| `ILINK_SDK` | 启用真实通道时设为 `lib-x/ilink@v0.2.0`（[ADR-0009](adr/0009-ilink-sdk-selection.md)）；不启用则留空 |
| `ILINK_CREDENTIAL_REF` | 0600 凭据 JSON 路径（容器内建议 `/data/ilink/token.json`）；由 `wpbot-relay channel login` 生成 |
| `ILINK_SESSION_FILE` / `ILINK_RECONNECT_BACKOFF_MS` | 当前为保留配置，见配置参考「实现状态」 |

做法：`cp .env.example deploy/.env`，填入真实值后 `chmod 600 deploy/.env`；该文件已被 `.gitignore` 忽略，禁止提交、禁止写入镜像或 Compose 文件。

## 4. 启动（Web 安装向导）

```bash
docker compose -f deploy/docker-compose.yml up -d
docker compose -f deploy/docker-compose.yml ps     # STATUS 应为 healthy
```

首次启动时镜像的 `up` 入口会：生成加密密钥文件（`/data/secrets/encryption.key`，0600）→ 应用数据库迁移 → 启动服务并开启 `/setup` 安装向导。

在服务器上取出一次性安装令牌（不要发到聊天/工单）：

```bash
docker compose -f deploy/docker-compose.yml exec relay cat /data/setup-token
```

用 SSH 隧道在本机打开向导（管理端口只监听环回）：

```bash
ssh -L 8080:127.0.0.1:8080 <user>@<server>
# 浏览器打开 http://127.0.0.1:8080/setup
```

向导按顺序完成：粘贴安装令牌 → 创建管理员 → 注册 WordPress 站点（含真实健康检查）→ 扫码登录 iLink → 生成微信绑定码 → 完成安装（关闭向导并删除令牌文件）。

- `deploy/.env` 可选：只配 AI/iLink 等额外项时才需要；Compose 使用 `env_file: required: false`，要求 Compose ≥ 2.24。
- Compose 强制 `ENCRYPTION_KEY_FILE=/data/secrets/encryption.key`；**不要在 `deploy/.env` 同时设置 `ENCRYPTION_KEY`**（两项同时存在会拒绝启动）。若要改用内联密钥，删除 compose 中该 environment 行。
- 向导只在「没有任何用户」且一次性令牌文件存在时启用；完成后令牌文件被删除，后续管理使用 CLI 或 `/admin` 管理台。
- `/admin` 需要安装向导中设置的管理口令；生产强制 Secure Cookie，必须经 HTTPS 反向代理访问（或 SSH 隧道）。已有部署可用 `wpbot-relay admin set-password --user-id <ID>` 设置。
- 安装向导完成后，日常管理继续用 CLI（第 4.1 节以下 / 教程）。

Compose 的关键安全设置：

- `read_only: true` + `tmpfs: /tmp`：根文件系统只读，SQLite 只写数据卷。
- `cap_drop: ALL`、`no-new-privileges`、非 root 用户 `wpbot`。
- 端口只发布到 `127.0.0.1`；对外由反向代理提供 TLS 与访问控制。
- 数据卷 `wpbot-data` 由 Docker 管理；宿主机文件权限需保证只有服务账号可读（备份含凭据密文）。

## 4.1 iLink 登录与通道启停（真实通道）

**推荐：管理台操作，无需重启**

1. 登录 `/admin` → 「微信 iLink」→ 获取二维码，手机扫码确认（凭据写入 0600 文件）；
2. 点 **「启动通道」**，日志出现 `channel.adapter_started` 即开始收发；
3. 需要停机维护时点 **「停止通道」**；凭据保留，可再次启动。

**可选：环境变量自动启动**

在 `deploy/.env` 设置下列变量后重建容器；Relay 启动时会自动尝试启动通道（凭据缺失或无效只告警，不会阻止管理台上线）：

```ini
ILINK_SDK=lib-x/ilink@v0.2.0
ILINK_CREDENTIAL_REF=/data/ilink/token.json
```

**CLI 扫码（无浏览器时）**

```bash
docker compose -f deploy/docker-compose.yml run --rm \
  -e ILINK_CREDENTIAL_REF=/data/ilink/token.json relay \
  channel login --timeout 8m
```

- 凭据文件含 `bot_token`，等同账号控制权：只放数据卷、权限 0600、不提交、不写日志。
- 上游会话语义（重连、过期、重启补偿）尚未验证，见 [iLink 验证计划](ilink-validation.md)；未通过前不要把真实通道用于生产。
- 若日志出现 `session.credential_expired`（上游 errcode=-14）：重新扫码换取新 `bot_token`，再点「启动通道」；管理台会显示最近错误。进程不会因此退出。
- 群聊消息在 V1.0 不处理；媒体只透传引用，不做上传/下载。

## 4.2 插件配对（方案 A，推荐）

1. 登录 `/admin` → 「WordPress 配对」→ 生成一次性字符串（`wpbot1:...`，10 分钟、单次有效）。
2. WordPress 后台 → 设置 → WP Bot Assistant → 「连接 Relay」→ 粘贴字符串 → 连接。
3. 插件会为当前管理员创建专用 Application Password，并回调 `{Relay}/pair`；Relay 验证 `/health`、`/site` 后创建站点与成员关系，密码加密入库。
4. 成功后无需再手工 `site add`；失败时插件会撤销刚创建的应用密码，可重新生成字符串重试。

对网络的要求：WordPress 必须能访问 Relay 的 HTTPS 地址，且反向代理需把 `/pair` 转发到 Relay（可只暴露该路径）；管理接口继续只经登录态/访问控制暴露。

> 私网站点仍受 `SSRF_ALLOW_PRIVATE_NETWORKS` 约束；默认拒绝。

## 5. 健康检查与就绪

| 端点/命令 | 用途 | 失败含义 |
|---|---|---|
| `GET /healthz` | 进程存活 | 进程未启动或端口不通 |
| `GET /readyz` | `database`、`migrations`、`config` 三项 | 数据库不可用、迁移未最新或配置非法 |
| `wpbot-relay healthcheck` | 供容器 HEALTHCHECK 调用（3 秒超时） | 同上；非 200 即退出码非 0 |

启动时若迁移未最新、密钥不可用或配置非法，进程直接退出（fail closed），不会带病提供服务。

## 6. 备份与恢复

**备份**（在线一致性快照，`VACUUM INTO`，无需停服）：

```bash
# 宿主机上创建备份目录（0600，权限归运维账号）
install -d -m 700 /var/backups/wpbot

docker compose -f deploy/docker-compose.yml exec relay \
  wpbot-relay backup --to /data/backups/wpbot-$(date -u +%Y%m%dT%H%M%SZ).db

docker compose -f deploy/docker-compose.yml cp \
  relay:/data/backups/ ./backups/
```

- 目标必须是绝对路径且**不能已存在**；快照文件权限自动收紧为 `0600`。
- 备份包含站点凭据密文与审计记录：必须加密保存到独立位置，不得进仓库或工单。
- 建议每日全量 + 变更前手动备份；保留策略按 [隐私与数据保留](privacy-and-retention.md) 执行。

**恢复**（必须停服，避免半恢复状态）：

```bash
docker compose -f deploy/docker-compose.yml stop relay
# 用备份覆盖数据卷中的数据库文件（先保留现场）
docker compose -f deploy/docker-compose.yml run --rm --entrypoint sh relay -c \
  'cp /data/wpbot.db /data/wpbot.db.broken && cp /backup/restore.db /data/wpbot.db'
docker compose -f deploy/docker-compose.yml start relay
docker compose -f deploy/docker-compose.yml exec relay wpbot-relay migrate status
curl -fsS http://127.0.0.1:8080/readyz
```

恢复后必须验证：`migrate status` 无待应用/不可校验项、`/readyz` 就绪、管理员只读命令可用、最近审计记录连续。**仅有备份文件不代表可恢复**，每次发布前至少演练一次。

## 7. 升级与回滚

1. 备份数据库与 `deploy/.env`。
2. 拉取新镜像并固定版本标签（不要用 `latest`）。
3. `docker compose -f deploy/docker-compose.yml run --rm relay migrate status` 确认迁移状态，再重启。
4. 迁移只向前；**旧二进制不保证兼容新 schema**，回滚代码前必须先评估，必要时用升级前备份恢复。

```bash
docker compose -f deploy/docker-compose.yml pull
docker compose -f deploy/docker-compose.yml up -d
docker compose -f deploy/docker-compose.yml exec relay wpbot-relay version
```

## 8. 反向代理与 TLS

- 只暴露 `/healthz` 之外的业务入口（当前仅 `/dev/message` 仅限 dev 环回，不对外）。
- 反向代理必须设置请求体上限（与 `WP_MAX_BODY_BYTES` 独立）、超时与访问日志；禁止把管理端口直接暴露公网。
- 证书由代理终止；Relay 不自行提供 TLS。

## 9. 日志与排障

- 日志为 JSON，统一字段见 [可观测性](observability.md)；用 `request_id` 关联消息、审计、任务与插件请求。
- 常见问题：`/readyz` 503 看 `checks`；启动即退出看 `error_code=CFG_INVALID` 与变量名（不输出值）；备份失败看 `db.backup_failed`；发送失败看 `channel.send_failed`（含 `unknown_result`）。
- 数据库只允许通过 `backup` 命令或受控 `WP_*`/SQL 工具检查；禁止手工改表。

## 10. 发布门槛

以下全部通过才进入生产试运行（对应 [测试与验收](testing.md) P0）：

1. 迁移、启动、`/readyz`、健康检查在干净机器上按本文步骤可复现。
2. 备份 → 恢复演练成功，关键数据一致。
3. 真实 WordPress 测试站点验收通过（权限、幂等、写路径、审计）。
4. 通道验证报告达到门槛；未通过的能力不出现在发布说明。
5. 无明文凭据；镜像、仓库与日志扫描无密钥。
6. 回滚方案经演练，`migrate status` 在旧版本下可解释。
