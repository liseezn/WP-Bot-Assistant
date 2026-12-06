=== WP Bot Assistant ===
Contributors: liseezn
Tags: rest-api, application-passwords, automation, bot, drafts
Requires at least: 6.5
Requires PHP: 8.1
Stable tag: 0.8.9

Controlled WordPress REST API (wpbot/v1) used by the WP Bot Assistant Relay.

== Description ==

This plugin exposes a small, capability-checked REST API under `wpbot/v1` so an
external relay can inspect a site, create drafts, publish or trash posts and
moderate comments without receiving blanket administrator credentials.

Phase 1 (this release) implements:

* `GET /wp-json/wpbot/v1/health` – authenticated version/connectivity check.
* `GET /wp-json/wpbot/v1/site` – site identity, timezone and versions.
* `GET /wp-json/wpbot/v1/capabilities` – current user capabilities, editable
  post types and hard limits.
* `GET /wp-json/wpbot/v1/posts` – draft/content listing without post content.
* `GET /wp-json/wpbot/v1/posts/{id}` – full post object (content truncated at
  20000 characters).
* `POST /wp-json/wpbot/v1/posts` – create a draft or pending post, with a
  mandatory `Idempotency-Key` header.
* `POST /wp-json/wpbot/v1/posts/{id}/publish` – publish or schedule a post
  (`status` `publish`/`future`), with a mandatory `Idempotency-Key` header.
* `POST /wp-json/wpbot/v1/posts/{id}/trash` – move a post to the trash (no hard
  delete), with a mandatory `Idempotency-Key` header.
* `GET /wp-json/wpbot/v1/comments` – comment listing by status/post, page and
  per_page; author emails are always masked and comment content is capped at
  500 characters.
* `GET /wp-json/wpbot/v1/comments/{id}` – single comment object.
* `POST /wp-json/wpbot/v1/comments/{id}/approve|spam|trash` – change a comment
  status, with a mandatory `Idempotency-Key` header. Repeating the target
  status returns `200` with `changed: false`.
* `GET /wp-json/wpbot/v1/events` – outbound event polling for the Relay. V1.0
  derives only `comment.pending` (comments held for moderation) and
  `post.updated` (modified posts the current user may edit); the other
  documented event types are not produced yet.

All write endpoints must only be called by the Relay after its server-side
confirmation. The plugin performs only the final capability check and
execution: `publish_posts` for publish, the per-post-type delete capability
(`delete_post` for articles, `delete_page` for pages) for trash, and
`moderate_comments` for every comment endpoint.

Not implemented yet: post updates (PATCH), additional event types, media
upload, force delete, rate limiting and audit storage. Those endpoints are
intentionally absent in this release.

Authentication uses WordPress Application Passwords over HTTPS (HTTP Basic).
The plugin never implements a second, custom token scheme.

== Installation ==

1. Upload the plugin directory to `wp-content/plugins/`.
2. Activate the plugin through the WordPress admin.
3. Create a dedicated WordPress user for the relay with the capabilities it
   needs (`read`, `edit_posts`, and `publish_posts` / `delete_posts` only when
   the relay is allowed to publish or trash).
4. Generate an Application Password for that user under Users → Profile.
5. Send it as HTTP Basic auth over HTTPS when calling `wpbot/v1`.

== Frequently Asked Questions ==

= Does POST /posts publish anything? =

No. `POST /posts` only creates drafts or pending posts. Publishing is a
high-risk action that requires a server-side confirmation flow in the relay and
is isolated in the dedicated `/publish` and `/trash` endpoints. The plugin
itself performs only the final capability check and execution.

= Where are idempotency records stored? =

In the `{prefix}wpbot_idempotency` table created on activation. Records expire
after 24 hours. The uninstall routine removes the table.

= Does the plugin support multisite? =

Phase 1 is single-site focused. Multisite sites can activate it per site, but
network-wide behaviour has not been validated.

== Changelog ==

= 0.8.9 =
* 修复致命错误：补回缺失的 `filter_attribution_date` 与 `allow_extra_upload_mimes` 方法（此前注册到 `get_the_date`/`get_the_time`/`upload_mimes` 的回调不存在，导致前台与后台 500、媒体上传失败）。
* 静态钩子集中声明（`Plugin::static_hooks()`），契约测试逐个校验回调可调用。

= 0.8.8 =
* 更新接口整段 try/catch：任何未预期异常返回带 `exception` 的 WP_UPSTREAM_ERROR，不再裸 500。

= 0.8.7 =
* 新增 POST /posts/{id}/image：按媒体 ID 或图片 URL 把图片插入正文（`<figure><img>`）。

= 0.8.6 =
* 新增 GET /media：媒体库附件列表（分页 + 类型过滤）。
* POST /posts 支持 `source`：微信 Bot 发布的说说把「来自微信BOT」显示在日期/阅读量区域（`get_the_date` 过滤），不再写进正文。

= 0.8.5 =
* 修复：upload_mimes 过滤器改到上传时注册，避免插件启动阶段挂全局过滤器导致站点 500。
* 新增启动冒烟测试（8 个控制器注册、Friends_Controller 存在）。

= 0.8.4 =
* 新增 GET /friend-posts：读取 See Friends 插件的友链 RSS 聚合。
* /media 支持音频/视频/PDF/ZIP/文本（图片 10 MiB、其它 32 MiB），并注册 silk/amr/m4a/opus 上传类型。

= 0.8.3 =
* 新增 POST /posts/{id}/seo：写入 Yoast SEO 标题/描述/焦点关键词。
* 修复发布/更新在 REST 下调用 wp_check_post_lock() 未加载 admin 文件导致的 500。

= 0.8.2 =
* 发布/回收/更新文章时捕获 WordPress 钩子异常，返回带 exception 的 WP_UPSTREAM_ERROR，避免裸 500。

= 0.8.1 =
* 公开内容类型（public，如 Argon shuoshuo 说说）支持读取、更新与回收站操作。

= 0.8.0 =
* 创建文章 type 支持 public 内容类型（如 Argon 主题的 shuoshuo 说说）；title 改为可选（无标题短文）。

= 0.7.0 =
* 新增 POST /media：上传图片附件（base64），要求 upload_files，支持幂等与按用户限流。

= 0.6.0 =
* 安全：端点隐藏到 10 位随机路径前缀后（/wp-json/wpbot/v1/{route_secret}/...）；旧 /wpbot/v1/ 返回 404。
* 随机码在激活时生成，可在「设置 → WP Bot Assistant」查看；配对时自动回传 Relay。

= 0.5.0 =
* 新增「设置 → WP Bot Assistant → 连接 Relay」：粘贴 Relay 管理台生成的一次性字符串，自动创建专用 Application Password 并回调 Relay 完成站点注册；支持解除本机连接。
* 安全：仅 `manage_options`、nonce、Relay 必须 HTTPS、失败时撤销创建的应用密码、不回显/记录凭据。

= 0.4.1 =
* 安全加固：REST 响应统一加 `X-Content-Type-Options: nosniff` 与 `Referrer-Policy: no-referrer`；未改变任何端点行为。

= 0.4.0 =
* 新增 `PATCH /posts/{id}`：更新标题/正文/摘要/别名/分类法，禁止通过本端点改变公开状态；支持 `X-WPBot-Expected-Version` 乐观并发与编辑锁。
* 新增按用户名固定窗口限流（默认 60 请求/分钟，`wpbot_rate_limit` 可调），超限返回 `429 WP_RATE_LIMITED` + `Retry-After`。

= 0.3.0 =
* Add `GET /comments` and `GET /comments/{id}` with masked author emails and
  comment content truncated at 500 characters.
* Add `POST /comments/{id}/approve`, `/spam` and `/trash`: idempotent moderation
  actions scoped as `comments.approve`/`comments.spam`/`comments.trash`;
  re-applying the current status returns `changed: false`.
* Add `GET /events` outbound polling with a 24 hour lookback, a `types` filter,
  stable `evt_` event ids and the `next_since` cursor. V1.0 only derives
  `comment.pending` and `post.updated`; other documented event types are not
  produced yet.
* Bump plugin version to 0.3.0.

= 0.2.0 =
* Add `POST /posts/{id}/publish`: publish or schedule a post (idempotent,
  `publish_posts`, `WP_POST_LOCKED` and `WP_INVALID_STATUS_TRANSITION` guards,
  status re-read after the write).
* Add `POST /posts/{id}/trash`: move a post to the trash (idempotent,
  per-post-type delete capability, `force_delete` explicitly unsupported).
* No changes to the existing Phase 1 endpoints.

= 0.1.0 =
* Initial Phase 1 skeleton: health, site, capabilities, post list, post detail
  and draft creation endpoints.
* Error envelope with stable `WP_*` codes and `X-Request-Id` tracking.
* Idempotency-Key replay/conflict handling backed by a dedicated table.
