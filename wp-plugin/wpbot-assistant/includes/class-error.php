<?php
/**
 * Stable error-code catalog and error envelope factory.
 *
 * @package WPBot\Assistant
 */

namespace WPBot\Assistant;

defined( 'ABSPATH' ) || exit;

/**
 * Builds WP_Error objects using only the error codes registered in
 * docs/error-codes.md. Never invent a new code: unknown input is mapped to
 * the closest documented code.
 */
final class Error {

	/**
	 * HTTP status per stable error code (docs/error-codes.md 8.2).
	 *
	 * @var array<string,int>
	 */
	private const STATUS = array(
		'WP_AUTH_FAILED'              => 401,
		'WP_CAPABILITY_DENIED'        => 403,
		'WP_INVALID_PARAM'            => 400,
		'WP_UNKNOWN_FIELD'            => 400,
		'WP_OBJECT_NOT_FOUND'         => 404,
		'WP_POST_LOCKED'              => 409,
		'WP_VERSION_CONFLICT'         => 409,
		'WP_INVALID_STATUS_TRANSITION' => 409,
		'WP_IDEMPOTENCY_CONFLICT'     => 409,
		'WP_IDEMPOTENCY_REPLAYED'     => 200,
		'WP_BODY_TOO_LARGE'           => 413,
		'WP_RATE_LIMITED'             => 429,
		'WP_NOT_SUPPORTED'            => 501,
		'WP_UPSTREAM_ERROR'           => 502,
	);

	/**
	 * Error codes that may be retried automatically.
	 *
	 * @var array<string,bool>
	 */
	private const RETRYABLE = array(
		'WP_POST_LOCKED'    => true,
		'WP_RATE_LIMITED'   => true,
		'WP_UPSTREAM_ERROR' => true,
	);

	/**
	 * Developer-facing Chinese messages. They must never contain credentials,
	 * request bodies, SQL or stack traces.
	 *
	 * @var array<string,string>
	 */
	private const MESSAGES = array(
		'WP_AUTH_FAILED'               => '认证失败：请求未携带有效的 WordPress 用户凭据',
		'WP_CAPABILITY_DENIED'         => '当前 WordPress 用户缺少执行该操作所需的能力',
		'WP_INVALID_PARAM'             => '请求参数缺失、类型错误或超出允许范围',
		'WP_UNKNOWN_FIELD'             => '请求体包含未知字段，已拒绝处理',
		'WP_OBJECT_NOT_FOUND'          => '请求的对象不存在、已删除或当前用户不可见',
		'WP_POST_LOCKED'               => '该文章正被其他编辑锁定，请稍后重试',
		'WP_VERSION_CONFLICT'          => '文章在读取后已被他人修改，请重新读取后再操作',
		'WP_INVALID_STATUS_TRANSITION' => '当前文章状态不允许该状态流转',
		'WP_IDEMPOTENCY_CONFLICT'      => '同一幂等键对应的请求体不一致，已拒绝执行',
		'WP_IDEMPOTENCY_REPLAYED'      => '重复请求，已返回首次执行结果',
		'WP_BODY_TOO_LARGE'            => '请求体超过站点允许的大小上限',
		'WP_RATE_LIMITED'              => '请求过于频繁，请稍后重试',
		'WP_NOT_SUPPORTED'             => '该内容类型或能力尚未开放',
		'WP_UPSTREAM_ERROR'            => 'WordPress 内部错误或数据库暂时不可用',
	);

	/**
	 * Allowed `details` keys. Anything else is dropped so request data can
	 * never leak through the error envelope.
	 *
	 * @var string[]
	 */
	private const DETAIL_KEYS = array( 'capability', 'post_id', 'comment_id', 'field', 'max', 'retry_after' );

	/**
	 * Static-only class.
	 */
	private function __construct() {
	}

	/**
	 * Whether a code belongs to the documented wpbot/v1 catalog.
	 *
	 * @param string $code Error code.
	 * @return bool
	 */
	public static function is_known( $code ) {
		return is_string( $code ) && isset( self::STATUS[ $code ] );
	}

	/**
	 * HTTP status for a documented error code.
	 *
	 * @param string $code Error code.
	 * @return int
	 */
	public static function status( $code ) {
		return isset( self::STATUS[ $code ] ) ? (int) self::STATUS[ $code ] : 502;
	}

	/**
	 * Whether the documented code is retryable by default.
	 *
	 * @param string $code Error code.
	 * @return bool
	 */
	public static function retryable( $code ) {
		return ! empty( self::RETRYABLE[ $code ] );
	}

	/**
	 * Canonical Chinese message for a documented code.
	 *
	 * @param string $code Error code.
	 * @return string
	 */
	public static function message( $code ) {
		return isset( self::MESSAGES[ $code ] ) ? self::MESSAGES[ $code ] : self::MESSAGES['WP_UPSTREAM_ERROR'];
	}

	/**
	 * Build a WP_Error carrying everything needed for the response envelope.
	 *
	 * @param string      $code       Documented error code.
	 * @param string      $request_id Request tracking id.
	 * @param array       $details    Whitelisted structured details.
	 * @param string|null $message    Optional custom Chinese message.
	 * @return \WP_Error
	 */
	public static function make( $code, $request_id, array $details = array(), $message = null ) {
		if ( ! self::is_known( $code ) ) {
			$code = 'WP_UPSTREAM_ERROR';
		}

		$data = array(
			'status'     => self::status( $code ),
			'request_id' => (string) $request_id,
			'retryable'  => self::retryable( $code ),
			'details'    => self::filter_details( $details ),
		);

		return new \WP_Error( $code, null === $message ? self::message( $code ) : (string) $message, $data );
	}

	/**
	 * Keep only whitelisted details keys with scalar values.
	 *
	 * @param array $details Raw details.
	 * @return array
	 */
	public static function filter_details( array $details ) {
		$filtered = array();
		foreach ( self::DETAIL_KEYS as $key ) {
			if ( ! array_key_exists( $key, $details ) ) {
				continue;
			}
			$value = $details[ $key ];
			if ( is_string( $value ) || is_int( $value ) || is_bool( $value ) ) {
				$filtered[ $key ] = $value;
			}
		}

		return $filtered;
	}

	/**
	 * Build the JSON envelope for a WP_Error.
	 *
	 * @param \WP_Error $error      Error object.
	 * @param string    $request_id Request tracking id.
	 * @return array
	 */
	public static function envelope( \WP_Error $error, $request_id ) {
		$raw_code = (string) $error->get_error_code();
		$data     = $error->get_error_data();

		$details = array();
		$status  = 0;
		if ( is_array( $data ) ) {
			if ( isset( $data['details'] ) && is_array( $data['details'] ) ) {
				$details = self::filter_details( $data['details'] );
			}
			if ( isset( $data['status'] ) ) {
				$status = (int) $data['status'];
			}
		}

		$code = self::is_known( $raw_code ) ? $raw_code : self::code_for_status( $status );

		$message = self::message( $code );
		if ( self::is_known( $raw_code ) ) {
			$raw_message = $error->get_error_message();
			if ( is_string( $raw_message ) && '' !== $raw_message ) {
				$message = $raw_message;
			}
		}

		return array(
			'code'       => $code,
			'message'    => $message,
			'request_id' => (string) $request_id,
			'retryable'  => self::retryable( $code ),
			'details'    => empty( $details ) ? new \stdClass() : $details,
		);
	}

	/**
	 * HTTP status that should accompany the envelope for a WP_Error.
	 *
	 * @param \WP_Error $error Error object.
	 * @return int
	 */
	public static function status_for_error( \WP_Error $error ) {
		$raw_code = (string) $error->get_error_code();
		if ( self::is_known( $raw_code ) ) {
			return self::status( $raw_code );
		}

		$data   = $error->get_error_data();
		$status = is_array( $data ) && isset( $data['status'] ) ? (int) $data['status'] : 0;

		return self::status( self::code_for_status( $status ) );
	}

	/**
	 * Closest documented error code for an HTTP status.
	 *
	 * @param int $status HTTP status.
	 * @return string
	 */
	public static function code_for_status( $status ) {
		switch ( (int) $status ) {
			case 400:
				return 'WP_INVALID_PARAM';
			case 401:
				return 'WP_AUTH_FAILED';
			case 403:
				return 'WP_CAPABILITY_DENIED';
			case 404:
				return 'WP_OBJECT_NOT_FOUND';
			case 409:
				return 'WP_IDEMPOTENCY_CONFLICT';
			case 413:
				return 'WP_BODY_TOO_LARGE';
			case 429:
				return 'WP_RATE_LIMITED';
			case 501:
				return 'WP_NOT_SUPPORTED';
			default:
				return 'WP_UPSTREAM_ERROR';
		}
	}
}
