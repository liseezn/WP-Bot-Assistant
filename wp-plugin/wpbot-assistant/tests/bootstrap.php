<?php
/**
 * WordPress stubs for the wpbot-assistant test suite.
 *
 * The suite must run on plain PHP CLI: no WordPress, no database, no composer,
 * no PHPUnit. Only the APIs used by the plugin (and by these tests) are stubbed.
 *
 * @package WPBot\Assistant\Tests
 */

error_reporting( E_ALL );
ini_set( 'display_errors', '1' );

if ( ! defined( 'ABSPATH' ) ) {
	define( 'ABSPATH', __DIR__ . '/fake-wordpress/' );
}
if ( ! defined( 'ARRAY_A' ) ) {
	define( 'ARRAY_A', 'ARRAY_A' );
}
if ( ! defined( 'OBJECT' ) ) {
	define( 'OBJECT', 'OBJECT' );
}

$GLOBALS['wp_version'] = '6.8.2';

/**
 * In-memory $wpdb replacement.
 *
 * Only the queries issued by WPBot\Assistant\Idempotency are interpreted.
 */
class WPBot_Test_WPDB {

	/** @var string */
	public $prefix = 'wp_';

	/** @var string */
	public $last_error = '';

	/** @var array<string,array<int,array<string,mixed>>> */
	public $tables = array();

	/** @var string[] */
	public $queries = array();

	/** @var int */
	private $next_id = 1;

	/**
	 * @return string
	 */
	public function get_charset_collate() {
		return 'DEFAULT CHARACTER SET utf8mb4 COLLATE utf8mb4_unicode_ci';
	}

	/**
	 * @param bool $allow_bail Unused.
	 * @return bool
	 */
	public function check_connection( $allow_bail = true ) {
		return empty( $GLOBALS['wpbot_test']['db_down'] );
	}

	/**
	 * @param string $query SQL with placeholders.
	 * @param mixed  ...$args Values or a single array of values.
	 * @return string
	 */
	public function prepare( $query, ...$args ) {
		if ( 1 === count( $args ) && is_array( $args[0] ) ) {
			$args = $args[0];
		}

		$index = 0;

		return preg_replace_callback(
			'/%[sdfi]/',
			static function ( $matches ) use ( &$index, $args ) {
				$value = array_key_exists( $index, $args ) ? $args[ $index ] : '';
				++$index;

				if ( '%d' === $matches[0] ) {
					return (string) (int) $value;
				}
				if ( '%f' === $matches[0] ) {
					return (string) (float) $value;
				}
				if ( '%i' === $matches[0] ) {
					return '`' . str_replace( '`', '', (string) $value ) . '`';
				}

				return "'" . addcslashes( (string) $value, "\\'" ) . "'";
			},
			(string) $query
		);
	}

	/**
	 * @param string $sql SQL.
	 * @return int
	 */
	public function query( $sql ) {
		$this->queries[] = (string) $sql;

		if ( preg_match( '/^\s*DROP TABLE IF EXISTS\s+(\S+)/i', $sql, $matches ) ) {
			$table = trim( $matches[1], '`' );
			unset( $this->tables[ $table ] );

			return 0;
		}

		if ( preg_match( '/^\s*DELETE FROM\s+(\S+)/i', $sql, $matches ) ) {
			$table = $matches[1];
			if ( ! isset( $this->tables[ $table ] ) ) {
				return 0;
			}

			$threshold = null;
			if ( preg_match( "/created_at\s*<\s*'([^']*)'/i", $sql, $threshold_match ) ) {
				$threshold = $threshold_match[1];
			}

			$before = count( $this->tables[ $table ] );
			if ( null !== $threshold ) {
				$this->tables[ $table ] = array_values(
					array_filter(
						$this->tables[ $table ],
						static function ( $row ) use ( $threshold ) {
							return ! isset( $row['created_at'] ) || (string) $row['created_at'] >= $threshold;
						}
					)
				);
			}

			return $before - count( $this->tables[ $table ] );
		}

		return 0;
	}

	/**
	 * @param string     $table  Table name.
	 * @param array      $data   Row.
	 * @param array|null $format Formats (ignored).
	 * @return int|false
	 */
	public function insert( $table, $data, $format = null ) {
		if ( ! isset( $this->tables[ $table ] ) ) {
			$this->tables[ $table ] = array();
		}

		foreach ( $this->tables[ $table ] as $row ) {
			if ( (int) $row['user_id'] === (int) $data['user_id']
				&& (string) $row['scope'] === (string) $data['scope']
				&& (string) $row['idem_key'] === (string) $data['idem_key'] ) {
				$this->last_error = 'Duplicate entry for wpbot_user_scope_key';

				return false;
			}
		}

		$data['id'] = $this->next_id++;
		$this->tables[ $table ][] = $data;

		return 1;
	}

	/**
	 * @param string $sql    SQL.
	 * @param string $output ARRAY_A or OBJECT.
	 * @return array|object|null
	 */
	public function get_row( $sql, $output = OBJECT ) {
		$this->queries[] = (string) $sql;

		if ( ! preg_match( '/FROM\s+(\S+)/i', $sql, $matches ) ) {
			return null;
		}

		$table = $matches[1];
		if ( ! isset( $this->tables[ $table ] ) ) {
			return null;
		}

		$conditions = $this->extract_conditions( (string) $sql );
		foreach ( $this->tables[ $table ] as $row ) {
			$matched = true;
			foreach ( $conditions as $condition ) {
				list( $column, $operator, $value ) = $condition;
				if ( ! array_key_exists( $column, $row ) ) {
					$matched = false;
					break;
				}

				$actual = (string) $row[ $column ];
				if ( '=' === $operator && $actual !== (string) $value ) {
					$matched = false;
					break;
				}
				if ( '>=' === $operator && $actual < (string) $value ) {
					$matched = false;
					break;
				}
				if ( '<' === $operator && $actual >= (string) $value ) {
					$matched = false;
					break;
				}
			}

			if ( $matched ) {
				return ARRAY_A === $output ? $row : (object) $row;
			}
		}

		return null;
	}

	/**
	 * Extract simple `column op value` comparisons from a prepared query.
	 *
	 * @param string $sql SQL.
	 * @return array<int,array{0:string,1:string,2:string}>
	 */
	private function extract_conditions( $sql ) {
		$conditions = array();

		if ( preg_match_all( "/\b([A-Za-z_][A-Za-z0-9_]*)\s*(>=|=|<)\s*('([^']*)'|(-?\d+))/", $sql, $matches, PREG_SET_ORDER ) ) {
			foreach ( $matches as $match ) {
				$value = '' !== $match[4] ? $match[4] : $match[5];
				if ( in_array( $match[1], array( 'SELECT', 'limit' ), true ) ) {
					continue;
				}
				$conditions[] = array( $match[1], $match[2], $value );
			}
		}

		return $conditions;
	}

	/**
	 * @param string $sql SQL.
	 * @return string|null
	 */
	public function get_var( $sql ) {
		$this->queries[] = (string) $sql;

		if ( ! empty( $GLOBALS['wpbot_test']['db_down'] ) ) {
			return null;
		}

		return '1';
	}
}

/**
 * WP_Error stand-in.
 */
class WP_Error {

	/** @var array<string,array<int,string>> */
	private $messages = array();

	/** @var array<string,array<int,mixed>> */
	private $data = array();

	/**
	 * @param string $code    Error code.
	 * @param string $message Error message.
	 * @param mixed  $data    Error data.
	 */
	public function __construct( $code = '', $message = '', $data = '' ) {
		if ( '' !== (string) $code ) {
			$this->add( (string) $code, (string) $message, $data );
		}
	}

	/**
	 * @param string $code    Error code.
	 * @param string $message Error message.
	 * @param mixed  $data    Error data.
	 * @return void
	 */
	public function add( $code, $message, $data = '' ) {
		$code = (string) $code;
		if ( ! isset( $this->messages[ $code ] ) ) {
			$this->messages[ $code ] = array();
		}
		$this->messages[ $code ][] = (string) $message;
		$this->data[ $code ][]     = $data;
	}

	/**
	 * @return string[]
	 */
	public function get_error_codes() {
		return array_keys( $this->messages );
	}

	/**
	 * @param string $code Optional code.
	 * @return string
	 */
	public function get_error_code( $code = '' ) {
		$codes = $this->get_error_codes();
		if ( '' === $code ) {
			$code = isset( $codes[0] ) ? $codes[0] : '';
		}

		return in_array( $code, $codes, true ) ? $code : '';
	}

	/**
	 * @param string $code Optional code.
	 * @return string
	 */
	public function get_error_message( $code = '' ) {
		$code = $this->get_error_code( $code );
		if ( '' === $code || empty( $this->messages[ $code ] ) ) {
			return '';
		}

		return end( $this->messages[ $code ] );
	}

	/**
	 * @param string $code Optional code.
	 * @return mixed
	 */
	public function get_error_data( $code = '' ) {
		$code = $this->get_error_code( $code );
		if ( '' === $code || empty( $this->data[ $code ] ) ) {
			return '';
		}

		return end( $this->data[ $code ] );
	}

	/**
	 * @param string $code Optional code.
	 * @return bool
	 */
	public function has_errors( $code = '' ) {
		return '' !== $this->get_error_code( $code );
	}
}

/**
 * @param mixed $thing Candidate.
 * @return bool
 */
function is_wp_error( $thing ) {
	return $thing instanceof WP_Error;
}

/**
 * WP_REST_Request stand-in.
 */
class WP_REST_Request implements ArrayAccess {

	/** @var string */
	private $method = 'GET';

	/** @var string */
	private $route = '';

	/** @var array<string,string> */
	private $headers = array();

	/** @var array<string,mixed> */
	private $params = array();

	/** @var array<string,mixed> */
	private $query_params = array();

	/** @var array<string,mixed> */
	private $url_params = array();

	/** @var array<string,mixed> */
	private $body_params = array();

	/** @var array<string,mixed> */
	private $json_params = array();

	/** @var array<string,mixed> */
	private $attributes = array();

	/** @var string */
	private $body = '';

	/**
	 * @param string $method HTTP method.
	 * @param string $route  Route path.
	 * @param array  $attributes Request attributes (unused).
	 */
	public function __construct( $method = 'GET', $route = '', $attributes = array() ) {
		$this->method = strtoupper( (string) $method );
		$this->route  = (string) $route;
	}

	/**
	 * @return string
	 */
	public function get_method() {
		return $this->method;
	}

	/**
	 * @return string
	 */
	public function get_route() {
		return $this->route;
	}

	/**
	 * @param string $route Route.
	 * @return void
	 */
	public function set_route( $route ) {
		$this->route = (string) $route;
	}

	/**
	 * Mirrors WP_REST_Request::canonicalize_header_name() (lowercase, - => _).
	 *
	 * @param string $key Header name.
	 * @return string
	 */
	private static function canonicalize_header_name( $key ) {
		return str_replace( '-', '_', strtolower( (string) $key ) );
	}

	/**
	 * @param string $key Header name.
	 * @return string|null
	 */
	public function get_header( $key ) {
		$key = self::canonicalize_header_name( $key );

		if ( ! isset( $this->headers[ $key ] ) ) {
			return null;
		}

		return implode( ',', $this->headers[ $key ] );
	}

	/**
	 * @return array<string,string[]>
	 */
	public function get_headers() {
		return $this->headers;
	}

	/**
	 * @param string $key   Header name.
	 * @param string $value Header value.
	 * @return void
	 */
	public function set_header( $key, $value ) {
		$this->headers[ self::canonicalize_header_name( $key ) ] = (array) $value;
	}

	/**
	 * @param string $key Param name.
	 * @return mixed
	 */
	public function get_param( $key ) {
		return array_key_exists( $key, $this->params ) ? $this->params[ $key ] : null;
	}

	/**
	 * @param string $key   Param name.
	 * @param mixed  $value Param value.
	 * @return void
	 */
	public function set_param( $key, $value ) {
		$this->params[ $key ] = $value;
	}

	/**
	 * @return array<string,mixed>
	 */
	public function get_params() {
		return $this->params;
	}

	/**
	 * @return array<string,mixed>
	 */
	public function get_query_params() {
		return $this->query_params;
	}

	/**
	 * @return array<string,mixed>
	 */
	public function get_url_params() {
		return $this->url_params;
	}

	/**
	 * @param array $params URL params.
	 * @return void
	 */
	public function set_url_params( $params ) {
		$this->url_params = (array) $params;
		$this->params     = array_merge( $this->params, $this->url_params );
	}

	/**
	 * @param array $params Query params.
	 * @return void
	 */
	public function set_query_params( $params ) {
		$this->query_params = (array) $params;
		$this->params       = array_merge( $this->params, $this->query_params );
	}

	/**
	 * @return array<string,mixed>
	 */
	public function get_json_params() {
		return $this->json_params;
	}

	/**
	 * @param array $params JSON params.
	 * @return void
	 */
	public function set_json_params( $params ) {
		$this->json_params = (array) $params;
		$this->params      = array_merge( $this->params, $this->json_params );
	}

	/**
	 * @param array $params Body params.
	 * @return void
	 */
	public function set_body_params( $params ) {
		$this->body_params = (array) $params;
		$this->params      = array_merge( $this->params, $this->body_params );
	}

	/**
	 * @return string
	 */
	public function get_body() {
		return $this->body;
	}

	/**
	 * @param string $body Raw body.
	 * @return void
	 */
	public function set_body( $body ) {
		$this->body = (string) $body;
	}

	/**
	 * Mirrors WP_REST_Request::set_attributes().
	 *
	 * @param array $attributes Attributes.
	 * @return void
	 */
	public function set_attributes( $attributes ) {
		$this->attributes = (array) $attributes;
	}

	/**
	 * Mirrors WP_REST_Request::get_attributes().
	 *
	 * @return array<string,mixed>
	 */
	public function get_attributes() {
		return $this->attributes;
	}

	#[\ReturnTypeWillChange]
	public function offsetExists( $offset ) {
		return array_key_exists( $offset, $this->params );
	}

	#[\ReturnTypeWillChange]
	public function offsetGet( $offset ) {
		return $this->get_param( $offset );
	}

	#[\ReturnTypeWillChange]
	public function offsetSet( $offset, $value ) {
		$this->params[ $offset ] = $value;
	}

	#[\ReturnTypeWillChange]
	public function offsetUnset( $offset ) {
		unset( $this->params[ $offset ] );
	}
}

/**
 * WP_REST_Response stand-in.
 */
class WP_REST_Response {

	/** @var mixed */
	private $data;

	/** @var int */
	private $status;

	/** @var array<string,string> */
	private $headers;

	/**
	 * @param mixed $data    Response data.
	 * @param int   $status  HTTP status.
	 * @param array $headers Response headers.
	 */
	public function __construct( $data = null, $status = 200, $headers = array() ) {
		$this->data    = $data;
		$this->status  = (int) $status;
		$this->headers = (array) $headers;
	}

	/**
	 * @return mixed
	 */
	public function get_data() {
		return $this->data;
	}

	/**
	 * @param mixed $data Data.
	 * @return void
	 */
	public function set_data( $data ) {
		$this->data = $data;
	}

	/**
	 * @return int
	 */
	public function get_status() {
		return $this->status;
	}

	/**
	 * @param int $status Status.
	 * @return void
	 */
	public function set_status( $status ) {
		$this->status = (int) $status;
	}

	/**
	 * @return array<string,string>
	 */
	public function get_headers() {
		return $this->headers;
	}

	/**
	 * @param array $headers Headers.
	 * @return void
	 */
	public function set_headers( $headers ) {
		$this->headers = (array) $headers;
	}

	/**
	 * @param string $key   Header name.
	 * @param string $value Header value.
	 * @return void
	 */
	public function header( $key, $value ) {
		$this->headers[ $key ] = (string) $value;
	}
}

/**
 * WP_Post stand-in.
 */
class WP_Post {

	/** @var int */
	public $ID = 0;

	/** @var string */
	public $post_type = 'post';

	/** @var string */
	public $post_status = 'draft';

	/** @var string */
	public $post_title = '';

	/** @var string */
	public $post_content = '';

	/** @var string */
	public $post_excerpt = '';

	/** @var string */
	public $post_name = '';

	/** @var int */
	public $post_author = 0;

	/** @var string */
	public $post_date = '';

	/** @var string */
	public $post_date_gmt = '';

	/** @var string */
	public $post_modified = '';

	/** @var string */
	public $post_modified_gmt = '';

	/**
	 * @param array $data Properties.
	 */
	public function __construct( array $data = array() ) {
		foreach ( $data as $key => $value ) {
			$this->$key = $value;
		}
	}
}

/**
 * WP_Comment stand-in.
 */
class WP_Comment {

	/** @var int */
	public $comment_ID = 0;

	/** @var int */
	public $comment_post_ID = 0;

	/** @var string */
	public $comment_author = '';

	/** @var string */
	public $comment_author_email = '';

	/** @var string */
	public $comment_author_url = '';

	/** @var string */
	public $comment_author_IP = '';

	/** @var string */
	public $comment_date = '';

	/** @var string */
	public $comment_date_gmt = '';

	/** @var string */
	public $comment_content = '';

	/** @var int */
	public $comment_karma = 0;

	/** @var string */
	public $comment_approved = '1';

	/** @var string */
	public $comment_agent = '';

	/** @var string */
	public $comment_type = 'comment';

	/** @var int */
	public $comment_parent = 0;

	/** @var int */
	public $user_id = 0;

	/**
	 * @param array $data Properties.
	 */
	public function __construct( array $data = array() ) {
		foreach ( $data as $key => $value ) {
			$this->$key = $value;
		}
	}
}

/**
 * WP_Term stand-in.
 */
class WP_Term {

	/** @var int */
	public $term_id;

	/** @var string */
	public $name;

	/** @var string */
	public $taxonomy;

	/**
	 * @param int    $term_id  Term id.
	 * @param string $name     Term name.
	 * @param string $taxonomy Taxonomy.
	 */
	public function __construct( $term_id, $name, $taxonomy = 'category' ) {
		$this->term_id  = (int) $term_id;
		$this->name     = (string) $name;
		$this->taxonomy = (string) $taxonomy;
	}
}

/**
 * WP_Query stand-in with just enough filtering for the plugin's list endpoint.
 */
class WP_Query {

	/** @var array */
	public $query_vars = array();

	/** @var array<int,WP_Post> */
	public $posts = array();

	/** @var int */
	public $found_posts = 0;

	/** @var int */
	public $max_num_pages = 0;

	/**
	 * @param array $args Query args.
	 */
	public function __construct( $args = array() ) {
		$state         = &wpbot_test_state();
		$this->query_vars                 = (array) $args;
		$state['last_query_args']         = (array) $args;

		$post_type = isset( $args['post_type'] ) ? $args['post_type'] : 'post';
		$status    = isset( $args['post_status'] ) ? $args['post_status'] : 'publish';
		$author    = isset( $args['author'] ) ? (int) $args['author'] : null;
		$search    = isset( $args['s'] ) ? (string) $args['s'] : '';

		$filtered = array();
		foreach ( $state['posts'] as $post ) {
			if ( ! $this->matches_post_type( $post, $post_type ) ) {
				continue;
			}
			if ( ! $this->matches_status( $post, $status ) ) {
				continue;
			}
			if ( null !== $author && (int) $post->post_author !== $author ) {
				continue;
			}
			if ( '' !== $search ) {
				$haystack = $post->post_title . ' ' . $post->post_content;
				if ( false === stripos( $haystack, $search ) ) {
					continue;
				}
			}
			if ( ! empty( $args['date_query'] ) && ! wpbot_test_date_query_matches( (string) $post->post_modified_gmt, $args['date_query'], 'post_modified_gmt' ) ) {
				continue;
			}
			$filtered[] = $post;
		}

		$orderby = isset( $args['orderby'] ) ? (string) $args['orderby'] : 'date';
		$order   = isset( $args['order'] ) ? strtoupper( (string) $args['order'] ) : 'DESC';

		usort(
			$filtered,
			static function ( $left, $right ) use ( $orderby, $order ) {
				if ( 'ID' === $orderby ) {
					$left_value  = (int) $left->ID;
					$right_value = (int) $right->ID;
				} elseif ( 'modified' === $orderby ) {
					$left_value  = (int) strtotime( $left->post_modified );
					$right_value = (int) strtotime( $right->post_modified );
				} else {
					$left_value  = (int) strtotime( $left->post_date );
					$right_value = (int) strtotime( $right->post_date );
					if ( $left_value === $right_value ) {
						$left_value  = (int) $left->ID;
						$right_value = (int) $right->ID;
					}
				}

				$comparison = $left_value <=> $right_value;

				return 'ASC' === $order ? $comparison : -$comparison;
			}
		);

		$this->found_posts = count( $filtered );

		$per_page = isset( $args['posts_per_page'] ) ? (int) $args['posts_per_page'] : 10;
		$paged    = isset( $args['paged'] ) ? max( 1, (int) $args['paged'] ) : 1;

		$this->max_num_pages = $per_page > 0 ? (int) ceil( $this->found_posts / $per_page ) : 0;

		$offset = ( $paged - 1 ) * $per_page;
		$page   = array_slice( $filtered, $offset, $per_page );

		$this->posts = array_values( $page );
	}

	/**
	 * @param WP_Post $post      Post.
	 * @param mixed   $post_type Type or list of types.
	 * @return bool
	 */
	private function matches_post_type( $post, $post_type ) {
		$types = is_array( $post_type ) ? $post_type : array( $post_type );

		return in_array( $post->post_type, $types, true );
	}

	/**
	 * @param WP_Post $post   Post.
	 * @param mixed   $status Status or list of statuses.
	 * @return bool
	 */
	private function matches_status( $post, $status ) {
		if ( is_array( $status ) ) {
			return in_array( $post->post_status, $status, true );
		}

		if ( 'any' === $status ) {
			return ! in_array( $post->post_status, array( 'trash', 'auto-draft' ), true );
		}

		return $post->post_status === $status;
	}
}

/**
 * Default test state.
 *
 * @return array
 */
function wpbot_test_state_defaults() {
	return array(
		'user'             => (object) array(
			'ID'           => 0,
			'display_name' => '',
			'roles'        => array(),
			'caps'         => array(),
		),
		'posts'            => array(),
		'next_post_id'     => 1,
		'comments'         => array(),
		'next_comment_id'  => 1,
		'comment_status_calls' => array(),
		'comment_status_fail'  => false,
		'terms'            => array(),
		'term_names'       => array(),
		'options'          => array(
			'timezone_string'     => 'Asia/Shanghai',
			'gmt_offset'          => 8,
			'permalink_structure' => '/%postname%/',
		),
		'transients'       => array(),
		'routes'           => array(),
		'hooks'            => array(),
		'activation_hooks' => array(),
		'insert_calls'     => 0,
		'insert_fail'      => false,
		'update_calls'     => array(),
		'update_fail'      => false,
		'update_noop'      => false,
		'post_locks'       => array(),
		'trash_calls'      => array(),
		'trash_fail'       => false,
		'db_down'          => false,
		'dbdelta'          => array(),
		'last_query_args'  => null,
		'kses_calls'       => 0,
		'is_ssl'           => true,
		'multisite'        => false,
	);
}

/**
 * Access test state by reference.
 *
 * @return array
 */
function &wpbot_test_state() {
	if ( ! isset( $GLOBALS['wpbot_test'] ) || ! is_array( $GLOBALS['wpbot_test'] ) ) {
		$GLOBALS['wpbot_test'] = wpbot_test_state_defaults();
	}

	return $GLOBALS['wpbot_test'];
}

/**
 * Reset state, options, posts and the fake database between tests.
 *
 * @return void
 */
function wpbot_test_reset() {
	$GLOBALS['wpbot_test'] = wpbot_test_state_defaults();
	$GLOBALS['wpdb']       = new WPBot_Test_WPDB();
}

/**
 * Editor-like capability set used by most tests.
 *
 * @return array<string,bool>
 */
function wpbot_test_editor_caps() {
	return array(
		'read'               => true,
		'edit_posts'         => true,
		'edit_others_posts'  => true,
		'edit_pages'         => true,
		'edit_others_pages'  => true,
		'publish_posts'      => true,
		'publish_pages'      => true,
		'moderate_comments'  => true,
		'delete_posts'       => true,
		'delete_others_posts' => true,
		'upload_files'       => false,
		'unfiltered_html'    => false,
	);
}

/**
 * Author-like capability set: may edit own posts only.
 *
 * @return array<string,bool>
 */
function wpbot_test_author_caps() {
	return array(
		'read'       => true,
		'edit_posts' => true,
		'upload_files' => true,
	);
}

/**
 * Subscriber-like capability set: read only.
 *
 * @return array<string,bool>
 */
function wpbot_test_subscriber_caps() {
	return array(
		'read' => true,
	);
}

/**
 * @param array  $caps         Capability map.
 * @param array  $roles        Roles.
 * @param string $display_name Display name.
 * @return void
 */
function wpbot_test_set_user( array $caps, array $roles = array( 'editor' ), $display_name = 'Bot Editor' ) {
	$state = &wpbot_test_state();

	$state['user'] = (object) array(
		'ID'           => 7,
		'display_name' => (string) $display_name,
		'roles'        => array_values( $roles ),
		'caps'         => array_merge( array( 'read' => true ), $caps ),
	);
}

/**
 * @return void
 */
function wpbot_test_logout() {
	$state         = &wpbot_test_state();
	$state['user'] = (object) array(
		'ID'           => 0,
		'display_name' => '',
		'roles'        => array(),
		'caps'         => array(),
	);
}

/**
 * Add a post to the fake database.
 *
 * @param array $args Post overrides.
 * @return int Post id.
 */
function wpbot_test_add_post( array $args = array() ) {
	$state = &wpbot_test_state();

	$id = isset( $args['ID'] ) ? (int) $args['ID'] : $state['next_post_id'];
	if ( $id >= $state['next_post_id'] ) {
		$state['next_post_id'] = $id + 1;
	}

	$now = isset( $args['post_date'] ) ? (string) $args['post_date'] : date( 'Y-m-d H:i:s' );

	$defaults = array(
		'ID'                => $id,
		'post_type'         => 'post',
		'post_status'       => 'draft',
		'post_title'        => '测试文章 ' . $id,
		'post_content'      => '<p>正文 ' . $id . '</p>',
		'post_excerpt'      => '',
		'post_name'         => 'post-' . $id,
		'post_author'       => 7,
		'post_date'         => $now,
		'post_date_gmt'     => '0000-00-00 00:00:00',
		'post_modified'     => $now,
		'post_modified_gmt' => '0000-00-00 00:00:00',
	);

	$post = new WP_Post( array_merge( $defaults, $args ) );
	$post->ID = $id;

	$state['posts'][ $id ] = $post;

	return $id;
}

/**
 * @return int
 */
function wpbot_test_post_count() {
	$state = &wpbot_test_state();

	return count( $state['posts'] );
}

/**
 * Add a comment to the fake database.
 *
 * @param array $args Comment overrides.
 * @return int Comment id.
 */
function wpbot_test_add_comment( array $args = array() ) {
	$state = &wpbot_test_state();

	$id = isset( $args['comment_ID'] ) ? (int) $args['comment_ID'] : $state['next_comment_id'];
	if ( $id >= $state['next_comment_id'] ) {
		$state['next_comment_id'] = $id + 1;
	}

	$now_gmt = isset( $args['comment_date_gmt'] ) ? (string) $args['comment_date_gmt'] : gmdate( 'Y-m-d H:i:s' );
	$now     = isset( $args['comment_date'] ) ? (string) $args['comment_date'] : date( 'Y-m-d H:i:s' );

	$defaults = array(
		'comment_ID'           => $id,
		'comment_post_ID'      => 1,
		'comment_author'       => '访客A',
		'comment_author_email' => 'alice@example.com',
		'comment_author_url'   => '',
		'comment_author_IP'    => '203.0.113.9',
		'comment_date'         => $now,
		'comment_date_gmt'     => $now_gmt,
		'comment_content'      => '请问这句话是什么意思？',
		'comment_karma'        => 0,
		'comment_approved'     => '1',
		'comment_agent'        => '',
		'comment_type'         => 'comment',
		'comment_parent'       => 0,
		'user_id'              => 0,
	);

	$comment      = new WP_Comment( array_merge( $defaults, $args ) );
	$comment->comment_ID = $id;

	$state['comments'][ $id ] = $comment;

	return $id;
}

/**
 * @return int
 */
function wpbot_test_comment_count() {
	$state = &wpbot_test_state();

	return count( $state['comments'] );
}

/**
 * Normalise comment_approved the way the plugin does.
 *
 * @param mixed $approved Raw comment_approved value.
 * @return string hold|approve|spam|trash.
 */
function wpbot_test_comment_status( $approved ) {
	$approved = (string) $approved;

	if ( '1' === $approved || 'approve' === $approved ) {
		return 'approve';
	}
	if ( 'spam' === $approved ) {
		return 'spam';
	}
	if ( 'trash' === $approved || 'post-trashed' === $approved ) {
		return 'trash';
	}

	return 'hold';
}

/**
 * Evaluate a WP_Date_Query-style clause list against a MySQL GMT value.
 *
 * Only the subset used by the plugin is supported: after/before with an
 * optional inclusive flag, column defaulting to the provided one.
 *
 * @param string $value      MySQL GMT datetime of the object.
 * @param mixed  $date_query Date query clauses.
 * @param string $column     Default column name.
 * @return bool
 */
function wpbot_test_date_query_matches( $value, $date_query, $column ) {
	if ( empty( $date_query ) || ! is_array( $date_query ) ) {
		return true;
	}

	$clauses = isset( $date_query[0] ) && is_array( $date_query[0] ) ? $date_query : array( $date_query );

	$time = strtotime( (string) $value . ' UTC' );
	if ( false === $time ) {
		return false;
	}

	foreach ( $clauses as $clause ) {
		if ( ! is_array( $clause ) ) {
			continue;
		}

		$clause_column = isset( $clause['column'] ) ? (string) $clause['column'] : (string) $column;
		if ( 'post_modified_gmt' !== $clause_column && 'comment_date_gmt' !== $clause_column ) {
			continue;
		}

		$inclusive = ! empty( $clause['inclusive'] );

		if ( isset( $clause['after'] ) ) {
			$after = strtotime( (string) $clause['after'] . ' UTC' );
			if ( false === $after ) {
				return false;
			}
			if ( $inclusive ? $time < $after : $time <= $after ) {
				return false;
			}
		}

		if ( isset( $clause['before'] ) ) {
			$before = strtotime( (string) $clause['before'] . ' UTC' );
			if ( false === $before ) {
				return false;
			}
			if ( $inclusive ? $time > $before : $time >= $before ) {
				return false;
			}
		}
	}

	return true;
}

/**
 * @param string $option  Option name.
 * @param mixed  $default Default value.
 * @return mixed
 */
function get_option( $option, $default = false ) {
	$state = &wpbot_test_state();

	if ( array_key_exists( $option, $state['options'] ) ) {
		return $state['options'][ $option ];
	}

	return $default;
}

/**
 * @param string $key Transient key.
 * @return mixed Stored value or false.
 */
function get_transient( $key ) {
	$state = &wpbot_test_state();
	$key   = (string) $key;

	return isset( $state['transients'][ $key ] ) ? $state['transients'][ $key ]['value'] : false;
}

/**
 * @param string $key        Transient key.
 * @param mixed  $value      Value.
 * @param int    $expiration Expiration in seconds (recorded only).
 * @return bool
 */
function set_transient( $key, $value, $expiration = 0 ) {
	$state = &wpbot_test_state();
	$key   = (string) $key;

	$state['transients'][ $key ] = array(
		'value'      => $value,
		'expiration' => (int) $expiration,
	);

	return true;
}

/**
 * @param string $key Transient key.
 * @return bool
 */
function delete_transient( $key ) {
	$state = &wpbot_test_state();
	$key   = (string) $key;
	unset( $state['transients'][ $key ] );

	return true;
}

/**
 * @param string $option   Option name.
 * @param mixed  $value    Value.
 * @param mixed  $deprecated Deprecated.
 * @param string $autoload Autoload flag.
 * @return bool
 */
function update_option( $option, $value, $deprecated = null, $autoload = null ) {
	$state = &wpbot_test_state();

	$state['options'][ $option ] = $value;

	return true;
}

/**
 * @param string $option   Option name.
 * @param mixed  $value    Value.
 * @param mixed  $deprecated Deprecated.
 * @param string $autoload Autoload flag.
 * @return bool
 */
function add_option( $option, $value = '', $deprecated = '', $autoload = 'yes' ) {
	$state = &wpbot_test_state();

	if ( array_key_exists( $option, $state['options'] ) ) {
		return false;
	}

	$state['options'][ $option ] = $value;

	return true;
}

/**
 * @param string $option Option name.
 * @return bool
 */
function delete_option( $option ) {
	$state = &wpbot_test_state();

	unset( $state['options'][ $option ] );

	return true;
}

/**
 * @param string $show Blog info field.
 * @return string
 */
function get_bloginfo( $show = '' ) {
	if ( 'version' === $show ) {
		return isset( $GLOBALS['wp_version'] ) ? (string) $GLOBALS['wp_version'] : '6.8.2';
	}
	if ( 'name' === $show ) {
		return '示例站点';
	}
	if ( 'description' === $show ) {
		return '测试站点';
	}

	return '';
}

/**
 * @param string $path Path.
 * @return string
 */
function site_url( $path = '' ) {
	return 'https://example.com' . (string) $path;
}

/**
 * @param string $path Path.
 * @return string
 */
function home_url( $path = '' ) {
	return 'https://example.com' . (string) $path;
}

/**
 * @param string $value Value.
 * @return string
 */
function untrailingslashit( $value ) {
	return rtrim( (string) $value, '/\\' );
}

/**
 * @return string
 */
function get_locale() {
	return 'zh_CN';
}

/**
 * @return bool
 */
function is_ssl() {
	$state = &wpbot_test_state();

	return ! empty( $state['is_ssl'] );
}

/**
 * @return bool
 */
function is_multisite() {
	$state = &wpbot_test_state();

	return ! empty( $state['multisite'] );
}

/**
 * Mirrors wp_timezone_string().
 *
 * @return string
 */
function wp_timezone_string() {
	$timezone_string = get_option( 'timezone_string' );

	if ( is_string( $timezone_string ) && '' !== $timezone_string ) {
		return $timezone_string;
	}

	$offset  = (float) get_option( 'gmt_offset', 0 );
	$hours   = (int) $offset;
	$minutes = (int) round( abs( $offset - $hours ) * 60 );
	$sign    = $offset < 0 ? '-' : '+';

	return sprintf( '%s%02d:%02d', $sign, abs( $hours ), $minutes );
}

/**
 * @return DateTimeZone
 */
function wp_timezone() {
	$timezone_string = wp_timezone_string();

	try {
		return new DateTimeZone( $timezone_string );
	} catch ( Exception $exception ) {
		return new DateTimeZone( 'UTC' );
	}
}

/**
 * Mirrors get_date_from_gmt(): UTC mysql date => site-local mysql date.
 *
 * @param string $gmt_time UTC date in mysql format.
 * @param string $format   Output format.
 * @return string
 */
function get_date_from_gmt( $gmt_time, $format = 'Y-m-d H:i:s' ) {
	try {
		$datetime = new DateTimeImmutable( (string) $gmt_time, new DateTimeZone( 'UTC' ) );
	} catch ( Exception $exception ) {
		return gmdate( $format, 0 );
	}

	return $datetime->setTimezone( wp_timezone() )->format( $format );
}

/**
 * @return int
 */
function get_current_user_id() {
	$state = &wpbot_test_state();

	return (int) $state['user']->ID;
}

/**
 * @return bool
 */
function is_user_logged_in() {
	return get_current_user_id() > 0;
}

/**
 * @return object
 */
function wp_get_current_user() {
	$state = &wpbot_test_state();

	return $state['user'];
}

/**
 * Minimal map_meta_cap-aware capability check.
 *
 * @param string $capability Capability.
 * @param mixed  ...$args    Object id for meta capabilities.
 * @return bool
 */
function current_user_can( $capability, ...$args ) {
	$state = &wpbot_test_state();
	$user  = $state['user'];

	if ( ! is_object( $user ) || empty( $user->ID ) ) {
		return false;
	}

	if ( in_array( $capability, array( 'edit_post', 'edit_page' ), true ) && isset( $args[0] ) ) {
		$post = get_post( $args[0] );
		if ( ! is_object( $post ) ) {
			return false;
		}

		$base   = 'edit_page' === $capability ? 'edit_pages' : 'edit_posts';
		$others = 'edit_page' === $capability ? 'edit_others_pages' : 'edit_others_posts';

		if ( empty( $user->caps[ $base ] ) ) {
			return false;
		}

		if ( (int) $post->post_author === (int) $user->ID ) {
			return true;
		}

		return ! empty( $user->caps[ $others ] );
	}

	if ( in_array( $capability, array( 'delete_post', 'delete_page' ), true ) && isset( $args[0] ) ) {
		$post = get_post( $args[0] );
		if ( ! is_object( $post ) ) {
			return false;
		}

		$base   = 'delete_page' === $capability ? 'delete_pages' : 'delete_posts';
		$others = 'delete_page' === $capability ? 'delete_others_pages' : 'delete_others_posts';

		if ( empty( $user->caps[ $base ] ) ) {
			return false;
		}

		if ( (int) $post->post_author === (int) $user->ID ) {
			return true;
		}

		return ! empty( $user->caps[ $others ] );
	}

	return ! empty( $user->caps[ $capability ] );
}

/**
 * @param mixed $post Post or id.
 * @return WP_Post|null
 */
function get_post( $post = null ) {
	$state = &wpbot_test_state();

	if ( $post instanceof WP_Post ) {
		$post = $post->ID;
	} elseif ( is_object( $post ) && isset( $post->ID ) ) {
		$post = $post->ID;
	}

	if ( ! is_numeric( $post ) ) {
		return null;
	}

	$id = (int) $post;

	return isset( $state['posts'][ $id ] ) ? $state['posts'][ $id ] : null;
}

/**
 * @param mixed $comment Comment object or id.
 * @return WP_Comment|null
 */
function get_comment( $comment = null ) {
	$state = &wpbot_test_state();

	if ( $comment instanceof WP_Comment ) {
		$comment = $comment->comment_ID;
	} elseif ( is_object( $comment ) && isset( $comment->comment_ID ) ) {
		$comment = $comment->comment_ID;
	}

	if ( ! is_numeric( $comment ) ) {
		return null;
	}

	$id = (int) $comment;

	return isset( $state['comments'][ $id ] ) ? $state['comments'][ $id ] : null;
}

/**
 * Minimal get_comments() replica: status/post/type/date/order/pagination.
 *
 * @param array|string $args Query args.
 * @return array|int
 */
function get_comments( $args = array() ) {
	$state = &wpbot_test_state();
	$args  = is_array( $args ) ? $args : array();

	$number = isset( $args['number'] ) ? (int) $args['number'] : 0;
	$offset = isset( $args['offset'] ) ? (int) $args['offset'] : 0;
	$count  = ! empty( $args['count'] );

	$status_arg = isset( $args['status'] ) ? $args['status'] : 'all';
	$statuses   = is_array( $status_arg )
		? array_map( 'strval', $status_arg )
		: preg_split( '/[\s,]+/', (string) $status_arg, -1, PREG_SPLIT_NO_EMPTY );
	if ( empty( $statuses ) ) {
		$statuses = array( 'all' );
	}

	$filtered = array();
	foreach ( $state['comments'] as $comment ) {
		if ( ! empty( $args['post_id'] ) && (int) $comment->comment_post_ID !== (int) $args['post_id'] ) {
			continue;
		}

		if ( isset( $args['type'] ) && 'comment' === $args['type'] ) {
			if ( ! in_array( (string) $comment->comment_type, array( '', 'comment' ), true ) ) {
				continue;
			}
		}

		if ( ! in_array( 'any', $statuses, true ) ) {
			$status  = wpbot_test_comment_status( $comment->comment_approved );
			$matched = false;
			foreach ( $statuses as $candidate ) {
				if ( 'all' === $candidate && in_array( $status, array( 'approve', 'hold' ), true ) ) {
					$matched = true;
				} elseif ( $candidate === $status ) {
					$matched = true;
				}
			}
			if ( ! $matched ) {
				continue;
			}
		}

		if ( ! empty( $args['date_query'] ) && ! wpbot_test_date_query_matches( (string) $comment->comment_date_gmt, $args['date_query'], 'comment_date_gmt' ) ) {
			continue;
		}

		$filtered[] = $comment;
	}

	$orderby = isset( $args['orderby'] ) ? (string) $args['orderby'] : 'comment_date_gmt';
	$order   = isset( $args['order'] ) && 'ASC' === strtoupper( (string) $args['order'] ) ? 'ASC' : 'DESC';

	usort(
		$filtered,
		static function ( $left, $right ) use ( $orderby, $order ) {
			if ( 'comment_ID' === $orderby ) {
				$left_value  = (int) $left->comment_ID;
				$right_value = (int) $right->comment_ID;
			} else {
				$left_value  = (int) strtotime( (string) $left->comment_date_gmt . ' UTC' );
				$right_value = (int) strtotime( (string) $right->comment_date_gmt . ' UTC' );
				if ( $left_value === $right_value ) {
					$left_value  = (int) $left->comment_ID;
					$right_value = (int) $right->comment_ID;
				}
			}

			$comparison = $left_value <=> $right_value;

			return 'ASC' === $order ? $comparison : -$comparison;
		}
	);

	if ( $count ) {
		return count( $filtered );
	}

	return array_slice( $filtered, $offset, $number > 0 ? $number : null );
}

/**
 * @param int        $comment_id   Comment id.
 * @param string     $comment_status Target status.
 * @param bool|string $wp_error     Unused; failures always return WP_Error in this stub.
 * @return bool|WP_Error
 */
function wp_set_comment_status( $comment_id, $comment_status, $wp_error = false ) {
	$state = &wpbot_test_state();

	$state['comment_status_calls'][] = array( (int) $comment_id, (string) $comment_status );

	if ( ! empty( $state['comment_status_fail'] ) ) {
		return new WP_Error( 'db_update_error', '模拟评论状态写入失败' );
	}

	$comment = get_comment( $comment_id );
	if ( ! is_object( $comment ) ) {
		return new WP_Error( 'invalid_comment', '评论不存在' );
	}

	switch ( (string) $comment_status ) {
		case 'approve':
			$comment->comment_approved = '1';
			break;
		case 'hold':
			$comment->comment_approved = '0';
			break;
		case 'spam':
			$comment->comment_approved = 'spam';
			break;
		case 'trash':
			$comment->comment_approved = 'trash';
			break;
		default:
			return new WP_Error( 'invalid_comment_status', '未知评论状态' );
	}

	return true;
}

/**
 * @param mixed $comment Comment object or id.
 * @param array $args    Unused.
 * @return string|false
 */
function get_comment_link( $comment = null, $args = array() ) {
	$comment = get_comment( $comment );

	if ( ! is_object( $comment ) ) {
		return false;
	}

	return 'https://example.com/?p=' . (int) $comment->comment_post_ID . '#comment-' . (int) $comment->comment_ID;
}

/**
 * @param string $format  Date format.
 * @param mixed  $comment Comment object or id.
 * @return string|false
 */
function get_comment_date( $format = '', $comment = null ) {
	$comment = get_comment( $comment );

	if ( ! is_object( $comment ) ) {
		return false;
	}

	$format    = '' === (string) $format ? 'Y-m-d' : (string) $format;
	$timestamp = strtotime( (string) $comment->comment_date );

	return false === $timestamp ? '' : date( $format, $timestamp );
}

/**
 * @param mixed $post Post object or id.
 * @return string
 */
function get_the_title( $post = 0 ) {
	if ( is_object( $post ) && isset( $post->post_title ) ) {
		return (string) $post->post_title;
	}

	$post = get_post( $post );

	return is_object( $post ) && isset( $post->post_title ) ? (string) $post->post_title : '';
}

/**
 * get_posts() replica. Applies the extra `perm=editable` object check that
 * get_posts()/WP_Query would enforce through capabilities on a real site.
 *
 * @param array $args Query args.
 * @return WP_Post[]
 */
function get_posts( $args = array() ) {
	$args = is_array( $args ) ? $args : array();

	$query = new WP_Query( $args );
	$posts = is_array( $query->posts ) ? $query->posts : array();

	if ( isset( $args['perm'] ) && 'editable' === $args['perm'] ) {
		$posts = array_values(
			array_filter(
				$posts,
				static function ( $post ) {
					if ( ! is_object( $post ) || ! isset( $post->ID ) ) {
						return false;
					}
					$post_type = get_post_type_object( isset( $post->post_type ) ? (string) $post->post_type : 'post' );
					$capability = is_object( $post_type ) && isset( $post_type->cap->edit_post )
						? (string) $post_type->cap->edit_post
						: 'edit_post';

					return current_user_can( $capability, (int) $post->ID );
				}
			)
		);
	}

	return $posts;
}

/**
 * @param array $postarr      Post data.
 * @param bool  $wp_error     Return WP_Error on failure.
 * @param bool  $fire_after_hooks Unused.
 * @return int|WP_Error
 */
function wp_insert_post( $postarr, $wp_error = false, $fire_after_hooks = true ) {
	$state = &wpbot_test_state();

	++$state['insert_calls'];

	if ( ! empty( $state['insert_fail'] ) ) {
		$error = new WP_Error( 'db_insert_error', '模拟数据库写入失败' );

		return $wp_error ? $error : 0;
	}

	$status = isset( $postarr['post_status'] ) ? (string) $postarr['post_status'] : 'draft';
	$slug   = isset( $postarr['post_name'] ) && '' !== (string) $postarr['post_name']
		? (string) $postarr['post_name']
		: 'post-' . $state['next_post_id'];

	$id = $state['next_post_id'];

	$now     = date( 'Y-m-d H:i:s' );
	$now_gmt = gmdate( 'Y-m-d H:i:s' );
	$is_live = in_array( $status, array( 'publish', 'private', 'future' ), true );

	$post = new WP_Post(
		array(
			'ID'                => $id,
			'post_type'         => isset( $postarr['post_type'] ) ? (string) $postarr['post_type'] : 'post',
			'post_status'       => $status,
			'post_title'        => isset( $postarr['post_title'] ) ? (string) $postarr['post_title'] : '',
			'post_content'      => isset( $postarr['post_content'] ) ? (string) $postarr['post_content'] : '',
			'post_excerpt'      => isset( $postarr['post_excerpt'] ) ? (string) $postarr['post_excerpt'] : '',
			'post_name'         => $slug,
			'post_author'       => isset( $postarr['post_author'] ) ? (int) $postarr['post_author'] : get_current_user_id(),
			'post_date'         => $now,
			'post_date_gmt'     => $is_live ? $now_gmt : '0000-00-00 00:00:00',
			'post_modified'     => $now,
			'post_modified_gmt' => $is_live ? $now_gmt : '0000-00-00 00:00:00',
		)
	);

	$state['next_post_id'] = $id + 1;
	$state['posts'][ $id ] = $post;

	return $id;
}

/**
 * @param array $postarr      Post data (must contain ID).
 * @param bool  $wp_error     Return WP_Error on failure.
 * @param bool  $fire_after_hooks Unused.
 * @return int|WP_Error
 */
function wp_update_post( $postarr = array(), $wp_error = false, $fire_after_hooks = true ) {
	$state = &wpbot_test_state();

	$state['update_calls'][] = (array) $postarr;

	if ( ! empty( $state['update_fail'] ) ) {
		$error = new WP_Error( 'db_update_error', '模拟数据库更新失败' );

		return $wp_error ? $error : 0;
	}

	$post_id = isset( $postarr['ID'] ) ? (int) $postarr['ID'] : 0;
	if ( $post_id < 1 || ! isset( $state['posts'][ $post_id ] ) ) {
		$error = new WP_Error( 'invalid_post', '文章不存在' );

		return $wp_error ? $error : 0;
	}

	if ( ! empty( $state['update_noop'] ) ) {
		return $post_id;
	}

	$post = $state['posts'][ $post_id ];

	foreach ( array( 'post_title', 'post_content', 'post_excerpt', 'post_status', 'post_name', 'post_author' ) as $field ) {
		if ( array_key_exists( $field, $postarr ) ) {
			$post->$field = $postarr[ $field ];
		}
	}

	$now     = date( 'Y-m-d H:i:s' );
	$now_gmt = gmdate( 'Y-m-d H:i:s' );

	if ( 'future' === $post->post_status && ! empty( $postarr['post_date_gmt'] ) ) {
		$post->post_date_gmt = (string) $postarr['post_date_gmt'];
		if ( ! empty( $postarr['post_date'] ) ) {
			$post->post_date = (string) $postarr['post_date'];
		} else {
			$date            = new DateTimeImmutable( $post->post_date_gmt, new DateTimeZone( 'UTC' ) );
			$post->post_date = $date->setTimezone( wp_timezone() )->format( 'Y-m-d H:i:s' );
		}
	} elseif ( in_array( $post->post_status, array( 'publish', 'future' ), true ) ) {
		$post->post_date_gmt = $now_gmt;
		$post->post_date     = $now;
	}

	$post->post_modified     = $now;
	$post->post_modified_gmt = $now_gmt;

	return $post_id;
}

/**
 * @param int $post_id Post id.
 * @return int|false User id of the editor holding the lock, false otherwise.
 */
function wp_check_post_lock( $post_id ) {
	$state   = &wpbot_test_state();
	$post_id = (int) $post_id;

	return isset( $state['post_locks'][ $post_id ] ) ? (int) $state['post_locks'][ $post_id ] : false;
}

/**
 * @param int $post_id Post id.
 * @return WP_Post|false
 */
function wp_trash_post( $post_id = 0 ) {
	$state = &wpbot_test_state();
	$state['trash_calls'][] = (int) $post_id;

	if ( ! empty( $state['trash_fail'] ) ) {
		return false;
	}

	$post = get_post( $post_id );
	if ( ! is_object( $post ) || 'trash' === $post->post_status ) {
		return false;
	}

	$post->post_status       = 'trash';
	$post->post_modified     = date( 'Y-m-d H:i:s' );
	$post->post_modified_gmt = gmdate( 'Y-m-d H:i:s' );

	return $post;
}

/**
 * Post type fixtures.
 *
 * @return array<string,object>
 */
function wpbot_test_post_types() {
	return array(
		'post'        => (object) array(
			'name'         => 'post',
			'label'        => '文章',
			'rest_base'    => 'posts',
			'show_in_rest' => true,
			'cap'          => (object) array(
				'create_posts'       => 'edit_posts',
				'edit_posts'         => 'edit_posts',
				'edit_post'          => 'edit_post',
				'edit_others_posts'  => 'edit_others_posts',
				'publish_posts'      => 'publish_posts',
				'delete_post'        => 'delete_post',
			),
		),
		'page'        => (object) array(
			'name'         => 'page',
			'label'        => '页面',
			'rest_base'    => 'pages',
			'show_in_rest' => true,
			'cap'          => (object) array(
				'create_posts'       => 'edit_pages',
				'edit_posts'         => 'edit_pages',
				'edit_post'          => 'edit_page',
				'edit_others_posts'  => 'edit_others_pages',
				'publish_posts'      => 'publish_pages',
				'delete_post'        => 'delete_page',
			),
		),
		'attachment'  => (object) array(
			'name'         => 'attachment',
			'label'        => '媒体',
			'rest_base'    => 'media',
			'show_in_rest' => true,
			'cap'          => (object) array(
				'create_posts'       => 'upload_files',
				'edit_posts'         => 'upload_files',
				'edit_post'          => 'edit_post',
				'edit_others_posts'  => 'edit_others_posts',
				'publish_posts'      => 'publish_posts',
				'delete_post'        => 'delete_post',
			),
		),
		'shuoshuo'    => (object) array(
			'name'         => 'shuoshuo',
			'label'        => '说说',
			'rest_base'    => 'shuoshuo',
			'show_in_rest' => false,
			'public'       => true,
			'cap'          => (object) array(
				'create_posts'       => 'edit_posts',
				'edit_posts'         => 'edit_posts',
				'edit_post'          => 'edit_post',
				'edit_others_posts'  => 'edit_others_posts',
				'publish_posts'      => 'publish_posts',
				'delete_post'        => 'delete_post',
			),
		),
		'secret_type' => (object) array(
			'name'         => 'secret_type',
			'label'        => '内部类型',
			'rest_base'    => 'secret-type',
			'show_in_rest' => false,
			'cap'          => (object) array(
				'create_posts'       => 'edit_posts',
				'edit_posts'         => 'edit_posts',
				'edit_post'          => 'edit_post',
				'edit_others_posts'  => 'edit_others_posts',
				'publish_posts'      => 'publish_posts',
				'delete_post'        => 'delete_post',
			),
		),
	);
}

/**
 * @param array  $args   Query args.
 * @param string $output names|objects.
 * @return array
 */
function get_post_types( $args = array(), $output = 'names' ) {
	$types = wpbot_test_post_types();

	if ( isset( $args['show_in_rest'] ) && $args['show_in_rest'] ) {
		$types = array_filter(
			$types,
			static function ( $type ) {
				return ! empty( $type->show_in_rest );
			}
		);
	}

	if ( 'objects' === $output ) {
		return $types;
	}

	return array_keys( $types );
}

/**
 * @param string $name Post type name.
 * @return object|null
 */
function get_post_type_object( $name ) {
	$types = wpbot_test_post_types();

	return isset( $types[ $name ] ) ? $types[ $name ] : null;
}

/**
 * @param string $post_type Post type.
 * @param string $feature   Feature.
 * @return bool
 */
function post_type_supports( $post_type, $feature ) {
	$supports = array(
		'post'        => array(
			'editor'    => true,
			'title'     => true,
			'excerpt'   => true,
			'comments'  => true,
			'thumbnail' => true,
		),
		'page'        => array(
			'editor'   => true,
			'title'    => true,
			'comments' => true,
		),
		'attachment'  => array(
			'title' => true,
		),
		'secret_type' => array(),
	);

	return ! empty( $supports[ $post_type ][ $feature ] );
}

/**
 * @param string $post_type Post type.
 * @return bool
 */
function use_block_editor_for_post_type( $post_type ) {
	return in_array( $post_type, array( 'post', 'page' ), true );
}

/**
 * @param string $taxonomy Taxonomy name.
 * @return object|null
 */
function get_taxonomy( $taxonomy ) {
	$taxonomies = array(
		'category' => (object) array(
			'name'        => 'category',
			'object_type' => array( 'post' ),
		),
		'post_tag' => (object) array(
			'name'        => 'post_tag',
			'object_type' => array( 'post' ),
		),
	);

	return isset( $taxonomies[ $taxonomy ] ) ? $taxonomies[ $taxonomy ] : null;
}

/**
 * @param mixed  $object_id Object id.
 * @param mixed  $terms     Term ids.
 * @param string $taxonomy  Taxonomy.
 * @param bool   $append    Append flag.
 * @return int[]
 */
function wp_set_object_terms( $object_id, $terms, $taxonomy, $append = false ) {
	$state     = &wpbot_test_state();
	$object_id = (int) $object_id;

	if ( ! isset( $state['terms'][ $object_id ] ) ) {
		$state['terms'][ $object_id ] = array();
	}

	if ( ! $append ) {
		$state['terms'][ $object_id ][ $taxonomy ] = array();
	}

	$term_ids = array();
	foreach ( (array) $terms as $term ) {
		if ( is_object( $term ) ) {
			$term_id = (int) $term->term_id;
			$name    = (string) $term->name;
		} else {
			$term_id = (int) $term;
			$name    = 'Term ' . $term_id;
		}

		$state['terms'][ $object_id ][ $taxonomy ][] = new WP_Term( $term_id, $name, $taxonomy );
		$term_ids[]                                  = $term_id;
	}

	return $term_ids;
}

/**
 * @param mixed  $post     Post or id.
 * @param string $taxonomy Taxonomy.
 * @return array|false
 */
function get_the_terms( $post, $taxonomy ) {
	$state = &wpbot_test_state();
	$id    = is_object( $post ) && isset( $post->ID ) ? (int) $post->ID : (int) $post;

	if ( isset( $state['terms'][ $id ][ $taxonomy ] ) ) {
		return $state['terms'][ $id ][ $taxonomy ];
	}

	return false;
}

/**
 * @param mixed $post Post or id.
 * @return string|false
 */
function get_permalink( $post = 0 ) {
	$post = get_post( $post );

	if ( ! is_object( $post ) ) {
		return false;
	}

	return 'https://example.com/?p=' . (int) $post->ID;
}

/**
 * @param int    $post_id Post id.
 * @param string $context display|raw.
 * @return string|null
 */
function get_edit_post_link( $post_id, $context = 'display' ) {
	$post = get_post( $post_id );

	if ( ! is_object( $post ) ) {
		return null;
	}

	$type_object     = get_post_type_object( $post->post_type );
	$capability      = $type_object ? $type_object->cap->edit_post : 'edit_post';

	if ( ! current_user_can( $capability, (int) $post->ID ) ) {
		return null;
	}

	$url = 'https://example.com/wp-admin/post.php?post=' . (int) $post->ID;
	$url .= 'display' === $context ? '&amp;action=edit' : '&action=edit';

	return $url;
}

/**
 * @param string $field   Field.
 * @param int    $user_id User id.
 * @return string
 */
function get_the_author_meta( $field, $user_id = 0 ) {
	if ( 'display_name' !== $field ) {
		return '';
	}

	$state = &wpbot_test_state();

	if ( (int) $user_id === (int) $state['user']->ID && '' !== (string) $state['user']->display_name ) {
		return (string) $state['user']->display_name;
	}

	return 'User ' . (int) $user_id;
}

/**
 * @param string $data HTML.
 * @return string
 */
function wp_kses_post( $data ) {
	$state = &wpbot_test_state();

	++$state['kses_calls'];

	return (string) $data;
}

/**
 * @param string $value Value.
 * @return string
 */
function wp_strip_all_tags( $value ) {
	return strip_tags( (string) $value );
}

/**
 * @param string $value Value.
 * @return string
 */
function sanitize_text_field( $value ) {
	$value = wp_strip_all_tags( (string) $value );
	$value = preg_replace( '/[\r\n\t ]+/', ' ', $value );

	return trim( (string) $value );
}

/**
 * @param string $title Title.
 * @param string $fallback Fallback.
 * @param string $context Context.
 * @return string
 */
function sanitize_title( $title, $fallback = '', $context = 'save' ) {
	$title = strtolower( (string) $title );
	$title = preg_replace( '/[^a-z0-9\-_]+/', '-', $title );
	$title = trim( (string) $title, '-' );

	return $title;
}

/**
 * @param mixed $data    Data.
 * @param int   $options JSON options.
 * @param int   $depth   Depth.
 * @return string|false
 */
function wp_json_encode( $data, $options = 0, $depth = 512 ) {
	return json_encode( $data, (int) $options, (int) $depth );
}

/**
 * @param string $hook     Hook name.
 * @param mixed  $callback Callback.
 * @param int    $priority Priority.
 * @param int    $args     Accepted args.
 * @return void
 */
function add_action( $hook, $callback, $priority = 10, $args = 1 ) {
	$state = &wpbot_test_state();
	$state['hooks'][ $hook ][ (int) $priority ][] = $callback;
}

/**
 * @param string $hook     Hook name.
 * @param mixed  $callback Callback.
 * @param int    $priority Priority.
 * @param int    $args     Accepted args.
 * @return void
 */
function add_filter( $hook, $callback, $priority = 10, $args = 1 ) {
	add_action( $hook, $callback, $priority, $args );
}

/**
 * @param string $hook Hook name.
 * @param mixed  ...$args Hook args.
 * @return void
 */
function do_action( $hook, ...$args ) {
	$state = &wpbot_test_state();

	if ( empty( $state['hooks'][ $hook ] ) ) {
		return;
	}

	ksort( $state['hooks'][ $hook ] );

	foreach ( $state['hooks'][ $hook ] as $callbacks ) {
		foreach ( $callbacks as $callback ) {
			call_user_func_array( $callback, $args );
		}
	}
}

/**
 * @param string $hook  Hook name.
 * @param mixed  $value Value.
 * @param mixed  ...$args Extra args.
 * @return mixed
 */
function apply_filters( $hook, $value, ...$args ) {
	$state = &wpbot_test_state();

	if ( empty( $state['hooks'][ $hook ] ) ) {
		return $value;
	}

	ksort( $state['hooks'][ $hook ] );

	foreach ( $state['hooks'][ $hook ] as $callbacks ) {
		foreach ( $callbacks as $callback ) {
			$value = call_user_func_array( $callback, array_merge( array( $value ), $args ) );
		}
	}

	return $value;
}

/**
 * @param string $file     Plugin file.
 * @param mixed  $callback Activation callback.
 * @return void
 */
function register_activation_hook( $file, $callback ) {
	$state = &wpbot_test_state();
	$state['activation_hooks'][ $file ] = $callback;
}

/**
 * @param string $file     Plugin file.
 * @param mixed  $callback Deactivation callback.
 * @return void
 */
function register_deactivation_hook( $file, $callback ) {
	$state = &wpbot_test_state();
	$state['deactivation_hooks'][ $file ] = $callback;
}

/**
 * @param string $namespace Namespace.
 * @param string $route     Route.
 * @param array  $args      Route args.
 * @param bool   $override  Override.
 * @return void
 */
function register_rest_route( $namespace, $route, $args = array(), $override = false ) {
	$state = &wpbot_test_state();
	$state['routes'][] = array(
		'namespace' => (string) $namespace,
		'route'     => (string) $route,
		'args'      => $args,
	);
}

/**
 * @param string $sql CREATE TABLE statement.
 * @return array
 */
function dbDelta( $sql ) {
	$state = &wpbot_test_state();
	$state['dbdelta'][] = (string) $sql;

	return array();
}

/**
 * @param string $name File name.
 * @return string
 */
function sanitize_file_name( $name ) {
	$name = strtolower( (string) $name );
	$name = preg_replace( '/[^a-z0-9._-]+/', '-', $name );

	return trim( $name, '.-' );
}

/**
 * @param string      $name       File name.
 * @param string|null $deprecated Unused.
 * @param string      $bits       Binary content.
 * @param mixed       $time       Unused.
 * @return array{file:string,url:string,type:string,error:bool}
 */
function wp_upload_bits( $name, $deprecated, $bits, $time = null ) {
	return array(
		'file'  => (string) $name,
		'url'   => 'https://example.com/wp-content/uploads/2026/12/' . (string) $name,
		'type'  => 'image/png',
		'error' => false,
	);
}

/**
 * @param array   $args    Attachment args.
 * @param string  $file    File path.
 * @param int     $parent  Parent post id.
 * @param bool    $wp_error Unused.
 * @return int
 */
function wp_insert_attachment( $args, $file, $parent = 0, $wp_error = false ) {
	$id                                = (int) ( $GLOBALS['wpbot_attachment_id'] ?? 1000 ) + 1;
	$GLOBALS['wpbot_attachment_id']    = $id;
	$GLOBALS['wpbot_attachments'][ $id ] = array( 'file' => (string) $file, 'args' => (array) $args );

	return $id;
}

/**
 * @param int    $id   Attachment id.
 * @param string $file File path.
 * @return array<string,mixed>
 */
function wp_generate_attachment_metadata( $id, $file ) {
	return array( 'width' => 100, 'height' => 100 );
}

/**
 * @param int   $id   Attachment id.
 * @param array $meta Metadata.
 * @return bool
 */
function wp_update_attachment_metadata( $id, $meta ) {
	$GLOBALS['wpbot_attachment_meta'][ $id ] = $meta;

	return true;
}

/**
 * @param string $url URL.
 * @return string
 */
function esc_url( $url ) {
	return preg_replace( '/[^\x20-\x7E]/', '', (string) $url );
}

/**
 * @param string $value Value.
 * @return string
 */
function esc_attr( $value ) {
	return htmlspecialchars( (string) $value, ENT_QUOTES, 'UTF-8' );
}

/**
 * @param string $value Value.
 * @return string
 */
function esc_html( $value ) {
	return htmlspecialchars( (string) $value, ENT_QUOTES, 'UTF-8' );
}

/**
 * @param int $id Attachment id.
 * @return string
 */
function wp_get_attachment_url( $id ) {
	$file = isset( $GLOBALS['wpbot_attachments'][ $id ]['file'] ) ? $GLOBALS['wpbot_attachments'][ $id ]['file'] : 'file.png';

	return 'https://example.com/wp-content/uploads/2026/12/' . $file;
}

/**
 * @param int    $id      Post id.
 * @param string $key     Meta key.
 * @param bool   $single  Whether to return a single value.
 * @return mixed
 */
function get_post_meta( $id, $key = '', $single = false ) {
	$meta = isset( $GLOBALS['wpbot_post_meta'][ $id ] ) ? $GLOBALS['wpbot_post_meta'][ $id ] : array();
	if ( '' === $key ) {
		return $meta;
	}
	if ( ! array_key_exists( $key, $meta ) ) {
		return $single ? '' : array();
	}
	return $meta[ $key ];
}

/**
 * @param int    $id    Post id.
 * @param string $key   Meta key.
 * @param mixed  $value Meta value.
 * @return bool
 */
function update_post_meta( $id, $key, $value ) {
	$GLOBALS['wpbot_post_meta'][ $id ][ $key ] = $value;

	return true;
}

// Load the plugin under test (defines constants, registers the autoloader and boots hooks).
require_once dirname( __DIR__ ) . '/wpbot-assistant.php';
