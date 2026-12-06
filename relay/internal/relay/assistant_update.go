package relay

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/liseezn/wp-bot-assistant/relay/internal/confirm"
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

	readCtx, cancel := context.WithTimeout(ctx, 2*time.Duration(p.rt().WPHTTPTimeoutMS)*time.Millisecond)
	defer cancel()
	post, err := client.GetPost(readCtx, postID)
	if err != nil {
		code := errorCodeOf(err, "SITE_UNREACHABLE")
		p.logger.Warn("update target read failed",
			"event", "wp.request_failed",
			"request_id", requestID,
			"site_id", site.ID,
			"tool_name", def.Name,
			"error_code", code,
			"error", err.Error(),
		)
		p.auditToolEvent(ctx, &principal.UserID, &site.ID, requestID, "tool.failed", store.AuditResultFailure,
			&code, nil, nil, fmt.Sprintf(`{"tool":%q,"stage":"read_target"}`, def.Name))
		if isSecurityDenial(code) {
			p.auditFailure(ctx, &principal.UserID, &site.ID, requestID, code, `{"stage":"update_read"}`)
		}
		return p.fail(requestID, code, friendlyError(code))
	}

	if post.Status == "trash" {
		return Reply{
			RequestID: requestID,
			Segments: splitSegments(assistantReplyText(intro,
				"文章在回收站中，不能直接更新；请先恢复文章。")),
		}
	}

	update := updateRequestFromArgs(args)
	expected := ""
	if _, ok := args.Lookup("expected_modified_gmt"); ok {
		expected = args.String("expected_modified_gmt")
	}
	fieldLabel := updateFieldLabel(update)

	if postNeedsConfirmation(post.Status) {
		return p.proposeUpdateAction(ctx, post, update, expected, fieldLabel, intro,
			site, principal, requestID)
	}

	callCtx, cancelCall := context.WithTimeout(ctx, 3*time.Duration(p.rt().WPHTTPTimeoutMS)*time.Millisecond)
	defer cancelCall()
	updated, err := client.UpdatePost(callCtx, postID, update, expected,
		toolIdempotencyKey(principal.ID, site.ID, def.Name, argsHash, in.ExternalMessageID))
	if err != nil {
		code := errorCodeOf(err, "SITE_UNREACHABLE")
		p.logger.Warn("update execution failed",
			"event", "wp.request_failed",
			"request_id", requestID,
			"site_id", site.ID,
			"tool_name", def.Name,
			"error_code", code,
			"error", err.Error(),
		)
		p.auditToolEvent(ctx, &principal.UserID, &site.ID, requestID, "tool.failed", store.AuditResultFailure,
			&code, nil, nil, fmt.Sprintf(`{"tool":%q,"args_sha256":%q,"post_id":%d}`,
				def.Name, argsHash, postID))
		if isSecurityDenial(code) {
			p.auditFailure(ctx, &principal.UserID, &site.ID, requestID, code, `{"stage":"update_write"}`)
		}
		return p.fail(requestID, code, friendlyError(code))
	}

	p.auditToolEvent(ctx, &principal.UserID, &site.ID, requestID, "tool.executed", store.AuditResultSuccess,
		nil, nil, nil, fmt.Sprintf(`{"tool":%q,"args_sha256":%q,"post_id":%d}`,
			def.Name, argsHash, postID))

	return Reply{
		RequestID: requestID,
		Segments:  splitSegments(assistantReplyText(intro, renderUpdatedPost(site.Name, updated, fieldLabel))),
	}
}

// proposeUpdateAction 为已发布文章的内容变更创建一次性确认。
func (p *Processor) proposeUpdateAction(
	ctx context.Context,
	post wpclient.Post,
	update wpclient.UpdatePostRequest,
	expected, fieldLabel, intro string,
	site store.Site,
	principal store.Principal,
	requestID string,
) Reply {
	payload := updateTaskPayload{
		PostID:              post.ID,
		Update:              update,
		ExpectedModifiedGMT: expected,
	}
	payloadJSON, err := json.Marshal(payload)
	if err != nil {
		return p.internalError(requestID, "encode update payload", err)
	}

	targetID := strconv.FormatInt(post.ID, 10)
	payloadHash, err := confirm.HashPayload(actionPostUpdate, targetTypePost, targetID, string(payloadJSON))
	if err != nil {
		return p.internalError(requestID, "hash payload", err)
	}
	idempotencyKey := confirm.TaskIdempotencyKey(principal.ID, site.ID, actionPostUpdate, payloadHash)
	summary := fmt.Sprintf(
		"将要更新已发布文章\n站点：%s\n文章：%s（ID %d，当前状态：%s）\n变更字段：%s",
		siteLine(site.Name), truncateRunes(post.Title, 80), post.ID,
		statusLabel(post.Status), fieldLabel)

	confirmation, err := p.confirmer.Propose(ctx, confirm.Proposal{
		PrincipalID:    principal.ID,
		RelayUserID:    principal.UserID,
		SiteID:         site.ID,
		ActionType:     actionPostUpdate,
		TargetType:     targetTypePost,
		TargetID:       targetID,
		PayloadJSON:    string(payloadJSON),
		Summary:        summary,
		IdempotencyKey: idempotencyKey,
	})
	if err != nil {
		return p.internalError(requestID, "propose confirmation", err)
	}
	if reply, ok := p.tryAutoConfirm(ctx, confirmation, site, principal, requestID); ok {
		return reply
	}

	targetType := targetTypePost
	p.auditSuccess(ctx, &principal.UserID, &site.ID, requestID, "confirmation.created",
		&targetType, &targetID,
		fmt.Sprintf(`{"action":%q,"confirmation_id":%d}`, actionPostUpdate, confirmation.ID))

	ttl := int(p.confirmer.TTLValue() / time.Second)
	if ttl <= 0 {
		ttl = int(confirm.DefaultTTL / time.Second)
	}
	return Reply{
		RequestID: requestID,
		Segments: splitSegments(assistantReplyText(
			intro, confirmationProposalText(summary, confirmation.ConfirmationCode, ttl))),
	}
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

// postNeedsConfirmation 判断该状态的内容修改是否对外可见（需要确认）。
func postNeedsConfirmation(status string) bool {
	switch status {
	case "publish", "future", "private":
		return true
	default:
		return false
	}
}
