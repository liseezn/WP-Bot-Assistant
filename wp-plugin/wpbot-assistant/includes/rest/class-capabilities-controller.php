<?php
/**
 * GET /wp-json/wpbot/v1/capabilities
 *
 * @package WPBot\Assistant
 */

namespace WPBot\Assistant\Rest;

use WPBot\Assistant\Capabilities;
use WPBot\Assistant\Request_Context;

defined( 'ABSPATH' ) || exit;

/**
 * One-shot discovery of the current user's capabilities and site content types.
 */
final class Capabilities_Controller extends Rest_Controller {

	/**
	 * Register GET /capabilities.
	 *
	 * @return void
	 */
	public function register_routes() {
		$this->register_route( '/capabilities', 'GET', array( $this, 'get_capabilities' ), array( $this, 'permission_read' ) );
	}

	/**
	 * Handle GET /capabilities.
	 *
	 * @param \WP_REST_Request $request REST request.
	 * @return \WP_REST_Response|\WP_Error
	 */
	public function get_capabilities( $request ) {
		$context = Request_Context::from_request( $request );
		$user    = function_exists( 'wp_get_current_user' ) ? wp_get_current_user() : null;

		$user_id      = is_object( $user ) && isset( $user->ID ) ? (int) $user->ID : (int) get_current_user_id();
		$display_name = is_object( $user ) && isset( $user->display_name ) ? (string) $user->display_name : '';
		$roles        = is_object( $user ) && isset( $user->roles ) ? array_values( (array) $user->roles ) : array();

		$roles = array_values(
			array_filter(
				array_map( 'strval', $roles ),
				static function ( $role ) {
					return '' !== $role;
				}
			)
		);

		return $this->success(
			$context,
			array(
				'user'       => array(
					'id'           => $user_id,
					'display_name' => $display_name,
					'roles'        => $roles,
					'can'          => Capabilities::user_capabilities(),
				),
				'post_types' => Capabilities::editable_post_types(),
				'features'   => Capabilities::features(),
				'limits'     => Capabilities::limits(),
			)
		);
	}
}
