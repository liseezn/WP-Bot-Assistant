<?php
/**
 * Plain-PHP test runner for the wpbot-assistant plugin skeleton.
 *
 * No PHPUnit, no composer, no WordPress, no database.
 * Run: /tmp/php wp-plugin/wpbot-assistant/tests/run-tests.php
 *
 * @package WPBot\Assistant\Tests
 */

require_once __DIR__ . '/bootstrap.php';

use WPBot\Assistant\Idempotency;
use WPBot\Assistant\Rest\Capabilities_Controller;
use WPBot\Assistant\Rest\Health_Controller;
use WPBot\Assistant\Rest\Posts_Controller;
use WPBot\Assistant\Rest\Rest_Controller;
use WPBot\Assistant\Rest\Site_Controller;

/**
 * Thrown when an assertion fails.
 */
class WPBotTestFailure extends Exception {
}

/**
 * @param mixed $value Value to render.
 * @return string
 */
function wpbot_dump( $value ) {
	if ( $value instanceof WP_Error ) {
		return 'WP_Error(' . $value->get_error_code() . ': ' . $value->get_error_message() . ')';
	}
	if ( $value instanceof WP_REST_Response ) {
		return 'WP_REST_Response(' . $value->get_status() . ': ' . wpbot_dump( $value->get_data() ) . ')';
	}

	$encoded = json_encode( $value, JSON_UNESCAPED_UNICODE | JSON_UNESCAPED_SLASHES );

	return false === $encoded ? var_export( $value, true ) : $encoded;
}

/**
 * @param string $message Failure message.
 * @return void
 */
function wpbot_fail( $message ) {
	throw new WPBotTestFailure( $message );
}

/**
 * @param bool   $condition Condition.
 * @param string $message   Failure message.
 * @return void
 */
function wpbot_assert_true( $condition, $message ) {
	if ( ! $condition ) {
		wpbot_fail( $message . ' (expected truthy, got ' . wpbot_dump( $condition ) . ')' );
	}
}

/**
 * @param mixed  $expected Expected value.
 * @param mixed  $actual   Actual value.
 * @param string $message  Failure message.
 * @return void
 */
function wpbot_assert_same( $expected, $actual, $message ) {
	if ( $expected !== $actual ) {
		wpbot_fail( $message . ' (expected ' . wpbot_dump( $expected ) . ', got ' . wpbot_dump( $actual ) . ')' );
	}
}

/**
 * @param array  $array   Array.
 * @param string $key     Key.
 * @param string $message Failure message.
 * @return void
 */
function wpbot_assert_key( $array, $key, $message ) {
	if ( ! is_array( $array ) || ! array_key_exists( $key, $array ) ) {
		wpbot_fail( $message . ' (missing key "' . $key . '" in ' . wpbot_dump( $array ) . ')' );
	}
}

/**
 * @param array  $array   Array.
 * @param string $key     Key.
 * @param string $message Failure message.
 * @return void
 */
function wpbot_assert_no_key( $array, $key, $message ) {
	if ( is_array( $array ) && array_key_exists( $key, $array ) ) {
		wpbot_fail( $message . ' (unexpected key "' . $key . '" in ' . wpbot_dump( $array ) . ')' );
	}
}

/**
 * Case-insensitive response header lookup.
 *
 * @param WP_REST_Response $response Response.
 * @param string           $name     Header name.
 * @return string|null
 */
function wpbot_header( WP_REST_Response $response, $name ) {
	foreach ( $response->get_headers() as $key => $value ) {
		if ( 0 === strcasecmp( (string) $key, (string) $name ) ) {
			return (string) $value;
		}
	}

	return null;
}

/**
 * @param string     $method  HTTP method.
 * @param string     $route   Route.
 * @param array      $query   Query params.
 * @param array      $headers Headers.
 * @param array|null $json    JSON body.
 * @param string|null $body   Raw body (overrides JSON).
 * @return WP_REST_Request
 */
function wpbot_request( $method, $route, array $query = array(), array $headers = array(), array $json = null, $body = null ) {
	$request = new WP_REST_Request( $method, $route );

	if ( ! empty( $query ) ) {
		$request->set_query_params( $query );
	}

	foreach ( $headers as $name => $value ) {
		$request->set_header( $name, $value );
	}

	if ( null !== $json ) {
		$request->set_header( 'Content-Type', 'application/json; charset=utf-8' );
		$request->set_body( (string) json_encode( $json ) );
	}

	if ( null !== $body ) {
		$request->set_body( $body );
	}

	return $request;
}

/**
 * Mimic WP_REST_Server: run the permission callback first, then the handler.
 *
 * @param object           $controller        Controller instance.
 * @param string           $permission_method Permission method name.
 * @param string           $callback_method   Callback method name.
 * @param WP_REST_Request  $request           Request.
 * @return mixed
 */
function wpbot_dispatch( $controller, $permission_method, $callback_method, WP_REST_Request $request ) {
	$permission = $controller->$permission_method( $request );

	if ( $permission instanceof WP_Error ) {
		return $permission;
	}
	if ( false === $permission ) {
		return new WP_Error( 'rest_forbidden', 'Forbidden', array( 'status' => 403 ) );
	}

	return $controller->$callback_method( $request );
}

/**
 * Apply the rest_post_dispatch filter and require a WP_REST_Response.
 *
 * @param mixed           $result  Controller result.
 * @param WP_REST_Request $request Request.
 * @return WP_REST_Response
 */
function wpbot_as_response( $result, WP_REST_Request $request ) {
	$response = Rest_Controller::finalize_response( $result, null, $request );

	if ( ! $response instanceof WP_REST_Response ) {
		wpbot_fail( 'expected WP_REST_Response after finalize_response, got ' . wpbot_dump( $response ) );
	}

	return $response;
}

/**
 * Assert an error envelope.
 *
 * @param mixed           $result          Controller result.
 * @param WP_REST_Request $request         Request.
 * @param string          $expected_code   Expected WP_* code.
 * @param int             $expected_status Expected HTTP status.
 * @return array{0:WP_REST_Response,1:array}
 */
function wpbot_assert_error( $result, WP_REST_Request $request, $expected_code, $expected_status ) {
	$response = wpbot_as_response( $result, $request );
	$body     = $response->get_data();

	wpbot_assert_same( $expected_status, $response->get_status(), 'HTTP status for ' . $expected_code );
	wpbot_assert_true( is_array( $body ), 'error body must be a JSON object' );

	foreach ( array( 'code', 'message', 'request_id', 'retryable', 'details' ) as $key ) {
		wpbot_assert_key( $body, $key, 'error envelope field ' . $key );
	}

	wpbot_assert_same( $expected_code, $body['code'], 'error code' );
	wpbot_assert_true( is_string( $body['message'] ) && '' !== $body['message'], 'error message must be a non-empty string' );
	wpbot_assert_true( is_string( $body['request_id'] ) && '' !== $body['request_id'], 'request_id must be a non-empty string' );
	wpbot_assert_true( is_bool( $body['retryable'] ), 'retryable must be a boolean' );
	wpbot_assert_true( is_array( $body['details'] ) || $body['details'] instanceof stdClass, 'details must be an object' );

	$header_id = wpbot_header( $response, 'X-Request-Id' );
	wpbot_assert_true( null !== $header_id, 'X-Request-Id header must be present' );
	wpbot_assert_same( $body['request_id'], $header_id, 'request_id must match X-Request-Id' );

	return array( $response, $body );
}

/**
 * Assert a success response.
 *
 * @param mixed           $result          Controller result.
 * @param WP_REST_Request $request         Request.
 * @param int             $expected_status Expected HTTP status.
 * @return array{0:WP_REST_Response,1:array}
 */
function wpbot_assert_success( $result, WP_REST_Request $request, $expected_status = 200 ) {
	$response = wpbot_as_response( $result, $request );
	$body     = $response->get_data();

	wpbot_assert_same( $expected_status, $response->get_status(), 'success status' );
	wpbot_assert_true( is_array( $body ), 'success body must be a JSON object' );
	wpbot_assert_true( null !== wpbot_header( $response, 'X-Request-Id' ), 'X-Request-Id header must be present' );

	return array( $response, $body );
}

$GLOBALS['wpbot_tests'] = array();

/**
 * @param string   $name     Test name.
 * @param callable $callback Test body.
 * @return void
 */
function wpbot_test( $name, $callback ) {
	$GLOBALS['wpbot_tests'][] = array(
		'name'     => $name,
		'callback' => $callback,
	);
}

/**
 * Fresh editor session.
 *
 * @return void
 */
function wpbot_editor_session() {
	wpbot_test_reset();
	wpbot_test_set_user( wpbot_test_editor_caps() );
}

/**
 * Dispatch a post create request.
 *
 * @param array $body    JSON body.
 * @param array $headers Extra headers.
 * @param array $query   Query params.
 * @return array{0:WP_REST_Request,1:mixed}
 */
function wpbot_call_create( array $body, array $headers = array(), array $query = array() ) {
	$request = wpbot_request( 'POST', '/wpbot/v1/posts', $query, $headers, $body );
	$result  = wpbot_dispatch( new Posts_Controller(), 'permission_edit_posts', 'create_post', $request );

	return array( $request, $result );
}

/**
 * Dispatch a list request.
 *
 * @param array $query Query params.
 * @return array{0:WP_REST_Request,1:mixed}
 */
function wpbot_call_list( array $query ) {
	$request = wpbot_request( 'GET', '/wpbot/v1/posts', $query );
	$result  = wpbot_dispatch( new Posts_Controller(), 'permission_edit_posts', 'get_posts', $request );

	return array( $request, $result );
}

/**
 * Dispatch a detail request.
 *
 * @param int   $post_id Post id.
 * @param array $query   Query params.
 * @return array{0:WP_REST_Request,1:mixed}
 */
function wpbot_call_detail( $post_id, array $query = array() ) {
	$request = wpbot_request( 'GET', '/wpbot/v1/posts/' . (int) $post_id, $query );
	$request->set_url_params( array( 'id' => (string) $post_id ) );
	$result = wpbot_dispatch( new Posts_Controller(), 'permission_edit_posts', 'get_post', $request );

	return array( $request, $result );
}

/**
 * Dispatch a discovery GET request.
 *
 * @param string $route    Route.
 * @param object $controller Controller.
 * @param string $callback Callback method.
 * @return array{0:WP_REST_Request,1:mixed}
 */
function wpbot_call_discovery( $route, $controller, $callback ) {
	$request = wpbot_request( 'GET', $route );
	$result  = wpbot_dispatch( $controller, 'permission_read', $callback, $request );

	return array( $request, $result );
}

/* -------------------------------------------------------------------------
 * Required coverage (1-12)
 * ---------------------------------------------------------------------- */

wpbot_test(
	'T01 unknown body field is rejected with WP_UNKNOWN_FIELD',
	static function () {
		wpbot_editor_session();

		list( $request, $result ) = wpbot_call_create(
			array(
				'title'   => '标题',
				'content' => '<p>正文</p>',
				'bogus'   => true,
			),
			array( 'Idempotency-Key' => 't01-unknown-field' )
		);

		list( $response, $error ) = wpbot_assert_error( $result, $request, 'WP_UNKNOWN_FIELD', 400 );
		wpbot_assert_same( 'bogus', $error['details']['field'], 'offending field name' );
		wpbot_assert_same( 0, wpbot_test_post_count(), 'no post may be created' );
	}
);

wpbot_test(
	'T02 title > 200 and content > 20000 are rejected with WP_INVALID_PARAM',
	static function () {
		wpbot_editor_session();

		list( $request, $result ) = wpbot_call_create(
			array(
				'title'   => str_repeat( '字', 201 ),
				'content' => '<p>正文</p>',
			),
			array( 'Idempotency-Key' => 't02-title' )
		);
		list( , $error ) = wpbot_assert_error( $result, $request, 'WP_INVALID_PARAM', 400 );
		wpbot_assert_same( 'title', $error['details']['field'], 'title field' );
		wpbot_assert_same( WPBOT_TITLE_MAX_CHARS, $error['details']['max'], 'title max' );

		list( $request, $result ) = wpbot_call_create(
			array(
				'title'   => '标题',
				'content' => str_repeat( 'a', 20001 ),
			),
			array( 'Idempotency-Key' => 't02-content' )
		);
		list( , $error ) = wpbot_assert_error( $result, $request, 'WP_INVALID_PARAM', 400 );
		wpbot_assert_same( 'content', $error['details']['field'], 'content field' );
		wpbot_assert_same( WPBOT_CONTENT_MAX_CHARS, $error['details']['max'], 'content max' );

		wpbot_assert_same( 0, wpbot_test_post_count(), 'no post may be created' );
	}
);

wpbot_test(
	'T03 status=publish is rejected on create with WP_INVALID_PARAM',
	static function () {
		wpbot_editor_session();

		list( $request, $result ) = wpbot_call_create(
			array(
				'title'   => '标题',
				'content' => '<p>正文</p>',
				'status'  => 'publish',
			),
			array( 'Idempotency-Key' => 't03-publish' )
		);

		list( , $error ) = wpbot_assert_error( $result, $request, 'WP_INVALID_PARAM', 400 );
		wpbot_assert_same( 'status', $error['details']['field'], 'status field' );
		wpbot_assert_same( 0, wpbot_test_post_count(), 'publish must never be created through POST /posts' );
	}
);

wpbot_test(
	'T03b post type without REST support is rejected with WP_NOT_SUPPORTED',
	static function () {
		wpbot_editor_session();

		list( $request, $result ) = wpbot_call_create(
			array(
				'type'    => 'secret_type',
				'title'   => '标题',
				'content' => '<p>正文</p>',
			),
			array( 'Idempotency-Key' => 't03b-secret-type' )
		);

		wpbot_assert_error( $result, $request, 'WP_NOT_SUPPORTED', 501 );
	}
);

wpbot_test(
	'T04 per_page > 50 is rejected with WP_INVALID_PARAM (docs 1.8)',
	static function () {
		wpbot_editor_session();

		list( $request, $result ) = wpbot_call_list( array( 'per_page' => 51 ) );
		list( , $error ) = wpbot_assert_error( $result, $request, 'WP_INVALID_PARAM', 400 );
		wpbot_assert_same( 'per_page', $error['details']['field'], 'per_page field' );
		wpbot_assert_same( WPBOT_MAX_PER_PAGE, $error['details']['max'], 'per_page max' );

		list( $request, $result ) = wpbot_call_list( array( 'per_page' => 50 ) );
		list( , $data ) = wpbot_assert_success( $result, $request, 200 );
		wpbot_assert_same( 50, $data['pagination']['per_page'], 'per_page=50 must be accepted' );
	}
);

wpbot_test(
	'T05 missing Idempotency-Key is rejected with WP_INVALID_PARAM',
	static function () {
		wpbot_editor_session();

		list( $request, $result ) = wpbot_call_create(
			array(
				'title'   => '标题',
				'content' => '<p>正文</p>',
			)
		);

		list( , $error ) = wpbot_assert_error( $result, $request, 'WP_INVALID_PARAM', 400 );
		wpbot_assert_same( 'Idempotency-Key', $error['details']['field'], 'missing header field name' );
		wpbot_assert_same( 0, wpbot_test_post_count(), 'no post may be created without an idempotency key' );
	}
);

wpbot_test(
	'T06 same key + same body replays the first response',
	static function () {
		wpbot_editor_session();

		$body = array(
			'title'   => '重放草稿',
			'content' => '<p>正文</p>',
		);

		list( $request1, $result1 ) = wpbot_call_create( $body, array( 'Idempotency-Key' => 't06-replay' ) );
		list( $response1, $data1 )   = wpbot_assert_success( $result1, $request1, 201 );
		wpbot_assert_true( null === wpbot_header( $response1, 'Idempotent-Replayed' ), 'first response is not a replay' );

		list( $request2, $result2 ) = wpbot_call_create( $body, array( 'Idempotency-Key' => 't06-replay' ) );
		list( $response2, $data2 )   = wpbot_assert_success( $result2, $request2, 201 );

		wpbot_assert_same( wp_json_encode( $data1 ), wp_json_encode( $data2 ), 'replayed body must equal the first body' );
		wpbot_assert_same( 'true', wpbot_header( $response2, 'Idempotent-Replayed' ), 'replay header' );
		wpbot_assert_same( 1, wpbot_test_post_count(), 'replay must not create a second post' );

		$state = &wpbot_test_state();
		wpbot_assert_same( 1, $state['insert_calls'], 'wp_insert_post must run exactly once' );
	}
);

wpbot_test(
	'T07 same key + different body is rejected with WP_IDEMPOTENCY_CONFLICT',
	static function () {
		wpbot_editor_session();

		list( , $result1 ) = wpbot_call_create(
			array(
				'title'   => '第一个请求体',
				'content' => '<p>正文</p>',
			),
			array( 'Idempotency-Key' => 't07-conflict' )
		);
		list( , $data1 ) = wpbot_assert_success( $result1, new WP_REST_Request( 'POST', '/wpbot/v1/posts' ), 201 );

		list( $request2, $result2 ) = wpbot_call_create(
			array(
				'title'   => '第二个请求体',
				'content' => '<p>正文</p>',
			),
			array( 'Idempotency-Key' => 't07-conflict' )
		);

		wpbot_assert_error( $result2, $request2, 'WP_IDEMPOTENCY_CONFLICT', 409 );
		wpbot_assert_same( 1, wpbot_test_post_count(), 'conflicting request must not create a post' );
		wpbot_assert_same( 1, $data1['id'], 'first post id' );
	}
);

wpbot_test(
	'T08 X-WPBot-Request-Id is echoed when valid, regenerated when invalid',
	static function () {
		wpbot_editor_session();

		$valid_id = 'client-trace_01:A.B';
		$request  = wpbot_request( 'GET', '/wpbot/v1/health', array(), array( 'X-WPBot-Request-Id' => $valid_id ) );
		$result   = wpbot_dispatch( new Health_Controller(), 'permission_read', 'get_health', $request );
		list( $response ) = wpbot_assert_success( $result, $request, 200 );
		wpbot_assert_same( $valid_id, wpbot_header( $response, 'X-Request-Id' ), 'valid request id must be echoed' );

		list( $request, $result ) = wpbot_call_create(
			array(
				'title'   => '请求 ID 测试',
				'content' => '<p>正文</p>',
			),
			array(
				'Idempotency-Key'    => 't08-request-id',
				'X-WPBot-Request-Id' => 'bad id!',
			)
		);
		list( $response, $data ) = wpbot_assert_success( $result, $request, 201 );
		$generated               = wpbot_header( $response, 'X-Request-Id' );
		wpbot_assert_true( 1 === preg_match( '/^req_[0-9a-f]{32}$/', (string) $generated ), 'invalid header replaced on success: ' . $generated );
		wpbot_assert_same( 36, strlen( (string) $generated ), 'request id length is req_ + 32 hex' );
		wpbot_assert_same( 1, $data['id'], 'post still created' );

		$request = wpbot_request(
			'POST',
			'/wpbot/v1/posts',
			array(),
			array( 'X-WPBot-Request-Id' => 'bad id!' ),
			array(
				'title'   => '缺少幂等键',
				'content' => '<p>正文</p>',
			)
		);
		$result = wpbot_dispatch( new Posts_Controller(), 'permission_edit_posts', 'create_post', $request );
		list( $error_response, $error ) = wpbot_assert_error( $result, $request, 'WP_INVALID_PARAM', 400 );
		wpbot_assert_true( 1 === preg_match( '/^req_[0-9a-f]{32}$/', $error['request_id'] ), 'generated request id format: ' . $error['request_id'] );
		wpbot_assert_same( 36, strlen( $error['request_id'] ), 'generated request id length' );
		wpbot_assert_same( $error['request_id'], wpbot_header( $error_response, 'X-Request-Id' ), 'generated id echoed in error header' );

		$request = wpbot_request( 'GET', '/wpbot/v1/posts', array( 'per_page' => 51 ) );
		$request->set_header( 'X-WPBot-Request-Id', str_repeat( 'a', 65 ) );
		$result = wpbot_dispatch( new Posts_Controller(), 'permission_edit_posts', 'get_posts', $request );
		list( , $error ) = wpbot_assert_error( $result, $request, 'WP_INVALID_PARAM', 400 );
		wpbot_assert_true( 1 === preg_match( '/^req_[0-9a-f]{32}$/', $error['request_id'] ), 'over-long request id must be replaced' );
		wpbot_assert_same( 36, strlen( $error['request_id'] ), 'replaced request id length' );
	}
);

wpbot_test(
	'T09 unauthenticated access returns 401 WP_AUTH_FAILED',
	static function () {
		wpbot_test_reset();
		wpbot_test_logout();

		list( $request, $result ) = wpbot_call_discovery( '/wpbot/v1/health', new Health_Controller(), 'get_health' );
		wpbot_assert_error( $result, $request, 'WP_AUTH_FAILED', 401 );

		list( $request, $result ) = wpbot_call_create(
			array(
				'title'   => '标题',
				'content' => '<p>正文</p>',
			),
			array( 'Idempotency-Key' => 't09-unauth' )
		);
		wpbot_assert_error( $result, $request, 'WP_AUTH_FAILED', 401 );
		wpbot_assert_same( 0, wpbot_test_post_count(), 'anonymous request must not create posts' );
	}
);

wpbot_test(
	'T10 missing capability returns 403 WP_CAPABILITY_DENIED',
	static function () {
		wpbot_test_reset();
		wpbot_test_set_user( wpbot_test_subscriber_caps(), array( 'subscriber' ), 'Subscriber' );

		list( $request, $result ) = wpbot_call_create(
			array(
				'title'   => '标题',
				'content' => '<p>正文</p>',
			),
			array( 'Idempotency-Key' => 't10-forbidden' )
		);

		list( , $error ) = wpbot_assert_error( $result, $request, 'WP_CAPABILITY_DENIED', 403 );
		wpbot_assert_same( 'edit_posts', $error['details']['capability'], 'denied capability' );
		wpbot_assert_same( 0, wpbot_test_post_count(), 'forbidden request must not create posts' );

		list( $request, $result ) = wpbot_call_list( array() );
		wpbot_assert_error( $result, $request, 'WP_CAPABILITY_DENIED', 403 );
	}
);

wpbot_test(
	'T11 error envelope has every documented field',
	static function () {
		wpbot_test_reset();
		wpbot_test_set_user( wpbot_test_subscriber_caps(), array( 'subscriber' ), 'Subscriber' );

		list( $request, $result ) = wpbot_call_list( array() );
		list( $response, $error ) = wpbot_assert_error( $result, $request, 'WP_CAPABILITY_DENIED', 403 );

		wpbot_assert_same(
			array( 'code', 'message', 'request_id', 'retryable', 'details' ),
			array_keys( $error ),
			'envelope keys and order'
		);
		wpbot_assert_true( 1 === preg_match( '/^WP_[A-Z_]+$/', $error['code'] ), 'code looks like WP_*' );
		wpbot_assert_same( false, $error['retryable'], 'capability error is not retryable' );
		wpbot_assert_same( 'edit_posts', $error['details']['capability'], 'details capability' );

		$state            = &wpbot_test_state();
		$state['db_down'] = true;

		list( $request, $result ) = wpbot_call_discovery( '/wpbot/v1/health', new Health_Controller(), 'get_health' );
		list( , $error )          = wpbot_assert_error( $result, $request, 'WP_UPSTREAM_ERROR', 502 );
		wpbot_assert_same( true, $error['retryable'], 'upstream errors are retryable' );
	}
);

wpbot_test(
	'T12 body over 262144 bytes returns 413 WP_BODY_TOO_LARGE',
	static function () {
		wpbot_editor_session();

		list( $request, $result ) = wpbot_call_create(
			array(
				'title'   => '超大请求',
				'content' => str_repeat( 'a', WPBOT_MAX_BODY_BYTES + 16 ),
			),
			array( 'Idempotency-Key' => 't12-too-large' )
		);

		list( , $error ) = wpbot_assert_error( $result, $request, 'WP_BODY_TOO_LARGE', 413 );
		wpbot_assert_same( WPBOT_MAX_BODY_BYTES, $error['details']['max'], 'body max bytes' );
		wpbot_assert_true( strlen( $request->get_body() ) > WPBOT_MAX_BODY_BYTES, 'test request really exceeds the limit' );
		wpbot_assert_same( 0, wpbot_test_post_count(), 'oversized request must not create posts' );
	}
);

/* -------------------------------------------------------------------------
 * Additional coverage
 * ---------------------------------------------------------------------- */

wpbot_test(
	'T13 GET /health returns the documented fields',
	static function () {
		wpbot_editor_session();

		list( $request, $result ) = wpbot_call_discovery( '/wpbot/v1/health', new Health_Controller(), 'get_health' );
		list( , $data )           = wpbot_assert_success( $result, $request, 200 );

		foreach ( array( 'ok', 'plugin_version', 'api_version', 'wp_version', 'php_version', 'db_ok', 'server_time_gmt', 'supported_api_versions' ) as $key ) {
			wpbot_assert_key( $data, $key, 'health field ' . $key );
		}

		wpbot_assert_same( true, $data['ok'], 'ok' );
		wpbot_assert_same( WPBOT_ASSISTANT_VERSION, $data['plugin_version'], 'plugin_version' );
		wpbot_assert_same( 'wpbot/v1', $data['api_version'], 'api_version' );
		wpbot_assert_same( PHP_VERSION, $data['php_version'], 'php_version' );
		wpbot_assert_same( true, $data['db_ok'], 'db_ok' );
		wpbot_assert_true( 1 === preg_match( '/^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}Z$/', $data['server_time_gmt'] ), 'server_time_gmt ends with Z' );
		wpbot_assert_same( array( 'wpbot/v1' ), $data['supported_api_versions'], 'supported_api_versions' );
	}
);

wpbot_test(
	'T14 GET /site returns site identity, timezone and versions',
	static function () {
		wpbot_editor_session();

		list( $request, $result ) = wpbot_call_discovery( '/wpbot/v1/site', new Site_Controller(), 'get_site' );
		list( , $data )           = wpbot_assert_success( $result, $request, 200 );

		foreach ( array( 'name', 'url', 'home_url', 'wp_version', 'plugin_version', 'api_version', 'timezone', 'timezone_source', 'locale', 'permalink_structure', 'https', 'multisite', 'server_time_gmt' ) as $key ) {
			wpbot_assert_key( $data, $key, 'site field ' . $key );
		}

		wpbot_assert_same( '示例站点', $data['name'], 'site name' );
		wpbot_assert_same( 'https://example.com', $data['url'], 'site url' );
		wpbot_assert_same( 'https://example.com', $data['home_url'], 'home url' );
		wpbot_assert_same( 'Asia/Shanghai', $data['timezone'], 'IANA timezone' );
		wpbot_assert_same( 'timezone_string', $data['timezone_source'], 'timezone source' );
		wpbot_assert_same( 'zh_CN', $data['locale'], 'locale' );
		wpbot_assert_same( '/%postname%/', $data['permalink_structure'], 'permalink structure' );
		wpbot_assert_same( true, $data['https'], 'https' );
		wpbot_assert_same( false, $data['multisite'], 'multisite' );
	}
);

wpbot_test(
	'T15 timezone falls back to a UTC offset and is marked',
	static function () {
		wpbot_editor_session();

		$state                                  = &wpbot_test_state();
		$state['options']['timezone_string']    = '';
		$state['options']['gmt_offset']         = 5.5;

		list( $request, $result ) = wpbot_call_discovery( '/wpbot/v1/site', new Site_Controller(), 'get_site' );
		list( , $data )           = wpbot_assert_success( $result, $request, 200 );
		wpbot_assert_same( 'UTC+05:30', $data['timezone'], 'offset fallback value' );
		wpbot_assert_same( 'gmt_offset', $data['timezone_source'], 'offset fallback marker' );

		$state['options']['gmt_offset'] = 0;

		list( $request, $result ) = wpbot_call_discovery( '/wpbot/v1/site', new Site_Controller(), 'get_site' );
		list( , $data )           = wpbot_assert_success( $result, $request, 200 );
		wpbot_assert_same( 'UTC', $data['timezone'], 'zero offset value' );
		wpbot_assert_same( 'gmt_offset', $data['timezone_source'], 'zero offset marker' );
	}
);

wpbot_test(
	'T16 GET /capabilities exposes roles, post types, features and limits',
	static function () {
		wpbot_editor_session();

		list( $request, $result ) = wpbot_call_discovery( '/wpbot/v1/capabilities', new Capabilities_Controller(), 'get_capabilities' );
		list( , $data )           = wpbot_assert_success( $result, $request, 200 );

		foreach ( array( 'user', 'post_types', 'features', 'limits' ) as $key ) {
			wpbot_assert_key( $data, $key, 'capabilities field ' . $key );
		}

		wpbot_assert_same( 7, $data['user']['id'], 'user id' );
		wpbot_assert_same( 'Bot Editor', $data['user']['display_name'], 'display_name' );
		wpbot_assert_same( array( 'editor' ), $data['user']['roles'], 'roles' );
		wpbot_assert_same( true, $data['user']['can']['edit_posts'], 'can.edit_posts' );
		wpbot_assert_same( false, $data['user']['can']['upload_files'], 'can.upload_files' );

		$type_names = array();
		foreach ( $data['post_types'] as $descriptor ) {
			$type_names[] = $descriptor['name'];
			foreach ( array( 'name', 'label', 'rest_base', 'rest_enabled', 'supports_editor', 'capabilities' ) as $key ) {
				wpbot_assert_key( $descriptor, $key, 'post type field ' . $key );
			}
			foreach ( array( 'create', 'edit', 'publish', 'delete' ) as $key ) {
				wpbot_assert_key( $descriptor['capabilities'], $key, 'post type capability ' . $key );
			}
		}

		wpbot_assert_same( array( 'post', 'page' ), $type_names, 'editable REST post types only' );
		wpbot_assert_same( 'edit_posts', $data['post_types'][0]['capabilities']['create'], 'post create capability' );
		wpbot_assert_same( 'edit_pages', $data['post_types'][1]['capabilities']['create'], 'page create capability' );

		foreach ( array( 'comments', 'blocks', 'media_upload', 'idempotency' ) as $key ) {
			wpbot_assert_key( $data['features'], $key, 'feature ' . $key );
			wpbot_assert_true( is_bool( $data['features'][ $key ] ), 'feature ' . $key . ' is boolean' );
		}
		wpbot_assert_same( true, $data['features']['idempotency'], 'idempotency feature' );

		wpbot_assert_same( WPBOT_MAX_PER_PAGE, $data['limits']['max_per_page'], 'max_per_page' );
		wpbot_assert_same( WPBOT_MAX_BODY_BYTES, $data['limits']['max_body_bytes'], 'max_body_bytes' );
		wpbot_assert_same( WPBOT_CONTENT_MAX_CHARS, $data['limits']['content_max_chars'], 'content_max_chars' );
	}
);

wpbot_test(
	'T17 GET /posts lists summaries without content',
	static function () {
		wpbot_editor_session();

		wpbot_test_add_post(
			array(
				'post_status' => 'draft',
				'post_title'  => '草稿 A',
			)
		);
		wpbot_test_add_post(
			array(
				'post_status'   => 'publish',
				'post_title'    => '发布 B',
				'post_date_gmt' => gmdate( 'Y-m-d H:i:s' ),
			)
		);
		wpbot_test_add_post(
			array(
				'post_type'   => 'page',
				'post_status' => 'draft',
				'post_title'  => '页面 C',
			)
		);

		list( $request, $result ) = wpbot_call_list(
			array(
				'type'     => 'post',
				'status'   => 'any',
				'per_page' => 10,
			)
		);
		list( , $data ) = wpbot_assert_success( $result, $request, 200 );

		wpbot_assert_same( 2, count( $data['items'] ), 'only post type items' );
		foreach ( $data['items'] as $item ) {
			wpbot_assert_no_key( $item, 'content', 'list items must not include content' );
			foreach ( array( 'id', 'type', 'status', 'title', 'slug', 'excerpt', 'link', 'edit_link', 'author', 'date_gmt', 'modified_gmt', 'site_timezone', 'content_truncated' ) as $key ) {
				wpbot_assert_key( $item, $key, 'list item field ' . $key );
			}
			wpbot_assert_same( false, $item['content_truncated'], 'list item content_truncated' );
			wpbot_assert_same( 'Asia/Shanghai', $item['site_timezone'], 'list item site_timezone' );
			wpbot_assert_same( 7, $item['author']['id'], 'list item author id' );
			wpbot_assert_true( 1 === preg_match( '/^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}Z$/', $item['date_gmt'] ), 'date_gmt ends with Z' );
		}

		wpbot_assert_same( 1, $data['pagination']['page'], 'pagination page' );
		wpbot_assert_same( 10, $data['pagination']['per_page'], 'pagination per_page' );
		wpbot_assert_same( 2, $data['pagination']['total'], 'pagination total' );
		wpbot_assert_same( 1, $data['pagination']['total_pages'], 'pagination total_pages' );

		$state = &wpbot_test_state();
		wpbot_assert_same( 'post', $state['last_query_args']['post_type'], 'WP_Query post_type' );
		wpbot_assert_same( 'any', $state['last_query_args']['post_status'], 'WP_Query post_status' );
		wpbot_assert_same( 10, $state['last_query_args']['posts_per_page'], 'WP_Query posts_per_page' );
		wpbot_assert_same( 'date', $state['last_query_args']['orderby'], 'WP_Query orderby' );
		wpbot_assert_same( 'DESC', $state['last_query_args']['order'], 'WP_Query order' );
	}
);

wpbot_test(
	'T18 GET /posts validates every query parameter',
	static function () {
		wpbot_editor_session();

		$invalid = array(
			'status'   => 'nonsense',
			'orderby'  => 'title',
			'order'    => 'sideways',
			'page'     => 0,
			'per_page' => 0,
			'author'   => -3,
			'type'     => 'does_not_exist',
		);

		foreach ( $invalid as $name => $value ) {
			list( $request, $result ) = wpbot_call_list( array( $name => $value ) );
			list( , $error )          = wpbot_assert_error( $result, $request, 'WP_INVALID_PARAM', 400 );
			wpbot_assert_same( $name, $error['details']['field'], 'invalid query field ' . $name );
		}

		list( $request, $result ) = wpbot_call_list( array( 'foo' => 'bar' ) );
		list( , $error )          = wpbot_assert_error( $result, $request, 'WP_UNKNOWN_FIELD', 400 );
		wpbot_assert_same( 'foo', $error['details']['field'], 'unknown query field' );

		list( $request, $result ) = wpbot_call_list( array( 'type' => 'secret_type' ) );
		wpbot_assert_error( $result, $request, 'WP_NOT_SUPPORTED', 501 );

		list( $request, $result ) = wpbot_call_list( array( '_fields' => 'id' ) );
		wpbot_assert_success( $result, $request, 200 );
	}
);

wpbot_test(
	'T19 GET /posts/{id} truncates content and hides invisible objects',
	static function () {
		wpbot_editor_session();

		$long_content = str_repeat( 'a', 25000 );
		$post_id      = wpbot_test_add_post(
			array(
				'post_status'       => 'publish',
				'post_content'      => $long_content,
				'post_date_gmt'     => gmdate( 'Y-m-d H:i:s' ),
				'post_modified_gmt' => gmdate( 'Y-m-d H:i:s' ),
			)
		);

		list( $request, $result ) = wpbot_call_detail( $post_id );
		list( , $data )           = wpbot_assert_success( $result, $request, 200 );

		foreach ( array( 'id', 'type', 'status', 'title', 'slug', 'excerpt', 'link', 'edit_link', 'author', 'date_gmt', 'modified_gmt', 'site_timezone', 'content_format', 'content', 'content_truncated', 'categories', 'tags' ) as $key ) {
			wpbot_assert_key( $data, $key, 'detail field ' . $key );
		}

		wpbot_assert_same( 20000, mb_strlen( $data['content'], 'UTF-8' ), 'content truncated to 20000 characters' );
		wpbot_assert_same( true, $data['content_truncated'], 'content_truncated flag' );
		wpbot_assert_same( 'html', $data['content_format'], 'content_format default' );
		wpbot_assert_same( array(), $data['categories'], 'categories empty' );
		wpbot_assert_same( array(), $data['tags'], 'tags empty' );

		list( $request, $result ) = wpbot_call_detail( 9999 );
		list( , $error )          = wpbot_assert_error( $result, $request, 'WP_OBJECT_NOT_FOUND', 404 );
		wpbot_assert_same( 9999, $error['details']['post_id'], 'missing post_id' );

		list( $request, $result ) = wpbot_call_detail( 0 );
		wpbot_assert_error( $result, $request, 'WP_INVALID_PARAM', 400 );

		$secret_id                = wpbot_test_add_post( array( 'post_type' => 'secret_type' ) );
		list( $request, $result ) = wpbot_call_detail( $secret_id );
		wpbot_assert_error( $result, $request, 'WP_NOT_SUPPORTED', 501 );

		// A query parameter must never override the id from the matched route.
		$second_id                = wpbot_test_add_post( array( 'post_title' => '第二篇文章' ) );
		list( $request, $result ) = wpbot_call_detail( $post_id, array( 'id' => $second_id ) );
		list( , $data )           = wpbot_assert_success( $result, $request, 200 );
		wpbot_assert_same( $post_id, $data['id'], 'route id wins over query id' );
		wpbot_assert_same( '测试文章 ' . $post_id, $data['title'], 'route id resolves the expected post' );

		// Another author's post is invisible to an author-level user.
		wpbot_test_set_user( wpbot_test_author_caps(), array( 'author' ), 'Author' );
		$foreign_id               = wpbot_test_add_post( array( 'post_author' => 99 ) );
		list( $request, $result ) = wpbot_call_detail( $foreign_id );
		wpbot_assert_error( $result, $request, 'WP_OBJECT_NOT_FOUND', 404 );
	}
);

wpbot_test(
	'T20 POST /posts returns a complete 201 Post object',
	static function () {
		wpbot_editor_session();

		list( $request, $result ) = wpbot_call_create(
			array(
				'type'           => 'post',
				'title'          => '  标题  ',
				'content'        => '<p>你好</p>',
				'excerpt'        => '摘要',
				'slug'           => 'Hello World!',
				'status'         => 'pending',
				'content_format' => 'blocks',
				'categories'     => array( 3 ),
				'tags'           => array( 9 ),
			),
			array( 'Idempotency-Key' => 't20-full-create' )
		);
		list( , $data ) = wpbot_assert_success( $result, $request, 201 );

		wpbot_assert_same( 1, $data['id'], 'created id' );
		wpbot_assert_same( 'post', $data['type'], 'type' );
		wpbot_assert_same( 'pending', $data['status'], 'status' );
		wpbot_assert_same( '  标题  ', $data['title'], 'title kept verbatim (no control characters)' );
		wpbot_assert_same( 'hello-world', $data['slug'], 'slug normalised' );
		wpbot_assert_same( '摘要', $data['excerpt'], 'excerpt' );
		wpbot_assert_same( '<p>你好</p>', $data['content'], 'content' );
		wpbot_assert_same( 'blocks', $data['content_format'], 'content_format echoed on create' );
		wpbot_assert_same( false, $data['content_truncated'], 'content_truncated' );
		wpbot_assert_same( 7, $data['author']['id'], 'author id' );
		wpbot_assert_same( 'Bot Editor', $data['author']['display_name'], 'author display name' );
		wpbot_assert_same( array( array( 'id' => 3, 'name' => 'Term 3' ) ), $data['categories'], 'categories' );
		wpbot_assert_same( array( array( 'id' => 9, 'name' => 'Term 9' ) ), $data['tags'], 'tags' );
		wpbot_assert_true( 1 === preg_match( '/^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}Z$/', $data['date_gmt'] ), 'date_gmt ends with Z' );

		$state = &wpbot_test_state();
		wpbot_assert_same( 'pending', $state['posts'][1]->post_status, 'stored status' );
		wpbot_assert_same( 1, $state['insert_calls'], 'one insert' );
		wpbot_assert_same( 2, $state['kses_calls'], 'content and excerpt pass through KSES' );

		list( $request, $result ) = wpbot_call_detail( 1 );
		wpbot_assert_success( $result, $request, 200 );
	}
);

wpbot_test(
	'T21 Idempotency-Key format is validated',
	static function () {
		wpbot_editor_session();

		list( $request, $result ) = wpbot_call_create(
			array(
				'title'   => '标题',
				'content' => '<p>正文</p>',
			),
			array( 'Idempotency-Key' => 'bad key!' )
		);
		list( , $error ) = wpbot_assert_error( $result, $request, 'WP_INVALID_PARAM', 400 );
		wpbot_assert_same( 'Idempotency-Key', $error['details']['field'], 'invalid key field' );

		list( $request, $result ) = wpbot_call_create(
			array(
				'title'   => '标题',
				'content' => '<p>正文</p>',
			),
			array( 'Idempotency-Key' => str_repeat( 'a', 129 ) )
		);
		wpbot_assert_error( $result, $request, 'WP_INVALID_PARAM', 400 );

		$valid_key                = str_repeat( 'a', 128 );
		list( $request, $result ) = wpbot_call_create(
			array(
				'title'   => '标题',
				'content' => '<p>正文</p>',
			),
			array( 'Idempotency-Key' => $valid_key )
		);
		wpbot_assert_success( $result, $request, 201 );
		wpbot_assert_same( 1, wpbot_test_post_count(), 'valid 128-char key accepted' );
	}
);

wpbot_test(
	'T22 malformed or non-object JSON bodies return WP_INVALID_PARAM',
	static function () {
		wpbot_editor_session();

		$request = wpbot_request( 'POST', '/wpbot/v1/posts', array(), array( 'Idempotency-Key' => 't22-empty' ) );
		$request->set_body( 'not-json' );
		$result = wpbot_dispatch( new Posts_Controller(), 'permission_edit_posts', 'create_post', $request );
		wpbot_assert_error( $result, $request, 'WP_INVALID_PARAM', 400 );

		$request = wpbot_request( 'POST', '/wpbot/v1/posts', array(), array( 'Idempotency-Key' => 't22-empty-body' ) );
		$result  = wpbot_dispatch( new Posts_Controller(), 'permission_edit_posts', 'create_post', $request );
		wpbot_assert_error( $result, $request, 'WP_INVALID_PARAM', 400 );

		$request = wpbot_request( 'POST', '/wpbot/v1/posts', array(), array( 'Idempotency-Key' => 't22-array' ), null, '["a","b"]' );
		$result  = wpbot_dispatch( new Posts_Controller(), 'permission_edit_posts', 'create_post', $request );
		wpbot_assert_error( $result, $request, 'WP_INVALID_PARAM', 400 );
	}
);

wpbot_test(
	'T23 activation creates the idempotency table via dbDelta',
	static function () {
		wpbot_test_reset();

		WPBot\Assistant\Plugin::activate();

		$state = &wpbot_test_state();
		wpbot_assert_same( 1, count( $state['dbdelta'] ), 'dbDelta called once' );

		$sql = isset( $state['dbdelta'][0] ) ? $state['dbdelta'][0] : '';
		wpbot_assert_true( false !== strpos( $sql, 'wp_wpbot_idempotency' ), 'table name uses site prefix' );
		wpbot_assert_true( false !== strpos( $sql, 'UNIQUE KEY wpbot_user_scope_key (user_id,scope,idem_key)' ), 'unique key' );
		wpbot_assert_true( false !== strpos( $sql, 'PRIMARY KEY  (id)' ), 'dbDelta primary key formatting' );
		wpbot_assert_true( false !== strpos( $sql, 'response_body longtext NOT NULL' ), 'response body column' );
		wpbot_assert_same( WPBOT_IDEMPOTENCY_DB_VERSION, get_option( 'wpbot_assistant_db_version' ), 'db version option' );
	}
);

wpbot_test(
	'T24 REST routes are registered under wpbot/v1',
	static function () {
		wpbot_test_reset();

		WPBot\Assistant\Plugin::instance()->register_routes();

		$state = &wpbot_test_state();
		wpbot_assert_same( 6, count( $state['routes'] ), 'six routes registered' );

		$paths = array();
		foreach ( $state['routes'] as $route ) {
			wpbot_assert_same( 'wpbot/v1', $route['namespace'], 'route namespace' );
			wpbot_assert_true( isset( $route['args'][0]['callback'], $route['args'][0]['permission_callback'] ), 'route has callback and permission callback' );
			$paths[] = $route['route'] . ' ' . strtoupper( (string) $route['args'][0]['methods'] );
		}

		$expected = array(
			'/health GET',
			'/site GET',
			'/capabilities GET',
			'/posts GET',
			'/posts POST',
			'/posts/(?P<id>\d+) GET',
		);

		wpbot_assert_same( $expected, $paths, 'registered routes' );
	}
);

wpbot_test(
	'T25 expired idempotency rows are purged on write',
	static function () {
		wpbot_editor_session();

		global $wpdb;

		$table = Idempotency::table_name();
		$wpdb->insert(
			$table,
			array(
				'user_id'       => 7,
				'scope'         => Idempotency::SCOPE_POSTS_CREATE,
				'idem_key'      => 'expired-key',
				'request_hash'  => str_repeat( 'f', 64 ),
				'response_code' => 201,
				'response_body' => '{}',
				'created_at'    => gmdate( 'Y-m-d H:i:s', time() - ( WPBOT_IDEMPOTENCY_TTL + 60 ) ),
			)
		);

		wpbot_assert_same( 1, count( $wpdb->tables[ $table ] ), 'expired row inserted' );

		Idempotency::purge_expired();

		wpbot_assert_same( 0, count( $wpdb->tables[ $table ] ), 'expired row removed' );
	}
);

wpbot_test(
	'T26 upstream insert failure returns 502 WP_UPSTREAM_ERROR',
	static function () {
		wpbot_editor_session();

		$state                = &wpbot_test_state();
		$state['insert_fail'] = true;

		list( $request, $result ) = wpbot_call_create(
			array(
				'title'   => '标题',
				'content' => '<p>正文</p>',
			),
			array( 'Idempotency-Key' => 't26-upstream' )
		);

		list( , $error ) = wpbot_assert_error( $result, $request, 'WP_UPSTREAM_ERROR', 502 );
		wpbot_assert_same( true, $error['retryable'], 'upstream error retryable' );
	}
);

wpbot_test(
	'T27 listed drafts are scoped to the current author without edit_others_posts',
	static function () {
		wpbot_test_reset();
		wpbot_test_set_user( wpbot_test_author_caps(), array( 'author' ), 'Author' );

		wpbot_test_add_post(
			array(
				'post_author' => 7,
				'post_title'  => '自己的草稿',
			)
		);
		wpbot_test_add_post(
			array(
				'post_author' => 99,
				'post_title'  => '别人的草稿',
			)
		);

		list( $request, $result ) = wpbot_call_list( array( 'status' => 'draft' ) );
		list( , $data )           = wpbot_assert_success( $result, $request, 200 );

		wpbot_assert_same( 1, count( $data['items'] ), 'only own drafts are listed' );
		wpbot_assert_same( '自己的草稿', $data['items'][0]['title'], 'own draft title' );

		$state = &wpbot_test_state();
		wpbot_assert_same( 7, $state['last_query_args']['author'], 'WP_Query author forced to current user' );
		wpbot_assert_same( 'editable', $state['last_query_args']['perm'], 'WP_Query perm=editable for SQL-level scoping' );

		list( $request, $result ) = wpbot_call_list( array( 'author' => 99 ) );
		wpbot_assert_error( $result, $request, 'WP_CAPABILITY_DENIED', 403 );
	}
);

wpbot_test(
	'T28 core error conversion keeps envelope details and request id',
	static function () {
		wpbot_test_reset();
		wpbot_test_set_user( wpbot_test_subscriber_caps(), array( 'subscriber' ), 'Subscriber' );

		$trace   = 'trace-28';
		$request = wpbot_request( 'GET', '/wpbot/v1/posts', array(), array( 'X-WPBot-Request-Id' => $trace ) );
		$result  = wpbot_dispatch( new Posts_Controller(), 'permission_edit_posts', 'get_posts', $request );

		wpbot_assert_true( $result instanceof WP_Error, 'permission callback returns WP_Error' );

		// Mimic WP_REST_Server: errors are converted to a response before rest_post_dispatch.
		$error_data = $result->get_error_data();
		$converted  = new WP_REST_Response(
			array(
				'code'    => $result->get_error_code(),
				'message' => $result->get_error_message(),
				'data'    => $error_data,
			),
			(int) $error_data['status']
		);

		$response = wpbot_as_response( $converted, $request );
		$body     = $response->get_data();

		wpbot_assert_same( 403, $response->get_status(), 'converted error status' );
		wpbot_assert_same( 'WP_CAPABILITY_DENIED', $body['code'], 'code preserved' );
		wpbot_assert_same( 'edit_posts', $body['details']['capability'], 'details preserved through core conversion' );
		wpbot_assert_same( $trace, $body['request_id'], 'request id preserved' );
		wpbot_assert_same( $trace, wpbot_header( $response, 'X-Request-Id' ), 'header matches envelope' );
		// A native core error has no documented WP_* code; it must be mapped by status.
		$core_request = wpbot_request( 'GET', '/wpbot/v1/unknown' );
		$core_payload = new WP_REST_Response(
			array(
				'code'    => 'rest_no_route',
				'message' => 'No route was found matching the URL and request method.',
				'data'    => array( 'status' => 404 ),
			),
			404
		);

		list( , $error ) = wpbot_assert_error( $core_payload, $core_request, 'WP_OBJECT_NOT_FOUND', 404 );
		wpbot_assert_same( 'WP_OBJECT_NOT_FOUND', $error['code'], 'core error mapped to documented code' );

		// WP_Error without any data: conversion keeps a non-array `data` value.
		$bare_request = wpbot_request( 'GET', '/wpbot/v1/unknown' );
		$bare_payload = new WP_REST_Response(
			array(
				'code'    => 'rest_forbidden',
				'message' => 'Sorry, you are not allowed to do that.',
				'data'    => '',
			),
			403
		);
		list( , $error ) = wpbot_assert_error( $bare_payload, $bare_request, 'WP_CAPABILITY_DENIED', 403 );
		wpbot_assert_same( false, $error['retryable'], 'mapped core error is not retryable' );
	}
);

wpbot_test(
	'T29 POST /posts supports the page post type (and rejects categories for it)',
	static function () {
		wpbot_editor_session();

		list( $request, $result ) = wpbot_call_create(
			array(
				'type'    => 'page',
				'title'   => '页面草稿',
				'content' => '<p>页面正文</p>',
			),
			array( 'Idempotency-Key' => 't29-page' )
		);
		list( , $data ) = wpbot_assert_success( $result, $request, 201 );
		wpbot_assert_same( 'page', $data['type'], 'page type' );
		wpbot_assert_same( 'draft', $data['status'], 'default draft status' );
		wpbot_assert_same( array(), $data['categories'], 'pages have no categories' );

		list( $request, $result ) = wpbot_call_create(
			array(
				'type'       => 'page',
				'title'      => '页面草稿',
				'content'    => '<p>页面正文</p>',
				'categories' => array( 3 ),
			),
			array( 'Idempotency-Key' => 't29-page-cat' )
		);
		list( , $error ) = wpbot_assert_error( $result, $request, 'WP_INVALID_PARAM', 400 );
		wpbot_assert_same( 'categories', $error['details']['field'], 'categories not supported for pages' );
	}
);

wpbot_test(
	'T30 title control characters are stripped before saving',
	static function () {
		wpbot_editor_session();

		list( $request, $result ) = wpbot_call_create(
			array(
				'title'   => "标\x01题\x02",
				'content' => '<p>正文</p>',
			),
			array( 'Idempotency-Key' => 't30-title' )
		);
		list( , $data ) = wpbot_assert_success( $result, $request, 201 );
		wpbot_assert_same( '标题', $data['title'], 'control characters stripped' );
	}
);

/* -------------------------------------------------------------------------
 * Runner
 * ---------------------------------------------------------------------- */

$wpbot_passed = 0;
$wpbot_failed = 0;
$wpbot_total  = count( $GLOBALS['wpbot_tests'] );

echo 'PHP ' . PHP_VERSION . ' — wpbot-assistant test suite (' . $wpbot_total . " cases)\n\n";

foreach ( $GLOBALS['wpbot_tests'] as $wpbot_case ) {
	try {
		call_user_func( $wpbot_case['callback'] );
		++$wpbot_passed;
		echo 'PASS  ' . $wpbot_case['name'] . "\n";
	} catch ( WPBotTestFailure $wpbot_failure ) {
		++$wpbot_failed;
		echo 'FAIL  ' . $wpbot_case['name'] . "\n";
		echo '      ' . $wpbot_failure->getMessage() . "\n";
	} catch ( Throwable $wpbot_exception ) {
		++$wpbot_failed;
		echo 'FAIL  ' . $wpbot_case['name'] . "\n";
		echo '      ' . get_class( $wpbot_exception ) . ': ' . $wpbot_exception->getMessage() . ' @ ' . $wpbot_exception->getFile() . ':' . $wpbot_exception->getLine() . "\n";
	}
}

echo "\n----------------------------------------\n";
echo 'Total: ' . $wpbot_total . '  Passed: ' . $wpbot_passed . '  Failed: ' . $wpbot_failed . "\n";

exit( $wpbot_failed > 0 ? 1 : 0 );
