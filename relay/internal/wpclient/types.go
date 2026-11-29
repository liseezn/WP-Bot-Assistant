package wpclient

// 本文件定义 wpbot/v1 的响应对象。字段名与 json tag 严格对齐
// docs/api-reference.md 第 3、4 节：json tag 一律蛇形，不使用指针字段，
// 未知字段由 encoding/json 忽略（契约第 7 节的向后兼容要求）。

// Author 是文章作者的公开信息（docs/api-reference.md 3.1）。
type Author struct {
	ID          int64  `json:"id"`
	DisplayName string `json:"display_name"`
}

// Term 是分类法条目（分类或标签）。
type Term struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
}

// Pagination 是列表信封的分页信息（docs/api-reference.md 1.7）。
type Pagination struct {
	Page       int `json:"page"`
	PerPage    int `json:"per_page"`
	Total      int `json:"total"`
	TotalPages int `json:"total_pages"`
}

// Health 对应 GET /health（docs/api-reference.md 4.1）。
type Health struct {
	OK                   bool     `json:"ok"`
	PluginVersion        string   `json:"plugin_version"`
	APIVersion           string   `json:"api_version"`
	WPVersion            string   `json:"wp_version"`
	PHPVersion           string   `json:"php_version"`
	DBOk                 bool     `json:"db_ok"`
	ServerTimeGMT        string   `json:"server_time_gmt"`
	SupportedAPIVersions []string `json:"supported_api_versions"`
}

// Site 对应 GET /site（docs/api-reference.md 4.2）。
type Site struct {
	Name               string `json:"name"`
	URL                string `json:"url"`
	HomeURL            string `json:"home_url"`
	WPVersion          string `json:"wp_version"`
	PluginVersion      string `json:"plugin_version"`
	APIVersion         string `json:"api_version"`
	Timezone           string `json:"timezone"`
	TimezoneSource     string `json:"timezone_source"`
	Locale             string `json:"locale"`
	PermalinkStructure string `json:"permalink_structure"`
	HTTPS              bool   `json:"https"`
	Multisite          bool   `json:"multisite"`
	ServerTimeGMT      string `json:"server_time_gmt"`
}

// UserCapabilities 是当前 WordPress 用户的能力快照。
type UserCapabilities struct {
	ID          int64           `json:"id"`
	DisplayName string          `json:"display_name"`
	Roles       []string        `json:"roles"`
	Can         map[string]bool `json:"can"`
}

// PostType 是一个可编辑的内容类型（docs/api-reference.md 4.3）。
type PostType struct {
	Name           string            `json:"name"`
	Label          string            `json:"label"`
	RestBase       string            `json:"rest_base"`
	RestEnabled    bool              `json:"rest_enabled"`
	SupportsEditor bool              `json:"supports_editor"`
	Capabilities   map[string]string `json:"capabilities"`
}

// Limits 是插件实际生效的上限，客户端应读取而不是硬编码
// （docs/api-reference.md 1.8、4.3）。
type Limits struct {
	MaxPerPage      int   `json:"max_per_page"`
	MaxBodyBytes    int64 `json:"max_body_bytes"`
	ContentMaxChars int   `json:"content_max_chars"`
}

// Capabilities 对应 GET /capabilities（docs/api-reference.md 4.3）。
type Capabilities struct {
	User      UserCapabilities `json:"user"`
	PostTypes []PostType       `json:"post_types"`
	Features  map[string]bool  `json:"features"`
	Limits    Limits           `json:"limits"`
}

// PostSummary 是列表端点返回的文章摘要（不含正文）。
type PostSummary struct {
	ID               int64  `json:"id"`
	Type             string `json:"type"`
	Status           string `json:"status"`
	Title            string `json:"title"`
	Slug             string `json:"slug"`
	Excerpt          string `json:"excerpt"`
	Link             string `json:"link"`
	EditLink         string `json:"edit_link"`
	Author           Author `json:"author"`
	DateGMT          string `json:"date_gmt"`
	ModifiedGMT      string `json:"modified_gmt"`
	SiteTimezone     string `json:"site_timezone"`
	ContentTruncated bool   `json:"content_truncated"`
}

// Post 是文章详情（docs/api-reference.md 3.1、4.6）。
//
// 内嵌 PostSummary 以复用摘要字段与 json tag；encoding/json 会把内嵌结构体的
// 字段提升到同一层，与插件响应结构一致。
type Post struct {
	PostSummary
	ContentFormat string `json:"content_format"`
	Content       string `json:"content"`
	Categories    []Term `json:"categories"`
	Tags          []Term `json:"tags"`
}

// PostList 是 GET /posts 的列表信封（docs/api-reference.md 4.4）。
type PostList struct {
	Items      []PostSummary `json:"items"`
	Pagination Pagination    `json:"pagination"`
}

// ListPostsParams 是 GET /posts 的查询参数（docs/api-reference.md 4.4）。
//
// 零值表示不传该参数，由插件使用默认值；不在这里重复插件侧的默认值与上限。
type ListPostsParams struct {
	Type    string
	Status  string
	Search  string
	Page    int
	PerPage int
	OrderBy string
	Order   string
	Author  int64
}
