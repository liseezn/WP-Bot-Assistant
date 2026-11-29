<?php
/**
 * /wp-json/wpbot/v1/comments endpoints (list, detail, moderation actions).
 *
 * @package WPBot\Assistant
 */

namespace WPBot\Assistant\Rest;

use WPBot\Assistant\Error;
use WPBot\Assistant\Idempotency;
use WPBot\Assistant\Request_Context;

defined( 'ABSPATH' ) || exit;

/**
 * Comment collection/detail endpoints plus the approve/spam/trash actions.
 */
final class Comments_Controller extends Rest_Controller {

	/**
	 * Statuses accepted by GET /comments.
	 *
	 * @var string[]
	 */
	private const LIST_STATUSES = array( 'hold', 'approve', 'spam', 'trash', 'all' );

	/**
	 * Query parameters owned by GET /comments.
	 *
	 * @var string[]
	 */
	private const LIST_PARAMS = array( 'status', 'post', 'page', 'per_page' );

	/**
	 * WordPress core / infrastructure query parameters that are harmless and
	 * therefore tolerated even though the plugin does not use them.
	 *
	 * @var string[]
	 */
	private const CORE_QUERY_PARAMS = array( '_fields', '_locale', '_envelope', '_method', '_', 'rest_route', '_wpnonce' );

	/**
	 * Comment statuses accepted as action targets.
	 *
	 * @var string[]
	 */
	private const ACTION_STATUSES = array( 'approve', 'spam', 'trash' );

	/**
	 * Map an action target to the idempotency scope stored in the database.
	 *
	 * @param string $target Target comment status.
	 * @return string
	 */
	private static function scope_for( $target ) {
		switch ( (string) $target ) {
			case 'spam':
				return Idempotency::SCOPE_COMMENTS_SPAM;
			case 'trash':
				return Idempotency::SCOPE_COMMENTS_TRASH;
			default:
				return Idempotency::SCOPE_COMMENTS_APPROVE;
		}
	}

	/**
	 * Register the comment routes.
	 *
	 * @return void
	 */
	public function register_routes() {
		$this->register_route( '/comments', 'GET', array( $this, 'get_comments' ), array( $this, 'permission_moderate_comments' ) );
		$this->register_route( '/comments/(?P<id>\d+)', 'GET', array( $this, 'get_comment' ), array( $this, 'permission_moderate_comments' ) );
		$this->register_route( '/comments/(?P<id>\d+)/approve', 'POST', array( $this, 'approve_comment' ), array( $this, 'permission_moderate_comments' ) );
		$this->register_route( '/comments/(?P<id>\d+)/spam', 'POST', array( $this, 'spam_comment' ), array( $this, 'permission_moderate_comments' ) );
		$this->register_route( '/comments/(?P<id>\d+)/trash', 'POST', array( $this, 'trash_comment' ), array( $this, 'permission_moderate_comments' ) );
	}

	/**
	 * Permission callback for every comment endpoint.
	 *
	 * @param \WP_REST_Request $request REST request.
	 * @return bool|\WP_Error
	 */
	public function permission_moderate_comments( $request ) {
		return $this->permission_for_capability( $request, 'moderate_comments' );
	}

	/**
	 * Handle GET /comments.
	 *
	 * @param \WP_REST_Request $request REST request.
	 * @return \WP_REST_Response|\WP_Error
	 */
	public function get_comments( $request ) {
		$context = Request_Context::from_request( $request );

		$query_params = method_exists( $request, 'get_query_params' ) ? $request->get_query_params() : array();
		if ( ! is_array( $query_params ) ) {
			$query_params = array();
		}

		$unknown = $context->reject_unknown_query_params( $query_params, self::LIST_PARAMS, self::CORE_QUERY_PARAMS );
		if ( null !== $unknown ) {
			return $unknown;
		}

		$status = 'hold';
		$raw    = $request->get_param( 'status' );
		if ( null !== $raw ) {
			if ( ! is_string( $raw ) || ! in_array( $raw, self::LIST_STATUSES, true ) ) {
				return $this->invalid_param( $context, 'status' );
			}
			$status = $raw;
		}

		$post_id = null;
		$raw     = $request->get_param( 'post' );
		if ( null !== $raw ) {
			$parsed = self::parse_int( $raw );
			if ( null === $parsed || $parsed < 1 ) {
				return $this->invalid_param( $context, 'post' );
			}
			$post_id = $parsed;
		}

		$page = 1;
		$raw  = $request->get_param( 'page' );
		if ( null !== $raw ) {
			$parsed = self::parse_int( $raw );
			if ( null === $parsed || $parsed < 1 ) {
				return $this->invalid_param( $context, 'page' );
			}
			$page = $parsed;
		}

		$per_page = (int) WPBOT_DEFAULT_PER_PAGE;
		$raw      = $request->get_param( 'per_page' );
		if ( null !== $raw ) {
			$parsed = self::parse_int( $raw );
			if ( null === $parsed || $parsed < 1 || $parsed > WPBOT_MAX_PER_PAGE ) {
				return $this->invalid_param( $context, 'per_page', WPBOT_MAX_PER_PAGE );
			}
			$per_page = $parsed;
		}

		// WP_Comment_Query: "all" maps to "any" so spam/trash are included too.
		$query_status = 'all' === $status ? 'any' : $status;

		$query_args = array(
			'status'            => $query_status,
			'orderby'           => 'comment_date_gmt',
			'order'             => 'DESC',
			'number'            => (int) $per_page,
			'offset'            => (int) ( ( $page - 1 ) * $per_page ),
			'no_found_rows'     => true,
			'update_comment_meta_cache' => false,
			'update_comment_post_cache' => false,
		);

		if ( null !== $post_id ) {
			$query_args['post_id'] = (int) $post_id;
		}

		$comments = \get_comments( $query_args );
		if ( ! is_array( $comments ) ) {
			$comments = array();
		}

		$count_args          = $query_args;
		$count_args['count'] = true;
		unset( $count_args['number'], $count_args['offset'] );

		$total = (int) \get_comments( $count_args );

		$items = array();
		foreach ( $comments as $comment ) {
			if ( ! is_object( $comment ) || ! isset( $comment->comment_ID ) ) {
				continue;
			}
			$items[] = $this->comment_payload( $comment );
		}

		return $this->success(
			$context,
			array(
				'items'      => array_values( $items ),
				'pagination' => array(
					'page'        => (int) $page,
					'per_page'    => (int) $per_page,
					'total'       => $total,
					'total_pages' => $total > 0 ? (int) ceil( $total / $per_page ) : 0,
				),
			)
		);
	}

	/**
	 * Handle GET /comments/{id}.
	 *
	 * @param \WP_REST_Request $request REST request.
	 * @return \WP_REST_Response|\WP_Error
	 */
	public function get_comment( $request ) {
		$context = Request_Context::from_request( $request );

		$comment_id = $this->request_comment_id( $request );
		if ( null === $comment_id || $comment_id < 1 ) {
			return $this->invalid_param( $context, 'id' );
		}

		$comment = $this->resolve_visible_comment( $context, $comment_id );
		if ( $comment instanceof \WP_Error ) {
			return $comment;
		}

		return $this->success( $context, $this->comment_payload( $comment ) );
	}

	/**
	 * Handle POST /comments/{id}/approve.
	 *
	 * @param \WP_REST_Request $request REST request.
	 * @return \WP_REST_Response|\WP_Error
	 */
	public function approve_comment( $request ) {
		return $this->set_comment_status( $request, 'approve' );
	}

	/**
	 * Handle POST /comments/{id}/spam.
	 *
	 * @param \WP_REST_Request $request REST request.
	 * @return \WP_REST_Response|\WP_Error
	 */
	public function spam_comment( $request ) {
		return $this->set_comment_status( $request, 'spam' );
	}

	/**
	 * Handle POST /comments/{id}/trash.
	 *
	 * @param \WP_REST_Request $request REST request.
	 * @return \WP_REST_Response|\WP_Error
	 */
	public function trash_comment( $request ) {
		return $this->set_comment_status( $request, 'trash' );
	}

	/**
	 * Apply a moderation status (idempotent, naturally no-op when unchanged).
	 *
	 * @param \WP_REST_Request $request REST request.
	 * @param string           $target  Target status: approve|spam|trash.
	 * @return \WP_REST_Response|\WP_Error
	 */
	private function set_comment_status( $request, $target ) {
		$context = Request_Context::from_request( $request );

		$comment_id = $this->request_comment_id( $request );
		if ( null === $comment_id || $comment_id < 1 ) {
			return $this->invalid_param( $context, 'id' );
		}

		if ( ! in_array( (string) $target, self::ACTION_STATUSES, true ) ) {
			return Error::make( 'WP_UPSTREAM_ERROR', $context->request_id() );
		}

		$size_error = $context->assert_body_size();
		if ( null !== $size_error ) {
			return $size_error;
		}

		$idempotency_key = $context->header( 'Idempotency-Key' );
		if ( ! Idempotency::key_is_valid( $idempotency_key ) ) {
			return $this->invalid_param( $context, 'Idempotency-Key' );
		}

		$payload = $this->optional_json_object( $context );
		if ( $payload instanceof \WP_Error ) {
			return $payload;
		}

		$user_id      = (int) get_current_user_id();
		$request_hash = Idempotency::hash_request( array_merge( array( '__comment_id' => $comment_id ), $payload ) );
		$scope        = self::scope_for( $target );

		// Replay/conflict wins over body validation: a retry with a reused key
		// must surface WP_IDEMPOTENCY_CONFLICT instead of a field error.
		$existing = Idempotency::find( $user_id, $scope, $idempotency_key );
		if ( null !== $existing ) {
			return $this->replay_or_conflict( $context, $existing, $request_hash );
		}

		$unknown = $context->reject_unknown_fields( $payload, array() );
		if ( null !== $unknown ) {
			return $unknown;
		}

		$comment = $this->resolve_visible_comment( $context, $comment_id );
		if ( $comment instanceof \WP_Error ) {
			return $comment;
		}

		$current = $this->comment_status( $comment );
		$changed = $current !== $target;

		if ( $changed ) {
			$result = \wp_set_comment_status( $comment_id, $target );
			if ( \is_wp_error( $result ) || false === $result ) {
				return Error::make( 'WP_UPSTREAM_ERROR', $context->request_id(), array( 'comment_id' => $comment_id ) );
			}

			// Re-read: a transition that did not stick must never be reported as success.
			$comment = \get_comment( $comment_id );
			if ( ! is_object( $comment ) || ! isset( $comment->comment_ID ) || $this->comment_status( $comment ) !== $target ) {
				return Error::make( 'WP_UPSTREAM_ERROR', $context->request_id(), array( 'comment_id' => $comment_id ) );
			}
		}

		$body = array(
			'id'       => (int) $comment_id,
			'status'   => (string) $target,
			'changed'  => (bool) $changed,
			'date_gmt' => $this->now_gmt(),
		);

		$encoded = wp_json_encode( $body );
		if ( ! is_string( $encoded ) ) {
			return Error::make( 'WP_UPSTREAM_ERROR', $context->request_id(), array( 'comment_id' => $comment_id ) );
		}

		Idempotency::store( $user_id, $scope, $idempotency_key, $request_hash, 200, $encoded );

		return $this->success( $context, $body, 200 );
	}

	/**
	 * Return the stored response (replay) or a conflict error.
	 *
	 * @param Request_Context $context      Request context.
	 * @param array           $existing     Stored row.
	 * @param string          $request_hash Hash of the current request body.
	 * @return \WP_REST_Response|\WP_Error
	 */
	private function replay_or_conflict( Request_Context $context, array $existing, $request_hash ) {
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
	 * Decode an optional JSON object body (an empty body is treated as {}).
	 *
	 * @param Request_Context $context Request context.
	 * @return array|\WP_Error
	 */
	private function optional_json_object( Request_Context $context ) {
		if ( '' === trim( $context->body() ) ) {
			return array();
		}

		return $context->json_object();
	}

	/**
	 * Resolve the {id} path parameter without trusting query parameters.
	 *
	 * @param \WP_REST_Request $request REST request.
	 * @return int|null
	 */
	private function request_comment_id( $request ) {
		$url_params = method_exists( $request, 'get_url_params' ) ? $request->get_url_params() : array();
		$raw_id     = is_array( $url_params ) && array_key_exists( 'id', $url_params )
			? $url_params['id']
			: $request->get_param( 'id' );

		return self::parse_int( $raw_id );
	}

	/**
	 * Load a comment or return 404 (existence is never leaked).
	 *
	 * @param Request_Context $context    Request context.
	 * @param int             $comment_id Comment id.
	 * @return object|\WP_Error
	 */
	private function resolve_visible_comment( Request_Context $context, $comment_id ) {
		$comment = \get_comment( (int) $comment_id );

		if ( ! is_object( $comment ) || ! isset( $comment->comment_ID ) ) {
			return Error::make( 'WP_OBJECT_NOT_FOUND', $context->request_id(), array( 'comment_id' => (int) $comment_id ) );
		}

		return $comment;
	}

	/**
	 * Comment payload matching docs/api-reference.md 3.2.
	 *
	 * @param object $comment Comment object.
	 * @return array
	 */
	private function comment_payload( $comment ) {
		$comment_id = (int) $comment->comment_ID;
		$post_id    = isset( $comment->comment_post_ID ) ? (int) $comment->comment_post_ID : 0;

		$content   = isset( $comment->comment_content ) ? (string) $comment->comment_content : '';
		$truncated = false;
		if ( self::char_length( $content ) > WPBOT_COMMENT_MAX_CHARS ) {
			$content   = self::truncate_chars( $content, WPBOT_COMMENT_MAX_CHARS );
			$truncated = true;
		}

		return array(
			'id'                  => $comment_id,
			'post_id'             => $post_id,
			'post_title'          => $this->comment_post_title( $post_id ),
			'parent_id'           => isset( $comment->comment_parent ) ? (int) $comment->comment_parent : 0,
			'author_name'         => isset( $comment->comment_author ) ? (string) $comment->comment_author : '',
			'author_email_masked' => self::mask_email( isset( $comment->comment_author_email ) ? (string) $comment->comment_author_email : '' ),
			'content'             => $content,
			'content_truncated'   => (bool) $truncated,
			'status'              => $this->comment_status( $comment ),
			'link'                => $this->comment_link( $comment ),
			'date_gmt'            => $this->comment_date_gmt_iso( $comment ),
			'site_timezone'       => $this->timezone_name(),
		);
	}

	/**
	 * Normalised comment status (WP stores '1'/'0', spam and trash as strings).
	 *
	 * @param object $comment Comment object.
	 * @return string One of hold|approve|spam|trash.
	 */
	private function comment_status( $comment ) {
		$raw = isset( $comment->comment_approved ) ? (string) $comment->comment_approved : '';

		if ( '1' === $raw || 'approve' === $raw ) {
			return 'approve';
		}
		if ( 'spam' === $raw ) {
			return 'spam';
		}
		if ( 'trash' === $raw || 'post-trashed' === $raw ) {
			return 'trash';
		}

		return 'hold';
	}

	/**
	 * Title of the commented post.
	 *
	 * @param int $post_id Post id.
	 * @return string
	 */
	private function comment_post_title( $post_id ) {
		if ( $post_id < 1 || ! function_exists( 'get_the_title' ) ) {
			return '';
		}

		$title = \get_the_title( $post_id );

		return is_string( $title ) ? $title : '';
	}

	/**
	 * Permalink for a comment.
	 *
	 * @param object $comment Comment object.
	 * @return string
	 */
	private function comment_link( $comment ) {
		$link = \get_comment_link( $comment );

		return is_string( $link ) ? $link : '';
	}

	/**
	 * Mask an email address. The original address is never returned.
	 *
	 * @param string $email Raw email address.
	 * @return string
	 */
	private static function mask_email( $email ) {
		$email = trim( (string) $email );
		if ( '' === $email ) {
			return '';
		}

		$at = strpos( $email, '@' );
		if ( false === $at || 0 === $at ) {
			return '***';
		}

		$local  = substr( $email, 0, $at );
		$domain = substr( $email, $at + 1 );
		if ( '' === $domain ) {
			return '***';
		}

		$first = function_exists( 'mb_substr' ) ? mb_substr( $local, 0, 1, 'UTF-8' ) : substr( $local, 0, 1 );

		return $first . '***@' . $domain;
	}

	/**
	 * Format a comment date as UTC ISO-8601 with a trailing "Z".
	 *
	 * @param object $comment Comment object.
	 * @return string
	 */
	private function comment_date_gmt_iso( $comment ) {
		$gmt_value = isset( $comment->comment_date_gmt ) ? (string) $comment->comment_date_gmt : '';
		if ( '' !== $gmt_value && 0 !== strpos( $gmt_value, '0000-00-00' ) ) {
			$timestamp = strtotime( $gmt_value . ' UTC' );
			if ( false !== $timestamp ) {
				return gmdate( 'Y-m-d\TH:i:s\Z', $timestamp );
			}
		}

		$local_value = isset( $comment->comment_date ) ? (string) $comment->comment_date : '';
		if ( '' !== $local_value && 0 !== strpos( $local_value, '0000-00-00' ) ) {
			try {
				$timezone = function_exists( 'wp_timezone' ) ? \wp_timezone() : new \DateTimeZone( 'UTC' );
				$datetime = \DateTimeImmutable::createFromFormat( 'Y-m-d H:i:s', $local_value, $timezone );
				if ( $datetime instanceof \DateTimeImmutable ) {
					return $datetime->setTimezone( new \DateTimeZone( 'UTC' ) )->format( 'Y-m-d\TH:i:s\Z' );
				}
			} catch ( \Exception $exception ) {
				// Fall through to "now" below; timestamps stay parseable.
			}
		}

		return $this->now_gmt();
	}
}
