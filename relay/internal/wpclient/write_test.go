package wpclient

// 本文件覆盖写方法 PublishPost / TrashPost。测试复用 client_test.go 的
// newTestClient / newClientForURL / writeJSON 等 helper（同样是自签 TLS 站点 +
// RootCAs + AllowPrivateNetworks），不重复搭建站点。

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
)

// 发布成功响应（docs/api-reference.md 3.1、4.8）。
const publishedPostBody = `{
  "id": 123,
  "type": "post",
  "status": "publish",
  "title": "季度更新",
  "slug": "quarterly-update",
  "excerpt": "本季度站点更新说明。",
  "link": "https://example.com/?p=123",
  "edit_link": "https://example.com/wp-admin/post.php?post=123&action=edit",
  "author": {"id": 7, "display_name": "站点管理员"},
  "date_gmt": "2026-11-29T06:00:00Z",
  "modified_gmt": "2026-11-29T06:00:00Z",
  "site_timezone": "Asia/Shanghai",
  "content_format": "html",
  "content": "<p>……</p>",
  "content_truncated": false,
  "categories": [{"id": 3, "name": "公告"}],
  "tags": []
}`

// 定时发布成功响应（docs/api-reference.md 4.8）。
const scheduledPostBody = `{
  "id": 123,
  "type": "post",
  "status": "future",
  "link": "https://example.com/?p=123",
  "date_gmt": "2026-12-01T08:00:00Z",
  "modified_gmt": "2026-11-29T06:00:00Z",
  "site_timezone": "Asia/Shanghai"
}`

// capturedWrite 是一次写请求的快照。
//
// httptest 的 handler 在独立 goroutine 运行，不能在那里调用 t.Fatalf，
// 因此只捕获原始数据，断言统一放回测试 goroutine。
type capturedWrite struct {
	method    string
	path      string
	rawQuery  string
	header    http.Header
	body      []byte
	basicUser string
	basicPass string
	basicOK   bool
}

// captureWrite 读取并保存请求内容（含请求体，便于断言 JSON 字段）。
func captureWrite(r *http.Request) capturedWrite {
	body, _ := io.ReadAll(r.Body)
	user, password, ok := r.BasicAuth()
	return capturedWrite{
		method:    r.Method,
		path:      r.URL.Path,
		rawQuery:  r.URL.RawQuery,
		header:    r.Header.Clone(),
		body:      body,
		basicUser: user,
		basicPass: password,
		basicOK:   ok,
	}
}

// mustReceiveWrite 从通道取一次请求快照；没有收到请求时直接失败。
// 通道在 handler 中发送、在调用返回后读取，二者有 happens-before 关系。
func mustReceiveWrite(t *testing.T, ch chan capturedWrite) capturedWrite {
	t.Helper()
	select {
	case got := <-ch:
		return got
	default:
		t.Fatal("服务器未收到写请求")
		return capturedWrite{}
	}
}

// isJSONMediaType 判断请求头的 Content-Type 是否为 application/json
// （允许后续追加 charset 参数，docs/api-reference.md 1.3 写作 application/json; charset=utf-8）。
func isJSONMediaType(value string) bool {
	mediaType, _, err := mime.ParseMediaType(value)
	if err != nil {
		return false
	}
	return mediaType == "application/json"
}

// assertWriteRequest 校验写请求的方法、路径、标准请求头、Basic Auth 与幂等键。
func assertWriteRequest(t *testing.T, got capturedWrite, wantPath, wantIdempotencyKey string) {
	t.Helper()
	if got.method != http.MethodPost {
		t.Errorf("method = %q, want POST", got.method)
	}
	if got.path != wantPath {
		t.Errorf("path = %q, want %q", got.path, wantPath)
	}
	if got.rawQuery != "" {
		t.Errorf("写请求不应带查询串，实际 %q", got.rawQuery)
	}
	if !got.basicOK || got.basicUser != testUsername || got.basicPass != testAppPassword {
		t.Errorf("Basic Auth = %q:%q (ok=%v), want %q:%q", got.basicUser, got.basicPass, got.basicOK, testUsername, testAppPassword)
	}
	if value := got.header.Get("Accept"); value != "application/json" {
		t.Errorf("Accept = %q, want application/json", value)
	}
	if value := got.header.Get("User-Agent"); value != DefaultUserAgent {
		t.Errorf("User-Agent = %q, want %q", value, DefaultUserAgent)
	}
	if value := got.header.Get("Idempotency-Key"); value != wantIdempotencyKey {
		t.Errorf("Idempotency-Key = %q, want %q", value, wantIdempotencyKey)
	}
	if value := got.header.Get("Content-Type"); !isJSONMediaType(value) {
		t.Errorf("Content-Type = %q, want application/json", value)
	}
}

// decodeJSONObject 把请求体解码为 map，便于逐字段断言。
func decodeJSONObject(t *testing.T, body []byte) map[string]any {
	t.Helper()
	var out map[string]any
	if err := json.Unmarshal(body, &out); err != nil {
		t.Fatalf("请求体不是合法 JSON: %v（body=%q）", err, body)
	}
	return out
}

// writeStatusJSON 写出指定状态码与 JSON Content-Type 的响应。
func writeStatusJSON(w http.ResponseWriter, status int, body string) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_, _ = io.WriteString(w, body)
}

// assertWPError 断言 err 是 *Error 且错误码/可重试标记/状态码符合预期；
// wantStatus < 0 表示本地判定错误，要求 StatusCode 为 0。
func assertWPError(t *testing.T, err error, wantCode string, wantRetryable bool, wantStatus int) *Error {
	t.Helper()
	if err == nil {
		t.Fatalf("error = nil, want *Error{Code: %q}", wantCode)
	}
	var wpErr *Error
	if !errors.As(err, &wpErr) {
		t.Fatalf("errors.As(*Error) = false, err = %v", err)
	}
	if wpErr.Code != wantCode {
		t.Fatalf("Code = %q, want %q (err=%v)", wpErr.Code, wantCode, err)
	}
	if wpErr.Retryable != wantRetryable {
		t.Fatalf("Retryable = %v, want %v (err=%v)", wpErr.Retryable, wantRetryable, err)
	}
	if wantStatus < 0 {
		if wpErr.StatusCode != 0 {
			t.Fatalf("本地判定错误的 StatusCode = %d, want 0", wpErr.StatusCode)
		}
	} else if wpErr.StatusCode != wantStatus {
		t.Fatalf("StatusCode = %d, want %d", wpErr.StatusCode, wantStatus)
	}
	if !strings.Contains(wpErr.Error(), wantCode) {
		t.Fatalf("Error() = %q, 未包含错误码 %q", wpErr.Error(), wantCode)
	}
	return wpErr
}

// 1. 发布成功：方法、路径、幂等键、Content-Type、请求体，以及 Post 解析。
func TestPublishPostSuccess(t *testing.T) {
	requests := make(chan capturedWrite, 1)
	c := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		requests <- captureWrite(r)
		writeJSON(w, publishedPostBody)
	}, nil)

	post, err := c.PublishPost(context.Background(), 123, PublishRequest{Status: "publish"}, "publish-key-001")
	if err != nil {
		t.Fatalf("PublishPost() error = %v", err)
	}

	got := mustReceiveWrite(t, requests)
	assertWriteRequest(t, got, "/wp-json/wpbot/v1/posts/123/publish", "publish-key-001")

	wantBody := map[string]any{"status": "publish"}
	body := decodeJSONObject(t, got.body)
	if !reflect.DeepEqual(body, wantBody) {
		t.Fatalf("请求体 = %#v, want %#v", body, wantBody)
	}
	if _, ok := body["date_gmt"]; ok {
		t.Fatalf("date_gmt 为 nil 时不应出现（omitempty），实际请求体 = %#v", body)
	}

	if post.ID != 123 || post.Status != "publish" || post.Link != "https://example.com/?p=123" {
		t.Fatalf("Post = %#v, want id=123 status=publish link=https://example.com/?p=123", post.PostSummary)
	}
	if post.DateGMT != "2026-11-29T06:00:00Z" || post.ModifiedGMT != "2026-11-29T06:00:00Z" {
		t.Fatalf("时间字段 = %q / %q", post.DateGMT, post.ModifiedGMT)
	}
}

// 2. future + date_gmt 透传，响应按 Post 解析。
func TestPublishPostFuturePassesDateGMT(t *testing.T) {
	const dateGMT = "2026-12-01T08:00:00Z"
	requests := make(chan capturedWrite, 1)
	c := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		requests <- captureWrite(r)
		writeJSON(w, scheduledPostBody)
	}, nil)

	post, err := c.PublishPost(context.Background(), 123, PublishRequest{Status: "future", DateGMT: strPtr(dateGMT)}, "publish-key-002")
	if err != nil {
		t.Fatalf("PublishPost() error = %v", err)
	}

	got := mustReceiveWrite(t, requests)
	assertWriteRequest(t, got, "/wp-json/wpbot/v1/posts/123/publish", "publish-key-002")

	wantBody := map[string]any{"status": "future", "date_gmt": dateGMT}
	if body := decodeJSONObject(t, got.body); !reflect.DeepEqual(body, wantBody) {
		t.Fatalf("请求体 = %#v, want %#v", body, wantBody)
	}

	if post.ID != 123 || post.Status != "future" || post.DateGMT != dateGMT {
		t.Fatalf("Post = %#v, want id=123 status=future date_gmt=%s", post.PostSummary, dateGMT)
	}
}

// 3. 空幂等键：本地 WP_INVALID_PARAM，服务器收不到请求。
func TestPublishPostRejectsEmptyIdempotencyKey(t *testing.T) {
	var hits atomic.Int32
	c := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		writeJSON(w, publishedPostBody)
	}, nil)

	post, err := c.PublishPost(context.Background(), 123, PublishRequest{Status: "publish"}, "")
	assertWPError(t, err, "WP_INVALID_PARAM", false, -1)
	if post.ID != 0 {
		t.Fatalf("失败时 Post 应为零值，实际 %#v", post)
	}
	if got := hits.Load(); got != 0 {
		t.Fatalf("服务器收到 %d 次请求，want 0（空幂等键不应发请求）", got)
	}
}

// 4. 409 幂等冲突信封：原样返回插件码与状态码，不可重试。
func TestPublishPostIdempotencyConflictEnvelope(t *testing.T) {
	const body = `{"code":"WP_IDEMPOTENCY_CONFLICT","message":"同幂等键不同请求体","request_id":"req_0f3a9c1d2e4b678901234567890abcde","retryable":false,"details":{"post_id":"123"}}`
	c := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		writeStatusJSON(w, http.StatusConflict, body)
	}, nil)

	post, err := c.PublishPost(context.Background(), 123, PublishRequest{Status: "publish"}, "publish-key-003")
	wpErr := assertWPError(t, err, "WP_IDEMPOTENCY_CONFLICT", false, http.StatusConflict)
	if wpErr.RequestID != "req_0f3a9c1d2e4b678901234567890abcde" {
		t.Fatalf("RequestID = %q", wpErr.RequestID)
	}
	if wpErr.Message != "同幂等键不同请求体" {
		t.Fatalf("Message = %q", wpErr.Message)
	}
	if !reflect.DeepEqual(wpErr.Details, map[string]any{"post_id": "123"}) {
		t.Fatalf("Details = %#v, want post_id=123", wpErr.Details)
	}
	if post.ID != 0 {
		t.Fatalf("失败时 Post 应为零值，实际 %#v", post)
	}
}

// 5. 403 capability 信封：code/message/request_id 原样透传。
func TestPublishPostCapabilityDeniedEnvelope(t *testing.T) {
	const (
		requestID = "req_0123456789abcdef0123456789abcdef"
		body      = `{"code":"WP_CAPABILITY_DENIED","message":"当前 WordPress 用户缺少 publish_posts 能力","request_id":"` + requestID + `","retryable":false,"details":{"capability":"publish_posts"}}`
	)
	c := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		writeStatusJSON(w, http.StatusForbidden, body)
	}, nil)

	_, err := c.PublishPost(context.Background(), 123, PublishRequest{Status: "publish"}, "publish-key-004")
	wpErr := assertWPError(t, err, "WP_CAPABILITY_DENIED", false, http.StatusForbidden)
	if wpErr.RequestID != requestID {
		t.Fatalf("RequestID = %q, want %q", wpErr.RequestID, requestID)
	}
	if wpErr.Message != "当前 WordPress 用户缺少 publish_posts 能力" {
		t.Fatalf("Message = %q", wpErr.Message)
	}
	if wpErr.Details["capability"] != "publish_posts" {
		t.Fatalf("Details = %#v, want capability=publish_posts", wpErr.Details)
	}
}

// 6. 移入回收站成功：请求体固定 {"force_delete":false}，返回 changed=true。
func TestTrashPostSuccess(t *testing.T) {
	const body = `{"id":123,"status":"trash","changed":true,"modified_gmt":"2026-11-29T05:40:00Z"}`
	requests := make(chan capturedWrite, 1)
	c := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		requests <- captureWrite(r)
		writeJSON(w, body)
	}, nil)

	result, err := c.TrashPost(context.Background(), 123, false, "trash-key-001")
	if err != nil {
		t.Fatalf("TrashPost() error = %v", err)
	}

	got := mustReceiveWrite(t, requests)
	assertWriteRequest(t, got, "/wp-json/wpbot/v1/posts/123/trash", "trash-key-001")

	wantBody := map[string]any{"force_delete": false}
	if reqBody := decodeJSONObject(t, got.body); !reflect.DeepEqual(reqBody, wantBody) {
		t.Fatalf("请求体 = %#v, want %#v", reqBody, wantBody)
	}

	want := TrashResult{ID: 123, Status: "trash", Changed: true, ModifiedGMT: "2026-11-29T05:40:00Z"}
	if result != want {
		t.Fatalf("TrashResult = %#v, want %#v", result, want)
	}
}

// 7. 已是 trash（changed=false）按成功解析，不报错。
func TestTrashPostAlreadyTrashed(t *testing.T) {
	const body = `{"id":123,"status":"trash","changed":false,"modified_gmt":"2026-11-29T05:40:00Z"}`
	c := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, body)
	}, nil)

	result, err := c.TrashPost(context.Background(), 123, false, "trash-key-002")
	if err != nil {
		t.Fatalf("TrashPost() error = %v（changed=false 不是错误）", err)
	}
	if result.ID != 123 || result.Status != "trash" || result.Changed {
		t.Fatalf("TrashResult = %#v, want id=123 status=trash changed=false", result)
	}
	if result.ModifiedGMT != "2026-11-29T05:40:00Z" {
		t.Fatalf("ModifiedGMT = %q", result.ModifiedGMT)
	}
}

// 8. forceDelete=true：本地 WP_NOT_SUPPORTED，不发请求。
func TestTrashPostRejectsForceDelete(t *testing.T) {
	var hits atomic.Int32
	c := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		writeJSON(w, `{"id":123,"status":"trash","changed":true,"modified_gmt":"2026-11-29T05:40:00Z"}`)
	}, nil)

	result, err := c.TrashPost(context.Background(), 123, true, "trash-key-003")
	assertWPError(t, err, "WP_NOT_SUPPORTED", false, -1)
	if result.ID != 0 {
		t.Fatalf("失败时 TrashResult 应为零值，实际 %#v", result)
	}
	if got := hits.Load(); got != 0 {
		t.Fatalf("服务器收到 %d 次请求，want 0（force_delete=true 不应发请求）", got)
	}
}

// 9. 501 WP_NOT_SUPPORTED 信封：原样返回插件码与状态码。
func TestTrashPostNotSupportedEnvelope(t *testing.T) {
	const body = `{"code":"WP_NOT_SUPPORTED","message":"post type 未启用 REST","request_id":"req_501abcdef","retryable":false,"details":{}}`
	c := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		writeStatusJSON(w, http.StatusNotImplemented, body)
	}, nil)

	result, err := c.TrashPost(context.Background(), 123, false, "trash-key-004")
	wpErr := assertWPError(t, err, "WP_NOT_SUPPORTED", false, http.StatusNotImplemented)
	if wpErr.Message != "post type 未启用 REST" || wpErr.RequestID != "req_501abcdef" {
		t.Fatalf("Message/RequestID = %q / %q", wpErr.Message, wpErr.RequestID)
	}
	if result.ID != 0 {
		t.Fatalf("失败时 TrashResult 应为零值，实际 %#v", result)
	}
}

// 10. 2xx 但响应体非法：SITE_RESPONSE_INVALID（含非法 JSON、类型不符、空 body）。
func TestWriteResponseInvalidJSON(t *testing.T) {
	const trashCallKey = "trash-key-005"
	const publishCallKey = "publish-key-005"

	cases := []struct {
		name        string
		contentType string
		body        string
		call        func(*Client) error
	}{
		{
			name:        "publish 非法 JSON",
			contentType: "application/json",
			body:        `{"id": tru`,
			call: func(c *Client) error {
				_, err := c.PublishPost(context.Background(), 123, PublishRequest{Status: "publish"}, publishCallKey)
				return err
			},
		},
		{
			name:        "publish 字段类型不符",
			contentType: "application/json",
			body:        `{"id":"not-a-number","status":"publish","link":"https://example.com/?p=123"}`,
			call: func(c *Client) error {
				_, err := c.PublishPost(context.Background(), 123, PublishRequest{Status: "publish"}, publishCallKey)
				return err
			},
		},
		{
			name:        "publish 空响应体",
			contentType: "application/json",
			body:        "",
			call: func(c *Client) error {
				_, err := c.PublishPost(context.Background(), 123, PublishRequest{Status: "publish"}, publishCallKey)
				return err
			},
		},
		{
			name:        "trash 非法 JSON",
			contentType: "application/json",
			body:        `{"id": 123, "status": `,
			call: func(c *Client) error {
				_, err := c.TrashPost(context.Background(), 123, false, trashCallKey)
				return err
			},
		},
		{
			name:        "trash 字段类型不符",
			contentType: "application/json",
			body:        `{"id":123,"status":"trash","changed":"yes","modified_gmt":"2026-11-29T05:40:00Z"}`,
			call: func(c *Client) error {
				_, err := c.TrashPost(context.Background(), 123, false, trashCallKey)
				return err
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", tc.contentType)
				w.WriteHeader(http.StatusOK)
				_, _ = io.WriteString(w, tc.body)
			}, nil)

			assertWPError(t, tc.call(c), CodeSiteResponseInvalid, false, http.StatusOK)
		})
	}
}

// 额外：2xx 但缺必填字段或时间格式非法，同样判为 SITE_RESPONSE_INVALID。
func TestWriteMissingRequiredFields(t *testing.T) {
	cases := []struct {
		name string
		body string
		call func(*Client) error
	}{
		{
			name: "publish 缺少 id",
			body: `{"status":"publish","link":"https://example.com/?p=123"}`,
			call: func(c *Client) error {
				_, err := c.PublishPost(context.Background(), 123, PublishRequest{Status: "publish"}, "publish-key-006")
				return err
			},
		},
		{
			name: "publish 缺少 link",
			body: `{"id":123,"status":"publish"}`,
			call: func(c *Client) error {
				_, err := c.PublishPost(context.Background(), 123, PublishRequest{Status: "publish"}, "publish-key-006")
				return err
			},
		},
		{
			name: "publish date_gmt 非法",
			body: `{"id":123,"status":"future","link":"https://example.com/?p=123","date_gmt":"2026-12-01 08:00:00"}`,
			call: func(c *Client) error {
				_, err := c.PublishPost(context.Background(), 123, PublishRequest{Status: "future"}, "publish-key-006")
				return err
			},
		},
		{
			name: "trash 缺少 id",
			body: `{"status":"trash","changed":true,"modified_gmt":"2026-11-29T05:40:00Z"}`,
			call: func(c *Client) error {
				_, err := c.TrashPost(context.Background(), 123, false, "trash-key-006")
				return err
			},
		},
		{
			name: "trash 缺少 status",
			body: `{"id":123,"changed":true,"modified_gmt":"2026-11-29T05:40:00Z"}`,
			call: func(c *Client) error {
				_, err := c.TrashPost(context.Background(), 123, false, "trash-key-006")
				return err
			},
		},
		{
			name: "trash modified_gmt 非法",
			body: `{"id":123,"status":"trash","changed":true,"modified_gmt":"not-a-time"}`,
			call: func(c *Client) error {
				_, err := c.TrashPost(context.Background(), 123, false, "trash-key-006")
				return err
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
				writeJSON(w, tc.body)
			}, nil)

			assertWPError(t, tc.call(c), CodeSiteResponseInvalid, false, http.StatusOK)
		})
	}
}

// 额外：id <= 0 在本地拒绝，不发请求。
func TestWriteRejectsInvalidID(t *testing.T) {
	var hits atomic.Int32
	c := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		writeJSON(w, publishedPostBody)
	}, nil)

	cases := []struct {
		name string
		call func() error
	}{
		{name: "publish id=0", call: func() error {
			_, err := c.PublishPost(context.Background(), 0, PublishRequest{Status: "publish"}, "publish-key-007")
			return err
		}},
		{name: "publish id=-1", call: func() error {
			_, err := c.PublishPost(context.Background(), -1, PublishRequest{Status: "publish"}, "publish-key-007")
			return err
		}},
		{name: "trash id=0", call: func() error {
			_, err := c.TrashPost(context.Background(), 0, false, "trash-key-007")
			return err
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			assertWPError(t, tc.call(), "WP_INVALID_PARAM", false, -1)
		})
	}
	if got := hits.Load(); got != 0 {
		t.Fatalf("服务器收到 %d 次请求，want 0（非法 id 不应发请求）", got)
	}
}

// 额外：幂等重放响应头不影响 2xx body 解析。
func TestPublishPostIdempotentReplayedHeader(t *testing.T) {
	c := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Idempotent-Replayed", "true")
		w.Header().Set("X-Request-Id", "req_replay")
		writeJSON(w, publishedPostBody)
	}, nil)

	post, err := c.PublishPost(context.Background(), 123, PublishRequest{Status: "publish"}, "publish-key-008")
	if err != nil {
		t.Fatalf("PublishPost() error = %v（幂等重放不是错误）", err)
	}
	if post.ID != 123 || post.Status != "publish" || post.Link != "https://example.com/?p=123" {
		t.Fatalf("重放响应解析失败: %#v", post.PostSummary)
	}
}

// 额外：子目录站点基地址拼接正确。
func TestPublishPostSubdirectorySite(t *testing.T) {
	srv := newTestServer(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/blog/wp-json/wpbot/v1/posts/9/publish" {
			t.Errorf("path = %q, want /blog/wp-json/wpbot/v1/posts/9/publish", r.URL.Path)
		}
		if r.Method != http.MethodPost {
			t.Errorf("method = %q, want POST", r.Method)
		}
		writeJSON(w, publishedPostBody)
	})
	c := newClientForURL(t, srv.URL+"/blog/", srv, nil)

	if _, err := c.PublishPost(context.Background(), 9, PublishRequest{Status: "publish"}, "publish-key-009"); err != nil {
		t.Fatalf("PublishPost() error = %v", err)
	}
}

// 额外：写操作沿用 429 回落映射（SITE_RATE_LIMITED 可重试，保留 Retry-After）。
func TestWriteRateLimitedFallback(t *testing.T) {
	c := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/plain")
		w.Header().Set("Retry-After", "30")
		w.WriteHeader(http.StatusTooManyRequests)
		_, _ = io.WriteString(w, "Too Many Requests")
	}, nil)

	_, err := c.PublishPost(context.Background(), 123, PublishRequest{Status: "publish"}, "publish-key-010")
	wpErr := assertWPError(t, err, CodeSiteRateLimited, true, http.StatusTooManyRequests)
	if !reflect.DeepEqual(wpErr.Details, map[string]any{"retry_after": 30}) {
		t.Fatalf("Details = %#v, want retry_after=30", wpErr.Details)
	}
}

// 额外：写操作沿用非 JSON Content-Type 判定。
func TestWriteNonJSONContentType(t *testing.T) {
	c := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = io.WriteString(w, `<html><body>login required</body></html>`)
	}, nil)

	_, err := c.TrashPost(context.Background(), 123, false, "trash-key-008")
	assertWPError(t, err, CodeSiteResponseInvalid, false, http.StatusOK)
}

// strPtr 是 *string 的小工具。
func strPtr(value string) *string {
	return &value
}
