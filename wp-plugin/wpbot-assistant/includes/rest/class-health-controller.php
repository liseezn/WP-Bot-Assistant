<?php
/**
 * GET /wp-json/wpbot/v1/health
 *
 * @package WPBot\Assistant
 */

namespace WPBot\Assistant\Rest;

use WPBot\Assistant\Error;
use WPBot\Assistant\Request_Context;

defined( 'ABSPATH' ) || exit;

/**
 * Connectivity and version check endpoint.
 */
final class Health_Controller extends Rest_Controller {

	/**
	 * Register GET /health.
	 *
	 * @return void
	 */
	public function register_routes() {
		$this->register_route( '/health', 'GET', array( $this, 'get_health' ), array( $this, 'permission_read' ) );
	}

	/**
	 * Handle GET /health.
	 *
	 * @param \WP_REST_Request $request REST request.
	 * @return \WP_REST_Response|\WP_Error
	 */
	public function get_health( $request ) {
		$context = Request_Context::from_request( $request );

		if ( ! $this->database_is_healthy() ) {
			return Error::make( 'WP_UPSTREAM_ERROR', $context->request_id() );
		}

		return $this->success(
			$context,
			array(
				'ok'                     => true,
				'plugin_version'         => (string) WPBOT_ASSISTANT_VERSION,
				'api_version'            => (string) WPBOT_API_VERSION,
				'wp_version'             => $this->wp_version(),
				'php_version'            => (string) PHP_VERSION,
				'db_ok'                  => true,
				'server_time_gmt'        => $this->now_gmt(),
				'supported_api_versions' => array( (string) WPBOT_API_VERSION ),
			)
		);
	}

	/**
	 * WordPress core version.
	 *
	 * @return string
	 */
	private function wp_version() {
		if ( function_exists( 'get_bloginfo' ) ) {
			$version = get_bloginfo( 'version' );
			if ( is_string( $version ) && '' !== $version ) {
				return $version;
			}
		}

		if ( isset( $GLOBALS['wp_version'] ) && is_string( $GLOBALS['wp_version'] ) ) {
			return $GLOBALS['wp_version'];
		}

		return '';
	}

	/**
	 * Cheap database liveness probe. Failures are never surfaced verbatim.
	 *
	 * @return bool
	 */
	private function database_is_healthy() {
		global $wpdb;

		if ( ! is_object( $wpdb ) ) {
			return false;
		}

		try {
			if ( method_exists( $wpdb, 'check_connection' ) ) {
				return (bool) $wpdb->check_connection( false );
			}

			if ( method_exists( $wpdb, 'get_var' ) ) {
				return null !== $wpdb->get_var( 'SELECT 1' );
			}
		} catch ( \Throwable $throwable ) {
			return false;
		}

		return false;
	}
}
