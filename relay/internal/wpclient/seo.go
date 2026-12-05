package wpclient

import (
	"context"
	"encoding/json"
	"strconv"
)

// SEORequest 是写入 Yoast SEO 字段的请求体。
type SEORequest struct {
	Title        string `json:"seo_title,omitempty"`
	Description  string `json:"seo_description,omitempty"`
	FocusKeyword string `json:"focus_keyword,omitempty"`
}

// SEO 是写入后的 SEO 字段。
type SEO struct {
	ID           int64  `json:"id"`
	Title        string `json:"seo_title"`
	Description  string `json:"seo_description"`
	FocusKeyword string `json:"focus_keyword"`
}

// SetSEO 调用 POST /posts/{id}/seo 写入 Yoast SEO 元数据。
func (c *Client) SetSEO(ctx context.Context, id int64, req SEORequest, idempotencyKey string) (SEO, error) {
	if id <= 0 {
		return SEO{}, invalidParamError("文章 ID 必须为正整数")
	}
	payload, err := json.Marshal(req)
	if err != nil {
		return SEO{}, &Error{
			Code:      CodeSiteResponseInvalid,
			Message:   "无法编码 SEO 请求体",
			Retryable: false,
			Cause:     err,
		}
	}
	u := c.endpoint("posts", strconv.FormatInt(id, 10), "seo")
	var out SEO
	if _, err := c.postJSON(ctx, u, payload, idempotencyKey, &out); err != nil {
		return SEO{}, err
	}
	return out, nil
}
