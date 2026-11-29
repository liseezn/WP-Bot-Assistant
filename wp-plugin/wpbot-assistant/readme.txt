=== WP Bot Assistant ===
Contributors: liseezn
Tags: rest-api, application-passwords, automation, bot, drafts
Requires at least: 6.5
Requires PHP: 8.1
Stable tag: 0.2.0

Controlled WordPress REST API (wpbot/v1) used by the WP Bot Assistant Relay.

== Description ==

This plugin exposes a small, capability-checked REST API under `wpbot/v1` so an
external relay can inspect a site, create drafts and publish or trash posts
without receiving blanket administrator credentials.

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

Both write endpoints must only be called by the Relay after its server-side
confirmation. The plugin performs only the final capability check and
execution: `publish_posts` for publish, and the per-post-type delete capability
(`delete_post` for articles, `delete_page` for pages) for trash.

Not implemented yet: post updates (PATCH), comments, events, media upload,
force delete, rate limiting and audit storage. Those endpoints are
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
