<?php
/**
 * POST /wp-json/wpbot/v1/{secret}/media — 上传媒体（图片）。
 *
 * @package WPBot\Assistant
 */

namespace WPBot\Assistant\Rest;

use WPBot\Assistant\Idempotency;
use WPBot\Assistant\Request_Context;
use WPBot\Assistant\Error;

defined( 'ABSPATH' ) || exit;

/**
 * 接收 base64 媒体并创建 WordPress 附件；要求 upload_files 能力。
 */
final class Media_Controller extends Rest_Controller {

	/**
	 * 允许上传的 MIME 类型：图片、音频、视频与常见文档。
	 *
	 * @var string[]
	 */
	private const ALLOWED_MIME_TYPES = array(
		'image/jpeg', 'image/png', 'image/gif', 'image/webp', 'image/bmp',
		'audio/mpeg', 'audio/mp4', 'audio/aac', 'audio/ogg', 'audio/wav', 'audio/x-wav',
		'audio/amr', 'audio/silk', 'audio/webm',
		'video/mp4', 'video/quicktime', 'video/webm',
		'application/pdf', 'application/zip', 'text/plain',
	);

	/**
	 * 允许的字段。
	 *
	 * @var string[]
	 */
	private const MEDIA_FIELDS = array( 'filename', 'mime_type', 'data_base64', 'alt_text' );

	/**
	 * 图片大小上限（字节，10 MiB）。
	 */
	private const MAX_IMAGE_BYTES = 10 * 1024 * 1024;

	/**
	 * 音频/视频/文档大小上限（字节，32 MiB）。
	 */
	private const MAX_MEDIA_BYTES = 32 * 1024 * 1024;

	/**
	 * Register POST /media.
	 *
	 * @return void
	 */
	public function register_routes() {
		$this->register_route( '/media', 'POST', array( $this, 'upload_media' ), array( $this, 'permission_upload_files' ) );
	}

	/**
	 * Permission callback: authenticated + upload_files.
	 *
	 * @param \WP_REST_Request $request REST request.
	 * @return bool|\WP_Error
	 */
	public function permission_upload_files( $request ) {
		return $this->permission_for_capability( $request, 'upload_files' );
	}

	/**
	 * Handle POST /media.
	 *
	 * @param \WP_REST_Request $request REST request.
	 * @return \WP_REST_Response|\WP_Error
	 */
	public function upload_media( $request ) {
		// 上传时才放宽 MIME 白名单：避免在插件启动阶段挂全局过滤器。
		add_filter( 'upload_mimes', array( \WPBot\Assistant\Plugin::class, 'allow_extra_upload_mimes' ) );

		$context = Request_Context::from_request( $request );

		$size_error = $context->assert_body_size( WPBOT_MAX_MEDIA_BYTES );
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

		$unknown = $context->reject_unknown_fields( $payload, self::MEDIA_FIELDS );
		if ( null !== $unknown ) {
			return $unknown;
		}

		$user_id      = (int) get_current_user_id();
		$request_hash = Idempotency::hash_request( $payload );

		$existing = Idempotency::find( $user_id, Idempotency::SCOPE_MEDIA_UPLOAD, $idempotency_key );
		if ( null !== $existing ) {
			return $this->replay_or_conflict( $context, $existing, $request_hash );
		}

		$validated = $this->validate_payload( $context, $payload );
		if ( $validated instanceof \WP_Error ) {
			return $validated;
		}

		$bits = \wp_upload_bits( $validated['filename'], null, $validated['data'] );
		if ( ! is_array( $bits ) || ! empty( $bits['error'] ) || empty( $bits['file'] ) ) {
			return Error::make( 'WP_UPSTREAM_ERROR', $context->request_id(), array( 'filename' => $validated['filename'] ) );
		}

		$attachment = array(
			'post_mime_type' => $validated['mime_type'],
			'post_title'     => preg_replace( '/\.[^.]+$/', '', $validated['filename'] ),
			'post_status'    => 'inherit',
			'post_content'   => '',
		);
		$attachment_id = \wp_insert_attachment( $attachment, $bits['file'], 0, true );
		if ( ! is_int( $attachment_id ) || $attachment_id < 1 ) {
			return Error::make( 'WP_UPSTREAM_ERROR', $context->request_id(), array( 'filename' => $validated['filename'] ) );
		}

		if ( function_exists( 'wp_generate_attachment_metadata' ) ) {
			$metadata = \wp_generate_attachment_metadata( $attachment_id, $bits['file'] );
			if ( function_exists( 'wp_update_attachment_metadata' ) ) {
				\wp_update_attachment_metadata( $attachment_id, $metadata );
			}
		}

		if ( '' !== $validated['alt_text'] && function_exists( 'update_post_meta' ) ) {
			\update_post_meta( $attachment_id, '_wp_attachment_image_alt', $validated['alt_text'] );
		}

		$url = function_exists( 'wp_get_attachment_url' ) ? \wp_get_attachment_url( $attachment_id ) : '';

		$body = array(
			'id'        => $attachment_id,
			'url'       => is_string( $url ) ? $url : '',
			'mime_type' => $validated['mime_type'],
			'size'      => strlen( $validated['data'] ),
			'filename'  => $validated['filename'],
		);
		$encoded = wp_json_encode( $body );
		if ( ! is_string( $encoded ) ) {
			return Error::make( 'WP_UPSTREAM_ERROR', $context->request_id(), array( 'filename' => $validated['filename'] ) );
		}

		Idempotency::store( $user_id, Idempotency::SCOPE_MEDIA_UPLOAD, $idempotency_key, $request_hash, 201, $encoded );

		return $this->success( $context, $body, 201 );
	}

	/**
	 * Validate filename/mime/base64 and decode the payload.
	 *
	 * @param Request_Context $context Request context.
	 * @param array           $payload Decoded body.
	 * @return array|\WP_Error array{filename,mime_type,data,alt_text}
	 */
	private function validate_payload( Request_Context $context, array $payload ) {
		foreach ( array( 'filename', 'mime_type', 'data_base64' ) as $field ) {
			if ( ! array_key_exists( $field, $payload ) || ! is_string( $payload[ $field ] ) || '' === $payload[ $field ] ) {
				return $this->invalid_param( $context, $field );
			}
		}

		$filename = sanitize_file_name( (string) $payload['filename'] );
		if ( '' === $filename || strlen( $filename ) > 200 ) {
			return $this->invalid_param( $context, 'filename' );
		}

		$mime_type = strtolower( (string) $payload['mime_type'] );
		if ( ! in_array( $mime_type, self::ALLOWED_MIME_TYPES, true ) ) {
			return $this->invalid_param( $context, 'mime_type' );
		}

		$data = base64_decode( (string) $payload['data_base64'], true ); // phpcs:ignore WordPress.PHP.DiscouragedPHPFunctions.obfuscation_base64_decode
		if ( false === $data ) {
			return $this->invalid_param( $context, 'data_base64' );
		}
		$limit = 0 === strpos( $mime_type, 'image/' ) ? self::MAX_IMAGE_BYTES : self::MAX_MEDIA_BYTES;
		if ( strlen( $data ) > $limit ) {
			return Error::make( 'WP_BODY_TOO_LARGE', $context->request_id(), array( 'max' => $limit ) );
		}
		if ( strlen( $data ) < 1 ) {
			return $this->invalid_param( $context, 'data_base64' );
		}

		$alt_text = array_key_exists( 'alt_text', $payload ) && is_string( $payload['alt_text'] ) ? $payload['alt_text'] : '';

		return array(
			'filename' => $filename,
			'mime_type' => $mime_type,
			'data'      => $data,
			'alt_text'  => $alt_text,
		);
	}
}
