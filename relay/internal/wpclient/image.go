package wpclient

import (
	"context"
	"encoding/json"
	"strconv"
)

// AttachImageRequest 是插入图片的请求体（媒体 ID 或 URL 二选一）。
type AttachImageRequest struct {
	MediaID int64  `json:"media_id,omitempty"`
	URL     string `json:"url,omitempty"`
	Alt     string `json:"alt,omitempty"`
	Caption string `json:"caption,omitempty"`
}

// AttachImage 调用 POST /posts/{id}/image 把图片插入正文末尾。
func (c *Client) AttachImage(ctx context.Context, id int64, req AttachImageRequest, idempotencyKey string) (Post, error) {
	if id <= 0 {
		return Post{}, invalidParamError("文章 ID 必须为正整数")
	}
	if req.MediaID <= 0 && req.URL == "" {
		return Post{}, invalidParamError("需要 media_id 或 url")
	}
	payload, err := json.Marshal(req)
	if err != nil {
		return Post{}, &Error{
			Code:      CodeSiteResponseInvalid,
			Message:   "无法编码插图请求体",
			Retryable: false,
			Cause:     err,
		}
	}
	u := c.endpoint("posts", strconv.FormatInt(id, 10), "image")
	var out Post
	if _, err := c.postJSON(ctx, u, payload, idempotencyKey, &out); err != nil {
		return Post{}, err
	}
	return out, nil
}
