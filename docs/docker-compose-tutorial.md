# Docker Compose 编排部署教程

**版本：0.0.2｜文档修订：2026-11-29｜状态：教程（未在生产环境验收）**

本文只讲用 **Docker Compose 编排**把 Relay 跑起来（仓库自带 Compose 或 1Panel 面板编排），并按最短路径完成安装、配对与备份。架构与取舍见 [部署指南](deployment.md)；变量全集见 [配置参考](config-reference.md)。

> 这是预发布软件：真实 WordPress、iLink 与模型均未验收，许可证未定。**不要直接对真实用户开放**。

## 1. 前置条件

| 项 | 要求 |
|---|---|
| 主机 | Linux（amd64/arm64），Docker 24+，Compose **2.24+**（使用 `env_file.required`） |
| 网络 | 主机能出站访问 WordPress、`ilinkai.weixin.qq.com` 与模型端点 |
| WordPress | 6.5+、PHP 8.1+、**HTTPS**；装好插件（见第 3 步） |
| 微信 | 一个具备 iLink Bot 资格的微信账号（可选） |

```bash
git clone https://github.com/liseezn/WP-Bot-Assistant.git
cd WP-Bot-Assistant
```

## 2. 选择编排方式

| 方式 | 镜像来源 | 适合 |
|---|---|---|
| A. 仓库 Compose（`deploy/docker-compose.yml`） | 本机构建 `wpbot-relay:local` | 已有源码、想改代码/离线 |
| B. 1Panel 等面板编排（`deploy/1panel/docker-compose.yml`） | GHCR 预构建 | 纯面板操作、不想登录 SSH 构建 |

两种方式的容器参数一致：只读根文件系统、`cap_drop: ALL`、`no-new-privileges`、内置健康检查、数据卷挂载 `/data`。

## 3. 安装 WordPress 插件

从 Release 下载插件 zip（示例为 v0.0.4）：

- https://github.com/liseezn/WP-Bot-Assistant/releases/tag/v0.0.43
- 文件：`wpbot-assistant-0.5.0.zip`

WordPress 后台 → 插件 → 安装插件 → 上传插件 → 启用。若要用配对自动创建应用密码，**此时不用手工建密码**；否则先创建专用账号并生成 Application Password。

## 4. 方式 A：仓库 Compose

### 4.1 可选配置

`deploy/.env` 不存在也能启动；需要 AI/iLink 时再创建（权限 0600）：

```bash
mkdir -p deploy
cp .env.example deploy/.env
chmod 600 deploy/.env
# 按需填写 AI_*/ILINK_*；不要同时设置 ENCRYPTION_KEY 与 ENCRYPTION_KEY_FILE
```

### 4.2 启动

```bash
docker compose -f deploy/docker-compose.yml up -d --build
docker compose -f deploy/docker-compose.yml ps      # 期望 healthy
```

容器入口是 `up`：首次启动自动生成密钥文件（`/data/secrets/encryption.key`，0600）→ 应用迁移 → 启动服务 → 开启 `/setup` 安装向导。

### 4.3 取安装令牌并打开向导

```bash
docker compose -f deploy/docker-compose.yml exec relay cat /data/setup-token
```

服务只绑定 `127.0.0.1:8080`，用 SSH 隧道：

```bash
ssh -L 8080:127.0.0.1:8080 <user>@<server>
# 浏览器打开 http://127.0.0.1:8080/setup
```

### 4.4 向导内完成

1. 粘贴安装令牌；
2. 创建管理员（显示名 + **至少 12 位**管理台口令）；
3. 注册站点：填 HTTPS 地址、专用用户名、Application Password（Relay 会真实访问 `/health` 与 `/site`，失败不入库）；
4. 可选：iLink 扫码（也可稍后在 `/admin` 做）；
5. 生成微信绑定码，在微信里发 `绑定 <码>`；
6. 完成安装（删除令牌、关闭向导）。

## 5. 方式 B：1Panel 编排

1. 拉取镜像：`ghcr.io/liseezn/wpbot-relay:0.0.43`（或 `:latest`）。首次使用前到 GitHub → Packages 把该包设为 **public**，或在 1Panel「容器 → 仓库」配置 GHCR 凭据（否则 401）。
2. 1Panel → **容器 → 编排 → 创建编排**，粘贴 [deploy/1panel/docker-compose.yml](../deploy/1panel/docker-compose.yml) 全文。
3. 在编排项目 `.env` 填写：

```ini
IMAGE_TAG=0.0.43
HTTP_PORT=18080
BIND_ADDR=127.0.0.1
TZ=Asia/Shanghai
# 需要微信通道时：
ILINK_SDK=lib-x/ilink@v0.2.0
ILINK_CREDENTIAL_REF=/data/ilink/token.json
# 需要 AI 时：
AI_ENABLED=true
AI_PROVIDER=deepseek
AI_API_KEY=...
AI_MODEL=...
```

4. 启动后容器名默认 `wpbot-relay`，取令牌：

```bash
docker exec wpbot-relay cat /data/setup-token
```

5. 用 SSH 隧道访问 `http://127.0.0.1:18080/setup`（或按第 7 节配反向代理后走 HTTPS）。

> 不要把 `BIND_ADDR=0.0.0.0` 直接暴露公网；确需对外请先做反向代理、HTTPS 与访问控制。

## 6. 管理台与插件配对

安装完成后登录 `http://127.0.0.1:8080/admin`（或反代域名 `/admin`）：

- **运行配置**：AI、限流、确认有效期、去重、WP 超时、SSRF、轮询间隔，保存即生效；监听地址/密钥等仍需重启。
- **iLink**：获取二维码、轮询扫码、查看凭据与通道状态。
- **WordPress 配对**：生成 `wpbot1:...` 一次性字符串（10 分钟、单次有效）。
- **微信绑定**：生成一次性绑定码，在微信里发「绑定 XXXX-XXXX」；默认绑定当前管理员。
- **站点列表**：已注册站点与状态，可做健康检查/停用；**最近任务 / 审计** 可查运行记录。
- **最近消息耗时**：定位回复慢；**测试 AI 连接**：验证模型配置。

插件侧：WordPress 后台 → 设置 → WP Bot Assistant → 「连接 Relay」→ 粘贴字符串 → 连接。插件会自动创建专用 Application Password 并回调 `{Relay}/pair`；Relay 校验通过后站点入库，密码加密保存。失败时插件会撤销刚创建的密码。

对网络的要求：WordPress 必须能访问 Relay 的 HTTPS `/pair`。反向代理可只放行 `/pair`，`/admin` 与 `/setup` 继续走访问控制。

## 7. 反向代理与 HTTPS（1Panel 示例）

1. 1Panel → 网站 → 创建站点（绑定域名）→ 开启 HTTPS；
2. 反向代理目标：`http://127.0.0.1:18080`（方式 A 为 `127.0.0.1:8080`）；
3. 建议配置：
   - 只代理 `/admin`、`/setup`、`/pair`、`/healthz`、`/readyz`；
   - `/admin`、`/setup` 加访问密码/来源 IP 限制；
   - `/pair` 允许 WordPress 来源访问，保留 `X-Forwarded-Proto: https`；
4. 验证：`curl -fsS https://<域名>/readyz` 返回 `status: ready`。

若仅用 SSH 隧道，可跳过本节。

## 8. 启用 iLink 通道（管理台点一下，无需重启）

1. 登录 `/admin` → 「微信 iLink」→ 获取二维码并用手机扫码；
2. 点 **「启动通道」**；日志出现 `channel.adapter_started` 即开始收发；
3. 维护时点 **「停止通道」**，凭据保留，可随时再启动。

如果希望容器启动时自动开启通道，可在 `deploy/.env`（或 1Panel 编排 `.env`）设置：

```ini
ILINK_SDK=lib-x/ilink@v0.2.0
ILINK_CREDENTIAL_REF=/data/ilink/token.json
```

然后 `docker compose -f deploy/docker-compose.yml up -d`。凭据无效/缺失时只会告警，不影响管理台启动。

## 9. 备份、恢复与升级

**备份**（在线一致性快照）：

```bash
docker compose -f deploy/docker-compose.yml exec relay \
  sh -c 'mkdir -p /data/backups && wpbot-relay backup --to /data/backups/wpbot-$(date -u +%Y%m%dT%H%M%SZ).db'
```

把备份复制到独立介质，并**离线保存 `/data/secrets/encryption.key`**；丢失密钥将无法解密站点凭据。

**恢复**（停服后替换 DB，见 [部署指南](deployment.md) 第 6 节；务必先验证备份可恢复）。

**升级**：

```bash
# 1) 先备份
docker compose -f deploy/docker-compose.yml exec relay \
  wpbot-relay backup --to /data/backups/wpbot-before-upgrade.db
# 2) 拉取新代码/新镜像
git pull
docker compose -f deploy/docker-compose.yml up -d --build
# 3) 检查迁移与就绪
docker compose -f deploy/docker-compose.yml exec relay wpbot-relay migrate status
curl -fsS http://127.0.0.1:8080/readyz
```

迁移只向前；旧二进制不保证兼容新 schema，回滚前先评估，必要时用升级前备份恢复。

## 10. 排障

| 现象 | 可能原因 | 处理 |
|---|---|---|
| 容器不断重启 | 配置冲突（同时设 `ENCRYPTION_KEY` 与 `ENCRYPTION_KEY_FILE`）或数据库不可写 | 看 `docker compose logs relay`，修正 `.env` |
| `unhealthy` | 服务未监听/端口不对 | 确认容器内 `HTTP_LISTEN_ADDR=0.0.0.0:8080` |
| `/setup` 404/410 | 已创建过用户或令牌被删 | 用 `/admin` 登录或 CLI 管理 |
| `/setup` 401 | 安装令牌错误 | 重新 `cat /data/setup-token` |
| 插件连接 Relay 失败 | WordPress 访问不到 `/pair`、证书问题或配对码过期 | 检查反向代理与有效期，重新生成字符串 |
| 配对报 `PAIRING_CODE_INVALID` | 已使用/过期/被新码撤销 | 在管理台重新生成 |
| 配对报 `SITE_SSRF_BLOCKED` | 站点是私网/环回 | 优先公网 HTTPS；确需私网再开 `SSRF_ALLOW_PRIVATE_NETWORKS` |
| 微信消息无响应 | 通道未登录/未启用/未绑定 | 查 `channel.adapter_started`、`session.credential_expired`、`AUTH_PRINCIPAL_UNBOUND` |

## 11. 上线前检查清单

- [ ] 密钥文件已离线备份；`deploy/.env`/编排 `.env` 权限 0600
- [ ] `migrate status` 无待应用项，`/readyz` 三项为 true
- [ ] 站点使用专用账号 + Application Password（最小权限）
- [ ] 插件配对流程在真实站点跑通（失败时确认应用密码已撤销）
- [ ] 微信端走通只读 → 草稿 → 发布确认 → 评论审核 → 解绑/重绑
- [ ] 备份 → 恢复演练通过
- [ ] 管理台/安装向导未直接暴露公网；`/pair` 仅对 WordPress 来源开放
- [ ] 安装完成后 `/data/setup-token` 已删除
- [ ] iLink IL-01…IL-07 通过后再对真实用户开放（见 [iLink 验证计划](ilink-validation.md)）

## 12. 已知限制

- 真实 WordPress、iLink、模型联调与生产演练均未执行。
- 插件配对、iLink 二维码、热更新配置是 0.0.2 新增能力，尚未在真实环境验收。
- GHCR 包默认可能为私有；拉取失败先检查可见性/凭据。
- 许可证待 Owner 决策，当前按「保留所有权利」预发布。
