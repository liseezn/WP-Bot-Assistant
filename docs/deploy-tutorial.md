# 从零部署教程（单机 Docker Compose）

**版本：1.0.0｜文档修订：2026-11-29｜状态：教程（未在生产环境验收）**

本教程从一台干净的 Linux 服务器开始，按顺序完成：准备密钥 → 构建镜像 → 迁移数据库 → 创建用户 → 安装插件并注册站点 → 登录 iLink → 绑定微信 → 启动与验证 → 备份。命令可直接复制；`<...>` 需要替换成自己的值。

> 这是操作教程；拓扑取舍、备份策略与发布门槛见 [部署指南](deployment.md)。当前 P0 验收尚未全部通过，**不要直接对真实用户开放**（见文末检查清单）。

## 0. 前置条件

| 项 | 要求 |
|---|---|
| 服务器 | Linux（x86_64/arm64），能出站访问 WordPress 站点、`ilinkai.weixin.qq.com` 与模型端点 |
| Docker | Docker 24+ 与 Compose v2（`docker compose version` 可用） |
| WordPress | 6.5+、PHP 8.1+、**HTTPS**（Application Password 默认要求 HTTPS） |
| 微信 | 一个具备 iLink Bot 资格的微信账号（用于扫码登录） |
| 域名/TLS | 可选；管理端点默认只监听环回，不需要公网域名 |
| 账号 | 服务器 sudo 权限；WordPress 管理员权限 |

以下命令默认在仓库根目录执行：

```bash
git clone https://github.com/liseezn/WP-Bot-Assistant.git
cd WP-Bot-Assistant
```

## 1. 准备配置与密钥

```bash
mkdir -p deploy
cp .env.example deploy/.env
chmod 600 deploy/.env

# 生成 32 字节 AES-256 密钥（base64），写入 .env
openssl rand -base64 32
```

编辑 `deploy/.env`，至少设置：

```ini
# 注意：Compose 已固定 APP_ENV=prod、DATABASE_PATH=/data/wpbot.db、
# HTTP_LISTEN_ADDR=0.0.0.0:8080（见 deploy/docker-compose.yml），无需在这里重复
ENCRYPTION_KEY=<上一步生成的 base64 字符串>
LOG_LEVEL=info
LOG_FORMAT=json

# 需要 AI 编排时再打开（先按 docs/config-reference.md 核实模型 ID）
AI_ENABLED=false

# 需要真实微信通道时再打开（见第 6 步）
ILINK_SDK=
ILINK_CREDENTIAL_REF=/data/ilink/token.json
```

注意：

- `ENCRYPTION_KEY` 丢失等于站点凭据与审计数据不可恢复，务必另行离线保存。
- `deploy/.env` 已被 `.gitignore` 忽略；不要提交、不要写进 `docker-compose.yml`。
- WordPress 与 Relay 在同一台机器且用私网地址时，默认会被 SSRF 防护拒绝（见第 4 步）；优先使用公网 HTTPS 站点。

## 2. 构建镜像

```bash
docker build -f deploy/Dockerfile \
  --build-arg VERSION=1.0.0 \
  --build-arg COMMIT=$(git rev-parse --short HEAD) \
  -t wpbot-relay:local .
```

> Compose 服务使用 `image: wpbot-relay:local`，所以这里必须打成这个 tag；升级时重建同名镜像即可。

验证镜像可用：

```bash
docker run --rm wpbot-relay:local version
```

## 3. 初始化数据库（首次必须）

```bash
docker compose -f deploy/docker-compose.yml run --rm relay migrate up
docker compose -f deploy/docker-compose.yml run --rm relay migrate status
```

预期：`migrations: applied N`，`schema_version=N expected=N`。`serve` 在迁移未最新时会拒绝启动。

## 4. 创建 Relay 用户

```bash
docker compose -f deploy/docker-compose.yml run --rm relay \
  user add --name 站长
# 输出：user_id=1 name=站长
```

后续命令里的 `--user-id 1` 都指这个 ID。

## 5. WordPress 侧准备

1. 安装插件：把本仓库的 `wp-plugin/wpbot-assistant/` 复制到 WordPress 的 `wp-content/plugins/`，在后台启用。
2. 建专用账号：新建一个只用于 Relay 的 WordPress 用户，按需要给 **Administrator**（要发布/删除）或 **Editor**（只编辑/审核）角色。不要复用个人管理员账号。
3. 生成 Application Password：后台「用户 → 个人资料 → Application Passwords」，名称填 `wpbot-relay`，复制生成的密码（只显示一次）。
4. 先手动验证插件可用：

```bash
curl -fsS -u '<wp-user>:<application-password>' \
  https://<你的站点>/wp-json/wpbot/v1/health
# 预期：{"ok":true,...,"plugin_version":"0.4.0",...}
```

若返回 404：插件未启用或固定链接/伪静态未配置；401：Application Password 无效或站点非 HTTPS。

## 6. 注册站点

用 stdin 传密码，避免把密码写进镜像、命令行历史或磁盘：

```bash
printf '%s\n' '<application-password>' | \
docker compose -f deploy/docker-compose.yml run --rm -T relay \
  site add \
  --url https://<你的站点> \
  --name 我的博客 \
  --username <wp-user> \
  --password-file - \
  --user-id 1
```

预期输出：`site_id=1 name=我的博客 url=https://... role=owner`。

- Relay 会做 HTTPS、SSRF、健康检查与能力探测；失败会直接报错并拒绝入库。
- 若站点确实在私网（例如 `https://192.168.1.10`），需要在 `deploy/.env` 增加 `SSRF_ALLOW_PRIVATE_NETWORKS=true` 并重启。这等于取消 SSRF 防线，必须写明评审依据，不要长期开启。
- 验证：`docker compose -f deploy/docker-compose.yml run --rm relay site list --user-id 1`。

## 7. 登录 iLink（真实微信通道）

> 当前 iLink 能力尚未用真实账号验收（IL-01…IL-12 NOT TESTED）。先按本步完成登录，再按 [iLink 验证计划](ilink-validation.md) 做收发测试；未验证前不要当成生产通道。

```bash
docker compose -f deploy/docker-compose.yml run --rm relay \
  channel login --credential-ref /data/ilink/token.json --timeout 8m
```

- 命令会输出 `scan_url=...` 与 `qrcode=...`：用微信扫码并确认。
- 成功后写入 `/data/ilink/token.json`（0600，位于数据卷），并输出 `credential=... permissions=0600`。
- 然后在 `deploy/.env` 设置：

```ini
ILINK_SDK=lib-x/ilink@v0.2.0
ILINK_CREDENTIAL_REF=/data/ilink/token.json
```

- 凭据失效（日志 `session.credential_expired`，上游 errcode=-14）时进程会退出：重新执行 `channel login`，再启动服务。

## 8. 启动服务

```bash
docker compose -f deploy/docker-compose.yml up -d
docker compose -f deploy/docker-compose.yml ps        # STATUS 应为 healthy
curl -fsS http://127.0.0.1:8080/readyz
```

预期：`{"status":"ready","checks":{"database":true,"migrations":true,"config":true}}`。

Compose 已内置：非 root 运行、只读根文件系统、`cap_drop: ALL`、端口只发布到 `127.0.0.1`、数据卷 `wpbot-data`。

查看日志：

```bash
docker compose -f deploy/docker-compose.yml logs -f --tail=100 relay
```

启动后应看到 `server.started`；启用通道时还会看到 `channel.adapter_started`。

## 9. 绑定微信身份

推荐用一次性绑定码（用户自助绑定，无需知道 `xxx@im.wechat`）：

```bash
# 管理员生成绑定码（明文只输出一次）
docker compose -f deploy/docker-compose.yml exec relay \
  wpbot-relay bind code --user-id 1 --ttl 600
# 输出：binding_code=ABCD-EFGH ... expires_at=...
```

在微信里给 Bot 发送：`绑定 ABCD-EFGH`。成功回复「绑定成功：站长」。

- 解绑：微信发送 `解绑`，或管理员执行 `docker compose ... exec relay wpbot-relay unbind --external-user-id <id>`。
- 绑定码一次性有效；重新生成会让旧码立即失效。

## 10. 反向代理与 HTTPS（可选）

默认不需要公网入口：管理端点只监听 `127.0.0.1`，远程运维用 SSH 隧道：

```bash
ssh -L 8080:127.0.0.1:8080 <user>@<server>
curl -fsS http://127.0.0.1:8080/readyz
```

只有在需要外部监控抓取 `/metrics` 时才考虑反向代理（先设 `METRICS_ENABLED=true`）。Caddy 示例：

```caddyfile
relay.example.com {
    reverse_proxy 127.0.0.1:8080
}
```

- 不要把 `/dev/message` 暴露到公网（该端点只在 `APP_ENV=dev` 且环回监听时注册）。
- 代理层加请求体上限、访问日志与来源限制。

## 11. 备份与恢复

**备份**（在线一致性快照，不需要停服）：

```bash
docker compose -f deploy/docker-compose.yml exec relay \
  sh -c 'mkdir -p /data/backups && wpbot-relay backup --to /data/backups/wpbot-$(date -u +%Y%m%dT%H%M%SZ).db'

mkdir -p ./backups
docker compose -f deploy/docker-compose.yml cp relay:/data/backups/. ./backups/
```

把 `./backups/` 复制到独立介质并加密保存；备份含站点凭据密文与审计记录。

**恢复**（必须停服）：

```bash
docker compose -f deploy/docker-compose.yml stop relay

docker compose -f deploy/docker-compose.yml run --rm \
  -v "$PWD/backups:/backup:ro" --user root --entrypoint sh relay \
  -c 'cp /data/wpbot.db /data/wpbot.db.broken && cp /backup/<备份文件>.db /data/wpbot.db && chown wpbot:wpbot /data/wpbot.db'

docker compose -f deploy/docker-compose.yml start relay
docker compose -f deploy/docker-compose.yml exec relay wpbot-relay migrate status
curl -fsS http://127.0.0.1:8080/readyz
```

恢复后验证：迁移状态、就绪探针、只读命令、最近审计连续。**仅有备份文件不代表可恢复**，发布前至少演练一次。

## 12. 升级与回滚

```bash
# 1) 先备份
docker compose -f deploy/docker-compose.yml exec relay \
  wpbot-relay backup --to /data/backups/wpbot-before-upgrade.db

# 2) 构建新版本（覆盖本地 tag）并检查迁移
git pull
docker build -f deploy/Dockerfile --build-arg VERSION=1.0.1 -t wpbot-relay:local .
docker compose -f deploy/docker-compose.yml run --rm relay migrate status

# 3) 切换（镜像变化时 compose 会重建容器）
docker compose -f deploy/docker-compose.yml up -d
docker compose -f deploy/docker-compose.yml exec relay wpbot-relay version
```

- 迁移只向前；旧二进制不保证兼容新 schema。回滚代码前先评估，必要时用升级前备份恢复。
- 回滚：用旧代码重新构建 `wpbot-relay:local` 并 `up -d`；若 schema 已升级且不兼容，先恢复备份。

## 13. 排障

| 现象 | 可能原因 | 处理 |
|---|---|---|
| 容器退出，日志 `CFG_INVALID` | 缺少必填配置（`ENCRYPTION_KEY`/`AI_*`/`ILINK_*`） | 对照变量名补齐 `deploy/.env`，不要用空值绕过 |
| `/readyz` 503 | 数据库不可用、迁移未最新、配置非法 | 看 `checks` 明细；先 `migrate status` |
| 容器 `unhealthy` | 服务未监听或端口不对 | 确认 `HTTP_LISTEN_ADDR=0.0.0.0:8080`；`healthcheck` 只请求环回 |
| `site add` 报 `SITE_SSRF_BLOCKED` | 站点是私网/环回地址 | 优先改公网 HTTPS；确需私网再开 `SSRF_ALLOW_PRIVATE_NETWORKS` |
| `site add` 报 `SITE_CREDENTIALS_INVALID` | Application Password 错误或站点非 HTTPS | 重新生成密码；确认 HTTPS |
| 微信消息无响应 | 通道未登录/凭据失效/未绑定 | 看 `channel.adapter_started`、`session.credential_expired`、`AUTH_PRINCIPAL_UNBOUND` |
| 高风险操作不执行 | 未回复确认码或确认过期 | 回复「确认 <码>」；过期重新发起 |
| 任务卡住 | Worker 未运行或站点不可达 | `task list` 查看状态与错误码；检查站点连通性 |

## 14. 上线前检查清单

- [ ] `ENCRYPTION_KEY` 已离线备份，`deploy/.env` 权限 0600
- [ ] `migrate status` 无待应用项；`/readyz` 三项为 true
- [ ] 站点用专用 WordPress 账号与 Application Password，最小权限
- [ ] 备份 → 恢复演练通过
- [ ] 微信端完成 只读查询 → 草稿 → 发布确认 → 评论审核 → 解绑/重绑 全链路
- [ ] iLink 验证报告 IL-01…IL-07 通过（未通过不要对真实用户开放）
- [ ] 日志无明文凭据；`SSRF_ALLOW_PRIVATE_NETWORKS` 默认关闭
- [ ] 按 [测试与验收](testing.md) 完成 P0 用例并归档证据
