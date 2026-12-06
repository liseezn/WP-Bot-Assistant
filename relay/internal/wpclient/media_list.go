package wpclient

import (
	"context"
	"net/url"
	"strconv"
)

// MediaItem 是媒体库的一条附件。
type MediaItem struct {
	ID    int64  `json:"id"`
	Title string `json:"title"`
	URL   string `json:"url"`
	Mime  string `json:"mime"`
	Date  string `json:"date"`
}

// MediaList 是 GET /media 的分页结果。
type MediaList struct {
	Items   []MediaItem `json:"items"`
	Page    int         `json:"page"`
	PerPage int         `json:"per_page"`
	Total   int         `json:"total"`
}

// ListMedia 调用 GET /media 列出附件（type: image/audio/video/file/all）。
func (c *Client) ListMedia(ctx context.Context, page, perPage int, mediaType string) (MediaList, error) {
	if page <= 0 {
		page = 1
	}
	if perPage <= 0 || perPage > 50 {
		perPage = 10
	}
	if mediaType == "" {
		mediaType = "all"
	}
	u := c.endpoint("media")
	query := url.Values{}
	query.Set("page", strconv.Itoa(page))
	query.Set("per_page", strconv.Itoa(perPage))
	query.Set("type", mediaType)
	u.RawQuery = query.Encode()
	var out MediaList
	if err := c.getJSON(ctx, u, &out); err != nil {
		return MediaList{}, err
	}
	return out, nil
}
