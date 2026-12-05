package relay

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/liseezn/wp-bot-assistant/relay/internal/store"
	"github.com/liseezn/wp-bot-assistant/relay/internal/wpclient"
)

// handleFriendPosts 处理「博友圈 [N]」：读取 See Friends 聚合的友链最新文章。
func (p *Processor) handleFriendPosts(ctx context.Context, limit int, site store.Site, requestID string) Reply {
	if limit <= 0 || limit > 20 {
		limit = 10
	}
	username, appPassword, err := p.credentials(site)
	if err != nil {
		return p.fail(requestID, "SITE_CREDENTIALS_INVALID", friendlyError("SITE_CREDENTIALS_INVALID"))
	}
	client, err := p.factory(site.URL, username, appPassword, site.RouteSecret)
	if err != nil {
		code := errorCodeOf(err, "SITE_SSRF_BLOCKED")
		return p.fail(requestID, code, friendlyError(code))
	}
	callCtx, cancel := context.WithTimeout(ctx, 2*time.Duration(p.rt().WPHTTPTimeoutMS)*time.Millisecond)
	defer cancel()
	posts, err := client.FriendPosts(callCtx, limit)
	if err != nil {
		code := errorCodeOf(err, "SITE_UNREACHABLE")
		return p.fail(requestID, code, friendlyError(code))
	}
	return Reply{RequestID: requestID, Segments: splitSegments(renderFriendPosts(site.Name, posts))}
}

// renderFriendPosts 渲染博友圈列表（每行：站点 · 标题 · 日期 · 链接）。
func renderFriendPosts(siteName string, posts []wpclient.FriendPost) string {
	if len(posts) == 0 {
		return fmt.Sprintf("%s博友圈还没有文章。请先在 See Friends 插件里为友链配置 RSS 地址。", siteLine(siteName))
	}
	lines := make([]string, 0, len(posts)+1)
	lines = append(lines, fmt.Sprintf("%s博友圈最新文章（%d 篇）：", siteLine(siteName), len(posts)))
	for _, post := range posts {
		date := ""
		if len(post.Date) >= 10 {
			date = post.Date[:10]
		}
		lines = append(lines, fmt.Sprintf("· %s《%s》%s\n  %s",
			post.SiteName, truncateRunes(post.Title, 60), date, post.Link))
	}
	return strings.Join(lines, "\n")
}
