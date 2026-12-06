<?php
/**
 * Plugin bootstrap and shared plugin state.
 *
 * @package WPBot\Assistant
 */

namespace WPBot\Assistant;

defined( 'ABSPATH' ) || exit;

/**
 * Plugin entry point: wires WordPress hooks and owns the REST controllers.
 */
final class Plugin {

	/**
	 * Singleton instance.
	 *
	 * @var Plugin|null
	 */
	private static $instance = null;

	/**
	 * Whether hooks have already been registered.
	 *
	 * @var bool
	 */
	private static $booted = false;

	/**
	 * REST controllers, in registration order.
	 *
	 * @var Rest\Rest_Controller[]
	 */
	private $controllers = array();

	/**
	 * Build the controller list.
	 */
	private function __construct() {
		$this->controllers = array(
			new Rest\Health_Controller(),
			new Rest\Site_Controller(),
			new Rest\Capabilities_Controller(),
			new Rest\Posts_Controller(),
			new Rest\Comments_Controller(),
			new Rest\Events_Controller(),
			new Rest\Media_Controller(),
			new Rest\Friends_Controller(),
		);
	}

	/**
	 * Access the plugin instance.
	 *
	 * @return Plugin
	 */
	public static function instance() {
		if ( null === self::$instance ) {
			self::$instance = new self();
		}

		return self::$instance;
	}

	/**
	 * Register WordPress hooks. Safe to call multiple times.
	 *
	 * @return void
	 */
	public static function boot() {
		if ( self::$booted ) {
			return;
		}
		self::$booted = true;

		add_action( 'rest_api_init', array( self::instance(), 'register_routes' ) );
		// 静态钩子集中声明，boot() 逐一注册；契约测试会校验每个回调可调用。
		foreach ( self::static_hooks() as $hook ) {
			add_filter( $hook[0], $hook[1], $hook[2], $hook[3] );
		}
		Admin_Settings::ensure_route_secret();
		add_filter( 'rest_post_dispatch', array( Rest\Rest_Controller::class, 'finalize_response' ), 10, 3 );
		Admin_Settings::boot();
	}

	/**
	 * Register every wpbot/v1 route.
	 *
	 * @return void
	 */
	public function register_routes() {
		foreach ( $this->controllers as $controller ) {
			if ( $controller instanceof Rest\Rest_Controller ) {
				$controller->register_routes();
			}
		}
	}

	/**
	 * Registered controllers (used by tests and future phases).
	 *
	 * @return Rest\Rest_Controller[]
	 */
	public function controllers() {
		return $this->controllers;
	}

	/**
	 * 插件注册的静态钩子（hook、callback、priority、accepted_args）。
	 *
	 * @return array<int,array{0:string,1:array,2:int,3:int}>
	 */
	public static function static_hooks() {
		return array(
			array( 'get_the_date', array( self::class, 'filter_attribution_date' ), 10, 3 ),
			array( 'get_the_time', array( self::class, 'filter_attribution_date' ), 10, 3 ),
		);
	}

	/**
	 * 扩展 WordPress 允许上传的 MIME（微信语音等）。
	 *
	 * @param array<string,string> $mimes Allowed mime map.
	 * @return array<string,string>
	 */
	public static function allow_extra_upload_mimes( $mimes ) {
		if ( ! is_array( $mimes ) ) {
			$mimes = array();
		}
		$extra = array(
			'silk' => 'audio/silk',
			'amr'  => 'audio/amr',
			'm4a'  => 'audio/mp4',
			'opus' => 'audio/ogg',
		);
		foreach ( $extra as $ext => $mime ) {
			if ( ! isset( $mimes[ $ext ] ) ) {
				$mimes[ $ext ] = $mime;
			}
		}
		return $mimes;
	}

	/**
	 * 给微信 Bot 创建的说说日期追加来源标记（显示在日期/阅读量区域）。
	 *
	 * @param string $the_date Formatted date.
	 * @param string $format   Date format.
	 * @param object $post     Post object.
	 * @return string
	 */
	public static function filter_attribution_date( $the_date, $format = '', $post = null ) {
		if ( ! is_object( $post ) || ! isset( $post->ID ) || ! function_exists( 'get_post_meta' ) ) {
			return $the_date;
		}
		$attribution = \get_post_meta( (int) $post->ID, '_wpbot_attribution', true );
		if ( '' === $attribution ) {
			return $the_date;
		}
		return trim( $the_date . ' · ' . $attribution );
	}

	/**
	 * Plugin activation: create the idempotency table.
	 *
	 * @return void
	 */
	public static function activate() {
		Idempotency::install();

		if ( false === get_option( 'wpbot_assistant_db_version', false ) ) {
			add_option( 'wpbot_assistant_db_version', WPBOT_IDEMPOTENCY_DB_VERSION, '', false );
		} else {
			update_option( 'wpbot_assistant_db_version', WPBOT_IDEMPOTENCY_DB_VERSION );
		}
	}

	/**
	 * Plugin deactivation. No destructive cleanup happens here.
	 *
	 * @return void
	 */
	public static function deactivate() {
		// Intentionally empty: deactivation must never destroy idempotency records.
	}

	/**
	 * Current UTC time as ISO-8601 with a trailing "Z".
	 *
	 * @return string
	 */
	public static function now_gmt() {
		return gmdate( 'Y-m-d\TH:i:s\Z' );
	}
}
