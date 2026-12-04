<?php
/**
 * Post type and capability discovery.
 *
 * @package WPBot\Assistant
 */

namespace WPBot\Assistant;

defined( 'ABSPATH' ) || exit;

/**
 * Answers "what may the current WordPress user do?" without hard-coding CPTs.
 */
final class Capabilities {

	/**
	 * Capabilities surfaced in GET /capabilities `user.can`.
	 *
	 * @var string[]
	 */
	private const USER_CAPABILITIES = array(
		'edit_posts',
		'edit_others_posts',
		'edit_pages',
		'publish_posts',
		'publish_pages',
		'delete_post',
		'delete_page',
		'moderate_comments',
		'upload_files',
	);

	/**
	 * Static-only class.
	 */
	private function __construct() {
	}

	/**
	 * Current user capability map.
	 *
	 * @return array<string,bool>
	 */
	public static function user_capabilities() {
		$can = array();
		foreach ( self::USER_CAPABILITIES as $capability ) {
			$can[ $capability ] = (bool) current_user_can( $capability );
		}

		return $can;
	}

	/**
	 * Resolve a post type object, rejecting malformed names early.
	 *
	 * @param string $name Post type name.
	 * @return \WP_Post_Type|null
	 */
	public static function post_type( $name ) {
		if ( ! is_string( $name ) || '' === $name ) {
			return null;
		}

		if ( strlen( $name ) > WPBOT_POST_TYPE_MAX_CHARS || ! preg_match( '/^[A-Za-z0-9_-]{1,32}\z/', $name ) ) {
			return null;
		}

		$object = get_post_type_object( $name );

		return is_object( $object ) ? $object : null;
	}

	/**
	 * 是否是可被 Relay 操作的公开内容类型：show_in_rest 或 public 任一即可。
	 * Argon 主题的 shuoshuo 说说只声明 public、未开 REST，也需要支持读写。
	 *
	 * @param \WP_Post_Type|null $post_type Post type object.
	 * @return bool
	 */
	public static function is_supported_post_type( $post_type ) {
		return is_object( $post_type )
			&& ( ! empty( $post_type->show_in_rest ) || ! empty( $post_type->public ) );
	}

	/**
	 * Capability required to create content of a given post type.
	 *
	 * @param \WP_Post_Type $post_type Post type object.
	 * @return string
	 */
	public static function create_capability( $post_type ) {
		if ( is_object( $post_type ) && isset( $post_type->cap ) && is_object( $post_type->cap ) ) {
			if ( ! empty( $post_type->cap->create_posts ) ) {
				return (string) $post_type->cap->create_posts;
			}
			if ( ! empty( $post_type->cap->edit_posts ) ) {
				return (string) $post_type->cap->edit_posts;
			}
		}

		return 'edit_posts';
	}

	/**
	 * Capability required to edit one object of a given post type.
	 *
	 * @param \WP_Post_Type $post_type Post type object.
	 * @return string
	 */
	public static function edit_capability( $post_type ) {
		if ( is_object( $post_type ) && isset( $post_type->cap->edit_post ) && '' !== (string) $post_type->cap->edit_post ) {
			return (string) $post_type->cap->edit_post;
		}

		return 'edit_post';
	}

	/**
	 * Capability required to edit other users' objects of a given post type.
	 *
	 * @param \WP_Post_Type $post_type Post type object.
	 * @return string
	 */
	public static function edit_others_capability( $post_type ) {
		if ( is_object( $post_type ) && isset( $post_type->cap->edit_others_posts ) && '' !== (string) $post_type->cap->edit_others_posts ) {
			return (string) $post_type->cap->edit_others_posts;
		}

		return 'edit_others_posts';
	}

	/**
	 * Capability map advertised for a post type.
	 *
	 * @param \WP_Post_Type $post_type Post type object.
	 * @return array<string,string>
	 */
	public static function post_type_capabilities( $post_type ) {
		$caps = is_object( $post_type ) && isset( $post_type->cap ) && is_object( $post_type->cap ) ? $post_type->cap : new \stdClass();

		return array(
			'create'  => isset( $caps->create_posts ) ? (string) $caps->create_posts : 'edit_posts',
			'edit'    => isset( $caps->edit_post ) ? (string) $caps->edit_post : 'edit_post',
			'publish' => isset( $caps->publish_posts ) ? (string) $caps->publish_posts : 'publish_posts',
			'delete'  => isset( $caps->delete_post ) ? (string) $caps->delete_post : 'delete_post',
		);
	}

	/**
	 * Descriptor returned by GET /capabilities.post_types.
	 *
	 * @param \WP_Post_Type $post_type Post type object.
	 * @return array
	 */
	public static function post_type_descriptor( $post_type ) {
		$label = '';
		if ( isset( $post_type->label ) && is_string( $post_type->label ) ) {
			$label = $post_type->label;
		} elseif ( isset( $post_type->labels->name ) && is_string( $post_type->labels->name ) ) {
			$label = $post_type->labels->name;
		}

		$rest_base = isset( $post_type->rest_base ) && is_string( $post_type->rest_base ) && '' !== $post_type->rest_base
			? $post_type->rest_base
			: (string) $post_type->name;

		return array(
			'name'            => (string) $post_type->name,
			'label'           => $label,
			'rest_base'       => $rest_base,
			'rest_enabled'    => ! empty( $post_type->show_in_rest ),
			'supports_editor' => (bool) post_type_supports( (string) $post_type->name, 'editor' ),
			'capabilities'    => self::post_type_capabilities( $post_type ),
		);
	}

	/**
	 * Post types exposed by /capabilities: REST enabled and editable by the user.
	 *
	 * @return array
	 */
	public static function editable_post_types() {
		$types = get_post_types( array(), 'objects' );
		if ( ! is_array( $types ) ) {
			return array();
		}

		$descriptors = array();
		foreach ( $types as $post_type ) {
			if ( ! is_object( $post_type ) ) {
				continue;
			}
			if ( empty( $post_type->show_in_rest ) ) {
				continue;
			}
			if ( ! current_user_can( self::create_capability( $post_type ) ) ) {
				continue;
			}

			$descriptors[] = self::post_type_descriptor( $post_type );
		}

		return $descriptors;
	}

	/**
	 * Feature flags advertised to Relay.
	 *
	 * @return array<string,bool>
	 */
	public static function features() {
		$comments = post_type_supports( 'post', 'comments' );
		$blocks   = function_exists( 'use_block_editor_for_post_type' )
			? (bool) use_block_editor_for_post_type( 'post' )
			: true;

		return array(
			'comments'     => (bool) $comments,
			'blocks'       => $blocks,
			'media_upload' => (bool) current_user_can( 'upload_files' ),
			'idempotency'  => true,
		);
	}

	/**
	 * Hard limits advertised to Relay. Values come from the plugin constants.
	 *
	 * @return array<string,int>
	 */
	public static function limits() {
		return array(
			'max_per_page'      => (int) WPBOT_MAX_PER_PAGE,
			'max_body_bytes'    => (int) WPBOT_MAX_BODY_BYTES,
			'content_max_chars' => (int) WPBOT_CONTENT_MAX_CHARS,
		);
	}
}
