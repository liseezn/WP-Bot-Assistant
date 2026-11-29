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

// Comment 是评论对象（docs/api-reference.md 3.2）。
//
// 作者邮箱永远脱敏（author_email_masked），正文最多 500 字符，超出截断并置
// content_truncated=true。
type Comment struct {
	ID                int64  `json:"id"`
	PostID            int64  `json:"post_id"`
	PostTitle         string `json:"post_title"`
	ParentID          int64  `json:"parent_id"`
	AuthorName        string `json:"author_name"`
	AuthorEmailMasked string `json:"author_email_masked"`
	Content           string `json:"content"`
	ContentTruncated  bool   `json:"content_truncated"`
	Status            string `json:"status"`
	Link              string `json:"link"`
	DateGMT           string `json:"date_gmt"`
	SiteTimezone      string `json:"site_timezone"`
}

// CommentList 是 GET /comments 的列表信封（docs/api-reference.md 4.10）。
type CommentList struct {
	Items      []Comment  `json:"items"`
	Pagination Pagination `json:"pagination"`
}

// ListCommentsParams 是 GET /comments 的查询参数（docs/api-reference.md 4.10）。
//
// 零值表示不传该参数：Status 为空用插件默认值 hold，Post=0 表示不按文章过滤，
// Page/PerPage=0 由插件使用默认分页。
type ListCommentsParams struct {
	// Status 取 hold、approve、spam、trash、all。
	Status string
	// Post 为 0 表示不过滤。
	Post int64
	// Page 从 1 开始，0 表示不传。
	Page int
	// PerPage 为 0 表示不传。
	PerPage int
}

// CommentStatusAction 是评论审核动作（docs/api-reference.md 4.12–4.14）。
type CommentStatusAction string

const (
	// CommentApprove 对应 POST /comments/{id}/approve。
	CommentApprove CommentStatusAction = "approve"
	// CommentSpam 对应 POST /comments/{id}/spam。
	CommentSpam CommentStatusAction = "spam"
	// CommentTrash 对应 POST /comments/{id}/trash。
	CommentTrash CommentStatusAction = "trash"
)

// CommentStatusResult 是评论审核动作的成功响应（docs/api-reference.md 4.12）。
type CommentStatusResult struct {
	ID      int64  `json:"id"`
	Status  string `json:"status"`
	Changed bool   `json:"changed"`
	DateGMT string `json:"date_gmt,omitempty"`
}

// EventObject 是事件关联的对象（docs/api-reference.md 4.15）。
type EventObject struct {
	Type   string `json:"type"`
	ID     int64  `json:"id"`
	PostID int64  `json:"post_id,omitempty"`
}

// Event 是站点事件（docs/api-reference.md 4.15）。
type Event struct {
	EventID    string      `json:"event_id"`
	Type       string      `json:"type"`
	Object     EventObject `json:"object"`
	Summary    string      `json:"summary"`
	OccurredAt string      `json:"occurred_at"`
}

// EventList 是 GET /events 的响应信封（docs/api-reference.md 4.15）。
//
// next_since 是下次轮询游标，Relay 必须持久化；items 可以为空数组。
type EventList struct {
	Items     []Event `json:"items"`
	NextSince string  `json:"next_since"`
}

// ListEventsParams 是 GET /events 的查询参数（docs/api-reference.md 4.15）。
//
// 零值表示不传该参数：Since 为空用插件默认回溯窗口，Limit=0 用插件默认值，
// Types 为空表示全部可见类型。
type ListEventsParams struct {
	// Since 是 ISO 8601 UTC 游标，返回 occurred_at > since 的事件。
	Since string
	// Limit 为 0 表示不传。
	Limit int
	// Types 非空时以逗号连接，如 []string{"comment.pending", "post.updated"}。
	Types []string
}
