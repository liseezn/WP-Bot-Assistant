package relay

import (
	"context"
	"strconv"
	"strings"

	"github.com/liseezn/wp-bot-assistant/relay/internal/store"
)

// handleAttachImage 处理「插图 <ID> <媒体ID|URL>」：把图片插入文章正文末尾。
func (p *Processor) handleAttachImage(ctx context.Context, cmd command, site store.Site, principal store.Principal, requestID string) Reply {
	args := actionArgs{PostID: cmd.postID}
	target := strings.TrimSpace(cmd.content)
	if mediaID, convErr := strconv.ParseInt(strings.TrimPrefix(target, "#"), 10, 64); convErr == nil && mediaID > 0 {
		args.MediaID = mediaID
	} else {
		args.URL = target
	}
	return p.performWriteAction(ctx, actionPostAttachImage, args,
		actionCall{Action: actionPostAttachImage, Caller: "command"},
		"attach-"+requestID, site, principal, requestID)
}
