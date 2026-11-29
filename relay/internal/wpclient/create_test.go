package wpclient

// 本文件覆盖 CreatePost（POST /posts，docs/api-reference.md 4.5）。
// 复用 client_test.go / write_test.go 的 newTestClient、captureWrite 等 helper。

import (
	"context"
	"encoding/json"
	"net/http"
	"reflect"
	"sync/atomic"
	"testing"
)

// 创建草稿成功响应（docs/api-reference.md 4.5、4.6）：返回完整 Post，状态固定 draft。
const createdDraftBody = `{
  "id": 321,
  "type": "post",
  "status": "draft",
  "title": "季度更新",
  "slug": "quarterly-update",
  "excerpt": "本季度站点更新说明。",
  "link": "",
  "edit_link": "https://example.com/wp-admin/post.php?post=321&action=edit",
  "author": {"id": 7, "display_name": "站点管理员"},
  "date_gmt": "2026-11-29T06:00:00Z",
  "modified_gmt": "2026-11-29T06:00:00Z",
  "site_timezone": "Asia/Shanghai",
  "content_format": "html",
  "content": "<p>本季度更新。</p>",
  "content_truncated": false,
  "categories": [{"id": 3, "name": "公告"}],
  "tags": []
}`

func TestCreatePostSuccess(t *testing.T) {
	requests := make(chan capturedWrite, 1)
	c := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		requests <- captureWrite(r)
		writeStatusJSON(w, http.StatusCreated, createdDraftBody)
	}, nil)

	post, err := c.CreatePost(context.Background(), CreatePostRequest{
		Title:      "季度更新",
		Content:    "<p>本季度更新。</p>",
		Status:     "draft",
		Categories: []int64{3},
	}, "create-draft-key-001")
	if err != nil {
		t.Fatalf("CreatePost() error = %v", err)
	}

	got := mustReceiveWrite(t, requests)
	assertWriteRequest(t, got, "/wp-json/wpbot/v1/posts", "create-draft-key-001")

	body := decodeJSONObject(t, got.body)
	wantBody := map[string]any{
		"title":      "季度更新",
		"content":    "<p>本季度更新。</p>",
		"status":     "draft",
		"categories": []any{float64(3)},
	}
	if !reflect.DeepEqual(body, wantBody) {
		t.Fatalf("body = %v, want %v", body, wantBody)
	}

	if post.ID != 321 || post.Status != "draft" {
		t.Fatalf("post = %+v", post)
	}
	if post.EditLink == "" {
		t.Fatal("EditLink is empty")
	}
}

func TestCreatePostRequiresIdempotencyKey(t *testing.T) {
	var called atomic.Bool
	c := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		called.Store(true)
		writeJSON(w, createdDraftBody)
	}, nil)

	_, err := c.CreatePost(context.Background(), CreatePostRequest{Title: "t", Content: "c"}, "")
	assertWPError(t, err, codeWPInvalidParam, false, -1)
	if called.Load() {
		t.Fatal("缺少 Idempotency-Key 时不应发出请求")
	}
}

func TestCreatePostResponseValidation(t *testing.T) {
	tests := []struct {
		name     string
		body     string
		wantCode string
	}{
		{name: "missing id", body: `{"status":"draft"}`, wantCode: CodeSiteResponseInvalid},
		{name: "missing status", body: `{"id":321}`, wantCode: CodeSiteResponseInvalid},
	}
	for _, testCase := range tests {
		t.Run(testCase.name, func(t *testing.T) {
			c := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
				writeStatusJSON(w, http.StatusCreated, testCase.body)
			}, nil)
			_, err := c.CreatePost(context.Background(), CreatePostRequest{Title: "t", Content: "c"}, "key-1")
			assertWPError(t, err, testCase.wantCode, false, http.StatusCreated)
		})
	}
}

func TestCreatePostPluginErrorPassthrough(t *testing.T) {
	c := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		writeStatusJSON(w, http.StatusForbidden,
			`{"code":"WP_CAPABILITY_DENIED","message":"当前用户不能创建文章",`+
				`"request_id":"req_11111111111111111111111111111111","retryable":false,`+
				`"details":{"capability":"edit_posts"}}`)
	}, nil)
	_, err := c.CreatePost(context.Background(), CreatePostRequest{Title: "t", Content: "c"}, "key-1")
	assertWPError(t, err, "WP_CAPABILITY_DENIED", false, http.StatusForbidden)
}

func TestCreatePostIdempotentReplay(t *testing.T) {
	c := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Idempotent-Replayed", "true")
		writeStatusJSON(w, http.StatusOK, createdDraftBody)
	}, nil)
	post, err := c.CreatePost(context.Background(), CreatePostRequest{Title: "t", Content: "c"}, "key-1")
	if err != nil {
		t.Fatalf("CreatePost() error = %v", err)
	}
	if post.ID != 321 {
		t.Fatalf("post = %+v", post)
	}
}

func TestCreatePostEncodesOptionalFields(t *testing.T) {
	requests := make(chan capturedWrite, 1)
	c := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		requests <- captureWrite(r)
		writeStatusJSON(w, http.StatusCreated, createdDraftBody)
	}, nil)

	_, err := c.CreatePost(context.Background(), CreatePostRequest{
		Type:          "page",
		Title:         "关于我们",
		Content:       "<p>介绍</p>",
		Excerpt:       "简介",
		Slug:          "about",
		Status:        "pending",
		ContentFormat: "blocks",
		Tags:          []int64{9, 10},
	}, "key-2")
	if err != nil {
		t.Fatalf("CreatePost() error = %v", err)
	}
	body := decodeJSONObject(t, mustReceiveWrite(t, requests).body)
	if body["type"] != "page" || body["status"] != "pending" || body["content_format"] != "blocks" {
		t.Fatalf("body = %v", body)
	}
	tags, _ := json.Marshal(body["tags"])
	if string(tags) != "[9,10]" {
		t.Fatalf("tags = %s", tags)
	}
}
