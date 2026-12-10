# 数据库设计（SQLite）

**版本：1.2.0｜文档修订：2026-12-06｜状态：已实现（最终 DDL 以迁移文件为准）**

## 设计原则

从第一版保留多站点 site_id 作用域；内部时间统一 UTC；外部 ID 与内部主键分离；关键关系使用外键和唯一约束；不保存不必要的完整对话正文。

## 核心表

- users：Relay 用户、显示名、状态和时间。
- channel_accounts：通道提供方、外部账号 ID、凭据引用和状态。
- principals：user_id、channel_account_id、external_user_id、状态；对通道账号与外部用户建立唯一约束。
- sites：站点 URL、名称、凭据引用、WordPress/插件版本、时区和状态。
- site_memberships：site_id、user_id、角色和能力；site_id + user_id 唯一。
- inbound_messages：通道账号、外部消息 ID、principal、接收时间和处理状态；通道账号 + 消息 ID 唯一。
- conversations：principal、可选 site_id 和会话状态。
- tasks：site_id、user_id、动作、参数 JSON、参数摘要、状态、幂等键、重试次数和错误码。
- confirmations：任务、principal、site_id、动作、目标、参数摘要、参数体（`payload_json`，迁移 0002 新增，只放执行所需最小参数）、状态、过期和消费时间。
- site_event_cursors：站点事件轮询游标（site_id 主键、next_since、updated_at），站点删除时级联清理。
- site_events：已拉取事件（event_id 主键、site_id、event_type、object_type/object_id、occurred_at、summary、received_at）；只存标识与摘要，不存正文，重复投递由主键兜底。
- binding_codes：一次性绑定码（迁移 0004）：只存 `code_hash`（SHA-256），user_id、状态（pending/consumed/revoked/expired）、创建人、创建/过期/消费时间与消费产生的 principal；同一用户重新生成时旧码置 revoked。
- admin_credentials（迁移 0005）：管理台登录口令的 PBKDF2-SHA256 派生值、盐与迭代次数；不存明文。
- admin_sessions（迁移 0005）：管理台会话；只存 Cookie token 的 SHA-256、CSRF token、过期与最近活跃时间。
- app_settings（迁移 0005）：可热更新的运行配置键值；敏感值以 ENCRYPTION_KEY 加密存储，`secret=1` 标记。
- pairing_codes（迁移 0005）：WordPress 插件一次性配对码；只存哈希、状态、TTL 与消费后的 site_id。
- message_texts（迁移 0014）：最近入站正文（带 message_id）与出站回复文本；引用回复按 ID 反查，重启不丢，按保留期清理。
- task_steps（迁移 0012）：多步骤任务步骤（`task_id` + `step_no` 唯一，状态 pending/running/succeeded/failed/skipped，记录输入输出与错误码）。
- conversation_sessions / conversation_messages / conversation_state（迁移 0010）：Task Context V2 会话，按 (principal_id, site_id) 唯一；消息只存文本，状态记录当前文章/任务与最近结果。
- user_preferences（迁移 0006/0009/0011）：用户偏好；default_site_id 指向默认站点（站点删除时置空）；auto_confirm（0/1，默认 0）表示是否对该用户跳过确认码直接执行高风险操作；default_post_status（draft/pending）、default_language、writing_style 为长期内容偏好。
- sites.note（迁移 0007）：站点备注列，管理台可编辑。
- sites.route_secret（迁移 0008）：插件随机路径前缀，Relay 据此拼接 `/wp-json/wpbot/v1/{secret}`。
- schema_migrations：迁移元数据（version、name、checksum、applied_at、execution_ms），由迁移器维护，业务代码只读；checksum 不一致时拒绝启动。
- audit_events：操作者、principal、site_id、任务、目标对象（target_type/target_id）、事件类型、结果、安全元数据和时间。

## 索引与约束

启用外键。为消息去重键、site_memberships(site_id,user_id)、tasks(idempotency_key) 建唯一约束。为任务状态/下次执行时间、审计站点/时间、确认状态/过期时间建立索引。JSON 字段由应用层 schema 校验。

## 保留周期建议

对话正文 30 天；操作审计 90 天；消息去重记录至少覆盖通道最大重试周期。具体周期需在隐私说明中披露并可配置。

## 迁移

使用版本化迁移脚本。启动时只执行向前迁移；迁移失败则停止服务并保留原库。迁移前备份，并分别测试空库安装与上一版本升级。

现有迁移：`0001_init.sql`（初始 schema）、`0002_confirmation_payload.sql`（确认记录增加 `payload_json`，带常量默认值，旧行读出为 `{}`）、`0003_site_events.sql`（站点事件游标与事件表）、`0004_binding_codes.sql`（一次性绑定码表；只存哈希）、`0005_admin.sql`（管理口令、会话、热更新配置与 WP 配对码）、`0006_user_preferences.sql`（用户默认站点）、`0007_site_note.sql`（站点备注列）、`0008_site_route_secret.sql`（站点 REST 随机路径前缀）、`0009_user_auto_confirm.sql`（用户自动确认偏好列）、`0010_context_v2.sql`（会话、消息与当前操作状态表）、`0011_user_content_preferences.sql`（默认文章状态/语言/写作风格）、`0012_task_steps.sql`（多步骤任务步骤表）、`0013_pending_clarification.sql`（会话级待澄清追问）、`0014_message_texts.sql`（消息正文缓存，供引用反查）。迁移文件以 `relay/migrations/` 为权威版本，`docs/sql/` 是初始 DDL 的文档镜像，由 `scripts/check-docs.py` 比对。
