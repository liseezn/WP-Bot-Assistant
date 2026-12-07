package relay

import (
	"context"
	"strings"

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
	update := wpclient.UpdatePostRequest{Content: &content}
	return p.performWriteAction(ctx, actionPostUpdate,
		actionArgs{PostID: cmd.postID, Update: &update, FieldLabel: "正文"},
		actionCall{Action: actionPostUpdate, Caller: "command"},
		"update-"+requestID, site, principal, requestID)
}
