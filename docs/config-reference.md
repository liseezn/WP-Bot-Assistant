# 配置与密钥参考

**版本：1.1.0｜文档修订：2026-11-29｜状态：大部分已实现；未实现项见第 10 节**

## 1. 文档目的与范围

### 1.1 目的与状态

本文定义 Relay 的配置契约：变量命名、默认值、取值范围、误配后果、密钥管理与启动校验。代码尚未落地，所有默认值与范围都是**设计基线**，最终以代码实现与 [部署指南](deployment.md) 为准；任何一项在代码中改名或改语义，都必须先改本文再改实现。

代码落地后，本文、`.env.example` 与代码中的配置校验必须三方一致。现有的 `scripts/check-docs.py` 只做登记性检查（对配置项目前为告警级），不能替代人工核对。

### 1.2 与其它文档的关系

| 文档 | 关系 |
|---|---|
| [部署指南](deployment.md) | 配置如何注入、部署拓扑与备份 |
| [安全设计](security.md) | 凭据、SSRF、日志脱敏的约束来源 |
| [可观测性](observability.md) | 日志、指标与 `request_id` 字段定义 |
| [任务、幂等与故障恢复](queue-and-recovery.md) | SQLite、重试、去重保留期的依据 |
| [确认流程](confirmation-flow.md) | 确认有效期与一次性语义 |
| [隐私与数据保留](privacy-and-retention.md) | 保留周期的默认建议 |
| [错误码](error-codes.md) | 校验失败与运行时错误的码值 |

## 2. 命名规则与优先级

### 2.1 命名规则

- 全大写、下划线分隔、ASCII，例如 `AI_TIMEOUT_MS`。
- 按域加前缀，同一域的配置集中声明，不出现无前缀散项：

| 前缀 | 域 | 示例 |
|---|---|---|
| `APP_` | 应用环境 | `APP_ENV` |
| `LOG_` | 日志 | `LOG_LEVEL` |
| `HTTP_` | HTTP 监听与入口 | `HTTP_LISTEN_ADDR` |
| `DB_` | SQLite 持久化 | `DATABASE_PATH`、`DB_BUSY_TIMEOUT_MS` |
| `ENCRYPTION_` | 本地加密密钥 | `ENCRYPTION_KEY` |
| `ILINK_` | 通道适配 | `ILINK_SESSION_FILE` |
| `AI_` | 模型服务 | `AI_MODEL` |
| `WP_` | WordPress 站点调用 | `WP_HTTP_TIMEOUT_MS` |
| `SSRF_` | 出站地址策略 | `SSRF_ALLOW_PRIVATE_NETWORKS` |
| `CONFIRMATION_` | 高风险确认 | `CONFIRMATION_TTL_SECONDS` |
| `TASK_` | 任务与重试 | `TASK_MAX_ATTEMPTS` |
| `DEDUP_` | 消息去重 | `DEDUP_RETENTION_HOURS` |
| `AUDIT_` | 审计与证据保留 | `AUDIT_RETENTION_DAYS` |
| `CONVERSATION_` | 会话与对话正文保留 | `CONVERSATION_RETENTION_DAYS` |
| `RATE_` | 限流 | `RATE_LIMIT_PER_MINUTE` |
| `METRICS_` | 指标端点 | `METRICS_ENABLED` |

- 时间单位写进变量名后缀（`_MS`、`_SECONDS`、`_HOURS`、`_DAYS`），值本身是纯数字，不写 `5s` 这类带单位的字符串。
- 路径一律用绝对路径；容器内统一使用 `/data` 前缀。
- 敏感项的变量名不带密钥语义之外的花样（不要 `AI_API_KEY_2`、`KEY_NEW` 这类临时名）。

### 2.2 优先级

1. 环境变量（最高）
2. 配置文件
3. 内置默认值（最低）

同名时高优先级覆盖低优先级，不做合并或累加。配置文件的位置与格式（是否支持 `--config`）尚未定稿，定稿后补入本节；在那之前只使用环境变量与 Secret 文件，不要依赖未定义的配置文件行为。

### 2.3 启动即校验与 fail closed

- 所有配置在启动时一次性校验，校验失败立即退出，退出码非零，不进入半可用状态。
- 校验失败只输出**变量名与失败原因**，绝不输出变量值。
- 非法配置不允许“降级为默认值”或“打警告后继续”。合法但高风险的取值（例如 `prod` 下打开 `SSRF_ALLOW_PRIVATE_NETWORKS`）不属于非法配置，但必须在启动日志与审计中显式记录，并留有评审依据。
- 运行时错误码见 [错误码](error-codes.md)，启动期配置错误的统一入口是 `CFG_INVALID`。

### 2.4 变更与重启

- 除特别说明外，配置在启动时读取并缓存，修改后必须重启进程生效；不承诺热更新。
- 日志等级是否会支持运行时调整属于计划中能力，在实现说明写入本文之前不要依赖。
- 修改保留周期（`CONVERSATION_RETENTION_DAYS`、`AUDIT_RETENTION_DAYS`、`DEDUP_RETENTION_HOURS`）只影响后续清理任务的判定；历史数据是否立即清理取决于清理任务实现（计划中），不要为“立刻生效”手工删库。
- 修改 `DB_WAL_ENABLED`、`DATABASE_PATH` 属于需要停机窗口的变更：先备份，再改配置，再启动并验证。

### 2.5 取值约定

| 约定 | 说明 |
|---|---|
| 布尔值 | 接受 `true` / `false` / `1` / `0`（大小写不敏感，已由实现确认）；`yes`、`on` 等拼写非法，启动即退出 |
| 空字符串 | 与“未设置”含义不同。必填项显式设为空字符串视为非法；`AI_BASE_URL` 显式为空表示使用 Provider 官方端点 |
| 数值范围 | 超出范围视为非法并退出，不静默截断 |
| 枚举值 | 必须命中白名单；拼写错误直接失败，不做模糊匹配 |
| 路径 | 使用绝对路径；相对路径是否解析以代码为准，文档不依赖相对路径 |

## 3. 主配置表

表中「敏感」指该值泄露后是否直接造成安全风险，敏感项不得出现在日志、错误信息、URL、模型上下文与仓库中。

### 3.1 应用与日志

| 名称 | 类型 | 必填 | 默认 | 敏感 | 说明 |
|---|---|---|---|---|---|
| `APP_ENV` | enum | 是 | 无，必须显式设置 | 否 | 取值 `dev`、`test`、`prod`。决定默认日志等级、限流与风险策略的评审要求。不在白名单直接退出；误配为 `prod` 会让本地误用生产策略 |
| `LOG_LEVEL` | enum | 否 | `info` | 否 | 取值 `debug`、`info`、`warn`、`error`。`debug` 放大日志量与泄漏风险，生产禁用；非法值启动失败，不降级为 `info` |
| `LOG_FORMAT` | enum | 否 | `json` | 否 | 取值 `json`、`text`。生产用 `json` 便于采集与检索；改成 `text` 会导致日志管道解析失败 |
| `DEBUG_LOG_MESSAGE_BODY` | bool | 否 | `false` | 是（会记录正文片段） | 正文级调试开关，与 `LOG_LEVEL` 职责不同：调高等级不等于允许记录正文。默认关闭；`prod` 下为 `true` 必须拒绝启动；开启与关闭都要审计，实现需支持自动到期（建议 30 分钟），见 [可观测性](observability.md) 第 3.3 节 |

### 3.2 HTTP 与数据库

| 名称 | 类型 | 必填 | 默认 | 敏感 | 说明 |
|---|---|---|---|---|---|
| `HTTP_LISTEN_ADDR` | string（host:port） | 否 | `127.0.0.1:8080` | 否 | 管理端点监听地址。默认只监听环回；改成 `0.0.0.0` 会把健康检查、指标等端点暴露到网络，必须有反向代理与访问控制。非法地址启动失败 |
| `DATABASE_PATH` | path | 是 | 无 | 否 | SQLite 文件绝对路径，容器内如 `/data/wpbot.db`。父目录不存在时以 `0700` 创建，数据库文件以 `0600` 创建；不可写时退出，不自动降级为内存库。指向临时容器文件系统会随重启丢数据 |
| `DB_BUSY_TIMEOUT_MS` | int（毫秒） | 否 | `5000` | 否 | 建议 1000 至 30000。过小会在并发写时频繁触发 `INTERNAL_DB_BUSY`；过大让请求长时间挂起 |
| `DB_WAL_ENABLED` | bool | 否 | `false` | 否 | 需先确认文件系统兼容（网络卷、部分 overlay 文件系统上 WAL 有风险）再开启。开启后备份必须包含 WAL 文件，见 [任务、幂等与故障恢复](queue-and-recovery.md)。`journal_mode` 是库级持久设置：关闭本开关不会把已有 WAL 库降级，变更需停机窗口 |

### 3.3 加密与密钥

| 名称 | 类型 | 必填 | 默认 | 敏感 | 说明 |
|---|---|---|---|---|---|
| `ENCRYPTION_KEY` | secret | 与下一项二选一 | 无 | 是 | 用于加密 SQLite 中的敏感字段。泄露等于本地敏感数据泄露；出现在日志、镜像或仓库即按安全事故处理 |
| `ENCRYPTION_KEY_FILE` | path（Secret 文件） | 与上一项二选一 | 无 | 是 | 文件内容为与 `ENCRYPTION_KEY` 相同编码的密钥。文件 `0600`、所在目录 `0700`、属主为服务账号。两项同时设置视为非法配置 |

### 3.4 通道适配

| 名称 | 类型 | 必填 | 默认 | 敏感 | 说明 |
|---|---|---|---|---|---|
| `ILINK_SDK` | enum | 是 | 无 | 否 | 允许值来自 Phase 0 验证报告登记的 SDK 标识，见 [iLink 验证计划](ilink-validation.md)。未登记值拒绝启动，避免运行不可追踪的通道实现 |
| `ILINK_CREDENTIAL_REF` | string（引用） | 是 | 无 | 否 | 指向受管凭据的引用（环境变量名或 Secret 文件路径），**不是凭据本身**。写错指向会导致认证失败；把真实凭据直接写进该变量等于绕过凭据管理 |
| `ILINK_SESSION_FILE` | path | 否 | `/data/ilink/session.json` | 是 | 通道会话文件，含登录态。必须 `0600`，不得提交、不得烘焙进镜像。丢失需要重新授权；被他人读取等于账号被接管 |
| `ILINK_RECONNECT_BACKOFF_MS` | int（毫秒） | 否 | `5000` | 否 | 建议 500 至 600000。过小会在断线时形成重连风暴，触发通道侧限流或封禁；过大导致断线后长时间不可用 |

**实现状态：**通道可在管理台 `/admin` 运行时启停（无需重启）：扫码后点「启动通道」。凭据文件已存在或 `ILINK_SDK` 非空时，Relay 启动会自动尝试启动通道（`lib-x/ilink@v0.2.0`，见 [ADR-0009](adr/0009-ilink-sdk-selection.md)），失败只告警、不阻止服务启动；为空时仍可在管理台手动启动。凭据文件由管理台扫码或 `wpbot-relay channel login` 生成，必须是 0600 的 JSON（`bot_token` + 可选 `baseurl`）。

- `ILINK_SESSION_FILE` 当前为保留配置：上游 SDK 不持久化轮询游标，文件暂不被读写；重启补偿语义待 IL-05 验证。
- `ILINK_RECONNECT_BACKOFF_MS` 当前为保留配置：上游 SDK 对轮询错误使用固定 2 秒退避，配置已校验但尚未接线。
- 真实通道能力（登录、收发、重连、限流）尚未验证，IL-01 至 IL-12 为 NOT TESTED；不得据配置项存在宣称可用。

### 3.5 AI Provider 与编排

| 名称 | 类型 | 必填 | 默认 | 敏感 | 说明 |
|---|---|---|---|---|---|
| `AI_ENABLED` | bool | 否 | `false` | 否 | 是否启用自然语言编排。为 `false` 时只走确定性命令，本组其余变量全部忽略；为 `true` 时 `AI_PROVIDER`、`AI_API_KEY`、`AI_MODEL` 必填，缺一不可启动（不允许“配置了但静默不生效”） |
| `AI_PROVIDER` | enum | `AI_ENABLED=true` 时是 | 无 | 否 | 白名单：`openai`、`deepseek`、`openai_compatible`。前两者使用官方端点（`https://api.openai.com/v1`、`https://api.deepseek.com/v1`），`openai_compatible` 必须显式提供 `AI_BASE_URL`。未登记值拒绝启动，避免把请求发往未知端点 |
| `AI_BASE_URL` | URL | 否 | 空（使用 Provider 官方端点） | 否 | 必须 HTTPS，且不得内嵌用户名口令、不得带查询串或片段。指向非官方或 HTTP 端点会把用户文本与提示词发给未核实对象；SSRF 与 TLS 约束同 [安全设计](security.md) |
| `AI_API_KEY` | secret | `AI_ENABLED=true` 时是 | 无 | 是 | 只从环境变量或 Secret 文件注入。泄露导致费用与数据风险；不得出现在 URL、日志、错误信息、模型上下文与仓库 |
| `AI_MODEL` | string | `AI_ENABLED=true` 时是 | 无 | 否 | 必须是官方文档核实过的模型 ID（≤128 字符、不含空白）；显式空字符串非法，不允许回退到默认模型。模型不可用时返回 `AI_PROVIDER_ERROR` |
| `AI_TIMEOUT_MS` | int（毫秒） | 否 | `30000` | 否 | 取值 1000 至 120000。过短导致频繁 `AI_TIMEOUT`；过长会拉长单条消息的处理时间 |
| `AI_MAX_OUTPUT_TOKENS` | int | 否 | `1024` | 否 | 取值 0 至 1000000；**0 表示不限制**（不下发 `max_tokens`）。过小导致输出截断、结构化解析失败（`AI_INVALID_OUTPUT`） |
| `AI_CONTEXT_TURNS` | int | 否 | `10` | 否 | 取值 0 至 10000；**0 表示不限制**（保留全部轮次）。AI 自然语言多轮上下文轮数；也支持后台「配置」页热更新（`ai.context_turns`） |

请求格式是 OpenAI 兼容的 Chat Completions（`POST {base}/chat/completions`，`temperature=0`，`max_tokens` 取 `AI_MAX_OUTPUT_TOKENS`），因此 `AI_PROVIDER` 登记的端点必须接受该格式。模型输出契约与工具白名单见 [AI 工具契约](ai-tools.md)；输出不是合法 JSON 时返回 `AI_INVALID_OUTPUT`，不做“尽力修复”。

### 3.6 WordPress 与 SSRF

| 名称 | 类型 | 必填 | 默认 | 敏感 | 说明 |
|---|---|---|---|---|---|
| `WP_HTTP_TIMEOUT_MS` | int（毫秒） | 否 | `15000` | 否 | 单次站点请求超时。过短把慢站点误判为失败；过长占用 Worker 并拖慢任务队列 |
| `WP_MAX_BODY_BYTES` | int（字节） | 否 | `262144` | 否 | 请求与响应体上限，默认 256 KiB，与插件侧默认值一致（取两者较小值）。过大增加内存占用与注入面；上限不一致会出现一侧接受、另一侧拒绝 |
| `WP_PER_PAGE_MAX` | int | 否 | `50` | 否 | 分页上限，取值 1 至 100；插件可能限制更小，实际取两者较小值。过大导致响应超时；0 或负数非法 |
| `SSRF_ALLOW_PRIVATE_NETWORKS` | bool | 否 | `false` | 否 | 默认拒绝环回、私网、链路本地与云元数据地址。仅自托管网络模式显式开启，且必须在启动日志与审计中标注；长期开启等于取消 SSRF 防线 |

### 3.7 确认、任务与去重

| 名称 | 类型 | 必填 | 默认 | 敏感 | 说明 |
|---|---|---|---|---|---|
| `CONFIRMATION_TTL_SECONDS` | int（秒） | 否 | `300` | 否 | 建议 60 至 900。过长给重放留窗口；过短让用户来不及确认，产生大量 `CONFIRM_EXPIRED` |
| `TASK_MAX_ATTEMPTS` | int | 否 | `5` | 否 | 建议 1 至 10。只对网络超时、限流与临时 5xx 计数；过大放大写操作重复风险；过小让可恢复错误直接失败 |
| `TASK_BACKOFF_BASE_MS` | int（毫秒） | 否 | `2000` | 否 | 指数退避基数，必须带随机抖动并遵守 `Retry-After`。过小形成重试风暴；过大拖长恢复时间 |
| `SITE_EVENTS_POLL_SECONDS` | int（秒） | 否 | `60` | 否 | 站点事件轮询间隔，取值 10 至 3600。过小增加站点负载与限流风险；过大放大事件延迟；单实例顺序轮询，间隔与站点数共同决定一轮耗时 |
| `DEDUP_RETENTION_HOURS` | int（小时） | 否 | `72` | 否 | 必须覆盖通道最大重试/补投周期，该周期未验证前不得缩短；低于通道窗口会重复执行写操作 |

### 3.8 保留、限流与指标

| 名称 | 类型 | 必填 | 默认 | 敏感 | 说明 |
|---|---|---|---|---|---|
| `CONVERSATION_RETENTION_DAYS` | int（天） | 否 | `30` | 否 | 对话正文与上下文保留期，默认取自 [隐私与数据保留](privacy-and-retention.md)。缩短需同步更新对外披露；0 是否表示不保存正文待代码确认 |
| `AUDIT_RETENTION_DAYS` | int（天） | 否 | `90` | 否 | 操作审计保留期。不得短于故障排查与合规所需窗口；改小前先确认已归档的必要证据 |
| `RATE_LIMIT_PER_MINUTE` | int（次/分钟） | 否 | `30` | 否 | Relay 入站全局限流，超限返回 `RATE_LIMITED` 并附 `Retry-After`；与插件侧按 WordPress 用户维度的限流不是同一层。过大失去保护；过小影响正常使用与验收 |
| `METRICS_ENABLED` | bool | 否 | `false` | 否 | 是否暴露指标端点。开启会增加信息暴露面；生产启用需限制监听地址与访问控制，并确保标签不含用户标识与正文 |

## 4. 分环境建议

### 4.1 建议表

以下为设计建议，不是已验证的运行结果。

| 配置项 | dev | test | prod |
|---|---|---|---|
| `APP_ENV` | `dev` | `test` | `prod` |
| `LOG_LEVEL` | `debug`（排障后恢复 `info`） | `info` | `info`（临时 `debug` 需审批并限时） |
| `LOG_FORMAT` | `json`（本地可临时 `text`） | `json` | `json` |
| `DEBUG_LOG_MESSAGE_BODY` | 默认 `false`，排障时临时开启 | `false` | 必须 `false`，为 `true` 拒绝启动 |
| `DB_WAL_ENABLED` | `true`（本地文件系统） | `true` | 默认 `false`；确认文件系统与备份方案后再开启 |
| `SSRF_ALLOW_PRIVATE_NETWORKS` | `true` 仅当测试站点在私网，用完即关 | `false`，需要时按用例临时开启 | `false`；自托管网络模式需评审并留审计 |
| `AI_MODEL` | 官方文档核实的最小可用模型 | 与 dev 一致 | 与 test 一致，不跟随供应商默认值漂移 |
| `METRICS_ENABLED` | `false` | `false` | `true` 仅在内网监听并受限访问时 |
| `ENCRYPTION_KEY` 来源 | 本地 `.env` 或 `0600` 文件 | CI Secret，一次性注入，不持久化 | 编排 Secret 或 `ENCRYPTION_KEY_FILE` 只读挂载 |
| `AI_API_KEY` 来源 | 本地 `.env` 或 `0600` 文件 | CI Secret | Secret 挂载，不进镜像、不进配置仓库 |
| `HTTP_LISTEN_ADDR` | `127.0.0.1:8080` | `127.0.0.1:8080` | 环回监听 + 反向代理，不直接监听公网 |
| `DATABASE_PATH` | `.local/data/wpbot.db` | 临时卷，用例结束即销毁 | 持久卷 `/data/wpbot.db`，独立备份 |
| `RATE_LIMIT_PER_MINUTE` | `120`（本地放宽） | `30` | `30`，按真实用量评估后收紧 |
| `CONFIRMATION_TTL_SECONDS` | `300` | `120`（便于测过期） | `300`，不改大以免扩大重放窗口 |

### 4.2 生产列的最小暴露原则

`prod` 列的共同目标是缩小暴露面与误操作面：

- 监听地址只到环回，外部访问经反向代理并带鉴权。
- 指标默认关闭，开启时只在内网监听；指标标签不含用户标识与正文，链路串联靠日志里的 `request_id`，不要塞进标签。
- SSRF 私网开关保持关闭；确需内网站点时走显式的自托管网络模式评审。
- 日志固定 `json`，默认不记录完整消息正文与任何凭据。
- 密钥只从 Secret 注入，不落盘为明文配置；轮换记录留档。
- 保留周期与对外隐私说明保持一致，改配置与改披露在同一个变更里完成。

## 5. 密钥管理

### 5.1 注入方式

| 方式 | 适用环境 | 要求 | 风险 |
|---|---|---|---|
| 环境变量（compose `env_file`、编排 Secret 变量） | dev、单机部署 | 变量不进镜像、不进 Git；进程环境对同机高权限用户可见 | 崩溃转储、进程列表与调试工具可能带出值 |
| Secret 文件（`ENCRYPTION_KEY_FILE`、通道凭据文件） | prod 优先 | 文件 `0600`、目录 `0700`、属主为服务账号、只读挂载 | 卷备份与快照可能复制密钥，需单独加密 |
| 命令行参数 | 不推荐 | 只允许一次性排障，事后退滚 | 进入 shell 历史与进程列表 |

禁止：把密钥写进 `docker-compose.yml`、镜像层、`.env.example`、文档示例、issue 或聊天记录。

### 5.2 互斥规则

- `ENCRYPTION_KEY` 与 `ENCRYPTION_KEY_FILE` 必须**恰好设置一个**。
- 两个都设置：非法配置，退出。
- 两个都不设置：非法配置，退出；不存在“自动生成临时密钥”的降级路径，因为临时密钥会让既有加密数据不可读。
- 两种方式的编码必须一致；具体编码（base64 或 hex）与是否支持密钥版本号以代码落地后的实现说明为准（计划中）。

### 5.3 密钥要求与生成

- 长度 32 字节（256 位）随机值，建议 base64 或 hex 编码。
- 生成命令（本地示例，不要把输出贴进任何文档）：

```bash
openssl rand -base64 32
```

- 禁止使用口令、短语、日期、示例值或环境名拼出的弱密钥。
- 不同环境使用不同密钥；禁止 dev/test 复用 prod 密钥，也禁止把同一密钥同时用于加密与签名。
- 具体加密算法、是否使用 KDF、密文格式与字段级版本管理，以代码落地后的实现说明为准（计划中）。

### 5.4 轮换步骤

1. 备份数据库与配置，备份文件加密并保存到独立位置。
2. 生成新密钥并记录引入时间、负责人在内的轮换记录（不记录密钥值）。
3. 用轮换工具按旧密钥解密、新密钥重加密敏感字段。该工具尚未设计（计划中），在工具可用前不得在生产手工替换密钥。
4. 过渡窗口内保留旧密钥的只读解密能力，避免存量数据不可读；窗口长度与实现细节待定。
5. 更新注入位置（环境变量或 Secret 文件），重启 Relay。
6. 按 5.5 验证通过后撤销旧密钥。

直接替换环境变量而不重加密，会导致既有敏感字段不可读；这是轮换中最常见的破坏性错误。

### 5.5 轮换后验证

- 读取一条加密字段（如站点凭据引用）成功，业务侧无解密错误。
- 启动日志无校验失败项，错误码中无 `CFG_INVALID`。
- 抽查日志与审计，确认没有出现密钥片段或明文凭据。
- 用新密钥环境执行一次备份与恢复演练，确认恢复后仍可解密。
- 确认旧密钥已失效（旧密钥单独启动应当无法读取数据）。

### 5.6 禁令

不得将密钥或凭据写入：URL 查询串、日志与错误信息、指标标签、模型上下文与提示词、issue/PR 正文与截图、`.env.example`、镜像与 compose 文件、文档示例。

## 6. 配置与文档对应关系

章节编号可能随文档修订调整，下表以文件为锚点；具体章节名以对应文档实际标题为准。

| 配置项 | 相关文档 | 关注内容 |
|---|---|---|
| `APP_ENV` | [部署指南](deployment.md) | 环境划分与发布门槛 |
| `LOG_LEVEL` | [可观测性](observability.md)、[安全设计](security.md) | 等级语义、日志脱敏 |
| `LOG_FORMAT` | [可观测性](observability.md) | 结构化字段与采集 |
| `DEBUG_LOG_MESSAGE_BODY` | [可观测性](observability.md) 第 3.3 节 | 正文级调试开关的审计、到期与生产禁用 |
| `HTTP_LISTEN_ADDR` | [部署指南](deployment.md)、[安全设计](security.md) | 网络暴露面、默认拒绝 |
| `DATABASE_PATH` | [部署指南](deployment.md)、[任务、幂等与故障恢复](queue-and-recovery.md) | 持久卷、SQLite 要求 |
| `DB_BUSY_TIMEOUT_MS` | [任务、幂等与故障恢复](queue-and-recovery.md) | 并发写与忙等待 |
| `DB_WAL_ENABLED` | [任务、幂等与故障恢复](queue-and-recovery.md)、[部署指南](deployment.md) | WAL 与备份一致性 |
| `ENCRYPTION_KEY` | [安全设计](security.md) | 凭据与静态加密 |
| `ENCRYPTION_KEY_FILE` | [安全设计](security.md)、[部署指南](deployment.md) | Secret 注入与文件权限 |
| `ILINK_SDK` | [通道契约](channel-contract.md)、[iLink 验证计划](ilink-validation.md) | 通道实现登记与能力边界 |
| `ILINK_CREDENTIAL_REF` | [安全设计](security.md) | 凭据引用与最小权限 |
| `ILINK_SESSION_FILE` | [安全设计](security.md)、[可观测性](observability.md) | 会话凭据保护与日志禁写 |
| `ILINK_RECONNECT_BACKOFF_MS` | [通道契约](channel-contract.md) | 重连与限流风险 |
| `AI_ENABLED` | [AI 工具契约](ai-tools.md)、[路线图](roadmap.md) | 自然语言编排开关与降级行为 |
| `AI_PROVIDER` | [AI 工具契约](ai-tools.md)、[隐私与数据保留](privacy-and-retention.md) | 供应商披露与数据最小化 |
| `AI_BASE_URL` | [安全设计](security.md)、[隐私与数据保留](privacy-and-retention.md) | TLS 与数据出境 |
| `AI_API_KEY` | [安全设计](security.md) | 凭据不进入模型上下文 |
| `AI_MODEL` | [AI 工具契约](ai-tools.md)、[路线图](roadmap.md) | 模型核实与工具调用契约 |
| `AI_TIMEOUT_MS` | [错误码](error-codes.md)、[可观测性](observability.md) | `AI_TIMEOUT` 与超时观测 |
| `AI_MAX_OUTPUT_TOKENS` | [AI 工具契约](ai-tools.md)、[错误码](error-codes.md) | 结构化输出与 `AI_INVALID_OUTPUT` |
| `WP_HTTP_TIMEOUT_MS` | [WordPress API 约定](wordpress-api.md)、[错误码](error-codes.md) | 请求约定与 `SITE_UNREACHABLE` |
| `WP_MAX_BODY_BYTES` | [API 参考](api-reference.md)、[安全设计](security.md) | body 上限与输入校验 |
| `WP_PER_PAGE_MAX` | [WordPress API 约定](wordpress-api.md) | 分页上限 |
| `SSRF_ALLOW_PRIVATE_NETWORKS` | [安全设计](security.md) | SSRF 与 DNS rebinding |
| `CONFIRMATION_TTL_SECONDS` | [确认流程](confirmation-flow.md)、[安全设计](security.md) | 确认过期与重放窗口 |
| `TASK_MAX_ATTEMPTS` | [任务、幂等与故障恢复](queue-and-recovery.md) | 重试边界 |
| `TASK_BACKOFF_BASE_MS` | [任务、幂等与故障恢复](queue-and-recovery.md) | 退避与抖动 |
| `SITE_EVENTS_POLL_SECONDS` | [API 参考](api-reference.md) 第 4.15 节、[ADR-0003](adr/0003-relay-outbound-polling.md) | 站点事件轮询间隔与游标推进 |
| `DEDUP_RETENTION_HOURS` | [任务、幂等与故障恢复](queue-and-recovery.md) | 消息去重窗口 |
| `CONVERSATION_RETENTION_DAYS` | [隐私与数据保留](privacy-and-retention.md) | 对话正文保留 |
| `AUDIT_RETENTION_DAYS` | [隐私与数据保留](privacy-and-retention.md)、[可观测性](observability.md) | 审计保留与证据 |
| `RATE_LIMIT_PER_MINUTE` | [安全设计](security.md)、[错误码](error-codes.md) | 限流与 `RATE_LIMITED` |
| `METRICS_ENABLED` | [可观测性](observability.md)、[部署指南](deployment.md) | 指标暴露面 |

## 7. 启动校验清单与失败示例

### 7.1 校验清单

启动时必须逐项通过，任一失败即退出：

1. 必填项已设置：`APP_ENV`、`DATABASE_PATH`、`ENCRYPTION_KEY` 或 `ENCRYPTION_KEY_FILE`；`AI_PROVIDER`、`AI_API_KEY`、`AI_MODEL` 仅在 `AI_ENABLED=true` 时必填；`ILINK_*` 在通道适配器接入后启用（当前不校验，见第 10 节）。
2. 枚举命中白名单：`APP_ENV`、`LOG_LEVEL`、`LOG_FORMAT`、`AI_PROVIDER`、`ILINK_SDK`。
3. 数值在范围内：确认有效期、重试次数、退避基数、去重与保留期、分页上限、限流阈值均为正整数且在建议区间内。
4. 路径可用：`DATABASE_PATH` 父目录存在且可写；`ILINK_SESSION_FILE` 父目录存在；`ENCRYPTION_KEY_FILE` 可读、非空、权限不宽于 `0600`。
5. 互斥关系成立：`ENCRYPTION_KEY` 与 `ENCRYPTION_KEY_FILE` 恰好一个。
6. URL 合法：`AI_BASE_URL` 为空或为合法 HTTPS URL；存在内嵌用户名口令、非 HTTPS、非 http(s) 协议均视为非法。
7. 敏感项不回显：任何日志、错误信息与退出提示只出现变量名，不出现值。
8. 高风险开关留痕：`SSRF_ALLOW_PRIVATE_NETWORKS=true`、`METRICS_ENABLED=true` 在 `prod` 下必须有显式记录与评审依据（具体阻断策略以代码为准）。

### 7.2 失败示例

| 场景 | 启动行为 | 日志应包含 | 日志不得包含 |
|---|---|---|---|
| 未设置 `ENCRYPTION_KEY` 与 `ENCRYPTION_KEY_FILE` | 退出，非零退出码 | `CFG_INVALID` 与缺失的变量名 | 任何密钥值 |
| 同时设置 `ENCRYPTION_KEY` 与 `ENCRYPTION_KEY_FILE` | 退出 | 互斥校验失败与两个变量名 | 任何密钥值 |
| `DATABASE_PATH` 父目录不可写 | 退出，不创建内存库替代 | 路径校验失败与路径本身 | 凭据、完整堆栈中的敏感上下文 |
| `AI_ENABLED=true` 但未设置 `AI_API_KEY` | 退出 | `AI_API_KEY` 缺失（required when AI_ENABLED=true） | 用空密钥继续启动 |
| `AI_MODEL` 为空字符串（`AI_ENABLED=true`） | 退出 | 必填项为空 | 静默回退到默认模型 |
| `APP_ENV=production` | 退出 | 白名单不匹配，列出允许值 | 猜测为 `prod` 后继续启动 |
| `AI_BASE_URL=http://...` | 退出 | 要求 HTTPS | 把请求发往明文端点 |
| `LOG_LEVEL=verbose` | 退出 | 枚举非法 | 降级为 `info` 后继续 |
| `DEBUG_LOG_MESSAGE_BODY=true`（`prod`） | 退出，拒绝启动 | 风险提示与违规变量名 | 记录正文或静默放行 |
| `SSRF_ALLOW_PRIVATE_NETWORKS=true`（`prod`） | 启动，但记录警告并按实现留审计 | 风险提示与策略来源 | 当作普通配置静默通过 |

示意日志（字段名以 [可观测性](observability.md) 为准，不是已验证输出）：

```json
{
  "level": "error",
  "error_code": "CFG_INVALID",
  "message": "config validation failed",
  "details": {
    "variable": "ENCRYPTION_KEY_FILE",
    "reason": "not readable or permission too broad"
  }
}
```

## 8. `.env.example` 示例

以下内容仅作占位符示例，禁止写入任何真实值。示例文件本身应提交入库，真实 `.env` 永不提交。

```dotenv
# WP Bot Assistant 配置占位示例（与仓库根目录 .env.example 对应）
# 复制为 .env 后在本地填写；.env 必须被 .gitignore 忽略

# 应用与日志
APP_ENV=dev
LOG_LEVEL=info
LOG_FORMAT=json
# 排障用：生产必须为 false，为 true 时服务拒绝启动
DEBUG_LOG_MESSAGE_BODY=false

# HTTP 与数据库
HTTP_LISTEN_ADDR=127.0.0.1:8080
DATABASE_PATH=/data/wpbot.db
DB_BUSY_TIMEOUT_MS=5000
DB_WAL_ENABLED=false

# 加密密钥：与 ENCRYPTION_KEY_FILE 二选一，不得同时设置
ENCRYPTION_KEY=<set-me>
# ENCRYPTION_KEY_FILE=/run/secrets/wpbot-encryption-key

# 通道适配
ILINK_SDK=<set-me>
ILINK_CREDENTIAL_REF=<set-me>
ILINK_SESSION_FILE=/data/ilink/session.json
ILINK_RECONNECT_BACKOFF_MS=5000

# AI Provider
AI_PROVIDER=<set-me>
AI_BASE_URL=
AI_API_KEY=<set-me>
AI_MODEL=<set-me>
AI_TIMEOUT_MS=30000
AI_MAX_OUTPUT_TOKENS=1024

# WordPress 与 SSRF
WP_HTTP_TIMEOUT_MS=15000
WP_MAX_BODY_BYTES=262144
WP_PER_PAGE_MAX=50
SSRF_ALLOW_PRIVATE_NETWORKS=false

# 确认、任务与去重
CONFIRMATION_TTL_SECONDS=300
TASK_MAX_ATTEMPTS=5
TASK_BACKOFF_BASE_MS=2000

# 站点事件轮询（10–3600 秒）
SITE_EVENTS_POLL_SECONDS=60
DEDUP_RETENTION_HOURS=72

# 保留、限流与指标
CONVERSATION_RETENTION_DAYS=30
AUDIT_RETENTION_DAYS=90
RATE_LIMIT_PER_MINUTE=30
METRICS_ENABLED=false
```

## 9. 管理台热更新（/admin）

已登录管理员可在 `/admin` 的「运行配置」面板修改下表项，保存后新请求立即生效；敏感值用 `ENCRYPTION_KEY` 加密存库，接口只回显是否已配置。

| 管理台键 | 对应环境变量 | 生效方式 |
|---|---|---|
| `ai.enabled` / `ai.provider` / `ai.base_url` / `ai.api_key` / `ai.model` / `ai.timeout_ms` / `ai.max_output_tokens` | `AI_*` | 保存后重建模型客户端并替换编排器 |
| `rate_limit.per_minute` | `RATE_LIMIT_PER_MINUTE` | 下一次消息处理生效 |
| `confirmation.ttl_seconds` | `CONFIRMATION_TTL_SECONDS` | 新的确认提案生效（已存在确认保持原过期时间） |
| `dedup.retention_hours` | `DEDUP_RETENTION_HOURS` | 新入站消息生效 |
| `wp.http_timeout_ms` / `wp.per_page_max` | `WP_HTTP_TIMEOUT_MS` / `WP_PER_PAGE_MAX` | 下次站点调用生效 |
| `ssrf.allow_private_networks` | `SSRF_ALLOW_PRIVATE_NETWORKS` | 下次站点客户端创建生效（高风险，需评审依据） |
| `site_events.poll_seconds` | `SITE_EVENTS_POLL_SECONDS` | 下一次轮询等待生效 |

以下仍只能通过环境变量 + 重启修改（不在热更新范围）：`APP_ENV`、`HTTP_LISTEN_ADDR`、`DATABASE_PATH`、`LOG_*`、`ENCRYPTION_KEY`/`ENCRYPTION_KEY_FILE`、`ILINK_*`（适配器启停需重启）、`TASK_*`（Worker 启动参数）。

## 10. 实现状态（文档项与代码对照）

以下变量已在本文定义，但**当前代码尚未读取**；不要据此配置生产环境，也不要认为它们会生效：

| 变量 | 状态 | 说明 |
|---|---|---|
| `ILINK_SESSION_FILE` | 保留 | 已校验与登记，但上游 SDK 不持久化游标，当前不读写；重启补偿待 IL-05 验证 |
| `ILINK_RECONNECT_BACKOFF_MS` | 保留 | 已校验，上游 SDK 固定 2 秒退避，配置尚未接线 |
| `DEBUG_LOG_MESSAGE_BODY` | 未实现 | 正文级调试开关尚未接入日志层；当前不会记录消息正文 |
| `CONVERSATION_RETENTION_DAYS` | 未实现 | 清理任务尚未实现；当前不落对话正文 |
| `AUDIT_RETENTION_DAYS` | 未实现 | 审计只追加、不自动清理；保留期策略待清理任务实现 |

其他已实现范围（与代码一致）：`APP_ENV`、`LOG_LEVEL`、`LOG_FORMAT`、`HTTP_LISTEN_ADDR`、`DATABASE_PATH`、`DB_BUSY_TIMEOUT_MS`、`DB_WAL_ENABLED`、`METRICS_ENABLED`、`ENCRYPTION_KEY`/`ENCRYPTION_KEY_FILE`、`WP_HTTP_TIMEOUT_MS`、`WP_MAX_BODY_BYTES`、`WP_PER_PAGE_MAX`、`SSRF_ALLOW_PRIVATE_NETWORKS`、`DEDUP_RETENTION_HOURS`、`RATE_LIMIT_PER_MINUTE`、`CONFIRMATION_TTL_SECONDS`、`TASK_MAX_ATTEMPTS`、`TASK_BACKOFF_BASE_MS`、`SITE_EVENTS_POLL_SECONDS`、`ILINK_SDK`、`ILINK_CREDENTIAL_REF`、`AI_ENABLED`、`AI_PROVIDER`、`AI_BASE_URL`、`AI_API_KEY`、`AI_MODEL`、`AI_TIMEOUT_MS`、`AI_MAX_OUTPUT_TOKENS`、`AI_CONTEXT_TURNS`。

配置文件（`--config`）暂不支持：配置只来自环境变量与 Secret 文件；相关约定见第 2.2 节。
