# WordPress 插件 REST API 参考

**版本：1.4.0｜文档修订：2026-12-06｜状态：已实现（插件 0.8.7，20 个端点）**

本文是 `wpbot/v1` 的详细契约，与 [OpenAPI 规范](openapi/wpbot-v1.yaml) 一一对应。概览与设计原则见 [WordPress 插件 API 约定](wordpress-api.md)；错误码见 [错误码目录](error-codes.md)。

**16 个端点已在插件 0.7.0 实现并通过契约测试，但尚未在真实 WordPress 站点验收。** 字段名、状态码与错误码自代码落地起按第 8 节规则演进，破坏性变更必须走版本升级。

## 1. 基础约定

### 1.1 基地址与版本

```
https://{site_url}/wp-json/wpbot/v1/{route_secret}
```

- 版本在路径中，`v1` 冻结后只允许**向后兼容的新增**（新端点、新可选字段、新枚举值）。
- 破坏性变更必须开新命名空间 `wpbot/v2`，并在过渡期同时提供 v1。
- 客户端启动时必须读取 `GET /health` 或 `GET /site` 的 `api_version`，不在支持范围时返回 `SITE_API_VERSION_UNSUPPORTED`，不得降级猜测。

### 1.2 认证

- HTTPS + HTTP Basic（WordPress 用户名 + Application Password）。
- 禁止把凭据放在 URL 查询串；禁止自定义第二套令牌头与 Application Password 混用。
- 认证失败统一返回 `401 WP_AUTH_FAILED`，响应体不含用户名是否存在等信息。

```
Authorization: Basic base64(<wp_user>:<application_password>)
```

### 1.3 请求头

| 头 | 必填 | 说明 |
|---|---|---|
| `Content-Type` | 写操作必填 | 固定 `application/json; charset=utf-8` |
| `Accept` | 否 | 固定 `application/json` |
| `X-WPBot-Request-Id` | 否 | 客户端生成的追踪 ID；插件未收到时自行生成 |
| `Idempotency-Key` | 写操作必填 | 1–128 字符，`[A-Za-z0-9._:-]`；见 1.6 |
| `X-WPBot-Expected-Version` | 否 | 乐观并发校验用的 `modified_gmt`；见 4.7 |

响应头：

| 头 | 说明 |
|---|---|
| `X-Request-Id` | 回显或新生成的追踪 ID，错误体里的 `request_id` 与之一致 |

`request_id` 统一格式：`req_` + 32 位小写十六进制（16 字节随机）。客户端通过 `X-WPBot-Request-Id` 提供的值只做字符集（`[A-Za-z0-9._:-]`）与长度（1–64）校验；不合法时不回显，由服务端生成新值，避免日志注入与超长字段。
| `Idempotent-Replayed` | `true` 表示本次是幂等重放，响应体为首次结果 |
| `X-RateLimit-Remaining` | 当前窗口剩余配额 |
| `Retry-After` | 429 时的建议等待秒数 |

### 1.4 成功响应

- 单资源：直接返回资源对象。
- 列表：统一信封 `{ "items": [...], "pagination": {...} }`，不直接返回裸数组，便于后续扩展。
- 不使用 HTTP 200 包装业务失败；失败一律用非 2xx + 错误信封。

### 1.5 错误响应

```json
{
  "code": "WP_CAPABILITY_DENIED",
  "message": "当前 WordPress 用户缺少 publish_posts 能力",
  "request_id": "req_0f3a9c1d2e4b678901234567890abcde",
  "retryable": false,
  "details": { "capability": "publish_posts" }
}
```

`details` 只允许白名单字段（如 `capability`、`post_id`、`comment_id`、`field`、`max`），不得回显请求体、SQL、堆栈或凭据。

### 1.6 幂等

- `POST`、`PATCH`、`DELETE` 语义端点必须带 `Idempotency-Key`。
- 插件持久化键：`sha256(wp_user_id + endpoint + key)`，保存请求体哈希、首次响应体、HTTP 状态与创建时间，保留 24 小时；保存响应体而不是响应哈希，才能逐字节重放同一结果。
- 同键同请求体 → 返回首次响应（含原状态码与相同 body），仅通过响应头 `Idempotent-Replayed: true` 标识重放；**不在资源对象中新增 `replayed` 字段**，避免破坏 schema。
- 幂等键的作用域是「用户 + 端点 + 目标对象」：同一把键不能被复用到另一篇文章/评论（插件会把目标 id 纳入请求哈希），避免跨对象误重放。
- 同键不同请求体 → `409 WP_IDEMPOTENCY_CONFLICT`，不执行。
- 只有成功响应（2xx）写入幂等记录；失败响应不持久化，允许客户端修正后用同一键重试。
- 幂等记录不跨用户共享；被撤销的用户键不再可用。
- 幂等记录只保证**插件侧**最多一次；远端 WordPress 插件/钩子的副作用仍需 Relay 侧的对账策略配合，见 [任务与恢复](queue-and-recovery.md)。
- 已知限制：查找与写入不是原子 claim，极端并发下同一键可能被重复执行一次。Phase 2 改用「先占位再执行」的事务/锁方案，在此之前 Relay 必须保证同一任务键串行。

### 1.7 分页、时间与字符集

| 项 | 约定 |
|---|---|
| 分页参数 | `page` 从 1 开始；`per_page` 默认 20，上限 50（`WP_PER_PAGE_MAX`） |
| 分页响应 | `{ "page": 1, "per_page": 20, "total": 42, "total_pages": 3 }` |
| 时间 | ISO 8601；`*_gmt` 字段为 UTC（`Z` 结尾），本地字段带站点偏移 |
| 时区 | `site_timezone` 使用 IANA 名称；不返回 `gmt_offset` 作为唯一依据 |
| 字符集 | UTF-8；响应不得包含 BOM |
| 排序 | 列表默认按 `date_gmt` 倒序，可用 `orderby=date|modified|id` 与 `order=asc|desc` |

### 1.8 大小与上限

| 项 | 默认上限 | 超限错误 |
|---|---|---|
| 请求体 | 256 KiB（`WP_MAX_BODY_BYTES`） | `413 WP_BODY_TOO_LARGE` |
| 标题 | 200 字符 | `400 WP_INVALID_PARAM` |
| 正文 | 20000 字符 | `400 WP_INVALID_PARAM` |
| slug | 200 字符 | `400 WP_INVALID_PARAM` |
| 摘要 | 500 字符 | `400 WP_INVALID_PARAM` |
| 每页条数 | 50 | `400 WP_INVALID_PARAM` |

上限以插件实际常量为准，但**只能收紧不能放宽**；`GET /capabilities` 的 `limits` 会返回真实值，客户端应读取而不是硬编码。

### 1.9 限流

插件按 WordPress 用户维度限流（默认 60 请求/分钟，可过滤钩子调整）。超限返回 `429 WP_RATE_LIMITED` + `Retry-After`，错误信封的 `details.retry_after` 同时给出建议等待秒数。Relay 必须遵守该头，不得立即重试。

- 实现：固定窗口计数存放在 WordPress transient（键按用户 ID），无需额外建表；实现版本为 0.4.0 起（0.4.1 增加安全响应头）。
- 调参钩子：`wpbot_rate_limit` 返回 `array( limit, window_seconds )`，超出安全边界会被钳制（limit 1–6000、window 10–3600），不信任任意过滤值。
- 限流对所有 `wpbot/v1/{route_secret}` 端点生效（含 `/health` 等发现端点），同一用户共享一个配额桶；未认证请求在权限阶段已被拒绝，不占用配额。
- `wpbot_rate_limit_now` 仅用于测试注入时钟，生产不要挂载。

## 2. 端点总览

| 方法 | 路径 | 用途 | 需要 capability | 幂等键 |
|---|---|---|---|---|
| GET | `/health` | 连接与版本检查 | `read` | 否 |
| GET | `/site` | 站点信息、时区、版本 | `read` | 否 |
| GET | `/capabilities` | 当前用户能力、post type、限额 | `read` | 否 |
| GET | `/posts` | 文章列表 | `edit_posts` | 否 |
| POST | `/posts` | 创建草稿（支持公开/无标题类型，如 Argon `shuoshuo`） | `edit_posts` | 必需 |
| GET | `/posts/{id}` | 文章详情 | `edit_post` | 否 |
| PATCH | `/posts/{id}` | 更新文章（非发布字段） | `edit_post` | 必需 |
| POST | `/posts/{id}/publish` | 发布或定时发布 | `publish_posts` | 必需 |
| POST | `/posts/{id}/trash` | 移入回收站 | `delete_post` | 必需 |
| GET | `/comments` | 评论列表 | `moderate_comments` | 否 |
| GET | `/comments/{id}` | 评论详情 | `moderate_comments` | 否 |
| POST | `/comments/{id}/approve` | 批准评论 | `moderate_comments` | 必需 |
| POST | `/comments/{id}/spam` | 标记垃圾评论 | `moderate_comments` | 必需 |
| POST | `/comments/{id}/trash` | 删除（回收）评论 | `moderate_comments` | 必需 |
| GET | `/events` | 站点事件轮询 | `read` + 事件级 capability | 否 |
| POST | `/media` | 上传媒体附件 | `upload_files` | 必需 |
| GET | `/media` | 列出媒体库附件 | `upload_files` | 否 |
| POST | `/posts/{id}/seo` | 写入 Yoast SEO 字段 | `edit_post` | 否 |
| POST | `/posts/{id}/image` | 把图片（媒体 ID 或 URL）插入正文 | `edit_post` | 否 |
| GET | `/friend-posts` | 博友圈（See Friends 友链 RSS 聚合）最新文章 | `read` | 否 |

`delete_post` 是 WP 中区分 post type 的能力（文章为 `delete_post`，页面为 `delete_page`）；插件按目标 post type 解析实际能力名。

查询参数严格性：`GET /posts` 与 `GET /comments` 对未知 query 参数返回 `400 WP_UNKNOWN_FIELD`，仅放行 WordPress 内部保留参数（`_fields`、`_locale`、`_envelope`、`_method`、`_`、`rest_route`、`_wpnonce`）。`author` 参数在缺少 `edit_others_posts` 时只能取自己：缺省强制为自己，显式请求他人返回 `403 WP_CAPABILITY_DENIED`，不静默返回空列表。

## 3. 资源对象

### 3.1 Post

```json
{
  "id": 123,
  "type": "post",
  "status": "draft",
  "title": "季度更新",
  "slug": "quarterly-update",
  "excerpt": "本季度站点更新说明。",
  "link": "https://example.com/?p=123",
  "edit_link": "https://example.com/wp-admin/post.php?post=123&action=edit",
  "author": { "id": 7, "display_name": "站点管理员" },
  "date_gmt": "2026-11-29T02:10:00Z",
  "modified_gmt": "2026-11-29T02:10:00Z",
  "site_timezone": "Asia/Shanghai",
  "content_format": "html",
  "content": "<p>……</p>",
  "content_truncated": false,
  "categories": [{ "id": 3, "name": "公告" }],
  "tags": [{ "id": 9, "name": "更新" }]
}
```

- 列表与详情都返回 `site_timezone`，便于客户端按站点时区展示时间。
- 列表端点不返回 `content`，只返回 `excerpt` 与 `content_truncated`。
- 详情端点返回 `content`（最多 20000 字符，超出则 `content_truncated: true`）。
- `content_format` 记录创建时的格式意图；插件当前不持久化该标记，详情接口在无法读取时返回 `html`（Phase 2 评估存入 post meta）。
- `status` 取值：`draft`、`pending`、`publish`、`private`、`future`、`trash`。

### 3.2 Comment

```json
{
  "id": 456,
  "post_id": 123,
  "post_title": "季度更新",
  "parent_id": 0,
  "author_name": "访客A",
  "author_email_masked": "a***@example.com",
  "content": "请问这句话是什么意思？",
  "content_truncated": false,
  "status": "hold",
  "link": "https://example.com/?p=123#comment-456",
  "date_gmt": "2026-11-29T03:00:00Z",
  "site_timezone": "Asia/Shanghai"
}
```

- `author_email_masked` 永远脱敏，不返回原文。
- 评论正文最多 500 字符，超出截断并置 `content_truncated: true`。
- `status` 取值：`hold`、`approve`、`spam`、`trash`。

## 4. 端点详情

### 4.1 GET /health

连通性与版本检查。要求认证，避免向匿名请求泄露站点组件版本。

**响应 200**

```json
{
  "ok": true,
  "plugin_version": "0.1.0",
  "api_version": "wpbot/v1",
  "wp_version": "6.8.2",
  "php_version": "8.2.20",
  "db_ok": true,
  "server_time_gmt": "2026-11-29T05:31:02Z",
  "supported_api_versions": ["wpbot/v1"]
}
```

**错误**：`WP_AUTH_FAILED`、`WP_RATE_LIMITED`、`WP_UPSTREAM_ERROR`（`db_ok` 为 false 时）。

### 4.2 GET /site

**响应 200**

```json
{
  "name": "示例站点",
  "url": "https://example.com",
  "home_url": "https://example.com",
  "wp_version": "6.8.2",
  "plugin_version": "0.1.0",
  "api_version": "wpbot/v1",
  "timezone": "Asia/Shanghai",
  "timezone_source": "timezone_string",
  "locale": "zh_CN",
  "permalink_structure": "/%postname%/",
  "https": true,
  "multisite": false,
  "server_time_gmt": "2026-11-29T05:31:02Z"
}
```

Relay 用 `url` 与 `https` 做站点身份校验（防止 Application Password 被误配到别的主机）；`multisite: true` 时 V1.0 标记为受限支持并在绑定界面提示。`timezone` 优先 IANA 名；站点只配置了 UTC 偏移时返回 `UTC±HH:MM` 形式，并用 `timezone_source: gmt_offset` 标记，Relay 应提示管理员改为 IANA 时区。

### 4.3 GET /capabilities

一次性发现当前用户能做什么、站点有哪些内容类型。Relay 缓存该结果（默认 5 分钟），并在每次写操作前以真实请求复核关键 capability。

**响应 200**

```json
{
  "user": {
    "id": 7,
    "display_name": "Bot",
    "roles": ["editor"],
    "can": {
      "edit_posts": true,
      "publish_posts": false,
      "moderate_comments": true,
      "delete_post": false,
      "upload_files": false
    }
  },
  "post_types": [
    {
      "name": "post",
      "label": "文章",
      "rest_base": "posts",
      "rest_enabled": true,
      "supports_editor": true,
      "capabilities": { "create": "edit_posts", "edit": "edit_post", "publish": "publish_posts", "delete": "delete_post" }
    },
    {
      "name": "page",
      "label": "页面",
      "rest_base": "pages",
      "rest_enabled": true,
      "supports_editor": true,
      "capabilities": { "create": "edit_pages", "edit": "edit_page", "publish": "publish_pages", "delete": "delete_page" }
    }
  ],
  "features": { "comments": true, "blocks": true, "media_upload": false, "idempotency": true },
  "limits": { "max_per_page": 50, "max_body_bytes": 262144, "content_max_chars": 20000 }
}
```

- 只列出当前用户可编辑的 post type。
- 未启用 REST 的 post type 不出现在列表中；调用时以 `WP_NOT_SUPPORTED` 拒绝。
- “说说”等自定义内容只能作为已注册 CPT 出现，插件不得硬编码任何 CPT 名称。

### 4.4 GET /posts

**查询参数**

| 参数 | 类型 | 必填 | 默认 | 说明 |
|---|---|---|---|---|
| type | string | 否 | `post` | post type 名，必须在 `/capabilities` 的 `post_types` 中 |
| status | string | 否 | `any` | `draft|pending|publish|private|future|trash|any` |
| search | string | 否 | — | 标题/正文关键词，最多 100 字符，转义后查询 |
| page | int | 否 | 1 | ≥1 |
| per_page | int | 否 | 20 | 1–50 |
| orderby | string | 否 | `date` | `date|modified|id` |
| order | string | 否 | `desc` | `asc|desc` |
| author | int | 否 | — | 仅返回该用户可见范围内作者的文章 |

**响应 200**

```json
{
  "items": [
    {
      "id": 123,
      "type": "post",
      "status": "draft",
      "title": "季度更新",
      "slug": "quarterly-update",
      "excerpt": "本季度站点更新说明。",
      "link": "https://example.com/?p=123",
      "edit_link": "https://example.com/wp-admin/post.php?post=123&action=edit",
      "author": { "id": 7, "display_name": "站点管理员" },
      "date_gmt": "2026-11-29T02:10:00Z",
      "modified_gmt": "2026-11-29T02:10:00Z",
      "site_timezone": "Asia/Shanghai",
      "content_truncated": false
    }
  ],
  "pagination": { "page": 1, "per_page": 20, "total": 42, "total_pages": 3 }
}
```

**错误**：`WP_INVALID_PARAM`（未知 type、非法 status、page/per_page 超限）、`WP_UNKNOWN_FIELD`、`WP_CAPABILITY_DENIED`、`WP_RATE_LIMITED`。

### 4.5 POST /posts

创建文章，**只允许创建 `draft` 或 `pending`**。发布必须走 `/publish`，防止“创建即公开”绕过确认。

**请求头**：`Idempotency-Key` 必填。

**请求体**

```json
{
  "type": "post",
  "title": "季度更新",
  "content": "<p>本季度站点更新说明。</p>",
  "excerpt": "本季度站点更新说明。",
  "slug": "quarterly-update",
  "status": "draft",
  "content_format": "html",
  "categories": [3],
  "tags": [9]
}
```

| 字段 | 类型 | 必填 | 说明 |
|---|---|---|---|
| type | string | 否 | 默认 `post`，必须是可编辑 post type |
| title | string | 是 | ≤200 字符，去除控制字符 |
| content | string | 是 | ≤20000 字符；由 KSES 按当前用户 `unfiltered_html` 能力过滤 |
| excerpt | string | 否 | ≤500 字符 |
| slug | string | 否 | ≤200 字符；非法字符由插件规范化 |
| status | string | 否 | 仅 `draft`（默认）或 `pending` |
| content_format | string | 否 | `html`（默认）或 `blocks` |
| categories | int[] | 否 | 仅 `post` 有效，最多 20 个 |
| tags | int[] | 否 | 最多 30 个 |

未知字段直接拒绝（`WP_UNKNOWN_FIELD`），不做静默忽略。

**响应 201**：返回完整 Post 对象（含 `content`），`status` 为 `draft`。

**错误**：`WP_CAPABILITY_DENIED`、`WP_INVALID_PARAM`、`WP_UNKNOWN_FIELD`、`WP_IDEMPOTENCY_CONFLICT`、`WP_BODY_TOO_LARGE`、`WP_NOT_SUPPORTED`、`WP_UPSTREAM_ERROR`。

### 4.6 GET /posts/{id}

**路径参数**：`id` 为正整数。

**响应 200**：完整 Post 对象。

**错误**：`WP_OBJECT_NOT_FOUND`（不存在、已删除或当前用户不可见）、`WP_CAPABILITY_DENIED`。

### 4.7 PATCH /posts/{id}

更新非发布字段。**不得通过本端点改变公开状态**：请求体出现 `status=publish|future|private` 时返回 `409 WP_INVALID_STATUS_TRANSITION`。

**请求头**：`Idempotency-Key` 必填；可选 `X-WPBot-Expected-Version: <modified_gmt>`。

**请求体**（至少一个字段）

```json
{
  "title": "季度更新（修订）",
  "content": "<p>修订后的正文。</p>",
  "excerpt": "修订后的摘要。",
  "slug": "quarterly-update-rev",
  "categories": [3],
  "tags": [9, 11]
}
```

- 字段级白名单同上；`type` 不可修改，只更新请求体里出现的字段。
- `status` 字段只在“当前文章是 `draft`/`pending` 且请求值也是 `draft`/`pending`”时被接受；`publish`、`future`、`private` 一律 `409 WP_INVALID_STATUS_TRANSITION`，把已发布/定时/私密文章改回 `draft`/`pending` 同样是 `409`。
- 带 `X-WPBot-Expected-Version` 且与当前 `modified_gmt` 不一致 → `409 WP_VERSION_CONFLICT`（表示期间被他人修改，需重新读取后再决定）。
- 文章被他人编辑锁持有时 → `409 WP_POST_LOCKED`（调用者自己持有的锁不阻塞）。
- 幂等键作用域为 `posts.update`，请求哈希同时包含路径中的 `id` 与 `X-WPBot-Expected-Version`，不同版本号视为不同请求。

**响应 200**：更新后的完整 Post 对象。

**错误**：`WP_OBJECT_NOT_FOUND`、`WP_CAPABILITY_DENIED`、`WP_INVALID_STATUS_TRANSITION`、`WP_VERSION_CONFLICT`、`WP_POST_LOCKED`、`WP_IDEMPOTENCY_CONFLICT`、`WP_INVALID_PARAM`、`WP_UNKNOWN_FIELD`。

### 4.8 POST /posts/{id}/publish

发布或定时发布。**高风险动作**：Relay 必须在调用前完成服务端确认（见 [确认流程](confirmation-flow.md)），插件只负责最终 capability 检查与执行。

**请求头**：`Idempotency-Key` 必填。

**请求体**

```json
{
  "status": "publish",
  "date_gmt": null
}
```

| 字段 | 类型 | 必填 | 说明 |
|---|---|---|---|
| status | string | 是 | `publish` 或 `future` |
| date_gmt | string | `future` 时必填 | ISO 8601 UTC（严格 `YYYY-MM-DDTHH:MM:SSZ`），必须晚于当前 UTC 时间至少 60 秒；`status=publish` 时只能省略或为 `null`，传具体时间返回 `400 WP_INVALID_PARAM` |

- 插件不得自行“修正”时间：`date_gmt` 非法或已过期 → `WP_INVALID_PARAM`。
- 发布成功返回 `200`，Body 为 Post 对象（`status=publish|future`，`link` 可访问）。
- 定时发布时插件除写 `post_date_gmt` 外，会按站点时区派生本地 `post_date`（只读站点时区设置，不修改任何时区配置），避免 WordPress 合并旧本地日期导致前台时间错误。
- 重复调用同一 `Idempotency-Key` 返回首次结果（`Idempotent-Replayed: true`），不会重复触发发布钩子。
- 能力检查分两步：先做不依赖对象的 `publish_posts`/`publish_pages` 预检（避免用 403/404 差异探测对象是否存在），再按目标 post type 解析 `publish_posts`（文章）或 `publish_pages`（页面）做对象级复核；缺少对应能力返回 `403 WP_CAPABILITY_DENIED`，`details.capability` 给出实际能力名。

**错误**：`WP_CAPABILITY_DENIED`（缺 `publish_posts`）、`WP_INVALID_PARAM`、`WP_INVALID_STATUS_TRANSITION`（如已是 `trash`）、`WP_POST_LOCKED`、`WP_UPSTREAM_ERROR`。

### 4.9 POST /posts/{id}/trash

移入回收站（不物理删除）。

**请求体**

```json
{ "force_delete": false }
```

- V1.0 **不支持** `force_delete: true`，请求时返回 `501 WP_NOT_SUPPORTED`；非布尔值返回 `400 WP_INVALID_PARAM`。
- 站点若把 `EMPTY_TRASH_DAYS` 设为 `0`（WordPress 语义下会物理删除），插件返回 `501 WP_NOT_SUPPORTED`，不做硬删除。
- 已是 `trash` 状态时返回 200 与 `changed: false`，不报错。
- 能力按目标 post type 解析：文章 `delete_post`、页面 `delete_page`；缺能力返回 `403` 并在 `details.capability` 给出实际能力名。

**响应 200**

```json
{
  "id": 123,
  "status": "trash",
  "changed": true,
  "modified_gmt": "2026-11-29T05:40:00Z"
}
```

**错误**：`WP_CAPABILITY_DENIED`、`WP_OBJECT_NOT_FOUND`、`WP_NOT_SUPPORTED`、`WP_IDEMPOTENCY_CONFLICT`。

### 4.10 GET /comments

**查询参数**

| 参数 | 类型 | 必填 | 默认 | 说明 |
|---|---|---|---|---|
| status | string | 否 | `hold` | `hold|approve|spam|trash|all` |
| post | int | 否 | — | 按文章过滤 |
| page | int | 否 | 1 | ≥1 |
| per_page | int | 否 | 20 | 1–50 |

- `status=all` 映射为 WordPress 的 `any`，包含 spam 与 trash；后台的“全部”通常只含 approve+hold，两者语义不同，调用方不要假设一致。
- WordPress 没有评论级 capability，`moderate_comments` 是站点级能力；因此“不可见”按对象不存在返回 404，不再按父文章能力收紧（否则只有审核能力的账号无法工作）。
- 未知 query 参数返回 `400 WP_UNKNOWN_FIELD`（与 posts 列表一致）。

**响应 200**：`{ "items": [Comment...], "pagination": {...} }`

**错误**：`WP_CAPABILITY_DENIED`、`WP_INVALID_PARAM`。

### 4.11 GET /comments/{id}

**响应 200**：Comment 对象（含正文，最多 500 字符）。

**错误**：`WP_OBJECT_NOT_FOUND`、`WP_CAPABILITY_DENIED`。

### 4.12 POST /comments/{id}/approve

**请求体**：`{}`（不接受其他字段）。

**响应 200**

```json
{ "id": 456, "status": "approve", "changed": true, "date_gmt": "2026-11-29T05:41:00Z" }
```

- 已批准再批准返回 `changed: false`，仍为 200（天然幂等）。
- 响应里的 `date_gmt` 是**动作发生时间**，不是评论发布时间。
- 校验顺序：先查幂等记录（同键不同 body → `409 WP_IDEMPOTENCY_CONFLICT`），再校验请求体字段（新键 + 非空 body → `400 WP_UNKNOWN_FIELD`）。
- 是否要求人工确认由站点策略与 Relay 决定，插件不判断。

**错误**：`WP_CAPABILITY_DENIED`、`WP_OBJECT_NOT_FOUND`、`WP_UNKNOWN_FIELD`。

### 4.13 POST /comments/{id}/spam

同上，`status` 变为 `spam`。误标恢复需走 `/approve` 或 `/trash`，插件不提供 `unspam` 端点。

### 4.14 POST /comments/{id}/trash

同上，`status` 变为 `trash`。V1.0 不提供物理删除。

### 4.15 GET /events

供 Relay 主动轮询站点事件（评论待审、文章变更等），避免要求用户站点开放入站。

**查询参数**

| 参数 | 类型 | 必填 | 默认 | 说明 |
|---|---|---|---|---|
| since | string | 否 | 24 小时前 | ISO 8601 UTC；返回 `occurred_at > since` 的事件 |
| limit | int | 否 | 50 | 1–100 |
| types | string | 否 | 全部可见类型 | 逗号分隔，如 `comment.pending,post.updated` |

**响应 200**

```json
{
  "items": [
    {
      "event_id": "evt_01J8Z4A7B8C9D0E1F2G3H4J5K6",
      "type": "comment.pending",
      "object": { "type": "comment", "id": 456, "post_id": 123 },
      "summary": "新评论待审核：访客A",
      "occurred_at": "2026-11-29T03:00:00Z"
    }
  ],
  "next_since": "2026-11-29T03:00:00Z"
}
```

- 事件按 `occurred_at` 升序返回，最多 `limit` 条；`next_since` 用作下次游标（等于本批最后一条的时间）。
- 只返回当前用户有能力查看的事件（评论需 `moderate_comments`，文章需 `edit_posts`）；无权限的事件直接过滤，不报错。
- `since` 必须严格为 `YYYY-MM-DDTHH:MM:SSZ`（不接受偏移量与毫秒）；早于 24 小时回溯窗口时按窗口起点处理。
- `types` 只接受白名单值（`comment.pending`、`post.updated`），未知值返回 `400 WP_INVALID_PARAM`。
- 事件不保证恰好一次投递：Relay 必须按 `event_id` 去重；`event_id` 由插件按「类型 + 对象 + 发生时间」稳定生成，同一事件重复拉取得到相同 ID。
- V1.0 插件只派生两类事件：`comment.pending`（待审核评论）与 `post.updated`（可编辑文章被修改）。`comment.approved/spam/trash`、`post.published`、`site.health` 属于类型枚举的保留值，当前不会产生，调用方必须忽略未知类型。
- 事件正文只给摘要，详细内容需另外调用对应资源端点。
- 插件只保证约 24 小时（实现可配）的事件可回溯：`since` 早于窗口起点时按窗口起点处理，`next_since` 不会早于窗口起点。
- Relay 必须持久化 `next_since` 游标；停机时间超过回溯窗口时不得静默跳段，应告警并在审计中标记「可能漏事件」，由管理员决定是否人工补查（见 [ADR-0003](adr/0003-relay-outbound-polling.md)）。

**错误**：`WP_INVALID_PARAM`（`since` 非法或 `limit` 超限）、`WP_CAPABILITY_DENIED`（无任何可见事件类型时）。

### 4.16 POST /media

上传图片附件（微信图片 → WordPress 媒体库）。要求 `upload_files` 能力，按用户限流，幂等。

**请求体（JSON）**

| 字段 | 类型 | 必填 | 说明 |
|---|---|---|---|
| filename | string | 是 | 原始文件名，插件会 `sanitize_file_name` 规范化（≤200 字符） |
| mime_type | string | 是 | 仅 `image/jpeg`、`image/png`、`image/gif`、`image/webp` |
| data_base64 | string | 是 | 文件字节的 base64；解码后 ≤ 5 MiB |
| alt_text | string | 否 | 无障碍替代文本 |

**响应 201**

```json
{
  "id": 201,
  "url": "https://example.com/wp-content/uploads/2026/12/photo-one.png",
  "mime_type": "image/png",
  "size": 1024,
  "filename": "photo-one.png"
}
```

- 请求体上限为 `WPBOT_MAX_MEDIA_BYTES`（8 MiB，含 base64 膨胀）；解码后超 5 MiB 返回 `413 WP_BODY_TOO_LARGE`。
- 未知字段、非法 MIME、非法 base64、空文件返回 `400 WP_INVALID_PARAM`；无 `upload_files` 返回 `403 WP_CAPABILITY_DENIED`。

### 4.17 POST /posts/{id}/seo

写入 Yoast SEO 元数据（`_yoast_wpseo_title` / `_yoast_wpseo_metadesc` / `_yoast_wpseo_focuskw`）。

**请求体**

```json
{ "seo_title": "不超过 60 字符", "seo_description": "不超过 160 字符", "focus_keyword": "关键词" }
```

- 三个字段至少提供一个；未知字段返回 `400 WP_UNKNOWN_FIELD`；单字段最长 500 字符。
- 需要目标文章的 `edit_post` 能力；对象不可见时返回 404（不泄露存在性）。

**响应 200**：`{ "id": 66, "seo_title": "...", "seo_description": "...", "focus_keyword": "..." }`

### 4.18 GET /media

列出媒体库附件（分页 + 类型过滤）。

**查询参数**：`page`（默认 1）、`per_page`（1–50，默认 10）、`type`（`image`/`audio`/`video`/`file`/`all`，默认 `all`）。

**响应 200**

```json
{ "items": [ { "id": 9, "title": "封面图", "url": "https://a/x.png", "mime": "image/png", "date": "2026-12-06 10:00:00" } ],
  "page": 1, "per_page": 10, "total": 1, "type": "image" }
```

### 4.19 POST /posts/{id}/image

把图片插入文章正文末尾（`<figure class="wp-block-image"><img …>`）。

**请求体**（`media_id` 与 `url` 二选一）

```json
{ "media_id": 1080, "alt": "封面", "caption": "可选说明" }
```

- `media_id` 通过 `wp_get_attachment_url` 解析为 URL；`url` 必须是 http/https。
- 媒体不存在返回 `404 WP_OBJECT_NOT_FOUND`；参数非法返回 `400 WP_INVALID_PARAM`。
- 响应 200：文章摘要（`id`/`status`/`link` 等）。

### 4.20 GET /friend-posts

读取 See Friends 插件聚合的友链最新文章（`_fabb_rss_posts`）。

**查询参数**：`limit`（1–20，默认 10）。

**响应 200**

```json
{ "items": [ { "title": "文章", "link": "https://a/1", "date": "2026-12-05 09:00:00",
  "site_name": "甲站", "site_url": "https://a", "description": "摘要" } ], "source": "see-friends" }
```

- 未安装 See Friends 时返回 `501 WP_NOT_SUPPORTED`；站点可通过 `wpbot_friend_posts` 过滤器自定义数据源。
- 按日期倒序，最多返回 `limit` 条。

## 5. 权限与数据边界

| 数据 | 处理要求 |
|---|---|
| 评论作者邮箱 | 永远脱敏输出，不写入 Relay 日志 |
| 文章正文 | 只在详情与创建/更新响应中返回；列表不返回 |
| 站点版本信息 | 需认证后返回，不在匿名 `/health` 暴露 |
| Application Password | 只在 Authorization 头中出现；不落库、不回显、不进日志 |
| 404 与 403 | 对当前用户不可见的对象返回 404，避免泄露存在性 |

## 6. 插件侧持久化

插件只需两张内部表（命名以站点前缀为准，如 `wp_wpbot_idempotency`、`wp_wpbot_ops`）：

| 表 | 用途 | 保留 |
|---|---|---|
| `*_idempotency` | 幂等键 → 请求哈希、首次响应体（longtext）、状态码（smallint）、时间；唯一键 `(user_id, scope, idem_key)` | 24 小时 |
| `*_ops` | 最近写操作摘要（用于 Relay 对账：动作、对象、幂等键、结果、时间） | 7 天 |

- `*_ops` 不含凭据与完整正文，只记录摘要哈希与对象 ID。
- 两者都由插件卸载钩子清理；不得无限增长。
- Relay 在 `NEEDS_RECONCILIATION` 时先查 `*_ops`（或直接 `GET /posts/{id}` 校验状态），再决定是否重发。

## 7. 兼容与演进

| 变更 | 是否兼容 | 处理 |
|---|---|---|
| 新增端点 | 是 | 直接加，更新本文与 OpenAPI |
| 新增可选请求字段 | 是 | 客户端旧版本不带即用默认 |
| 新增响应字段 | 是 | 客户端必须忽略未知字段 |
| 新增枚举值 | 视情况 | 客户端需有 `unknown` 兜底分支 |
| 删除/重命名字段、改变语义、收紧校验 | 否 | 走 `wpbot/v2` |
| 提高上限 | 是 | 通过 `/capabilities.limits` 下发 |
| 降低上限 | 否 | 属于破坏性变更 |

OpenAPI 规范与本文必须同一提交内更新；不一致视为缺陷。

## 8. 变更流程

1. 先改本文与 [OpenAPI](openapi/wpbot-v1.yaml)，再改代码。
2. 新增错误码必须先登记 [错误码目录](error-codes.md)。
3. 涉及权限语义的变更需要新增或更新 `T-xxx` 用例（[测试与验收](testing.md)）。
4. 影响 Relay 调用方的变更需同步 [AI 工具契约](ai-tools.md) 与 [工具网关](ai-tools.md) 说明。

## 9. 快速验证示例

以下命令仅用于本地或一次性测试站点，`<...>` 全部替换为真实值，**不要粘贴到聊天、Issue 或日志中**。

```bash
# 健康检查
curl -sS -u "$WP_USER:$WP_APP_PASSWORD" \
  "https://example.com/wp-json/wpbot/v1/health"

# 能力发现
curl -sS -u "$WP_USER:$WP_APP_PASSWORD" \
  "https://example.com/wp-json/wpbot/v1/capabilities"

# 创建草稿（必须带幂等键）
curl -sS -u "$WP_USER:$WP_APP_PASSWORD" \
  -H "Content-Type: application/json" \
  -H "Idempotency-Key: draft-20261129-001" \
  -d '{"title":"测试草稿","content":"<p>仅测试站点使用。</p>"}' \
  "https://example.com/wp-json/wpbot/v1/posts"

# 发布（高风险，仅在一次性测试站点执行）
curl -sS -u "$WP_USER:$WP_APP_PASSWORD" \
  -H "Content-Type: application/json" \
  -H "Idempotency-Key: publish-20261129-001" \
  -d '{"status":"publish"}' \
  "https://example.com/wp-json/wpbot/v1/posts/123/publish"
```

## 相关文档

- [WordPress 插件 API 约定](wordpress-api.md)：设计原则与职责
- [OpenAPI 规范](openapi/wpbot-v1.yaml)：机器可读契约
- [错误码目录](error-codes.md)：全部错误码与用户提示
- [AI 工具契约](ai-tools.md)：工具到端点的映射
- [权限模型](permissions.md)：能力检查与站点作用域
- [任务与恢复](queue-and-recovery.md)：幂等、对账与重试
