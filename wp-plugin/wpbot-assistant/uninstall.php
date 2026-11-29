<?php
/**
 * Uninstall routine for WP Bot Assistant.
 *
 * Removes plugin-owned tables. Audit/operations data is intentionally NOT
 * dropped blindly: future `*_ops` tables need an explicit retention decision
 * before they may be discarded on uninstall.
 *
 * @package WPBot\Assistant
 */

if ( ! defined( 'WP_UNINSTALL_PLUGIN' ) ) {
	exit;
}

global $wpdb;

$wpbot_tables = array( 'wpbot_idempotency' );

$wpbot_prefixes = array( $wpdb->prefix );

// Multisite: activation runs per site, so clean every site prefix.
if ( function_exists( 'is_multisite' ) && is_multisite() && function_exists( 'get_sites' ) ) {
	$wpbot_site_ids = get_sites(
		array(
			'fields' => 'ids',
			'number' => 0,
		)
	);

	foreach ( (array) $wpbot_site_ids as $wpbot_site_id ) {
		if ( method_exists( $wpdb, 'get_blog_prefix' ) ) {
			$wpbot_prefixes[] = $wpdb->get_blog_prefix( (int) $wpbot_site_id );
		}
	}

	$wpbot_prefixes = array_values( array_unique( $wpbot_prefixes ) );
}

foreach ( $wpbot_prefixes as $wpbot_prefix ) {
	foreach ( $wpbot_tables as $wpbot_table ) {
		$wpbot_table_name = $wpbot_prefix . $wpbot_table;
		// Identifier placeholder (%i, WP 6.2+) keeps the statement prepared.
		$wpdb->query( $wpdb->prepare( 'DROP TABLE IF EXISTS %i', $wpbot_table_name ) ); // phpcs:ignore WordPress.DB.DirectDatabaseQuery
	}
}

delete_option( 'wpbot_assistant_db_version' );
