<?php
/**
 * Admin settings: connect this site to a WP Bot Assistant Relay.
 *
 * Flow (docs/wordpress-api.md / pairing):
 *   1. The Relay admin generates a one-time string `wpbot1:<base64url>`.
 *   2. This page parses it, creates a dedicated Application Password for the
 *      current user, and POSTs the pairing payload to {relay}/pair.
 *   3. The Relay validates the code, verifies /health and /site, stores the
 *      encrypted credential, and returns the site id.
 *
 * Security: capability `manage_options`, nonce, HTTPS relay only, no secrets
 * echoed back or logged.
 *
 * @package WPBot\Assistant
 */

namespace WPBot\Assistant;

defined( 'ABSPATH' ) || exit;

/**
 * Registers the "WP Bot Assistant" settings page and handles pairing.
 */
final class Admin_Settings {

	/**
	 * Option holding the connected relay metadata.
	 */
	public const OPTION = 'wpbot_relay';

	/**
	 * Option holding the 10-char random route secret (hides the REST namespace).
	 */
	public const ROUTE_SECRET_OPTION = 'wpbot_route_secret';

	/**
	 * Unambiguous alphabet for the route secret (excludes I/O/0/1).
	 */
	private const ROUTE_SECRET_ALPHABET = '23456789ABCDEFGHJKLMNPQRSTUVWXYZ';

	/**
	 * Pairing string prefix emitted by the Relay.
	 */
	public const PAIRING_PREFIX = 'wpbot1:';

	/**
	 * Ensure a 10-char route secret exists (activation / upgrade).
	 *
	 * @return void
	 */
	public static function ensure_route_secret() {
		self::route_secret();
	}

	/**
	 * Return the 10-char route secret, generating and persisting it if missing.
	 *
	 * @return string
	 */
	public static function route_secret() {
		$secret = get_option( self::ROUTE_SECRET_OPTION, '' );
		if ( ! is_string( $secret ) || 10 !== strlen( $secret ) ) {
			$secret = self::generate_route_secret();
			update_option( self::ROUTE_SECRET_OPTION, $secret, false );
		}

		return $secret;
	}

	/**
	 * REST namespace including the secret segment, e.g. wpbot/v1/AB12CD34EF.
	 *
	 * @return string
	 */
	public static function route_namespace() {
		return WPBOT_REST_NAMESPACE . '/' . self::route_secret();
	}

	/**
	 * Full REST base URL for display, e.g. https://site/wp-json/wpbot/v1/AB12CD34EF.
	 *
	 * @return string
	 */
	public static function rest_base_url() {
		return untrailingslashit( home_url( '/' ) ) . '/wp-json/' . self::route_namespace();
	}

	/**
	 * Generate a 10-char secret from an unambiguous alphabet.
	 *
	 * @return string
	 */
	private static function generate_route_secret() {
		$alphabet = self::ROUTE_SECRET_ALPHABET;
		$length   = strlen( $alphabet );
		$out      = '';

		try {
			$bytes = random_bytes( 10 );
		} catch ( \Exception $exception ) {
			$bytes = '';
			for ( $i = 0; $i < 10; $i++ ) {
				$bytes .= chr( mt_rand( 0, 255 ) );
			}
		}

		for ( $i = 0; $i < 10; $i++ ) {
			$out .= $alphabet[ ord( $bytes[ $i ] ) % $length ];
		}

		return $out;
	}

	/**
	 * Hook registration.
	 *
	 * @return void
	 */
	public static function boot() {
		add_action( 'admin_menu', array( __CLASS__, 'register_menu' ) );
		add_action( 'admin_post_wpbot_connect_relay', array( __CLASS__, 'handle_connect' ) );
		add_action( 'admin_post_wpbot_disconnect_relay', array( __CLASS__, 'handle_disconnect' ) );
	}

	/**
	 * Add the settings page under Settings.
	 *
	 * @return void
	 */
	public static function register_menu() {
		add_options_page(
			'WP Bot Assistant',
			'WP Bot Assistant',
			'manage_options',
			'wpbot-assistant',
			array( __CLASS__, 'render_page' )
		);
	}

	/**
	 * Parse a Relay pairing string.
	 *
	 * @param string $raw Pairing string.
	 * @return array|\WP_Error Array with relay_url and code, or WP_Error.
	 */
	public static function parse_pairing_string( $raw ) {
		$raw = trim( (string) $raw );
		if ( 0 !== strpos( $raw, self::PAIRING_PREFIX ) ) {
			return new \WP_Error( 'WPBOT_PAIRING_INVALID', '配对字符串前缀不正确，请从 Relay 管理台复制完整字符串。' );
		}

		$encoded = substr( $raw, strlen( self::PAIRING_PREFIX ) );
		$encoded = rtrim( $encoded, '=' );
		$encoded = strtr( $encoded, '-_', '+/' );
		$decoded = base64_decode( $encoded, true ); // phpcs:ignore WordPress.PHP.DiscouragedPHPFunctions.obfuscation_base64_decode
		if ( false === $decoded ) {
			return new \WP_Error( 'WPBOT_PAIRING_INVALID', '配对字符串编码不正确。' );
		}

		$data = json_decode( $decoded, true );
		if ( ! is_array( $data ) || ! isset( $data['u'], $data['c'] ) ) {
			return new \WP_Error( 'WPBOT_PAIRING_INVALID', '配对字符串内容不完整。' );
		}

		$relay_url = self::validate_relay_url( (string) $data['u'] );
		if ( is_wp_error( $relay_url ) ) {
			return $relay_url;
		}

		$code = strtoupper( preg_replace( '/[^A-Za-z0-9]/', '', (string) $data['c'] ) );
		if ( 10 !== strlen( $code ) ) {
			return new \WP_Error( 'WPBOT_PAIRING_INVALID', '配对码格式不正确。' );
		}

		return array(
			'relay_url' => $relay_url,
			'code'      => $code,
		);
	}

	/**
	 * Validate the relay origin: HTTPS, host present, no userinfo/query/fragment.
	 *
	 * @param string $raw Relay URL.
	 * @return string|\WP_Error Normalized origin or WP_Error.
	 */
	private static function validate_relay_url( $raw ) {
		$parts = parse_url( trim( $raw ) ); // phpcs:ignore WordPress.WP.AlternativeFunctions.parse_url_parse_url
		if ( ! is_array( $parts ) || empty( $parts['scheme'] ) || empty( $parts['host'] ) ) {
			return new \WP_Error( 'WPBOT_PAIRING_INVALID', 'Relay 地址不合法。' );
		}
		if ( 'https' !== strtolower( $parts['scheme'] ) ) {
			return new \WP_Error( 'WPBOT_PAIRING_HTTPS_REQUIRED', 'Relay 地址必须使用 HTTPS。' );
		}
		if ( isset( $parts['user'] ) || isset( $parts['pass'] ) ) {
			return new \WP_Error( 'WPBOT_PAIRING_INVALID', 'Relay 地址不得包含凭据。' );
		}
		if ( isset( $parts['query'] ) || isset( $parts['fragment'] ) ) {
			return new \WP_Error( 'WPBOT_PAIRING_INVALID', 'Relay 地址不得包含查询串或片段。' );
		}

		$path = isset( $parts['path'] ) ? rtrim( (string) $parts['path'], '/' ) : '';
		if ( '' !== $path ) {
			return new \WP_Error( 'WPBOT_PAIRING_INVALID', 'Relay 地址必须是站点根地址。' );
		}

		return 'https://' . strtolower( $parts['host'] ) . ( isset( $parts['port'] ) ? ':' . (int) $parts['port'] : '' );
	}

	/**
	 * Handle the connect form.
	 *
	 * @return void
	 */
	public static function handle_connect() {
		if ( ! current_user_can( 'manage_options' ) ) {
			wp_die( esc_html__( '权限不足。', 'wpbot-assistant' ), 403 );
		}
		check_admin_referer( 'wpbot_connect_relay' );

		$raw    = isset( $_POST['wpbot_pairing_string'] ) ? wp_unslash( (string) $_POST['wpbot_pairing_string'] ) : '';
		$parsed = self::parse_pairing_string( $raw );
		if ( is_wp_error( $parsed ) ) {
			self::redirect( 'error', $parsed->get_error_code() );
		}
		if ( ! class_exists( 'WP_Application_Passwords' ) ) {
			self::redirect( 'error', 'WPBOT_NO_APP_PASSWORDS' );
		}

		$created = \WP_Application_Passwords::create_new_application_password(
			get_current_user_id(),
			array( 'name' => 'WP Bot Assistant Relay' )
		);
		if ( is_wp_error( $created ) ) {
			self::redirect( 'error', 'WPBOT_APP_PASSWORD_FAILED' );
		}
		list( $app_password, $item ) = $created;

		$user = wp_get_current_user();
		$body = array(
			'pairing_code'   => $parsed['code'],
			'route_secret'   => self::route_secret(),
			'site_url'       => home_url( '/' ),
			'site_name'      => get_bloginfo( 'name' ),
			'wp_version'     => get_bloginfo( 'version' ),
			'plugin_version' => defined( 'WPBOT_ASSISTANT_VERSION' ) ? WPBOT_ASSISTANT_VERSION : '',
			'username'       => isset( $user->user_login ) ? (string) $user->user_login : '',
			'app_password'   => $app_password,
		);

		$response = wp_remote_post(
			$parsed['relay_url'] . '/pair',
			array(
				'timeout'     => 20,
				'redirection' => 0,
				'sslverify'   => true,
				'headers'     => array(
					'Content-Type' => 'application/json',
					'Accept'       => 'application/json',
				),
				'body'        => wp_json_encode( $body ),
			)
		);

		$relay_error = '';
		if ( is_wp_error( $response ) ) {
			$relay_error = 'WPBOT_RELAY_UNREACHABLE';
		} else {
			$status = (int) wp_remote_retrieve_response_code( $response );
			$data   = json_decode( (string) wp_remote_retrieve_body( $response ), true );
			if ( 200 !== $status || ! is_array( $data ) || empty( $data['site_id'] ) ) {
				$relay_error = isset( $data['error']['code'] ) ? (string) $data['error']['code'] : 'WPBOT_RELAY_REJECTED';
			}
		}

		if ( '' !== $relay_error ) {
			// 失败时撤销刚创建的应用密码，避免留下孤立凭据。
			if ( isset( $item['uuid'] ) ) {
				\WP_Application_Passwords::delete_application_password( get_current_user_id(), $item['uuid'] );
			}
			self::redirect( 'error', $relay_error );
		}

		update_option(
			self::OPTION,
			array(
				'url'          => $parsed['relay_url'],
				'site_id'      => (int) $data['site_id'],
				'connected_at' => gmdate( 'c' ),
			),
			false
		);
		self::redirect( 'connected', '' );
	}

	/**
	 * Disconnect this site from the relay (local option only).
	 *
	 * @return void
	 */
	public static function handle_disconnect() {
		if ( ! current_user_can( 'manage_options' ) ) {
			wp_die( esc_html__( '权限不足。', 'wpbot-assistant' ), 403 );
		}
		check_admin_referer( 'wpbot_disconnect_relay' );
		delete_option( self::OPTION );
		self::redirect( 'disconnected', '' );
	}

	/**
	 * Redirect back to the settings page with a status code.
	 *
	 * @param string $status Status flag.
	 * @param string $code   Error code.
	 * @return void
	 */
	private static function redirect( $status, $code ) {
		$args = array(
			'page'         => 'wpbot-assistant',
			'wpbot_status' => sanitize_key( $status ),
		);
		if ( '' !== $code ) {
			$args['wpbot_error'] = sanitize_key( $code );
		}
		wp_safe_redirect( add_query_arg( $args, admin_url( 'options-general.php' ) ) );
		exit;
	}

	/**
	 * Render the settings page.
	 *
	 * @return void
	 */
	public static function render_page() {
		if ( ! current_user_can( 'manage_options' ) ) {
			return;
		}
		$connected = get_option( self::OPTION );
		$status    = isset( $_GET['wpbot_status'] ) ? sanitize_key( wp_unslash( (string) $_GET['wpbot_status'] ) ) : ''; // phpcs:ignore WordPress.Security.NonceVerification.Recommended
		$error     = isset( $_GET['wpbot_error'] ) ? sanitize_key( wp_unslash( (string) $_GET['wpbot_error'] ) ) : ''; // phpcs:ignore WordPress.Security.NonceVerification.Recommended
		?>
		<div class="wrap">
			<h1><?php echo esc_html( 'WP Bot Assistant' ); ?></h1>
			<?php if ( 'connected' === $status ) : ?>
				<div class="notice notice-success"><p><?php echo esc_html( '已成功连接 Relay。' ); ?></p></div>
			<?php elseif ( 'disconnected' === $status ) : ?>
				<div class="notice notice-success"><p><?php echo esc_html( '已解除本机连接状态（Relay 侧站点仍保留，可在 Relay 管理台删除）。' ); ?></p></div>
			<?php elseif ( 'error' === $status ) : ?>
				<div class="notice notice-error"><p>
					<?php echo esc_html( '连接失败：' ); ?>
					<code><?php echo esc_html( '' !== $error ? $error : 'WPBOT_UNKNOWN' ); ?></code>
				</p></div>
			<?php endif; ?>

			<?php if ( is_array( $connected ) && ! empty( $connected['url'] ) ) : ?>
				<h2><?php echo esc_html( '当前连接' ); ?></h2>
				<table class="form-table">
					<tr><th><?php echo esc_html( 'Relay 地址' ); ?></th><td><code><?php echo esc_html( (string) $connected['url'] ); ?></code></td></tr>
					<tr><th><?php echo esc_html( '站点 ID' ); ?></th><td><?php echo esc_html( (string) (int) ( $connected['site_id'] ?? 0 ) ); ?></td></tr>
					<tr><th><?php echo esc_html( '连接时间' ); ?></th><td><?php echo esc_html( (string) ( $connected['connected_at'] ?? '' ) ); ?></td></tr>
				</table>
				<form method="post" action="<?php echo esc_url( admin_url( 'admin-post.php' ) ); ?>">
					<input type="hidden" name="action" value="wpbot_disconnect_relay">
					<?php wp_nonce_field( 'wpbot_disconnect_relay' ); ?>
					<?php submit_button( '解除本机连接', 'secondary', 'submit', false ); ?>
				</form>
			<?php endif; ?>

			<h2><?php echo esc_html( '站点 REST 地址' ); ?></h2>
			<p><?php echo esc_html( '随机路径前缀用于隐藏端点；Relay 通过配对自动获取，手工注册时请把此地址填给 Relay。' ); ?></p>
			<code><?php echo esc_html( self::rest_base_url() ); ?></code>

			<h2><?php echo esc_html( '连接 Relay' ); ?></h2>
			<p><?php echo esc_html( '在 Relay 管理台「WordPress 配对」生成一次性字符串，粘贴到下面。Relay 会验证站点并保存专用 Application Password（不会回显）。' ); ?></p>
			<form method="post" action="<?php echo esc_url( admin_url( 'admin-post.php' ) ); ?>">
				<input type="hidden" name="action" value="wpbot_connect_relay">
				<?php wp_nonce_field( 'wpbot_connect_relay' ); ?>
				<textarea name="wpbot_pairing_string" rows="4" class="large-text code" required placeholder="wpbot1:..."></textarea>
				<?php submit_button( '连接 Relay', 'primary', 'submit', false ); ?>
			</form>
		</div>
		<?php
	}
}
