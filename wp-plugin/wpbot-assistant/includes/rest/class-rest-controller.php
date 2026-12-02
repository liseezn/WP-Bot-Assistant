<?php
/**
 * Abstract REST controller: routing, permissions, envelope and shared helpers.
 *
 * @package WPBot\Assistant
 */

namespace WPBot\Assistant\Rest;

use WPBot\Assistant\Error;
use WPBot\Assistant\Request_Context;

defined( 'ABSPATH' ) || exit;

/**
 * Base class for every wpbot/v1 endpoint controller.
 *
 * Controllers return WP_REST_Response for success and WP_Error for failures.
 * The `rest_post_dispatch` filter (finalize_response) turns WP_Error into the
 * documented error envelope and always adds the X-Request-Id header.
 */
abstract class Rest_Controller {

	/**
	 * Default per-user requests per second window (docs/api-reference.md 1.9).
	 */
	protected const RATE_LIMIT_DEFAULT = 60;

	/**
	 * Default rate-limit window in seconds.
	 */
	protected const RATE_LIMIT_WINDOW_DEFAULT = 60;

	/**
	 * Safety bounds for the wpbot_rate_limit filter (limit, window).
	 */
	private const RATE_LIMIT_MIN = 1;
	private const RATE_LIMIT_MAX = 6000;
	private const RATE_LIMIT_WINDOW_MIN = 10;
	private const RATE_LIMIT_WINDOW_MAX = 3600;

	/**
	 * Register this controller's routes.
	 *
	 * @return void
	 */
	abstract public function register_routes();

	/**
	 * Register a single route inside the wpbot/v1 namespace.
	 *
	 * @param string   $path        Route path, e.g. /posts.
	 * @param string   $method      HTTP method.
	 * @param callable $callback    Route callback.
	 * @param callable $permission  Permission callback.
	 * @param array    $args        Optional argument schema (informational).
	 * @return void
	 */
	protected function register_route( $path, $method, $callback, $permission, array $args = array() ) {
		register_rest_route(
			\WPBot\Assistant\Admin_Settings::route_namespace(),
			$path,
			array(
				array(
					'methods'             => $method,
					'callback'            => $callback,
					'permission_callback' => $permission,
					'args'                => $args,
				),
			)
		);
	}

	/**
	 * Build a success response with the tracking header attached.
	 *
	 * @param Request_Context $context Request context.
	 * @param array           $data    Response payload.
	 * @param int             $status  HTTP status.
	 * @param array           $headers Extra headers.
	 * @return \WP_REST_Response
	 */
	protected function success( Request_Context $context, array $data, $status = 200, array $headers = array() ) {
		$headers['X-Request-Id'] = $context->request_id();

		return new \WP_REST_Response( $data, (int) $status, $headers );
	}

	/**
	 * Permission callback for read-only discovery endpoints.
	 *
	 * @param \WP_REST_Request $request REST request.
	 * @return bool|\WP_Error
	 */
	public function permission_read( $request ) {
		return $this->permission_for_capability( $request, 'read' );
	}

	/**
	 * Permission callback for the post collection endpoints.
	 *
	 * @param \WP_REST_Request $request REST request.
	 * @return bool|\WP_Error
	 */
	public function permission_edit_posts( $request ) {
		return $this->permission_for_capability( $request, 'edit_posts' );
	}

	/**
	 * Require an authenticated user holding a capability.
	 *
	 * @param \WP_REST_Request $request    REST request.
	 * @param string           $capability WordPress capability.
	 * @return bool|\WP_Error
	 */
	protected function permission_for_capability( $request, $capability ) {
		$context = Request_Context::from_request( $request );

		if ( ! is_user_logged_in() ) {
			return Error::make( 'WP_AUTH_FAILED', $context->request_id() );
		}

		if ( ! current_user_can( $capability ) ) {
			return Error::make( 'WP_CAPABILITY_DENIED', $context->request_id(), array( 'capability' => (string) $capability ) );
		}

		return $this->check_rate_limit( $request );
	}

	/**
	 * Idempotency replay / conflict resolution（各控制器共用）。
	 *
	 * @param Request_Context $context     Request context.
	 * @param array           $existing    Stored idempotency row.
	 * @param string          $request_hash Current request hash.
	 * @return \WP_REST_Response|\WP_Error
	 */
	protected function replay_or_conflict( Request_Context $context, array $existing, $request_hash ) {
		$stored_hash = isset( $existing['request_hash'] ) ? (string) $existing['request_hash'] : '';

		if ( ! hash_equals( $stored_hash, (string) $request_hash ) ) {
			return Error::make( 'WP_IDEMPOTENCY_CONFLICT', $context->request_id() );
		}

		$body = isset( $existing['response_body'] ) ? json_decode( (string) $existing['response_body'], true ) : null;
		if ( ! is_array( $body ) ) {
			return Error::make( 'WP_UPSTREAM_ERROR', $context->request_id() );
		}

		$status = isset( $existing['response_code'] ) ? (int) $existing['response_code'] : 0;
		if ( $status < 200 || $status > 299 ) {
			$status = 200;
		}

		return $this->success( $context, $body, $status, array( 'Idempotent-Replayed' => 'true' ) );
	}

	/**
	 * Enforce the documented per-user rate limit (docs/api-reference.md 1.9).
	 *
	 * Default is 60 requests per 60 seconds per WordPress user. The
	 * `wpbot_rate_limit` filter may return array( limit, window_seconds );
	 * values outside the safety bounds are clamped, never trusted.
	 *
	 * State lives in a transient so it works without extra tables and expires
	 * on its own. Over-limit requests return 429 WP_RATE_LIMITED with the
	 * `Retry-After` response header and `details.retry_after`.
	 *
	 * @param \WP_REST_Request $request REST request.
	 * @return true|\WP_Error
	 */
	protected function check_rate_limit( $request ) {
		$user_id = (int) get_current_user_id();
		if ( $user_id < 1 ) {
			// Unauthenticated requests are rejected by the permission callback;
			// rate limiting them here would let anonymous traffic fill the store.
			return true;
		}

		$limits = apply_filters( 'wpbot_rate_limit', array( self::RATE_LIMIT_DEFAULT, self::RATE_LIMIT_WINDOW_DEFAULT ), $user_id );
		if ( ! is_array( $limits ) || count( $limits ) < 2 ) {
			$limits = array( self::RATE_LIMIT_DEFAULT, self::RATE_LIMIT_WINDOW_DEFAULT );
		}

		$limit  = self::clamp_int( (int) $limits[0], self::RATE_LIMIT_MIN, self::RATE_LIMIT_MAX );
		$window = self::clamp_int( (int) $limits[1], self::RATE_LIMIT_WINDOW_MIN, self::RATE_LIMIT_WINDOW_MAX );
		$now    = (int) apply_filters( 'wpbot_rate_limit_now', time() );

		$key   = 'wpbot_rl_' . $user_id;
		$state = get_transient( $key );
		if ( ! is_array( $state ) || ! isset( $state['count'] ) || ! isset( $state['reset'] ) ) {
			$state = array(
				'count' => 0,
				'reset' => $now + $window,
			);
		}
		if ( (int) $state['reset'] <= $now ) {
			$state = array(
				'count' => 0,
				'reset' => $now + $window,
			);
		}

		$state['count'] = (int) $state['count'] + 1;

		if ( $state['count'] > $limit ) {
			$retry_after = max( 1, (int) $state['reset'] - $now );
			set_transient( $key, $state, $retry_after );

			$context = Request_Context::from_request( $request );
			$error   = Error::make( 'WP_RATE_LIMITED', $context->request_id(), array( 'retry_after' => $retry_after ) );
			if ( $error instanceof \WP_Error ) {
				// Attach the protocol header without relying on WP_Error::add_data(),
				// which keeps the error usable by any WP_Error-compatible runtime.
				$data            = $error->get_error_data();
				$data            = is_array( $data ) ? $data : array();
				$data['headers'] = array( 'Retry-After' => (string) $retry_after );
				$error           = new \WP_Error( $error->get_error_code(), $error->get_error_message(), $data );
			}

			return $error;
		}

		set_transient( $key, $state, max( 1, (int) $state['reset'] - $now ) );

		return true;
	}

	/**
	 * Clamp an integer into a closed range.
	 *
	 * @param int $value Raw value.
	 * @param int $min   Minimum.
	 * @param int $max   Maximum.
	 * @return int
	 */
	private static function clamp_int( $value, $min, $max ) {
		return max( (int) $min, min( (int) $max, (int) $value ) );
	}

	/**
	 * Standard WP_INVALID_PARAM error.
	 *
	 * @param Request_Context $context Request context.
	 * @param string          $field   Offending field name.
	 * @param int|null        $max     Maximum allowed value, when relevant.
	 * @return \WP_Error
	 */
	protected function invalid_param( Request_Context $context, $field, $max = null ) {
		$details = array( 'field' => (string) $field );
		if ( null !== $max ) {
			$details['max'] = (int) $max;
		}

		return Error::make( 'WP_INVALID_PARAM', $context->request_id(), $details );
	}

	/**
	 * Current UTC time as ISO-8601 with a trailing "Z".
	 *
	 * @return string
	 */
	protected function now_gmt() {
		return gmdate( 'Y-m-d\TH:i:s\Z' );
	}

	/**
	 * Resolve the site timezone plus a marker describing where it came from.
	 *
	 * `timezone_string` is preferred (IANA). WordPress falls back to a GMT
	 * offset when no IANA zone is configured; that case is reported as
	 * `gmt_offset` so Relay can warn the operator.
	 *
	 * @return array{timezone:string,source:string}
	 */
	protected function timezone_info() {
		$timezone_string = '';

		if ( function_exists( 'wp_timezone_string' ) ) {
			$value = wp_timezone_string();
			if ( is_string( $value ) ) {
				$timezone_string = trim( $value );
			}
		}

		if ( '' !== $timezone_string ) {
			if ( self::is_offset_string( $timezone_string ) ) {
				return array(
					'timezone' => self::normalize_offset( $timezone_string ),
					'source'   => 'gmt_offset',
				);
			}

			return array(
				'timezone' => $timezone_string,
				'source'   => 'timezone_string',
			);
		}

		$offset = function_exists( 'get_option' ) ? get_option( 'gmt_offset' ) : 0;
		$offset = is_numeric( $offset ) ? (float) $offset : 0.0;

		if ( 0.0 === $offset ) {
			return array(
				'timezone' => 'UTC',
				'source'   => 'utc',
			);
		}

		return array(
			'timezone' => self::format_offset( $offset ),
			'source'   => 'gmt_offset',
		);
	}

	/**
	 * Resolved site timezone name (IANA name, or UTC±HH:MM fallback).
	 *
	 * @return string
	 */
	protected function timezone_name() {
		$info = $this->timezone_info();

		return $info['timezone'];
	}

	/**
	 * Whether a string looks like a UTC offset rather than an IANA name.
	 *
	 * @param string $value Value to test.
	 * @return bool
	 */
	private static function is_offset_string( $value ) {
		return is_string( $value ) && 1 === preg_match( '/^(?:UTC)?[+-]\d{1,2}(?::?\d{2})?\z/i', $value );
	}

	/**
	 * Normalise an offset such as "+8", "+08:00" or "UTC-5" to "UTC+08:00".
	 *
	 * @param string $value Offset string.
	 * @return string
	 */
	private static function normalize_offset( $value ) {
		if ( is_string( $value ) && preg_match( '/^(?:UTC)?([+-])(\d{1,2})(?::?(\d{2}))?\z/i', $value, $matches ) ) {
			$hours   = (int) $matches[2];
			$minutes = ( isset( $matches[3] ) && '' !== $matches[3] ) ? (int) $matches[3] : 0;
			if ( $minutes > 59 ) {
				$minutes = 59;
			}
			if ( 0 === $hours && 0 === $minutes ) {
				return 'UTC';
			}

			return sprintf( 'UTC%s%02d:%02d', $matches[1], $hours, $minutes );
		}

		return 'UTC';
	}

	/**
	 * Format a numeric GMT offset as "UTC±HH:MM".
	 *
	 * @param float $offset Offset in hours.
	 * @return string
	 */
	private static function format_offset( $offset ) {
		$offset   = (float) $offset;
		$sign     = $offset < 0 ? '-' : '+';
		$absolute = abs( $offset );
		$hours    = (int) floor( $absolute );
		$minutes  = (int) round( ( $absolute - $hours ) * 60 );

		if ( 60 === $minutes ) {
			++$hours;
			$minutes = 0;
		}

		return sprintf( 'UTC%s%02d:%02d', $sign, $hours, $minutes );
	}

	/**
	 * Character length (UTF-8 aware).
	 *
	 * @param mixed $value Value to measure.
	 * @return int
	 */
	protected static function char_length( $value ) {
		$value = (string) $value;

		if ( function_exists( 'mb_strlen' ) ) {
			return (int) mb_strlen( $value, 'UTF-8' );
		}

		$count = preg_match_all( '/./us', $value );

		return false === $count ? strlen( $value ) : (int) $count;
	}

	/**
	 * UTF-8 safe truncation by character count.
	 *
	 * @param mixed $value Value to truncate.
	 * @param int   $max   Maximum characters.
	 * @return string
	 */
	protected static function truncate_chars( $value, $max ) {
		$value = (string) $value;
		$max   = (int) $max;

		if ( $max < 1 || self::char_length( $value ) <= $max ) {
			return $value;
		}

		if ( function_exists( 'mb_substr' ) ) {
			return (string) mb_substr( $value, 0, $max, 'UTF-8' );
		}

		if ( preg_match( '/^.{0,' . $max . '}/us', $value, $matches ) ) {
			return (string) $matches[0];
		}

		return substr( $value, 0, $max );
	}

	/**
	 * Remove control characters (used for post titles).
	 *
	 * @param mixed $value Raw value.
	 * @return string
	 */
	protected static function strip_control_characters( $value ) {
		$stripped = preg_replace( '/[\x00-\x1F\x7F]/', '', (string) $value );

		return is_string( $stripped ) ? $stripped : '';
	}

	/**
	 * Parse an integer-ish query/path value. Returns null when it is invalid.
	 *
	 * @param mixed $value Raw value.
	 * @return int|null
	 */
	protected static function parse_int( $value ) {
		if ( is_int( $value ) ) {
			return $value;
		}

		if ( is_string( $value ) && preg_match( '/^-?\d{1,10}\z/', $value ) ) {
			return (int) $value;
		}

		return null;
	}

	/**
	 * Whether the request targets the wpbot/v1 namespace.
	 *
	 * @param \WP_REST_Request $request REST request.
	 * @return bool
	 */
	private static function is_plugin_request( $request ) {
		if ( ! is_object( $request ) || ! method_exists( $request, 'get_route' ) ) {
			return false;
		}

		$route = $request->get_route();
		if ( ! is_string( $route ) ) {
			return false;
		}

		$base = '/' . \WPBot\Assistant\Admin_Settings::route_namespace();

		return $route === $base || 0 === strpos( $route, $base . '/' );
	}

	/**
	 * Whether the payload is the core `{code,message,data}` error shape.
	 *
	 * @param mixed $data Response data.
	 * @return bool
	 */
	private static function is_core_error_payload( $data ) {
		return is_array( $data )
			&& isset( $data['code'], $data['message'] )
			&& is_string( $data['code'] )
			&& ! isset( $data['request_id'] );
	}

	/**
	 * Build the documented error envelope response.
	 *
	 * @param \WP_Error $error      Error object.
	 * @param string    $request_id Request tracking id.
	 * @return \WP_REST_Response
	 */
	private static function build_error_response( \WP_Error $error, $request_id ) {
		$envelope = Error::envelope( $error, $request_id );
		$status   = Error::status_for_error( $error );
		$headers  = array( 'X-Request-Id' => $request_id );

		// Rate limiting (and future 4xx codes) may need protocol headers such as
		// Retry-After. Only scalar, plugin-controlled values are copied through.
		$data = $error->get_error_data();
		if ( is_array( $data ) && isset( $data['headers'] ) && is_array( $data['headers'] ) ) {
			foreach ( $data['headers'] as $name => $value ) {
				if ( is_string( $name ) && ( is_string( $value ) || is_int( $value ) ) ) {
					$headers[ $name ] = (string) $value;
				}
			}
		}

		$headers['X-Content-Type-Options'] = 'nosniff';
		$headers['Referrer-Policy']        = 'no-referrer';

		return new \WP_REST_Response( $envelope, $status, $headers );
	}

	/**
	 * Rebuild a WP_Error from the payload produced by
	 * rest_convert_error_to_response() (the shape rest_post_dispatch receives
	 * on a real request).
	 *
	 * The full error data array is preserved by WordPress inside `data`, so
	 * request_id, retryable and details survive the conversion.
	 *
	 * @param array $payload Converted error payload.
	 * @param int   $status  HTTP status of the response.
	 * @return \WP_Error
	 */
	private static function error_from_payload( array $payload, $status ) {
		$code    = isset( $payload['code'] ) && is_string( $payload['code'] ) ? $payload['code'] : '';
		$message = isset( $payload['message'] ) && is_string( $payload['message'] ) ? $payload['message'] : '';
		$data    = isset( $payload['data'] ) && is_array( $payload['data'] ) ? $payload['data'] : array();

		if ( ! isset( $data['status'] ) ) {
			$data['status'] = (int) $status;
		}

		return new \WP_Error( $code, $message, $data );
	}

	/**
	 * rest_post_dispatch filter: normalise errors and stamp X-Request-Id.
	 *
	 * @param mixed                 $response Response (WP_REST_Response or WP_Error).
	 * @param \WP_REST_Server|null  $server   REST server.
	 * @param \WP_REST_Request|null $request  REST request.
	 * @return mixed
	 */
	public static function finalize_response( $response, $server = null, $request = null ) {
		if ( ! $request instanceof \WP_REST_Request ) {
			return $response;
		}

		if ( ! self::is_plugin_request( $request ) ) {
			return $response;
		}

		$request_id = Request_Context::request_id_for( $request );

		if ( $response instanceof \WP_Error ) {
			return self::build_error_response( $response, $request_id );
		}

		if ( $response instanceof \WP_REST_Response ) {
			$status = (int) $response->get_status();
			$data   = $response->get_data();

			if ( $status >= 400 && self::is_core_error_payload( $data ) ) {
				return self::build_error_response( self::error_from_payload( $data, $status ), $request_id );
			}

			if ( method_exists( $response, 'header' ) ) {
				$response->header( 'X-Request-Id', $request_id );
				// JSON API 不应被浏览器嗅探成 HTML，也不应泄露来源页面。
				$response->header( 'X-Content-Type-Options', 'nosniff' );
				$response->header( 'Referrer-Policy', 'no-referrer' );
			}

			return $response;
		}

		return $response;
	}
}
