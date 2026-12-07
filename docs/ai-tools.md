# AI 工具契约

**版本：1.0.0｜文档修订：2026-12-03｜状态：已实现（22 个工具全部接通）**

本文定义 Relay 暴露给 AI 的白名单工具、参数 Schema、执行契约与失败映射。AI 只能提出工具调用意图；是否执行、以什么参数执行，由 Relay 服务端决定。端点细节见 [API 参考](api-reference.md)，错误码见 [错误码目录](error-codes.md)。

**核心不变量：**

1. 模型没有授权能力，也不能通过输出证明用户已同意。
2. 工具清单是封闭集合，未登记的调用一律拒绝。
3. `site_id`、`principal_id`、凭据、幂等键由 Relay 注入，模型既不能提供也不能覆盖。
4. 所有工具调用都有审计记录。

## 1. 调用协议

### 1.1 模型输出

每轮模型必须输出一个 JSON 对象，不允许自由文本夹带隐式动作：

```json
{
  "reply": "我查一下你的草稿列表。",
  "tool_call": {
    "name": "wp_list_posts",
    "arguments": { "status": "draft", "per_page": 5 }
  }
}
```

- `tool_call` 为 `null` 表示只回复，不执行动作。
- 一轮最多一个工具调用；写操作不允许在一次回复里并行多个工具。
- 输出必须是合法 JSON，解析失败 → `AI_INVALID_OUTPUT`，不尝试“尽力修复”。

### 1.2 Relay 校验顺序

```
1. 解析 JSON            → 失败：AI_INVALID_OUTPUT
2. 工具名在注册表        → 失败：PERM_TOOL_NOT_ALLOWED
3. 参数 JSON Schema     → 失败：AI_TOOL_CALL_INVALID
4. 未知字段检查          → 失败：AI_TOOL_CALL_INVALID
5. 长度与枚举规范化      → 失败：INPUT_OUT_OF_RANGE / INPUT_INVALID_TYPE
6. 身份与绑定            → 失败：AUTH_PRINCIPAL_UNBOUND / AUTH_PRINCIPAL_REVOKED
7. 站点作用域与角色       → 失败：PERM_SITE_SCOPE_DENIED / PERM_ROLE_DENIED
8. 高风险动作确认        → 失败：PERM_CONFIRMATION_REQUIRED
9. 生成任务与幂等键       → 入队
10. 执行前再次校验 capability 与对象状态
```

任何一步失败都不调用 WordPress，且把失败原因反馈给模型（不含内部细节），由模型用自然语言说明。

### 1.3 ID 与作用域注入

| 字段 | 来源 | 模型可见 | 说明 |
|---|---|---|---|
| `site_id` | Relay 会话上下文 | 只读展示 | 由绑定关系解析；多站点时必须已明确选择 |
| `principal_id` | 通道事件 | 否 | 不得出现在工具参数中 |
| `relay_user_id` | 绑定关系 | 否 | 用于审计 |
| `task_id` | Relay 生成 | 否 | 幂等与恢复 |
| `idempotency_key` | Relay 派生 | 否 | 见 1.4 |

### 1.4 幂等键派生

```
idempotency_key = base32(sha256(
  principal_id | site_id | tool_name | sha256(canonical_json(arguments)) | scope
))[0:26]
```

- `canonical_json`：键排序、UTF-8、无多余空白、数字规范化。
- `scope`：聊天场景为 `inbound_message_id`（同一条消息重投不重复执行）；确认场景为 `confirmation_id`（同一确认只执行一次）。
- 同一键但参数不同 → `TASK_CONFLICT`，不执行。

### 1.5 工具返回结构

```json
{
  "ok": true,
  "tool": "wp_list_posts",
  "data": { "items": [], "pagination": { "page": 1, "per_page": 5, "total": 0, "total_pages": 0 } },
  "summary": "找到 0 篇草稿。",
  "truncated": false,
  "links": []
}
```

| 字段 | 说明 |
|---|---|
| ok | 与 HTTP 层无关的业务成功标志 |
| data | 结构化结果（截断后的最小必要字段） |
| summary | 确定性生成的中文一句话摘要，可直接展示 |
| truncated | `data` 是否因 Token 预算被裁剪 |
| links | 可选的站点内链接（后台编辑页等） |

失败时返回错误信封（见 [错误码目录](error-codes.md) 1.2），模型只能据此组织解释，不能伪造成功。

## 2. 工具注册表

风险等级：R0 只读；R1 低风险写（草稿、可轻易撤销）；R2 高风险写（对外可见或删除）。

| 工具 | 用途 | 风险 | 默认确认 | Relay 角色下限 | WordPress capability | 幂等 | 对应端点 | 阶段 |
|---|---|---|---|---|---|---|---|---|
| `wp_get_site` | 站点信息 | R0 | 否 | ReadOnly | `read` | 自然幂等 | GET /site | Phase 1 |
| `wp_get_capabilities` | 能力发现 | R0 | 否 | ReadOnly | `read` | 自然幂等 | GET /capabilities | Phase 1 |
| `wp_list_posts` | 文章列表 | R0 | 否 | ReadOnly | `edit_posts` | 自然幂等 | GET /posts | Phase 1 |
| `wp_get_post` | 文章详情 | R0 | 否 | ReadOnly | `edit_post` | 自然幂等 | GET /posts/{id} | Phase 1 |
| `wp_create_draft` | 创建草稿 | R1 | 否 | Editor | `edit_posts` | 必需 | POST /posts | Phase 1 |
| `wp_update_post` | 更新文章（非发布） | R1 | 否 | Editor | `edit_post` | 必需 | PATCH /posts/{id} | Phase 2 |
| `wp_publish_post` | 发布/定时发布 | R2 | **是** | Admin | `publish_posts` | 必需 | POST /posts/{id}/publish | Phase 3 |
| `wp_trash_post` | 移入回收站 | R2 | **是** | Admin | `delete_post` | 必需 | POST /posts/{id}/trash | Phase 3 |
| `wp_list_comments` | 评论列表 | R0 | 否 | Reviewer | `moderate_comments` | 自然幂等 | GET /comments | Phase 2 |
| `wp_get_comment` | 评论详情 | R0 | 否 | Reviewer | `moderate_comments` | 自然幂等 | GET /comments/{id} | Phase 2 |
| `wp_moderate_comment` | 批准/垃圾/删除评论 | R2 | 默认**是**（站点策略可调） | Reviewer | `moderate_comments` | 必需 | POST /comments/{id}/approve （另含 /spam、/trash） | Phase 3 |
| `wp_upload_media` | 上传图片到媒体库 | R2 | **是** | Editor | `upload_files` | 必需 | POST /media | Phase 4 |
| `wp_create_shuoshuo` | 发布一条说说（无标题短文） | R1 | 否 | Editor | `edit_posts` | 必需 | POST /posts | Phase 4 |
| `wp_set_seo` | 写入 Yoast SEO 标题/描述/关键词 | R1 | 否 | Editor | `edit_post` | 否 | POST /posts/{id}/seo | Phase 4 |
| `get_help` | 查询功能与用法说明 | R0 | 否 | ReadOnly | — | 自然幂等 | 本地 | Phase 4 |
| `wp_list_sites` | 列出可操作站点 | R0 | 否 | ReadOnly | `read` | 自然幂等 | 本地 | Phase 4 |
| `wp_switch_site` | 切换默认站点 | R1 | 否 | Editor | `read` | 自然幂等 | 本地 | Phase 4 |
| `wp_list_events` | 查看站点最近事件 | R0 | 否 | Reviewer | `read` | 自然幂等 | 本地 | Phase 4 |
| `get_task_status` | 查询异步任务状态 | R0 | 否 | ReadOnly | — | 自然幂等 | 本地 | Phase 4 |
| `wp_list_friend_posts` | 博友圈最新文章（See Friends 聚合） | R0 | 否 | ReadOnly | `read` | 自然幂等 | GET /friend-posts | Phase 4 |
| `wp_list_media` | 媒体库附件列表（图片/音频/视频/文件） | R0 | 否 | Editor | `upload_files` | 自然幂等 | GET /media | Phase 4 |
| `wp_attach_image` | 把图片插入文章正文（媒体 ID 或 URL） | R1 | 否 | Editor | `edit_post` | 否 | POST /posts/{id}/image | Phase 4 |

“Relay 角色下限”只说明某角色**可以**触发该工具；实际是否放行还需 WordPress capability 与站点策略同时满足（[权限模型](permissions.md)）。

**实现状态：**22 个工具全部接通（含 `get_help`、站点列表/切换、站点事件、任务状态、博友圈、媒体列表、插图）。未登记工具不进入系统提示词；模型若强行调用，按未登记工具拒绝（`PERM_TOOL_NOT_ALLOWED`）。

**本版实现细节：**

- 模型输出必须是单个 JSON 对象，不做代码块剥离或“尽力修复”；多出字段、尾随内容、空对象都返回 `AI_INVALID_OUTPUT`。
- 固定命令（`帮助`、`确认 <码>`、`取消 <码>`、`发布 <ID>` 等）优先于模型：命中固定命令时不会调用 Provider，确认与取消永远由 Relay 处理。
- 请求使用 OpenAI 兼容 Chat Completions（`temperature=0`）；`AI_ENABLED=false` 时不发起任何外呼，未识别文本保持原有“未识别该命令”提示。
- `wp_create_draft` 与草稿态 `wp_update_post` 就地执行，幂等键按 1.4 派生（`scope` 取入站消息 ID），同一条消息重投不会重复执行。
- `AI_DISABLED` 保留给管理/调试接口：消息通道在关闭编排时回落到固定命令提示，不额外返回该码。

## 3. 通用参数约束

所有工具共享以下约束，未在单个 Schema 中重复声明：

| 约束 | 值 | 失败码 |
|---|---|---|
| 未知字段 | 拒绝 | `AI_TOOL_CALL_INVALID` |
| 字符串编码 | UTF-8，去除控制字符（`\u0000`–`\u001f` 除 `\n`、`\t`） | `INPUT_UNSAFE_CONTENT` |
| 禁止字段 | `site_id`、`principal_id`、`user_id`、`credential`、`url`、`token`、`password`、`confirmed` | `AI_TOOL_CALL_INVALID` |
| 长度上限 | 见各 Schema；标题 200、正文 20000、摘要 500、搜索词 100 | `INPUT_TOO_LONG` / `INPUT_OUT_OF_RANGE` |
| 数值范围 | 明确 `minimum`/`maximum`，不接受字符串数字 | `INPUT_INVALID_TYPE` / `INPUT_OUT_OF_RANGE` |
| 模型不可见证明 | 任何“已确认/已授权”字段不接受 | `PERM_CONFIRMATION_REQUIRED` |

搜索词、标题等自由文本进入提示词前必须做转义与截断，且不得作为 SQL/WP_Query 的拼接片段。

## 4. 工具定义

以下 Schema 为 JSON Schema 2020-12；`additionalProperties: false` 一律生效。

### 4.1 wp_get_site（R0）

**输入**

```json
{
  "$schema": "https://json-schema.org/draft/2020-12/schema",
  "title": "wp_get_site.input",
  "type": "object",
  "additionalProperties": false,
  "properties": {}
}
```

**输出**：`Site` 对象的核心字段（名称、URL、时区、WordPress 版本、插件版本、API 版本）。

**用途限制**：返回值不含任何凭据；`url` 只用于展示与核对，不能被模型当作抓取目标。

### 4.2 wp_get_capabilities（R0）

**输入**：空对象 `{}`。

**输出**：当前站点用户的角色、关键 capability 布尔值、可编辑 post type、真实上限（`limits`）。

**用途限制**：Relay 用该结果做“可解释拒绝”（例如“你的账号没有发布权限”），但不得把它当授权依据；执行前仍需真实请求复核。

### 4.3 wp_list_posts（R0）

**输入**

```json
{
  "$schema": "https://json-schema.org/draft/2020-12/schema",
  "title": "wp_list_posts.input",
  "type": "object",
  "additionalProperties": false,
  "properties": {
    "type": { "type": "string", "maxLength": 32, "default": "post" },
    "status": {
      "type": "string",
      "enum": ["draft", "pending", "publish", "private", "future", "trash", "any"],
      "default": "any"
    },
    "search": { "type": "string", "maxLength": 100 },
    "page": { "type": "integer", "minimum": 1, "maximum": 100, "default": 1 },
    "per_page": { "type": "integer", "minimum": 1, "maximum": 10, "default": 5 },
    "orderby": { "type": "string", "enum": ["date", "modified", "id"], "default": "date" },
    "order": { "type": "string", "enum": ["asc", "desc"], "default": "desc" }
  }
}
```

`per_page` 在工具层上限为 10（比插件层更严），避免把大量内容塞进模型上下文。

**输出**

```json
{
  "items": [
    { "id": 123, "title": "季度更新", "status": "draft", "modified_gmt": "2026-11-29T02:10:00Z", "link": "https://example.com/?p=123" }
  ],
  "pagination": { "page": 1, "per_page": 5, "total": 1, "total_pages": 1 }
}
```

**失败映射**：`WP_CAPABILITY_DENIED`、`WP_INVALID_PARAM`、`SITE_UNREACHABLE`、`SITE_RATE_LIMITED`。

### 4.4 wp_get_post（R0）

**输入**

```json
{
  "$schema": "https://json-schema.org/draft/2020-12/schema",
  "title": "wp_get_post.input",
  "type": "object",
  "additionalProperties": false,
  "required": ["post_id"],
  "properties": {
    "post_id": { "type": "integer", "minimum": 1 },
    "include_content": { "type": "boolean", "default": true }
  }
}
```

**输出**：标题、状态、作者、时间、摘要、正文（`include_content=false` 时省略）、编辑链接。

**上下文预算**：正文超过 4000 字符时截断并置 `truncated: true`；如需完整正文，模型必须显式说明理由，由 Relay 记录该读取。

### 4.5 wp_create_draft（R1）

**输入**

```json
{
  "$schema": "https://json-schema.org/draft/2020-12/schema",
  "title": "wp_create_draft.input",
  "type": "object",
  "additionalProperties": false,
  "required": ["title", "content"],
  "properties": {
    "type": { "type": "string", "maxLength": 32, "default": "post" },
    "title": { "type": "string", "minLength": 1, "maxLength": 200 },
    "content": { "type": "string", "minLength": 1, "maxLength": 20000 },
    "excerpt": { "type": "string", "maxLength": 500 },
    "slug": { "type": "string", "maxLength": 200 },
    "content_format": { "type": "string", "enum": ["html", "blocks"], "default": "html" },
    "categories": { "type": "array", "maxItems": 20, "items": { "type": "integer", "minimum": 1 } },
    "tags": { "type": "array", "maxItems": 30, "items": { "type": "integer", "minimum": 1 } }
  }
}
```

**强制规则**

- 只能创建草稿：Schema 中不提供 `status`，Relay 固定传 `draft`；模型试图传入 `status` → `AI_TOOL_CALL_INVALID`。
- 不触发确认，但必须审计并返回后台编辑链接。
- HTML 由 WordPress KSES 按用户 `unfiltered_html` 能力过滤，Relay 不做“信任模型输出”的放行。

**输出**：`{ "id": 123, "status": "draft", "link": "…", "edit_link": "…" }`，`summary` 形如“草稿已创建：《季度更新》”。

### 4.6 wp_update_post（R1）

**输入**

```json
{
  "$schema": "https://json-schema.org/draft/2020-12/schema",
  "title": "wp_update_post.input",
  "type": "object",
  "additionalProperties": false,
  "required": ["post_id"],
  "minProperties": 2,
  "properties": {
    "post_id": { "type": "integer", "minimum": 1 },
    "title": { "type": "string", "minLength": 1, "maxLength": 200 },
    "content": { "type": "string", "minLength": 1, "maxLength": 20000 },
    "excerpt": { "type": "string", "maxLength": 500 },
    "slug": { "type": "string", "maxLength": 200 },
    "content_format": { "type": "string", "enum": ["html", "blocks"] },
    "categories": { "type": "array", "maxItems": 20, "items": { "type": "integer", "minimum": 1 } },
    "tags": { "type": "array", "maxItems": 30, "items": { "type": "integer", "minimum": 1 } },
    "expected_modified_gmt": { "type": "string", "format": "date-time" }
  }
}
```

**强制规则**

- 没有 `status` 字段：发布/下线必须走 `wp_publish_post` 或 Phase 4 之后的显式工具，不能夹带。
- `expected_modified_gmt` 映射到 `X-WPBot-Expected-Version`；冲突返回 `WP_VERSION_CONFLICT`，Relay 提示“文章已被修改，需要重新读取”。
- 已发布文章的正文修改属于对外可见变更：V1.0 默认要求确认（站点策略可调）；若策略要求确认而 Relay 直接放行，视为缺陷。
- **实现**：Relay 先读目标文章再分流——`draft`/`pending` 就地 PATCH（R1，不确认）；`publish`/`future`/`private` 生成 `post.update` 确认，用户回复确认码后由任务队列执行 PATCH；`trash` 状态直接提示先恢复。`expected_modified_gmt` 原样映射到 `X-WPBot-Expected-Version`，冲突时向用户返回“文章已被修改，请重新读取”的提示。

### 4.7 wp_publish_post（R2，强制确认）

**输入**

```json
{
  "$schema": "https://json-schema.org/draft/2020-12/schema",
  "title": "wp_publish_post.input",
  "type": "object",
  "additionalProperties": false,
  "required": ["post_id"],
  "properties": {
    "post_id": { "type": "integer", "minimum": 1 },
    "schedule_gmt": { "type": "string", "format": "date-time" }
  }
}
```

- 不带 `schedule_gmt` → 立即发布（`status=publish`）。
- 带 `schedule_gmt` → 定时发布（`status=future`），必须晚于当前 UTC 至少 60 秒，否则 `INPUT_OUT_OF_RANGE`。
- 不提供 `status` 字段：模型无法直接构造 `publish` 之外的过渡。

**确认要求**：调用前必须存在 `PENDING_CONFIRMATION` 记录，且其 `canonical_payload_hash` 与本工具参数（含站点、文章 ID、标题当前值、目标状态、计划时间）一致；否则 `PERM_CONFIRMATION_REQUIRED`。

**确认摘要示例**

```
将要发布
站点：示例站点
文章：《季度更新》（ID 123，当前状态：草稿）
动作：立即发布
确认码：482913（5 分钟内有效，对应 CONFIRMATION_TTL_SECONDS 默认值 300）
```

**输出**：`{ "id": 123, "status": "publish", "link": "…", "published_gmt": "…" }`。

**失败映射**：`WP_CAPABILITY_DENIED`、`WP_INVALID_PARAM`、`WP_INVALID_STATUS_TRANSITION`、`WP_POST_LOCKED`、`CONFIRM_EXPIRED`、`CONFIRM_ALREADY_CONSUMED`、`TASK_NEEDS_RECONCILIATION`。

### 4.8 wp_trash_post（R2，强制确认）

**输入**

```json
{
  "$schema": "https://json-schema.org/draft/2020-12/schema",
  "title": "wp_trash_post.input",
  "type": "object",
  "additionalProperties": false,
  "required": ["post_id"],
  "properties": {
    "post_id": { "type": "integer", "minimum": 1 }
  }
}
```

- 无 `force_delete`：V1.0 只支持移入回收站，物理删除不在范围（[项目定义](project.md) 第 3 节）。
- 确认摘要必须显示文章标题、当前状态与“进入回收站，可恢复”的说明。
- 重复执行幂等：已是 `trash` 返回 `changed: false` 与成功摘要。

### 4.9 wp_list_comments（R0）

**输入**

```json
{
  "$schema": "https://json-schema.org/draft/2020-12/schema",
  "title": "wp_list_comments.input",
  "type": "object",
  "additionalProperties": false,
  "properties": {
    "status": { "type": "string", "enum": ["hold", "approve", "spam", "trash", "all"], "default": "hold" },
    "post_id": { "type": "integer", "minimum": 1 },
    "page": { "type": "integer", "minimum": 1, "maximum": 100, "default": 1 },
    "per_page": { "type": "integer", "minimum": 1, "maximum": 10, "default": 5 }
  }
}
```

**输出**：评论摘要列表（作者名、脱敏邮箱、正文前 200 字符、状态、所属文章标题）。

**隐私**：不返回完整邮箱；评论正文按 200 字符截断进入模型上下文。

### 4.10 wp_get_comment（R0）

**输入**：`{ "comment_id": integer >= 1 }`。

**输出**：评论详情（正文最多 500 字符、作者名、脱敏邮箱、所属文章、状态、时间）。

### 4.11 wp_moderate_comment（R2，默认确认）

**输入**

```json
{
  "$schema": "https://json-schema.org/draft/2020-12/schema",
  "title": "wp_moderate_comment.input",
  "type": "object",
  "additionalProperties": false,
  "required": ["comment_id", "action"],
  "properties": {
    "comment_id": { "type": "integer", "minimum": 1 },
    "action": { "type": "string", "enum": ["approve", "spam", "trash"] }
  }
}
```

- `action` 映射到端点 `/comments/{id}/approve|spam|trash`，工具名固定，避免模型自由拼 URL。
- 默认要求确认（`approve`/`spam`/`trash` 均为对外可见变更）；站点策略可把 `spam` 降为无需确认，但必须在站点配置中显式开启并留审计。
- 确认摘要必须包含评论作者、所属文章、动作与可逆性说明。

**输出**：`{ "id": 456, "status": "approve", "changed": true }`。

### 4.12 wp_upload_media（R2，强制确认）

**输入**

```json
{
  "$schema": "https://json-schema.org/draft/2020-12/schema",
  "title": "wp_upload_media.input",
  "type": "object",
  "additionalProperties": false,
  "required": ["url"],
  "properties": {
    "url": { "type": "string", "maxLength": 2048 },
    "filename": { "type": "string", "maxLength": 200 },
    "alt_text": { "type": "string", "maxLength": 200 }
  }
}
```

- `url` 必须是 https；Relay 复用 SSRF 校验下载、不跟随重定向、单图 ≤ 5 MiB，再调用 `POST /media`。
- 确认摘要包含文件名、类型与大小；执行时重新下载并复用任务幂等键。

**输出**：`{ "id": 201, "url": "...", "mime_type": "image/png", "size": 1024, "filename": "photo.png" }`。

### 4.13 wp_create_shuoshuo（R1）

**输入**

```json
{
  "$schema": "https://json-schema.org/draft/2020-12/schema",
  "title": "wp_create_shuoshuo.input",
  "type": "object",
  "additionalProperties": false,
  "required": ["content"],
  "properties": {
    "content": { "type": "string", "minLength": 1, "maxLength": 2000 }
  }
}
```

- 以 `shuoshuo` 类型创建说说草稿（无标题），公开仍需 `wp_publish_post` 确认。
- 自然语言「发一条说说：…」会映射到该工具。

**输出**：草稿创建结果（含 ID 与编辑链接）。

### 4.15 get_help（R0）

查询内置使用手册（命令、发布/确认、媒体/语音、说说、SEO、绑定、故障）。参数 `topic`（枚举：命令/发布/确认/媒体/语音/SEO/说说/绑定/故障/全部），返回对应章节文本（≤4KB）。

### 4.16 wp_attach_image（R1）

输入 `{ "post_id": 66, "media_id": 1080 }` 或 `{ "post_id": 66, "url": "https://…/a.jpg" }`（可选 `alt`/`caption`）。把 `<figure><img></figure>` 追加到正文末尾；媒体不存在返回 `WP_OBJECT_NOT_FOUND`。

### 4.17 wp_list_media（R0）

输入 `{ "page": 1, "per_page": 10, "type": "image" }`（`type` 可选 image/audio/video/file/all）。返回附件 `id/title/url/mime/date`，用于「图片列表/附件列表/最近的语音」等问题。

### 4.18 wp_list_friend_posts（R0）

输入 `{ "limit": 10 }`（1–20，默认 10）。返回 See Friends 聚合的友链最新文章（站点、标题、日期、链接），按日期倒序。

### 4.19 get_task_status（R0）

输入 `{ "task_id": 7 }`（可选；缺省返回最近 5 条）。返回任务动作、状态（排队中/执行中/已完成/失败/待人工核对）、尝试次数与错误码，用于回答「发布成功了吗」。

### 4.20 wp_list_sites（R0）

输入 `{}`。返回当前微信身份可操作站点（`#ID 名称 URL 状态`）。

### 4.21 wp_switch_site（R1）

输入 `{ "site": 2 }`（`site` 为站点 ID）。校验归属后设为默认站点，审计 `site.switched`；不属于该身份时 `PERM_SITE_SCOPE_DENIED`。

### 4.22 wp_list_events（R0）

输入 `{ "site": 2, "limit": 10 }`（`site` 可选，默认当前站点；`limit` 1–20）。返回最近站点事件。

### 4.14 wp_set_seo（R1）

**输入**

```json
{
  "$schema": "https://json-schema.org/draft/2020-12/schema",
  "title": "wp_set_seo.input",
  "type": "object",
  "additionalProperties": false,
  "required": ["post_id"],
  "properties": {
    "post_id": { "type": "integer", "minimum": 1 },
    "seo_title": { "type": "string", "maxLength": 200 },
    "seo_description": { "type": "string", "maxLength": 500 },
    "focus_keyword": { "type": "string", "maxLength": 200 }
  }
}
```

- 写入 Yoast SEO 的 `_yoast_wpseo_title` / `_yoast_wpseo_metadesc` / `_yoast_wpseo_focuskw`。
- 固定命令 `seo <ID>` 会先让模型生成这三个字段再写入。

**输出**：`{ "id": 66, "seo_title": "...", "seo_description": "...", "focus_keyword": "..." }`。

## 4.23 多步骤计划（plan 输出）

模型可以不调用工具，而是输出 `plan`：

```json
{"reply":"我分几步来做","plan":{"steps":[
  {"type":"create_post","input":{"title":"标题","content":"正文"}},
  {"type":"upload_media","input":{"url":"https://…/a.png"}},
  {"type":"set_seo","input":{"post_id":1,"seo_title":"…"}}
]}}
```

- 步骤类型白名单：`create_post` / `update_post` / `attach_image` / `upload_media` / `set_seo` / `verify_post`；单任务最多 8 步。
- 服务端校验后创建 `plan.run` 任务与步骤，Worker 顺序执行、逐步落状态；失败即停止并在「任务 <ID>」里显示失败步骤。

### 4.24 动态工具选择

提示词默认只带与用户消息相关的工具（基础工具 + 意图匹配，最多 8 个），以减少模型误选；服务端权限校验与 action 门禁不依赖该选择。可用 `TOOL_PROMPT_DYNAMIC_ENABLED=false` 回退完整清单。

## 5. 上下文与输出裁剪

| 场景 | 规则 |
|---|---|
| 文章正文进上下文 | 最多 4000 字符，超出截断并标记 |
| 评论正文进上下文 | 最多 200 字符（列表）/ 500 字符（详情） |
| 列表长度 | 最多 10 条/次，超出由用户翻页 |
| 模型自由文本回复 | 最多 500 字符，超长分段或截断 |
| Token 预算 | 单次调用输入 + 输出超过配置上限 → `AI_CONTEXT_TOO_LARGE`，不静默裁剪关键指令 |

裁剪只允许发生在**工具结果侧**，不允许裁剪系统指令、权限规则、确认要求。

## 6. 禁止能力（V1.0 不在范围）

以下请求必须拒绝并说明原因（`PERM_TOOL_NOT_ALLOWED`），不得“绕过工具”用自然语言承诺：

- 执行任意 PHP、SQL、Shell、Node 代码。
- 抓取任意 URL、代理请求、下载附件。
- 修改主题/插件文件、安装或更新插件（媒体上传已作为 `wp_upload_media` 白名单工具开放）。
- 用户管理（创建、改角色、删除用户）、站点设置修改。
- 物理删除任何对象、批量删除、批量发布。
- 读取或输出凭据、Token、Application Password、数据库文件。
- 自定义 post type 以外的“说说”裸写（必须走已注册 CPT 能力探测）。
- 关闭审计、修改保留策略、跳过确认。

## 7. 审计与可解释性

每次工具调用写一条 `audit_events`：

| 字段 | 内容 |
|---|---|
| event_type | `tool.proposed` / `tool.executed` / `tool.denied` / `tool.failed` |
| actor_type | `principal` |
| principal_id / site_id / task_id | 必填（拒绝场景 task_id 可空） |
| metadata_json | 工具名、参数哈希、风险等级、是否确认、结果码 |
| result | `success` / `denied` / `failure` |

用户侧解释模板：成功给“做了什么 + 去哪看”；拒绝给“缺什么权限/为什么需要确认”；失败给“哪一步失败 + 是否会重试 + 是否需要人工处理”。模板由 Relay 渲染，不交给模型自由发挥。

## 8. 新增与变更工具

1. 先在本文注册：名称、风险、确认要求、角色下限、capability、端点、Schema、失败映射。
2. 同步更新 [API 参考](api-reference.md) 与 [OpenAPI](openapi/wpbot-v1.yaml)（如有端点变化）。
3. 新增错误码先登记 [错误码目录](error-codes.md)。
4. 至少补两个用例：正常路径、越权/未确认路径。
5. 破坏性变更（改名、删字段、收紧参数）必须提升工具 `schema_version` 并在 CHANGELOG 记录；旧版本保留一个发布周期。

## 相关文档

- [API 参考](api-reference.md)：端点与字段细节
- [错误码目录](error-codes.md)：错误语义与用户提示
- [权限模型](permissions.md)：角色与 capability 检查
- [确认流程](confirmation-flow.md)：确认状态机
- [任务与恢复](queue-and-recovery.md)：幂等与重试
- [隐私与保留](privacy-and-retention.md)：上下文最小化
