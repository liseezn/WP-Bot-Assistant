package relay

import (
	"context"
	"strings"

	"github.com/liseezn/wp-bot-assistant/relay/internal/store"
	"github.com/liseezn/wp-bot-assistant/relay/internal/tool"
	"github.com/liseezn/wp-bot-assistant/relay/internal/wpclient"
)

// handleUpdateTool 处理 wp_update_post：先读真实状态，再决定就地更新还是转确认。
//
// 草稿/待审文章的内容修改影响范围小，就地执行（R1，不需要确认）；
// 已发布/定时/私密文章的正文或标题变更对外可见，按 docs/ai-tools.md 4.6
// 生成一次性确认，由用户回复确认码后经任务队列执行。
func (p *Processor) handleUpdateTool(
	ctx context.Context,
	in Inbound,
	def tool.Definition,
	args tool.Args,
	argsHash, intro string,
	client WPClient,
	site store.Site,
	principal store.Principal,
	requestID string,
) Reply {
	postID := args.Int("post_id")
	update := updateRequestFromArgs(args)
	expected := ""
	if _, ok := args.Lookup("expected_modified_gmt"); ok {
		expected = args.String("expected_modified_gmt")
	}
	// 统一动作层：草稿直执行、已发布走确认，与命令「更新」完全一致。
	return p.performWriteAction(ctx, actionPostUpdate,
		actionArgs{
			PostID:              postID,
			Update:              &update,
			ExpectedModifiedGMT: expected,
			FieldLabel:          updateFieldLabel(update),
			ReplyPrefix:         intro,
		},
		actionCall{Action: actionPostUpdate, Tool: def.Name, Caller: "ai"},
		toolIdempotencyKey(principal.ID, site.ID, def.Name, argsHash, in.ExternalMessageID),
		site, principal, requestID)
}

// updateRequestFromArgs 把工具参数转换为 PATCH 请求体，只携带模型实际提供的字段。
func updateRequestFromArgs(args tool.Args) wpclient.UpdatePostRequest {
	var req wpclient.UpdatePostRequest

	if _, ok := args.Lookup("title"); ok {
		value := args.String("title")
		req.Title = &value
	}
	if _, ok := args.Lookup("content"); ok {
		value := args.String("content")
		req.Content = &value
	}
	if _, ok := args.Lookup("excerpt"); ok {
		value := args.String("excerpt")
		req.Excerpt = &value
	}
	if _, ok := args.Lookup("slug"); ok {
		value := args.String("slug")
		req.Slug = &value
	}
	if _, ok := args.Lookup("content_format"); ok {
		value := args.String("content_format")
		req.ContentFormat = &value
	}
	if _, ok := args.Lookup("categories"); ok {
		ids := args.Ints("categories")
		req.Categories = &ids
	}
	if _, ok := args.Lookup("tags"); ok {
		ids := args.Ints("tags")
		req.Tags = &ids
	}
	return req
}

// updateFieldLabel 生成确认与回复里展示的变更字段摘要。
func updateFieldLabel(req wpclient.UpdatePostRequest) string {
	fields := make([]string, 0, 7)
	if req.Title != nil {
		fields = append(fields, "标题")
	}
	if req.Content != nil {
		fields = append(fields, "正文")
	}
	if req.Excerpt != nil {
		fields = append(fields, "摘要")
	}
	if req.Slug != nil {
		fields = append(fields, "别名")
	}
	if req.Categories != nil {
		fields = append(fields, "分类")
	}
	if req.Tags != nil {
		fields = append(fields, "标签")
	}
	if req.ContentFormat != nil {
		fields = append(fields, "内容格式")
	}
	if len(fields) == 0 {
		return "无"
	}
	return strings.Join(fields, "、")
}
