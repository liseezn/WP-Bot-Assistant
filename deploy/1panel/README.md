# 1Panel 部署说明

**版本：1.0.0｜文档修订：2026-11-29｜状态：可用（未在生产环境验收）**

两种方式任选：1Panel 编排（推荐）或 1Panel 主机终端直接跑仓库里的 Compose。

## 方式 A：1Panel「编排」

1. **准备镜像**（二选一）
   - 预构建：镜像由 CI 发布到 `ghcr.io/liseezn/wpbot-relay`（`latest` 或版本 tag）。首次使用前到 GitHub → Packages 把该包设为 **public**，或在 1Panel「容器 → 仓库」里添加 GHCR 凭据。
   - 本地构建：1Panel 主机终端执行
     ```bash
     git clone https://github.com/liseezn/WP-Bot-Assistant.git /opt/wpbot-assistant
     cd /opt/wpbot-assistant
     docker build -f deploy/Dockerfile --build-arg VERSION=local -t wpbot-relay:local .
     ```
     然后把模板里的 `image:` 改为 `wpbot-relay:local`。
2. 1Panel → **容器 → 编排 → 创建编排**，粘贴 [docker-compose.yml](docker-compose.yml)，在项目的 `.env` 里按需填写端口、时区、AI/iLink 参数。
3. 启动后看状态：应出现 `wpbot-relay` 容器且 `healthy`。
4. 取安装令牌并打开向导：
   ```bash
   # 1Panel 主机终端
   docker exec wpbot-relay cat /data/setup-token
   # 方式一：SSH 隧道（最安全）
   ssh -L 18080:127.0.0.1:18080 user@server
   # 方式二：1Panel 网站 → 反向代理到 http://127.0.0.1:18080，并开启访问密码
   # 浏览器打开 http://127.0.0.1:18080/setup
   ```
5. 向导内完成：管理员 → WordPress 站点 → iLink 扫码 → 绑定码 → 完成安装（自动删除令牌）。

## 方式 B：主机终端直接跑仓库 Compose

```bash
git clone https://github.com/liseezn/WP-Bot-Assistant.git /opt/wpbot-assistant
cd /opt/wpbot-assistant
docker compose -f deploy/docker-compose.yml up -d --build
```

之后同样用 `/data/setup-token` + `/setup` 完成安装。两条命令适合放进 1Panel 的「计划任务」或一次性执行。

## 常见配置

| 需求 | 做法 |
|---|---|
| 对外访问 | 用 1Panel 网站反向代理到 `127.0.0.1:18080`，开启 HTTPS 与访问密码；不要直接把管理端口暴露公网 |
| 插件配对 | 让 WordPress 能访问 `https://<relay域名>/pair`；1Panel 反向代理可只放行 `/pair`，管理接口继续走登录态/访问控制 |
| 微信通道 | `.env` 设 `ILINK_SDK=lib-x/ilink@v0.2.0`、`ILINK_CREDENTIAL_REF=/data/ilink/token.json`，向导/CLI 扫码后重启容器 |
| AI 编排 | `.env` 设 `AI_ENABLED=true` 及 `AI_PROVIDER/AI_API_KEY/AI_MODEL`（模型 ID 先用官方文档核实） |
| 私网站点 | `SSRF_ALLOW_PRIVATE_NETWORKS=true` 并留评审依据；默认拒绝私网 |
| 备份 | `docker exec wpbot-relay sh -c 'mkdir -p /data/backups && wpbot-relay backup --to /data/backups/wpbot-$(date -u +%Y%m%dT%H%M%SZ).db'`，再 `docker cp` 出来 |
| 数据 | 命名卷 `wpbot-data`；升级/迁移前先备份 |

## 排障

- 容器退出且日志 `CFG_INVALID`：检查是否同时设置了 `ENCRYPTION_KEY` 与 `ENCRYPTION_KEY_FILE`（本模板只用文件密钥）。
- `/setup` 404/410：已创建过用户或令牌已删除；只能 CLI 管理。
- 微信消息无响应：看 `channel.adapter_started`、`session.credential_expired`、`AUTH_PRINCIPAL_UNBOUND`。
- 镜像拉取失败：确认包可见性/GHCR 凭据，或改用本地构建。
