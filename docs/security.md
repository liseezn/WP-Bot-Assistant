# 安全设计

**版本：1.0.0｜文档修订：2026-11-29｜状态：设计基线**

## 原则

- 默认拒绝，显式授权。
- 最小权限，凭据不进入模型上下文。
- 确认由服务端状态机管理。
- 所有输入进行 schema、长度和类型校验。
- 所有外部副作用可审计、可去重、可追踪。

## 威胁与控制

| 威胁 | 控制措施 |
|---|---|
| 微信身份被冒用 | 一次性绑定、撤销机制、敏感操作确认 |
| Prompt Injection | 模型输出不可信、工具白名单、服务端授权 |
| 凭据泄漏 | Secret 注入、日志脱敏、禁止传入模型 |
| 重复消息重复发布 | 消息去重、业务幂等键 |
| 跨站点误操作 | 每次操作校验 site_id 与对象归属 |
| SSRF | URL 白名单、DNS/IP 校验、限制重定向 |
| WordPress 权限过大 | 专用低权限用户、capability 二次检查 |
| Webhook 重放 | HMAC、时间戳、nonce、唯一事件 ID |

## 管理台（/admin）

- 登录口令使用 PBKDF2-SHA256（默认 60 万次迭代）+ 随机盐，数据库不存明文；改密后强制所有旧会话下线。
- 会话 Cookie 为 HttpOnly + SameSite=Strict；生产（`APP_ENV=prod`）自动加 Secure，必须经 HTTPS 反向代理访问。
- 所有写接口要求 `X-CSRF-Token`（与会话绑定、常量时间比较）；登录失败按来源 IP + 显示名限流。
- 服务端不信任 `X-Forwarded-For` 做限流键，避免伪造绕过。
- 管理台与安装向导一样只应通过环回或受保护的反向代理访问；不要把管理端口直接暴露公网。
- 热更新配置存 `app_settings`：敏感值（`AI_API_KEY`）用 `ENCRYPTION_KEY` 密封，接口只返回是否已配置；保存动作写 `settings.updated` 审计（只记键名），校验失败不落库。

## 凭据

iLink 凭据、WordPress Application Password 和模型 API Key 不得提交到 Git。生产环境通过环境变量或 Secret 文件注入。日志不得输出完整 Token、密码、Authorization Header 或敏感正文。SQLite 文件与备份应限制文件权限。

## SSRF

添加站点时默认只允许 HTTPS；拒绝 localhost、环回、链路本地、私有网段、云元数据地址和非 HTTP(S) 协议。解析 DNS 并检查解析结果，防止 DNS rebinding；禁止自动跟随到未验证的跨主机重定向；限制超时、响应体大小和重定向次数。内网站点需显式的自托管网络模式，不应默认放宽。

## 输入与输出

- 严格校验工具参数并拒绝未知字段。
- HTML 由 WordPress KSES 或明确白名单策略清理。
- 不执行模型生成的 SQL、Shell、PHP 或任意 URL。
- 媒体上传检查文件大小、MIME、扩展名和文件签名。

## 0.0.1 安全核查（2026-11-29）

发布 0.0.1 前对插件与 Relay 做了一轮内部安全核查（**非外部渗透测试**），结论是未发现高危问题；以下是核查范围与已修复项。

| 范围 | 检查点 | 结论 |
|---|---|---|
| 插件认证 | 19 个端点均有 `permission_callback`；Application Password 由 WP 核心校验；REST 不使用 Cookie 会话 | 通过 |
| 插件授权 | 端点级能力 + 对象级 `edit_post`/`delete_post`/`publish` 复核；不可见对象返回 404；`author` 参数越权被拒 | 通过 |
| 插件输入 | 未知字段拒绝、body 大小限制、控制字符/长度/枚举校验、`wp_kses_post` 过滤正文 | 通过 |
| 插件 SQL | 仅 idempotency 表使用 `$wpdb`，全部 `prepare`/`$wpdb->insert`；表名来自固定前缀 | 通过 |
| 插件输出 | 全部 JSON 数据；错误信封不返回堆栈/SQL；作者邮箱脱敏 | 通过 |
| 插件重放/限流 | Idempotency 作用域按用户隔离、请求哈希、按用户固定窗口限流 + `Retry-After` | 通过 |
| 插件响应头 | 新增 `X-Content-Type-Options: nosniff`、`Referrer-Policy: no-referrer`（0.4.1） | 已修复 |
| Relay 认证 | `/admin` PBKDF2 + HttpOnly/SameSite=Strict 会话 + CSRF；登录限流；未知用户做等价 PBKDF2 | 已修复（时间侧信道） |
| Relay 管理面 | 管理台/安装向导仅建议环回或 HTTPS 反代；页面 CSP + `X-Frame-Options: DENY` + nosniff/referrer | 已修复 |
| Relay 凭据 | 站点凭据 AES-256-GCM 加密；iLink 凭据 0600；日志/审计不含密钥、令牌 | 通过 |
| Relay 出站 | SSRF 校验 + 安全拨号（拒绝私网/环回/元数据）；不跟随重定向；TLS 校验 | 通过 |
| Relay 会话/改密 | 改密删除全部旧会话（CLI 也已补上） | 已修复 |
| Relay 数据库 | 全部参数化查询；迁移 checksum 校验；备份路径校验且不覆盖 | 通过 |

**残留风险（上线前必须处理）**

- 未经外部安全审计/渗透测试；本表是内部检查。
- 管理台默认依赖环回或反向代理保护；不要把 `0.0.1` 直接暴露公网。
- 真实 WordPress 多版本、真实 iLink 账号、真实模型均未验收；iLink 会话语义（重启补偿、群聊）未验证。
- 许可证仍未确定（[ADR-0008](adr/0008-license-proposal.md)），对外分发前必须完成决策。

## WordPress 配对（方案 A）

插件粘贴一次性字符串后回调 Relay `/pair` 完成注册，安全约束：

- 配对码 5-5 分组、约 50 bit、只存 SHA-256、10 分钟有效、单次使用；生成新码会撤销旧码。
- 先原子消费再注册站点：注册失败不可重试，必须回管理台重新生成（fail closed）。
- `/pair` 按来源 IP 限流（10 次/5 分钟），不信任 `X-Forwarded-For`；请求体限制 32 KiB、拒绝未知字段。
- 站点必须 HTTPS，沿用 SSRF 校验；注册时真实访问 `/health` 与 `/site`，失败不入库。
- 凭据用 `ENCRYPTION_KEY` 加密入库；响应只返回 `site_id`，不回显 Application Password；错误信息不泄露内部细节。
- 插件侧：仅 `manage_options` 可操作、nonce 校验、Relay 必须 HTTPS；连接失败会撤销刚创建的应用密码，不把密码写入页面/日志/选项。
- 部署：/pair 需要 WordPress 能访问 Relay（建议 1Panel 反向代理只暴露 `/pair`，管理接口继续走登录态与访问控制）。

## 发布门槛

明文凭据、绕过服务端授权、确认可重放或严重 SSRF 风险未解决时，不得发布 V1.0。
