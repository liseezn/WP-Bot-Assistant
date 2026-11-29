=== WP Bot Assistant ===
Contributors: liseezn
Tags: rest-api, application-passwords, automation, bot, drafts
Requires at least: 6.5
Requires PHP: 8.1
Stable tag: 0.1.0

Controlled WordPress REST API (wpbot/v1) used by the WP Bot Assistant Relay.

== Description ==

This plugin exposes a small, capability-checked REST API under `wpbot/v1` so an
external relay can inspect a site and create drafts without receiving blanket
administrator credentials.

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

Not implemented yet: publishing, trashing, updates, comments, events, media
upload, rate limiting and audit storage. Those endpoints are intentionally
absent in this release.

Authentication uses WordPress Application Passwords over HTTPS (HTTP Basic).
The plugin never implements a second, custom token scheme.

== Installation ==

1. Upload the plugin directory to `wp-content/plugins/`.
2. Activate the plugin through the WordPress admin.
3. Create a dedicated WordPress user for the relay with the capabilities it
   needs (for Phase 1: `read` and `edit_posts`).
4. Generate an Application Password for that user under Users → Profile.
5. Send it as HTTP Basic auth over HTTPS when calling `wpbot/v1`.

== Frequently Asked Questions ==

= Why does POST /posts only accept drafts? =

Publishing is a high-risk action that requires a server-side confirmation flow
in the relay. It is deliberately out of scope for Phase 1.

= Where are idempotency records stored? =

In the `{prefix}wpbot_idempotency` table created on activation. Records expire
after 24 hours. The uninstall routine removes the table.

= Does the plugin support multisite? =

Phase 1 is single-site focused. Multisite sites can activate it per site, but
network-wide behaviour has not been validated.

== Changelog ==

= 0.1.0 =
* Initial Phase 1 skeleton: health, site, capabilities, post list, post detail
  and draft creation endpoints.
* Error envelope with stable `WP_*` codes and `X-Request-Id` tracking.
* Idempotency-Key replay/conflict handling backed by a dedicated table.
