<?php
/**
 * GET /wp-json/wpbot/v1/{secret}/friend-posts — 博友圈（See Friends 友链 RSS 聚合）。
 *
 * @package WPBot\Assistant
 */

namespace WPBot\Assistant\Rest;

use WPBot\Assistant\Request_Context;
use WPBot\Assistant\Error;

defined( 'ABSPATH' ) || exit;

/**
 * 读取 See Friends 插件聚合的友链最新文章。
 */
final class Friends_Controller extends Rest_Controller {

	/**
	 * Register GET /friend-posts.
	 *
	 * @return void
	 */
	public function register_routes() {
		$this->register_route( '/friend-posts', 'GET', array( $this, 'get_friend_posts' ), array( $this, 'permission_read' ) );
	}

	/**
	 * Handle GET /friend-posts?limit=10.
	 *
	 * @param \WP_REST_Request $request REST request.
	 * @return \WP_REST_Response|\WP_Error
	 */
	public function get_friend_posts( $request ) {
		$context = Request_Context::from_request( $request );

		$limit = (int) ( $request->get_param( 'limit' ) ? $request->get_param( 'limit' ) : 10 );
		if ( $limit < 1 || $limit > 20 ) {
			return $this->invalid_param( $context, 'limit', 20 );
		}

		// 允许站点通过过滤器自定义数据源（便于测试与二次开发）。
		$items = apply_filters( 'wpbot_friend_posts', null );
		if ( ! is_array( $items ) ) {
			if ( ! $this->see_friends_active() ) {
				return Error::make( 'WP_NOT_SUPPORTED', $context->request_id(), array( 'requires' => 'see-friends' ) );
			}
			$items = $this->collect_see_friends_posts();
		}

		if ( ! is_array( $items ) ) {
			$items = array();
		}

		usort(
			$items,
			static function ( $a, $b ) {
				$left  = isset( $a['date'] ) ? (string) $a['date'] : '';
				$right = isset( $b['date'] ) ? (string) $b['date'] : '';
				return strcmp( $right, $left );
			}
		);
		$items = array_slice( $items, 0, $limit );

		$out = array();
		foreach ( $items as $item ) {
			$out[] = array(
				'title'       => isset( $item['title'] ) ? (string) $item['title'] : '',
				'link'        => isset( $item['link'] ) ? (string) $item['link'] : '',
				'date'        => isset( $item['date'] ) ? (string) $item['date'] : '',
				'site_name'   => isset( $item['site_name'] ) ? (string) $item['site_name'] : '',
				'site_url'    => isset( $item['site_url'] ) ? (string) $item['site_url'] : '',
				'description' => isset( $item['description'] ) ? (string) $item['description'] : '',
			);
		}

		return $this->success( $context, array( 'items' => $out, 'source' => 'see-friends' ) );
	}

	/**
	 * See Friends 是否已启用。
	 *
	 * @return bool
	 */
	private function see_friends_active() {
		return function_exists( 'fabb_get_setting' ) || defined( 'FABB_VERSION' ) || class_exists( 'SeeFriends' );
	}

	/**
	 * 读取 See Friends 的友链 RSS 缓存（post meta `_fabb_rss_posts`）。
	 *
	 * @return array<int,array<string,string>>
	 */
	private function collect_see_friends_posts() {
		if ( ! function_exists( 'get_bookmarks' ) ) {
			$bookmark_file = ABSPATH . 'wp-includes/bookmark.php';
			if ( defined( 'ABSPATH' ) && file_exists( $bookmark_file ) ) {
				require_once $bookmark_file;
			}
		}
		if ( ! function_exists( 'get_bookmarks' ) ) {
			return array();
		}

		$bookmarks = \get_bookmarks( array( 'hide_invisible' => 1 ) );
		if ( ! is_array( $bookmarks ) ) {
			return array();
		}

		$items = array();
		foreach ( $bookmarks as $bookmark ) {
			if ( ! is_object( $bookmark ) || ! isset( $bookmark->link_id ) ) {
				continue;
			}
			$apply_posts = \get_posts(
				array(
					'post_type'   => 'link_apply',
					'meta_key'    => '_fabb_link_id',
					'meta_value'  => $bookmark->link_id,
					'numberposts' => 1,
				)
			);
			if ( ! is_array( $apply_posts ) || empty( $apply_posts ) ) {
				continue;
			}
			$posts = \get_post_meta( (int) $apply_posts[0]->ID, '_fabb_rss_posts', true );
			if ( ! is_array( $posts ) ) {
				continue;
			}
			foreach ( $posts as $post ) {
				$items[] = array(
					'title'       => isset( $post['title'] ) ? (string) $post['title'] : '',
					'link'        => isset( $post['link'] ) ? (string) $post['link'] : '',
					'date'        => isset( $post['date'] ) ? (string) $post['date'] : '',
					'description' => isset( $post['description'] ) ? (string) $post['description'] : '',
					'site_name'   => isset( $bookmark->link_name ) ? (string) $bookmark->link_name : '',
					'site_url'    => isset( $bookmark->link_url ) ? (string) $bookmark->link_url : '',
				);
			}
		}
		return $items;
	}
}
