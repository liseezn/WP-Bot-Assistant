package relay

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/liseezn/wp-bot-assistant/relay/internal/store"
	"github.com/liseezn/wp-bot-assistant/relay/internal/wpclient"
)

// handleAttachImage 处理「插图 <ID> <媒体ID|URL>」：把图片插入文章正文末尾。
func (p *Processor) handleAttachImage(ctx context.Context, cmd command, site store.Site, principal store.Principal, requestID string) Reply {
	if cmd.postID <= 0 || strings.TrimSpace(cmd.content) == "" {
		return p.fail(requestID, "INPUT_MISSING_FIELD", "用法：插图 <文章ID> <媒体ID 或 图片URL>")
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
	req := wpclient.AttachImageRequest{}
	target := strings.TrimSpace(cmd.content)
	if mediaID, convErr := strconv.ParseInt(strings.TrimPrefix(target, "#"), 10, 64); convErr == nil && mediaID > 0 {
		req.MediaID = mediaID
	} else {
		req.URL = target
	}
	writeCtx, cancel := context.WithTimeout(ctx, 3*time.Duration(p.rt().WPHTTPTimeoutMS)*time.Millisecond)
	defer cancel()
	post, err := client.AttachImage(writeCtx, cmd.postID, req, "attach-"+requestID)
	if err != nil {
		code := errorCodeOf(err, "SITE_UNREACHABLE")
		return p.fail(requestID, code, friendlyError(code))
	}
	p.auditSuccess(ctx, &principal.UserID, &site.ID, requestID, "post.image_attached",
		&[]string{targetTypePost}[0], nil, fmt.Sprintf(`{"post_id":%d}`, post.ID))
	return Reply{RequestID: requestID, Segments: splitSegments(fmt.Sprintf(
		"图片已插入（文章 #%d，状态 %s）。", post.ID, post.Status))}
}
