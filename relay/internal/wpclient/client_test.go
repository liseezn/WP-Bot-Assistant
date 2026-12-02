package wpclient

import (
	"context"
	"crypto/x509"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"
)

const (
	testUsername    = "bot"
	testAppPassword = "app pass word"
)

// newTestServer 启动一个自签证书的 TLS 测试站点，并登记清理。
func newTestServer(t *testing.T, handler http.HandlerFunc) *httptest.Server {
	t.Helper()
	srv := httptest.NewTLSServer(handler)
	t.Cleanup(srv.Close)
	return srv
}

// newClientForServer 用测试站点证书构造客户端；mutate 可覆盖配置。
func newClientForServer(t *testing.T, srv *httptest.Server, mutate func(*Config)) *Client {
	t.Helper()
	return newClientForURL(t, srv.URL, srv, mutate)
}

// newClientForURL 用指定基地址构造客户端；srv 为 nil 时不注入测试证书。
func newClientForURL(t *testing.T, rawBase string, srv *httptest.Server, mutate func(*Config)) *Client {
	t.Helper()
	base, err := ValidateSiteURL(rawBase, true, nil)
	if err != nil {
		t.Fatalf("ValidateSiteURL(%q) error = %v", rawBase, err)
	}
	cfg := Config{
		BaseURL:              base,
		Username:             testUsername,
		AppPassword:          testAppPassword,
		HTTPTimeout:          5 * time.Second,
		MaxBodyBytes:         1 << 20,
		AllowPrivateNetworks: true,
	}
	if srv != nil {
		pool := x509.NewCertPool()
		pool.AddCert(srv.Certificate())
		cfg.RootCAs = pool
	}
	if mutate != nil {
		mutate(&cfg)
	}
	c, err := New(cfg)
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}
	return c
}

// newTestClient 是「一个 handler 对应一个客户端」的便捷封装。
func newTestClient(t *testing.T, handler http.HandlerFunc, mutate func(*Config)) *Client {
	t.Helper()
	return newClientForServer(t, newTestServer(t, handler), mutate)
}

// assertRequestBasics 校验方法、路径、Basic Auth 与标准请求头。
func assertRequestBasics(t *testing.T, r *http.Request, wantPath string) {
	t.Helper()
	if r.Method != http.MethodGet {
		t.Errorf("method = %q, want GET", r.Method)
	}
	if r.URL.Path != wantPath {
		t.Errorf("path = %q, want %q", r.URL.Path, wantPath)
	}
	if r.URL.User != nil {
		t.Error("请求 URL 不应携带 userinfo")
	}
	user, password, ok := r.BasicAuth()
	if !ok {
		t.Error("缺少 Basic Auth 头")
	}
	if user != testUsername || password != testAppPassword {
		t.Errorf("Basic Auth = %q:%q, want %q:%q", user, password, testUsername, testAppPassword)
	}
	if got := r.Header.Get("Accept"); got != "application/json" {
		t.Errorf("Accept = %q, want application/json", got)
	}
	if got := r.Header.Get("User-Agent"); got != DefaultUserAgent {
		t.Errorf("User-Agent = %q, want %q", got, DefaultUserAgent)
	}
}

func writeJSON(w http.ResponseWriter, body string) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	_, _ = io.WriteString(w, body)
}

func TestHealth(t *testing.T) {
	const body = `{
	  "ok": true,
	  "plugin_version": "0.1.0",
	  "api_version": "wpbot/v1",
	  "wp_version": "6.8.2",
	  "php_version": "8.2.20",
	  "db_ok": true,
	  "server_time_gmt": "2026-11-29T05:31:02Z",
	  "supported_api_versions": ["wpbot/v1"]
	}`

	c := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		assertRequestBasics(t, r, "/wp-json/wpbot/v1/health")
		if r.URL.RawQuery != "" {
			t.Errorf("health 不应带查询串，实际 %q", r.URL.RawQuery)
		}
		writeJSON(w, body)
	}, nil)

	got, err := c.Health(context.Background())
	if err != nil {
		t.Fatalf("Health() error = %v", err)
	}
	want := Health{
		OK:                   true,
		PluginVersion:        "0.1.0",
		APIVersion:           "wpbot/v1",
		WPVersion:            "6.8.2",
		PHPVersion:           "8.2.20",
		DBOk:                 true,
		ServerTimeGMT:        "2026-11-29T05:31:02Z",
		SupportedAPIVersions: []string{"wpbot/v1"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("Health() = %#v, want %#v", got, want)
	}
}

func TestSite(t *testing.T) {
	const body = `{
	  "name": "示例站点",
	  "url": "https://example.com",
	  "home_url": "https://example.com/blog",
	  "wp_version": "6.8.2",
	  "plugin_version": "0.1.0",
	  "api_version": "wpbot/v1",
	  "timezone": "Asia/Shanghai",
	  "timezone_source": "timezone_string",
	  "locale": "zh_CN",
	  "permalink_structure": "/%postname%/",
	  "https": true,
	  "multisite": false,
	  "server_time_gmt": "2026-11-29T05:31:02Z"
	}`

	c := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		assertRequestBasics(t, r, "/wp-json/wpbot/v1/site")
		writeJSON(w, body)
	}, nil)

	got, err := c.Site(context.Background())
	if err != nil {
		t.Fatalf("Site() error = %v", err)
	}
	want := Site{
		Name:               "示例站点",
		URL:                "https://example.com",
		HomeURL:            "https://example.com/blog",
		WPVersion:          "6.8.2",
		PluginVersion:      "0.1.0",
		APIVersion:         "wpbot/v1",
		Timezone:           "Asia/Shanghai",
		TimezoneSource:     "timezone_string",
		Locale:             "zh_CN",
		PermalinkStructure: "/%postname%/",
		HTTPS:              true,
		Multisite:          false,
		ServerTimeGMT:      "2026-11-29T05:31:02Z",
	}
	if got != want {
		t.Fatalf("Site() = %#v, want %#v", got, want)
	}
}

func TestCapabilities(t *testing.T) {
	const body = `{
	  "user": {
	    "id": 7,
	    "display_name": "Bot",
	    "roles": ["editor"],
	    "can": {
	      "edit_posts": true,
	      "publish_posts": false,
	      "moderate_comments": true,
	      "delete_post": false,
	      "upload_files": false
	    }
	  },
	  "post_types": [
	    {
	      "name": "post",
	      "label": "文章",
	      "rest_base": "posts",
	      "rest_enabled": true,
	      "supports_editor": true,
	      "capabilities": {"create": "edit_posts", "edit": "edit_post", "publish": "publish_posts", "delete": "delete_post"}
	    },
	    {
	      "name": "page",
	      "label": "页面",
	      "rest_base": "pages",
	      "rest_enabled": true,
	      "supports_editor": true,
	      "capabilities": {"create": "edit_pages", "edit": "edit_page", "publish": "publish_pages", "delete": "delete_page"}
	    }
	  ],
	  "features": {"comments": true, "blocks": true, "media_upload": false, "idempotency": true},
	  "limits": {"max_per_page": 50, "max_body_bytes": 262144, "content_max_chars": 20000}
	}`

	c := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		assertRequestBasics(t, r, "/wp-json/wpbot/v1/capabilities")
		writeJSON(w, body)
	}, nil)

	got, err := c.Capabilities(context.Background())
	if err != nil {
		t.Fatalf("Capabilities() error = %v", err)
	}
	if got.User.ID != 7 || got.User.DisplayName != "Bot" {
		t.Fatalf("User = %#v, want id=7 display_name=Bot", got.User)
	}
	if !reflect.DeepEqual(got.User.Roles, []string{"editor"}) {
		t.Fatalf("Roles = %#v, want [editor]", got.User.Roles)
	}
	if !got.User.Can["edit_posts"] || got.User.Can["publish_posts"] {
		t.Fatalf("Can = %#v, want edit_posts=true publish_posts=false", got.User.Can)
	}
	if len(got.PostTypes) != 2 {
		t.Fatalf("PostTypes 数量 = %d, want 2", len(got.PostTypes))
	}
	if got.PostTypes[0].Name != "post" || got.PostTypes[0].RestBase != "posts" || !got.PostTypes[0].RestEnabled {
		t.Fatalf("PostTypes[0] = %#v", got.PostTypes[0])
	}
	if got.PostTypes[0].Capabilities["publish"] != "publish_posts" {
		t.Fatalf("PostTypes[0].Capabilities = %#v", got.PostTypes[0].Capabilities)
	}
	if !got.Features["idempotency"] || got.Features["media_upload"] {
		t.Fatalf("Features = %#v", got.Features)
	}
	if got.Limits.MaxPerPage != 50 || got.Limits.MaxBodyBytes != 262144 || got.Limits.ContentMaxChars != 20000 {
		t.Fatalf("Limits = %#v", got.Limits)
	}
}

const postListBody = `{
  "items": [
    {
      "id": 123,
      "type": "post",
      "status": "draft",
      "title": "季度更新",
      "slug": "quarterly-update",
      "excerpt": "本季度站点更新说明。",
      "link": "https://example.com/?p=123",
      "edit_link": "https://example.com/wp-admin/post.php?post=123&action=edit",
      "author": {"id": 7, "display_name": "站点管理员"},
      "date_gmt": "2026-11-29T02:10:00Z",
      "modified_gmt": "2026-11-29T02:10:00Z",
      "site_timezone": "Asia/Shanghai",
      "content_truncated": false
    }
  ],
  "pagination": {"page": 2, "per_page": 10, "total": 42, "total_pages": 5}
}`

func TestListPosts(t *testing.T) {
	wantQuery := url.Values{
		"type":     {"post"},
		"status":   {"draft"},
		"search":   {"中文 空格"},
		"page":     {"2"},
		"per_page": {"10"},
		"orderby":  {"date"},
		"order":    {"asc"},
		"author":   {"7"},
	}

	c := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		assertRequestBasics(t, r, "/wp-json/wpbot/v1/posts")
		gotQuery := r.URL.Query()
		if !reflect.DeepEqual(gotQuery, wantQuery) {
			t.Errorf("查询参数 = %#v, want %#v", gotQuery, wantQuery)
		}
		writeJSON(w, postListBody)
	}, nil)

	got, err := c.ListPosts(context.Background(), ListPostsParams{
		Type:    "post",
		Status:  "draft",
		Search:  "中文 空格",
		Page:    2,
		PerPage: 10,
		OrderBy: "date",
		Order:   "asc",
		Author:  7,
	})
	if err != nil {
		t.Fatalf("ListPosts() error = %v", err)
	}
	if len(got.Items) != 1 {
		t.Fatalf("Items 数量 = %d, want 1", len(got.Items))
	}
	item := got.Items[0]
	if item.ID != 123 || item.Type != "post" || item.Status != "draft" {
		t.Fatalf("Items[0] = %#v", item)
	}
	if item.Author.ID != 7 || item.Author.DisplayName != "站点管理员" {
		t.Fatalf("Items[0].Author = %#v", item.Author)
	}
	if item.SiteTimezone != "Asia/Shanghai" || item.ContentTruncated {
		t.Fatalf("Items[0] 时区/截断标记 = %#v", item)
	}
	wantPagination := Pagination{Page: 2, PerPage: 10, Total: 42, TotalPages: 5}
	if got.Pagination != wantPagination {
		t.Fatalf("Pagination = %#v, want %#v", got.Pagination, wantPagination)
	}
}

func TestListPostsZeroParamsOmitsQuery(t *testing.T) {
	c := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		assertRequestBasics(t, r, "/wp-json/wpbot/v1/posts")
		if r.URL.RawQuery != "" {
			t.Errorf("零值参数不应产生查询串，实际 %q", r.URL.RawQuery)
		}
		writeJSON(w, `{"items": [], "pagination": {"page": 1, "per_page": 20, "total": 0, "total_pages": 0}}`)
	}, nil)

	got, err := c.ListPosts(context.Background(), ListPostsParams{})
	if err != nil {
		t.Fatalf("ListPosts() error = %v", err)
	}
	if len(got.Items) != 0 {
		t.Fatalf("Items = %#v, want 空", got.Items)
	}
	if got.Pagination.Total != 0 || got.Pagination.TotalPages != 0 {
		t.Fatalf("Pagination = %#v", got.Pagination)
	}
}

func TestGetPost(t *testing.T) {
	const body = `{
	  "id": 123,
	  "type": "post",
	  "status": "draft",
	  "title": "季度更新",
	  "slug": "quarterly-update",
	  "excerpt": "本季度站点更新说明。",
	  "link": "https://example.com/?p=123",
	  "edit_link": "https://example.com/wp-admin/post.php?post=123&action=edit",
	  "author": {"id": 7, "display_name": "站点管理员"},
	  "date_gmt": "2026-11-29T02:10:00Z",
	  "modified_gmt": "2026-11-29T02:10:00Z",
	  "site_timezone": "Asia/Shanghai",
	  "content_format": "html",
	  "content": "<p>……</p>",
	  "content_truncated": false,
	  "categories": [{"id": 3, "name": "公告"}],
	  "tags": [{"id": 9, "name": "更新"}]
	}`

	c := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		assertRequestBasics(t, r, "/wp-json/wpbot/v1/posts/123")
		if r.URL.RawQuery != "" {
			t.Errorf("详情请求不应带查询串，实际 %q", r.URL.RawQuery)
		}
		writeJSON(w, body)
	}, nil)

	got, err := c.GetPost(context.Background(), 123)
	if err != nil {
		t.Fatalf("GetPost() error = %v", err)
	}
	// 内嵌字段必须按同一层 JSON 解析。
	if got.ID != 123 || got.Title != "季度更新" || got.Status != "draft" {
		t.Fatalf("内嵌 PostSummary 解析失败: %#v", got.PostSummary)
	}
	if got.ModifiedGMT != "2026-11-29T02:10:00Z" {
		t.Fatalf("ModifiedGMT = %q", got.ModifiedGMT)
	}
	if got.ContentFormat != "html" || got.Content != "<p>……</p>" {
		t.Fatalf("正文解析失败: %#v", got)
	}
	if len(got.Categories) != 1 || got.Categories[0].ID != 3 || got.Categories[0].Name != "公告" {
		t.Fatalf("Categories = %#v", got.Categories)
	}
	if len(got.Tags) != 1 || got.Tags[0].ID != 9 || got.Tags[0].Name != "更新" {
		t.Fatalf("Tags = %#v", got.Tags)
	}
}

func TestSubdirectorySiteBaseURL(t *testing.T) {
	srv := newTestServer(t, func(w http.ResponseWriter, r *http.Request) {
		assertRequestBasics(t, r, "/blog/wp-json/wpbot/v1/health")
		writeJSON(w, `{"ok": true}`)
	})
	c := newClientForURL(t, srv.URL+"/blog/", srv, nil)

	if got := c.BaseURL(); got != srv.URL+"/blog" {
		t.Fatalf("BaseURL() = %q, want %q", got, srv.URL+"/blog")
	}
	if _, err := c.Health(context.Background()); err != nil {
		t.Fatalf("Health() error = %v", err)
	}
}

func TestErrorEnvelopeAndStatusMapping(t *testing.T) {
	cases := []struct {
		name          string
		status        int
		contentType   string
		body          string
		header        map[string]string
		wantCode      string
		wantRetryable bool
		wantStatus    int
		wantRequestID string
		wantMessage   string
		wantDetail    map[string]any
	}{
		{
			name:          "401 插件信封",
			status:        http.StatusUnauthorized,
			contentType:   "application/json",
			body:          `{"code":"WP_AUTH_FAILED","message":"未认证","request_id":"req_0123456789abcdef0123456789abcdef","retryable":false,"details":{"capability":"read"}}`,
			wantCode:      "WP_AUTH_FAILED",
			wantStatus:    http.StatusUnauthorized,
			wantRequestID: "req_0123456789abcdef0123456789abcdef",
			wantMessage:   "未认证",
			wantDetail:    map[string]any{"capability": "read"},
		},
		{
			name:        "403 插件信封",
			status:      http.StatusForbidden,
			contentType: "application/json",
			body:        `{"code":"WP_CAPABILITY_DENIED","message":"缺少 edit_posts 能力","request_id":"req_abc","retryable":false,"details":{"capability":"edit_posts"}}`,
			wantCode:    "WP_CAPABILITY_DENIED",
			wantStatus:  http.StatusForbidden,
			wantMessage: "缺少 edit_posts 能力",
			wantDetail:  map[string]any{"capability": "edit_posts"},
		},
		{
			name:        "404 插件信封",
			status:      http.StatusNotFound,
			contentType: "application/json",
			body:        `{"code":"WP_OBJECT_NOT_FOUND","message":"文章不存在","request_id":"req_def","retryable":false,"details":{"post_id":"123"}}`,
			wantCode:    "WP_OBJECT_NOT_FOUND",
			wantStatus:  http.StatusNotFound,
			wantMessage: "文章不存在",
			wantDetail:  map[string]any{"post_id": "123"},
		},
		{
			name:          "429 插件信封",
			status:        http.StatusTooManyRequests,
			contentType:   "application/json",
			body:          `{"code":"WP_RATE_LIMITED","message":"请求过于频繁","request_id":"req_ghi","retryable":true,"details":{"retry_after":30}}`,
			wantCode:      "WP_RATE_LIMITED",
			wantRetryable: true,
			wantStatus:    http.StatusTooManyRequests,
			wantRequestID: "req_ghi",
			wantMessage:   "请求过于频繁",
			wantDetail:    map[string]any{"retry_after": float64(30)},
		},
		{
			name:        "409 插件信封",
			status:      http.StatusConflict,
			contentType: "application/json",
			body:        `{"code":"WP_VERSION_CONFLICT","message":"文章已被他人修改","request_id":"req_jkl","retryable":false,"details":{}}`,
			wantCode:    "WP_VERSION_CONFLICT",
			wantStatus:  http.StatusConflict,
			wantMessage: "文章已被他人修改",
			wantDetail:  map[string]any{},
		},
		{
			name:          "502 插件信封可重试",
			status:        http.StatusBadGateway,
			contentType:   "application/json",
			body:          `{"code":"WP_UPSTREAM_ERROR","message":"上游故障","request_id":"req_mno","retryable":true,"details":{}}`,
			wantCode:      "WP_UPSTREAM_ERROR",
			wantRetryable: true,
			wantStatus:    http.StatusBadGateway,
			wantMessage:   "上游故障",
			wantDetail:    map[string]any{},
		},
		{
			name:        "401 无信封回落到 SITE_CREDENTIALS_INVALID",
			status:      http.StatusUnauthorized,
			contentType: "text/plain",
			body:        "Unauthorized",
			wantCode:    CodeSiteCredentialsInvalid,
			wantStatus:  http.StatusUnauthorized,
		},
		{
			name:        "403 无信封回落到 SITE_CREDENTIALS_INVALID",
			status:      http.StatusForbidden,
			contentType: "text/plain",
			body:        "Forbidden",
			wantCode:    CodeSiteCredentialsInvalid,
			wantStatus:  http.StatusForbidden,
		},
		{
			name:        "404 无信封回落到 SITE_RESPONSE_INVALID",
			status:      http.StatusNotFound,
			contentType: "text/plain",
			body:        "Not Found",
			wantCode:    CodeSiteResponseInvalid,
			wantStatus:  http.StatusNotFound,
		},
		{
			name:          "429 无信封带 Retry-After",
			status:        http.StatusTooManyRequests,
			contentType:   "text/plain",
			body:          "Too Many Requests",
			header:        map[string]string{"Retry-After": "30"},
			wantCode:      CodeSiteRateLimited,
			wantRetryable: true,
			wantStatus:    http.StatusTooManyRequests,
			wantDetail:    map[string]any{"retry_after": 30},
		},
		{
			name:          "429 无信封无 Retry-After",
			status:        http.StatusTooManyRequests,
			contentType:   "text/plain",
			body:          "Too Many Requests",
			wantCode:      CodeSiteRateLimited,
			wantRetryable: true,
			wantStatus:    http.StatusTooManyRequests,
		},
		{
			name:          "429 无信封 Retry-After 非法",
			status:        http.StatusTooManyRequests,
			contentType:   "text/plain",
			body:          "Too Many Requests",
			header:        map[string]string{"Retry-After": "Wed, 21 Oct 2015 07:28:00 GMT"},
			wantCode:      CodeSiteRateLimited,
			wantRetryable: true,
			wantStatus:    http.StatusTooManyRequests,
		},
		{
			name:          "503 无信封回落到 SITE_RESPONSE_INVALID 且可重试",
			status:        http.StatusServiceUnavailable,
			contentType:   "text/plain",
			body:          "Service Unavailable",
			wantCode:      CodeSiteResponseInvalid,
			wantRetryable: true,
			wantStatus:    http.StatusServiceUnavailable,
		},
		{
			name:        "418 无信封回落到 SITE_RESPONSE_INVALID 且不可重试",
			status:      http.StatusTeapot,
			contentType: "text/plain",
			body:        "I'm a teapot",
			wantCode:    CodeSiteResponseInvalid,
			wantStatus:  http.StatusTeapot,
		},
		{
			name:        "状态码与信封不一致时以实际状态码为准",
			status:      http.StatusTeapot,
			contentType: "application/json",
			body:        `{"code":"WP_OBJECT_NOT_FOUND","message":"不存在","request_id":"req_pqr","retryable":false,"details":{}}`,
			wantCode:    "WP_OBJECT_NOT_FOUND",
			wantStatus:  http.StatusTeapot,
			wantMessage: "不存在",
			wantDetail:  map[string]any{},
		},
		{
			name:          "code 为空串不算信封",
			status:        http.StatusInternalServerError,
			contentType:   "application/json",
			body:          `{"code":"","message":"x","retryable":true}`,
			wantCode:      CodeSiteResponseInvalid,
			wantRetryable: true,
			wantStatus:    http.StatusInternalServerError,
		},
		{
			name:          "空响应体",
			status:        http.StatusBadGateway,
			contentType:   "",
			body:          "",
			wantCode:      CodeSiteResponseInvalid,
			wantRetryable: true,
			wantStatus:    http.StatusBadGateway,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
				if tc.contentType != "" {
					w.Header().Set("Content-Type", tc.contentType)
				}
				for k, v := range tc.header {
					w.Header().Set(k, v)
				}
				w.WriteHeader(tc.status)
				_, _ = io.WriteString(w, tc.body)
			}, nil)

			_, err := c.Health(context.Background())
			if err == nil {
				t.Fatal("Health() = nil, want error")
			}
			if code := CodeOf(err); code != tc.wantCode {
				t.Fatalf("CodeOf = %q, want %q (err=%v)", code, tc.wantCode, err)
			}
			if got := IsRetryable(err); got != tc.wantRetryable {
				t.Fatalf("IsRetryable = %v, want %v", got, tc.wantRetryable)
			}

			var wpErr *Error
			if !errors.As(err, &wpErr) {
				t.Fatalf("errors.As(*Error) = false, err = %v", err)
			}
			if wpErr.StatusCode != tc.wantStatus {
				t.Fatalf("StatusCode = %d, want %d", wpErr.StatusCode, tc.wantStatus)
			}
			if tc.wantRequestID != "" && wpErr.RequestID != tc.wantRequestID {
				t.Fatalf("RequestID = %q, want %q", wpErr.RequestID, tc.wantRequestID)
			}
			if tc.wantMessage != "" && wpErr.Message != tc.wantMessage {
				t.Fatalf("Message = %q, want %q", wpErr.Message, tc.wantMessage)
			}
			if tc.wantDetail != nil && !reflect.DeepEqual(wpErr.Details, tc.wantDetail) {
				t.Fatalf("Details = %#v, want %#v", wpErr.Details, tc.wantDetail)
			}
			if tc.wantDetail == nil && wpErr.Details != nil {
				t.Fatalf("Details = %#v, want nil", wpErr.Details)
			}
			if !strings.Contains(wpErr.Error(), tc.wantCode) {
				t.Fatalf("Error() = %q, 未包含错误码 %q", wpErr.Error(), tc.wantCode)
			}
		})
	}
}

func TestNonJSONContentType(t *testing.T) {
	c := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = io.WriteString(w, `<html><body>login required</body></html>`)
	}, nil)

	_, err := c.Health(context.Background())
	if err == nil {
		t.Fatal("Health() = nil, want error")
	}
	if code := CodeOf(err); code != CodeSiteResponseInvalid {
		t.Fatalf("CodeOf = %q, want %q", code, CodeSiteResponseInvalid)
	}
	if IsRetryable(err) {
		t.Fatal("响应格式错误不应标记为可重试")
	}
}

func TestMalformedJSON(t *testing.T) {
	c := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"ok": tru`)
	}, nil)

	_, err := c.Health(context.Background())
	if err == nil {
		t.Fatal("Health() = nil, want error")
	}
	if code := CodeOf(err); code != CodeSiteResponseInvalid {
		t.Fatalf("CodeOf = %q, want %q", code, CodeSiteResponseInvalid)
	}
	if IsRetryable(err) {
		t.Fatal("JSON 解析失败不应标记为可重试")
	}
}

func TestMissingContentTypeStillParses(t *testing.T) {
	c := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		// 显式清空 Content-Type，避免 net/http 按内容嗅探为 text/plain。
		w.Header()["Content-Type"] = nil
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, `{"ok": true}`)
	}, nil)

	got, err := c.Health(context.Background())
	if err != nil {
		t.Fatalf("Health() error = %v（缺失 Content-Type 时按宽松策略应正常解析）", err)
	}
	if !got.OK {
		t.Fatalf("Health() = %#v, want ok=true", got)
	}
}

func TestDialerEmptyResolution(t *testing.T) {
	resolver := &stubResolver{ips: map[string][]net.IP{"empty.example.com": {}}}
	c, err := New(Config{
		BaseURL:              &url.URL{Scheme: "https", Host: "empty.example.com"},
		Username:             testUsername,
		AppPassword:          testAppPassword,
		HTTPTimeout:          time.Second,
		AllowPrivateNetworks: true,
		Resolver:             resolver,
	})
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}

	_, err = c.Health(context.Background())
	if err == nil {
		t.Fatal("Health() = nil, want error")
	}
	if code := CodeOf(err); code != CodeSiteUnreachable {
		t.Fatalf("CodeOf = %q, want %q (err=%v)", code, CodeSiteUnreachable, err)
	}
	if !IsRetryable(err) {
		t.Fatal("拨号前解析结果为空应标记为可重试")
	}
}

func TestOversizedResponse(t *testing.T) {
	c := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, `{"ok": true, "padding": "`+strings.Repeat("x", 200)+`"}`)
	}, func(cfg *Config) {
		cfg.MaxBodyBytes = 64
	})

	_, err := c.Health(context.Background())
	if err == nil {
		t.Fatal("Health() = nil, want error")
	}
	if code := CodeOf(err); code != CodeSiteResponseInvalid {
		t.Fatalf("CodeOf = %q, want %q", code, CodeSiteResponseInvalid)
	}
	if IsRetryable(err) {
		t.Fatal("响应体超限不应标记为可重试")
	}
}

func TestRedirectNotFollowed(t *testing.T) {
	var targetHits int32
	target := newTestServer(t, func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&targetHits, 1)
		writeJSON(w, `{"ok": true}`)
	})

	srv := newTestServer(t, func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, target.URL+"/wp-json/wpbot/v1/health", http.StatusFound)
	})
	c := newClientForServer(t, srv, nil)

	_, err := c.Health(context.Background())
	if err == nil {
		t.Fatal("Health() = nil, want error")
	}
	if code := CodeOf(err); code != CodeSiteResponseInvalid {
		t.Fatalf("CodeOf = %q, want %q", code, CodeSiteResponseInvalid)
	}
	if IsRetryable(err) {
		t.Fatal("3xx 不应标记为可重试")
	}
	var wpErr *Error
	if !errors.As(err, &wpErr) {
		t.Fatalf("errors.As(*Error) = false, err = %v", err)
	}
	if wpErr.StatusCode != http.StatusFound {
		t.Fatalf("StatusCode = %d, want %d", wpErr.StatusCode, http.StatusFound)
	}
	if hits := atomic.LoadInt32(&targetHits); hits != 0 {
		t.Fatalf("重定向目标被访问了 %d 次，want 0", hits)
	}
}

func TestConnectionRefused(t *testing.T) {
	// 先占端口再释放，保证建连时没有服务监听，得到确定的 ECONNREFUSED。
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("监听临时端口失败: %v", err)
	}
	addr := listener.Addr().String()
	if err := listener.Close(); err != nil {
		t.Fatalf("关闭临时监听失败: %v", err)
	}

	c := newClientForURL(t, "https://"+addr, nil, nil)
	_, err = c.Health(context.Background())
	if err == nil {
		t.Fatal("Health() = nil, want error")
	}
	if code := CodeOf(err); code != CodeSiteUnreachable {
		t.Fatalf("CodeOf = %q, want %q (err=%v)", code, CodeSiteUnreachable, err)
	}
	if !IsRetryable(err) {
		t.Fatal("连接失败应标记为可重试")
	}
	if !errors.Is(err, syscall.ECONNREFUSED) {
		t.Fatalf("errors.Is(ECONNREFUSED) = false, err = %v", err)
	}
}

func TestContextTimeout(t *testing.T) {
	c := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		// 故意拖过调用方超时；handler 忽略 ctx 以确保是客户端先放弃。
		time.Sleep(300 * time.Millisecond)
		writeJSON(w, `{"ok": true}`)
	}, nil)

	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()

	start := time.Now()
	_, err := c.Health(ctx)
	if err == nil {
		t.Fatal("Health() = nil, want error")
	}
	if elapsed := time.Since(start); elapsed > 2*time.Second {
		t.Fatalf("超时未生效，耗时 %v", elapsed)
	}
	if code := CodeOf(err); code != CodeSiteUnreachable {
		t.Fatalf("CodeOf = %q, want %q (err=%v)", code, CodeSiteUnreachable, err)
	}
	if !IsRetryable(err) {
		t.Fatal("超时应标记为可重试")
	}
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("errors.Is(context.DeadlineExceeded) = false, err = %v", err)
	}
}

func TestTLSInvalid(t *testing.T) {
	srv := newTestServer(t, func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, `{"ok": true}`)
	})
	c := newClientForServer(t, srv, func(cfg *Config) {
		// 空根证书池：服务端自签证书必然校验失败。
		cfg.RootCAs = x509.NewCertPool()
	})

	_, err := c.Health(context.Background())
	if err == nil {
		t.Fatal("Health() = nil, want error")
	}
	if code := CodeOf(err); code != CodeSiteTLSInvalid {
		t.Fatalf("CodeOf = %q, want %q (err=%v)", code, CodeSiteTLSInvalid, err)
	}
	if IsRetryable(err) {
		t.Fatal("TLS 证书错误不应标记为可重试")
	}
}

func TestDialerResolvesAndVerifiesHostname(t *testing.T) {
	srv := newTestServer(t, func(w http.ResponseWriter, r *http.Request) {
		assertRequestBasics(t, r, "/wp-json/wpbot/v1/health")
		if !strings.HasPrefix(r.Host, "example.com") {
			t.Errorf("Host = %q, want 以 example.com 开头（说明 TLS 仍按域名校验）", r.Host)
		}
		writeJSON(w, `{"ok": true}`)
	})
	_, port, err := net.SplitHostPort(srv.Listener.Addr().String())
	if err != nil {
		t.Fatalf("解析测试站点地址失败: %v", err)
	}

	resolver := resolverFor("example.com", "127.0.0.1")
	pool := x509.NewCertPool()
	pool.AddCert(srv.Certificate())
	c, err := New(Config{
		BaseURL:              &url.URL{Scheme: "https", Host: net.JoinHostPort("example.com", port)},
		Username:             testUsername,
		AppPassword:          testAppPassword,
		HTTPTimeout:          5 * time.Second,
		AllowPrivateNetworks: true,
		Resolver:             resolver,
		RootCAs:              pool,
	})
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}

	if _, err := c.Health(context.Background()); err != nil {
		t.Fatalf("Health() error = %v（域名 example.com 由桩解析到 127.0.0.1 后应能建连）", err)
	}
	if resolver.calls == 0 {
		t.Fatal("拨号前未调用 Resolver，DNS rebinding 防护未生效")
	}
}

func TestDialerBlocksReboundMetadataIP(t *testing.T) {
	srv := newTestServer(t, func(w http.ResponseWriter, r *http.Request) {
		t.Error("请求不应到达服务端：拨号阶段就应被 SSRF 拦截")
	})
	_, port, err := net.SplitHostPort(srv.Listener.Addr().String())
	if err != nil {
		t.Fatalf("解析测试站点地址失败: %v", err)
	}

	pool := x509.NewCertPool()
	pool.AddCert(srv.Certificate())
	c, err := New(Config{
		BaseURL:              &url.URL{Scheme: "https", Host: net.JoinHostPort("rebind.example.com", port)},
		Username:             testUsername,
		AppPassword:          testAppPassword,
		HTTPTimeout:          2 * time.Second,
		AllowPrivateNetworks: true,
		Resolver:             resolverFor("rebind.example.com", "169.254.169.254"),
		RootCAs:              pool,
	})
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}

	_, err = c.Health(context.Background())
	if err == nil {
		t.Fatal("Health() = nil, want SSRF 拦截错误")
	}
	if code := CodeOf(err); code != CodeSiteSSRFBlocked {
		t.Fatalf("CodeOf = %q, want %q (err=%v)", code, CodeSiteSSRFBlocked, err)
	}
	if IsRetryable(err) {
		t.Fatal("拨号阶段的 SSRF 拦截不应标记为可重试")
	}
}

func TestNewRejectsInvalidConfig(t *testing.T) {
	valid := func() *url.URL {
		return &url.URL{Scheme: "https", Host: "example.com"}
	}

	cases := []struct {
		name string
		cfg  Config
	}{
		{name: "BaseURL 为空", cfg: Config{}},
		{name: "http 协议", cfg: Config{BaseURL: &url.URL{Scheme: "http", Host: "example.com"}}},
		{name: "缺少主机名", cfg: Config{BaseURL: &url.URL{Scheme: "https"}}},
		{name: "带 userinfo", cfg: Config{BaseURL: &url.URL{Scheme: "https", Host: "example.com", User: url.UserPassword("u", "p")}}},
		{name: "带查询串", cfg: Config{BaseURL: &url.URL{Scheme: "https", Host: "example.com", RawQuery: "a=1"}}},
		{name: "带 fragment", cfg: Config{BaseURL: &url.URL{Scheme: "https", Host: "example.com", Fragment: "frag"}}},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if c, err := New(tc.cfg); err == nil {
				t.Fatalf("New() = %v, want error", c)
			}
		})
	}

	c, err := New(Config{BaseURL: valid()})
	if err != nil {
		t.Fatalf("New(合法配置) error = %v", err)
	}
	if got := c.BaseURL(); got != "https://example.com" {
		t.Fatalf("BaseURL() = %q, want %q", got, "https://example.com")
	}
	// 默认值必须按规格生效。
	if c.httpClient.Timeout != DefaultHTTPTimeout {
		t.Fatalf("默认 Timeout = %v, want %v", c.httpClient.Timeout, DefaultHTTPTimeout)
	}
	if c.maxBodyBytes != DefaultMaxBodyBytes {
		t.Fatalf("默认 MaxBodyBytes = %d, want %d", c.maxBodyBytes, DefaultMaxBodyBytes)
	}
	if c.userAgent != DefaultUserAgent {
		t.Fatalf("默认 UserAgent = %q, want %q", c.userAgent, DefaultUserAgent)
	}
	if c.resolver == nil {
		t.Fatal("默认 Resolver 不应为 nil")
	}

	custom, err := New(Config{
		BaseURL:      valid(),
		HTTPTimeout:  2 * time.Second,
		MaxBodyBytes: 4096,
		UserAgent:    "custom-agent/9",
	})
	if err != nil {
		t.Fatalf("New(自定义配置) error = %v", err)
	}
	if custom.httpClient.Timeout != 2*time.Second || custom.maxBodyBytes != 4096 || custom.userAgent != "custom-agent/9" {
		t.Fatalf("自定义配置未生效: timeout=%v max=%d ua=%q", custom.httpClient.Timeout, custom.maxBodyBytes, custom.userAgent)
	}
}

func TestErrorHelpers(t *testing.T) {
	if code := CodeOf(nil); code != "" {
		t.Fatalf("CodeOf(nil) = %q, want 空", code)
	}
	if code := CodeOf(errors.New("plain")); code != "" {
		t.Fatalf("CodeOf(普通 error) = %q, want 空", code)
	}
	if IsRetryable(nil) || IsRetryable(errors.New("plain")) {
		t.Fatal("IsRetryable 对非 *Error 应返回 false")
	}

	base := &Error{Code: CodeSiteUnreachable, Message: "站点不可达", Retryable: true}
	if code := CodeOf(base); code != CodeSiteUnreachable {
		t.Fatalf("CodeOf(*Error) = %q", code)
	}
	if !IsRetryable(base) {
		t.Fatal("IsRetryable(*Error) = false, want true")
	}
	wrapped := fmt.Errorf("上层包装: %w", base)
	if code := CodeOf(wrapped); code != CodeSiteUnreachable {
		t.Fatalf("CodeOf(包装后的 *Error) = %q, want %q", code, CodeSiteUnreachable)
	}
	if !IsRetryable(wrapped) {
		t.Fatal("IsRetryable(包装后的 *Error) = false, want true")
	}

	cause := errors.New("底层原因")
	withCause := &Error{Code: CodeSiteUnreachable, Cause: cause}
	if !errors.Is(withCause, cause) {
		t.Fatal("errors.Is 未穿透 Cause")
	}
	if withCause.Unwrap() != cause {
		t.Fatal("Unwrap() 未返回 Cause")
	}
	if got := withCause.Error(); !strings.Contains(got, "底层原因") || !strings.Contains(got, CodeSiteUnreachable) {
		t.Fatalf("Error() = %q", got)
	}

	var nilErr *Error
	if got := nilErr.Error(); got != "<nil>" {
		t.Fatalf("nil *Error Error() = %q, want <nil>", got)
	}
	if nilErr.Unwrap() != nil {
		t.Fatal("nil *Error Unwrap() != nil")
	}
}

func TestRouteSecretInPath(t *testing.T) {
	base, _ := url.Parse("https://example.com")
	client, err := New(Config{BaseURL: base, Username: "u", AppPassword: "p", RouteSecret: "ABCDEFGHJK"})
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}
	health := client.endpoint("health")
	if want := "https://example.com/wp-json/wpbot/v1/ABCDEFGHJK/health"; health.String() != want {
		t.Fatalf("endpoint = %q, want %q", health.String(), want)
	}
	if _, err := New(Config{BaseURL: base, RouteSecret: "short"}); err == nil {
		t.Fatal("New() with short RouteSecret must fail")
	}
	// 无前缀：向后兼容空 secret（插件已不再服务无前缀路径）。
	legacy, err := New(Config{BaseURL: base})
	if err != nil {
		t.Fatalf("New() legacy error = %v", err)
	}
	if got := legacy.endpoint("health").String(); got != "https://example.com/wp-json/wpbot/v1/health" {
		t.Fatalf("legacy endpoint = %q", got)
	}
}
