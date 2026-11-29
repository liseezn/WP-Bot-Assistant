<?php
/**
 * GET /wp-json/wpbot/v1/site
 *
 * @package WPBot\Assistant
 */

namespace WPBot\Assistant\Rest;

use WPBot\Assistant\Request_Context;

defined( 'ABSPATH' ) || exit;

/**
 * Site identity, timezone and version information.
 */
final class Site_Controller extends Rest_Controller {

	/**
	 * Register GET /site.
	 *
	 * @return void
	 */
	public function register_routes() {
		$this->register_route( '/site', 'GET', array( $this, 'get_site' ), array( $this, 'permission_read' ) );
	}

	/**
	 * Handle GET /site.
	 *
	 * @param \WP_REST_Request $request REST request.
	 * @return \WP_REST_Response|\WP_Error
	 */
	public function get_site( $request ) {
		$context  = Request_Context::from_request( $request );
		$timezone = $this->timezone_info();

		return $this->success(
			$context,
			array(
				'name'                => $this->site_name(),
				'url'                 => $this->site_url(),
				'home_url'            => $this->home_url(),
				'wp_version'          => $this->wp_version(),
				'plugin_version'      => (string) WPBOT_ASSISTANT_VERSION,
				'api_version'         => (string) WPBOT_API_VERSION,
				'timezone'            => $timezone['timezone'],
				'timezone_source'     => $timezone['source'],
				'locale'              => function_exists( 'get_locale' ) ? (string) get_locale() : '',
				'permalink_structure' => (string) get_option( 'permalink_structure', '' ),
				'https'               => function_exists( 'is_ssl' ) ? (bool) is_ssl() : false,
				'multisite'           => function_exists( 'is_multisite' ) ? (bool) is_multisite() : false,
				'server_time_gmt'     => $this->now_gmt(),
			)
		);
	}

	/**
	 * Site title.
	 *
	 * @return string
	 */
	private function site_name() {
		if ( function_exists( 'get_bloginfo' ) ) {
			$name = get_bloginfo( 'name' );
			if ( is_string( $name ) ) {
				return $name;
			}
		}

		return '';
	}

	/**
	 * WordPress address (site_url).
	 *
	 * @return string
	 */
	private function site_url() {
		if ( ! function_exists( 'site_url' ) ) {
			return '';
		}

		$url = site_url();

		return is_string( $url ) ? untrailingslashit( $url ) : '';
	}

	/**
	 * Site address (home_url).
	 *
	 * @return string
	 */
	private function home_url() {
		if ( ! function_exists( 'home_url' ) ) {
			return '';
		}

		$url = home_url();

		return is_string( $url ) ? untrailingslashit( $url ) : '';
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
}
