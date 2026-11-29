package wpclient

// 本文件覆盖 UpdatePost（PATCH /posts/{id}，docs/api-reference.md 4.7）。
// 复用 client_test.go / write_test.go 的 newTestClient、captureWrite 等 helper。

import (
	"context"
	"net/http"
	"reflect"
	"sync/atomic"
	"testing"
)

// 更新成功响应（docs/api-reference.md 4.7、3.1）：返回完整 Post 对象。
const updatedPostBody = `{
  "id": 321,
  "type": "post",
  "status": "draft",
  "title": "季度更新（修订）",
  "slug": "quarterly-update",
  "excerpt": "修订后的摘要。",
  "link": "",
  "edit_link": "https://example.com/wp-admin/post.php?post=321&action=edit",
  "author": {"id": 7, "display_name": "站点管理员"},
  "date_gmt": "2026-11-29T06:00:00Z",
  "modified_gmt": "2026-11-29T06:05:00Z",
  "site_timezone": "Asia/Shanghai",
  "content_format": "html",
  "content": "<p>修订后的正文。</p>",
  "content_truncated": false,
  "categories": [{"id": 3, "name": "公告"}],
  "tags": []
}`

func stringPtr(value string) *string { return &value }

func TestUpdatePostSuccess(t *testing.T) {
	requests := make(chan capturedWrite, 1)
	c := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		requests <- captureWrite(r)
		writeJSON(w, updatedPostBody)
	}, nil)

	post, err := c.UpdatePost(context.Background(), 321, UpdatePostRequest{
		Title:   stringPtr("季度更新（修订）"),
		Content: stringPtr("<p>修订后的正文。</p>"),
	}, "2026-11-29T06:00:00Z", "update-key-001")
	if err != nil {
		t.Fatalf("UpdatePost() error = %v", err)
	}

	got := mustReceiveWrite(t, requests)
	if got.method != http.MethodPatch {
		t.Errorf("method = %q, want PATCH", got.method)
	}
	if got.path != "/wp-json/wpbot/v1/posts/321" {
		t.Errorf("path = %q", got.path)
	}
	if value := got.header.Get("Idempotency-Key"); value != "update-key-001" {
		t.Errorf("Idempotency-Key = %q", value)
	}
	if value := got.header.Get("X-WPBot-Expected-Version"); value != "2026-11-29T06:00:00Z" {
		t.Errorf("X-WPBot-Expected-Version = %q", value)
	}
	if got.basicUser != testUsername || got.basicPass != testAppPassword || !got.basicOK {
		t.Errorf("Basic Auth = %q:%q", got.basicUser, got.basicPass)
	}

	wantBody := map[string]any{
		"title":   "季度更新（修订）",
		"content": "<p>修订后的正文。</p>",
	}
	if body := decodeJSONObject(t, got.body); !reflect.DeepEqual(body, wantBody) {
		t.Fatalf("body = %v, want %v", body, wantBody)
	}

	if post.ID != 321 || post.Title != "季度更新（修订）" {
		t.Fatalf("post = %+v", post)
	}
	if post.ModifiedGMT != "2026-11-29T06:05:00Z" {
		t.Fatalf("modified = %q", post.ModifiedGMT)
	}
}

func TestUpdatePostOmitsExpectedVersionWhenEmpty(t *testing.T) {
	requests := make(chan capturedWrite, 1)
	c := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		requests <- captureWrite(r)
		writeJSON(w, updatedPostBody)
	}, nil)
	if _, err := c.UpdatePost(context.Background(), 321, UpdatePostRequest{
		Excerpt: stringPtr("新摘要"),
	}, "", "update-key-002"); err != nil {
		t.Fatalf("UpdatePost() error = %v", err)
	}
	got := mustReceiveWrite(t, requests)
	if value := got.header.Get("X-WPBot-Expected-Version"); value != "" {
		t.Fatalf("expected no version header, got %q", value)
	}
}

func TestUpdatePostEncodesEmptyTermLists(t *testing.T) {
	requests := make(chan capturedWrite, 1)
	c := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		requests <- captureWrite(r)
		writeJSON(w, updatedPostBody)
	}, nil)

	empty := []int64{}
	if _, err := c.UpdatePost(context.Background(), 321, UpdatePostRequest{
		Categories: &empty,
	}, "", "update-key-003"); err != nil {
		t.Fatalf("UpdatePost() error = %v", err)
	}

	body := decodeJSONObject(t, mustReceiveWrite(t, requests).body)
	categories, ok := body["categories"].([]any)
	if !ok || len(categories) != 0 {
		t.Fatalf("categories = %v, want empty array (clearing terms)", body["categories"])
	}
	if _, present := body["tags"]; present {
		t.Fatal("nil tags must be omitted")
	}
}

func TestUpdatePostRequiresIdempotencyKey(t *testing.T) {
	var called atomic.Bool
	c := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		called.Store(true)
		writeJSON(w, updatedPostBody)
	}, nil)
	_, err := c.UpdatePost(context.Background(), 321, UpdatePostRequest{Title: stringPtr("x")}, "", "")
	assertWPError(t, err, codeWPInvalidParam, false, -1)
	if called.Load() {
		t.Fatal("缺少 Idempotency-Key 时不应发出请求")
	}
}

func TestUpdatePostRejectsInvalidID(t *testing.T) {
	c := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		t.Fatal("invalid id must not reach the site")
	}, nil)
	_, err := c.UpdatePost(context.Background(), 0, UpdatePostRequest{Title: stringPtr("x")}, "", "key")
	assertWPError(t, err, codeWPInvalidParam, false, -1)
}

func TestUpdatePostVersionConflictPassthrough(t *testing.T) {
	c := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		writeStatusJSON(w, http.StatusConflict,
			`{"code":"WP_VERSION_CONFLICT","message":"文章在读取后已被他人修改，请重新读取后再操作",`+
				`"request_id":"req_22222222222222222222222222222222","retryable":false,"details":{"post_id":321}}`)
	}, nil)
	_, err := c.UpdatePost(context.Background(), 321, UpdatePostRequest{
		Title: stringPtr("x"),
	}, "2026-11-29T05:00:00Z", "key")
	assertWPError(t, err, "WP_VERSION_CONFLICT", false, http.StatusConflict)
}

func TestUpdatePostResponseValidation(t *testing.T) {
	tests := []struct {
		name string
		body string
	}{
		{name: "missing id", body: `{"status":"draft"}`},
		{name: "missing status", body: `{"id":321}`},
	}
	for _, testCase := range tests {
		t.Run(testCase.name, func(t *testing.T) {
			c := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
				writeJSON(w, testCase.body)
			}, nil)
			_, err := c.UpdatePost(context.Background(), 321, UpdatePostRequest{Title: stringPtr("x")}, "", "key")
			assertWPError(t, err, CodeSiteResponseInvalid, false, http.StatusOK)
		})
	}
}
