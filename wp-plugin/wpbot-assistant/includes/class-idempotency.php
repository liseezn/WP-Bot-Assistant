<?php
/**
 * Idempotency-key persistence for write endpoints.
 *
 * @package WPBot\Assistant
 */

namespace WPBot\Assistant;

defined( 'ABSPATH' ) || exit;

/**
 * Stores request hashes and the first successful response for each
 * (user_id, scope, idempotency key) triple. Records expire after 24 hours.
 */
final class Idempotency {

	/**
	 * Table suffix (the site prefix is prepended at runtime).
	 */
	public const TABLE_SUFFIX = 'wpbot_idempotency';

	/**
	 * Scope for POST /posts.
	 */
	public const SCOPE_POSTS_CREATE = 'posts.create';

	/**
	 * Scope for POST /posts/{id}/publish.
	 */
	public const SCOPE_POSTS_PUBLISH = 'posts.publish';

	/**
	 * Scope for POST /posts/{id}/trash.
	 */
	public const SCOPE_POSTS_TRASH = 'posts.trash';

	/**
	 * Scope for PATCH /posts/{id} (docs/api-reference.md 4.7).
	 */
	public const SCOPE_POSTS_UPDATE = 'posts.update';

	/**
	 * Scope for POST /comments/{id}/approve.
	 */
	public const SCOPE_COMMENTS_APPROVE = 'comments.approve';

	/**
	 * Scope for POST /comments/{id}/spam.
	 */
	public const SCOPE_COMMENTS_SPAM = 'comments.spam';

	/**
	 * Scope for POST /comments/{id}/trash.
	 */
	public const SCOPE_COMMENTS_TRASH = 'comments.trash';
	public const SCOPE_MEDIA_UPLOAD   = 'media.upload';

	/**
	 * Maximum accepted key length.
	 */
	private const KEY_MAX_LENGTH = 128;

	/**
	 * Allowed key charset.
	 */
	private const KEY_PATTERN = '/^[A-Za-z0-9._:-]{1,128}\z/';

	/**
	 * Static-only class.
	 */
	private function __construct() {
	}

	/**
	 * Fully qualified table name for the current site.
	 *
	 * @return string
	 */
	public static function table_name() {
		global $wpdb;

		return $wpdb->prefix . self::TABLE_SUFFIX;
	}

	/**
	 * CREATE TABLE statement passed to dbDelta() on activation.
	 *
	 * dbDelta quirks: one column per line, two spaces after PRIMARY KEY.
	 *
	 * @return string
	 */
	public static function table_sql() {
		global $wpdb;

		$table           = self::table_name();
		$charset_collate = method_exists( $wpdb, 'get_charset_collate' ) ? $wpdb->get_charset_collate() : '';

		return "CREATE TABLE {$table} (
			id bigint(20) unsigned NOT NULL AUTO_INCREMENT,
			user_id bigint(20) unsigned NOT NULL,
			scope varchar(40) NOT NULL,
			idem_key varchar(128) NOT NULL,
			request_hash char(64) NOT NULL,
			response_code smallint(5) unsigned NOT NULL DEFAULT 0,
			response_body longtext NOT NULL,
			created_at datetime NOT NULL,
			PRIMARY KEY  (id),
			UNIQUE KEY wpbot_user_scope_key (user_id,scope,idem_key),
			KEY wpbot_created_at (created_at)
		) {$charset_collate};";
	}

	/**
	 * Create/upgrade the table. Called from the activation hook.
	 *
	 * @return void
	 */
	public static function install() {
		if ( ! function_exists( 'dbDelta' ) ) {
			$upgrade_file = ABSPATH . 'wp-admin/includes/upgrade.php';
			if ( is_readable( $upgrade_file ) ) {
				require_once $upgrade_file;
			}
		}

		if ( function_exists( 'dbDelta' ) ) {
			dbDelta( self::table_sql() );
		}
	}

	/**
	 * Validate an Idempotency-Key header value.
	 *
	 * @param mixed $key Header value.
	 * @return bool
	 */
	public static function key_is_valid( $key ) {
		return is_string( $key )
			&& strlen( $key ) <= self::KEY_MAX_LENGTH
			&& 1 === preg_match( self::KEY_PATTERN, $key );
	}

	/**
	 * Hash a decoded request body deterministically (key order does not matter).
	 *
	 * @param array $params Decoded request body.
	 * @return string 64-char lowercase hex digest.
	 */
	public static function hash_request( array $params ) {
		$encoded = wp_json_encode( self::normalize( $params ) );
		if ( ! is_string( $encoded ) ) {
			$encoded = serialize( $params ); // phpcs:ignore WordPress.PHP.DiscouragedPHPFunctions.serialize_serialize
		}

		return hash( 'sha256', $encoded );
	}

	/**
	 * Recursively sort object keys so equivalent JSON hashes identically.
	 *
	 * @param mixed $value Raw value.
	 * @return mixed
	 */
	private static function normalize( $value ) {
		if ( ! is_array( $value ) ) {
			return $value;
		}

		if ( ! self::is_list( $value ) ) {
			ksort( $value, SORT_STRING );
		}

		foreach ( $value as $key => $item ) {
			$value[ $key ] = self::normalize( $item );
		}

		return $value;
	}

	/**
	 * Whether an array is a sequential list.
	 *
	 * @param array $value Array to test.
	 * @return bool
	 */
	private static function is_list( array $value ) {
		$index = 0;
		foreach ( $value as $key => $unused ) {
			if ( $key !== $index ) {
				return false;
			}
			++$index;
		}

		return true;
	}

	/**
	 * Delete records older than the retention window.
	 *
	 * @param int|null $now Timestamp used as "now".
	 * @return int Number of deleted rows.
	 */
	public static function purge_expired( $now = null ) {
		global $wpdb;

		$now       = null === $now ? time() : (int) $now;
		$threshold = gmdate( 'Y-m-d H:i:s', $now - (int) WPBOT_IDEMPOTENCY_TTL );
		$table     = self::table_name();

		$sql = $wpdb->prepare( "DELETE FROM {$table} WHERE created_at < %s", $threshold );

		return (int) $wpdb->query( $sql );
	}

	/**
	 * Look up a non-expired idempotency record.
	 *
	 * @param int    $user_id Owner user id.
	 * @param string $scope   Endpoint scope, e.g. posts.create.
	 * @param string $key     Idempotency key.
	 * @return array|null Row with request_hash/response_code/response_body, or null.
	 */
	public static function find( $user_id, $scope, $key ) {
		global $wpdb;

		$threshold = gmdate( 'Y-m-d H:i:s', time() - (int) WPBOT_IDEMPOTENCY_TTL );
		$table     = self::table_name();

		$sql = $wpdb->prepare(
			"SELECT request_hash, response_code, response_body, created_at FROM {$table} WHERE user_id = %d AND scope = %s AND idem_key = %s AND created_at >= %s LIMIT 1",
			(int) $user_id,
			(string) $scope,
			(string) $key,
			$threshold
		);

		$row = $wpdb->get_row( $sql, ARRAY_A );
		if ( ! is_array( $row ) ) {
			return null;
		}

		return $row;
	}

	/**
	 * Persist a successful response. Expired rows are purged as a side effect.
	 *
	 * @param int    $user_id       Owner user id.
	 * @param string $scope         Endpoint scope.
	 * @param string $key           Idempotency key.
	 * @param string $request_hash  Hash of the request body.
	 * @param int    $response_code HTTP status of the first response.
	 * @param string $response_body JSON body of the first response.
	 * @return bool
	 */
	public static function store( $user_id, $scope, $key, $request_hash, $response_code, $response_body ) {
		global $wpdb;

		self::purge_expired();

		$result = $wpdb->insert(
			self::table_name(),
			array(
				'user_id'       => (int) $user_id,
				'scope'         => (string) $scope,
				'idem_key'      => (string) $key,
				'request_hash'  => (string) $request_hash,
				'response_code' => (int) $response_code,
				'response_body' => (string) $response_body,
				'created_at'    => gmdate( 'Y-m-d H:i:s' ),
			),
			array( '%d', '%s', '%s', '%s', '%d', '%s', '%s' )
		);

		return false !== $result;
	}
}
