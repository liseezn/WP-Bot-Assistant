<?php
/**
 * GET /wp-json/wpbot/v1/events: outbound event polling for the Relay.
 *
 * V1.0 only derives two event types from existing WordPress data:
 * `comment.pending` and `post.updated`. Other documented types stay
 * unimplemented until a later version.
 *
 * @package WPBot\Assistant
 */

namespace WPBot\Assistant\Rest;

use WPBot\Assistant\Error;
use WPBot\Assistant\Request_Context;

defined( 'ABSPATH' ) || exit;

/**
 * Polling endpoint that merges pending comments and modified posts.
 */
final class Events_Controller extends Rest_Controller {

	/**
	 * Event types implemented in V1.0.
	 *
	 * @var string[]
	 */
	private const EVENT_TYPES = array( 'comment.pending', 'post.updated' );

	/**
	 * Register GET /events.
	 *
	 * @return void
	 */
	public function register_routes() {
		$this->register_route( '/events', 'GET', array( $this, 'get_events' ), array( $this, 'permission_events' ) );
	}

	/**
	 * Permission callback: any user who can moderate comments or edit posts.
	 *
	 * @param \WP_REST_Request $request REST request.
	 * @return bool|\WP_Error
	 */
	public function permission_events( $request ) {
		$context = Request_Context::from_request( $request );

		if ( ! is_user_logged_in() ) {
			return Error::make( 'WP_AUTH_FAILED', $context->request_id() );
		}

		if ( ! current_user_can( 'edit_posts' ) && ! current_user_can( 'moderate_comments' ) ) {
			return Error::make( 'WP_CAPABILITY_DENIED', $context->request_id(), array( 'capability' => 'edit_posts' ) );
		}

		return $this->check_rate_limit( $request );
	}

	/**
	 * Handle GET /events.
	 *
	 * @param \WP_REST_Request $request REST request.
	 * @return \WP_REST_Response|\WP_Error
	 */
	public function get_events( $request ) {
		$context = Request_Context::from_request( $request );

		$window_start = time() - (int) WPBOT_EVENTS_LOOKBACK_SECONDS;

		$since_ts = $window_start;
		$raw      = $request->get_param( 'since' );
		if ( null !== $raw ) {
			if ( ! is_string( $raw ) || '' === $raw ) {
				return $this->invalid_param( $context, 'since' );
			}

			$parsed = self::parse_utc_iso( $raw );
			if ( null === $parsed ) {
				return $this->invalid_param( $context, 'since' );
			}

			$since_ts = $parsed;
		}

		// The lookback window is a hard floor: an older cursor is clamped so
		// next_since can never move backwards out of the retention window.
		$since_ts      = max( $since_ts, $window_start );
		$since_iso     = gmdate( 'Y-m-d\TH:i:s\Z', (int) $since_ts );
		$since_mysql   = gmdate( 'Y-m-d H:i:s', (int) $since_ts );

		$limit = (int) WPBOT_EVENTS_DEFAULT_LIMIT;
		$raw   = $request->get_param( 'limit' );
		if ( null !== $raw ) {
			$parsed = self::parse_int( $raw );
			if ( null === $parsed || $parsed < 1 || $parsed > WPBOT_EVENTS_MAX_LIMIT ) {
				return $this->invalid_param( $context, 'limit', WPBOT_EVENTS_MAX_LIMIT );
			}
			$limit = $parsed;
		}

		$types = $this->requested_types( $context, $request->get_param( 'types' ) );
		if ( $types instanceof \WP_Error ) {
			return $types;
		}

		$events = array();

		if ( in_array( 'comment.pending', $types, true ) && current_user_can( 'moderate_comments' ) ) {
			$events = array_merge( $events, $this->pending_comment_events( $since_mysql, $limit ) );
		}

		if ( in_array( 'post.updated', $types, true ) && current_user_can( 'edit_posts' ) ) {
			$events = array_merge( $events, $this->updated_post_events( $since_mysql, $limit ) );
		}

		usort( $events, array( $this, 'compare_events' ) );

		if ( count( $events ) > $limit ) {
			$events = array_slice( $events, 0, $limit );
		}

		$next_since = $since_iso;
		if ( ! empty( $events ) ) {
			$last       = $events[ count( $events ) - 1 ];
			$next_since = (string) $last['occurred_at'];
		}

		return $this->success(
			$context,
			array(
				'items'      => array_values( $events ),
				'next_since' => $next_since,
			)
		);
	}

	/**
	 * Parse and validate the `types` query parameter.
	 *
	 * @param Request_Context $context Request context.
	 * @param mixed           $raw     Raw parameter.
	 * @return string[]|\WP_Error
	 */
	private function requested_types( Request_Context $context, $raw ) {
		if ( null === $raw || '' === $raw ) {
			return self::EVENT_TYPES;
		}

		if ( ! is_string( $raw ) ) {
			return $this->invalid_param( $context, 'types' );
		}

		$tokens = array();
		foreach ( explode( ',', $raw ) as $token ) {
			$token = trim( $token );
			if ( '' === $token ) {
				continue;
			}
			if ( ! in_array( $token, self::EVENT_TYPES, true ) ) {
				return $this->invalid_param( $context, 'types' );
			}
			$tokens[] = $token;
		}

		if ( empty( $tokens ) ) {
			return self::EVENT_TYPES;
		}

		return array_values( array_unique( $tokens ) );
	}

	/**
	 * Build `comment.pending` events.
	 *
	 * @param string $since_mysql Lower bound in MySQL GMT format (exclusive).
	 * @param int    $limit       Maximum events to fetch.
	 * @return array
	 */
	private function pending_comment_events( $since_mysql, $limit ) {
		$comments = \get_comments(
			array(
				'status'                    => 'hold',
				'date_query'                => array(
					array(
						'column'    => 'comment_date_gmt',
						'after'     => $since_mysql,
						'inclusive' => false,
					),
				),
				'orderby'                   => 'comment_date_gmt',
				'order'                     => 'ASC',
				'number'                    => (int) $limit,
				'no_found_rows'             => true,
				'update_comment_meta_cache' => false,
				'update_comment_post_cache' => false,
			)
		);

		if ( ! is_array( $comments ) ) {
			return array();
		}

		$events = array();
		foreach ( $comments as $comment ) {
			if ( ! is_object( $comment ) || ! isset( $comment->comment_ID ) ) {
				continue;
			}

			$occurred_at = self::mysql_gmt_to_iso( isset( $comment->comment_date_gmt ) ? (string) $comment->comment_date_gmt : '' );
			if ( '' === $occurred_at ) {
				continue;
			}

			$comment_id = (int) $comment->comment_ID;
			$post_id    = isset( $comment->comment_post_ID ) ? (int) $comment->comment_post_ID : 0;
			$author     = isset( $comment->comment_author ) ? trim( (string) $comment->comment_author ) : '';
			if ( '' === $author ) {
				$author = '匿名访客';
			}

			$events[] = array(
				'event_id'    => self::event_id( 'comment.pending', $comment_id, $occurred_at ),
				'type'        => 'comment.pending',
				'object'      => array(
					'type'    => 'comment',
					'id'      => $comment_id,
					'post_id' => $post_id,
				),
				'summary'     => self::truncate_chars( '新评论待审核：' . $author, 200 ),
				'occurred_at' => $occurred_at,
			);
		}

		return $events;
	}

	/**
	 * Build `post.updated` events for posts the current user may edit.
	 *
	 * @param string $since_mysql Lower bound in MySQL GMT format (exclusive).
	 * @param int    $limit       Maximum events to fetch.
	 * @return array
	 */
	private function updated_post_events( $since_mysql, $limit ) {
		$posts = \get_posts(
			array(
				'post_type'      => 'post',
				'post_status'    => 'any',
				// SQL-level scoping; the per-object edit_post check below is defence in depth.
				'perm'           => 'editable',
				'date_query'     => array(
					array(
						'column'    => 'post_modified_gmt',
						'after'     => $since_mysql,
						'inclusive' => false,
					),
				),
				'orderby'        => 'modified',
				'order'          => 'ASC',
				'posts_per_page' => (int) $limit,
				'no_found_rows'  => true,
				'suppress_filters' => true,
				'ignore_sticky_posts' => true,
			)
		);

		if ( ! is_array( $posts ) ) {
			return array();
		}

		$events = array();
		foreach ( $posts as $post ) {
			if ( ! is_object( $post ) || ! isset( $post->ID ) ) {
				continue;
			}

			$post_id = (int) $post->ID;
			if ( ! current_user_can( 'edit_post', $post_id ) ) {
				continue;
			}

			$occurred_at = self::mysql_gmt_to_iso( isset( $post->post_modified_gmt ) ? (string) $post->post_modified_gmt : '' );
			if ( '' === $occurred_at ) {
				continue;
			}

			$title = function_exists( 'get_the_title' ) ? \get_the_title( $post ) : '';
			$title = is_string( $title ) ? trim( $title ) : '';

			$events[] = array(
				'event_id'    => self::event_id( 'post.updated', $post_id, $occurred_at ),
				'type'        => 'post.updated',
				'object'      => array(
					'type' => 'post',
					'id'   => $post_id,
				),
				'summary'     => self::truncate_chars( $title, (int) WPBOT_EVENTS_SUMMARY_MAX_CHARS ),
				'occurred_at' => $occurred_at,
			);
		}

		return $events;
	}

	/**
	 * Stable ascending ordering: occurred_at, then type, then object id.
	 *
	 * @param array $left  Event.
	 * @param array $right Event.
	 * @return int
	 */
	private function compare_events( array $left, array $right ) {
		$comparison = strcmp( (string) $left['occurred_at'], (string) $right['occurred_at'] );
		if ( 0 !== $comparison ) {
			return $comparison;
		}

		$comparison = strcmp( (string) $left['type'], (string) $right['type'] );
		if ( 0 !== $comparison ) {
			return $comparison;
		}

		return (int) $left['object']['id'] <=> (int) $right['object']['id'];
	}

	/**
	 * Stable event id: `evt_` + first 32 hex chars of sha1(type|object_id|occurred_at).
	 *
	 * @param string $type        Event type.
	 * @param int    $object_id   Object id.
	 * @param string $occurred_at ISO-8601 UTC timestamp.
	 * @return string
	 */
	private static function event_id( $type, $object_id, $occurred_at ) {
		return 'evt_' . substr( sha1( (string) $type . '|' . (int) $object_id . '|' . (string) $occurred_at ), 0, 32 );
	}

	/**
	 * Convert a MySQL GMT datetime to ISO-8601 UTC. Returns "" when unparseable.
	 *
	 * @param string $value MySQL GMT datetime.
	 * @return string
	 */
	private static function mysql_gmt_to_iso( $value ) {
		$value = trim( (string) $value );
		if ( '' === $value || 0 === strpos( $value, '0000-00-00' ) ) {
			return '';
		}

		$timestamp = strtotime( $value . ' UTC' );
		if ( false === $timestamp ) {
			return '';
		}

		return gmdate( 'Y-m-d\TH:i:s\Z', $timestamp );
	}

	/**
	 * Parse a strict ISO-8601 UTC timestamp ending in "Z".
	 *
	 * @param string $value Raw value.
	 * @return int|null Unix timestamp, or null when the value is not valid.
	 */
	private static function parse_utc_iso( $value ) {
		if ( ! is_string( $value ) || 1 !== preg_match( '/^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}Z\z/', $value ) ) {
			return null;
		}

		$datetime = \DateTimeImmutable::createFromFormat( 'Y-m-d\TH:i:s\Z', $value, new \DateTimeZone( 'UTC' ) );
		if ( ! $datetime instanceof \DateTimeImmutable ) {
			return null;
		}

		$errors = \DateTimeImmutable::getLastErrors();
		if ( is_array( $errors ) && ( $errors['warning_count'] > 0 || $errors['error_count'] > 0 ) ) {
			return null;
		}

		return $datetime->getTimestamp();
	}
}
