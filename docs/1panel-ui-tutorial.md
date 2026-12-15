# 1Panel 界面操作部署教程（Docker Compose 编排）

**版本：0.0.2｜文档修订：2026-11-30｜状态：教程（未在生产环境验收）**

本文按 **1Panel 可视化界面**一步步操作，不要求记命令：拉镜像 → 建编排 → 启动 → 反向代理 → 安装向导 → 插件配对。命令只出现在“容器终端”里复制粘贴。

> 1Panel v1/v2 的菜单名称可能略有差异；本文以「容器 → 编排」「网站 → 反向代理/密码访问」为准（官方文档：[编排](https://1panel.pro/docs/v2/user_manual/containers/composes/)、[网站配置](https://1panel.pro/docs/v2/user_manual/websites/website_config_basic/)）。仍是预发布：真实 WordPress/iLink/模型未验收，许可证未定。

## 1. 前置检查

1. 登录 1Panel，左侧菜单能看到 **容器** 与 **网站**。
2. 若「网站」提示未安装 OpenResty，按提示点安装（只用于后面的 HTTPS 反向代理，可选）。
3. 准备一个域名并解析到服务器（可选；没有域名可用 SSH 隧道，见第 6 节）。
4. 在 WordPress 后台装好插件：从 Release v0.0.72 下载 `wpbot-assistant-0.5.0.zip` → 插件 → 安装插件 → 上传插件 → 启用。

## 2. 拉取镜像（容器 → 镜像）

1. 左侧 **容器 → 镜像**。
2. 点 **拉取镜像**，镜像名填：

```text
ghcr.io/liseezn/wpbot-relay:1.0.10
```

3. 点 **确认**，等待状态变为“成功”。

> 若提示 401/无权限：GitHub 的 `wpbot-relay` 包默认可能是私有的。二选一：
> - 到 GitHub → Packages → `wpbot-relay` → Package settings 把可见性改为 **Public**；
> - 或 1Panel → **容器 → 仓库 → 创建仓库**：类型 GHCR、地址 `ghcr.io`、用户名 GitHub 用户名、密码填有 `read:packages` 的 PAT，然后重新拉取。

## 3. 创建编排（容器 → 编排）

1. 左侧 **容器 → 编排**，点 **创建编排**。
2. 名称填 `wpbot-relay`，来源选 **编辑**（默认）。
3. 把下面内容整段粘贴进编辑器（与 [deploy/1panel/docker-compose.ui.yml](../deploy/1panel/docker-compose.ui.yml) 相同）：

```yaml
services:
  relay:
    image: ghcr.io/liseezn/wpbot-relay:1.0.10
    container_name: wpbot-relay
    restart: unless-stopped
    environment:
      APP_ENV: prod
      LOG_FORMAT: json
      HTTP_LISTEN_ADDR: 0.0.0.0:8080
      DATABASE_PATH: /data/wpbot.db
      ENCRYPTION_KEY_FILE: /data/secrets/encryption.key
      TZ: Asia/Shanghai
    ports:
      - "127.0.0.1:18080:8080"
    volumes:
      - wpbot-data:/data
    read_only: true
    tmpfs:
      - /tmp:size=16m,mode=1777
    cap_drop:
      - ALL
    security_opt:
      - no-new-privileges:true
    healthcheck:
      test: ["CMD", "/usr/local/bin/wpbot-relay", "healthcheck"]
      interval: 30s
      timeout: 5s
      start_period: 15s
      retries: 3

volumes:
  wpbot-data:
    name: wpbot-data
```

4. 点 **确认**。列表状态应为“运行中”，容器 `wpbot-relay` 健康状态为 `healthy`（首次启动会先迁移，等 10–30 秒）。

> 只想用 SSH 隧道访问时，保持 `127.0.0.1:18080:8080` 不变；要直连公网再改成 `0.0.0.0:18080:8080`，但不建议。

## 4. 取安装令牌（编排 → 容器终端）

1. **容器 → 编排** → 点击 `wpbot-relay` 名称进入详情。
2. 找到容器行 → **终端**（或 容器 → 容器 → `wpbot-relay` → 终端）。
3. 在终端执行：

```bash
cat /data/setup-token
```

复制输出的一串令牌（48 位十六进制），下一步用。令牌不要发到聊天/工单。

## 5. 反向代理与访问控制（网站）

没有域名/不想配 HTTPS 可跳到第 6 节用 SSH 隧道。

1. 左侧 **网站 → 创建网站** → 选 **反向代理**。
2. 主域名填 `relay.example.com`（你的域名），代理地址填 `http://127.0.0.1:18080`，点 **确认**。
3. 进入该网站 → **HTTPS** → 申请/导入证书并开启 HTTPS。
4. **访问控制（重要）**：
   - 网站 → **密码访问**：为 `/admin`、`/setup` 添加密码（或全局密码）；
   - **不要**给 `/pair` 加密码：WordPress 插件要能匿名 POST 它；如担心滥用，可用 1Panel 防火墙/IP 白名单限制来源；
   - 至少保留路径：`/pair`、`/admin`、`/setup`、`/healthz`、`/readyz`。
5. 验证：浏览器打开 `https://relay.example.com/readyz`，应返回 `"status":"ready"`。

> 反向代理默认会把所有路径转发到后端；如果你只想要最小暴露，可在「反向代理 → 编辑」里用 location 只放行上述路径，其余返回 404。

## 6. 打开安装向导（/setup）

**有域名**：浏览器打开 `https://relay.example.com/setup`，输入第 4 步的令牌。

**无域名（SSH 隧道）**：

```bash
ssh -L 18080:127.0.0.1:18080 <user>@<server>
```

浏览器打开 `http://127.0.0.1:18080/setup`。

按向导完成：

1. 粘贴安装令牌；
2. 创建管理员：显示名 + **至少 12 位**管理台口令（用于 `/admin`，务必保存）；
3. 注册站点：填 WordPress HTTPS 地址、专用用户名、Application Password（Relay 会真实访问 `/health`/`/site`，失败不入库）；
4. 可选：iLink 扫码（也可以稍后在 `/admin` 做）；
5. 生成微信绑定码：在微信里发 `绑定 <码>`；
6. 完成安装（自动删除安装令牌、关闭向导）。

## 7. 管理台（/admin）

浏览器打开 `https://relay.example.com/admin`（或隧道 `http://127.0.0.1:18080/admin`），用第 6 步口令登录：

- **系统信息**：Relay 版本、Go 版本、运行时长、数据库 schema 版本、AI 模型与限流参数、各站点 WordPress/插件版本；接口 `GET /admin/api/system`，用于升级前后核对。
- **系统设置**：AI、限流、确认有效期、去重、WP 超时、SSRF、轮询间隔；保存后新请求立即生效（监听地址/密钥等需重启）。
- **微信 iLink**：获取二维码 → 手机扫码 → 轮询成功；凭据写入 `/data/ilink/token.json`（0600）。
- **站点配对**：生成 `wpbot1:...` 字符串（10 分钟、单次有效）。
- **微信绑定**：生成一次性绑定码（默认绑定当前管理员），在微信里发「绑定 XXXX-XXXX」；微信提示「尚未绑定」时用这里。
- **WordPress 站点**：查看已注册站点、状态、插件版本与最近检查时间；可点「检查」做真实健康检查、「编辑」改名称/备注、「停用/启用」或「删除」。
- **最近任务 / 最近审计**：查看任务状态、尝试次数与审计事件；失败/取消/待对账任务可点「重试」重新入队。
- **用户 / 身份**：查看用户与已绑定微信身份，可一键「解绑」；用户列表可开启「自动确认」（该用户高风险操作不再要求确认码，默认关闭）。
- **最近消息耗时**：最新 20 条处理的 `duration_ms`，用于定位“回复慢”卡在模型还是 WordPress。
- **日志**：实时查看 Relay 最近 200 条日志（含 `channel.sent` 的 `message_id`），每 3 秒刷新；右上角「引用诊断」可导出最近 20 条入站引用结构（JSON）。
- **通道**：会话过期后显示红色横幅「会话已过期，需要重新扫码」，提示先扫码再启动，避免用旧凭据空转。
- **测试 AI 连接**：系统设置里点「测试 AI 连接」，验证 Key/端点/模型并显示耗时与错误。

> 启用微信通道：扫码成功后点 **「启动通道」** 即可，无需重建编排；维护时点「停止通道」。凭据文件存在时容器重启会自动恢复通道；也可在编排 `environment` 显式设置
> `ILINK_SDK: lib-x/ilink@v0.2.0` 与 `ILINK_CREDENTIAL_REF: /data/ilink/token.json`。

## 8. 插件连接 Relay（WordPress 界面）

1. WordPress 后台 → **设置 → WP Bot Assistant**。
2. 把管理台生成的 `wpbot1:` 字符串粘贴到「连接 Relay」文本框 → 点 **连接 Relay**。
3. 成功后页面显示 Relay 地址与站点 ID；插件会自动创建专用 Application Password 并回调 `https://relay.example.com/pair`，密码不会回显。
4. 若失败：先确认 WordPress 能访问 `/pair`（防火墙/反向代理），再确认字符串未过期；失败时插件会撤销刚创建的应用密码，重新生成字符串重试即可。

## 9. 备份（1Panel 计划任务）

1. 左侧 **计划任务 → 创建任务**，类型选 **Shell 脚本**，周期按需（如每天 03:00）。
2. 脚本内容：

```bash
set -e
docker exec wpbot-relay sh -c 'mkdir -p /data/backups && wpbot-relay backup --to /data/backups/wpbot-$(date -u +%Y%m%dT%H%M%SZ).db'
mkdir -p /opt/wpbot-backups
docker cp wpbot-relay:/data/backups/. /opt/wpbot-backups/
find /opt/wpbot-backups -name '*.db' -mtime +14 -delete
```

3. 手动执行一次确认任务成功；把 `/opt/wpbot-backups` 再同步到独立介质。

> **必须单独备份加密密钥**：编排 → 终端执行 `cat /data/secrets/encryption.key`，离线保存。丢失后站点凭据无法解密。

## 10. 升级与重建（界面）

1. 先按第 9 节备份。
2. **容器 → 镜像 → 拉取镜像**：`ghcr.io/liseezn/wpbot-relay:1.0.10`（换成新版本号）。
3. **容器 → 编排 → wpbot-relay → 编辑**：把 `image:` 的版本号改掉 → 保存。
4. 编排详情点 **重建/启动**（不同版本按钮名可能是“重新部署”）；等 healthy。
5. 编排 → 终端执行 `wpbot-relay migrate status` 与 `curl -fsS http://127.0.0.1:8080/readyz` 确认。

迁移只向前；回滚前先评估 schema 兼容性，必要时用升级前备份恢复。

## 11. 界面排障对照

| 界面现象 | 处理 |
|---|---|
| 编排创建失败/一直“创建中” | 看编排详情的事件/日志；常见是镜像拉取失败或端口占用 |
| 镜像拉取 401 | 包私有 → 改 public 或 容器 → 仓库 配 GHCR 凭据 |
| 容器 `unhealthy` | 看容器日志；确认 `HTTP_LISTEN_ADDR=0.0.0.0:8080`、`ENCRYPTION_KEY_FILE` 未与内联密钥冲突 |
| 网站 502 | 反向代理目标写成 `http://127.0.0.1:18080`；确认编排“运行中” |
| `/setup` 410 | 已创建过用户/令牌已删；改用 `/admin` 或 CLI |
| 插件连接失败 | `/pair` 被密码访问拦截、域名不通、证书过期、字符串过期 |
| 配对报 `SITE_SSRF_BLOCKED` | 站点是私网/环回；优先公网 HTTPS，确需私网再开 `SSRF_ALLOW_PRIVATE_NETWORKS` |
| 二维码区域空白 | 二维码由 Relay 本地渲染，确认反向代理放行 `/admin/api/ilink/qr`（或 `/setup/api/ilink/qr`）；也可点“在微信页面打开” |
| 微信无响应 | 未启用 `ILINK_SDK`、未登录（管理台扫码）、未绑定；看日志事件 |

## 12. 上线前检查清单

- [ ] 编排与容器状态“运行中/healthy”；`/readyz` 三项为 true
- [ ] 密钥文件已离线备份，`/data/setup-token` 已删除
- [ ] `/admin`、`/setup` 有密码或来源限制；`/pair` 仅对 WordPress 来源开放
- [ ] 插件配对在真实站点跑通，失败时可撤销应用密码
- [ ] 微信端走通只读 → 草稿 → 发布确认 → 评论审核 → 解绑/重绑
- [ ] 备份任务实际执行成功，并做过一次恢复演练
- [ ] iLink IL-01…IL-07 通过后再对真实用户开放
