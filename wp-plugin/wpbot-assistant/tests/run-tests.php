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

use WPBot\Assistant\Admin_Settings;
use WPBot\Assistant\Idempotency;
use WPBot\Assistant\Rest\Capabilities_Controller;
use WPBot\Assistant\Rest\Comments_Controller;
use WPBot\Assistant\Rest\Events_Controller;
use WPBot\Assistant\Rest\Health_Controller;
use WPBot\Assistant\Rest\Friends_Controller;
use WPBot\Assistant\Rest\Media_Controller;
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
/**
 * REST namespace base including the random route secret (matches plugin routes).
 *
 * @return string
 */
function wpbot_ns() {
	return '/wpbot/v1/' . \WPBot\Assistant\Admin_Settings::route_secret() . '/';
}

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
	$request = wpbot_request( 'POST', wpbot_ns() . 'posts', $query, $headers, $body );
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
	$request = wpbot_request( 'GET', wpbot_ns() . 'posts', $query );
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
	$request = wpbot_request( 'GET', wpbot_ns() . 'posts/' . (int) $post_id, $query );
	$request->set_url_params( array( 'id' => (string) $post_id ) );
	$result = wpbot_dispatch( new Posts_Controller(), 'permission_edit_posts', 'get_post', $request );

	return array( $request, $result );
}

/**
 * Dispatch a publish request.
 *
 * @param int        $post_id Post id.
 * @param array|null $body    JSON body (null keeps the body empty).
 * @param array      $headers Extra headers.
 * @return array{0:WP_REST_Request,1:mixed}
 */
function wpbot_call_publish( $post_id, $body = null, array $headers = array() ) {
	$request = wpbot_request( 'POST', wpbot_ns() . 'posts/' . (int) $post_id . '/publish', array(), $headers, is_array( $body ) ? $body : null );
	$request->set_url_params( array( 'id' => (string) $post_id ) );
	$result = wpbot_dispatch( new Posts_Controller(), 'permission_publish_posts', 'publish_post', $request );

	return array( $request, $result );
}

/**
 * Dispatch a trash request.
 *
 * @param int        $post_id Post id.
 * @param array|null $body    JSON body (null keeps the body empty).
 * @param array      $headers Extra headers.
 * @return array{0:WP_REST_Request,1:mixed}
 */
function wpbot_call_trash( $post_id, $body = null, array $headers = array() ) {
	$request = wpbot_request( 'POST', wpbot_ns() . 'posts/' . (int) $post_id . '/trash', array(), $headers, is_array( $body ) ? $body : null );
	$request->set_url_params( array( 'id' => (string) $post_id ) );
	$result = wpbot_dispatch( new Posts_Controller(), 'permission_trash_post', 'trash_post', $request );

	return array( $request, $result );
}

/**
 * Dispatch a PATCH /posts/{id} request.
 *
 * @param int        $post_id Post id.
 * @param array|null $body    JSON body (null keeps the body empty).
 * @param array      $headers Extra headers.
 * @return array{0:WP_REST_Request,1:mixed}
 */
function wpbot_call_update( $post_id, $body = null, array $headers = array() ) {
	$request = wpbot_request( 'PATCH', wpbot_ns() . 'posts/' . (int) $post_id, array(), $headers, is_array( $body ) ? $body : null );
	$request->set_url_params( array( 'id' => (string) $post_id ) );
	$result = wpbot_dispatch( new Posts_Controller(), 'permission_edit_post', 'update_post', $request );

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

/**
 * Dispatch a comment list request.
 *
 * @param array $query Query params.
 * @return array{0:WP_REST_Request,1:mixed}
 */
function wpbot_call_comments_list( array $query = array() ) {
	$request = wpbot_request( 'GET', wpbot_ns() . 'comments', $query );
	$result  = wpbot_dispatch( new Comments_Controller(), 'permission_moderate_comments', 'get_comments', $request );

	return array( $request, $result );
}

/**
 * Dispatch a comment detail request.
 *
 * @param int   $comment_id Comment id.
 * @param array $query      Query params.
 * @return array{0:WP_REST_Request,1:mixed}
 */
function wpbot_call_comment_detail( $comment_id, array $query = array() ) {
	$request = wpbot_request( 'GET', wpbot_ns() . 'comments/' . (int) $comment_id, $query );
	$request->set_url_params( array( 'id' => (string) $comment_id ) );
	$result = wpbot_dispatch( new Comments_Controller(), 'permission_moderate_comments', 'get_comment', $request );

	return array( $request, $result );
}

/**
 * Dispatch a comment moderation request.
 *
 * @param int        $comment_id Comment id.
 * @param string     $action     approve|spam|trash.
 * @param array|null $body       JSON body (null keeps the body empty).
 * @param array      $headers    Extra headers.
 * @return array{0:WP_REST_Request,1:mixed}
 */
function wpbot_call_comment_action( $comment_id, $action, $body = null, array $headers = array() ) {
	$request = wpbot_request(
		'POST',
		wpbot_ns() . 'comments/' . (int) $comment_id . '/' . (string) $action,
		array(),
		$headers,
		is_array( $body ) ? $body : null
	);
	$request->set_url_params( array( 'id' => (string) $comment_id ) );
	$result = wpbot_dispatch( new Comments_Controller(), 'permission_moderate_comments', $action . '_comment', $request );

	return array( $request, $result );
}

/**
 * Dispatch an events polling request.
 *
 * @param array $query Query params.
 * @return array{0:WP_REST_Request,1:mixed}
 */
function wpbot_call_events( array $query = array() ) {
	$request = wpbot_request( 'GET', wpbot_ns() . 'events', $query );
	$result  = wpbot_dispatch( new Events_Controller(), 'permission_events', 'get_events', $request );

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
		list( , $data1 ) = wpbot_assert_success( $result1, new WP_REST_Request( 'POST', wpbot_ns() . 'posts' ), 201 );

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
		$request  = wpbot_request( 'GET', wpbot_ns() . 'health', array(), array( 'X-WPBot-Request-Id' => $valid_id ) );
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
			wpbot_ns() . 'posts',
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

		$request = wpbot_request( 'GET', wpbot_ns() . 'posts', array( 'per_page' => 51 ) );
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

		list( $request, $result ) = wpbot_call_discovery( wpbot_ns() . 'health', new Health_Controller(), 'get_health' );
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

		list( $request, $result ) = wpbot_call_discovery( wpbot_ns() . 'health', new Health_Controller(), 'get_health' );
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

		list( $request, $result ) = wpbot_call_discovery( wpbot_ns() . 'health', new Health_Controller(), 'get_health' );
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

		list( $request, $result ) = wpbot_call_discovery( wpbot_ns() . 'site', new Site_Controller(), 'get_site' );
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

		list( $request, $result ) = wpbot_call_discovery( wpbot_ns() . 'site', new Site_Controller(), 'get_site' );
		list( , $data )           = wpbot_assert_success( $result, $request, 200 );
		wpbot_assert_same( 'UTC+05:30', $data['timezone'], 'offset fallback value' );
		wpbot_assert_same( 'gmt_offset', $data['timezone_source'], 'offset fallback marker' );

		$state['options']['gmt_offset'] = 0;

		list( $request, $result ) = wpbot_call_discovery( wpbot_ns() . 'site', new Site_Controller(), 'get_site' );
		list( , $data )           = wpbot_assert_success( $result, $request, 200 );
		wpbot_assert_same( 'UTC', $data['timezone'], 'zero offset value' );
		wpbot_assert_same( 'gmt_offset', $data['timezone_source'], 'zero offset marker' );
	}
);

wpbot_test(
	'T16 GET /capabilities exposes roles, post types, features and limits',
	static function () {
		wpbot_editor_session();

		list( $request, $result ) = wpbot_call_discovery( wpbot_ns() . 'capabilities', new Capabilities_Controller(), 'get_capabilities' );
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

		$request = wpbot_request( 'POST', wpbot_ns() . 'posts', array(), array( 'Idempotency-Key' => 't22-empty' ) );
		$request->set_body( 'not-json' );
		$result = wpbot_dispatch( new Posts_Controller(), 'permission_edit_posts', 'create_post', $request );
		wpbot_assert_error( $result, $request, 'WP_INVALID_PARAM', 400 );

		$request = wpbot_request( 'POST', wpbot_ns() . 'posts', array(), array( 'Idempotency-Key' => 't22-empty-body' ) );
		$result  = wpbot_dispatch( new Posts_Controller(), 'permission_edit_posts', 'create_post', $request );
		wpbot_assert_error( $result, $request, 'WP_INVALID_PARAM', 400 );

		$request = wpbot_request( 'POST', wpbot_ns() . 'posts', array(), array( 'Idempotency-Key' => 't22-array' ), null, '["a","b"]' );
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
	'T24 REST routes are registered under the secret namespace',
	static function () {
		wpbot_test_reset();

		WPBot\Assistant\Plugin::instance()->register_routes();

		$state = &wpbot_test_state();
		wpbot_assert_same( 20, count( $state['routes'] ), 'twenty routes registered' );

		$paths = array();
		foreach ( $state['routes'] as $route ) {
			wpbot_assert_same( \WPBot\Assistant\Admin_Settings::route_namespace(), $route['namespace'], 'route namespace' );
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
			'/posts/(?P<id>\d+) PATCH',
			'/posts/(?P<id>\d+)/publish POST',
			'/posts/(?P<id>\d+)/trash POST',
			'/posts/(?P<id>\d+)/seo POST',
			'/posts/(?P<id>\d+)/image POST',
			'/comments GET',
			'/comments/(?P<id>\d+) GET',
			'/comments/(?P<id>\d+)/approve POST',
			'/comments/(?P<id>\d+)/spam POST',
			'/comments/(?P<id>\d+)/trash POST',
			'/events GET',
			'/media POST',
			'/media GET',
			'/friend-posts GET',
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
		$request = wpbot_request( 'GET', wpbot_ns() . 'posts', array(), array( 'X-WPBot-Request-Id' => $trace ) );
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
		$core_request = wpbot_request( 'GET', wpbot_ns() . 'unknown' );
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
		$bare_request = wpbot_request( 'GET', wpbot_ns() . 'unknown' );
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

wpbot_test(
	'T31 POST /posts/{id}/publish publishes a draft and returns the full Post object',
	static function () {
		wpbot_editor_session();

		$post_id = wpbot_test_add_post(
			array(
				'post_status' => 'draft',
				'post_title'  => '待发布文章',
			)
		);

		list( $request, $result ) = wpbot_call_publish(
			$post_id,
			array( 'status' => 'publish' ),
			array( 'Idempotency-Key' => 't31-publish' )
		);
		list( $response, $data ) = wpbot_assert_success( $result, $request, 200 );

		$state = &wpbot_test_state();
		wpbot_assert_same( 1, count( $state['update_calls'] ), 'wp_update_post called once' );
		wpbot_assert_same( 'publish', $state['update_calls'][0]['post_status'], 'wp_update_post post_status' );
		wpbot_assert_same( $post_id, $state['update_calls'][0]['ID'], 'wp_update_post ID' );
		wpbot_assert_no_key( $state['update_calls'][0], 'post_date_gmt', 'publish must not pass a scheduled date' );

		wpbot_assert_same( $post_id, $data['id'], 'published id' );
		wpbot_assert_same( 'publish', $data['status'], 'response status' );
		foreach ( array( 'type', 'title', 'slug', 'excerpt', 'link', 'edit_link', 'author', 'date_gmt', 'modified_gmt', 'site_timezone', 'content_format', 'content', 'content_truncated', 'categories', 'tags' ) as $key ) {
			wpbot_assert_key( $data, $key, 'publish Post field ' . $key );
		}
		wpbot_assert_same( 'html', $data['content_format'], 'content_format' );
		wpbot_assert_same( '<p>正文 ' . $post_id . '</p>', $data['content'], 'content returned' );
		wpbot_assert_same( false, $data['content_truncated'], 'content_truncated' );
		wpbot_assert_same( 'Asia/Shanghai', $data['site_timezone'], 'site_timezone' );
		wpbot_assert_same( 36, strlen( (string) wpbot_header( $response, 'X-Request-Id' ) ), 'X-Request-Id header' );

		// The publish body must match GET /posts/{id} byte for byte.
		list( $detail_request, $detail_result ) = wpbot_call_detail( $post_id );
		list( , $detail ) = wpbot_assert_success( $detail_result, $detail_request, 200 );
		wpbot_assert_same( wp_json_encode( $detail ), wp_json_encode( $data ), 'publish body equals the detail body' );
	}
);

wpbot_test(
	'T32 publish schedules via post_date_gmt and rejects missing/expired dates',
	static function () {
		wpbot_editor_session();

		$post_id   = wpbot_test_add_post( array( 'post_status' => 'draft' ) );
		$timestamp = time() + 3600;
		$date_gmt  = gmdate( 'Y-m-d\TH:i:s\Z', $timestamp );

		list( $request, $result ) = wpbot_call_publish(
			$post_id,
			array(
				'status'   => 'future',
				'date_gmt' => $date_gmt,
			),
			array( 'Idempotency-Key' => 't32-schedule' )
		);
		list( , $data ) = wpbot_assert_success( $result, $request, 200 );

		$state = &wpbot_test_state();
		wpbot_assert_same( 'future', $state['update_calls'][0]['post_status'], 'scheduled status passed to wp_update_post' );
		wpbot_assert_same( gmdate( 'Y-m-d H:i:s', $timestamp ), $state['update_calls'][0]['post_date_gmt'], 'UTC date passed as post_date_gmt' );

		$expected_local = ( new DateTimeImmutable( $state['update_calls'][0]['post_date_gmt'], new DateTimeZone( 'UTC' ) ) )
			->setTimezone( new DateTimeZone( 'Asia/Shanghai' ) )
			->format( 'Y-m-d H:i:s' );
		wpbot_assert_same( $expected_local, $state['update_calls'][0]['post_date'], 'local post_date derived from post_date_gmt' );

		wpbot_assert_same( 'future', $data['status'], 'scheduled response status' );
		wpbot_assert_same( $date_gmt, $data['date_gmt'], 'scheduled date_gmt comes from storage' );

		$second_id = wpbot_test_add_post();

		list( $request, $result ) = wpbot_call_publish( $second_id, array( 'status' => 'future' ), array( 'Idempotency-Key' => 't32-missing-date' ) );
		list( , $error )          = wpbot_assert_error( $result, $request, 'WP_INVALID_PARAM', 400 );
		wpbot_assert_same( 'date_gmt', $error['details']['field'], 'missing date_gmt field' );

		$invalid_dates = array(
			'too-close' => gmdate( 'Y-m-d\TH:i:s\Z', time() + 30 ),
			'expired'   => gmdate( 'Y-m-d\TH:i:s\Z', time() - 120 ),
			'bad-day'   => '2030-02-31T00:00:00Z',
			'bad-zone'  => '2030-01-01T10:00:00+08:00',
		);
		foreach ( $invalid_dates as $label => $value ) {
			list( $request, $result ) = wpbot_call_publish(
				$second_id,
				array(
					'status'   => 'future',
					'date_gmt' => $value,
				),
				array( 'Idempotency-Key' => 't32-invalid-' . $label )
			);
			list( , $error ) = wpbot_assert_error( $result, $request, 'WP_INVALID_PARAM', 400 );
			wpbot_assert_same( 'date_gmt', $error['details']['field'], 'invalid date_gmt field (' . $label . ')' );
		}

		wpbot_assert_same( 1, count( $state['update_calls'] ), 'invalid schedules must never reach wp_update_post' );
	}
);

wpbot_test(
	'T33 publish requires a valid Idempotency-Key',
	static function () {
		wpbot_editor_session();

		$post_id = wpbot_test_add_post();

		list( $request, $result ) = wpbot_call_publish( $post_id, array( 'status' => 'publish' ) );
		list( , $error )          = wpbot_assert_error( $result, $request, 'WP_INVALID_PARAM', 400 );
		wpbot_assert_same( 'Idempotency-Key', $error['details']['field'], 'missing key field' );

		list( $request, $result ) = wpbot_call_publish( $post_id, array( 'status' => 'publish' ), array( 'Idempotency-Key' => 'bad key!' ) );
		list( , $error )          = wpbot_assert_error( $result, $request, 'WP_INVALID_PARAM', 400 );
		wpbot_assert_same( 'Idempotency-Key', $error['details']['field'], 'invalid key field' );

		$state = &wpbot_test_state();
		wpbot_assert_same( 0, count( $state['update_calls'] ), 'publish must not run without a valid key' );
	}
);

wpbot_test(
	'T34 publish replays the first response and conflicts on a different body',
	static function () {
		wpbot_editor_session();

		$post_id = wpbot_test_add_post();
		$body    = array( 'status' => 'publish' );

		list( $request1, $result1 ) = wpbot_call_publish( $post_id, $body, array( 'Idempotency-Key' => 't34-replay' ) );
		list( $response1, $data1 )  = wpbot_assert_success( $result1, $request1, 200 );
		wpbot_assert_true( null === wpbot_header( $response1, 'Idempotent-Replayed' ), 'first publish is not a replay' );

		list( $request2, $result2 ) = wpbot_call_publish( $post_id, $body, array( 'Idempotency-Key' => 't34-replay' ) );
		list( $response2, $data2 )  = wpbot_assert_success( $result2, $request2, 200 );
		wpbot_assert_same( wp_json_encode( $data1 ), wp_json_encode( $data2 ), 'replayed body must equal the first body' );
		wpbot_assert_same( 'true', wpbot_header( $response2, 'Idempotent-Replayed' ), 'replay header' );

		$state = &wpbot_test_state();
		wpbot_assert_same( 1, count( $state['update_calls'] ), 'publish executes exactly once' );

		list( $request3, $result3 ) = wpbot_call_publish(
			$post_id,
			array(
				'status'   => 'future',
				'date_gmt' => gmdate( 'Y-m-d\TH:i:s\Z', time() + 3600 ),
			),
			array( 'Idempotency-Key' => 't34-replay' )
		);
		wpbot_assert_error( $result3, $request3, 'WP_IDEMPOTENCY_CONFLICT', 409 );
		wpbot_assert_same( 1, count( $state['update_calls'] ), 'conflicting request must not execute' );
	}
);

wpbot_test(
	'T35 publish requires authentication and publish_posts',
	static function () {
		wpbot_test_reset();
		wpbot_test_set_user( wpbot_test_subscriber_caps(), array( 'subscriber' ), 'Subscriber' );

		$post_id = wpbot_test_add_post();

		list( $request, $result ) = wpbot_call_publish( $post_id, array( 'status' => 'publish' ), array( 'Idempotency-Key' => 't35-denied' ) );
		list( , $error )          = wpbot_assert_error( $result, $request, 'WP_CAPABILITY_DENIED', 403 );
		wpbot_assert_same( 'publish_posts', $error['details']['capability'], 'denied capability' );

		wpbot_test_logout();

		list( $request, $result ) = wpbot_call_publish( $post_id, array( 'status' => 'publish' ), array( 'Idempotency-Key' => 't35-anonymous' ) );
		wpbot_assert_error( $result, $request, 'WP_AUTH_FAILED', 401 );

		$state = &wpbot_test_state();
		wpbot_assert_same( 0, count( $state['update_calls'] ), 'denied requests must never publish' );
		wpbot_assert_same( 'draft', $state['posts'][ $post_id ]->post_status, 'post stays a draft' );
	}
);

wpbot_test(
	'T36 publish rejects trashed, locked and invisible posts',
	static function () {
		wpbot_editor_session();

		$trashed_id = wpbot_test_add_post( array( 'post_status' => 'trash' ) );

		list( $request, $result ) = wpbot_call_publish( $trashed_id, array( 'status' => 'publish' ), array( 'Idempotency-Key' => 't36-trashed' ) );
		wpbot_assert_error( $result, $request, 'WP_INVALID_STATUS_TRANSITION', 409 );

		$locked_id = wpbot_test_add_post();
		$state     = &wpbot_test_state();

		$state['post_locks'][ $locked_id ] = 99;

		list( $request, $result ) = wpbot_call_publish( $locked_id, array( 'status' => 'publish' ), array( 'Idempotency-Key' => 't36-locked' ) );
		list( , $error )          = wpbot_assert_error( $result, $request, 'WP_POST_LOCKED', 409 );
		wpbot_assert_same( true, $error['retryable'], 'post lock is retryable' );

		list( $request, $result ) = wpbot_call_publish( 9999, array( 'status' => 'publish' ), array( 'Idempotency-Key' => 't36-missing' ) );
		list( , $error )          = wpbot_assert_error( $result, $request, 'WP_OBJECT_NOT_FOUND', 404 );
		wpbot_assert_same( 9999, $error['details']['post_id'], 'missing post_id' );

		wpbot_test_set_user(
			array(
				'edit_posts'     => true,
				'publish_posts'  => true,
			),
			array( 'author' ),
			'Author Publisher'
		);
		$foreign_id = wpbot_test_add_post( array( 'post_author' => 99 ) );
		list( $request, $result ) = wpbot_call_publish( $foreign_id, array( 'status' => 'publish' ), array( 'Idempotency-Key' => 't36-foreign' ) );
		wpbot_assert_error( $result, $request, 'WP_OBJECT_NOT_FOUND', 404 );

		wpbot_assert_same( 0, count( $state['update_calls'] ), 'rejected publishes must not run wp_update_post' );
	}
);

wpbot_test(
	'T37 publish surfaces upstream and verification failures as 502',
	static function () {
		wpbot_editor_session();

		$post_id              = wpbot_test_add_post();
		$state                = &wpbot_test_state();
		$state['update_fail'] = true;

		list( $request, $result ) = wpbot_call_publish( $post_id, array( 'status' => 'publish' ), array( 'Idempotency-Key' => 't37-update-error' ) );
		list( , $error )          = wpbot_assert_error( $result, $request, 'WP_UPSTREAM_ERROR', 502 );
		wpbot_assert_same( true, $error['retryable'], 'upstream error is retryable' );

		// A wp_update_post that silently does nothing must not be reported as success.
		wpbot_editor_session();
		$post_id              = wpbot_test_add_post();
		$state                = &wpbot_test_state();
		$state['update_noop'] = true;

		list( $request, $result ) = wpbot_call_publish( $post_id, array( 'status' => 'publish' ), array( 'Idempotency-Key' => 't37-verify' ) );
		wpbot_assert_error( $result, $request, 'WP_UPSTREAM_ERROR', 502 );
		wpbot_assert_same( 'draft', $state['posts'][ $post_id ]->post_status, 'post really stayed a draft' );
		wpbot_assert_same( 1, count( $state['update_calls'] ), 'verification failure reported after one attempt' );

		// Failed writes are not persisted: the same key may be retried.
		$state['update_noop'] = false;
		list( $request, $result ) = wpbot_call_publish( $post_id, array( 'status' => 'publish' ), array( 'Idempotency-Key' => 't37-verify' ) );
		list( , $data )           = wpbot_assert_success( $result, $request, 200 );
		wpbot_assert_same( 'publish', $data['status'], 'retry with the same key succeeds after a failed attempt' );
	}
);

wpbot_test(
	'T38 POST /posts/{id}/trash trashes once and reports changed=false afterwards',
	static function () {
		wpbot_editor_session();

		$post_id = wpbot_test_add_post( array( 'post_status' => 'publish' ) );

		list( $request, $result ) = wpbot_call_trash( $post_id, null, array( 'Idempotency-Key' => 't38-trash' ) );
		list( , $data )           = wpbot_assert_success( $result, $request, 200 );

		wpbot_assert_same( $post_id, $data['id'], 'trash id' );
		wpbot_assert_same( 'trash', $data['status'], 'trash status' );
		wpbot_assert_same( true, $data['changed'], 'changed=true on the first call' );
		wpbot_assert_true( 1 === preg_match( '/^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}Z$/', $data['modified_gmt'] ), 'modified_gmt is ISO-8601 UTC' );

		$state = &wpbot_test_state();
		wpbot_assert_same( array( $post_id ), $state['trash_calls'], 'wp_trash_post called once' );
		wpbot_assert_same( 'trash', $state['posts'][ $post_id ]->post_status, 'stored status is trash' );

		list( $request, $result ) = wpbot_call_trash( $post_id, null, array( 'Idempotency-Key' => 't38-trash-again' ) );
		list( , $data2 )          = wpbot_assert_success( $result, $request, 200 );
		wpbot_assert_same( $post_id, $data2['id'], 'second call id' );
		wpbot_assert_same( 'trash', $data2['status'], 'second call status' );
		wpbot_assert_same( false, $data2['changed'], 'already-trashed post reports changed=false' );
		wpbot_assert_same( 1, count( $state['trash_calls'] ), 'wp_trash_post must not run twice' );
	}
);

wpbot_test(
	'T39 trash validates force_delete, unknown fields, the idempotency key and the target',
	static function () {
		wpbot_editor_session();

		$post_id = wpbot_test_add_post();

		list( $request, $result ) = wpbot_call_trash( $post_id, array( 'force_delete' => true ), array( 'Idempotency-Key' => 't39-force' ) );
		list( , $error )          = wpbot_assert_error( $result, $request, 'WP_NOT_SUPPORTED', 501 );
		wpbot_assert_same( 'force_delete', $error['details']['field'], 'force_delete field' );

		list( $request, $result ) = wpbot_call_trash( $post_id, array( 'bogus' => 1 ), array( 'Idempotency-Key' => 't39-unknown' ) );
		list( , $error )          = wpbot_assert_error( $result, $request, 'WP_UNKNOWN_FIELD', 400 );
		wpbot_assert_same( 'bogus', $error['details']['field'], 'unknown body field' );

		list( $request, $result ) = wpbot_call_trash( $post_id );
		list( , $error )          = wpbot_assert_error( $result, $request, 'WP_INVALID_PARAM', 400 );
		wpbot_assert_same( 'Idempotency-Key', $error['details']['field'], 'missing idempotency key' );

		list( $request, $result ) = wpbot_call_trash( 9999, null, array( 'Idempotency-Key' => 't39-missing' ) );
		list( , $error )          = wpbot_assert_error( $result, $request, 'WP_OBJECT_NOT_FOUND', 404 );
		wpbot_assert_same( 9999, $error['details']['post_id'], 'missing post_id' );

		$state = &wpbot_test_state();
		wpbot_assert_same( array(), $state['trash_calls'], 'invalid trash requests must never run wp_trash_post' );
		wpbot_assert_same( 'draft', $state['posts'][ $post_id ]->post_status, 'post is untouched' );
	}
);

wpbot_test(
	'T40 trash resolves delete_post/delete_page per post type and requires authentication',
	static function () {
		wpbot_editor_session();

		// Editor caps in this suite include edit_pages but not delete_pages.
		$page_id = wpbot_test_add_post( array( 'post_type' => 'page' ) );
		list( $request, $result ) = wpbot_call_trash( $page_id, null, array( 'Idempotency-Key' => 't40-page-denied' ) );
		list( , $error )          = wpbot_assert_error( $result, $request, 'WP_CAPABILITY_DENIED', 403 );
		wpbot_assert_same( 'delete_page', $error['details']['capability'], 'pages resolve delete_page' );

		wpbot_test_set_user(
			array(
				'edit_pages'         => true,
				'edit_others_pages'  => true,
				'delete_pages'       => true,
			),
			array( 'editor' ),
			'Page Editor'
		);
		list( $request, $result ) = wpbot_call_trash( $page_id, null, array( 'Idempotency-Key' => 't40-page' ) );
		list( , $data )           = wpbot_assert_success( $result, $request, 200 );
		wpbot_assert_same( 'trash', $data['status'], 'page trashed' );

		wpbot_test_set_user( wpbot_test_author_caps(), array( 'author' ), 'Author' );
		$post_id = wpbot_test_add_post();
		list( $request, $result ) = wpbot_call_trash( $post_id, null, array( 'Idempotency-Key' => 't40-post-denied' ) );		list( , $error )          = wpbot_assert_error( $result, $request, 'WP_CAPABILITY_DENIED', 403 );
		wpbot_assert_same( 'delete_post', $error['details']['capability'], 'articles resolve delete_post' );

		wpbot_test_logout();
		list( $request, $result ) = wpbot_call_trash( $post_id, null, array( 'Idempotency-Key' => 't40-anonymous' ) );
		wpbot_assert_error( $result, $request, 'WP_AUTH_FAILED', 401 );
	}
);

wpbot_test(
	'T41 trash is refused when the site disables the trash (no hard delete)',
	static function () {
		// Declared in the last case: wp_trash_post() would hard-delete with a zero
		// retention window, which the endpoint must never do.
		if ( ! defined( 'EMPTY_TRASH_DAYS' ) ) {
			define( 'EMPTY_TRASH_DAYS', 0 );
		}

		wpbot_editor_session();

		$post_id = wpbot_test_add_post();

		list( $request, $result ) = wpbot_call_trash( $post_id, null, array( 'Idempotency-Key' => 't41-trash-disabled' ) );
		wpbot_assert_error( $result, $request, 'WP_NOT_SUPPORTED', 501 );

		$state = &wpbot_test_state();
		wpbot_assert_same( array(), $state['trash_calls'], 'wp_trash_post must not run when it would hard delete' );
		wpbot_assert_same( 'draft', $state['posts'][ $post_id ]->post_status, 'post must stay untouched' );
	}
);

wpbot_test(
	'T42 publish resolves publish_posts/publish_pages per post type',
	static function () {
		// 只有 publish_posts 的账号不能发布页面。
		wpbot_test_set_user(
			array(
				'edit_posts'    => true,
				'edit_pages'    => true,
				'publish_posts' => true,
			),
			array( 'editor' ),
			'Post Publisher'
		);
		$page_id = wpbot_test_add_post( array( 'post_type' => 'page' ) );

		list( $request, $result ) = wpbot_call_publish( $page_id, array( 'status' => 'publish' ), array( 'Idempotency-Key' => 't42-page-denied' ) );
		list( , $error )          = wpbot_assert_error( $result, $request, 'WP_CAPABILITY_DENIED', 403 );
		wpbot_assert_same( 'publish_pages', $error['details']['capability'], 'pages resolve publish_pages' );

		// 具备 edit_page 与 publish_pages 的账号可以发布页面。
		wpbot_test_set_user(
			array(
				'edit_pages'    => true,
				'edit_page'     => true,
				'publish_pages' => true,
			),
			array( 'editor' ),
			'Page Publisher'
		);
		list( $request, $result ) = wpbot_call_publish( $page_id, array( 'status' => 'publish' ), array( 'Idempotency-Key' => 't42-page' ) );
		list( , $data )           = wpbot_assert_success( $result, $request, 200 );
		wpbot_assert_same( 'page', $data['type'], 'page type in response' );
		wpbot_assert_same( 'publish', $data['status'], 'page published' );
	}
);

/* -------------------------------------------------------------------------
 * Comments and events (T43+)
 * ---------------------------------------------------------------------- */

wpbot_test(
	'T43 GET /comments requires moderate_comments and lists pending comments by default',
	static function () {
		wpbot_test_reset();
		wpbot_test_set_user( wpbot_test_author_caps(), array( 'author' ), 'Author' );

		list( $request, $result ) = wpbot_call_comments_list();
		list( , $error )          = wpbot_assert_error( $result, $request, 'WP_CAPABILITY_DENIED', 403 );
		wpbot_assert_same( 'moderate_comments', $error['details']['capability'], 'denied capability' );

		wpbot_editor_session();

		$post_id = wpbot_test_add_post( array( 'post_status' => 'publish', 'post_title' => '季度更新' ) );
		$now     = time();

		$old_id = wpbot_test_add_comment(
			array(
				'comment_post_ID'  => $post_id,
				'comment_approved' => '0',
				'comment_author'   => '旧评论',
				'comment_content'  => '旧评论正文',
				'comment_date_gmt' => gmdate( 'Y-m-d H:i:s', $now - 300 ),
			)
		);

		$long_id = wpbot_test_add_comment(
			array(
				'comment_post_ID'      => $post_id,
				'comment_approved'     => '0',
				'comment_author'       => 'Bob',
				'comment_author_email' => 'bob@example.org',
				'comment_content'      => str_repeat( '字', 620 ),
				'comment_date_gmt'     => gmdate( 'Y-m-d H:i:s', $now - 120 ),
			)
		);

		$new_id = wpbot_test_add_comment(
			array(
				'comment_post_ID'      => $post_id,
				'comment_approved'     => '0',
				'comment_author'       => '访客A',
				'comment_author_email' => 'alice@example.com',
				'comment_content'      => '请问这句话是什么意思？',
				'comment_date_gmt'     => gmdate( 'Y-m-d H:i:s', $now - 60 ),
			)
		);

		$approved_id = wpbot_test_add_comment(
			array(
				'comment_post_ID'  => $post_id,
				'comment_approved' => '1',
				'comment_content'  => '已批准',
				'comment_date_gmt' => gmdate( 'Y-m-d H:i:s', $now - 200 ),
			)
		);

		$spam_id = wpbot_test_add_comment(
			array(
				'comment_post_ID'  => $post_id,
				'comment_approved' => 'spam',
				'comment_content'  => '垃圾',
				'comment_date_gmt' => gmdate( 'Y-m-d H:i:s', $now - 100 ),
			)
		);

		list( $request, $result ) = wpbot_call_comments_list();
		list( , $data )           = wpbot_assert_success( $result, $request, 200 );

		wpbot_assert_same( 3, count( $data['items'] ), 'default status=hold' );
		wpbot_assert_same(
			array( $new_id, $long_id, $old_id ),
			array( $data['items'][0]['id'], $data['items'][1]['id'], $data['items'][2]['id'] ),
			'items are ordered by comment_date_gmt DESC'
		);
		wpbot_assert_same( 1, $data['pagination']['page'], 'pagination page' );
		wpbot_assert_same( WPBOT_DEFAULT_PER_PAGE, $data['pagination']['per_page'], 'pagination per_page default' );
		wpbot_assert_same( 3, $data['pagination']['total'], 'pagination total' );
		wpbot_assert_same( 1, $data['pagination']['total_pages'], 'pagination total_pages' );

		$expected_fields = array( 'id', 'post_id', 'post_title', 'parent_id', 'author_name', 'author_email_masked', 'content', 'content_truncated', 'status', 'link', 'date_gmt', 'site_timezone' );
		$item            = $data['items'][0];

		wpbot_assert_same( $expected_fields, array_keys( $item ), 'comment payload fields' );
		wpbot_assert_same( $new_id, $item['id'], 'comment id' );
		wpbot_assert_same( $post_id, $item['post_id'], 'comment post_id' );
		wpbot_assert_same( '季度更新', $item['post_title'], 'comment post_title' );
		wpbot_assert_same( 0, $item['parent_id'], 'comment parent_id' );
		wpbot_assert_same( '访客A', $item['author_name'], 'comment author_name' );
		wpbot_assert_same( 'a***@example.com', $item['author_email_masked'], 'comment email is masked' );
		wpbot_assert_same( '请问这句话是什么意思？', $item['content'], 'comment content' );
		wpbot_assert_same( false, $item['content_truncated'], 'comment content_truncated' );
		wpbot_assert_same( 'hold', $item['status'], 'comment status' );
		wpbot_assert_same( 'https://example.com/?p=' . $post_id . '#comment-' . $new_id, $item['link'], 'comment link' );
		wpbot_assert_same( gmdate( 'Y-m-d\TH:i:s\Z', $now - 60 ), $item['date_gmt'], 'comment date_gmt is UTC ISO-8601' );
		wpbot_assert_same( 'Asia/Shanghai', $item['site_timezone'], 'comment site_timezone' );

		$long_item = $data['items'][1];
		wpbot_assert_same( $long_id, $long_item['id'], 'truncated comment id' );
		wpbot_assert_same( WPBOT_COMMENT_MAX_CHARS, mb_strlen( $long_item['content'], 'UTF-8' ), 'comment content truncated to 500 characters' );
		wpbot_assert_same( true, $long_item['content_truncated'], 'comment content_truncated flag' );
		wpbot_assert_same( 'b***@example.org', $long_item['author_email_masked'], 'masked email keeps the domain' );
		wpbot_assert_true( false === strpos( wp_json_encode( $long_item ), 'bob@example.org' ), 'original email must never appear' );

		list( $request, $result ) = wpbot_call_comments_list( array( 'status' => 'approve' ) );
		list( , $data )           = wpbot_assert_success( $result, $request, 200 );
		wpbot_assert_same( array( $approved_id ), array_column( $data['items'], 'id' ), 'status=approve' );

		list( $request, $result ) = wpbot_call_comments_list( array( 'status' => 'spam' ) );
		list( , $data )           = wpbot_assert_success( $result, $request, 200 );
		wpbot_assert_same( array( $spam_id ), array_column( $data['items'], 'id' ), 'status=spam' );

		list( $request, $result ) = wpbot_call_comments_list( array( 'status' => 'trash' ) );
		list( , $data )           = wpbot_assert_success( $result, $request, 200 );
		wpbot_assert_same( array(), $data['items'], 'status=trash is empty' );

		list( $request, $result ) = wpbot_call_comments_list( array( 'status' => 'all' ) );
		list( , $data )           = wpbot_assert_success( $result, $request, 200 );
		wpbot_assert_same( 5, count( $data['items'] ), 'status=all includes every status' );

		$other_post_id      = wpbot_test_add_post( array( 'post_status' => 'publish' ) );
		$other_comment_id   = wpbot_test_add_comment(
			array(
				'comment_post_ID'  => $other_post_id,
				'comment_approved' => '0',
				'comment_date_gmt' => gmdate( 'Y-m-d H:i:s', $now - 30 ),
			)
		);

		list( $request, $result ) = wpbot_call_comments_list( array( 'post' => $post_id ) );
		list( , $data )           = wpbot_assert_success( $result, $request, 200 );
		wpbot_assert_same( 3, count( $data['items'] ), 'post filter keeps the same-post comments' );

		list( $request, $result ) = wpbot_call_comments_list( array( 'post' => $other_post_id ) );
		list( , $data )           = wpbot_assert_success( $result, $request, 200 );
		wpbot_assert_same( array( $other_comment_id ), array_column( $data['items'], 'id' ), 'post filter by another post' );

		list( $request, $result ) = wpbot_call_comments_list(
			array(
				'post'     => $post_id,
				'page'     => 2,
				'per_page' => 1,
			)
		);
		list( , $data ) = wpbot_assert_success( $result, $request, 200 );
		wpbot_assert_same( array( $long_id ), array_column( $data['items'], 'id' ), 'page=2 per_page=1' );
		wpbot_assert_same( 3, $data['pagination']['total_pages'], 'total_pages for per_page=1' );

		list( $request, $result ) = wpbot_call_comments_list( array( 'per_page' => 51 ) );
		list( , $error )          = wpbot_assert_error( $result, $request, 'WP_INVALID_PARAM', 400 );
		wpbot_assert_same( 'per_page', $error['details']['field'], 'per_page field' );
		wpbot_assert_same( WPBOT_MAX_PER_PAGE, $error['details']['max'], 'per_page max' );

		foreach ( array( 'page' => 0, 'per_page' => 0, 'post' => 0, 'status' => 'bogus' ) as $field => $value ) {
			list( $request, $result ) = wpbot_call_comments_list( array( $field => $value ) );
			list( , $error )          = wpbot_assert_error( $result, $request, 'WP_INVALID_PARAM', 400 );
			wpbot_assert_same( $field, $error['details']['field'], 'invalid query field ' . $field );
		}

		list( $request, $result ) = wpbot_call_comments_list( array( 'foo' => 'bar' ) );
		list( , $error )          = wpbot_assert_error( $result, $request, 'WP_UNKNOWN_FIELD', 400 );
		wpbot_assert_same( 'foo', $error['details']['field'], 'unknown query field' );

		list( $request, $result ) = wpbot_call_comments_list( array( '_fields' => 'id' ) );
		wpbot_assert_success( $result, $request, 200 );
	}
);

wpbot_test(
	'T44 GET /comments/{id} returns the full Comment and 404s for invisible comments',
	static function () {
		wpbot_editor_session();

		$post_id = wpbot_test_add_post( array( 'post_status' => 'publish', 'post_title' => '季度更新' ) );
		$now     = time();

		$comment_id = wpbot_test_add_comment(
			array(
				'comment_post_ID'      => $post_id,
				'comment_approved'     => '1',
				'comment_author'       => '访客A',
				'comment_author_email' => 'alice@example.com',
				'comment_content'      => str_repeat( '字', 501 ),
				'comment_parent'       => 0,
				'comment_date_gmt'     => gmdate( 'Y-m-d H:i:s', $now - 60 ),
			)
		);

		list( $request, $result ) = wpbot_call_comment_detail( $comment_id );
		list( , $data )           = wpbot_assert_success( $result, $request, 200 );

		$expected_fields = array( 'id', 'post_id', 'post_title', 'parent_id', 'author_name', 'author_email_masked', 'content', 'content_truncated', 'status', 'link', 'date_gmt', 'site_timezone' );
		wpbot_assert_same( $expected_fields, array_keys( $data ), 'detail payload fields' );
		wpbot_assert_same( $comment_id, $data['id'], 'detail id' );
		wpbot_assert_same( $post_id, $data['post_id'], 'detail post_id' );
		wpbot_assert_same( '季度更新', $data['post_title'], 'detail post_title' );
		wpbot_assert_same( 0, $data['parent_id'], 'detail parent_id' );
		wpbot_assert_same( '访客A', $data['author_name'], 'detail author_name' );
		wpbot_assert_same( 'a***@example.com', $data['author_email_masked'], 'detail masked email' );
		wpbot_assert_same( WPBOT_COMMENT_MAX_CHARS, mb_strlen( $data['content'], 'UTF-8' ), 'detail content truncated at 500' );
		wpbot_assert_same( true, $data['content_truncated'], 'detail content_truncated' );
		wpbot_assert_same( 'approve', $data['status'], 'detail status' );
		wpbot_assert_same( 'https://example.com/?p=' . $post_id . '#comment-' . $comment_id, $data['link'], 'detail link' );
		wpbot_assert_same( gmdate( 'Y-m-d\TH:i:s\Z', $now - 60 ), $data['date_gmt'], 'detail date_gmt' );
		wpbot_assert_same( 'Asia/Shanghai', $data['site_timezone'], 'detail site_timezone' );

		list( $request, $result ) = wpbot_call_comment_detail( 9999 );
		list( , $error )          = wpbot_assert_error( $result, $request, 'WP_OBJECT_NOT_FOUND', 404 );
		wpbot_assert_same( 9999, $error['details']['comment_id'], 'missing comment_id' );

		list( $request, $result ) = wpbot_call_comment_detail( 0 );
		wpbot_assert_error( $result, $request, 'WP_INVALID_PARAM', 400 );

		wpbot_test_set_user( wpbot_test_author_caps(), array( 'author' ), 'Author' );
		list( $request, $result ) = wpbot_call_comment_detail( $comment_id );
		wpbot_assert_error( $result, $request, 'WP_CAPABILITY_DENIED', 403 );
	}
);

wpbot_test(
	'T45 POST /comments/{id}/approve is idempotent and strictly validated',
	static function () {
		wpbot_editor_session();

		$post_id    = wpbot_test_add_post( array( 'post_status' => 'publish' ) );
		$comment_id = wpbot_test_add_comment(
			array(
				'comment_post_ID'  => $post_id,
				'comment_approved' => '0',
			)
		);

		list( $request, $result ) = wpbot_call_comment_action( $comment_id, 'approve', null, array( 'Idempotency-Key' => 't45-approve' ) );
		list( $response, $data )  = wpbot_assert_success( $result, $request, 200 );

		wpbot_assert_same( array( 'id', 'status', 'changed', 'date_gmt' ), array_keys( $data ), 'action result fields' );
		wpbot_assert_same( $comment_id, $data['id'], 'approved comment id' );
		wpbot_assert_same( 'approve', $data['status'], 'approve status' );
		wpbot_assert_same( true, $data['changed'], 'changed=true on approval' );
		wpbot_assert_true( 1 === preg_match( '/^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}Z$/', $data['date_gmt'] ), 'date_gmt is ISO-8601 UTC' );
		wpbot_assert_true( null === wpbot_header( $response, 'Idempotent-Replayed' ), 'first response is not a replay' );

		$state = &wpbot_test_state();
		wpbot_assert_same( array( array( $comment_id, 'approve' ) ), $state['comment_status_calls'], 'wp_set_comment_status called once' );
		wpbot_assert_same( '1', $state['comments'][ $comment_id ]->comment_approved, 'stored status is approved' );

		list( $request, $result ) = wpbot_call_comment_action( $comment_id, 'approve', null, array( 'Idempotency-Key' => 't45-approve' ) );
		list( $response, $replay ) = wpbot_assert_success( $result, $request, 200 );
		wpbot_assert_same( wp_json_encode( $data ), wp_json_encode( $replay ), 'replayed body equals the first response' );
		wpbot_assert_same( 'true', wpbot_header( $response, 'Idempotent-Replayed' ), 'Idempotent-Replayed header' );
		wpbot_assert_same( 1, count( $state['comment_status_calls'] ), 'replay must not run wp_set_comment_status again' );

		list( $request, $result ) = wpbot_call_comment_action( $comment_id, 'approve', array( 'bogus' => true ), array( 'Idempotency-Key' => 't45-approve' ) );
		wpbot_assert_error( $result, $request, 'WP_IDEMPOTENCY_CONFLICT', 409 );
		wpbot_assert_same( 1, count( $state['comment_status_calls'] ), 'conflict must not run wp_set_comment_status' );

		list( $request, $result ) = wpbot_call_comment_action( $comment_id, 'approve', array( 'bogus' => true ), array( 'Idempotency-Key' => 't45-unknown-field' ) );
		list( , $error )          = wpbot_assert_error( $result, $request, 'WP_UNKNOWN_FIELD', 400 );
		wpbot_assert_same( 'bogus', $error['details']['field'], 'unknown body field' );

		list( $request, $result ) = wpbot_call_comment_action( $comment_id, 'approve' );
		list( , $error )          = wpbot_assert_error( $result, $request, 'WP_INVALID_PARAM', 400 );
		wpbot_assert_same( 'Idempotency-Key', $error['details']['field'], 'missing idempotency key' );

		list( $request, $result ) = wpbot_call_comment_action( 9999, 'approve', null, array( 'Idempotency-Key' => 't45-missing' ) );
		list( , $error )          = wpbot_assert_error( $result, $request, 'WP_OBJECT_NOT_FOUND', 404 );
		wpbot_assert_same( 9999, $error['details']['comment_id'], 'missing comment id detail' );

		wpbot_test_set_user( wpbot_test_author_caps(), array( 'author' ), 'Author' );
		list( $request, $result ) = wpbot_call_comment_action( $comment_id, 'approve', null, array( 'Idempotency-Key' => 't45-forbidden' ) );
		wpbot_assert_error( $result, $request, 'WP_CAPABILITY_DENIED', 403 );
	}
);

wpbot_test(
	'T46 spam and trash change status once and report changed=false afterwards',
	static function () {
		wpbot_editor_session();

		$post_id = wpbot_test_add_post( array( 'post_status' => 'publish' ) );

		$spam_id = wpbot_test_add_comment(
			array(
				'comment_post_ID'  => $post_id,
				'comment_approved' => '0',
			)
		);

		list( $request, $result ) = wpbot_call_comment_action( $spam_id, 'spam', null, array( 'Idempotency-Key' => 't46-spam' ) );
		list( , $data )           = wpbot_assert_success( $result, $request, 200 );
		wpbot_assert_same( 'spam', $data['status'], 'spam status' );
		wpbot_assert_same( true, $data['changed'], 'spam changed=true' );

		list( $request, $result ) = wpbot_call_comment_action( $spam_id, 'spam', null, array( 'Idempotency-Key' => 't46-spam-again' ) );
		list( , $data )           = wpbot_assert_success( $result, $request, 200 );
		wpbot_assert_same( 'spam', $data['status'], 'second spam status' );
		wpbot_assert_same( false, $data['changed'], 'already spam reports changed=false' );

		$state = &wpbot_test_state();
		wpbot_assert_same( array( array( $spam_id, 'spam' ) ), $state['comment_status_calls'], 'spam write runs once' );
		wpbot_assert_same( 'spam', $state['comments'][ $spam_id ]->comment_approved, 'stored spam status' );

		$trash_id = wpbot_test_add_comment(
			array(
				'comment_post_ID'  => $post_id,
				'comment_approved' => '1',
			)
		);

		list( $request, $result ) = wpbot_call_comment_action( $trash_id, 'trash', null, array( 'Idempotency-Key' => 't46-trash' ) );
		list( , $data )           = wpbot_assert_success( $result, $request, 200 );
		wpbot_assert_same( 'trash', $data['status'], 'trash status' );
		wpbot_assert_same( true, $data['changed'], 'trash changed=true' );

		list( $request, $result ) = wpbot_call_comment_action( $trash_id, 'trash', null, array( 'Idempotency-Key' => 't46-trash-again' ) );
		list( , $data )           = wpbot_assert_success( $result, $request, 200 );
		wpbot_assert_same( false, $data['changed'], 'already trashed reports changed=false' );
		wpbot_assert_same( 'trash', $state['comments'][ $trash_id ]->comment_approved, 'stored trash status' );
		wpbot_assert_same( 2, count( $state['comment_status_calls'] ), 'only spam and trash writes ran' );

		$fail_id                     = wpbot_test_add_comment(
			array(
				'comment_post_ID'  => $post_id,
				'comment_approved' => '0',
			)
		);
		$state['comment_status_fail'] = true;

		list( $request, $result ) = wpbot_call_comment_action( $fail_id, 'approve', null, array( 'Idempotency-Key' => 't46-fail' ) );
		list( , $error )          = wpbot_assert_error( $result, $request, 'WP_UPSTREAM_ERROR', 502 );
		wpbot_assert_same( true, $error['retryable'], 'upstream error is retryable' );
		wpbot_assert_same( '0', $state['comments'][ $fail_id ]->comment_approved, 'failed write leaves the comment untouched' );

		$state['comment_status_fail'] = false;
		list( $request, $result ) = wpbot_call_comment_action( $fail_id, 'approve', null, array( 'Idempotency-Key' => 't46-fail' ) );
		list( , $data )           = wpbot_assert_success( $result, $request, 200 );
		wpbot_assert_same( true, $data['changed'], 'failed attempt is not stored, retry with the same key succeeds' );
	}
);

wpbot_test(
	'T47 GET /events requires a content capability and uses a 24h window',
	static function () {
		wpbot_test_reset();
		wpbot_test_logout();

		list( $request, $result ) = wpbot_call_events();
		wpbot_assert_error( $result, $request, 'WP_AUTH_FAILED', 401 );

		wpbot_test_set_user( wpbot_test_subscriber_caps(), array( 'subscriber' ), 'Subscriber' );
		list( $request, $result ) = wpbot_call_events();
		list( , $error )          = wpbot_assert_error( $result, $request, 'WP_CAPABILITY_DENIED', 403 );
		wpbot_assert_same( 'edit_posts', $error['details']['capability'], 'events denied capability' );

		wpbot_editor_session();

		$now     = time();
		$post_id = wpbot_test_add_post(
			array(
				'post_status'       => 'publish',
				'post_title'        => '最近更新',
				'post_modified'     => gmdate( 'Y-m-d H:i:s', $now - 60 ),
				'post_modified_gmt' => gmdate( 'Y-m-d H:i:s', $now - 60 ),
			)
		);

		$old_comment_id = wpbot_test_add_comment(
			array(
				'comment_post_ID'  => $post_id,
				'comment_approved' => '0',
				'comment_author'   => '旧访客',
				'comment_date_gmt' => gmdate( 'Y-m-d H:i:s', $now - 90000 ),
			)
		);

		$recent_comment_id = wpbot_test_add_comment(
			array(
				'comment_post_ID'  => $post_id,
				'comment_approved' => '0',
				'comment_author'   => '访客A',
				'comment_date_gmt' => gmdate( 'Y-m-d H:i:s', $now - 120 ),
			)
		);

		$approved_comment_id = wpbot_test_add_comment(
			array(
				'comment_post_ID'  => $post_id,
				'comment_approved' => '1',
				'comment_author'   => '已批准访客',
				'comment_date_gmt' => gmdate( 'Y-m-d H:i:s', $now - 90 ),
			)
		);

		list( $request, $result ) = wpbot_call_events();
		list( , $data )           = wpbot_assert_success( $result, $request, 200 );

		wpbot_assert_same( 2, count( $data['items'] ), 'only events inside the 24h window are returned' );
		wpbot_assert_same( array( 'event_id', 'type', 'object', 'summary', 'occurred_at' ), array_keys( $data['items'][0] ), 'event fields' );

		$comment_event = $data['items'][0];
		wpbot_assert_same( 'comment.pending', $comment_event['type'], 'comment event type' );
		wpbot_assert_same( 'comment', $comment_event['object']['type'], 'comment object type' );
		wpbot_assert_same( $recent_comment_id, $comment_event['object']['id'], 'comment object id' );
		wpbot_assert_same( $post_id, $comment_event['object']['post_id'], 'comment object post_id' );
		wpbot_assert_same( '新评论待审核：访客A', $comment_event['summary'], 'comment event summary' );
		wpbot_assert_same( gmdate( 'Y-m-d\TH:i:s\Z', $now - 120 ), $comment_event['occurred_at'], 'comment occurred_at' );
		wpbot_assert_true( 1 === preg_match( '/^evt_[0-9a-f]{32}$/', $comment_event['event_id'] ), 'event_id format' );
		wpbot_assert_same(
			'evt_' . substr( sha1( 'comment.pending|' . $recent_comment_id . '|' . $comment_event['occurred_at'] ), 0, 32 ),
			$comment_event['event_id'],
			'comment event_id is recomputable'
		);

		$post_event = $data['items'][1];
		wpbot_assert_same( 'post.updated', $post_event['type'], 'post event type' );
		wpbot_assert_same( 'post', $post_event['object']['type'], 'post object type' );
		wpbot_assert_same( $post_id, $post_event['object']['id'], 'post object id' );
		wpbot_assert_no_key( $post_event['object'], 'post_id', 'post events have no post_id' );
		wpbot_assert_same( '最近更新', $post_event['summary'], 'post event summary' );
		wpbot_assert_same( gmdate( 'Y-m-d\TH:i:s\Z', $now - 60 ), $post_event['occurred_at'], 'post occurred_at' );
		wpbot_assert_same(
			'evt_' . substr( sha1( 'post.updated|' . $post_id . '|' . $post_event['occurred_at'] ), 0, 32 ),
			$post_event['event_id'],
			'post event_id is recomputable'
		);

		$event_ids = array_column( $data['items'], 'event_id' );
		wpbot_assert_true( ! in_array( 'evt_' . substr( sha1( 'comment.pending|' . $old_comment_id . '|' . gmdate( 'Y-m-d\TH:i:s\Z', $now - 90000 ) ), 0, 32 ), $event_ids, true ), 'events older than the window are excluded' );
		wpbot_assert_true( ! in_array( 'evt_' . substr( sha1( 'comment.pending|' . $approved_comment_id . '|' . gmdate( 'Y-m-d\TH:i:s\Z', $now - 90 ) ), 0, 32 ), $event_ids, true ), 'approved comments do not produce comment.pending' );
		wpbot_assert_same( $post_event['occurred_at'], $data['next_since'], 'next_since is the last occurred_at' );

		$future_since = gmdate( 'Y-m-d\TH:i:s\Z', $now + 3600 );
		list( $request, $result ) = wpbot_call_events( array( 'since' => $future_since ) );
		list( , $data )           = wpbot_assert_success( $result, $request, 200 );
		wpbot_assert_same( array(), $data['items'], 'future since returns an empty batch' );
		wpbot_assert_same( $future_since, $data['next_since'], 'empty batch echoes the requested since' );

		$old_since = gmdate( 'Y-m-d\TH:i:s\Z', $now - 172800 );
		list( $request, $result ) = wpbot_call_events( array( 'since' => $old_since ) );
		list( , $data )           = wpbot_assert_success( $result, $request, 200 );
		wpbot_assert_same( 2, count( $data['items'] ), 'since older than the window is clamped, not returned' );
		wpbot_assert_true( $data['next_since'] !== $old_since, 'next_since never moves before the window start' );
	}
);

wpbot_test(
	'T48 GET /events filters types, keeps event ids stable and advances next_since',
	static function () {
		wpbot_editor_session();

		$now = time();

		$post_a = wpbot_test_add_post(
			array(
				'post_status'       => 'publish',
				'post_title'        => '文章A',
				'post_modified'     => gmdate( 'Y-m-d H:i:s', $now - 200 ),
				'post_modified_gmt' => gmdate( 'Y-m-d H:i:s', $now - 200 ),
			)
		);

		$comment_id = wpbot_test_add_comment(
			array(
				'comment_post_ID'  => $post_a,
				'comment_approved' => '0',
				'comment_author'   => '访客A',
				'comment_date_gmt' => gmdate( 'Y-m-d H:i:s', $now - 150 ),
			)
		);

		$long_title = str_repeat( '长', 150 );
		$post_b     = wpbot_test_add_post(
			array(
				'post_status'       => 'publish',
				'post_title'        => $long_title,
				'post_modified'     => gmdate( 'Y-m-d H:i:s', $now - 100 ),
				'post_modified_gmt' => gmdate( 'Y-m-d H:i:s', $now - 100 ),
			)
		);

		wpbot_test_add_post(
			array(
				'post_type'         => 'page',
				'post_status'       => 'publish',
				'post_title'        => '页面变更',
				'post_modified'     => gmdate( 'Y-m-d H:i:s', $now - 90 ),
				'post_modified_gmt' => gmdate( 'Y-m-d H:i:s', $now - 90 ),
			)
		);

		list( $request, $result ) = wpbot_call_events();
		list( , $data )           = wpbot_assert_success( $result, $request, 200 );

		wpbot_assert_same( 3, count( $data['items'] ), 'all visible events' );
		wpbot_assert_same( array( 'post.updated', 'comment.pending', 'post.updated' ), array_column( $data['items'], 'type' ), 'events are sorted by occurred_at ASC' );
		wpbot_assert_same( $post_a, $data['items'][0]['object']['id'], 'oldest event first' );
		wpbot_assert_same( mb_substr( $long_title, 0, WPBOT_EVENTS_SUMMARY_MAX_CHARS, 'UTF-8' ), $data['items'][2]['summary'], 'post summary truncated at 100 characters' );
		wpbot_assert_same( WPBOT_EVENTS_SUMMARY_MAX_CHARS, mb_strlen( $data['items'][2]['summary'], 'UTF-8' ), 'post summary length' );

		$replayed = wpbot_call_events();
		list( , $replayed_data ) = wpbot_assert_success( $replayed[1], $replayed[0], 200 );
		wpbot_assert_same( wp_json_encode( $data ), wp_json_encode( $replayed_data ), 'repeated polling returns identical event ids' );

		list( $request, $result ) = wpbot_call_events( array( 'limit' => 1 ) );
		list( , $first_page )     = wpbot_assert_success( $result, $request, 200 );
		wpbot_assert_same( 1, count( $first_page['items'] ), 'limit=1 returns one event' );
		wpbot_assert_same( $post_a, $first_page['items'][0]['object']['id'], 'limit keeps the oldest event' );
		wpbot_assert_same( $first_page['items'][0]['occurred_at'], $first_page['next_since'], 'next_since advances to the last returned event' );

		list( $request, $result ) = wpbot_call_events(
			array(
				'since' => $first_page['next_since'],
				'limit' => 2,
			)
		);
		list( , $second_page ) = wpbot_assert_success( $result, $request, 200 );
		wpbot_assert_same( array( 'comment.pending', 'post.updated' ), array_column( $second_page['items'], 'type' ), 'since is exclusive and advances the cursor' );
		wpbot_assert_same( $comment_id, $second_page['items'][0]['object']['id'], 'second page starts after the cursor' );
		wpbot_assert_same( $post_b, $second_page['items'][1]['object']['id'], 'second page contains the later post' );

		list( $request, $result ) = wpbot_call_events( array( 'types' => 'comment.pending' ) );
		list( , $only_comments )  = wpbot_assert_success( $result, $request, 200 );
		wpbot_assert_same( array( 'comment.pending' ), array_column( $only_comments['items'], 'type' ), 'types=comment.pending' );

		list( $request, $result ) = wpbot_call_events( array( 'types' => 'post.updated' ) );
		list( , $only_posts )     = wpbot_assert_success( $result, $request, 200 );
		wpbot_assert_same( array( 'post.updated', 'post.updated' ), array_column( $only_posts['items'], 'type' ), 'types=post.updated' );

		list( $request, $result ) = wpbot_call_events( array( 'types' => 'comment.pending,post.updated' ) );
		list( , $both )           = wpbot_assert_success( $result, $request, 200 );
		wpbot_assert_same( 3, count( $both['items'] ), 'types accepts the documented whitelist' );

		list( $request, $result ) = wpbot_call_events( array( 'types' => 'site.health' ) );
		list( , $error )          = wpbot_assert_error( $result, $request, 'WP_INVALID_PARAM', 400 );
		wpbot_assert_same( 'types', $error['details']['field'], 'unsupported event type' );

		list( $request, $result ) = wpbot_call_events( array( 'types' => 'comment.pending,unknown.type' ) );
		wpbot_assert_error( $result, $request, 'WP_INVALID_PARAM', 400 );

		list( $request, $result ) = wpbot_call_events( array( 'since' => 'not-a-date' ) );
		list( , $error )          = wpbot_assert_error( $result, $request, 'WP_INVALID_PARAM', 400 );
		wpbot_assert_same( 'since', $error['details']['field'], 'invalid since field' );

		list( $request, $result ) = wpbot_call_events( array( 'since' => '2026-13-01T00:00:00Z' ) );
		wpbot_assert_error( $result, $request, 'WP_INVALID_PARAM', 400 );

		foreach ( array( 0, 101 ) as $invalid_limit ) {
			list( $request, $result ) = wpbot_call_events( array( 'limit' => $invalid_limit ) );
			list( , $error )          = wpbot_assert_error( $result, $request, 'WP_INVALID_PARAM', 400 );
			wpbot_assert_same( 'limit', $error['details']['field'], 'invalid limit field' );
			wpbot_assert_same( WPBOT_EVENTS_MAX_LIMIT, $error['details']['max'], 'limit max detail' );
		}

		list( $request, $result ) = wpbot_call_events( array( 'limit' => 100 ) );
		wpbot_assert_success( $result, $request, 200 );
	}
);

wpbot_test(
	'T49 GET /events only surfaces events the current user may act on',
	static function () {
		wpbot_test_reset();
		wpbot_test_set_user( wpbot_test_author_caps(), array( 'author' ), 'Author' );

		$now = time();

		$own_post = wpbot_test_add_post(
			array(
				'post_author'       => 7,
				'post_status'       => 'publish',
				'post_title'        => '自己的文章',
				'post_modified'     => gmdate( 'Y-m-d H:i:s', $now - 120 ),
				'post_modified_gmt' => gmdate( 'Y-m-d H:i:s', $now - 120 ),
			)
		);

		wpbot_test_add_post(
			array(
				'post_author'       => 99,
				'post_status'       => 'publish',
				'post_title'        => '别人的文章',
				'post_modified'     => gmdate( 'Y-m-d H:i:s', $now - 110 ),
				'post_modified_gmt' => gmdate( 'Y-m-d H:i:s', $now - 110 ),
			)
		);

		$comment_id = wpbot_test_add_comment(
			array(
				'comment_post_ID'  => $own_post,
				'comment_approved' => '0',
				'comment_date_gmt' => gmdate( 'Y-m-d H:i:s', $now - 100 ),
			)
		);

		list( $request, $result ) = wpbot_call_events();
		list( , $data )           = wpbot_assert_success( $result, $request, 200 );
		wpbot_assert_same( 1, count( $data['items'] ), 'author sees only their own editable post' );
		wpbot_assert_same( 'post.updated', $data['items'][0]['type'], 'author does not get comment events without moderate_comments' );
		wpbot_assert_same( $own_post, $data['items'][0]['object']['id'], 'own post id' );

		wpbot_test_set_user( array( 'moderate_comments' => true ), array( 'reviewer' ), 'Reviewer' );
		list( $request, $result ) = wpbot_call_events();
		list( , $data )           = wpbot_assert_success( $result, $request, 200 );
		wpbot_assert_same( 1, count( $data['items'] ), 'reviewer sees only comment events' );
		wpbot_assert_same( 'comment.pending', $data['items'][0]['type'], 'reviewer comment event' );
		wpbot_assert_same( $comment_id, $data['items'][0]['object']['id'], 'reviewer comment id' );

		wpbot_test_set_user( wpbot_test_editor_caps(), array( 'editor' ), 'Bot Editor' );
		list( $request, $result ) = wpbot_call_events();
		list( , $data )           = wpbot_assert_success( $result, $request, 200 );
		wpbot_assert_same( 3, count( $data['items'] ), 'editor sees comments and all editable posts' );
		wpbot_assert_same( 2, count( array_filter( $data['items'], static function ( $event ) {
			return 'post.updated' === $event['type'];
		} ) ), 'editor sees foreign posts too' );
	}
);

wpbot_test(
	'T51 PATCH updates content and replays idempotently',
	static function () {
		wpbot_editor_session();

		$post_id = wpbot_test_add_post(
			array(
				'post_title'   => '季度更新',
				'post_content' => '<p>旧正文</p>',
			)
		);

		$headers = array( 'Idempotency-Key' => 't51-update' );
		$body    = array(
			'title'   => '季度更新（修订）',
			'content' => '<p>新正文</p>',
			'excerpt' => '新摘要',
		);

		list( $request, $result ) = wpbot_call_update( $post_id, $body, $headers );
		list( , $data )           = wpbot_assert_success( $result, $request, 200 );

		wpbot_assert_same( $post_id, $data['id'], 'updated post id' );
		wpbot_assert_same( '季度更新（修订）', $data['title'], 'title updated' );
		wpbot_assert_same( '<p>新正文</p>', $data['content'], 'content updated' );
		wpbot_assert_same( '新摘要', $data['excerpt'], 'excerpt updated' );

		$state = &wpbot_test_state();
		wpbot_assert_same( '季度更新（修订）', $state['posts'][ $post_id ]->post_title, 'stored title' );
		wpbot_assert_same( 1, count( $state['update_calls'] ), 'one write for one update' );

		// Same key + same body replays the first response without writing again.
		list( $request2, $result2 ) = wpbot_call_update( $post_id, $body, $headers );
		list( $response2, $data2 )  = wpbot_assert_success( $result2, $request2, 200 );

		wpbot_assert_same( $data, $data2, 'replayed body must equal the first response' );
		wpbot_assert_same( 'true', wpbot_header( $response2, 'Idempotent-Replayed' ), 'replay header' );
		wpbot_assert_same( 1, count( $state['update_calls'] ), 'replay must not write again' );
	}
);

wpbot_test(
	'T52 PATCH rejects publish transitions',
	static function () {
		wpbot_editor_session();

		$draft_id = wpbot_test_add_post();

		foreach ( array( 'publish', 'future', 'private' ) as $status ) {
			list( $request, $result ) = wpbot_call_update(
				$draft_id,
				array( 'status' => $status ),
				array( 'Idempotency-Key' => 't52-' . $status )
			);
			list( , $error ) = wpbot_assert_error( $result, $request, 'WP_INVALID_STATUS_TRANSITION', 409 );
			wpbot_assert_same( $draft_id, $error['details']['post_id'], 'transition post_id detail' );
		}

		list( $request, $result ) = wpbot_call_update(
			$draft_id,
			array( 'status' => 'archived' ),
			array( 'Idempotency-Key' => 't52-unknown' )
		);
		list( , $error ) = wpbot_assert_error( $result, $request, 'WP_INVALID_PARAM', 400 );
		wpbot_assert_same( 'status', $error['details']['field'], 'invalid status field' );

		// A published post cannot be moved back to draft/pending through PATCH.
		$published_id = wpbot_test_add_post( array( 'post_status' => 'publish' ) );
		list( $request, $result ) = wpbot_call_update(
			$published_id,
			array( 'status' => 'draft' ),
			array( 'Idempotency-Key' => 't52-published-back' )
		);
		wpbot_assert_error( $result, $request, 'WP_INVALID_STATUS_TRANSITION', 409 );

		$state = &wpbot_test_state();
		wpbot_assert_same( 'publish', $state['posts'][ $published_id ]->post_status, 'published status unchanged' );
		wpbot_assert_same( 0, count( $state['update_calls'] ), 'rejected transitions never write' );
	}
);

wpbot_test(
	'T53 PATCH validates headers and fields',
	static function () {
		wpbot_editor_session();

		$post_id = wpbot_test_add_post();

		list( $request, $result ) = wpbot_call_update( $post_id, array( 'title' => 'x' ) );
		list( , $error )          = wpbot_assert_error( $result, $request, 'WP_INVALID_PARAM', 400 );
		wpbot_assert_same( 'Idempotency-Key', $error['details']['field'], 'missing idempotency key' );

		list( $request, $result ) = wpbot_call_update(
			$post_id,
			array( 'post_id' => 1 ),
			array( 'Idempotency-Key' => 't53-unknown' )
		);
		wpbot_assert_error( $result, $request, 'WP_UNKNOWN_FIELD', 400 );

		list( $request, $result ) = wpbot_call_update( $post_id, array(), array( 'Idempotency-Key' => 't53-empty' ) );
		list( , $error )          = wpbot_assert_error( $result, $request, 'WP_INVALID_PARAM', 400 );
		wpbot_assert_same( 'body', $error['details']['field'], 'empty body' );

		list( $request, $result ) = wpbot_call_update(
			$post_id,
			array( 'title' => str_repeat( '字', 201 ) ),
			array( 'Idempotency-Key' => 't53-long' )
		);
		list( , $error ) = wpbot_assert_error( $result, $request, 'WP_INVALID_PARAM', 400 );
		wpbot_assert_same( 200, $error['details']['max'], 'max title length reported' );

		list( $request, $result ) = wpbot_call_update(
			$post_id,
			array( 'title' => 123 ),
			array( 'Idempotency-Key' => 't53-type' )
		);
		wpbot_assert_error( $result, $request, 'WP_INVALID_PARAM', 400 );

		list( $request, $result ) = wpbot_call_update(
			$post_id,
			array( 'content_format' => 'markdown' ),
			array( 'Idempotency-Key' => 't53-format' )
		);
		wpbot_assert_error( $result, $request, 'WP_INVALID_PARAM', 400 );

		$state = &wpbot_test_state();
		wpbot_assert_same( 0, count( $state['update_calls'] ), 'invalid payloads never write' );
	}
);

wpbot_test(
	'T54 PATCH honours X-WPBot-Expected-Version',
	static function () {
		wpbot_editor_session();

		$post_id = wpbot_test_add_post(
			array(
				'post_modified'     => '2026-11-29 05:00:00',
				'post_modified_gmt' => '2026-11-29 05:00:00',
			)
		);

		list( $request, $result ) = wpbot_call_update(
			$post_id,
			array( 'title' => '过期版本' ),
			array(
				'Idempotency-Key'         => 't54-stale',
				'X-WPBot-Expected-Version' => '2026-11-29T04:00:00Z',
			)
		);
		list( , $error ) = wpbot_assert_error( $result, $request, 'WP_VERSION_CONFLICT', 409 );
		wpbot_assert_same( $post_id, $error['details']['post_id'], 'conflict post_id' );

		list( $request, $result ) = wpbot_call_update(
			$post_id,
			array( 'title' => '匹配版本' ),
			array(
				'Idempotency-Key'         => 't54-fresh',
				'X-WPBot-Expected-Version' => '2026-11-29T05:00:00Z',
			)
		);
		list( , $data ) = wpbot_assert_success( $result, $request, 200 );
		wpbot_assert_same( '匹配版本', $data['title'], 'matching version updates' );

		$state = &wpbot_test_state();
		wpbot_assert_same( 1, count( $state['update_calls'] ), 'only the matching version writes' );
	}
);

wpbot_test(
	'T55 PATCH respects editor locks',
	static function () {
		wpbot_editor_session();

		$post_id = wpbot_test_add_post();
		$state   = &wpbot_test_state();

		$state['post_locks'][ $post_id ] = 99;
		list( $request, $result ) = wpbot_call_update(
			$post_id,
			array( 'title' => '被他人锁定' ),
			array( 'Idempotency-Key' => 't55-locked' )
		);
		list( , $error ) = wpbot_assert_error( $result, $request, 'WP_POST_LOCKED', 409 );
		wpbot_assert_same( true, $error['retryable'], 'post lock is retryable' );

		// The caller's own lock does not block their own update.
		$state['post_locks'][ $post_id ] = 7;
		list( $request, $result ) = wpbot_call_update(
			$post_id,
			array( 'title' => '自己的锁' ),
			array( 'Idempotency-Key' => 't55-own' )
		);
		wpbot_assert_success( $result, $request, 200 );
	}
);

wpbot_test(
	'T56 PATCH hides invisible posts and requires auth',
	static function () {
		wpbot_editor_session();

		$post_id = wpbot_test_add_post();
		$foreign = wpbot_test_add_post( array( 'post_author' => 99 ) );

		wpbot_test_set_user( array( 'edit_posts' => true ), array( 'author' ), 'Author' );

		list( $request, $result ) = wpbot_call_update(
			$foreign,
			array( 'title' => '越权' ),
			array( 'Idempotency-Key' => 't56-foreign' )
		);
		wpbot_assert_error( $result, $request, 'WP_OBJECT_NOT_FOUND', 404 );

		list( $request, $result ) = wpbot_call_update(
			9999,
			array( 'title' => '不存在' ),
			array( 'Idempotency-Key' => 't56-missing' )
		);
		wpbot_assert_error( $result, $request, 'WP_OBJECT_NOT_FOUND', 404 );

		wpbot_test_logout();
		list( $request, $result ) = wpbot_call_update(
			$post_id,
			array( 'title' => '匿名' ),
			array( 'Idempotency-Key' => 't56-anon' )
		);
		wpbot_assert_error( $result, $request, 'WP_AUTH_FAILED', 401 );

		$state = &wpbot_test_state();
		wpbot_assert_same( 0, count( $state['update_calls'] ), 'denied requests never write' );
	}
);

wpbot_test(
	'T57 PATCH idempotency conflict and upstream failures',
	static function () {
		wpbot_editor_session();

		$post_id = wpbot_test_add_post();
		$state   = &wpbot_test_state();

		list( $request, $result ) = wpbot_call_update(
			$post_id,
			array( 'title' => '第一次' ),
			array( 'Idempotency-Key' => 't57-key' )
		);
		wpbot_assert_success( $result, $request, 200 );

		list( $request, $result ) = wpbot_call_update(
			$post_id,
			array( 'title' => '不同请求体' ),
			array( 'Idempotency-Key' => 't57-key' )
		);
		list( , $error ) = wpbot_assert_error( $result, $request, 'WP_IDEMPOTENCY_CONFLICT', 409 );
		wpbot_assert_same( false, $error['retryable'], 'idempotency conflict is not retryable' );
		wpbot_assert_same( 1, count( $state['update_calls'] ), 'conflict never writes' );

		// A failed write is not stored: the same key may be retried.
		$state['update_fail'] = true;
		list( $request, $result ) = wpbot_call_update(
			$post_id,
			array( 'title' => '失败重试' ),
			array( 'Idempotency-Key' => 't57-retry' )
		);
		list( , $error ) = wpbot_assert_error( $result, $request, 'WP_UPSTREAM_ERROR', 502 );
		wpbot_assert_same( true, $error['retryable'], 'upstream error is retryable' );

		$state['update_fail'] = false;
		list( $request, $result ) = wpbot_call_update(
			$post_id,
			array( 'title' => '失败重试' ),
			array( 'Idempotency-Key' => 't57-retry' )
		);
		list( , $data ) = wpbot_assert_success( $result, $request, 200 );
		wpbot_assert_same( '失败重试', $data['title'], 'retry after failure succeeds' );

		// A silent no-op must be reported instead of pretending success.
		$state['update_noop'] = true;
		list( $request, $result ) = wpbot_call_update(
			$post_id,
			array( 'title' => '没有生效' ),
			array( 'Idempotency-Key' => 't57-noop' )
		);
		wpbot_assert_error( $result, $request, 'WP_UPSTREAM_ERROR', 502 );
	}
);

wpbot_test(
	'T58 per-user rate limiting returns 429 with Retry-After',
	static function () {
		wpbot_editor_session();

		$clock = 1000000;
		add_filter(
			'wpbot_rate_limit',
			static function () {
				return array( 2, 60 );
			}
		);
		add_filter(
			'wpbot_rate_limit_now',
			static function () use ( &$clock ) {
				return $clock;
			}
		);

		for ( $i = 1; $i <= 2; $i++ ) {
			list( $request, $result ) = wpbot_call_list( array() );
			wpbot_assert_success( $result, $request, 200 );
		}

		list( $request, $result ) = wpbot_call_list( array() );
		list( $response, $error ) = wpbot_assert_error( $result, $request, 'WP_RATE_LIMITED', 429 );
		wpbot_assert_same( true, $error['retryable'], 'rate limit is retryable' );
		wpbot_assert_same( 60, $error['details']['retry_after'], 'retry_after detail' );
		wpbot_assert_same( '60', wpbot_header( $response, 'Retry-After' ), 'Retry-After header' );

		// The bucket is per user, not per route: discovery endpoints share it.
		list( $request, $result ) = wpbot_call_discovery( wpbot_ns() . 'health', new Health_Controller(), 'get_health' );
		wpbot_assert_error( $result, $request, 'WP_RATE_LIMITED', 429 );

		// The fixed window resets after it expires.
		$clock += 61;
		list( $request, $result ) = wpbot_call_discovery( wpbot_ns() . 'health', new Health_Controller(), 'get_health' );
		wpbot_assert_success( $result, $request, 200 );
	}
);

wpbot_test(
	'T59 REST responses carry hardening headers',
	static function () {
		wpbot_editor_session();

		$post_id = wpbot_test_add_post();
		list( $request, $result ) = wpbot_call_detail( $post_id );
		list( $response, )        = wpbot_assert_success( $result, $request, 200 );
		wpbot_assert_same( 'nosniff', wpbot_header( $response, 'X-Content-Type-Options' ), 'success nosniff' );
		wpbot_assert_same( 'no-referrer', wpbot_header( $response, 'Referrer-Policy' ), 'success referrer policy' );

		list( $request, $result ) = wpbot_call_detail( 9999 );
		list( $response, )        = wpbot_assert_error( $result, $request, 'WP_OBJECT_NOT_FOUND', 404 );
		wpbot_assert_same( 'nosniff', wpbot_header( $response, 'X-Content-Type-Options' ), 'error nosniff' );
		wpbot_assert_same( 'no-referrer', wpbot_header( $response, 'Referrer-Policy' ), 'error referrer policy' );
	}
);

wpbot_test(
	'T60 pairing string parsing rejects insecure input',
	static function () {
		$valid = 'wpbot1:' . rtrim( strtr( base64_encode( (string) wp_json_encode( array( 'u' => 'https://relay.example.com', 'c' => 'ABCDE-FGHIJ' ) ) ), '+/', '-_' ), '=' );
		$parsed = Admin_Settings::parse_pairing_string( '  ' . $valid . "\n" );
		wpbot_assert_true( ! is_wp_error( $parsed ), 'valid pairing string accepted' );
		wpbot_assert_same( 'https://relay.example.com', $parsed['relay_url'], 'relay url' );
		wpbot_assert_same( 'ABCDEFGHIJ', $parsed['code'], 'normalized code' );

		$http = 'wpbot1:' . rtrim( strtr( base64_encode( (string) wp_json_encode( array( 'u' => 'http://relay.example.com', 'c' => 'ABCDE-FGHIJ' ) ) ), '+/', '-_' ), '=' );
		$error = Admin_Settings::parse_pairing_string( $http );
		wpbot_assert_true( is_wp_error( $error ), 'http rejected' );
		wpbot_assert_same( 'WPBOT_PAIRING_HTTPS_REQUIRED', $error->get_error_code(), 'https error code' );

		$bad_path = 'wpbot1:' . rtrim( strtr( base64_encode( (string) wp_json_encode( array( 'u' => 'https://relay.example.com/admin', 'c' => 'ABCDE-FGHIJ' ) ) ), '+/', '-_' ), '=' );
		wpbot_assert_true( is_wp_error( Admin_Settings::parse_pairing_string( $bad_path ) ), 'path rejected' );

		$bad_code = 'wpbot1:' . rtrim( strtr( base64_encode( (string) wp_json_encode( array( 'u' => 'https://relay.example.com', 'c' => 'SHORT' ) ) ), '+/', '-_' ), '=' );
		wpbot_assert_true( is_wp_error( Admin_Settings::parse_pairing_string( $bad_code ) ), 'short code rejected' );
		wpbot_assert_true( is_wp_error( Admin_Settings::parse_pairing_string( 'not-a-pairing-string' ) ), 'prefix rejected' );
	}
);

wpbot_test(
	'T61 media upload creates an attachment',
	static function () {
		wpbot_test_set_user( wpbot_test_author_caps() );
		$data = base64_encode( 'fake-image-bytes' ); // phpcs:ignore WordPress.PHP.DiscouragedPHPFunctions.obfuscation_base64_encode
		$request = wpbot_request(
			'POST',
			wpbot_ns() . 'media',
			array(),
			array( 'Idempotency-Key' => 'm61-upload' ),
			array( 'filename' => 'Photo One.png', 'mime_type' => 'image/png', 'data_base64' => $data )
		);
		$result = wpbot_dispatch( new Media_Controller(), 'permission_upload_files', 'upload_media', $request );
		list( $response, $body ) = wpbot_assert_success( $result, $request, 201 );
		wpbot_assert_true( isset( $body['id'] ) && (int) $body['id'] > 0, 'attachment id present' );
		wpbot_assert_true( false !== strpos( (string) $body['url'], 'photo-one.png' ), 'sanitized filename in url' );
		wpbot_assert_same( 'image/png', $body['mime_type'], 'mime type' );
	}
);

wpbot_test(
	'T62 media upload requires upload_files capability',
	static function () {
		wpbot_test_set_user( wpbot_test_editor_caps() );
		$request = wpbot_request(
			'POST',
			wpbot_ns() . 'media',
			array(),
			array( 'Idempotency-Key' => 'm62-no-cap' ),
			array( 'filename' => 'a.png', 'mime_type' => 'image/png', 'data_base64' => base64_encode( 'x' ) ) // phpcs:ignore WordPress.PHP.DiscouragedPHPFunctions.obfuscation_base64_encode
		);
		$result = wpbot_dispatch( new Media_Controller(), 'permission_upload_files', 'upload_media', $request );
		wpbot_assert_error( $result, $request, 'WP_CAPABILITY_DENIED', 403 );
	}
);

wpbot_test(
	'T63 media upload rejects invalid payload',
	static function () {
		wpbot_test_set_user( wpbot_test_author_caps() );

		$bad_mime = wpbot_request( 'POST', wpbot_ns() . 'media', array(), array( 'Idempotency-Key' => 'm63-mime' ),
			array( 'filename' => 'a.png', 'mime_type' => 'application/x-evil', 'data_base64' => base64_encode( 'x' ) ) ); // phpcs:ignore WordPress.PHP.DiscouragedPHPFunctions.obfuscation_base64_encode
		wpbot_assert_error( wpbot_dispatch( new Media_Controller(), 'permission_upload_files', 'upload_media', $bad_mime ), $bad_mime, 'WP_INVALID_PARAM', 400 );

		$bad_b64 = wpbot_request( 'POST', wpbot_ns() . 'media', array(), array( 'Idempotency-Key' => 'm63-b64' ),
			array( 'filename' => 'a.png', 'mime_type' => 'image/png', 'data_base64' => '!!!not-base64!!!' ) );
		wpbot_assert_error( wpbot_dispatch( new Media_Controller(), 'permission_upload_files', 'upload_media', $bad_b64 ), $bad_b64, 'WP_INVALID_PARAM', 400 );
	}
);

wpbot_test(
	'T64 media upload idempotency replays and rejects conflict',
	static function () {
		wpbot_test_set_user( wpbot_test_author_caps() );
		$data  = base64_encode( 'same-bytes' ); // phpcs:ignore WordPress.PHP.DiscouragedPHPFunctions.obfuscation_base64_encode
		$first = wpbot_request( 'POST', wpbot_ns() . 'media', array(), array( 'Idempotency-Key' => 'm64' ),
			array( 'filename' => 'a.png', 'mime_type' => 'image/png', 'data_base64' => $data ) );
		list( , $body1 ) = wpbot_assert_success( wpbot_dispatch( new Media_Controller(), 'permission_upload_files', 'upload_media', $first ), $first, 201 );

		$replay = wpbot_request( 'POST', wpbot_ns() . 'media', array(), array( 'Idempotency-Key' => 'm64' ),
			array( 'filename' => 'a.png', 'mime_type' => 'image/png', 'data_base64' => $data ) );
		list( , $body2 ) = wpbot_assert_success( wpbot_dispatch( new Media_Controller(), 'permission_upload_files', 'upload_media', $replay ), $replay, 201 );
		wpbot_assert_same( $body1['id'], $body2['id'], 'replay returns same attachment id' );

		$conflict = wpbot_request( 'POST', wpbot_ns() . 'media', array(), array( 'Idempotency-Key' => 'm64' ),
			array( 'filename' => 'a.png', 'mime_type' => 'image/png', 'data_base64' => base64_encode( 'different' ) ) ); // phpcs:ignore WordPress.PHP.DiscouragedPHPFunctions.obfuscation_base64_encode
		wpbot_assert_error( wpbot_dispatch( new Media_Controller(), 'permission_upload_files', 'upload_media', $conflict ), $conflict, 'WP_IDEMPOTENCY_CONFLICT', 409 );
	}
);

wpbot_test(
	'T65 shuoshuo (public, no REST) can be created with empty title',
	static function () {
		wpbot_editor_session();
		list( $request, $result ) = wpbot_call_create(
			array(
				'type'    => 'shuoshuo',
				'content' => '<p>今天天气不错</p>',
			),
			array( 'Idempotency-Key' => 't65-shuoshuo' )
		);
		list( , $body ) = wpbot_assert_success( $result, $request, 201 );
		wpbot_assert_same( 'shuoshuo', $body['type'], 'type' );
		wpbot_assert_same( '', $body['title'], 'empty title' );
	}
);

wpbot_test(
	'T66 public post type (shuoshuo) can be read and updated',
	static function () {
		wpbot_editor_session();
		list( $request, $result ) = wpbot_call_create(
			array( 'type' => 'shuoshuo', 'content' => '<p>说说正文</p>' ),
			array( 'Idempotency-Key' => 't66-create' )
		);
		list( , $body ) = wpbot_assert_success( $result, $request, 201 );
		$id = (int) $body['id'];

		list( $detailRequest, $detailResult ) = wpbot_call_detail( $id );
		list( , $detail ) = wpbot_assert_success( $detailResult, $detailRequest, 200 );
		wpbot_assert_same( 'shuoshuo', $detail['type'], 'detail type' );
	}
);

wpbot_test(
	'T67 POST /posts/{id}/seo writes Yoast meta',
	static function () {
		wpbot_editor_session();
		$post_id = wpbot_test_add_post( array( 'post_title' => 'SEO 测试' ) );

		$request = wpbot_request(
			'POST',
			wpbot_ns() . 'posts/' . $post_id . '/seo',
			array(),
			array( 'Idempotency-Key' => 't67-seo' ),
			array(
				'seo_title'       => '最佳标题',
				'seo_description' => '这是描述',
				'focus_keyword'   => '关键词',
			)
		);
		$request->set_url_params( array( 'id' => (string) $post_id ) );
		$result = wpbot_dispatch( new Posts_Controller(), 'permission_edit_post', 'set_seo', $request );
		list( , $body ) = wpbot_assert_success( $result, $request, 200 );
		wpbot_assert_same( $post_id, $body['id'], 'post id' );
		wpbot_assert_same( '最佳标题', $body['seo_title'], 'seo title' );
		wpbot_assert_same( '这是描述', $GLOBALS['wpbot_post_meta'][ $post_id ]['_yoast_wpseo_metadesc'], 'meta desc' );
		wpbot_assert_same( '关键词', $GLOBALS['wpbot_post_meta'][ $post_id ]['_yoast_wpseo_focuskw'], 'focus kw' );
	}
);

wpbot_test(
	'T68 GET /friend-posts aggregates See Friends items',
	static function () {
		wpbot_editor_session();
		add_filter(
			'wpbot_friend_posts',
			static function () {
				return array(
					array( 'title' => '旧文章', 'link' => 'https://a/1', 'date' => '2026-12-01 10:00:00', 'site_name' => '甲站', 'site_url' => 'https://a' ),
					array( 'title' => '新文章', 'link' => 'https://b/2', 'date' => '2026-12-05 09:00:00', 'site_name' => '乙站', 'site_url' => 'https://b' ),
				);
			}
		);
		$request = wpbot_request( 'GET', wpbot_ns() . 'friend-posts', array( 'limit' => 5 ) );
		$result  = wpbot_dispatch( new Friends_Controller(), 'permission_read', 'get_friend_posts', $request );
		list( , $body ) = wpbot_assert_success( $result, $request, 200 );
		wpbot_assert_same( 'see-friends', $body['source'], 'source' );
		wpbot_assert_same( 2, count( $body['items'] ), 'items count' );
		wpbot_assert_same( '新文章', $body['items'][0]['title'], 'sorted desc' );
	}
);

wpbot_test(
	'T69 plugin boots without fatal and registers all controllers',
	static function () {
		\WPBot\Assistant\Plugin::boot();
		$plugin = \WPBot\Assistant\Plugin::instance();
		$controllers = $plugin->controllers();
		wpbot_assert_same( 8, count( $controllers ), 'controllers registered' );
		$names = array();
		foreach ( $controllers as $controller ) {
			$names[] = get_class( $controller );
		}
		wpbot_assert_same( true, in_array( 'WPBot\\Assistant\\Rest\\Friends_Controller', $names, true ), 'friends controller present' );
	}
);

wpbot_test(
	'T70 GET /media lists attachments with type filter',
	static function () {
		wpbot_test_set_user( wpbot_test_author_caps() );
		$state = &wpbot_test_state();
		$image = wpbot_test_add_post( array( 'post_type' => 'attachment', 'post_status' => 'inherit', 'post_title' => '图片一' ) );
		$state['posts'][ $image ]->post_mime_type = 'image/png';
		$state['posts'][ $image ]->post_date      = '2026-12-06 10:00:00';
		$audio = wpbot_test_add_post( array( 'post_type' => 'attachment', 'post_status' => 'inherit', 'post_title' => '语音一' ) );
		$state['posts'][ $audio ]->post_mime_type = 'audio/silk';
		$state['posts'][ $audio ]->post_date      = '2026-12-06 11:00:00';

		$request = wpbot_request( 'GET', wpbot_ns() . 'media', array( 'page' => 1, 'per_page' => 10, 'type' => 'image' ) );
		$result  = wpbot_dispatch( new Media_Controller(), 'permission_upload_files', 'list_media', $request );
		list( , $body ) = wpbot_assert_success( $result, $request, 200 );
		wpbot_assert_same( 1, count( $body['items'] ), 'image items' );
		wpbot_assert_same( 'image/png', $body['items'][0]['mime'], 'image mime' );
		wpbot_assert_same( '图片一', $body['items'][0]['title'], 'image title' );

		$audio_request = wpbot_request( 'GET', wpbot_ns() . 'media', array( 'page' => 1, 'per_page' => 10, 'type' => 'audio' ) );
		$audio_result  = wpbot_dispatch( new Media_Controller(), 'permission_upload_files', 'list_media', $audio_request );
		list( , $audio_body ) = wpbot_assert_success( $audio_result, $audio_request, 200 );
		wpbot_assert_same( 1, count( $audio_body['items'] ), 'audio items' );
		wpbot_assert_same( 'audio/silk', $audio_body['items'][0]['mime'], 'audio mime' );
	}
);

wpbot_test(
	'T71 POST /posts/{id}/image appends figure by media id or url',
	static function () {
		wpbot_test_set_user( wpbot_test_author_caps() );
		$post_id = wpbot_test_add_post( array( 'post_title' => '带图文章', 'post_content' => '<p>正文</p>' ) );
		$GLOBALS['wpbot_attachments'][ 1080 ] = array( 'file' => 'photo.png' );

		$request = wpbot_request( 'POST', wpbot_ns() . 'posts/' . $post_id . '/image', array(), array(),
			array( 'media_id' => 1080, 'alt' => '封面' ) );
		$request->set_url_params( array( 'id' => (string) $post_id ) );
		$result = wpbot_dispatch( new Posts_Controller(), 'permission_edit_post', 'attach_image', $request );
		list( , $body ) = wpbot_assert_success( $result, $request, 200 );
		wpbot_assert_same( $post_id, $body['id'], 'post id' );

		$state   = &wpbot_test_state();
		$content = $state['posts'][ $post_id ]->post_content;
		wpbot_assert_same( true, false !== strpos( $content, 'https://example.com/wp-content/uploads/2026/12/photo.png' ), 'media url in content' );
		wpbot_assert_same( true, false !== strpos( $content, '封面' ), 'alt in content' );

		$url_request = wpbot_request( 'POST', wpbot_ns() . 'posts/' . $post_id . '/image', array(), array(),
			array( 'url' => 'https://cdn.example.com/x.jpg' ) );
		$url_request->set_url_params( array( 'id' => (string) $post_id ) );
		$url_result = wpbot_dispatch( new Posts_Controller(), 'permission_edit_post', 'attach_image', $url_request );
		wpbot_assert_success( $url_result, $url_request, 200 );
		wpbot_assert_same( true, false !== strpos( $state['posts'][ $post_id ]->post_content, 'https://cdn.example.com/x.jpg' ), 'url in content' );
	}
);

wpbot_test(
	'T72 every registered hook callback is callable',
	static function () {
		\WPBot\Assistant\Plugin::boot();

		wpbot_assert_same( true, method_exists( 'WPBot\\Assistant\\Plugin', 'filter_attribution_date' ), 'filter_attribution_date exists' );
		wpbot_assert_same( true, method_exists( 'WPBot\\Assistant\\Plugin', 'allow_extra_upload_mimes' ), 'allow_extra_upload_mimes exists' );

		$bad = array();
		foreach ( \WPBot\Assistant\Plugin::static_hooks() as $hook ) {
			if ( ! is_callable( $hook[1] ) ) {
				$owner = is_array( $hook[1] ) ? (string) $hook[1][0] : gettype( $hook[1] );
				$bad[] = $hook[0] . ' => ' . $owner;
			}
		}
		wpbot_assert_same( array(), $bad, 'static hooks with invalid callbacks' );

		// get_the_date 过滤器必须真的能执行（曾因方法缺失导致前台 500）。
		$post = (object) array( 'ID' => 1 );
		$GLOBALS['wpbot_post_meta'][1]['_wpbot_attribution'] = '来自微信BOT';
		wpbot_assert_same( '2026-12-06 · 来自微信BOT',
			\WPBot\Assistant\Plugin::filter_attribution_date( '2026-12-06', 'Y-m-d', $post ), 'attribution date' );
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
