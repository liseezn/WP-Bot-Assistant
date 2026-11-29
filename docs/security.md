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

## 发布门槛

明文凭据、绕过服务端授权、确认可重放或严重 SSRF 风险未解决时，不得发布 V1.0。
