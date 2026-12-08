# 可观测性设计

**版本：1.0.0｜文档修订：2026-11-29｜状态：设计基线（未实现）**

本文档定义 WP Bot Assistant 的结构化日志、审计事件、指标、健康检查和排障剧本。全部内容为设计基线：仓库当前没有产品代码（只有文档与文档检查工具），文中的事件名、字段名、指标名、端点路径和查询示例均须在实现阶段落地，并按 [测试与验收](testing.md) 留下可复现证据后，才可改标为「已实现」或「已验证」。

状态标签与 [项目定义](project.md) 一致：已验证、已实现、计划中、待验证、不在范围。本文档自身状态为设计基线，不代表任何能力已交付。

## 1. 目标与不变量

### 1.1 设计目标

| 目标 | 含义 | 达成手段 |
|---|---|---|
| 可追踪 | 一条微信消息从通道入口到 WordPress 副作用可串成单条链路 | 全链路 request_id，任务与确认带独立 ID，审计与日志互查 |
| 可审计 | 写操作在成功前必须留下审计记录 | fail closed 的审计写入，同一事务内完成 |
| 可排障 | 常见故障无需读源码即可定位站点、任务与错误码 | 统一 event 命名、error_code 目录、排障剧本 |
| 不泄露 | 日志与指标不包含正文、凭据和 PII | 默认禁止清单、脱敏函数规则、调试开关限制 |

### 1.2 日志与审计的职责区分

两者不互相替代，不允许「日志里有就不用写审计」。

| 维度 | 结构化日志 | 审计事件（audit_events） |
|---|---|---|
| 目的 | 运行观察与排障 | 安全与合规追踪 |
| 存储 | 进程标准输出，由容器日志驱动收集 | SQLite audit_events 表 |
| 保留 | 按运维策略短期保留，默认 7 至 14 天（建议值） | 90 天，见 [隐私与数据保留](privacy-and-retention.md) |
| 可变性 | 可丢弃、可轮转 | 只追加，禁止更新与删除，仅允许到期清理 |
| 写入时机 | 事件发生时异步写出即可 | 写操作成功前必须同步写入，或与业务同事务 |
| 写入失败 | 允许丢失，计数并告警 | 视为操作失败，见 5.4 |
| 主要内容 | 技术上下文、耗时、重试、错误码 | 操作者、动作、目标、结果、安全元数据 |
| 访问者 | 运维与开发者 | 管理员与安全审计，需授权 |
| 关联键 | request_id、task_id、confirmation_id | 同左，另加 audit_event_id 反查日志 |

### 1.3 不变量

1. 每个进入 Relay 的通道事件都必须分配 request_id，且该值贯穿日志、任务、确认、审计，并以 `X-WPBot-Request-Id` 请求头发往 WordPress 插件，见 [API 参考](api-reference.md) 的请求头约定。
2. 任何写操作在向 WordPress 发起请求前，必须已存在对应的审计记录或与之同事务落库。
3. 一次业务动作最多产生一次远端副作用；日志中的 retry_count 与 attempt 必须能解释每次尝试。
4. 时间字段：内部一律 UTC，ts 带 Z 后缀；站点业务时间仅在面向用户的展示层使用站点时区。
5. 字段名一律 snake_case，禁止在同一事件中混用 camelCase 或缩写。
6. 指标标签只允许有界枚举值，禁止 request_id、principal_id、external_message_id 等无界维度。
7. 日志与审计中不得出现明文凭据；调试开关不得在生产环境长期开启。

## 2. 结构化日志

### 2.1 编码与输出

- 生产环境每行一个 JSON 对象（JSON Lines），写入标准输出，由容器运行时收集；不在应用内实现日志文件轮转。生产固定使用 `LOG_FORMAT=json`，改为 text 会导致采集管道解析失败。
- 开发环境可通过 `LOG_FORMAT=text` 输出可读格式，但字段集合、字段名与生产环境一致，避免本地看到的日志与线上不同。变量含义见 [配置参考](config-reference.md)。
- 单条日志建议不超过 4 KB；超长内容截断并标注，不允许把整个请求体或响应体塞入 message。
- 日志级别由 LOG_LEVEL 控制；降低级别不得改变事件是否写审计。
- WordPress 插件侧的 PHP 日志不进入 Relay 日志流。插件只通过响应体和响应头回传 request_id 与 error_code，由 Relay 记录，避免跨系统日志时间线错乱。
- 暂不在 V1.0 引入分布式追踪系统（OpenTelemetry 等），先以 request_id 串联；是否需要 trace_id 列为后续评估项（计划中）。
- 启动阶段例外：日志器初始化完成前（如配置校验失败退出），允许只输出最小字段集 `level`、`error_code`、`message`、`details`，并以 `service=boot` 标识；初始化完成后必须补齐第 2.2 节的必现字段。
- 字段名区分：结构化日志中的错误码字段固定为 `error_code`；API 响应信封中的同义字段为 `code`（见 [错误码](error-codes.md) 第 1.2 节）。语义相同但字段名不同，禁止在日志中沿用 `code`。

### 2.2 字段定义

「必现」表示任何一条日志都必须包含（启动阶段的最小集例外见 2.1）；「条件出现」表示在满足条件时必现，未满足时字段可省略或为 null，但同一事件类型的字段集合必须稳定。

| 字段名 | 类型 | 是否必出现 | 说明 | 示例 |
|---|---|---|---|---|
| ts | string | 必现 | 日志时间，UTC ISO-8601，毫秒精度，固定以 Z 结尾 | `2026-11-29T05:34:58.123Z` |
| level | string | 必现 | 枚举：debug、info、warn、error | `warn` |
| service | string | 必现 | 产生日志的组件：relay、worker、channel-adapter | `worker` |
| env | string | 必现 | 取自 APP_ENV：dev、staging、prod | `prod` |
| version | string | 必现 | 语义化版本加短 commit SHA，用于区分构建 | `1.0.0+a1b2c3d` |
| event | string | 必现 | 事件名，遵循 `<domain>.<action>`，见第 4 节 | `task.retry_scheduled` |
| message | string | 必现 | 人读简述，不超过 200 字符，不得包含正文或凭据 | `retry scheduled after timeout` |
| request_id | string | 条件出现：Relay 分配后所有日志必现 | 单次消息处理链路的关联 ID，格式为 `req_` 加 32 位小写十六进制（16 字节随机），与响应信封和插件请求头一致 | `req_0f3a9c1d2e4b678901234567890abcde` |
| task_id | integer | 条件出现：任务相关事件 | 任务主键（`tasks.id`），非 WordPress 对象 ID | `1042` |
| confirmation_id | integer | 条件出现：确认相关事件 | 一次性确认记录主键（`confirmations.id`） | `87` |
| site_id | integer | 条件出现：站点解析完成后 | 站点主键（`sites.id`）；禁止用裸站点 URL 或域名代替 | `12` |
| principal_id | integer | 条件出现：身份解析完成后 | 已绑定微信身份在 Relay 内的主键（`principals.id`） | `5` |
| channel_account_id | integer | 条件出现：通道账号上下文 | 通道账号主键（`channel_accounts.id`），用于去重对账与多账号排查 | `2` |
| external_message_id | string | 条件出现：通道事件 | 通道提供的稳定消息 ID；需要完整保留时按 3.2 处理 | `il_9f2c7b1e` |
| audit_event_id | integer | 条件出现：已写入审计 | 对应 `audit_events.id`，用于日志与审计互相跳转 | `9031` |
| tool_name | string | 条件出现：工具相关事件 | 白名单工具名，snake_case 且带 `wp_` 前缀，取值来自 [AI 工具契约](ai-tools.md) 的封闭注册表 | `wp_publish_post` |
| action_type | string | 条件出现：任务与确认相关事件 | 动作类型，取工具名并以 tasks.action 落库，两者必须一致 | `wp_publish_post` |
| error_code | string | 条件出现：outcome 非 success | 来自 [错误码](error-codes.md) 目录的大写蛇形码 | `WP_AUTH_FAILED` |
| outcome | string | 条件出现：有业务结果的事件 | 枚举：success、denied、failed、retried、skipped | `failed` |
| duration_ms | integer | 条件出现：有耗时的事件 | 整数毫秒，禁止小数、字符串或带单位后缀 | `842` |
| retry_count | integer | 条件出现：任务事件，缺省 0 | 已发生的重试次数 | `2` |
| attempt | integer | 条件出现：尝试类事件，缺省 1 | 本次尝试序号，从 1 开始；attempt = retry_count + 1 | `3` |

共 22 个字段。约定如下。

- 命名：全部 snake_case，不缩写 `request_id` 为 `rid` 之类；新增字段必须在本表登记后再使用。
- 时间：ts 使用 UTC ISO-8601，毫秒精度；禁止本地时间、Unix 秒和无时区字符串。
- 耗时：duration_ms 为整数毫秒，统一由同一次测量产生，不做单位混用。
- 计数：retry_count 与 attempt 同时出现时必须满足 attempt = retry_count + 1，不一致视为实现缺陷。
- 空值：条件字段未成立时允许省略；一旦出现必须为有效值，不使用空字符串或 `0` 伪装缺失。
- ID 形态：内部主键均为整数（`INTEGER PRIMARY KEY`，见 [初始 DDL](sql/0001_init.sql)），日志按原类型输出数字，不加引号与类型前缀；request_id 与 external_message_id 是字符串，前者为 `req_` 加 ULID，后者由通道提供。

### 2.3 日志示例

```json
{
  "ts": "2026-11-29T05:34:58.123Z",
  "level": "warn",
  "service": "worker",
  "env": "prod",
  "version": "1.0.0+a1b2c3d",
  "event": "task.retry_scheduled",
  "message": "retry scheduled after upstream timeout",
  "request_id": "req_0f3a9c1d2e4b678901234567890abcde",
  "task_id": 1042,
  "site_id": 12,
  "principal_id": 5,
  "tool_name": "wp_publish_post",
  "action_type": "wp_publish_post",
  "error_code": "TASK_TIMEOUT",
  "outcome": "retried",
  "duration_ms": 10023,
  "retry_count": 1,
  "attempt": 2,
  "audit_event_id": 9031
}
```

## 3. 禁止与脱敏规则

### 3.1 默认禁止记录

以下内容默认不得出现在日志、指标标签、审计的 security_meta 和错误响应中。

| 类别 | 具体项 | 处理 |
|---|---|---|
| 用户内容 | 微信消息正文、AI 提示词全文、AI 响应全文 | 默认不记录；排障只记录长度与哈希前 8 位 |
| 认证凭据 | Authorization 头、Basic 认证串、Application Password、Cookie、会话令牌 | 一律不记录，不截断打印 |
| 系统密钥 | AI_API_KEY、ENCRYPTION_KEY、iLink 凭据、数据库文件路径中的密钥 | 一律不记录；启动时只打印是否已配置的布尔值 |
| URL 敏感参数 | 查询串中的 token、key、secret、signature、code、_wpnonce、password | 只保留参数名，值替换为 `***` |
| PII | 手机号、邮箱、身份证号、住址、真实姓名 | 默认不记录；必须关联时用加盐哈希 |
| 站点敏感信息 | WordPress 后台路径中的用户名、完整错误响应体 | 只记录状态码、业务错误码与脱敏摘要 |

### 3.2 脱敏函数规则

实现阶段应提供一个统一的脱敏层，所有出日志路径必须经过它，禁止各调用点自行拼接。

| 规则 | 名称 | 行为 | 适用对象 |
|---|---|---|---|
| R1 | 首尾保留 | 长度大于等于 12 的标识符保留前 4 与后 4，中间以 `***` 替换；长度不足 12 时整体替换为 `***` | external_message_id、会话标识、外部用户标识 |
| R2 | 加盐哈希 | 输出 `sha256:<16 位十六进制>`，盐来自部署级密钥；禁止无盐明文哈希 | 邮箱、手机号、需要跨日志关联但不可逆的值 |
| R3 | 白名单透传 | 只有列入可记录字段白名单的值可原样输出，其余走脱敏函数 | 全部结构化字段 |
| R4 | URL 归一 | 记录时去掉 fragment，保留 scheme、host、path 与参数名集合，参数值按 3.1 处理 | 站点 URL、带查询串的请求地址 |
| R5 | 长度截断 | 单字段不超过 512 字节，message 不超过 200 字符，超出部分丢弃并在 message 末尾标注 `[truncated]` | 异常信息、第三方返回摘要 |
| R6 | 异常归一 | 不输出原始堆栈到 message；需要堆栈时以脱敏后的摘要记录，且仅限 error 级别 | 所有错误路径 |

补充约束。

- 哈希盐必须可轮换，轮换后不得破坏历史日志的关联能力；旧盐至少保留一个保留周期。
- 脱敏是输出前的最后一步，不得依赖「日志采集侧再脱敏」。
- 单元测试必须覆盖 R1 至 R6，包含长度边界（11、12）和空值。

### 3.3 调试开关

- 正文级调试日志由一个显式开关控制：`DEBUG_LOG_MESSAGE_BODY`，默认关闭，已登记于 [配置参考](config-reference.md) 第 3.1 节。它与 `LOG_LEVEL=debug` 职责不同：调高日志等级不等于允许记录消息正文。
- 调试日志的等级开关为 `LOG_LEVEL`，生产环境禁止长期使用 debug，与 [配置参考](config-reference.md) 的约束一致。
- 开关只允许临时开启，实现应支持自动到期（建议最长 30 分钟）；生产环境启动时若检测到该开关为真，必须拒绝启动（fail fast），不允许带病运行。
- 开启与关闭都必须写入审计事件（动作属于配置变更，见 5.1），记录操作者、时间、原因和到期时间。
- 即使开启，3.1 中的凭据与密钥仍然禁止记录；正文只记录必要片段，并按更短周期清理。
- 调试日志的产出必须计入指标与告警，避免被遗忘的长期开启。

## 4. 事件命名规范

### 4.1 规则

- 格式固定为 `<domain>.<action>`，全部小写 ASCII，点号分隔两段，不使用下划线与连字符。
- domain 取自固定集合：message、session、binding、site、ai、tool、permission、confirmation、task、wp、audit、db。新增 domain 必须先修订本节。
- 事件名与工具名是两套命名：工具名为 snake_case 且带 `wp_` 前缀（如 `wp_publish_post`），事件名为点分小写（如 `task.succeeded`），不得互相借用。
- action 表示已发生的事实，使用 received、created、denied、failed、expired 等词；不使用命令式或疑问式。
- 事件名不携带参数、版本号、站点名和 ID；这些放入字段。
- 一个语义只允许一个事件名；同一事件不得既有 warn 版本又有 error 版本，等级由字段与上下文确定。
- 新增事件必须先登记在本节表格中，再在代码中使用，与 [ADR-0005](adr/0005-doc-status-labels-and-single-repo.md) 的文档同步约束一致。

### 4.2 事件清单

「是否审计」为「是」表示该事件必须产生 audit_events 记录；「否」表示只记结构化日志；「写操作」表示仅在写操作路径上审计。

| 事件名 | 触发点 | 等级 | 关键字段 | 是否审计 |
|---|---|---|---|---|
| message.received | 通道适配器解析出统一事件且来源校验通过 | info | request_id、external_message_id、channel_account_id、principal_id | 否 |
| message.dedup_hit | 去重唯一约束命中，不重复执行业务 | info | request_id、external_message_id、channel_account_id | 否 |
| message.rejected | 来源校验、格式校验或 schema 校验失败 | warn | request_id、error_code、outcome=denied | 是 |
| session.connected | 通道连接建立或重连成功 | info | request_id、channel_account_id、duration_ms | 否 |
| session.disconnected | 连接断开或心跳超时 | warn | channel_account_id、error_code、duration_ms | 否 |
| session.credential_expired | 通道返回凭据失效 | error | channel_account_id、error_code | 是 |
| session.rate_limited | 通道侧限流或封禁风险 | warn | channel_account_id、source | 否 |
| channel.adapter_started | Channel Adapter 启动 | info | adapter | 否 |
| channel.adapter_stopped | Channel Adapter 停止（含异常退出） | info / error | adapter、error | 否 |
| channel.reply_invalid | 回复形状或分段不满足契约 | warn | request_id、error_code | 否 |
| channel.retry_scheduled | 可重试发送失败进入退避 | warn | request_id、attempt、wait_ms、error_code | 否 |
| channel.send_failed | 发送最终失败或结果未知 | warn | request_id、error_code、delivered_segments、unknown_result | 是 |
| channel.send_unknown | 发送结果未知，不自动重发 | warn | request_id、attempt、delivered_segments | 否 |
| channel.system_error | 适配器内部错误或契约校验失败 | warn | channel_account_id、source | 否 |
| binding.created | 新身份绑定完成 | info | principal_id、request_id | 是 |
| binding.code_created | 管理员生成一次性绑定码 | info | binding_code_id、user_id、expires_at | 是 |
| binding.revoked | 解绑完成并撤销访问 | warn | principal_id、outcome | 是 |
| site.registered | 站点通过 HTTPS、SSRF 与健康检查并入库 | info | site_id、request_id、duration_ms | 是 |
| site.health_check_failed | 站点健康检查失败 | warn | site_id、error_code、duration_ms | 是 |
| ai.request_started | 调用模型服务商之前 | info | request_id、attempt | 否 |
| ai.request_failed | 模型超时、限流、鉴权失败或响应不可解析 | warn | request_id、error_code、duration_ms、attempt | 否 |
| ai.tool_proposed | 模型输出候选工具调用，尚未校验 | info | request_id、tool_name、action_type | 否 |
| tool.validation_failed | 工具不在白名单、schema 不合法或含未知字段 | warn | tool_name、error_code、outcome=denied | 是 |
| tool.proposed | 工具调用通过校验，创建确认或进入执行 | info | tool_name、action、args_sha256 | 是 |
| tool.denied | 统一动作门禁拒绝（站点范围、角色或风险策略） | warn | action、tool_name、error_code、outcome=denied | 是 |
| action.executed | 写动作经统一 Service 执行成功（无专用事件时的默认审计名） | info | action、post_id 或 comment_id/media_id | 写操作 |
| tool.executed | AI 工具经统一动作层执行成功 | info | action、tool_name、post_id 或 task_id | 写操作 |
| tool.failed | AI 工具或动作执行失败（含读取目标失败） | warn | tool_name/action、error_code、stage | 写操作 |
| permission.denied | Relay 角色或 WordPress capability 判定拒绝 | warn | principal_id、site_id、tool_name、error_code、outcome=denied | 是 |
| confirmation.created | 服务端创建一次性确认记录 | info | confirmation_id、principal_id、site_id、action_type | 是 |
| confirmation.consumed | 确认被消费并创建任务 | info | confirmation_id、task_id、site_id | 是 |
| confirmation.expired | 到达 expires_at 转为 EXPIRED | info | confirmation_id、action_type | 是 |
| confirmation.invalidated | 参数变化、解绑、凭据失效或人工取消 | warn | confirmation_id、error_code、outcome | 是 |
| task.enqueued | 任务写入 tasks 且状态为 QUEUED | info | task_id、site_id、action_type | 否 |
| task.cancelled | 用户或管理台取消排队中/等待重试的任务 | info | task_id、source_ip（管理台） | 是 |
| task.reconciled | 待核对任务按远端真实状态落定 | info | task_id、outcome | 是 |
| task.retry_scheduled | 可重试错误进入 RETRY_WAIT | warn | task_id、error_code、retry_count、attempt、duration_ms | 否 |
| task.succeeded | Worker 完成且 WordPress 返回成功 | info | task_id、site_id、action_type、duration_ms | 写操作 |
| task.failed | 永久错误进入 FAILED | error | task_id、error_code、attempt、outcome=failed | 写操作 |
| task.reconciliation_required | 远端结果不可判定，进入 NEEDS_RECONCILIATION | error | task_id、error_code、outcome | 是 |
| wp.request_failed | WordPress API 返回非 2xx 或网络错误 | warn | site_id、task_id、error_code、duration_ms | 写操作 |
| audit.write_failed | 审计写入失败 | error | request_id、error_code、audit_event_id 缺失 | 否 |
| channel.quote_missing | 文本消息未解析出引用，带 item_types/msg_keys/has_ref 供排障 | warn | channel_account_id、item_types、msg_keys、has_ref | 否 |
| channel.message_unsupported | 收到无法识别的上游消息（常见于引用卡片），带 reason/item_types/has_ref | warn | channel_account_id、reason、item_types、has_ref | 是 |
| plan.created | 多步骤计划通过校验并落成任务与步骤 | info | task_id、steps | 是 |
| user.content_preferences_changed | 管理台修改用户内容偏好 | info | user_id、default_post_status、default_language | 是 |
| db.migration_applied | 启动时迁移成功 | info | message 内含 schema_version、duration_ms | 否 |
| db.migration_failed | 迁移失败并停止服务 | error | error_code、message | 是 |
| db.backup_created | 数据库一致性快照生成成功 | info | backup_path、size_bytes、duration_ms | 是 |
| db.backup_failed | 备份失败 | error | error_code、backup_path | 否 |
| db.encryption_key_created | 容器首次启动生成加密密钥文件 | info | key_file | 是 |
| setup.wizard_enabled | 首次安装向导启用 | warn | setup_url、token_file、created | 否 |
| setup.completed | 安装向导完成并关闭 | info | source | 是 |
| server.started | HTTP 服务开始监听 | info | listen_addr、version、schema_version | 否 |
| server.start_failed | 服务启动失败（配置非法、迁移未就绪、端口占用） | error | error_code、listen_addr | 是 |
| server.stopped | 收到终止信号并完成优雅关闭 | info | outcome、duration_ms | 否 |
| server.stop_failed | 优雅关闭超时或失败 | error | error_code、duration_ms | 是 |
| server.readiness_failed | 就绪探针判定未就绪 | warn | error_code、失败的检查项 | 否 |

| message.processed | 单条入站消息处理完成 | info | request_id、outcome、error_code、duration_ms | 否 |
| db.write_failed | 数据库写入失败（入站状态、审计等） | error | request_id、error_code | 否 |
| internal.error | 未分类内部错误 | error | request_id、stage、error_code | 否 |
| site.client_rejected | 站点客户端初始化被拒（SSRF、证书、凭据格式） | warn | request_id、site_id、error_code | 是 |
| site.credential_unavailable | 站点凭据缺失或解密失败 | error | request_id、site_id | 是 |
| server.dev_endpoint_enabled | dev 环境注册本地联调端点 | warn | listen_addr、path | 否 |
| admin.user_created | CLI 创建 Relay 用户 | info | user_id、actor_type=admin | 是 |
| admin.site_created | CLI 注册站点并授权 | info | site_id、user_id、role | 是 |
| admin.site_rejected | CLI 拒绝注册站点（URL/凭据不合法） | warn | error_code | 是 |
| admin.site_create_failed | CLI 注册站点写库失败 | error | error_code | 否 |
| admin.site_list_failed | CLI 列站点失败 | error | error_code | 否 |
| admin.user_create_failed | CLI 创建用户失败 | error | error_code | 否 |
| admin.bind_failed | CLI 绑定身份失败 | error | error_code、user_id | 是 |

| task.started | Worker 领取任务并开始执行 | info | task_id、action、attempt、site_id | 否 |
| task.worker_error | Worker 单次迭代或启动恢复失败 | error | error_code、error | 否 |
| task.recovery_failed | 启动时回收超时 running 任务失败 | error | error_code | 否 |
| task.executor_panic | 执行器 panic 已被隔离 | error | task_id、action | 否 |
| confirmation.consume_failed | 消费确认失败（过期、已用或参数不一致） | warn | confirmation_id、error_code、request_id | 是 |
| confirmation.expire_failed | 过期确认清理失败 | error | error_code | 否 |
| confirmation.cancelled | 用户取消待确认操作 | info | confirmation_id、principal_id | 是 |
| admin.task_list_failed | CLI 列出任务失败 | error | error_code | 否 |
| admin.task_show_failed | CLI 查看任务失败 | error | error_code | 否 |
| site.events_polled | 站点事件轮询有新事件落库 | info | count、interval_seconds | 否 |
| site.events_poll_failed | 站点事件轮询或落库失败 | warn | site_id、error_code、error | 否 |
| admin.events_list_failed | CLI 列出站点事件失败 | error | error_code | 否 |
| admin.healthcheck_ok | 容器健康检查成功 | info | url | 否 |
| admin.healthcheck_failed | 容器健康检查失败（非 200 或请求失败） | warn | url、status_code、error_code | 否 |
| admin.login_succeeded | 管理台登录成功 | info | username、source_ip | 是 |
| admin.login_failed | 管理台登录失败或限流 | warn | username、source_ip、error_code | 是 |
| admin.logout | 管理台退出登录 | info | username、source_ip | 是 |
| admin.csrf_rejected | 管理台写操作 CSRF 校验失败 | warn | username、source_ip、error_code | 是 |
| admin.password_changed | 管理台口令设置/重置 | info | user_id | 是 |
| settings.updated | 管理台保存运行配置 | info | keys（只记键名） | 是 |
| settings.applied | 新运行配置已应用到处理器 | info | ai_enabled、rate_limit_per_minute、confirmation_ttl_seconds | 否 |
| settings.apply_failed | 新配置应用失败（如 AI Provider 构造失败） | error | error_code | 否 |
| pairing.code_created | 管理台生成 WP 配对码 | info | source_ip、ttl | 是 |
| pairing.completed | 插件回调配对成功并创建站点 | info | source_ip、user_id、site_url | 是 |
| pairing.failed | 配对失败（码无效/站点不可达/凭据错误） | warn | source_ip、user_id、error_code | 是 |
| channel.start_requested | 管理台请求启动通道 | info | source_ip、username | 是 |
| channel.stop_requested | 管理台请求停止通道 | info | source_ip、username | 是 |
| ai.test_failed | 管理台 AI 连接测试失败 | warn | error_code（模型返回） | 否 |
| site.checked | 管理台站点健康检查通过 | info | site_id、status | 是 |
| site.check_failed | 管理台站点健康检查失败 | warn | site_id、error_code | 是 |
| site.status_changed | 管理台启用/停用站点 | info | site_id、status | 是 |
| site.switched | 用户切换默认站点 | info | site_id、user_id | 是 |
| site.updated | 管理台更新站点名称/备注 | info | site_id | 是 |
| site.deleted | 管理台删除站点 | info | site_id | 是 |
| principal.revoked | 管理台解绑微信身份 | info | principal_id | 是 |
| task.retried | 管理台重试任务 | info | task_id | 是 |
| channel.sent | 回复成功投递给通道（sendmessage ret=0） | info | request_id、to、has_context_token | 否 |
| channel.not_delivered | 上游 ret=0 但无 message_id（未送达） | warn | request_id、to | 否 |
| channel.reply_no_context | 回复缺少会话上下文（可能“成功但不显示”） | warn | request_id、to | 否 |
| channel.credential_expired_terminal | 会话过期进入终态（需重新扫码） | error | — | 否 |
| shuoshuo.created | 说说草稿创建成功 | info | post_id、type | 否 |
| confirmation.auto_confirmed | 用户开启自动确认后直接提交 | info | action、confirmation_id、task_id | 否 |
| media.uploaded | 入站图片/语音/文件上传媒体库成功 | info | media_id、mime | 否 |
| action.dispatched | 写操作通过统一门禁开始执行 | info | action、tool、caller、site_id | 否 |
| action.denied | 执行前复核发现站点授权已撤销 | warn | action、caller、site_id、error | 是 |
| seo.updated | `seo <ID>` 写入 Yoast 字段 | info | post_id | 否 |
| user.auto_confirm_changed | 管理台修改用户自动确认开关 | info | user_id、auto_confirm | 否 |
| channel.send_failed（含 ret/errcode/errmsg） | 出站发送失败（含配额/限流/会话分类） | warn | request_id、ret、errmsg、error_code | 否 |
| channel.send_unknown | 发送结果不确定（连接中断等） | warn | request_id、error_code | 否 |
| channel.send_request | sendmessage 请求（debug 级，含 body/app_client_version） | debug | request_id、body、app_client_version | 否 |
| voice.transcribed | 语音转写成功 | info | request_id、chars | 否 |
| voice.fetch_failed | 语音音频下载失败 | warn | request_id | 否 |
| voice.transcribe_failed | 语音转写失败 | warn | request_id | 否 |
| voice.polish_failed | 语音润色失败 | warn | request_id | 否 |

共 111 个事件，覆盖第 4.1 节全部 domain。确认状态机的 CANCELLED 与 INVALIDATED 目前合并记录为 confirmation.invalidated，由 error_code 区分原因；两者是否需要拆分为独立事件，待 [确认流程](confirmation-flow.md) 与 [错误码](error-codes.md) 定稿时一并裁决。

### 4.3 等级与审计判定

| 等级 | 使用条件 | 示例 |
|---|---|---|
| debug | 仅在显式开启 debug 级别时输出，用于开发与临时排障 | 中间解析结果、模型候选参数结构 |
| info | 正常业务流转与状态迁移 | message.received、task.succeeded |
| warn | 可恢复异常、被拒绝的请求、降级 | permission.denied、task.retry_scheduled |
| error | 不可恢复失败、需要人工介入、安全或审计异常 | task.reconciliation_required、audit.write_failed |

审计判定统一按「是否改变外部状态或安全边界」决定：产生 WordPress 副作用、消费确认或使其失效、变更绑定与站点、变更权限与配置、轮换凭据、以及安全拒绝，必须审计。单纯只读查询、去重跳过、轮询空转和连接抖动只记日志；拒绝类事件（permission.denied、tool.validation_failed、message.rejected）属于安全边界判定，按第 4.2 节要求写入审计。

## 5. 审计事件

### 5.1 必须审计的动作

| 类别 | 动作示例 | 对应事件 |
|---|---|---|
| 写操作 | 发布文章、更新文章、删除文章或评论、批准评论、创建草稿 | task.succeeded、task.failed、wp.request_failed |
| 确认消费 | 校验并消费 confirmation、创建任务 | confirmation.created、confirmation.consumed、confirmation.expired、confirmation.invalidated |
| 绑定与解绑 | 首次绑定、管理员代绑、解绑 | binding.created、binding.revoked |
| 站点管理 | 新增站点、删除站点、修改站点配置、轮换凭据 | site.registered、site.health_check_failed、session.credential_expired |
| 权限变更 | 成员角色调整、站点授权增减 | permission.denied 及后续的 membership 变更事件 |
| 配置变更 | APP_ENV 相关开关、调试开关、指标开关、轮询参数 | 配置变更事件（待 [错误码](error-codes.md) 与本节共同登记） |
| 安全拒绝 | 未绑定身份写操作、越权工具、schema 不合法、被冒用身份 | message.rejected、tool.validation_failed、permission.denied |

### 5.2 audit_events 字段

字段与 [初始 DDL](sql/0001_init.sql) 的 `audit_events` 定义一致，本文只解释语义；改动字段时必须同时更新 DDL 与 [数据库设计](database-schema.md)。注意日志字段 `outcome` 与审计列 `result` 语义相近但取值不同：日志用 success、denied、failed、retried、skipped，审计用 success、denied、failure。

| 字段 | 类型 | 说明 |
|---|---|---|
| id | integer | 审计主键，同时写入日志的 audit_event_id |
| event_type | string | 与第 4 节事件名完全一致（点分小写） |
| actor_type | string | 枚举：system、principal、admin |
| actor_id | integer | 操作者主键；system 时可为空或固定标识 |
| principal_id | integer | 关联的已绑定身份，可为空 |
| site_id | integer | 站点作用域，可为空 |
| task_id | integer | 关联任务，可为空 |
| confirmation_id | integer | 关联确认，可为空 |
| target_type | string | 目标对象类型，如 post、comment、media、site |
| target_id | string | 目标对象的外部标识，必须可回溯到 site_id 作用域 |
| result | string | 枚举：success、denied、failure |
| error_code | string | 失败时的稳定错误码，与日志一致，不含动态内容 |
| metadata_json | string | JSON，已脱敏；禁止正文与凭据，只放来源、IP 摘要、用户代理哈希等 |
| request_id | string | 链路关联 ID，与日志和插件请求头一致 |
| occurred_at | string | 操作发生时间，UTC ISO-8601 |
| created_at | string | 审计写入时间，UTC ISO-8601 |

### 5.3 不可篡改与保留

- 应用账号只允许 INSERT。V1.0 的初始 DDL 不创建阻止 UPDATE/DELETE 的触发器（保留期清理需要删除权限），改由应用层只追加约束、数据库文件权限与备份隔离共同保证；数据库触发器或哈希链列为计划中增强（见 [初始 DDL](sql/0001_init.sql) 的 audit_events 注释）。到期删除只允许由受控清理任务执行。该触发器尚未写入 [初始 DDL](sql/0001_init.sql)，状态为计划中。
- 保留 90 天，与 [隐私与数据保留](privacy-and-retention.md) 的默认建议和 `AUDIT_RETENTION_DAYS` 的默认值一致（见 [配置参考](config-reference.md)）；到期清理必须记录清理数量与操作者，删除审计数据须说明保留依据与期限。
- 审计必须纳入备份与恢复演练（对应 [测试与验收](testing.md) 的 T-015），仅有备份文件不代表可恢复。
- 高风险动作的链式哈希（记录 prev_hash 形成哈希链）列为后续增强，状态为计划中；V1.0 至少保证只追加与定期导出。
- 导出审计用于外部审查时，导出文件需加密并记录导出行为本身。

### 5.4 审计写入失败的处理

原则：fail closed。没有审计记录就不允许产生外部副作用。

1. 写操作路径：审计与任务状态变更在同一 SQLite 事务内写入。事务失败则整体回滚，任务标记 FAILED（错误码 INTERNAL_AUDIT_WRITE_FAILED），不向 WordPress 发起任何请求。
2. 远端已产生副作用但本地事务提交失败的窄窗口：任务不得自动重试，直接进入 NEEDS_RECONCILIATION，同时记录 audit.write_failed、累加 wpbot_audit_write_failures_total 并触发 P0 告警。
3. 只读查询不因审计失败而中断，但必须记录 audit.write_failed 日志并计入告警。
4. 禁止「先执行、后补审计」。补写审计只能作为事后修复手段，并需单独登记一条修复事件，不能掩盖缺失。
5. 审计写入失败属于发布门槛事项，未解决前不得进入生产试运行。

## 6. 指标

### 6.1 命名与开关

- 仅当 METRICS_ENABLED=true 时采集与暴露 /metrics；默认关闭，避免无谓开销与暴露面。
- 命名统一为 `wpbot_<domain>_<unit>`。后缀约定：counter 以 _total 结尾；histogram 以 _seconds 结尾并只使用秒；gauge 使用 _depth、_pending、_connected 等描述当前值的后缀。
- 标签只允许有界枚举值。禁止 request_id、principal_id、external_message_id、task_id 作为标签；endpoint 标签必须使用路由模板而非含对象 ID 的路径。
- 每个指标的标签组合上限建议 200，超出说明标签选错，应改为日志或审计承载。
- 指标只反映聚合事实，不承担审计职责；指标丢失不得影响业务判断的正确性。

### 6.2 指标清单

| 指标名 | 类型 | 标签 | 说明 |
|---|---|---|---|
| wpbot_inbound_messages_total | counter | result=accepted、duplicate、rejected | 通道入站消息数，按处理结果区分 |
| wpbot_message_dedup_total | counter | result=hit、miss | 去重命中与未命中数，用于评估补投频率 |
| wpbot_site_events_total | counter | result=accepted、duplicate、rejected | 站点轮询事件按 `event_id` 去重后的处理计数，见 [ADR-0003](adr/0003-relay-outbound-polling.md) |
| wpbot_event_polls_total | counter | result=ok、empty、failed | 站点事件轮询次数，必须区分空轮询与失败轮询 |
| wpbot_tasks_total | counter | status=succeeded、failed、retry_wait、needs_reconciliation | 任务状态迁移目标计数 |
| wpbot_task_duration_seconds | histogram | action | 任务端到端执行耗时，含 WordPress 调用 |
| wpbot_task_retry_total | counter | reason=timeout、rate_limited、server_error | 重试次数，按可重试原因分类 |
| wpbot_wp_requests_total | counter | code=2xx、4xx、5xx、timeout、network | WordPress API 请求数，code 允许细分为具体状态码 |
| wpbot_wp_request_duration_seconds | histogram | endpoint | 单个 WordPress 端点耗时，endpoint 取路由模板 |
| wpbot_confirmations_total | counter | result=created、consumed、expired、invalidated、rejected | 确认状态机计数，用于评估高风险流程健康度 |
| wpbot_ai_requests_total | counter | result=success、timeout、rate_limited、auth_failed、invalid_response | 模型调用结果分布 |
| wpbot_ai_tokens_total | counter | direction=prompt、completion | 令牌用量，来自服务商返回，用于成本核算 |
| wpbot_queue_depth | gauge | 无 | 当前 QUEUED 与到期可执行的 RETRY_WAIT 任务数 |
| wpbot_reconciliation_pending | gauge | 无 | 当前 NEEDS_RECONCILIATION 任务数，必须人工处理 |
| wpbot_audit_write_failures_total | counter | reason=db_locked、db_error、unknown | 审计写入失败次数，驱动 fail closed 告警 |
| wpbot_session_connected | gauge | channel_account_id | 通道连接状态，1 为已连接，0 为断开；账号数量受控，可接受作为标签 |
| wpbot_up | gauge | 无 | 进程存活恒为 1；用于在重启后区分「无数据」与「值为 0」 |
| wpbot_ready | gauge | 无 | 就绪状态，1 为就绪，0 为未就绪；与 `/readyz` 的 `status` 保持一致 |
| wpbot_build_info | gauge | version | 构建信息，恒为 1；标签仅含版本号，用于对齐部署版本 |

共 19 个指标。wpbot_queue_depth 与 wpbot_reconciliation_pending 由采集时查询 tasks 表得到，查询必须走已建索引（状态与下次执行时间），单次采样超时上限建议 200 毫秒，超时不阻塞主流程、返回上次值并记录日志。

### 6.3 直方图桶建议

| 指标 | 桶边界（秒） | 说明 |
|---|---|---|
| wpbot_wp_request_duration_seconds | 0.1、0.25、0.5、1、2.5、5、10 | 覆盖共享主机的正常响应与超时前的长尾 |
| wpbot_task_duration_seconds | 1、5、15、60、300 | 覆盖含 AI 与多次 WordPress 调用的任务 |

桶边界在压测后用真实分布复核，确认 p50 与 p95 落在中间桶；不允许出现超过 80% 样本挤在同一桶的情况。分位数只允许在采集端用 histogram_quantile 计算，禁止在应用内保存预聚合分位数。

### 6.4 暴露方式

V1.0 为单实例部署，采用拉取模式即可，不需要推送网关。多实例场景不在 V1.0 范围（见 [部署指南](deployment.md) 与 [任务与恢复](queue-and-recovery.md)）。

## 7. 健康检查

三个端点语义必须严格区分，不得互相替代。

| 端点 | 用途 | 默认监听 | 认证 | 失败行为 |
|---|---|---|---|---|
| /healthz | 进程存活 | 容器内网 | 无 | 进程异常时由容器运行时重启 |
| /readyz | 依赖就绪，可接收业务流量 | 容器内网 | 无（默认仅内网可达） | 返回 503，不接收新任务但不退出进程 |
| /metrics | 指标暴露 | 容器内网，仅在 METRICS_ENABLED=true 时开放 | 无（依赖网络隔离） | 不影响业务流程 |

### 7.1 /healthz

- 只判断进程存活与 HTTP 服务可响应，不查询数据库、不访问 WordPress、不调用模型。
- 固定返回 200 与纯文本 `ok`，响应时间目标小于 100 毫秒。
- 禁止在该端点执行迁移、初始化或任何写操作，避免探针风暴放大故障。

### 7.2 /readyz

就绪检查当前覆盖三项，任一失败返回 503：`database`、`migrations`、`config`。响应 JSON 的 `checks` 是布尔映射，明细只写日志，不回显给探针，避免泄漏内部状态。

| 检查项 | 判定 | 失败含义 |
|---|---|---|
| database | 能取得连接并成功写入（`PRAGMA busy_timeout` 内完成） | 数据库不可写、锁争用或文件损坏 |
| migrations | 已应用的最大版本等于二进制内嵌的最大版本，且 checksum 一致 | 迁移未执行、版本不匹配或迁移被篡改 |
| config | 运行期配置复核通过（关键变量已加载、枚举合法） | 配置缺失或非法 |

`channel` 检查（通道连接状态）在 Channel Adapter 落地后（Phase 2）作为第 4 项加入；`ENCRYPTION_KEY` 自检在密钥启用后（Phase 3）并入 `config` 项。扩展规则：**只允许新增 `checks` 键或新增顶层可选字段**，`status` 取值固定为 `ready` 或 `not_ready`，已存在的键语义不得改变。

就绪响应示例（HTTP 200）：

```json
{
  "status": "ready",
  "version": "0.1.0-dev",
  "checks": { "database": true, "migrations": true, "config": true }
}
```

降级响应示例（HTTP 503）：

```json
{
  "status": "not_ready",
  "version": "0.1.0-dev",
  "error_code": "INTERNAL_DB_BUSY",
  "checks": { "database": false, "migrations": true, "config": true }
}
```

约束。

- 响应体只允许布尔、枚举、版本号与错误码；禁止输出站点 URL、用户名、异常堆栈、凭据和文件路径。
- 总检查预算建议 3 秒，单项超时按失败处理，避免探针挂死。
- `/readyz` 失败只表示「不接收新任务」，进程不退出；容器编排应停止向该实例派发流量，而不是杀掉它。
- 迁移未就绪时错误码固定为 `INTERNAL_DB_MIGRATION_PENDING`；数据库写入失败为 `INTERNAL_DB_BUSY` 或 `INTERNAL_ERROR`。

### 7.3 /metrics

- 仅在 METRICS_ENABLED=true 时注册路由；关闭时该路径返回 404，而不是空响应。
- 输出 Prometheus 文本格式；只暴露第 6 节列出的指标，不暴露自定义的任意键值。
- 不在此端点做数据库全表扫描；gauge 的采样与抓取解耦，避免抓取频率放大数据库压力。

### 7.4 网络暴露

- Relay 默认不开放公网管理端口，与 [部署指南](deployment.md) 一致；/healthz、/readyz、/metrics 默认只在容器内网可达。
- 需要外部探针时，只通过反向代理暴露 /healthz 与 /readyz，且必须限制来源网段；/metrics 不允许经公网暴露。
- WordPress 插件侧的 `/wp-json/wpbot/v1/health` 是站点连接检查，属于站点级健康，不是 Relay 的 /healthz 或 /readyz，二者不得混用，见 [API 参考](api-reference.md) 与 [WordPress 插件 API 约定](wordpress-api.md)。
- 不提供带凭据的管理端口用于查看日志或修改状态；排障通过只读日志与审计查询完成。
- 本地联调端点 `POST /dev/message` 只在 `APP_ENV=dev` 且监听地址为环回（`127.0.0.1`、`::1`、`localhost`）时注册，用于在没有真实通道时验证「消息 → 查询 → 回复」闭环；它不是产品接口，生产环境不会注册，也不在通道契约与 API 参考中承诺。

## 8. 告警建议

阈值均为建议初值，需压测与试运行后定稿；V1.0 的告警投递通道（邮件或 Webhook）状态为计划中，先落地指标与阈值判定。

| 条件 | 阈值 | 级别 | 处置 |
|---|---|---|---|
| 队列积压 | wpbot_queue_depth 大于 50 且持续 10 分钟 | P2 警告 | 查 tasks 表中 QUEUED 与 RETRY_WAIT 分布，确认 Worker 是否卡住或被锁阻塞 |
| NEEDS_RECONCILIATION 增长 | wpbot_reconciliation_pending 在 1 小时内增加大于 0 | P1 严重 | 逐条人工核查远端状态，禁止自动重试，记录结论 |
| 连续 WordPress 认证失败 | wpbot_wp_requests_total{code="401"} 或 code="403" 在 5 分钟内达到 3 次 | P1 严重 | 检查凭据与角色，暂停该站点写任务，提示用户轮换 Application Password |
| 模型超时率 | wpbot_ai_requests_total{result="timeout"} 占比超过 20% 且持续 10 分钟 | P2 警告 | 检查服务商状态与网络，降低并发与重试预算，必要时降级为纯命令模式 |
| 审计写入失败 | wpbot_audit_write_failures_total 任意增量 | P0 紧急 | 立即停止写操作，检查磁盘空间与数据库锁，人工恢复后补登记修复事件 |
| 迁移失败 | 启动日志出现 db.migration_failed | P0 紧急 | 停止服务并保留原库，按备份恢复，禁止回滚代码后直接启动旧版本 |
| 通道断连超时 | wpbot_session_connected 为 0 且持续 5 分钟 | P1 严重 | 检查网络与凭据状态，触发重新授权流程，必要时告知用户通道不可用 |
| 服务不就绪 | /readyz 连续 3 次返回 503 | P1 严重 | 按 readyz 明细定位失败项，先看 database 与 migration |

告警必须携带 request_id 或 task_id 样本与对应排障剧本链接，否则排障成本会转嫁到人工检索。同一根因的重复告警应合并，避免通道断连时同时触发队列积压与任务失败两类告警。

## 9. 排障剧本

以下查询与示例命令以 [初始 DDL](sql/0001_init.sql) 为基础，标注「代码落地后生效」。字段名以 DDL 为准，若与 [数据库设计](database-schema.md) 的叙述不一致，以 DDL 为准并回写该文档。任务状态在文档叙述中大写书写（QUEUED、RUNNING、RETRY_WAIT、SUCCEEDED、FAILED、NEEDS_RECONCILIATION），数据库存储为小写枚举值（`'queued'` 等），查询时使用小写。

### 9.1 案例一：WordPress 401 认证失败

**现象**：用户收到「站点认证失败」的回复；任务状态为 FAILED，`last_error_code` 为 WP_AUTH_FAILED；系统未自动重试。

**判定顺序**。

1. 定位任务与错误码。代码落地后生效：

```sql
SELECT id, site_id, action, status, last_error_code, attempt_count, created_at, updated_at
FROM tasks
WHERE site_id = :site_id AND status = 'failed'
ORDER BY updated_at DESC
LIMIT 20;
```

2. 用 task_id 取审计与链路。代码落地后生效：

```sql
SELECT event_type, result, error_code, metadata_json, occurred_at
FROM audit_events
WHERE task_id = :task_id
ORDER BY occurred_at ASC;
```

3. 用 request_id 串日志。代码落地后生效：

```bash
docker compose logs --since 30m relay \
  | grep -F '"request_id":"req_0f3a9c1d2e4b678901234567890abcde"' \
  | grep -E '"(wp\.request_failed|task\.succeeded|task\.failed|permission\.denied)"'
```

4. 看指标判断范围：单站点 401 多为凭据问题；多站点同时 401 需怀疑 Relay 侧认证构造或代理改写。401 与 403 必须区分：401 对应 WP_AUTH_FAILED，对外通常封装为 SITE_CREDENTIALS_INVALID 并在 details.cause 中保留底层码；403 对应 WP_CAPABILITY_DENIED，Relay 层另有 PERM_WP_CAPABILITY_DENIED，二者都说明权限不足而非密码错误，映射规则见 [错误码](error-codes.md) 第 1.4 节。

**处置**。

- 站点侧重新生成 Application Password，按凭据轮换流程更新 Relay 加密存储，写审计，再重跑受影响的只读验证。
- 禁止对 401 自动重试；重复失败会累积为账号锁定或安全插件封禁。
- 若 403，先核对专用 WordPress 用户的角色与 capability，而不是更换密码。

**防复发**：确认 WP_AUTH_FAILED 到用户提示的文案明确可操作；确认告警阈值覆盖连续 401；确认站点凭据到期或轮换有前置通知。

### 9.2 案例二：任务超时进入 NEEDS_RECONCILIATION

**现象**：用户收到的回复为「操作结果不确定，需人工核对，请勿重复执行」；任务状态 NEEDS_RECONCILIATION，错误码为 TASK_TIMEOUT 或 TASK_NEEDS_RECONCILIATION；对应 WordPress 写请求可能已成功。

**判定顺序**。

1. 确认任务与尝试次数。代码落地后生效：

```sql
SELECT id, site_id, action, status, last_error_code, attempt_count,
       json_extract(payload_json, '$.target_id') AS target_id
FROM tasks
WHERE id = :task_id;
```

2. 查该任务的全部审计，确认是否已有成功记录。代码落地后生效：

```sql
SELECT event_type, target_type, target_id, result, error_code, occurred_at
FROM audit_events
WHERE task_id = :task_id
ORDER BY occurred_at ASC;
```

3. 用 task_id 与事件名筛日志。代码落地后生效：

```bash
docker compose logs --since 2h worker \
  | grep -F '"task_id":1042' \
  | grep -E '"(wp\.request_failed|task\.reconciliation_required|task\.retry_scheduled)"'
```

4. 看指标判断影响面：wpbot_reconciliation_pending 是否增长、wpbot_task_duration_seconds 的 p95 是否接近超时阈值、wpbot_wp_requests_total{code="timeout"} 是否同步上升。

**处置**。

- 先查远端真实状态（读取目标文章或评论的当前状态），不盲目重发写请求；这是 [任务与恢复](queue-and-recovery.md) 的硬性要求。
- 已确认远端成功则关闭任务为成功并补写审计结论；确认失败可重新入队并保留幂等键；无法判定则指定人工处理人并记录。
- 任务的人工关闭入口在 V1.0 的具体形态（CLI 或受控接口）状态为计划中，未定前不允许用直接改库替代，避免绕过审计。

**防复发**：核对超时阈值（WP_HTTP_TIMEOUT_MS、TASK_MAX_ATTEMPTS）与 WordPress 实际响应分布；确认幂等键随任务持久化，重放时返回 WP_IDEMPOTENCY_REPLAYED；确认超时（TASK_TIMEOUT）与结果不确定（TASK_NEEDS_RECONCILIATION）分支的提示文案不同。

## 10. 交叉引用

| 文档 | 关系 |
|---|---|
| [错误码](error-codes.md) | 本文引用的 error_code 取值、等级与用户可见文案由错误码目录定义 |
| [隐私与数据保留](privacy-and-retention.md) | 日志与审计的保留周期、PII 处理和解绑删除策略 |
| [数据库设计](database-schema.md) | audit_events、tasks、confirmations、inbound_messages 的字段与索引 |
| [任务与恢复](queue-and-recovery.md) | 任务状态、重试规则、NEEDS_RECONCILIATION 的定义与处理 |
| [确认流程](confirmation-flow.md) | 确认状态机与字段，本文的确认类事件以其为准 |
| [AI 工具契约](ai-tools.md) | 工具白名单与 tool_name 取值，本文 ai.* 与 tool.* 事件以其为准 |
| [权限模型](permissions.md) | permission.denied 的判定依据与角色模型 |
| [通道契约](channel-contract.md) | 通道入站事件结构与 external_message_id 语义，决定 message.* 与 session.* 事件的字段来源 |
| [API 参考](api-reference.md) | WordPress 插件端点、request_id 回传与错误格式，站点事件轮询游标（第 4.15 节） |
| [配置参考](config-reference.md) | METRICS_ENABLED、LOG_LEVEL、LOG_FORMAT、AUDIT_RETENTION_DAYS 等变量 |
| [部署指南](deployment.md) | 网络暴露、探针、备份与升级约束 |
| [WordPress 插件 API 约定](wordpress-api.md) | 站点级健康检查与 Relay 健康检查的边界 |
| [测试与验收](testing.md) | 脱敏、审计 fail closed、恢复与备份的验收用例 |
| [ADR 索引](adr/README.md) | 影响本文档的关键决策，如审计不可篡改与单实例部署约束 |
| [文档索引](README.md) | 文档清单与状态标签约定 |
