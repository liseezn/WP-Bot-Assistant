package wpclient

import (
	"context"
	"net/url"
	"strconv"
)

// FriendPost 是博友圈（See Friends 聚合）的一篇文章。
type FriendPost struct {
	Title       string `json:"title"`
	Link        string `json:"link"`
	Date        string `json:"date"`
	SiteName    string `json:"site_name"`
	SiteURL     string `json:"site_url"`
	Description string `json:"description"`
}

// FriendPosts 调用 GET /friend-posts 读取友链最新文章。
func (c *Client) FriendPosts(ctx context.Context, limit int) ([]FriendPost, error) {
	if limit <= 0 || limit > 20 {
		limit = 10
	}
	u := c.endpoint("friend-posts")
	query := url.Values{}
	query.Set("limit", strconv.Itoa(limit))
	u.RawQuery = query.Encode()
	var out struct {
		Items []FriendPost `json:"items"`
	}
	if err := c.getJSON(ctx, u, &out); err != nil {
		return nil, err
	}
	return out.Items, nil
}
