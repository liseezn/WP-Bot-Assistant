# 从零部署教程（单机 Docker Compose）

**版本：1.1.0｜文档修订：2026-11-29｜状态：教程（未在生产环境验收）**

两种方式，任选其一：

- **方式 A（推荐）：Docker + Web 安装向导** —— 一条命令启动，浏览器完成管理员、站点、iLink 与绑定码配置。
- **方式 B：CLI 分步** —— 适合自动化/无浏览器环境，命令与参数更透明。
- **方式 C：1Panel** —— 面板内创建编排，模板与镜像发布见第 7 节。

> 这是操作教程；拓扑取舍、备份策略与发布门槛见 [部署指南](deployment.md)。当前 P0 验收尚未全部通过，**不要直接对真实用户开放**（见文末检查清单）。

## 0. 前置条件

| 项 | 要求 |
|---|---|
| 服务器 | Linux（x86_64/arm64），能出站访问 WordPress 站点、`ilinkai.weixin.qq.com` 与模型端点 |
| Docker | Docker 24+、Compose **2.24+**（使用 `env_file.required`） |
| WordPress | 6.5+、PHP 8.1+、**HTTPS**（Application Password 默认要求 HTTPS） |
| 微信 | 一个具备 iLink Bot 资格的微信账号（扫码登录，可选） |
| 账号 | 服务器 sudo 权限；WordPress 管理员权限 |

```bash
git clone https://github.com/liseezn/WP-Bot-Assistant.git
cd WP-Bot-Assistant
```

---

## 1. 方式 A：Docker + Web 安装向导（推荐）

### A1. 启动

```bash
docker compose -f deploy/docker-compose.yml up -d --build
docker compose -f deploy/docker-compose.yml ps      # STATUS 应为 healthy
```

首次启动会自动完成：

1. 生成加密密钥 `/data/secrets/encryption.key`（0600）；
2. 应用数据库迁移；
3. 启动服务并开启 `/setup` 安装向导（仅首次安装、只有存在一次性令牌时可用）。

`deploy/.env` 可选：只有配置 AI、iLink 等额外项时才需要（`touch deploy/.env` 或 `cp .env.example deploy/.env`）。

### A2. 打开向导

管理端口默认只监听 `127.0.0.1`，在本机用 SSH 隧道访问：

```bash
# 取一次性安装令牌（不要发到聊天、工单或截图里）
docker compose -f deploy/docker-compose.yml exec relay cat /data/setup-token

ssh -L 8080:127.0.0.1:8080 <user>@<server>
# 浏览器打开：http://127.0.0.1:8080/setup
```

### A3. 按向导顺序完成

00. **先装 WordPress 插件**：从 [Release v0.0.32](https://github.com/liseezn/WP-Bot-Assistant/releases/tag/v0.0.32) 下载 `wpbot-assistant-0.8.0.zip`，WordPress 后台 → 插件 → 安装插件 → 上传插件 → 启用；再建一个专用账号并生成 Application Password。
1. **安装令牌**：粘贴上一步的令牌；
2. **创建管理员**：填显示名与**管理台登录口令（至少 12 位）**，创建后记住 `user_id`（通常是 1）；口令用于登录 `/admin`，请妥善保存；
3. **注册 WordPress 站点**：填站点 HTTPS 地址、显示名、专用用户名、Application Password。
   Relay 会真实访问 `/health` 与 `/site`，不可达或凭据错误会直接报错且不入库；
4. **登录微信 iLink（可选）**：点「获取登录二维码」，用微信扫码确认；成功后凭据写入 `/data/ilink/token.json`（0600）；
5. **生成绑定码**：向导会给出类似 `ABCD-EFGH` 的一次性码，在微信里发 `绑定 ABCD-EFGH`；
6. **完成安装**：关闭向导并删除令牌文件，之后只能用 CLI 管理。

> 站点在私网（例如 `https://192.168.1.10`）会被 SSRF 防护拒绝。优先用公网 HTTPS；确需私网时在 `deploy/.env` 设 `SSRF_ALLOW_PRIVATE_NETWORKS=true` 后重启，并留评审依据。

### A4. 启用 iLink 通道（无需重启）

扫码只保存凭据，不会自动加载适配器。安装完成后：

1. 登录 `/admin` → 「微信 iLink」→ 获取二维码并扫码；
2. 点 **「启动通道」**，日志出现 `channel.adapter_started` 即已开始收发；
3. 维护时点 **「停止通道」**，凭据保留，可再次启动。

如需容器启动自动开通道，可在 `deploy/.env` 设置 `ILINK_SDK=lib-x/ilink@v0.2.0` 与 `ILINK_CREDENTIAL_REF=/data/ilink/token.json` 后重启容器；凭据缺失/失效只告警，不影响管理台。

iLink 能力尚未用真实账号验收（IL-01…IL-12 NOT TESTED），先按 [iLink 验证计划](ilink-validation.md) 做收发测试。

### A5. 登录管理台

安装完成后访问 `http://127.0.0.1:8080/admin`（同样建议经 1Panel 反向代理或 SSH 隧道），用显示名 + 向导里设置的口令登录。登录后可修改「运行配置」（AI、限流、确认有效期、去重、WP 超时、SSRF、轮询间隔），保存后新请求立即生效；系统项（监听地址、密钥等）仍需重启。页面上还可扫码登录/启停 iLink、生成 WP 配对字符串，以及生成微信一次性绑定码（微信提示「尚未绑定」时用）。

> 已有部署（用户通过 CLI 创建）可用 `docker compose ... exec relay wpbot-relay admin set-password --user-id 1 --password-file -` 设置口令（从 stdin 读取）。

### A6. 验证

```bash
curl -fsS http://127.0.0.1:8080/readyz
docker compose -f deploy/docker-compose.yml exec relay wpbot-relay version
```

预期 `readyz` 三项均为 true。

---

## 2. 方式 B：CLI 分步安装

适合自动化脚本或不想开浏览器的情况。以下命令都在仓库根目录执行。

### B1. 配置（可选）

```bash
mkdir -p deploy
cp .env.example deploy/.env
chmod 600 deploy/.env
openssl rand -base64 32    # 可写入 ENCRYPTION_KEY；不写则使用容器自动生成的密钥文件
```

Compose 默认强制 `ENCRYPTION_KEY_FILE=/data/secrets/encryption.key`；如果要在 `.env` 用内联 `ENCRYPTION_KEY`，先删除 `deploy/docker-compose.yml` 中的 `ENCRYPTION_KEY_FILE` environment 行。

### B2. 启动（自动迁移）

```bash
docker compose -f deploy/docker-compose.yml up -d --build
```

`up` 入口已包含迁移；如需手动检查：

```bash
docker compose -f deploy/docker-compose.yml exec relay wpbot-relay migrate status
```

### B3. 创建管理员

```bash
docker compose -f deploy/docker-compose.yml exec relay wpbot-relay user add --name 站长
# 输出：user_id=1 name=站长
```

### B4. 注册 WordPress 站点

```bash
printf '%s\n' '<application-password>' | \
docker compose -f deploy/docker-compose.yml exec -T relay \
  wpbot-relay site add \
  --url https://<你的站点> \
  --name 我的博客 \
  --username <wp-user> \
  --password-file - \
  --user-id 1 \
  --route-secret <插件设置页里的10位随机码>
```

成功输出 `site_id=...`；Relay 会先验证 `/health` 与 `/site`，失败不入库。

### B5. 登录 iLink（可选）

```bash
docker compose -f deploy/docker-compose.yml exec relay \
  channel login --credential-ref /data/ilink/token.json --timeout 8m
```

按输出 `scan_url` 扫码；成功后到 `/admin` 点「启动通道」，或按需设置 `ILINK_SDK` 让容器启动时自动开启。

### B6. 绑定微信

```bash
docker compose -f deploy/docker-compose.yml exec relay \
  wpbot-relay bind code --user-id 1 --ttl 600
# 输出：binding_code=ABCD-EFGH ...
```

在微信里发：`绑定 ABCD-EFGH`。解绑在微信里发 `解绑`，或管理员执行 `wpbot-relay unbind --external-user-id <id>`。

---

## 3. 安装后：备份与恢复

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

恢复后验证：迁移状态、就绪探针、只读命令、最近审计连续。**仅有备份文件不代表可恢复**。

## 4. 升级与回滚

```bash
# 1) 备份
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

- 迁移只向前；旧二进制不保证兼容新 schema。回滚前先评估，必要时用升级前备份恢复。
- 回滚：用旧代码重建 `wpbot-relay:local` 并 `up -d`；schema 已升级且不兼容时先恢复备份。

## 5. 排障

| 现象 | 可能原因 | 处理 |
|---|---|---|
| 容器退出，日志 `CFG_INVALID` | 必填配置缺失/冲突（如同时设了 `ENCRYPTION_KEY` 与 `ENCRYPTION_KEY_FILE`） | 按变量名修正 `.env` 或删除 compose 中的密钥文件行 |
| `/readyz` 503 | 数据库不可用、迁移未最新、配置非法 | 看 `checks` 明细；`migrate status` |
| 容器 `unhealthy` | 服务未监听或端口不对 | 确认容器内 `HTTP_LISTEN_ADDR=0.0.0.0:8080` |
| 打开 `/setup` 404/410 | 已创建过用户或令牌文件被删 | 用 CLI 管理；确需重新安装请先备份并清空数据库 |
| `/setup` 401 | 安装令牌不对 | 重新 `cat /data/setup-token` |
| `site add`/向导报 `SITE_SSRF_BLOCKED` | 站点是私网/环回地址 | 优先公网 HTTPS；确需私网再开 SSRF 私网开关 |
| `site add` 报 `SITE_CREDENTIALS_INVALID` | Application Password 错误或站点非 HTTPS | 重新生成密码；确认 HTTPS |
| 微信消息无响应 | 通道未登录/凭据失效/未绑定 | 看 `channel.adapter_started`、`session.credential_expired`、`AUTH_PRINCIPAL_UNBOUND` |
| 高风险操作不执行 | 未回复确认码或确认过期 | 回复「确认 <码>」；过期重新发起 |

## 6. 1Panel 面板部署（可选）

1Panel 用户可以直接用编排模板：[deploy/1panel/docker-compose.yml](../deploy/1panel/docker-compose.yml)（详细说明见 [1Panel README](../deploy/1panel/README.md)）。

1. **拿到镜像**（二选一）
   - 预构建：CI 会发布 `ghcr.io/liseezn/wpbot-relay:latest`（amd64 + arm64）；首次使用前到 GitHub → Packages 把该包设为 public，或在 1Panel「容器 → 仓库」添加 GHCR 凭据。
   - 本地构建：
     ```bash
     git clone https://github.com/liseezn/WP-Bot-Assistant.git /opt/wpbot-assistant
     cd /opt/wpbot-assistant
     docker build -f deploy/Dockerfile --build-arg VERSION=local -t wpbot-relay:local .
     ```
     然后把模板里的 `image:` 改为 `wpbot-relay:local`。
2. 1Panel → **容器 → 编排 → 创建编排**，粘贴模板，按需在项目 `.env` 填 `HTTP_PORT`（默认 18080）、`TZ`、`AI_*`、`ILINK_*`。
3. 启动后取安装令牌：
   ```bash
   docker exec wpbot-relay cat /data/setup-token
   ```
4. 访问 `/setup`（默认只绑定 `127.0.0.1`）：
   - 推荐用 1Panel 「网站 → 反向代理」指向 `http://127.0.0.1:18080`，开启 HTTPS 与访问密码；
   - 或 SSH 隧道：`ssh -L 18080:127.0.0.1:18080 user@server`，浏览器打开 `http://127.0.0.1:18080/setup`。
5. 向导完成后，日常管理用 `docker exec wpbot-relay wpbot-relay ...`（如 `task list`、`bind code`）。

> 不要直接把 `0.0.0.0:18080` 暴露公网；如确需，必须先在 1Panel 防火墙与反向代理上做来源限制与访问认证。

## 7. 上线前检查清单

- [ ] 密钥文件已离线备份（`/data/secrets/encryption.key`），`deploy/.env` 权限 0600
- [ ] `migrate status` 无待应用项；`/readyz` 三项为 true
- [ ] 站点用专用 WordPress 账号与 Application Password，最小权限
- [ ] 备份 → 恢复演练通过
- [ ] 微信端完成 只读查询 → 草稿 → 发布确认 → 评论审核 → 解绑/重绑 全链路
- [ ] iLink 验证报告 IL-01…IL-07 通过（未通过不要对真实用户开放）
- [ ] 安装向导已关闭、`/data/setup-token` 已删除
- [ ] 日志无明文凭据；`SSRF_ALLOW_PRIVATE_NETWORKS` 默认关闭
- [ ] 按 [测试与验收](testing.md) 完成 P0 用例并归档证据
