package relay

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/liseezn/wp-bot-assistant/relay/internal/store"
	"github.com/liseezn/wp-bot-assistant/relay/internal/wpclient"
)

// handleUpdatePost 处理「更新 <ID>|<正文>」：改草稿/待审文章正文；已发布文章转确认。
func (p *Processor) handleUpdatePost(
	ctx context.Context,
	cmd command,
	site store.Site,
	principal store.Principal,
	requestID string,
) Reply {
	if code := p.guardAction(ctx, actionCall{Action: actionPostUpdate, Caller: "command"}, principal, site, requestID); code != "" {
		return p.fail(requestID, code, friendlyError(code))
	}

	if cmd.postID <= 0 {
		return p.fail(requestID, "INPUT_MISSING_FIELD", "用法：更新 66|<新正文>")
	}
	content := strings.TrimSpace(cmd.content)
	if content == "" {
		return p.fail(requestID, "INPUT_MISSING_FIELD", "用法：更新 66|<新正文>")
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

	readCtx, cancel := context.WithTimeout(ctx, 2*time.Duration(p.rt().WPHTTPTimeoutMS)*time.Millisecond)
	defer cancel()
	post, err := client.GetPost(readCtx, cmd.postID)
	if err != nil {
		code := errorCodeOf(err, "SITE_UNREACHABLE")
		return p.fail(requestID, code, friendlyError(code))
	}
	if post.Status == "trash" {
		return Reply{RequestID: requestID, Segments: splitSegments("文章在回收站中，不能直接更新；请先恢复。")}
	}

	update := wpclient.UpdatePostRequest{Content: &content}
	if postNeedsConfirmation(post.Status) {
		return p.proposeUpdateAction(ctx, post, update, "", "正文", "",
			site, principal, requestID)
	}

	writeCtx, cancelWrite := context.WithTimeout(ctx, 3*time.Duration(p.rt().WPHTTPTimeoutMS)*time.Millisecond)
	defer cancelWrite()
	updated, err := client.UpdatePost(writeCtx, cmd.postID, update, "", "update-"+requestID)
	if err != nil {
		code := errorCodeOf(err, "SITE_UNREACHABLE")
		p.logger.Warn("update post failed", "event", "wp.request_failed",
			"request_id", requestID, "site_id", site.ID, "error_code", code, "error", err.Error())
		if isSecurityDenial(code) {
			p.auditFailure(ctx, &principal.UserID, &site.ID, requestID, code, `{"stage":"update_post"}`)
		}
		return p.fail(requestID, code, friendlyError(code))
	}
	p.auditSuccess(ctx, &principal.UserID, &site.ID, requestID, "post.updated", &[]string{targetTypePost}[0], nil,
		fmt.Sprintf(`{"post_id":%d}`, updated.ID))
	p.contexts.SetCurrentPost(ctx, principal.ID, site.ID, updated.ID, updated.Type)
	return Reply{RequestID: requestID, Segments: splitSegments(renderUpdatedPost(site.Name, updated, "正文"))}
}
