<?php
/**
 * /wp-json/wpbot/v1/posts endpoints (list, detail, create draft, update, publish, trash).
 *
 * @package WPBot\Assistant
 */

namespace WPBot\Assistant\Rest;

use WPBot\Assistant\Capabilities;
use WPBot\Assistant\Error;
use WPBot\Assistant\Idempotency;
use WPBot\Assistant\Request_Context;

defined( 'ABSPATH' ) || exit;

/**
 * Post collection/detail endpoints plus the draft creation endpoint.
 */
final class Posts_Controller extends Rest_Controller {

	/**
	 * Statuses accepted by GET /posts.
	 *
	 * @var string[]
	 */
	private const LIST_STATUSES = array( 'draft', 'pending', 'publish', 'private', 'future', 'trash', 'any' );

	/**
	 * Query parameters owned by GET /posts.
	 *
	 * @var string[]
	 */
	private const LIST_PARAMS = array( 'type', 'status', 'search', 'page', 'per_page', 'orderby', 'order', 'author' );

	/**
	 * WordPress core / infrastructure query parameters that are harmless and
	 * therefore tolerated even though the plugin does not use them.
	 *
	 * @var string[]
	 */
	private const CORE_QUERY_PARAMS = array( '_fields', '_locale', '_envelope', '_method', '_', 'rest_route', '_wpnonce' );

	/**
	 * Fields accepted by POST /posts.
	 *
	 * @var string[]
	 */
	private const CREATE_FIELDS = array( 'type', 'title', 'content', 'excerpt', 'slug', 'status', 'content_format', 'categories', 'tags', 'source' );

	/**
	 * Fields accepted by POST /posts/{id}/publish.
	 *
	 * @var string[]
	 */
	private const PUBLISH_FIELDS = array( 'status', 'date_gmt' );

	/**
	 * 允许的插图字段。
	 *
	 * @var string[]
	 */
	private const IMAGE_FIELDS = array( 'media_id', 'url', 'alt', 'caption' );

	/**
	 * 允许写入的 SEO 字段。
	 *
	 * @var string[]
	 */
	private const SEO_FIELDS = array( 'seo_title', 'seo_description', 'focus_keyword' );

	/**
	 * Statuses accepted by POST /posts/{id}/publish.
	 *
	 * @var string[]
	 */
	private const PUBLISH_STATUSES = array( 'publish', 'future' );

	/**
	 * Fields accepted by POST /posts/{id}/trash.
	 *
	 * @var string[]
	 */
	private const TRASH_FIELDS = array( 'force_delete' );

	/**
	 * Fields accepted by PATCH /posts/{id}.
	 *
	 * `type` is intentionally absent: the post type cannot be changed.
	 *
	 * @var string[]
	 */
	private const UPDATE_FIELDS = array( 'title', 'content', 'excerpt', 'slug', 'content_format', 'categories', 'tags', 'status' );

	/**
	 * Statuses a content update may request (drafts only; publishing has its own endpoint).
	 *
	 * @var string[]
	 */
	private const UPDATE_STATUSES = array( 'draft', 'pending' );

	/**
	 * Statuses that make a post public; requesting them here is a status transition.
	 *
	 * @var string[]
	 */
	private const UPDATE_PUBLIC_STATUSES = array( 'publish', 'future', 'private' );

	/**
	 * Minimum lead time (in seconds) for a scheduled publication date.
	 */
	private const SCHEDULE_MIN_LEAD_SECONDS = 60;

	/**
	 * Register the posts routes.
	 *
	 * @return void
	 */
	public function register_routes() {
		$this->register_route( '/posts', 'GET', array( $this, 'get_posts' ), array( $this, 'permission_edit_posts' ) );
		$this->register_route( '/posts', 'POST', array( $this, 'create_post' ), array( $this, 'permission_edit_posts' ) );
		$this->register_route( '/posts/(?P<id>\d+)', 'GET', array( $this, 'get_post' ), array( $this, 'permission_edit_posts' ) );
		$this->register_route( '/posts/(?P<id>\d+)', 'PATCH', array( $this, 'update_post' ), array( $this, 'permission_edit_post' ) );
		$this->register_route( '/posts/(?P<id>\d+)/publish', 'POST', array( $this, 'publish_post' ), array( $this, 'permission_publish_posts' ) );
		$this->register_route( '/posts/(?P<id>\d+)/trash', 'POST', array( $this, 'trash_post' ), array( $this, 'permission_trash_post' ) );
		$this->register_route( '/posts/(?P<id>\d+)/seo', 'POST', array( $this, 'set_seo' ), array( $this, 'permission_edit_post' ) );
		$this->register_route( '/posts/(?P<id>\d+)/image', 'POST', array( $this, 'attach_image' ), array( $this, 'permission_edit_post' ) );
	}

	/**
	 * Handle GET /posts.
	 *
	 * @param \WP_REST_Request $request REST request.
	 * @return \WP_REST_Response|\WP_Error
	 */
	public function get_posts( $request ) {
		$context = Request_Context::from_request( $request );

		$query_params = method_exists( $request, 'get_query_params' ) ? $request->get_query_params() : array();
		if ( ! is_array( $query_params ) ) {
			$query_params = array();
		}

		$unknown = $context->reject_unknown_query_params( $query_params, self::LIST_PARAMS, self::CORE_QUERY_PARAMS );
		if ( null !== $unknown ) {
			return $unknown;
		}

		$type = 'post';
		$raw  = $request->get_param( 'type' );
		if ( null !== $raw ) {
			if ( ! is_string( $raw ) || '' === $raw ) {
				return $this->invalid_param( $context, 'type' );
			}
			if ( self::char_length( $raw ) > WPBOT_POST_TYPE_MAX_CHARS ) {
				return $this->invalid_param( $context, 'type', WPBOT_POST_TYPE_MAX_CHARS );
			}
			$type = $raw;
		}

		$post_type = Capabilities::post_type( $type );
		if ( null === $post_type ) {
			return $this->invalid_param( $context, 'type' );
		}
		if ( ! Capabilities::is_supported_post_type( $post_type ) ) {
			return Error::make( 'WP_NOT_SUPPORTED', $context->request_id(), array( 'field' => 'type' ) );
		}

		$type_capability = Capabilities::create_capability( $post_type );
		if ( ! current_user_can( $type_capability ) ) {
			return Error::make( 'WP_CAPABILITY_DENIED', $context->request_id(), array( 'capability' => $type_capability ) );
		}

		$status = 'any';
		$raw    = $request->get_param( 'status' );
		if ( null !== $raw ) {
			if ( ! is_string( $raw ) || ! in_array( $raw, self::LIST_STATUSES, true ) ) {
				return $this->invalid_param( $context, 'status' );
			}
			$status = $raw;
		}

		$search = null;
		$raw    = $request->get_param( 'search' );
		if ( null !== $raw ) {
			if ( ! is_string( $raw ) ) {
				return $this->invalid_param( $context, 'search' );
			}
			if ( self::char_length( $raw ) > WPBOT_SEARCH_MAX_CHARS ) {
				return $this->invalid_param( $context, 'search', WPBOT_SEARCH_MAX_CHARS );
			}
			$search = sanitize_text_field( $raw );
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

		$orderby = 'date';
		$raw     = $request->get_param( 'orderby' );
		if ( null !== $raw ) {
			if ( ! is_string( $raw ) || ! in_array( $raw, array( 'date', 'modified', 'id' ), true ) ) {
				return $this->invalid_param( $context, 'orderby' );
			}
			$orderby = $raw;
		}

		$order = 'desc';
		$raw   = $request->get_param( 'order' );
		if ( null !== $raw ) {
			if ( ! is_string( $raw ) || ! in_array( $raw, array( 'asc', 'desc' ), true ) ) {
				return $this->invalid_param( $context, 'order' );
			}
			$order = $raw;
		}

		$author = null;
		$raw    = $request->get_param( 'author' );
		if ( null !== $raw ) {
			$parsed = self::parse_int( $raw );
			if ( null === $parsed || $parsed < 1 ) {
				return $this->invalid_param( $context, 'author' );
			}
			$author = $parsed;
		}

		$edit_others_capability = Capabilities::edit_others_capability( $post_type );
		$can_edit_others        = current_user_can( $edit_others_capability );
		if ( null !== $author ) {
			if ( ! $can_edit_others && (int) $author !== (int) get_current_user_id() ) {
				return Error::make( 'WP_CAPABILITY_DENIED', $context->request_id(), array( 'capability' => $edit_others_capability ) );
			}
		} elseif ( ! $can_edit_others ) {
			$author = (int) get_current_user_id();
		}

		$orderby_map = array(
			'date'     => 'date',
			'modified' => 'modified',
			'id'       => 'ID',
		);

		$query_args = array(
			'post_type'           => $type,
			'post_status'         => $status,
			'paged'               => $page,
			'posts_per_page'      => $per_page,
			'orderby'             => $orderby_map[ $orderby ],
			'order'               => 'asc' === $order ? 'ASC' : 'DESC',
			'ignore_sticky_posts' => true,
			'no_found_rows'       => false,
			// Let WP_Query restrict "editable" objects at SQL level so totals stay correct.
			'perm'                => 'editable',
		);

		if ( null !== $search && '' !== $search ) {
			$query_args['s'] = $search;
		}
		if ( null !== $author ) {
			$query_args['author'] = (int) $author;
		}

		$query = new \WP_Query( $query_args );
		$posts = isset( $query->posts ) && is_array( $query->posts ) ? $query->posts : array();

		$edit_capability = Capabilities::edit_capability( $post_type );
		$items           = array();
		foreach ( $posts as $post ) {
			if ( ! is_object( $post ) || ! isset( $post->ID ) ) {
				continue;
			}
			// Defence in depth: never list an object the user cannot edit.
			if ( ! current_user_can( $edit_capability, (int) $post->ID ) ) {
				continue;
			}
			$items[] = $this->post_summary( $post );
		}

		$total      = isset( $query->found_posts ) ? (int) $query->found_posts : count( $items );
		$total_page = isset( $query->max_num_pages ) ? (int) $query->max_num_pages : 0;

		return $this->success(
			$context,
			array(
				'items'      => array_values( $items ),
				'pagination' => array(
					'page'        => (int) $page,
					'per_page'    => (int) $per_page,
					'total'       => $total,
					'total_pages' => $total_page,
				),
			)
		);
	}

	/**
	 * Handle GET /posts/{id}.
	 *
	 * @param \WP_REST_Request $request REST request.
	 * @return \WP_REST_Response|\WP_Error
	 */
	public function get_post( $request ) {
		$context    = Request_Context::from_request( $request );
		$url_params = method_exists( $request, 'get_url_params' ) ? $request->get_url_params() : array();
		$raw_id     = is_array( $url_params ) && array_key_exists( 'id', $url_params )
			? $url_params['id']
			: $request->get_param( 'id' );
		$post_id    = self::parse_int( $raw_id );

		if ( null === $post_id || $post_id < 1 ) {
			return $this->invalid_param( $context, 'id' );
		}

		$post = \get_post( $post_id );
		if ( ! is_object( $post ) || ! isset( $post->ID ) ) {
			return Error::make( 'WP_OBJECT_NOT_FOUND', $context->request_id(), array( 'post_id' => $post_id ) );
		}

		$post_type = Capabilities::post_type( (string) $post->post_type );
		$edit_cap  = null === $post_type ? 'edit_post' : Capabilities::edit_capability( $post_type );

		// Invisible objects return 404 so existence is never leaked.
		if ( ! current_user_can( $edit_cap, (int) $post->ID ) ) {
			return Error::make( 'WP_OBJECT_NOT_FOUND', $context->request_id(), array( 'post_id' => $post_id ) );
		}

		if ( ! Capabilities::is_supported_post_type( $post_type ) ) {
			return Error::make( 'WP_NOT_SUPPORTED', $context->request_id(), array( 'field' => 'type' ) );
		}

		return $this->success( $context, $this->post_detail( $post ) );
	}

	/**
	 * Handle POST /posts (draft / pending only, idempotent).
	 *
	 * @param \WP_REST_Request $request REST request.
	 * @return \WP_REST_Response|\WP_Error
	 */
	public function create_post( $request ) {
		$context = Request_Context::from_request( $request );

		$size_error = $context->assert_body_size();
		if ( null !== $size_error ) {
			return $size_error;
		}

		$idempotency_key = $context->header( 'Idempotency-Key' );
		if ( ! Idempotency::key_is_valid( $idempotency_key ) ) {
			return $this->invalid_param( $context, 'Idempotency-Key' );
		}

		$payload = $context->json_object();
		if ( $payload instanceof \WP_Error ) {
			return $payload;
		}

		$unknown = $context->reject_unknown_fields( $payload, self::CREATE_FIELDS );
		if ( null !== $unknown ) {
			return $unknown;
		}

		$user_id      = (int) get_current_user_id();
		$request_hash = Idempotency::hash_request( $payload );

		$existing = Idempotency::find( $user_id, Idempotency::SCOPE_POSTS_CREATE, $idempotency_key );
		if ( null !== $existing ) {
			return $this->replay_or_conflict( $context, $existing, $request_hash );
		}

		$validated = $this->validate_create_payload( $context, $payload );
		if ( $validated instanceof \WP_Error ) {
			return $validated;
		}

		$result = \wp_insert_post( $validated['postarr'], true );
		if ( \is_wp_error( $result ) ) {
			return Error::make( 'WP_UPSTREAM_ERROR', $context->request_id() );
		}

		$post_id = (int) $result;
		if ( $post_id < 1 ) {
			return Error::make( 'WP_UPSTREAM_ERROR', $context->request_id() );
		}

		if ( ! empty( $validated['categories'] ) ) {
			\wp_set_object_terms( $post_id, $validated['categories'], 'category', false );
		}
		if ( ! empty( $validated['tags'] ) ) {
			\wp_set_object_terms( $post_id, $validated['tags'], 'post_tag', false );
		}
		// 来源标记：微信 Bot 创建的说说在「日期/阅读量」区域显示，而不是塞进正文。
		if ( isset( $payload['source'] ) && 'wechat' === (string) $payload['source'] && function_exists( 'update_post_meta' ) ) {
			\update_post_meta( $post_id, '_wpbot_attribution', '来自微信BOT' );
		}

		$post = \get_post( $post_id );
		if ( ! is_object( $post ) || ! isset( $post->ID ) ) {
			return Error::make( 'WP_UPSTREAM_ERROR', $context->request_id() );
		}

		$body    = $this->post_detail( $post, $validated['content_format'] );
		$encoded = wp_json_encode( $body );
		if ( ! is_string( $encoded ) ) {
			return Error::make( 'WP_UPSTREAM_ERROR', $context->request_id() );
		}

		// Store the first response so a retry is replayed instead of re-executed.
		Idempotency::store( $user_id, Idempotency::SCOPE_POSTS_CREATE, $idempotency_key, $request_hash, 201, $encoded );

		return $this->success( $context, $body, 201 );
	}

	/**
	 * Permission callback for POST /posts/{id}/publish.
	 *
	 * Publishing is a high-risk action: the Relay must finish its server-side
	 * confirmation before calling this endpoint. The plugin only performs the
	 * final WordPress capability check.
	 *
	 * @param \WP_REST_Request $request REST request.
	 * @return bool|\WP_Error
	 */
	public function permission_publish_posts( $request ) {
		$context = Request_Context::from_request( $request );

		if ( ! is_user_logged_in() ) {
			return Error::make( 'WP_AUTH_FAILED', $context->request_id() );
		}

		// 先做不依赖对象的发布能力预检：无权用户不应通过 404/403 的差异探测对象是否存在。
		// 文章与页面分别对应 publish_posts / publish_pages，任一具备即可进入后续对象级校验。
		if ( ! current_user_can( 'publish_posts' ) && ! current_user_can( 'publish_pages' ) ) {
			return Error::make( 'WP_CAPABILITY_DENIED', $context->request_id(), array( 'capability' => 'publish_posts' ) );
		}

		$post = $this->resolve_visible_post( $context, $request );
		if ( $post instanceof \WP_Error ) {
			return $post;
		}

		// 再按目标 post type 解析真实发布能力（页面是 publish_pages），做对象级复核。
		$capability = $this->publish_capability( Capabilities::post_type( (string) $post->post_type ) );
		if ( ! current_user_can( $capability, (int) $post->ID ) ) {
			return Error::make( 'WP_CAPABILITY_DENIED', $context->request_id(), array( 'capability' => $capability ) );
		}

		return $this->check_rate_limit( $request );
	}

	/**
	 * Permission callback for PATCH /posts/{id}.
	 *
	 * Requires an authenticated user who can edit the target object. Invisible
	 * objects return 404 so their existence is never leaked, matching
	 * GET /posts/{id} and the trash endpoint.
	 *
	 * @param \WP_REST_Request $request REST request.
	 * @return bool|\WP_Error
	 */
	public function permission_edit_post( $request ) {
		$context = Request_Context::from_request( $request );

		if ( ! is_user_logged_in() ) {
			return Error::make( 'WP_AUTH_FAILED', $context->request_id() );
		}

		$post = $this->resolve_visible_post( $context, $request );
		if ( $post instanceof \WP_Error ) {
			return $post;
		}

		$post_type = Capabilities::post_type( (string) $post->post_type );
		if ( ! Capabilities::is_supported_post_type( $post_type ) ) {
			return Error::make( 'WP_NOT_SUPPORTED', $context->request_id(), array( 'field' => 'type' ) );
		}

		return $this->check_rate_limit( $request );
	}

	/**
	 * Permission callback for POST /posts/{id}/trash.
	 *
	 * Resolves the delete capability from the target post type (articles use
	 * delete_post, pages delete_page). Missing or invisible objects return 404
	 * so their existence is never leaked.
	 *
	 * @param \WP_REST_Request $request REST request.
	 * @return bool|\WP_Error
	 */
	public function permission_trash_post( $request ) {
		$context = Request_Context::from_request( $request );

		if ( ! is_user_logged_in() ) {
			return Error::make( 'WP_AUTH_FAILED', $context->request_id() );
		}

		$post = $this->resolve_visible_post( $context, $request );
		if ( $post instanceof \WP_Error ) {
			return $post;
		}

		$capability = $this->delete_capability( Capabilities::post_type( (string) $post->post_type ) );
		if ( ! current_user_can( $capability, (int) $post->ID ) ) {
			return Error::make( 'WP_CAPABILITY_DENIED', $context->request_id(), array( 'capability' => $capability ) );
		}

		return $this->check_rate_limit( $request );
	}

	/**
	 * Handle POST /posts/{id}/publish (publish or schedule, idempotent).
	 *
	 * @param \WP_REST_Request $request REST request.
	 * @return \WP_REST_Response|\WP_Error
	 */
	public function publish_post( $request ) {
		$context = Request_Context::from_request( $request );

		$post_id = $this->request_post_id( $request );
		if ( null === $post_id || $post_id < 1 ) {
			return $this->invalid_param( $context, 'id' );
		}

		$size_error = $context->assert_body_size();
		if ( null !== $size_error ) {
			return $size_error;
		}

		$idempotency_key = $context->header( 'Idempotency-Key' );
		if ( ! Idempotency::key_is_valid( $idempotency_key ) ) {
			return $this->invalid_param( $context, 'Idempotency-Key' );
		}

		$payload = $context->json_object();
		if ( $payload instanceof \WP_Error ) {
			return $payload;
		}

		$unknown = $context->reject_unknown_fields( $payload, self::PUBLISH_FIELDS );
		if ( null !== $unknown ) {
			return $unknown;
		}

		$user_id      = (int) get_current_user_id();
		$request_hash = Idempotency::hash_request( array_merge( array( '__post_id' => $post_id ), $payload ) );

		$existing = Idempotency::find( $user_id, Idempotency::SCOPE_POSTS_PUBLISH, $idempotency_key );
		if ( null !== $existing ) {
			return $this->replay_or_conflict( $context, $existing, $request_hash );
		}

		$validated = $this->validate_publish_payload( $context, $payload );
		if ( $validated instanceof \WP_Error ) {
			return $validated;
		}

		$post = $this->resolve_visible_post( $context, $request );
		if ( $post instanceof \WP_Error ) {
			return $post;
		}

		if ( 'trash' === (string) $post->post_status ) {
			return Error::make( 'WP_INVALID_STATUS_TRANSITION', $context->request_id(), array( 'post_id' => $post_id ) );
		}

		$lock_owner = $this->post_lock_owner( $post_id );
		if ( ! empty( $lock_owner ) ) {
			return Error::make( 'WP_POST_LOCKED', $context->request_id(), array( 'post_id' => $post_id ) );
		}

		$update = array(
			'ID'          => $post_id,
			'post_status' => $validated['status'],
		);
		if ( null !== $validated['post_date_gmt'] ) {
			// Never touch the site timezone: post_date_gmt is authoritative and the
			// local date is derived from it so wp_update_post does not keep a stale one.
			$update['post_date_gmt'] = $validated['post_date_gmt'];
			$local_date              = \get_date_from_gmt( $validated['post_date_gmt'] );
			if ( is_string( $local_date ) && '' !== $local_date ) {
				$update['post_date'] = $local_date;
			}
		}

		$result = $this->guard_wp_call( $context, function () use ( $update ) {
			return \wp_update_post( $update, true );
		} );
		if ( $result instanceof \WP_Error ) {
			return $result;
		}
		if ( \is_wp_error( $result ) || (int) $result < 1 ) {
			return Error::make( 'WP_UPSTREAM_ERROR', $context->request_id(), array( 'post_id' => $post_id ) );
		}

		// Re-read the post: a transition that did not stick must never be reported as success.
		$updated = \get_post( $post_id );
		if ( ! is_object( $updated ) || (string) $updated->post_status !== $validated['status'] ) {
			return Error::make( 'WP_UPSTREAM_ERROR', $context->request_id(), array( 'post_id' => $post_id ) );
		}

		$body    = $this->post_detail( $updated );
		$encoded = wp_json_encode( $body );
		if ( ! is_string( $encoded ) ) {
			return Error::make( 'WP_UPSTREAM_ERROR', $context->request_id(), array( 'post_id' => $post_id ) );
		}

		Idempotency::store( $user_id, Idempotency::SCOPE_POSTS_PUBLISH, $idempotency_key, $request_hash, 200, $encoded );

		return $this->success( $context, $body, 200 );
	}

	/**
	 * Handle POST /posts/{id}/image：把图片（媒体 ID 或 URL）插入文章正文末尾。
	 *
	 * @param \WP_REST_Request $request REST request.
	 * @return \WP_REST_Response|\WP_Error
	 */
	public function attach_image( $request ) {
		$context = Request_Context::from_request( $request );

		$post_id = $this->request_post_id( $request );
		if ( null === $post_id || $post_id < 1 ) {
			return $this->invalid_param( $context, 'id' );
		}
		$size_error = $context->assert_body_size();
		if ( null !== $size_error ) {
			return $size_error;
		}
		$payload = $context->json_object();
		if ( $payload instanceof \WP_Error ) {
			return $payload;
		}
		$unknown = $context->reject_unknown_fields( $payload, self::IMAGE_FIELDS );
		if ( null !== $unknown ) {
			return $unknown;
		}
		$post = $this->resolve_visible_post( $context, $request );
		if ( $post instanceof \WP_Error ) {
			return $post;
		}

		$media_id = isset( $payload['media_id'] ) ? (int) $payload['media_id'] : 0;
		$url      = isset( $payload['url'] ) ? (string) $payload['url'] : '';
		if ( $media_id > 0 ) {
			$resolved = function_exists( 'wp_get_attachment_url' ) ? (string) \wp_get_attachment_url( $media_id ) : '';
			if ( '' === $resolved ) {
				return Error::make( 'WP_OBJECT_NOT_FOUND', $context->request_id(), array( 'media_id' => $media_id ) );
			}
			$url = $resolved;
		}
		$url = $this->safe_image_url( $context, $url );
		if ( $url instanceof \WP_Error ) {
			return $url;
		}

		$alt     = isset( $payload['alt'] ) ? self::strip_control_characters( (string) $payload['alt'] ) : '';
		$caption = isset( $payload['caption'] ) ? self::strip_control_characters( (string) $payload['caption'] ) : '';
		$figure  = '<figure class="wp-block-image"><img src="' . esc_url( $url ) . '" alt="' . esc_attr( $alt ) . '"/>';
		if ( '' !== $caption ) {
			$figure .= '<figcaption>' . esc_html( $caption ) . '</figcaption>';
		}
		$figure .= '</figure>';

		$content = isset( $post->post_content ) ? (string) $post->post_content : '';
		$content = '' === trim( $content ) ? $figure : $content . "\n" . $figure;

		$result = $this->guard_wp_call( $context, function () use ( $post_id, $content ) {
			return \wp_update_post( array( 'ID' => $post_id, 'post_content' => $content ), true );
		} );
		if ( $result instanceof \WP_Error ) {
			return $result;
		}
		if ( \is_wp_error( $result ) || (int) $result < 1 ) {
			return Error::make( 'WP_UPSTREAM_ERROR', $context->request_id(), array( 'post_id' => $post_id ) );
		}
		$updated = \get_post( $post_id );
		if ( ! is_object( $updated ) || ! isset( $updated->ID ) ) {
			return Error::make( 'WP_UPSTREAM_ERROR', $context->request_id(), array( 'post_id' => $post_id ) );
		}
		return $this->success( $context, $this->post_summary( $updated ) );
	}

	/**
	 * 校验图片 URL（仅 http/https）。
	 *
	 * @param Request_Context $context Request context.
	 * @param string          $url     Raw url.
	 * @return string|\WP_Error
	 */
	private function safe_image_url( $context, $url ) {
		$url = trim( $url );
		if ( '' === $url ) {
			return $this->invalid_param( $context, 'url' );
		}
		if ( ! preg_match( '#^https?://[^\s]+$#i', $url ) ) {
			return $this->invalid_param( $context, 'url' );
		}
		return $url;
	}

	/**
	 * Handle POST /posts/{id}/seo：写入 Yoast SEO 字段（标题/描述/焦点关键词）。
	 *
	 * @param \WP_REST_Request $request REST request.
	 * @return \WP_REST_Response|\WP_Error
	 */
	public function set_seo( $request ) {
		$context = Request_Context::from_request( $request );

		$post_id = $this->request_post_id( $request );
		if ( null === $post_id || $post_id < 1 ) {
			return $this->invalid_param( $context, 'id' );
		}

		$size_error = $context->assert_body_size();
		if ( null !== $size_error ) {
			return $size_error;
		}

		$payload = $context->json_object();
		if ( $payload instanceof \WP_Error ) {
			return $payload;
		}

		$unknown = $context->reject_unknown_fields( $payload, self::SEO_FIELDS );
		if ( null !== $unknown ) {
			return $unknown;
		}

		$post = $this->resolve_visible_post( $context, $request );
		if ( $post instanceof \WP_Error ) {
			return $post;
		}

		$fields = array(
			'seo_title'       => '_yoast_wpseo_title',
			'seo_description' => '_yoast_wpseo_metadesc',
			'focus_keyword'   => '_yoast_wpseo_focuskw',
		);
		$written = array();
		foreach ( $fields as $field => $meta_key ) {
			if ( ! array_key_exists( $field, $payload ) ) {
				continue;
			}
			if ( ! is_string( $payload[ $field ] ) ) {
				return $this->invalid_param( $context, $field );
			}
			$value = self::strip_control_characters( $payload[ $field ] );
			if ( self::char_length( $value ) > 500 ) {
				return $this->invalid_param( $context, $field, 500 );
			}
			if ( ! function_exists( 'update_post_meta' ) ) {
				return Error::make( 'WP_UPSTREAM_ERROR', $context->request_id(), array( 'field' => $field ) );
			}
			\update_post_meta( $post_id, $meta_key, $value );
			$written[ $field ] = $value;
		}

		if ( array() === $written ) {
			return $this->invalid_param( $context, 'seo_title' );
		}

		return $this->success( $context, array(
			'id'              => $post_id,
			'seo_title'       => isset( $written['seo_title'] ) ? $written['seo_title'] : '',
			'seo_description' => isset( $written['seo_description'] ) ? $written['seo_description'] : '',
			'focus_keyword'   => isset( $written['focus_keyword'] ) ? $written['focus_keyword'] : '',
		) );
	}

	/**
	 * Handle POST /posts/{id}/trash (move to trash, idempotent).
	 *
	 * @param \WP_REST_Request $request REST request.
	 * @return \WP_REST_Response|\WP_Error
	 */
	public function trash_post( $request ) {
		$context = Request_Context::from_request( $request );

		$post_id = $this->request_post_id( $request );
		if ( null === $post_id || $post_id < 1 ) {
			return $this->invalid_param( $context, 'id' );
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

		$unknown = $context->reject_unknown_fields( $payload, self::TRASH_FIELDS );
		if ( null !== $unknown ) {
			return $unknown;
		}

		$user_id      = (int) get_current_user_id();
		$request_hash = Idempotency::hash_request( array_merge( array( '__post_id' => $post_id ), $payload ) );

		$existing = Idempotency::find( $user_id, Idempotency::SCOPE_POSTS_TRASH, $idempotency_key );
		if ( null !== $existing ) {
			return $this->replay_or_conflict( $context, $existing, $request_hash );
		}

		$force_delete_error = $this->validate_force_delete( $context, $payload );
		if ( null !== $force_delete_error ) {
			return $force_delete_error;
		}

		$post = $this->resolve_visible_post( $context, $request );
		if ( $post instanceof \WP_Error ) {
			return $post;
		}

		$changed = false;
		if ( 'trash' !== (string) $post->post_status ) {
			// wp_trash_post() hard-deletes when the site disables the trash,
			// which would violate the "trash only" contract of this endpoint.
			if ( defined( 'EMPTY_TRASH_DAYS' ) && 0 === (int) EMPTY_TRASH_DAYS ) {
				return Error::make( 'WP_NOT_SUPPORTED', $context->request_id() );
			}

			$result = $this->guard_wp_call( $context, function () use ( $post_id ) {
				return \wp_trash_post( $post_id );
			} );
			if ( $result instanceof \WP_Error ) {
				return $result;
			}
			if ( \is_wp_error( $result ) || ! is_object( $result ) || ! isset( $result->ID ) ) {
				return Error::make( 'WP_UPSTREAM_ERROR', $context->request_id(), array( 'post_id' => $post_id ) );
			}

			$post = \get_post( $post_id );
			if ( ! is_object( $post ) || 'trash' !== (string) $post->post_status ) {
				return Error::make( 'WP_UPSTREAM_ERROR', $context->request_id(), array( 'post_id' => $post_id ) );
			}

			$changed = true;
		}

		$body = array(
			'id'           => $post_id,
			'status'       => 'trash',
			'changed'      => $changed,
			'modified_gmt' => $this->post_gmt_iso( $post, 'modified' ),
		);

		$encoded = wp_json_encode( $body );
		if ( ! is_string( $encoded ) ) {
			return Error::make( 'WP_UPSTREAM_ERROR', $context->request_id(), array( 'post_id' => $post_id ) );
		}

		Idempotency::store( $user_id, Idempotency::SCOPE_POSTS_TRASH, $idempotency_key, $request_hash, 200, $encoded );

		return $this->success( $context, $body, 200 );
	}

	/**
	 * Handle PATCH /posts/{id} (content update, never a publish transition).
	 *
	 * Contract: docs/api-reference.md 4.7. Requesting a public status is
	 * rejected with 409 WP_INVALID_STATUS_TRANSITION; a published post cannot
	 * be moved back to draft/pending either. Idempotency and the optional
	 * X-WPBot-Expected-Version optimistic check follow the documented rules.
	 *
	 * @param \WP_REST_Request $request REST request.
	 * @return \WP_REST_Response|\WP_Error
	 */
	public function update_post( $request ) {
		$context = Request_Context::from_request( $request );
		try {
			return $this->update_post_body( $request, $context );
		} catch ( \Throwable $e ) {
			// 任何未预期异常都转成可诊断的 JSON，而不是 WP 的裸 500 页面。
			return Error::make( 'WP_UPSTREAM_ERROR', $context->request_id(), array( 'exception' => $e->getMessage() ) );
		}
	}

	/**
	 * update_post 的主体（异常统一由 update_post 捕获）。
	 *
	 * @param \WP_REST_Request $request REST request.
	 * @param Request_Context   $context Request context.
	 * @return \WP_REST_Response|\WP_Error
	 */
	private function update_post_body( $request, $context ) {

		$post_id = $this->request_post_id( $request );
		if ( null === $post_id || $post_id < 1 ) {
			return $this->invalid_param( $context, 'id' );
		}

		$size_error = $context->assert_body_size();
		if ( null !== $size_error ) {
			return $size_error;
		}

		$idempotency_key = $context->header( 'Idempotency-Key' );
		if ( ! Idempotency::key_is_valid( $idempotency_key ) ) {
			return $this->invalid_param( $context, 'Idempotency-Key' );
		}

		$payload = $context->json_object();
		if ( $payload instanceof \WP_Error ) {
			return $payload;
		}

		$unknown = $context->reject_unknown_fields( $payload, self::UPDATE_FIELDS );
		if ( null !== $unknown ) {
			return $unknown;
		}

		if ( empty( $payload ) ) {
			return $this->invalid_param( $context, 'body' );
		}

		// Validate the status field up front: public transitions are 409, other
		// invalid values are 400. The exact value is re-checked below against the
		// current post state.
		$requested_status = null;
		if ( array_key_exists( 'status', $payload ) ) {
			if ( ! is_string( $payload['status'] ) ) {
				return $this->invalid_param( $context, 'status' );
			}
			if ( in_array( $payload['status'], self::UPDATE_PUBLIC_STATUSES, true ) ) {
				return Error::make( 'WP_INVALID_STATUS_TRANSITION', $context->request_id(), array( 'post_id' => $post_id ) );
			}
			if ( ! in_array( $payload['status'], self::UPDATE_STATUSES, true ) ) {
				return $this->invalid_param( $context, 'status' );
			}
			$requested_status = $payload['status'];
		}

		$expected_version = $context->header( 'X-WPBot-Expected-Version' );
		$expected_version = null === $expected_version ? '' : trim( (string) $expected_version );

		$user_id      = (int) get_current_user_id();
		$request_hash = Idempotency::hash_request(
			array_merge(
				array(
					'__post_id'  => $post_id,
					'__expected' => $expected_version,
				),
				$payload
			)
		);

		$existing = Idempotency::find( $user_id, Idempotency::SCOPE_POSTS_UPDATE, $idempotency_key );
		if ( null !== $existing ) {
			return $this->replay_or_conflict( $context, $existing, $request_hash );
		}

		$post = $this->resolve_visible_post( $context, $request );
		if ( $post instanceof \WP_Error ) {
			return $post;
		}

		$post_type = Capabilities::post_type( (string) $post->post_type );
		if ( ! Capabilities::is_supported_post_type( $post_type ) ) {
			return Error::make( 'WP_NOT_SUPPORTED', $context->request_id(), array( 'field' => 'type' ) );
		}

		// Optimistic concurrency: the caller-supplied version must be the one it read.
		if ( '' !== $expected_version ) {
			$current_version = $this->post_gmt_iso( $post, 'modified' );
			if ( ! hash_equals( (string) $current_version, $expected_version ) ) {
				return Error::make( 'WP_VERSION_CONFLICT', $context->request_id(), array( 'post_id' => $post_id ) );
			}
		}

		// Another user's editor lock blocks the write; the caller's own lock does not.
		$lock_owner = \wp_check_post_lock( $post_id );
		if ( ! empty( $lock_owner ) && (int) $lock_owner !== (int) get_current_user_id() ) {
			return Error::make( 'WP_POST_LOCKED', $context->request_id(), array( 'post_id' => $post_id ) );
		}

		// Public posts cannot be moved back to draft/pending through this endpoint.
		if ( null !== $requested_status && in_array( (string) $post->post_status, self::UPDATE_PUBLIC_STATUSES, true ) ) {
			return Error::make( 'WP_INVALID_STATUS_TRANSITION', $context->request_id(), array( 'post_id' => $post_id ) );
		}

		$validated = $this->validate_update_payload( $context, $payload, (string) $post->post_type );
		if ( $validated instanceof \WP_Error ) {
			return $validated;
		}

		$update       = $validated['postarr'];
		$update['ID'] = $post_id;
		$result       = $this->guard_wp_call( $context, function () use ( $update ) {
			return \wp_update_post( $update, true );
		} );
		if ( $result instanceof \WP_Error ) {
			return $result;
		}
		if ( \is_wp_error( $result ) || (int) $result < 1 ) {
			return Error::make( 'WP_UPSTREAM_ERROR', $context->request_id(), array( 'post_id' => $post_id ) );
		}

		if ( array_key_exists( 'categories', $payload ) ) {
			\wp_set_object_terms( $post_id, $validated['categories'], 'category', false );
		}
		if ( array_key_exists( 'tags', $payload ) ) {
			\wp_set_object_terms( $post_id, $validated['tags'], 'post_tag', false );
		}

		$updated = \get_post( $post_id );
		if ( ! is_object( $updated ) || ! isset( $updated->ID ) ) {
			return Error::make( 'WP_UPSTREAM_ERROR', $context->request_id(), array( 'post_id' => $post_id ) );
		}

		// A write that did not stick must never be reported as success.
		if ( null !== $validated['title'] && (string) $updated->post_title !== $validated['title'] ) {
			return Error::make( 'WP_UPSTREAM_ERROR', $context->request_id(), array( 'post_id' => $post_id ) );
		}
		if ( null !== $requested_status && (string) $updated->post_status !== $requested_status ) {
			return Error::make( 'WP_UPSTREAM_ERROR', $context->request_id(), array( 'post_id' => $post_id ) );
		}

		$body    = $this->post_detail( $updated, $validated['content_format'] );
		$encoded = wp_json_encode( $body );
		if ( ! is_string( $encoded ) ) {
			return Error::make( 'WP_UPSTREAM_ERROR', $context->request_id(), array( 'post_id' => $post_id ) );
		}

		Idempotency::store( $user_id, Idempotency::SCOPE_POSTS_UPDATE, $idempotency_key, $request_hash, 200, $encoded );

		return $this->success( $context, $body, 200 );
	}

	/**
	 * Validate and normalise the PATCH /posts/{id} payload.
	 *
	 * Only fields present in the payload are returned, so absent fields keep
	 * their stored values. Callers guarantee the status field is already
	 * validated against UPDATE_STATUSES.
	 *
	 * @param Request_Context $context        Request context.
	 * @param array           $payload        Decoded body.
	 * @param string          $post_type_name Target post type name.
	 * @return array|\WP_Error
	 */
	private function validate_update_payload( Request_Context $context, array $payload, $post_type_name ) {
		$postarr = array();
		$title   = null;

		if ( array_key_exists( 'title', $payload ) ) {
			if ( ! is_string( $payload['title'] ) ) {
				return $this->invalid_param( $context, 'title' );
			}
			$title = self::strip_control_characters( $payload['title'] );
			if ( '' === $title ) {
				return $this->invalid_param( $context, 'title' );
			}
			if ( self::char_length( $title ) > WPBOT_TITLE_MAX_CHARS ) {
				return $this->invalid_param( $context, 'title', WPBOT_TITLE_MAX_CHARS );
			}
			$postarr['post_title'] = $title;
		}

		if ( array_key_exists( 'content', $payload ) ) {
			if ( ! is_string( $payload['content'] ) || '' === $payload['content'] ) {
				return $this->invalid_param( $context, 'content' );
			}
			if ( self::char_length( $payload['content'] ) > WPBOT_CONTENT_MAX_CHARS ) {
				return $this->invalid_param( $context, 'content', WPBOT_CONTENT_MAX_CHARS );
			}
			$postarr['post_content'] = $this->filter_html( $payload['content'] );
		}

		if ( array_key_exists( 'excerpt', $payload ) ) {
			if ( ! is_string( $payload['excerpt'] ) ) {
				return $this->invalid_param( $context, 'excerpt' );
			}
			if ( self::char_length( $payload['excerpt'] ) > WPBOT_EXCERPT_MAX_CHARS ) {
				return $this->invalid_param( $context, 'excerpt', WPBOT_EXCERPT_MAX_CHARS );
			}
			$postarr['post_excerpt'] = $this->filter_html( $payload['excerpt'] );
		}

		if ( array_key_exists( 'slug', $payload ) ) {
			if ( ! is_string( $payload['slug'] ) ) {
				return $this->invalid_param( $context, 'slug' );
			}
			if ( self::char_length( $payload['slug'] ) > WPBOT_SLUG_MAX_CHARS ) {
				return $this->invalid_param( $context, 'slug', WPBOT_SLUG_MAX_CHARS );
			}
			$postarr['post_name'] = sanitize_title( $payload['slug'] );
		}

		if ( array_key_exists( 'status', $payload ) ) {
			$postarr['post_status'] = (string) $payload['status'];
		}

		$content_format = 'html';
		if ( array_key_exists( 'content_format', $payload ) ) {
			if ( ! is_string( $payload['content_format'] ) || ! in_array( $payload['content_format'], array( 'html', 'blocks' ), true ) ) {
				return $this->invalid_param( $context, 'content_format' );
			}
			$content_format = $payload['content_format'];
		}

		$categories = $this->validate_term_ids( $context, $payload, 'categories', 'category', $post_type_name, 20 );
		if ( $categories instanceof \WP_Error ) {
			return $categories;
		}

		$tags = $this->validate_term_ids( $context, $payload, 'tags', 'post_tag', $post_type_name, 30 );
		if ( $tags instanceof \WP_Error ) {
			return $tags;
		}

		return array(
			'postarr'        => $postarr,
			'categories'     => $categories,
			'tags'           => $tags,
			'content_format' => $content_format,
			'title'          => $title,
		);
	}

	/**
	 * Return the stored response (replay) or a conflict error.
	 *
	 * @param Request_Context $context      Request context.
	 * @param array           $existing     Stored row.
	 * @param string          $request_hash Hash of the current request body.
	 * @return \WP_REST_Response|\WP_Error
	 */
	/**
	 * Validate and normalise the POST /posts payload.
	 *
	 * @param Request_Context $context Request context.
	 * @param array           $payload Decoded request body.
	 * @return array|\WP_Error
	 */
	private function validate_create_payload( Request_Context $context, array $payload ) {
		$type = 'post';
		if ( array_key_exists( 'type', $payload ) ) {
			if ( ! is_string( $payload['type'] ) || '' === $payload['type'] ) {
				return $this->invalid_param( $context, 'type' );
			}
			if ( self::char_length( $payload['type'] ) > WPBOT_POST_TYPE_MAX_CHARS ) {
				return $this->invalid_param( $context, 'type', WPBOT_POST_TYPE_MAX_CHARS );
			}
			$type = $payload['type'];
		}

		$post_type = Capabilities::post_type( $type );
		if ( null === $post_type ) {
			return $this->invalid_param( $context, 'type' );
		}
		// 允许“公开内容类型”创建：show_in_rest 或 public 任一即可（如 Argon 主题的
		// shuoshuo 说说 CPT 仅 public、未开 REST）。
		if ( empty( $post_type->show_in_rest ) && empty( $post_type->public ) ) {
			return Error::make( 'WP_NOT_SUPPORTED', $context->request_id(), array( 'field' => 'type' ) );
		}

		$create_capability = Capabilities::create_capability( $post_type );
		if ( ! current_user_can( $create_capability ) ) {
			return Error::make( 'WP_CAPABILITY_DENIED', $context->request_id(), array( 'capability' => $create_capability ) );
		}

		// title 可选：说说（shuoshuo）等无标题短文类型允许空标题。
		$title = '';
		if ( array_key_exists( 'title', $payload ) ) {
			if ( ! is_string( $payload['title'] ) ) {
				return $this->invalid_param( $context, 'title' );
			}
			$title = self::strip_control_characters( $payload['title'] );
			if ( self::char_length( $title ) > WPBOT_TITLE_MAX_CHARS ) {
				return $this->invalid_param( $context, 'title', WPBOT_TITLE_MAX_CHARS );
			}
		}
		if ( self::char_length( $title ) > WPBOT_TITLE_MAX_CHARS ) {
			return $this->invalid_param( $context, 'title', WPBOT_TITLE_MAX_CHARS );
		}

		if ( ! array_key_exists( 'content', $payload ) ) {
			return $this->invalid_param( $context, 'content' );
		}
		if ( ! is_string( $payload['content'] ) || '' === $payload['content'] ) {
			return $this->invalid_param( $context, 'content' );
		}
		if ( self::char_length( $payload['content'] ) > WPBOT_CONTENT_MAX_CHARS ) {
			return $this->invalid_param( $context, 'content', WPBOT_CONTENT_MAX_CHARS );
		}
		$content = $this->filter_html( $payload['content'] );

		$excerpt = '';
		if ( array_key_exists( 'excerpt', $payload ) ) {
			if ( ! is_string( $payload['excerpt'] ) ) {
				return $this->invalid_param( $context, 'excerpt' );
			}
			if ( self::char_length( $payload['excerpt'] ) > WPBOT_EXCERPT_MAX_CHARS ) {
				return $this->invalid_param( $context, 'excerpt', WPBOT_EXCERPT_MAX_CHARS );
			}
			$excerpt = $this->filter_html( $payload['excerpt'] );
		}

		$slug = '';
		if ( array_key_exists( 'slug', $payload ) ) {
			if ( ! is_string( $payload['slug'] ) ) {
				return $this->invalid_param( $context, 'slug' );
			}
			if ( self::char_length( $payload['slug'] ) > WPBOT_SLUG_MAX_CHARS ) {
				return $this->invalid_param( $context, 'slug', WPBOT_SLUG_MAX_CHARS );
			}
			$slug = sanitize_title( $payload['slug'] );
		}

		$status = 'draft';
		if ( array_key_exists( 'status', $payload ) ) {
			if ( ! is_string( $payload['status'] ) || ! in_array( $payload['status'], array( 'draft', 'pending' ), true ) ) {
				return $this->invalid_param( $context, 'status' );
			}
			$status = $payload['status'];
		}

		$content_format = 'html';
		if ( array_key_exists( 'content_format', $payload ) ) {
			if ( ! is_string( $payload['content_format'] ) || ! in_array( $payload['content_format'], array( 'html', 'blocks' ), true ) ) {
				return $this->invalid_param( $context, 'content_format' );
			}
			$content_format = $payload['content_format'];
		}

		$categories = $this->validate_term_ids( $context, $payload, 'categories', 'category', (string) $post_type->name, 20 );
		if ( $categories instanceof \WP_Error ) {
			return $categories;
		}

		$tags = $this->validate_term_ids( $context, $payload, 'tags', 'post_tag', (string) $post_type->name, 30 );
		if ( $tags instanceof \WP_Error ) {
			return $tags;
		}

		$postarr = array(
			'post_type'    => $type,
			'post_status'  => $status,
			'post_title'   => $title,
			'post_content' => $content,
			'post_author'  => (int) get_current_user_id(),
		);

		if ( '' !== $excerpt ) {
			$postarr['post_excerpt'] = $excerpt;
		}
		if ( '' !== $slug ) {
			$postarr['post_name'] = $slug;
		}

		return array(
			'postarr'        => $postarr,
			'categories'     => $categories,
			'tags'           => $tags,
			'content_format' => $content_format,
			'post_type'      => $post_type,
		);
	}

	/**
	 * Validate a list of taxonomy term ids.
	 *
	 * @param Request_Context $context        Request context.
	 * @param array           $payload        Decoded body.
	 * @param string          $field          Field name.
	 * @param string          $taxonomy       Taxonomy name.
	 * @param string          $post_type_name Post type name.
	 * @param int             $max            Maximum number of terms.
	 * @return int[]|\WP_Error
	 */
	private function validate_term_ids( Request_Context $context, array $payload, $field, $taxonomy, $post_type_name, $max ) {
		if ( ! array_key_exists( $field, $payload ) ) {
			return array();
		}

		$raw = $payload[ $field ];
		if ( ! is_array( $raw ) ) {
			return $this->invalid_param( $context, $field );
		}
		if ( empty( $raw ) ) {
			return array();
		}
		if ( count( $raw ) > (int) $max ) {
			return $this->invalid_param( $context, $field, $max );
		}

		$taxonomy_object = \get_taxonomy( $taxonomy );
		if ( ! is_object( $taxonomy_object ) || ! in_array( $post_type_name, (array) $taxonomy_object->object_type, true ) ) {
			return $this->invalid_param( $context, $field );
		}

		$ids = array();
		foreach ( $raw as $value ) {
			if ( ! is_int( $value ) || $value < 1 ) {
				return $this->invalid_param( $context, $field );
			}
			$ids[] = $value;
		}

		return $ids;
	}

	/**
	 * Resolve the {id} path parameter without trusting query parameters.
	 *
	 * @param \WP_REST_Request $request REST request.
	 * @return int|null
	 */
	private function request_post_id( $request ) {
		$url_params = method_exists( $request, 'get_url_params' ) ? $request->get_url_params() : array();
		$raw_id     = is_array( $url_params ) && array_key_exists( 'id', $url_params )
			? $url_params['id']
			: $request->get_param( 'id' );

		return self::parse_int( $raw_id );
	}

	/**
	 * Load a post the current user may edit, or a 400/404 error.
	 *
	 * @param Request_Context  $context Request context.
	 * @param \WP_REST_Request $request REST request.
	 * @return \WP_Post|\WP_Error
	 */
	private function resolve_visible_post( Request_Context $context, $request ) {
		$post_id = $this->request_post_id( $request );
		if ( null === $post_id || $post_id < 1 ) {
			return $this->invalid_param( $context, 'id' );
		}

		$post = \get_post( $post_id );
		if ( ! is_object( $post ) || ! isset( $post->ID ) ) {
			return Error::make( 'WP_OBJECT_NOT_FOUND', $context->request_id(), array( 'post_id' => $post_id ) );
		}

		$post_type = Capabilities::post_type( (string) $post->post_type );
		$edit_cap  = null === $post_type ? 'edit_post' : Capabilities::edit_capability( $post_type );

		// Invisible objects return 404 so existence is never leaked.
		if ( ! current_user_can( $edit_cap, (int) $post->ID ) ) {
			return Error::make( 'WP_OBJECT_NOT_FOUND', $context->request_id(), array( 'post_id' => $post_id ) );
		}

		return $post;
	}

	/**
	 * Publish capability resolved from the target post type.
	 *
	 * Articles map to publish_posts, pages to publish_pages; unknown post types
	 * fall back to publish_posts. Kept separate from delete_capability so a site
	 * can grant publishing without granting deletion.
	 *
	 * @param object|null $post_type Post type object.
	 * @return string
	 */
	private function publish_capability( $post_type ) {
		if ( null === $post_type ) {
			return 'publish_posts';
		}

		$capabilities = Capabilities::post_type_capabilities( $post_type );
		$capability   = isset( $capabilities['publish'] ) ? (string) $capabilities['publish'] : '';

		return '' === $capability ? 'publish_posts' : $capability;
	}

	/**
	 * Delete capability resolved from the target post type.
	 *
	 * Articles map to delete_post, pages to delete_page; unknown post types fall
	 * back to delete_post.
	 *
	 * @param object|null $post_type Post type object.
	 * @return string
	 */
	private function delete_capability( $post_type ) {
		if ( null === $post_type ) {
			return 'delete_post';
		}

		$capabilities = Capabilities::post_type_capabilities( $post_type );
		$capability   = isset( $capabilities['delete'] ) ? (string) $capabilities['delete'] : '';

		return '' === $capability ? 'delete_post' : $capability;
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
	 * Validate and normalise the publish payload.
	 *
	 * @param Request_Context $context Request context.
	 * @param array           $payload Decoded request body.
	 * @return array|\WP_Error
	 */
	private function validate_publish_payload( Request_Context $context, array $payload ) {
		if ( ! array_key_exists( 'status', $payload ) ) {
			return $this->invalid_param( $context, 'status' );
		}

		if ( ! is_string( $payload['status'] ) || ! in_array( $payload['status'], self::PUBLISH_STATUSES, true ) ) {
			return $this->invalid_param( $context, 'status' );
		}
		$status = $payload['status'];

		$raw_date = array_key_exists( 'date_gmt', $payload ) ? $payload['date_gmt'] : null;

		if ( 'publish' === $status ) {
			// date_gmt only applies to scheduled posts; null is the documented no-op.
			if ( null !== $raw_date ) {
				return $this->invalid_param( $context, 'date_gmt' );
			}

			return array(
				'status'        => 'publish',
				'post_date_gmt' => null,
			);
		}

		if ( ! is_string( $raw_date ) || '' === $raw_date ) {
			return $this->invalid_param( $context, 'date_gmt' );
		}

		$timestamp = self::parse_utc_iso( $raw_date );
		if ( null === $timestamp ) {
			return $this->invalid_param( $context, 'date_gmt' );
		}

		// Never silently fix a bad schedule: reject anything less than 60s ahead.
		if ( $timestamp < time() + self::SCHEDULE_MIN_LEAD_SECONDS ) {
			return $this->invalid_param( $context, 'date_gmt' );
		}

		return array(
			'status'        => 'future',
			'post_date_gmt' => gmdate( 'Y-m-d H:i:s', $timestamp ),
		);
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

	/**
	 * Validate the optional force_delete flag. V1 only supports trash.
	 *
	 * @param Request_Context $context Request context.
	 * @param array           $payload Decoded request body.
	 * @return \WP_Error|null
	 */
	private function validate_force_delete( Request_Context $context, array $payload ) {
		if ( ! array_key_exists( 'force_delete', $payload ) ) {
			return null;
		}

		if ( ! is_bool( $payload['force_delete'] ) ) {
			return $this->invalid_param( $context, 'force_delete' );
		}

		if ( true === $payload['force_delete'] ) {
			return Error::make( 'WP_NOT_SUPPORTED', $context->request_id(), array( 'field' => 'force_delete' ) );
		}

		return null;
	}

	/**
	 * Apply KSES unless the current user may post unfiltered HTML.
	 *
	 * @param string $html Raw HTML.
	 * @return string
	 */
	private function filter_html( $html ) {
		if ( current_user_can( 'unfiltered_html' ) ) {
			return (string) $html;
		}

		return (string) \wp_kses_post( $html );
	}

	/**
	 * PostSummary payload (no content).
	 *
	 * @param object $post Post object.
	 * @return array
	 */
	private function post_summary( $post ) {
		$post_id   = (int) $post->ID;
		$author_id = isset( $post->post_author ) ? (int) $post->post_author : 0;

		return array(
			'id'                => $post_id,
			'type'              => isset( $post->post_type ) ? (string) $post->post_type : '',
			'status'            => isset( $post->post_status ) ? (string) $post->post_status : '',
			'title'             => isset( $post->post_title ) ? (string) $post->post_title : '',
			'slug'              => isset( $post->post_name ) ? (string) $post->post_name : '',
			'excerpt'           => isset( $post->post_excerpt ) ? (string) $post->post_excerpt : '',
			'link'              => $this->post_link( $post ),
			'edit_link'         => $this->post_edit_link( $post_id ),
			'author'            => array(
				'id'           => $author_id,
				'display_name' => $this->author_display_name( $author_id ),
			),
			'date_gmt'          => $this->post_gmt_iso( $post, 'date' ),
			'modified_gmt'      => $this->post_gmt_iso( $post, 'modified' ),
			'site_timezone'     => $this->timezone_name(),
			'content_truncated' => false,
		);
	}

	/**
	 * Full Post payload, with content truncated to the documented limit.
	 *
	 * @param object $post           Post object.
	 * @param string $content_format Content format reported for this response.
	 * @return array
	 */
	private function post_detail( $post, $content_format = 'html' ) {
		$summary = $this->post_summary( $post );

		$content   = isset( $post->post_content ) ? (string) $post->post_content : '';
		$truncated = false;
		if ( self::char_length( $content ) > WPBOT_CONTENT_MAX_CHARS ) {
			$content   = self::truncate_chars( $content, WPBOT_CONTENT_MAX_CHARS );
			$truncated = true;
		}

		$detail = array();
		foreach ( $summary as $key => $value ) {
			if ( 'content_truncated' === $key ) {
				$detail['content_format']    = (string) $content_format;
				$detail['content']           = $content;
				$detail['content_truncated'] = $truncated;
				continue;
			}
			$detail[ $key ] = $value;
		}

		$detail['categories'] = $this->post_terms( $post, 'category' );
		$detail['tags']       = $this->post_terms( $post, 'post_tag' );

		return $detail;
	}

	/**
	 * 返回文章的编辑锁持有者；REST 请求默认没有加载 wp-admin/includes/post.php，
	 * 直接调用 wp_check_post_lock() 会致命错误（500），这里按需加载并兜底。
	 *
	 * @param int $post_id Post ID.
	 * @return string|false
	 */
	private function post_lock_owner( $post_id ) {
		if ( ! function_exists( '\wp_check_post_lock' ) ) {
			$lock_file = ABSPATH . 'wp-admin/includes/post.php';
			if ( defined( 'ABSPATH' ) && file_exists( $lock_file ) ) {
				require_once $lock_file;
			}
		}
		if ( ! function_exists( '\wp_check_post_lock' ) ) {
			return false;
		}
		return \wp_check_post_lock( $post_id );
	}

	/**
	 * 把 WordPress 调用中的 Throwable 转成可诊断的 WP_UPSTREAM_ERROR，避免裸 500。
	 *
	 * @param Request_Context $context Request context.
	 * @param callable        $fn      Callable.
	 * @return mixed|\WP_Error
	 */
	private function guard_wp_call( Request_Context $context, $fn ) {
		try {
			return $fn();
		} catch ( \Throwable $e ) {
			return Error::make( 'WP_UPSTREAM_ERROR', $context->request_id(), array( 'exception' => $e->getMessage() ) );
		}
	}

	/**
	 * Term list for the Post payload.
	 *
	 * @param object $post     Post object.
	 * @param string $taxonomy Taxonomy name.
	 * @return array
	 */
	private function post_terms( $post, $taxonomy ) {
		if ( ! isset( $post->ID ) || ! function_exists( 'get_the_terms' ) ) {
			return array();
		}

		$terms = \get_the_terms( (int) $post->ID, $taxonomy );
		if ( ! is_array( $terms ) ) {
			return array();
		}

		$result = array();
		foreach ( $terms as $term ) {
			if ( ! is_object( $term ) || ! isset( $term->term_id ) ) {
				continue;
			}
			$result[] = array(
				'id'   => (int) $term->term_id,
				'name' => isset( $term->name ) ? (string) $term->name : '',
			);
		}

		return $result;
	}

	/**
	 * Permalink for a post.
	 *
	 * @param object $post Post object.
	 * @return string
	 */
	private function post_link( $post ) {
		$link = \get_permalink( $post );

		return is_string( $link ) ? $link : '';
	}

	/**
	 * wp-admin edit URL for a post.
	 *
	 * @param int $post_id Post id.
	 * @return string
	 */
	private function post_edit_link( $post_id ) {
		$link = \get_edit_post_link( $post_id, 'raw' );

		return is_string( $link ) ? $link : '';
	}

	/**
	 * Author display name (never exposes email or other private fields).
	 *
	 * @param int $author_id Author user id.
	 * @return string
	 */
	private function author_display_name( $author_id ) {
		if ( $author_id < 1 || ! function_exists( 'get_the_author_meta' ) ) {
			return '';
		}

		$name = \get_the_author_meta( 'display_name', $author_id );

		return is_string( $name ) ? $name : '';
	}

	/**
	 * Format a post date as UTC ISO-8601 with a trailing "Z".
	 *
	 * Drafts often store "0000-00-00 00:00:00" in the *_gmt column, so the
	 * local date + site timezone is used as a fallback.
	 *
	 * @param object $post  Post object.
	 * @param string $field Either "date" or "modified".
	 * @return string
	 */
	private function post_gmt_iso( $post, $field ) {
		$gmt_field   = 'post_' . $field . '_gmt';
		$local_field = 'post_' . $field;

		$gmt_value = isset( $post->$gmt_field ) ? (string) $post->$gmt_field : '';
		if ( '' !== $gmt_value && 0 !== strpos( $gmt_value, '0000-00-00' ) ) {
			$timestamp = strtotime( $gmt_value . ' UTC' );
			if ( false !== $timestamp ) {
				return gmdate( 'Y-m-d\TH:i:s\Z', $timestamp );
			}
		}

		$local_value = isset( $post->$local_field ) ? (string) $post->$local_field : '';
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
