<?php
/**
 * Plugin Name: WP Bot Assistant
 * Plugin URI: https://github.com/liseezn/WP-Bot-Assistant
 * Description: 为 WP Bot Assistant Relay 提供的受控 WordPress REST API（wpbot/v1）。包含连接检查、站点信息、能力发现、文章查询、草稿创建、PATCH 更新、发布/定时发布、移入回收站、评论审核、站点事件轮询与按用户限流。
 * Version: 0.8.5
 * Requires at least: 6.5
 * Requires PHP: 8.1
 * Author: WP Bot Assistant Project
 * Text Domain: wpbot-assistant
 * Domain Path: /languages
 *
 * @package WPBot\Assistant
 */

defined( 'ABSPATH' ) || exit;

if ( ! defined( 'WPBOT_ASSISTANT_VERSION' ) ) {
	define( 'WPBOT_ASSISTANT_VERSION', '0.8.5' );
}
if ( ! defined( 'WPBOT_ASSISTANT_FILE' ) ) {
	define( 'WPBOT_ASSISTANT_FILE', __FILE__ );
}
if ( ! defined( 'WPBOT_ASSISTANT_DIR' ) ) {
	define( 'WPBOT_ASSISTANT_DIR', __DIR__ . '/' );
}
if ( ! defined( 'WPBOT_API_VERSION' ) ) {
	define( 'WPBOT_API_VERSION', 'wpbot/v1' );
}
if ( ! defined( 'WPBOT_REST_NAMESPACE' ) ) {
	define( 'WPBOT_REST_NAMESPACE', 'wpbot/v1' );
}
if ( ! defined( 'WPBOT_MAX_BODY_BYTES' ) ) {
	define( 'WPBOT_MAX_BODY_BYTES', 262144 );
}
if ( ! defined( 'WPBOT_MAX_MEDIA_BYTES' ) ) {
	define( 'WPBOT_MAX_MEDIA_BYTES', 64 * 1024 * 1024 ); // 请求体上限，含 base64 膨胀。
}
if ( ! defined( 'WPBOT_MAX_PER_PAGE' ) ) {
	define( 'WPBOT_MAX_PER_PAGE', 50 );
}
if ( ! defined( 'WPBOT_DEFAULT_PER_PAGE' ) ) {
	define( 'WPBOT_DEFAULT_PER_PAGE', 20 );
}
if ( ! defined( 'WPBOT_CONTENT_MAX_CHARS' ) ) {
	define( 'WPBOT_CONTENT_MAX_CHARS', 20000 );
}
if ( ! defined( 'WPBOT_TITLE_MAX_CHARS' ) ) {
	define( 'WPBOT_TITLE_MAX_CHARS', 200 );
}
if ( ! defined( 'WPBOT_EXCERPT_MAX_CHARS' ) ) {
	define( 'WPBOT_EXCERPT_MAX_CHARS', 500 );
}
if ( ! defined( 'WPBOT_SLUG_MAX_CHARS' ) ) {
	define( 'WPBOT_SLUG_MAX_CHARS', 200 );
}
if ( ! defined( 'WPBOT_SEARCH_MAX_CHARS' ) ) {
	define( 'WPBOT_SEARCH_MAX_CHARS', 100 );
}
if ( ! defined( 'WPBOT_POST_TYPE_MAX_CHARS' ) ) {
	define( 'WPBOT_POST_TYPE_MAX_CHARS', 32 );
}
if ( ! defined( 'WPBOT_IDEMPOTENCY_TTL' ) ) {
	define( 'WPBOT_IDEMPOTENCY_TTL', 86400 );
}
if ( ! defined( 'WPBOT_IDEMPOTENCY_DB_VERSION' ) ) {
	define( 'WPBOT_IDEMPOTENCY_DB_VERSION', '1' );
}
if ( ! defined( 'WPBOT_COMMENT_MAX_CHARS' ) ) {
	define( 'WPBOT_COMMENT_MAX_CHARS', 500 );
}
if ( ! defined( 'WPBOT_EVENTS_LOOKBACK_SECONDS' ) ) {
	define( 'WPBOT_EVENTS_LOOKBACK_SECONDS', 86400 );
}
if ( ! defined( 'WPBOT_EVENTS_DEFAULT_LIMIT' ) ) {
	define( 'WPBOT_EVENTS_DEFAULT_LIMIT', 50 );
}
if ( ! defined( 'WPBOT_EVENTS_MAX_LIMIT' ) ) {
	define( 'WPBOT_EVENTS_MAX_LIMIT', 100 );
}
if ( ! defined( 'WPBOT_EVENTS_SUMMARY_MAX_CHARS' ) ) {
	define( 'WPBOT_EVENTS_SUMMARY_MAX_CHARS', 100 );
}

/**
 * Minimal PSR-4 style autoloader for the plugin namespaces.
 *
 * WPBot\Assistant\Error                 -> includes/class-error.php
 * WPBot\Assistant\Rest\Error_Controller -> includes/rest/class-error-controller.php
 */
spl_autoload_register(
	static function ( $class_name ) {
		$prefix = 'WPBot\\Assistant\\';
		if ( 0 !== strpos( (string) $class_name, $prefix ) ) {
			return;
		}

		$relative = substr( (string) $class_name, strlen( $prefix ) );
		$parts    = explode( '\\', $relative );
		$short    = array_pop( $parts );

		$file_name = 'class-' . strtolower( str_replace( '_', '-', $short ) ) . '.php';
		$sub_path  = '';
		if ( ! empty( $parts ) ) {
			$sub_path = strtolower( implode( '/', $parts ) ) . '/';
		}

		$path = WPBOT_ASSISTANT_DIR . 'includes/' . $sub_path . $file_name;
		if ( is_readable( $path ) ) {
			require_once $path;
		}
	}
);

register_activation_hook( __FILE__, array( 'WPBot\Assistant\Plugin', 'activate' ) );
register_deactivation_hook( __FILE__, array( 'WPBot\Assistant\Plugin', 'deactivate' ) );

\WPBot\Assistant\Plugin::boot();
