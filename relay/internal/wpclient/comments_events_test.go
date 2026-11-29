package wpclient

// 本文件覆盖评论与事件方法 ListComments / GetComment / ModerateComment / ListEvents。
// 测试复用 client_test.go 与 write_test.go 的 newTestClient / writeJSON /
// captureWrite / assertWriteRequest / assertWPError 等 helper，不重复搭建站点。

import (
	"context"
	"io"
	"net/http"
	"net/url"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
)

// commentListBody 是 GET /comments 的成功响应（docs/api-reference.md 3.2、4.10）。
const commentListBody = `{
  "items": [
    {
      "id": 456,
      "post_id": 123,
      "post_title": "季度更新",
      "parent_id": 0,
      "author_name": "访客A",
      "author_email_masked": "a***@example.com",
      "content": "请问这句话是什么意思？",
      "content_truncated": false,
      "status": "hold",
      "link": "https://example.com/?p=123#comment-456",
      "date_gmt": "2026-11-29T03:00:00Z",
      "site_timezone": "Asia/Shanghai"
    },
    {
      "id": 457,
      "post_id": 123,
      "post_title": "季度更新",
      "parent_id": 456,
      "author_name": "访客B",
      "author_email_masked": "b***@example.com",
      "content": "回复内容……（超过 500 字符已截断）",
      "content_truncated": true,
      "status": "approve",
      "link": "https://example.com/?p=123#comment-457",
      "date_gmt": "2026-11-29T03:10:00Z",
      "site_timezone": "Asia/Shanghai"
    }
  ],
  "pagination": {"page": 2, "per_page": 10, "total": 42, "total_pages": 5}
}`

// commentDetailBody 是 GET /comments/{id} 的成功响应（docs/api-reference.md 3.2、4.11）。
const commentDetailBody = `{
  "id": 456,
  "post_id": 123,
  "post_title": "季度更新",
  "parent_id": 0,
  "author_name": "访客A",
  "author_email_masked": "a***@example.com",
  "content": "请问这句话是什么意思？……（超过 500 字符已截断）",
  "content_truncated": true,
  "status": "hold",
  "link": "https://example.com/?p=123#comment-456",
  "date_gmt": "2026-11-29T03:00:00Z",
  "site_timezone": "Asia/Shanghai"
}`

// 1. ListComments：断言方法与路径、四个查询参数，以及 items 与 pagination 解析。
func TestListComments(t *testing.T) {
	wantQuery := url.Values{
		"status":   {"hold"},
		"post":     {"123"},
		"page":     {"2"},
		"per_page": {"10"},
	}

	c := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		assertRequestBasics(t, r, "/wp-json/wpbot/v1/comments")
		if got := r.URL.Query(); !reflect.DeepEqual(got, wantQuery) {
			t.Errorf("查询参数 = %#v, want %#v", got, wantQuery)
		}
		writeJSON(w, commentListBody)
	}, nil)

	got, err := c.ListComments(context.Background(), ListCommentsParams{
		Status:  "hold",
		Post:    123,
		Page:    2,
		PerPage: 10,
	})
	if err != nil {
		t.Fatalf("ListComments() error = %v", err)
	}
	if len(got.Items) != 2 {
		t.Fatalf("Items 数量 = %d, want 2", len(got.Items))
	}

	first := got.Items[0]
	if first.ID != 456 || first.PostID != 123 || first.PostTitle != "季度更新" || first.ParentID != 0 {
		t.Fatalf("Items[0] 基础字段 = %#v", first)
	}
	if first.AuthorName != "访客A" || first.AuthorEmailMasked != "a***@example.com" {
		t.Fatalf("Items[0] 作者字段 = %#v", first)
	}
	if first.Content != "请问这句话是什么意思？" || first.ContentTruncated {
		t.Fatalf("Items[0] 正文字段 = %#v", first)
	}
	if first.Status != "hold" || first.Link != "https://example.com/?p=123#comment-456" {
		t.Fatalf("Items[0] 状态/链接 = %#v", first)
	}
	if first.DateGMT != "2026-11-29T03:00:00Z" || first.SiteTimezone != "Asia/Shanghai" {
		t.Fatalf("Items[0] 时间字段 = %#v", first)
	}

	second := got.Items[1]
	if second.ParentID != 456 || !second.ContentTruncated || second.Status != "approve" {
		t.Fatalf("Items[1] 字段 = %#v", second)
	}

	wantPagination := Pagination{Page: 2, PerPage: 10, Total: 42, TotalPages: 5}
	if got.Pagination != wantPagination {
		t.Fatalf("Pagination = %#v, want %#v", got.Pagination, wantPagination)
	}
}

// 2. ListComments 零值参数：不产生查询串。
func TestListCommentsZeroParamsOmitQuery(t *testing.T) {
	c := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		assertRequestBasics(t, r, "/wp-json/wpbot/v1/comments")
		if r.URL.RawQuery != "" {
			t.Errorf("零值参数不应产生查询串，实际 %q", r.URL.RawQuery)
		}
		writeJSON(w, `{"items": [], "pagination": {"page": 1, "per_page": 20, "total": 0, "total_pages": 0}}`)
	}, nil)

	got, err := c.ListComments(context.Background(), ListCommentsParams{})
	if err != nil {
		t.Fatalf("ListComments() error = %v", err)
	}
	if len(got.Items) != 0 {
		t.Fatalf("Items = %#v, want 空", got.Items)
	}
	if got.Pagination.Page != 1 || got.Pagination.PerPage != 20 {
		t.Fatalf("Pagination = %#v, want 插件默认分页", got.Pagination)
	}
}

// 3. GetComment：成功解析（含脱敏邮箱与截断标志）。
func TestGetComment(t *testing.T) {
	c := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		assertRequestBasics(t, r, "/wp-json/wpbot/v1/comments/456")
		if r.URL.RawQuery != "" {
			t.Errorf("详情请求不应带查询串，实际 %q", r.URL.RawQuery)
		}
		writeJSON(w, commentDetailBody)
	}, nil)

	got, err := c.GetComment(context.Background(), 456)
	if err != nil {
		t.Fatalf("GetComment() error = %v", err)
	}
	if got.ID != 456 || got.PostID != 123 || got.PostTitle != "季度更新" || got.ParentID != 0 {
		t.Fatalf("Comment 基础字段 = %#v", got)
	}
	if got.AuthorName != "访客A" {
		t.Fatalf("AuthorName = %q, want 访客A", got.AuthorName)
	}
	if got.AuthorEmailMasked != "a***@example.com" {
		t.Fatalf("AuthorEmailMasked = %q, want a***@example.com（邮箱必须脱敏）", got.AuthorEmailMasked)
	}
	if !got.ContentTruncated {
		t.Fatalf("ContentTruncated = false, want true")
	}
	if got.Status != "hold" || got.Link != "https://example.com/?p=123#comment-456" {
		t.Fatalf("Status/Link = %q / %q", got.Status, got.Link)
	}
	if got.DateGMT != "2026-11-29T03:00:00Z" || got.SiteTimezone != "Asia/Shanghai" {
		t.Fatalf("DateGMT/SiteTimezone = %q / %q", got.DateGMT, got.SiteTimezone)
	}
}

// 4. GetComment：id <= 0 本地拒绝，不发请求。
func TestGetCommentRejectsInvalidID(t *testing.T) {
	var hits atomic.Int32
	c := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		writeJSON(w, commentDetailBody)
	}, nil)

	for _, id := range []int64{0, -1} {
		comment, err := c.GetComment(context.Background(), id)
		assertWPError(t, err, "WP_INVALID_PARAM", false, -1)
		if comment.ID != 0 {
			t.Fatalf("id=%d 失败时 Comment 应为零值，实际 %#v", id, comment)
		}
	}
	if got := hits.Load(); got != 0 {
		t.Fatalf("服务器收到 %d 次请求，want 0（非法 id 不应发请求）", got)
	}
}

// 5. GetComment：404 WP_OBJECT_NOT_FOUND 信封原样返回。
func TestGetCommentNotFoundEnvelope(t *testing.T) {
	const body = `{"code":"WP_OBJECT_NOT_FOUND","message":"评论不存在或不可见","request_id":"req_0123456789abcdef0123456789abcdef","retryable":false,"details":{"comment_id":"456"}}`
	c := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		writeStatusJSON(w, http.StatusNotFound, body)
	}, nil)

	comment, err := c.GetComment(context.Background(), 456)
	wpErr := assertWPError(t, err, "WP_OBJECT_NOT_FOUND", false, http.StatusNotFound)
	if wpErr.RequestID != "req_0123456789abcdef0123456789abcdef" {
		t.Fatalf("RequestID = %q", wpErr.RequestID)
	}
	if wpErr.Message != "评论不存在或不可见" {
		t.Fatalf("Message = %q", wpErr.Message)
	}
	if !reflect.DeepEqual(wpErr.Details, map[string]any{"comment_id": "456"}) {
		t.Fatalf("Details = %#v, want comment_id=456", wpErr.Details)
	}
	if comment.ID != 0 {
		t.Fatalf("失败时 Comment 应为零值，实际 %#v", comment)
	}
}

// 6. ModerateComment：approve/spam/trash 三条路径都断言 URL、固定 {} body 与幂等键。
func TestModerateCommentActions(t *testing.T) {
	cases := []struct {
		action CommentStatusAction
		key    string
	}{
		{action: CommentApprove, key: "comment-approve-001"},
		{action: CommentSpam, key: "comment-spam-001"},
		{action: CommentTrash, key: "comment-trash-001"},
	}

	for _, tc := range cases {
		t.Run(string(tc.action), func(t *testing.T) {
			requests := make(chan capturedWrite, 1)
			c := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
				requests <- captureWrite(r)
				writeJSON(w, `{"id":456,"status":"`+string(tc.action)+`","changed":true,"date_gmt":"2026-11-29T05:41:00Z"}`)
			}, nil)

			result, err := c.ModerateComment(context.Background(), 456, tc.action, tc.key)
			if err != nil {
				t.Fatalf("ModerateComment(%q) error = %v", tc.action, err)
			}

			got := mustReceiveWrite(t, requests)
			assertWriteRequest(t, got, "/wp-json/wpbot/v1/comments/456/"+string(tc.action), tc.key)
			if body := strings.TrimSpace(string(got.body)); body != "{}" {
				t.Fatalf("请求体 = %q, want {}", body)
			}
			if fields := decodeJSONObject(t, got.body); len(fields) != 0 {
				t.Fatalf("请求体字段 = %#v, want 空对象", fields)
			}

			want := CommentStatusResult{
				ID:      456,
				Status:  string(tc.action),
				Changed: true,
				DateGMT: "2026-11-29T05:41:00Z",
			}
			if result != want {
				t.Fatalf("CommentStatusResult = %#v, want %#v", result, want)
			}
		})
	}
}

// 7. ModerateComment：changed=false（已处于目标状态）按成功解析，不是错误。
func TestModerateCommentChangedFalse(t *testing.T) {
	c := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, `{"id":456,"status":"approve","changed":false}`)
	}, nil)

	result, err := c.ModerateComment(context.Background(), 456, CommentApprove, "comment-approve-002")
	if err != nil {
		t.Fatalf("ModerateComment() error = %v（changed=false 不是错误）", err)
	}
	if result.ID != 456 || result.Status != "approve" || result.Changed {
		t.Fatalf("CommentStatusResult = %#v, want id=456 status=approve changed=false", result)
	}
	if result.DateGMT != "" {
		t.Fatalf("DateGMT = %q, want 空（可选字段缺省）", result.DateGMT)
	}
}

// 8. ModerateComment：空幂等键 / 非法 action / 非法 id 本地拒绝，不发请求。
func TestModerateCommentRejectsInvalidInput(t *testing.T) {
	var hits atomic.Int32
	c := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		writeJSON(w, `{"id":456,"status":"approve","changed":true}`)
	}, nil)

	cases := []struct {
		name   string
		id     int64
		action CommentStatusAction
		key    string
	}{
		{name: "空幂等键", id: 456, action: CommentApprove, key: ""},
		{name: "空白幂等键", id: 456, action: CommentSpam, key: " \t "},
		{name: "非法 action delete", id: 456, action: "delete", key: "comment-key-001"},
		{name: "非法 action 空", id: 456, action: "", key: "comment-key-002"},
		{name: "非法 id", id: 0, action: CommentTrash, key: "comment-key-003"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			result, err := c.ModerateComment(context.Background(), tc.id, tc.action, tc.key)
			assertWPError(t, err, "WP_INVALID_PARAM", false, -1)
			if result.ID != 0 {
				t.Fatalf("失败时 CommentStatusResult 应为零值，实际 %#v", result)
			}
		})
	}
	if got := hits.Load(); got != 0 {
		t.Fatalf("服务器收到 %d 次请求，want 0（本地拒绝不应发请求）", got)
	}
}

// 9. ModerateComment：409 WP_IDEMPOTENCY_CONFLICT 信封透传。
func TestModerateCommentIdempotencyConflict(t *testing.T) {
	const body = `{"code":"WP_IDEMPOTENCY_CONFLICT","message":"同幂等键不同请求体","request_id":"req_conflict_comment","retryable":false,"details":{"comment_id":"456"}}`
	c := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		writeStatusJSON(w, http.StatusConflict, body)
	}, nil)

	result, err := c.ModerateComment(context.Background(), 456, CommentApprove, "comment-approve-003")
	wpErr := assertWPError(t, err, "WP_IDEMPOTENCY_CONFLICT", false, http.StatusConflict)
	if wpErr.RequestID != "req_conflict_comment" {
		t.Fatalf("RequestID = %q", wpErr.RequestID)
	}
	if wpErr.Message != "同幂等键不同请求体" {
		t.Fatalf("Message = %q", wpErr.Message)
	}
	if result.ID != 0 {
		t.Fatalf("失败时 CommentStatusResult 应为零值，实际 %#v", result)
	}
}

// 10. ListEvents：无参数时不带查询串，items 可为空数组，解析 next_since。
func TestListEventsNoParams(t *testing.T) {
	const body = `{"items": [], "next_since": "2026-11-29T03:00:00Z"}`
	c := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		assertRequestBasics(t, r, "/wp-json/wpbot/v1/events")
		if r.URL.RawQuery != "" {
			t.Errorf("零值参数不应产生查询串，实际 %q", r.URL.RawQuery)
		}
		writeJSON(w, body)
	}, nil)

	got, err := c.ListEvents(context.Background(), ListEventsParams{})
	if err != nil {
		t.Fatalf("ListEvents() error = %v", err)
	}
	if len(got.Items) != 0 {
		t.Fatalf("Items = %#v, want 空数组", got.Items)
	}
	if got.NextSince != "2026-11-29T03:00:00Z" {
		t.Fatalf("NextSince = %q, want 2026-11-29T03:00:00Z", got.NextSince)
	}
}

// 11. ListEvents：since/limit/types 编码正确（types 用逗号连接），事件字段解析。
func TestListEventsQueryParams(t *testing.T) {
	wantQuery := url.Values{
		"since": {"2026-11-29T00:00:00Z"},
		"limit": {"25"},
		"types": {"comment.pending,post.updated"},
	}
	const body = `{
	  "items": [
	    {
	      "event_id": "evt_01J8Z4A7B8C9D0E1F2G3H4J5K6",
	      "type": "comment.pending",
	      "object": {"type": "comment", "id": 456, "post_id": 123},
	      "summary": "新评论待审核：访客A",
	      "occurred_at": "2026-11-29T03:00:00Z"
	    }
	  ],
	  "next_since": "2026-11-29T03:00:00Z"
	}`

	c := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		assertRequestBasics(t, r, "/wp-json/wpbot/v1/events")
		if got := r.URL.Query(); !reflect.DeepEqual(got, wantQuery) {
			t.Errorf("查询参数 = %#v, want %#v", got, wantQuery)
		}
		writeJSON(w, body)
	}, nil)

	got, err := c.ListEvents(context.Background(), ListEventsParams{
		Since: "2026-11-29T00:00:00Z",
		Limit: 25,
		Types: []string{"comment.pending", "post.updated"},
	})
	if err != nil {
		t.Fatalf("ListEvents() error = %v", err)
	}
	if len(got.Items) != 1 {
		t.Fatalf("Items 数量 = %d, want 1", len(got.Items))
	}

	event := got.Items[0]
	if event.EventID != "evt_01J8Z4A7B8C9D0E1F2G3H4J5K6" || event.Type != "comment.pending" {
		t.Fatalf("事件标识字段 = %#v", event)
	}
	if event.Object.Type != "comment" || event.Object.ID != 456 || event.Object.PostID != 123 {
		t.Fatalf("Object = %#v, want comment/456/post_id=123", event.Object)
	}
	if event.Summary != "新评论待审核：访客A" || event.OccurredAt != "2026-11-29T03:00:00Z" {
		t.Fatalf("Summary/OccurredAt = %q / %q", event.Summary, event.OccurredAt)
	}
	if got.NextSince != "2026-11-29T03:00:00Z" {
		t.Fatalf("NextSince = %q", got.NextSince)
	}
}

// 12. ListEvents：缺 next_since 或事件缺 event_id → SITE_RESPONSE_INVALID。
func TestListEventsResponseInvalid(t *testing.T) {
	cases := []struct {
		name string
		body string
	}{
		{
			name: "缺少 next_since",
			body: `{"items": []}`,
		},
		{
			name: "next_since 为空",
			body: `{"items": [], "next_since": ""}`,
		},
		{
			name: "事件缺少 event_id",
			body: `{
			  "items": [
			    {
			      "type": "comment.pending",
			      "object": {"type": "comment", "id": 456},
			      "summary": "新评论待审核：访客A",
			      "occurred_at": "2026-11-29T03:00:00Z"
			    }
			  ],
			  "next_since": "2026-11-29T03:00:00Z"
			}`,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
				writeJSON(w, tc.body)
			}, nil)

			got, err := c.ListEvents(context.Background(), ListEventsParams{})
			assertWPError(t, err, CodeSiteResponseInvalid, false, http.StatusOK)
			if len(got.Items) != 0 || got.NextSince != "" {
				t.Fatalf("失败时 EventList 应为零值，实际 %#v", got)
			}
		})
	}
}

// 13. 错误映射沿用：401/403 回落 SITE_CREDENTIALS_INVALID，429 回落 SITE_RATE_LIMITED。
func TestCommentEventErrorMappingFallback(t *testing.T) {
	cases := []struct {
		name          string
		status        int
		header        map[string]string
		wantCode      string
		wantRetryable bool
		wantDetail    map[string]any
		call          func(*Client) error
	}{
		{
			name:     "GetComment 401 无信封",
			status:   http.StatusUnauthorized,
			wantCode: CodeSiteCredentialsInvalid,
			call: func(c *Client) error {
				_, err := c.GetComment(context.Background(), 456)
				return err
			},
		},
		{
			name:     "ListComments 403 无信封",
			status:   http.StatusForbidden,
			wantCode: CodeSiteCredentialsInvalid,
			call: func(c *Client) error {
				_, err := c.ListComments(context.Background(), ListCommentsParams{})
				return err
			},
		},
		{
			name:          "ListEvents 429 无信封带 Retry-After",
			status:        http.StatusTooManyRequests,
			header:        map[string]string{"Retry-After": "30"},
			wantCode:      CodeSiteRateLimited,
			wantRetryable: true,
			wantDetail:    map[string]any{"retry_after": 30},
			call: func(c *Client) error {
				_, err := c.ListEvents(context.Background(), ListEventsParams{})
				return err
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
				for k, v := range tc.header {
					w.Header().Set(k, v)
				}
				w.Header().Set("Content-Type", "text/plain; charset=utf-8")
				w.WriteHeader(tc.status)
				_, _ = io.WriteString(w, "request rejected")
			}, nil)

			wpErr := assertWPError(t, tc.call(c), tc.wantCode, tc.wantRetryable, tc.status)
			if tc.wantDetail != nil && !reflect.DeepEqual(wpErr.Details, tc.wantDetail) {
				t.Fatalf("Details = %#v, want %#v", wpErr.Details, tc.wantDetail)
			}
			if tc.wantDetail == nil && wpErr.Details != nil {
				t.Fatalf("Details = %#v, want nil", wpErr.Details)
			}
		})
	}
}
