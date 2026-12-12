# 通道适配器内部事件契约
**版本：1.0.0｜文档修订：2026-11-29｜状态：接口层与真实适配器已实现（未用真实微信账号验证）**

> 本文件是设计基线：**不代表 Channel Adapter 已实现，也不构成任何通道能力承诺**。
> 通道能力结论以 [iLink 验证计划](ilink-validation.md) 的验证报告为准；未通过验证的项在 V1.0 一律按「不宣称支持」处理。
> 术语与状态标签遵循 [项目定义](project.md) 第 5 节；错误码以 [错误码目录](error-codes.md) 为准；日志与审计事件名以 [可观测性](observability.md) 第 4 节为准。

**实现状态（2026-11-29）**

- 事件信封、出站 Reply、三态结果、错误分类与退避发送已实现于 `relay/internal/channel`；契约版本主版本不匹配、缺必填字段、未知 event_type、payload 超限均按 `CHANNEL_MESSAGE_INVALID` 拒收。
- `relay/internal/relay/bridge.go` 已把 `message.text` 接入业务处理器：去重、身份/站点解析、AI/命令处理仍由 Processor 完成；回复按分段交回适配器，最终失败与未知结果写审计（`channel.send_failed`）。
- 会话事件：`session.connected` 恢复处理、`session.credential_expired` 置暂停并审计、`session.disconnected`/`session.rate_limited` 只记日志；`system.error` 记 `channel.system_error`。
- 已提供 `Fake`（测试替身）、`stdio`（本地联调，`wpbot-relay channel stdio`）与 **iLink 适配器**（`lib-x/ilink@v0.2.0`，[ADR-0009](adr/0009-ilink-sdk-selection.md)）；真实适配器只用 httptest 假服务端验证过协议转换，**未经真实微信账号验证**，不得据此宣称通道能力。
- iLink 适配器把 `message_id` 转为 `external_message_id`、`context_token` 转为 `conversation_ref`、`create_time_ms` 转为 `received_at`；群聊消息在 V1.0 忽略并记 `message.rejected`；会话失效（errcode=-14）投递 `session.credential_expired` 后返回错误。
- V1.0 只支持单个通道账号：`channel_account_id` 必须等于 `default`，其他账号事件按 `CHANNEL_MESSAGE_INVALID` 拒收；多账号路由属 P1。
- 媒体、语音与主动通知未验证：`message.image/file/voice/unknown` 只回复固定提示并记审计，不做业务处理。

## 1. 目的与适用范围

### 1.1 目的

定义 Channel Adapter 与 Go Relay 之间的进程内/接口契约，使下列要求可以被独立实现、独立测试：

- Relay 不依赖任何具体 iLink SDK 或协议实现，换实现时不改业务代码。
- 适配器只做「哑管道 + 观测点」，身份、权限、AI、WordPress、确认与审计全部留在 Relay。
- 每条入站消息可去重、可追踪，每次外部副作用可审计，失败不静默。

### 1.2 适用范围

| 范围 | 内容 | 依据文档 |
|---|---|---|
| 适用 | 适配器 → Relay 的入站事件；Relay → 适配器的回复（Reply）请求与结果；重连与凭据生命周期事件；限流观测 | 本文件 |
| 适用 | 适配器内部如何获取并维护登录态 | [iLink 验证计划](ilink-validation.md) |
| 不适用 | WordPress 插件 REST API | [API 参考](api-reference.md) |
| 不适用 | AI 工具定义与参数 schema | [AI 工具契约](ai-tools.md) |
| 不适用 | 微信协议本身的报文格式 | 由所选 SDK/协议决定，不在本文件约束 |

本契约**不绑定具体 iLink SDK 实现**：不规定函数签名、线程模型、传输序列化方式，也不要求适配器与 Relay 同语言。只约束事件与回复的语义。

### 1.3 不承诺的能力

- 本契约只定义「接口形状」，不证明文本、媒体、语音、主动通知或多会话能力可用。
- 文中出现的长度上限、分段数、重试次数与超时均为占位值，标注「以验证报告为准」，不得当作已验证参数复制到发布说明。
- IL-01 至 IL-07 未通过前，通道实现不得进入业务联调；媒体、语音、主动通知未通过时，V1.0 不宣称支持对应能力（见 [iLink 验证计划](ilink-validation.md)「决策门槛」）。

### 1.4 术语

| 术语 | 含义 |
|---|---|
| Channel Adapter | 微信 iLink 通道适配层，负责连接、登录态、收发与消息解析 |
| Relay | Go Relay，业务可信边界，负责身份、权限、AI 编排、确认、任务与审计 |
| 事件（Event） | 适配器交给 Relay 的统一入站结构，见第 3 节 |
| Reply | Relay 交给适配器执行的一次出站投递请求，见第 6 节 |
| external_message_id | 通道提供的稳定消息 ID；去重与确认引用都以它为准 |
| dedup_key | 消息去重的便捷键，最终唯一性仍以数据库唯一约束为准 |
| principal | 已验证并绑定的微信身份；未绑定或已解绑的身份不得进入业务处理 |

## 2. 职责边界

### 2.1 一句话边界

适配器负责「连接、登录态、收发、解析、重连、限流观测」；Relay 负责「身份、权限、AI、WordPress、确认、任务、审计」。任何需要判断「这个人能不能做这件事」的逻辑都不在适配器内。

### 2.2 职责对照表

| 动作 / 职责 | Channel Adapter | Go Relay |
|---|---|---|
| 建立与维护通道连接 | 负责 | 只消费连接状态事件 |
| 登录、凭据刷新与失效识别 | 负责（凭据仅以引用方式持有） | 保存账号状态，决定是否暂停业务 |
| 接收消息、解析为统一事件 | 负责 | — |
| 提供稳定 external_message_id | 尽力提供；无法提供时必须上报而非伪造 | 校验并以此去重 |
| 消息去重 | 最多做进程内短时缓存，不作保证 | 负责，落库唯一约束裁决 |
| 身份绑定与解绑 | 不参与 | 负责 |
| 权限判断（principal、site、role、WordPress capability） | 不做 | 负责 |
| 业务意图理解 | 不做 | 负责（AI 提议意图，Relay 校验） |
| 调用 WordPress 或插件 API | 不做 | 负责 |
| 确认（confirmation）状态机 | 不做 | 负责 |
| 任务持久化、重试编排、崩溃恢复 | 不做 | 负责 |
| 审计写入 | 不写业务审计，只上报通道级错误与状态事件 | 负责写入 audit_events |
| 出站消息投递与格式降级 | 负责执行 Reply，返回真实投递结果 | 决定内容、分段与是否重发 |
| 限流与封禁信号观测 | 负责识别并上报 | 负责降级策略与告警 |

### 2.3 适配器明确不做的事

- **不做权限判断**：不读站点、角色、成员关系，不决定「谁能发布」。
- **不调用 AI**：不做意图识别、不做内容润色、不做语音转写（转写依赖外部模型，属 Relay 编排，且 IL-09 未验证）。
- **不访问 WordPress**：不持有站点凭据，不发起任何站点请求。
- **不解析业务意图**：不把「发一篇」解释为创建草稿；只做消息类型解析与字段抽取。
- **不生成或消费确认**：不创建 confirmation，不校验 confirmation_code，不由适配器声称「用户已确认」。
- **不保存长时状态**：不保存 external_user_id 到站点的映射，不缓存权限结论，不保存明文凭据。

### 2.4 越界反例

| 反例 | 为什么不允许 |
|---|---|
| 适配器收到「发布文章」后直接调用插件 API | 绕过身份、权限、确认与审计，等于把不可信通道当成可信边界 |
| 适配器把语音转写文本当作用户输入直接交给 AI | 转写结果未经可追溯链路，且语音能力待验证 |
| 适配器缓存「这个用户是管理员」并据此放行 | 权限会变化，缓存即权限绕过；每次都必须由 Relay 重新校验 |
| 适配器在事件中附带登录 Token 以便 Relay「复用」 | 凭据不得进入事件、日志或模型上下文（见第 9 节） |
| 适配器在通道超时后自动重发同一确认消息 | 可能向用户推送两次确认码，诱导错误确认 |

## 3. 统一事件信封

### 3.1 字段表

所有事件使用同一信封。ID 均为不透明字符串，前缀只是示例含义，不代表格式承诺。

| 字段 | 类型 | 必填 | 说明 |
|---|---|---|---|
| event_id | string | 是 | 事件唯一标识（建议 UUIDv4 或 ULID）。仅用于链路追踪，**不得用于去重**；同一外部消息重复投递时允许生成新 event_id |
| schema_version | string | 是 | 本契约版本，V1.0 固定 `1.0`；不兼容变更必须提升主版本，小改动只加字段 |
| event_type | string | 是 | 枚举见 3.2 |
| channel_account_id | string | 是 | 通道侧账号标识，对应 `channel_accounts.external_account_id`，**不是**内部主键 |
| external_user_id | string | 条件必填 | 通道侧用户标识，对应 `principals.external_user_id`；`message.*` 必填，`session.*` / `system.*` 可为 null |
| external_message_id | string | 条件必填 | 通道提供的稳定消息 ID；`message.*` 必填，其余事件可为 null |
| conversation_ref | string | 否 | 适配器侧会话引用（单聊、群聊等），由 Relay 映射到 `conversations`；不保证等于内部主键 |
| received_at | string | 是 | 适配器接收或生成事件的时刻，ISO-8601 UTC，毫秒精度、`Z` 后缀 |
| payload | object | 是 | 事件负载，结构随 event_type 变化（见第 4 节）；不得包含凭据与完整原始报文 |
| source | string | 是 | 事件来源实现标识，如 `ilink-sdk@0.0.0+demo0000`；须与 IL 报告登记的 SDK 仓库、版本、commit SHA 一致 |
| dedup_key | string | 是 | 去重便捷键。`message.*` 为 `channel_account_id + ":" + external_message_id` 的稳定派生键；`session.*` / `system.*` 用 event_id 派生，仅用于抑制重复上报 |
| raw_ref | string | 否 | 原始报文在受控存储中的引用或摘要，不得内联原文；可为 null |

### 3.2 event_type 枚举

| 值 | 类别 | 触发时机 | 备注 |
|---|---|---|---|
| message.text | 消息 | 收到文本消息 | 最常见的业务入口 |
| message.image | 消息 | 收到图片消息 | 仅表示「识别到图片」，能力待验证 |
| message.file | 消息 | 收到文件消息 | 同上 |
| message.voice | 消息 | 收到语音消息 | 只提供音频引用与时长，不转写 |
| message.unknown | 消息 | 无法识别的消息类型 | 丢弃业务处理，见 5.1 |
| session.connected | 会话 | 连接建立或重连成功 | 对应日志事件 `session.connected` |
| session.disconnected | 会话 | 连接断开或心跳超时 | 对应日志事件 `session.disconnected` |
| session.credential_expired | 会话 | 通道返回凭据失效 | 需审计；Relay 暂停任务消费 |
| session.rate_limited | 会话 | 识别到限流或封禁风险 | 需携带 Retry-After（若通道提供） |
| system.error | 系统 | 适配器内部错误或契约校验失败 | 不是业务消息，必须带 error_code |

### 3.3 通用规则

- **未知字段**：Relay 忽略未知字段并记录一次告警（便于适配器先升级），但 `schema_version` 主版本不兼容时拒收。
- **未知 event_type**：Relay 记 `system.error`（`CHANNEL_MESSAGE_INVALID`）并丢弃，不得猜测语义。
- **稳定消息 ID**：`external_message_id` 必须来自通道稳定 ID。无法获得时不得用「时间戳 + 正文哈希」伪造，按缺失字段处理并上报（见 5.1、5.2）。
- **二进制不内联**：图片、文件、语音只传引用（`media_ref`）与元数据提示，不传 base64 正文。
- **大小上限**：序列化后的 payload 受上限约束（占位见 5.3），超限整条拒收，防止内存放大。
- **追踪**：每个入站事件由 Relay 分配 `request_id`，在同一链路的日志、任务、审计与插件请求头中透传（见 [开发者指南](development.md)）。
- **时间**：`received_at` 是适配器时间；Relay 落库时另记 `created_at`，两者不要求相等。

### 3.4 与 inbound_messages 的字段映射

| 事件字段 | `inbound_messages` 列 | 说明 |
|---|---|---|
| channel_account_id | channel_account_id | Relay 通过 `channel_accounts(provider, external_account_id)` 解析为内部主键 |
| external_message_id | external_message_id | 与 channel_account_id 组成唯一约束 |
| external_user_id | external_user_id | 原样保存通道侧标识 |
| — | principal_id | 由 Relay 按绑定关系解析；未绑定为 null |
| event_type 去掉 `message.` 前缀 | message_type | text / image / file / voice / unknown |
| received_at | received_at | 直接复用 |
| payload 规范化摘要 | payload_sha256 | 不落正文，只落 SHA-256 |
| dedup_key | 不入库 | 唯一约束已覆盖，避免冗余列 |
| raw_ref | 不入库 | 受控存储引用不进入业务库 |

## 4. 事件示例

示例中的 ID 均为占位符，内容为示例文本，不含真实账号、站点或消息数据。

### 4.1 message.text

```json
{
  "event_id": "evt_0001",
  "schema_version": "1.0",
  "event_type": "message.text",
  "channel_account_id": "acct_0001",
  "external_user_id": "user_0001",
  "external_message_id": "msg_0001",
  "conversation_ref": "conv_0001",
  "received_at": "2026-11-29T05:30:00.000Z",
  "payload": {
    "text": "示例文本（非真实内容）",
    "text_length": 11,
    "truncated": false
  },
  "source": "ilink-sdk@0.0.0+demo0000",
  "dedup_key": "dedup_0001",
  "raw_ref": "raw_ref_0001"
}
```

### 4.2 message.voice

```json
{
  "event_id": "evt_0002",
  "schema_version": "1.0",
  "event_type": "message.voice",
  "channel_account_id": "acct_0001",
  "external_user_id": "user_0001",
  "external_message_id": "msg_0002",
  "conversation_ref": "conv_0001",
  "received_at": "2026-11-29T05:30:20.000Z",
  "payload": {
    "media_ref": "media_0001",
    "media_type_hint": "audio/amr",
    "duration_ms_hint": 12000,
    "size_bytes_hint": 45000,
    "transcript": null
  },
  "source": "ilink-sdk@0.0.0+demo0000",
  "dedup_key": "dedup_0002",
  "raw_ref": "raw_ref_0002"
}
```

`transcript` 恒为 null：语音转写不属于适配器职责；转写 → 润色 → 预览 → 确认 → 保存的流程由 Relay 编排，且 IL-09 通过前不得对外宣称语音可用。

### 4.3 session.disconnected

```json
{
  "event_id": "evt_0010",
  "schema_version": "1.0",
  "event_type": "session.disconnected",
  "channel_account_id": "acct_0001",
  "external_user_id": null,
  "external_message_id": null,
  "conversation_ref": null,
  "received_at": "2026-11-29T05:31:00.000Z",
  "payload": {
    "reason": "network_reset",
    "retry_attempt": 1,
    "detected_at": "2026-11-29T05:30:59.000Z",
    "uptime_ms": 3600000,
    "last_seen_at": "2026-11-29T05:30:58.000Z"
  },
  "source": "ilink-sdk@0.0.0+demo0000",
  "dedup_key": "dedup_0010",
  "raw_ref": null
}
```

`reason` 建议取值：`network_reset`、`server_closed`、`heartbeat_timeout`、`process_restart`、`unknown`；实际取值以 IL-04、IL-05 的验证结论为准。

### 4.4 session.credential_expired

```json
{
  "event_id": "evt_0011",
  "schema_version": "1.0",
  "event_type": "session.credential_expired",
  "channel_account_id": "acct_0001",
  "external_user_id": null,
  "external_message_id": null,
  "conversation_ref": null,
  "received_at": "2026-11-29T05:32:00.000Z",
  "payload": {
    "reason": "auth_rejected",
    "detected_at": "2026-11-29T05:31:59.000Z",
    "action_required": "reauth"
  },
  "source": "ilink-sdk@0.0.0+demo0000",
  "dedup_key": "dedup_0011",
  "raw_ref": null
}
```

凭据失效事件**不携带任何凭据或凭据引用**：账号由 `channel_account_id` 定位，凭据引用只存在于 Relay 侧配置与 `channel_accounts.credential_ref`。

### 4.5 system.error

```json
{
  "event_id": "evt_0020",
  "schema_version": "1.0",
  "event_type": "system.error",
  "channel_account_id": "acct_0001",
  "external_user_id": null,
  "external_message_id": "msg_0003",
  "conversation_ref": null,
  "received_at": "2026-11-29T05:33:00.000Z",
  "payload": {
    "error_code": "CHANNEL_MESSAGE_INVALID",
    "component": "channel_adapter",
    "severity": "warn",
    "message": "缺少 external_user_id，事件已拒收",
    "missing_fields": ["external_user_id"],
    "related_event_id": "evt_0003"
  },
  "source": "ilink-sdk@0.0.0+demo0000",
  "dedup_key": "dedup_0020",
  "raw_ref": null
}
```

`error_code` 必须取自 [错误码目录](error-codes.md) 的通道域，不得在事件里发明新码；`message` 为开发者可读简述，不得拼接凭据、完整正文或原始报文。

## 5. 消息处理语义

### 5.1 处理语义总表

| 场景 | 契约要求 | 处理结果 | 记录 |
|---|---|---|---|
| 重复投递 | 适配器不保证只投一次；去重权威是 `inbound_messages(channel_account_id, external_message_id)` 唯一约束 | 命中即返回原处理结果（processed 回放原结果；processing 返回「处理中」；failed / ignored 返回原错误码，不自动重放），**不重复产生副作用** | 日志 `message.dedup_hit`（info）；不写审计；异常高频重复按安全告警处理 |
| 乱序 | 以 `received_at` 与通道序号（若可得）容忍乱序；不得依赖到达顺序做权限或状态判断 | 每条消息独立处理，不做业务重排；需要上下文时读取 `conversations` 最新状态；不因乱序丢弃合法消息 | 日志记录 `received_at` 与 Relay 接收时间差；不记失败 |
| 缺失字段 | 3.1 中「必填」或「条件必填」字段缺失即拒收 | 丢弃事件，不猜测补全，不创建 principal / 会话 / 任务，不回复业务内容 | 适配器上报 `system.error`（`error_code=CHANNEL_MESSAGE_INVALID`）；Relay 记 `message.rejected`（warn）并写审计 `result=denied` |
| 未知类型 | 适配器只能标为 `message.unknown`，不得自行解释内容 | 记 `message.unknown` 并丢弃业务处理（不创建任务、不回复业务内容）；仅在 iLink 验证阶段保存脱敏样本，用于补充 IL-08 / IL-09 结论；生产环境不保存原文 | 结构化日志 + `CHANNEL_UNSUPPORTED_MESSAGE`；能力矩阵仍标「待验证」 |
| 超长消息 | 超过入站文本上限即截断，保留头部，并在 payload 标记 `truncated=true` 与 `original_length` | Relay 只按截断后文本理解；截断**不得**跳过权限与确认；上下文可能丢失时提示用户重发或分段 | 日志 warn（含 `truncated`、`original_length`）；无外部副作用，不写审计 |
| 空消息 | 空文本或纯空白不进入业务处理 | 忽略但完成去重（`processing_status='ignored'`），避免重投时被当成新消息 | 日志 info；不回复；不写审计 |

补充约定：

- 冲突时以「不猜测」为第一原则：宁可拒收并提示，也不补齐字段或推断意图。
- 契约校验失败（字段缺失、枚举非法、payload 超限）一律以 `system.error` 上报，不得把残缺数据包装成 `message.*` 事件继续流转。
- 拒收不等于静默：开发者侧必须能看到 `error_code` 与 `request_id`，但**不得**向未绑定身份回显内部细节。
- 截断后的文本仍属于不可信输入，特权操作照样需要确认，不得因为「用户已经说过了」而跳过。

### 5.2 去重键与保留期

- **权威键**：`(channel_account_id, external_message_id)`。适配器的 `dedup_key` 只用于传输层快速判断，不参与最终裁决。
- **适配器侧缓存**：允许进程内短时缓存（例如最近 N 条），重启即失效；不得把缓存当作「已保障去重」向用户或文档声称。
- **保留期**：`inbound_messages.dedup_expires_at` 必须覆盖通道最大重试/补投周期；IL-03 未验证前取保守值，验证前不得缩短（见 [任务、幂等与故障恢复](queue-and-recovery.md)「消息去重」）。
- **无法获得稳定 ID**：若通道不能提供稳定消息 ID，不得伪造；按 `CHANNEL_MESSAGE_INVALID` 拒收，在验证报告中标记 BLOCKED，并暂停依赖去重的业务开发。
- **去重不替代幂等**：去重只保证「同一条消息不重复处理」，业务动作的恰好一次执行由 Relay 的 `tasks.idempotency_key` 与确认状态机负责（见 10.1）。

### 5.3 阈值占位

以下数值仅为实现时的保守默认，**均待验证**；验证报告出具后必须统一更新，不得引用为能力结论。

| 项 | 占位值 | 验证依据 | 状态 |
|---|---|---|---|
| 入站文本最大字符数 | 4096 | IL-02 | 待验证 |
| 出站单段文本上限 | 2000 | IL-02 | 待验证 |
| 单次回复分段数上限 | 3 | IL-02 | 待验证 |
| 事件 payload 序列化上限 | 32 KiB | IL-08、IL-09 | 待验证 |
| 语音单条时长上限 | 60 秒 | IL-09 | 待验证 |
| 去重记录保留期 | ≥ 通道最大重试/补投周期 | IL-03 | 待验证 |

## 6. 出站消息契约

### 6.1 Reply 请求字段

| 字段 | 类型 | 必填 | 说明 |
|---|---|---|---|
| to | string | 是 | 目标 `external_user_id`（单聊）或 `conversation_ref`（会话级投递）；必须来自入站事件或绑定关系，**不得由模型或用户消息文本指定** |
| reply_to_message_id | string | 是 | 被回复的 `external_message_id`；确认类回复必须引用触发确认的原消息（见 7.2） |
| segments | array | 是 | 有序分段，元素为 `{"text": string}`；长度 1..上限，不得为空字符串；不得包含凭据 |
| format | string | 是 | `text` 或 `markdown`；markdown 验证通过前 Relay 必须传 `text` |
| fallback | object | 条件必填 | `{"text": string}` 纯文本降级内容；`format=markdown` 时必填，`text` 时忽略 |
| request_id | string | 是（传输层） | 全链路追踪 ID，与入站事件、日志、审计共用；同一发送请求的重试复用同一 request_id |

```json
{
  "request_id": "req_0001",
  "to": "user_0001",
  "reply_to_message_id": "msg_0001",
  "format": "text",
  "segments": [
    { "text": "已创建草稿《示例标题》（示例，非真实内容）" }
  ],
  "fallback": null
}
```

### 6.2 Reply 结果

| 字段 | 取值 | 说明 |
|---|---|---|
| result | `sent` / `failed` / `unknown` | 三态；`unknown` 表示已发出但无法确认送达 |
| channel_message_id | string / null | 通道返回的消息 ID，用于后续引用与追踪 |
| error_code | 错误码 / null | 失败时必填，取自错误码目录通道域 |
| retry_after_seconds | integer / null | 通道提供的 Retry-After；无则为 null |
| delivered_segments | integer | 已确认送达的段数，用于定位部分失败 |
| fallback_used | boolean | 是否走了纯文本降级，便于统计与尊重通道能力结论 |

适配器必须返回**真实**结果：没有拿到通道确认时不得填 `sent`；`unknown` 不得被 Relay 当成失败后的重发依据（见 6.5）。

### 6.3 纯文本降级策略

- `format=markdown` 仅在 IL-02 验证确认支持后被允许；未验证时 Relay 必须传 `text`，适配器不得自行把文本渲染成 markdown。
- 通道不支持 markdown 时，优先使用 `fallback.text`；`fallback` 缺失则返回失败（`CHANNEL_MESSAGE_INVALID`，不可重试），**不得**自行剥离 markdown 符号后硬发。
- 降级不得改写语义：确认码（confirmation_code）、对象标识、站点名、时间与错误码必须原样保留；不得新增或删除「成功/失败」「已发布」这类结论性措辞。
- 降级必须可观测：返回 `fallback_used=true` 并记结构化日志，不得静默替换。

### 6.4 分段与长度上限

- 分段由 Relay 生成，优先在语义边界切分（句子、列表项），不在确认码、URL 或代码块中间断开。
- 适配器按 `segments` 顺序发送，不得合并、重排或二次截断。
- 单段与总段数上限以验证报告为准（占位见 5.3）；超过硬上限返回 `CHANNEL_MESSAGE_INVALID`（不可重试），**不得静默截断**——截断可能丢掉确认码，造成「用户以为确认了另一个操作」。
- 部分失败：停止发送后续段并返回 `delivered_segments`；是否补发剩余段由 Relay 决定，补发内容必须避免重复整段推送。

### 6.5 发送失败分类与重试

| 分类 | 判定信号 | 典型错误码 | 策略 |
|---|---|---|---|
| 可重试 | 网络超时、连接重置、通道 5xx、限流 | `CHANNEL_SEND_FAILED`、`CHANNEL_RATE_LIMITED`、`CHANNEL_NOT_CONNECTED` | 指数退避 + 随机抖动；遵守 Retry-After；达到最大次数转最终失败 |
| 永久失败 | 目标不可达或被拉黑、格式不支持且无 fallback、payload 超限、凭据过期未重新授权 | `CHANNEL_UNSUPPORTED_MESSAGE`、`CHANNEL_MESSAGE_INVALID`、`CHANNEL_CREDENTIAL_EXPIRED` | 不自动重试；回报 Relay 并给出可操作原因 |
| 未知结果 | 发送调用超时，或连接在发送中途断开，无法确认是否已经送达 | `CHANNEL_SEND_FAILED`（details 标记 `unknown_result=true`） | 不自动重发（避免重复推送确认码）；标记 `unknown`，由 Relay 决定是否发新消息并明确告知「结果待确认」 |
| 最终失败 | 可重试类耗尽次数，或任一永久失败 | 同上 | **必须通知管理员**，不得静默丢弃 |

重试参数占位（以验证报告为准）：初始延迟 1 秒、倍数 2、抖动 ±20%、最多 5 次；Retry-After 优先于退避序列，单次等待超过 300 秒按最终失败处理。

其他要求：

- 认证失败、权限拒绝、参数错误一律不自动重试；凭据过期（`CHANNEL_CREDENTIAL_EXPIRED`）时必须暂停发送并通知管理员重新授权。
- 最终失败的通知路径：写入 `audit_events`（`result=failure`）并在管理员会话提示；若 IL-10 主动通知未通过，则在管理员下次发起的会话中提示，并产生告警日志与指标，不得因「发不出去」而丢弃记录。
- 重试只解决投递问题，不改变业务幂等边界：重试**不得**重复消费确认，也不得重复创建任务（见 10.1）。

## 7. 顺序与一致性

### 7.1 同一会话的顺序

- 同一 `conversation` 的 Reply 请求由 Relay 串行提交（单进程 Worker + 会话级串行队列）；适配器按提交顺序发送，不并行发送同一会话的分段。
- 重试期间后续消息必须排队，避免旧回复（例如旧确认提示）晚于新回复到达，导致用户对当前状态误判。
- 通道本身若不保证消息顺序（IL-11 待验证），回复必须自带上下文（`reply_to_message_id` 与明确对象），不得依赖到达顺序。
- 适配器不实现业务级重排；入站乱序不影响出站顺序。

### 7.2 确认消息必须引用原请求

- 确认提示的 `reply_to_message_id` 必须是触发该确认的入站 `external_message_id`。
- 确认码一次性，绑定 principal、会话与 `canonical_payload_hash`；参数变化即失效（见 [确认流程](confirmation-flow.md)）。
- 同一会话存在多个待确认事项时，禁止仅凭「好」「可以」等模糊短回复消费确认；服务端无法判定唯一目标时返回 `CONFIRM_AMBIGUOUS_REPLY`。
- 确认消息中不得包含凭据、内部主键或未授权站点的信息。

### 7.3 跨会话

- 不同会话之间**无顺序保证**，允许并发发送。
- 跨会话不得推断身份、站点、权限或上下文；A 会话的内容不得用于 B 会话的决策（会话隔离）。
- 多会话同时在线时的账号冲突与投递语义以 IL-11 验证结论为准，未验证前按「单会话优先」保守实现。

### 7.4 不得伪报成功

- `result=sent` 只代表「通道已接收」，不代表 WordPress 操作成功。
- 任务与确认的最终状态以 WordPress 插件返回为准；`unknown` 不得写成 `succeeded`（见 [功能规格](features.md)「失败时返回真实状态，不得伪报成功」）。
- 通道不可用时，Relay 应明确告知用户「结果待确认」或「稍后重试」，不得回复含糊的成功文案。

## 8. 能力矩阵（占位）

本矩阵是占位表：任何行在验证报告出具前**不得**改为「是」。当前状态一律「待验证」，V1.0 一律「否」。

| 能力 | IL 测试编号 | 当前状态 | V1.0 是否宣称支持 | 备注 |
|---|---|---|---|---|
| 登录/授权 | IL-01 | 待验证 | 否 | 凭据只以引用保存；失效需重新授权 |
| 文本收发 | IL-02、IL-03 | 待验证 | 否 | 稳定消息 ID 是去重前提；无 ID 则业务暂停 |
| 图片 | IL-08 | 待验证 | 否 | 只验证识别与大小限制，不作为卖点 |
| 文件 | IL-08 | 待验证 | 否 | 媒体上传不是首闭环必需能力 |
| 语音 | IL-09 | 待验证 | 否 | 只验证消息类型与音频获取；转写不在适配器 |
| 主动通知 | IL-10 | 待验证 | 否 | 未通过时只能被动回复用户发起的会话 |
| 多会话 | IL-11 | 待验证 | 否 | 账号冲突与会话语义未验证 |
| 限流与封禁恢复 | IL-12 | 待验证 | 否 | 只观测并上报，恢复策略未验证 |

IL-04（断线重连）、IL-05（进程重启）、IL-06（凭据过期）、IL-07（长时间运行）是连接恢复与稳定性门槛，不单列为能力项；它们未通过则暂停业务开发（见 [iLink 验证计划](ilink-validation.md)「决策门槛」）。

## 9. 安全要求

### 9.1 凭据不进入事件

- 事件任何字段都不得包含登录 Token、Cookie、Authorization 头、二维码内容、密码或 Application Password。
- 凭据只以 `credential_ref` 引用形式存在于 Relay 配置与 `channel_accounts.credential_ref`；事件用 `channel_account_id` 定位账号。
- 适配器日志同样不得输出凭据；凭据明文不得进入模型上下文（见 [安全设计](security.md)「凭据」）。

### 9.2 原始报文与日志

- `raw_ref` 只能是受控存储中的引用或摘要，不得内联原文；生产默认不落原文。
- 验证阶段需要保留样本时，必须脱敏、限时保留，并记录保留期与访问方式。
- 日志默认不记录完整消息正文；`external_user_id` 等标识在排障日志中按需掩码或哈希（见 [隐私与数据保留](privacy-and-retention.md)「时间与日志」）。
- 错误对象的 `message`、`details` 不得拼接凭据、完整正文或原始报文。

### 9.3 被撤销绑定的 principal

- 事件到达时若 principal 状态不是 `active`（`revoked` 或 `pending`），适配器不作用于业务：Relay **直接丢弃**该消息的业务处理，不回复业务内容，并记 `audit_events`（`result=denied`、`error_code=AUTH_PRINCIPAL_REVOKED`）。
- `pending` 身份只允许进入一次性绑定流程（由 Relay 的绑定入口处理，见 [权限模型](permissions.md)「新身份绑定」），不得触发查询或写操作。
- 丢弃必须留下记录：没有审计的「静默丢弃」无法区分「攻击尝试」与「配置错误」。

### 9.4 传输边界与来源校验

- V1.0 适配器与 Relay 同进程或通过本机受控通道（loopback、Unix Socket）交互，不暴露公网端口。
- 如未来跨主机部署，必须 TLS + 双向认证 + 重放防护（唯一事件 ID、时间戳窗口），未实现前不得声称支持（参考 [系统架构](architecture.md) 第 3 节对 Webhook 的要求）。
- Relay 校验 `schema_version` 与 `source`；`source` 必须与验证报告登记的 SDK 版本一致，不一致时记录并拒绝进入业务处理。

### 9.5 输入不可信

- 消息正文、昵称、文件名、转写文本一律视为不可信输入；适配器不执行正文中的任何指令，Relay 同样按不可信数据处理。
- 不得依据消息中自称的身份（昵称、手机号、工号）决定权限；身份只承认数据库中的 principal 绑定。
- Prompt Injection 防护由 Relay 的授权与确认机制承担，适配器不承担也不削弱它（见 [安全设计](security.md)「威胁与控制」）。

## 10. 与其他文档的衔接

### 10.1 去重与幂等（[任务、幂等与故障恢复](queue-and-recovery.md)）

| 机制 | 权威位置 | 本契约对应 |
|---|---|---|
| 入站消息去重 | `inbound_messages` 唯一约束 `(channel_account_id, external_message_id)` | 3.1 字段、3.4 映射、5.1、5.2 |
| 去重保留期 | `inbound_messages.dedup_expires_at` | 5.2 |
| 业务幂等 | `tasks.idempotency_key` | 6.5、7.4 |
| 确认一次性 | `confirmations.confirmation_code` 与 `canonical_payload_hash` | 7.2 |
| 重试与退避 | queue-and-recovery「重试」 | 6.5 |
| 崩溃恢复 | queue-and-recovery「崩溃恢复」 | 7.4 |

衔接要求：

- 适配器重启后**不得**重放已经投递过的事件；Relay 以数据库唯一约束判重，不依赖适配器记忆。
- 发送结果 `unknown` 时，适配器与 Relay 都不得假定「已送达」或「未送达」；按未知处理，避免重复推送确认码。
- 去重保证「同一条消息不重复处理」，不保证远程 WordPress 操作恰好执行一次；两者不可互相替代。

### 10.2 凭据（[安全设计](security.md)）

- 配置项 `ILINK_CREDENTIAL_REF`（见 [部署指南](deployment.md)）指向的凭据由适配器以引用方式读取，对应 `channel_accounts.credential_ref`；明文不落库、不进事件、不进模型上下文。
- 凭据失效 → `session.credential_expired`（错误码 `CHANNEL_CREDENTIAL_EXPIRED`）→ Relay 暂停出站发送与任务消费，通知管理员重新授权；**不得**用旧凭据循环重试。
- 凭据轮换属于站点/账号管理动作，必须审计（见 [可观测性](observability.md) 第 5 节）。

### 10.3 数据模型（[数据库设计](database-schema.md)、[初始 DDL](sql/0001_init.sql)）

- 入站事件落 `inbound_messages`，字段映射见 3.4；不新增适配器专用业务表。
- `conversation_ref` 由 Relay 映射到 `conversations`，适配器不写业务表。
- 通道级错误与状态事件只产生日志与必要的审计，不写入任务表；任务只由 Relay 在权限与确认通过后创建。

### 10.4 能力验证与其他文档

| 文档 | 衔接点 |
|---|---|
| [iLink 验证计划](ilink-validation.md) | IL-01…IL-12 是本契约的能力前提；`source` 与验证报告登记的版本、commit SHA 必须一致 |
| [错误码目录](error-codes.md) | 通道域错误码是唯一来源；本文件不自造错误码，未知结果用 `details.unknown_result` 表达，是否新增专用码由错误码目录裁决 |
| [可观测性](observability.md) | 日志事件名（`message.received`、`message.dedup_hit`、`message.rejected`、`session.*`）与审计事件名以该文档第 4 节为准 |
| [系统架构](architecture.md) | 组件职责与数据流、网络拓扑 |
| [确认流程](confirmation-flow.md) | 确认状态机、一次性确认码、并发与重放要求 |
| [权限模型](permissions.md) | principal 绑定、角色与每次操作必须验证的 7 项条件 |
| [AI 工具契约](ai-tools.md) | 工具白名单、参数 schema 与动作词表（`tasks.action` 与其一致） |

本契约的变更遵循 [文档索引](README.md) 的约定：契约文档先行，先改文档再改代码，并与其实现、测试在同一提交内更新。

## 引用回复（quote）

入站文本事件可带 `quote` 字段（iLink `ref_msg.title` 或 `ref_msg.message_item.text.text`，截断 500）。
- 有正文 + 引用：`text` 为正文，`quote` 为被引用摘要；
- 只有引用、没有正文：`text` 与 `quote` 都取引用摘要，并带 `from_ref=true`；
- 入站 `ref_msg` 可能只带被引用消息 ID：适配器缓存最近 256 条入站正文，按 ID 反查（`quote_source=id`）；引用机器人回复时（上游不回传出站 ID）默认不兜底，需显式设置 `QUOTE_LAST_REPLY_FALLBACK=true`（`quote_source=last_reply`）；ID 用字符串解析避免大整数精度丢失。
- 兜底：适配器保留 `getupdates` 原始报文字段（`refer*`/`quote*`/`ref_msg`、卡片 XML `<refermsg><title>`），SDK 未映射时从原始报文补 `quote`（`quote_source=raw`）；仍缺失时日志 `channel.quote_missing` 带 `ref_message_id`、`ref_raw`（原始 ref JSON）、`item_types`、`msg_keys`。
- 出站引用气泡：iLink sendmessage 未暴露 `ref_msg`，本版机器人不主动构造引用气泡（只解析入站引用）。
- 无法识别的 item（如 57）：`message.unknown` 事件带 `reason`、`item_types`、`has_ref`，Relay 记录 `channel.message_unsupported` 并回复提示。
