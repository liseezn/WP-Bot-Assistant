<?php
/**
 * /wp-json/wpbot/v1/posts endpoints (Phase 1: list, detail, create draft).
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
	private const CREATE_FIELDS = array( 'type', 'title', 'content', 'excerpt', 'slug', 'status', 'content_format', 'categories', 'tags' );

	/**
	 * Register the posts routes.
	 *
	 * @return void
	 */
	public function register_routes() {
		$this->register_route( '/posts', 'GET', array( $this, 'get_posts' ), array( $this, 'permission_edit_posts' ) );
		$this->register_route( '/posts', 'POST', array( $this, 'create_post' ), array( $this, 'permission_edit_posts' ) );
		$this->register_route( '/posts/(?P<id>\d+)', 'GET', array( $this, 'get_post' ), array( $this, 'permission_edit_posts' ) );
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
		if ( empty( $post_type->show_in_rest ) ) {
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

		if ( null === $post_type || empty( $post_type->show_in_rest ) ) {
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
		if ( empty( $post_type->show_in_rest ) ) {
			return Error::make( 'WP_NOT_SUPPORTED', $context->request_id(), array( 'field' => 'type' ) );
		}

		$create_capability = Capabilities::create_capability( $post_type );
		if ( ! current_user_can( $create_capability ) ) {
			return Error::make( 'WP_CAPABILITY_DENIED', $context->request_id(), array( 'capability' => $create_capability ) );
		}

		if ( ! array_key_exists( 'title', $payload ) ) {
			return $this->invalid_param( $context, 'title' );
		}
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
