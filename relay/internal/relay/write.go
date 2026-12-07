package relay

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/liseezn/wp-bot-assistant/relay/internal/confirm"
	"github.com/liseezn/wp-bot-assistant/relay/internal/store"
	"github.com/liseezn/wp-bot-assistant/relay/internal/wpclient"
)

// 写路径的动作名与目标类型（与 docs/ai-tools.md、tasks.action 同一词表）。
const (
	actionPostPublish     = "post.publish"
	actionPostTrash       = "post.trash"
	actionPostUpdate      = "post.update"
	actionCommentApprove  = "comment.approve"
	actionCommentSpam     = "comment.spam"
	actionCommentTrash    = "comment.trash"
	actionMediaUpload     = "media.upload"
	actionPostCreate      = "post.create"
	actionPostAttachImage = "post.attach_image"
	actionPostSetSEO      = "post.set_seo"

	targetTypePost    = "post"
	targetTypeComment = "comment"
	targetTypeMedia   = "media"
)

// handlePropose 处理「发布 <ID>」「删除 <ID>」：先读取真实状态生成摘要，再创建待确认记录。
// 不在这一步执行任何写操作；真正执行发生在用户确认后由 Worker 完成。
func (p *Processor) handlePropose(
	ctx context.Context,
	cmd command,
	site store.Site,
	principal store.Principal,
	requestID string,
) Reply {
	if code := p.guardAction(ctx, actionCall{Action: actionNameForCmd(cmd), Caller: "command"}, principal, site, requestID); code != "" {
		return p.fail(requestID, code, friendlyError(code))
	}

	username, appPassword, err := p.credentials(site)
	if err != nil {
		p.logger.Error("site credential unavailable",
			"event", "site.credential_unavailable", "request_id", requestID, "site_id", site.ID, "error", err.Error())
		return p.fail(requestID, "SITE_CREDENTIALS_INVALID", friendlyError("SITE_CREDENTIALS_INVALID"))
	}
	client, err := p.factory(site.URL, username, appPassword, site.RouteSecret)
	if err != nil {
		code := errorCodeOf(err, "SITE_SSRF_BLOCKED")
		p.logger.Warn("site client rejected", "event", "site.client_rejected",
			"request_id", requestID, "site_id", site.ID, "error_code", code, "error", err.Error())
		return p.fail(requestID, code, friendlyError(code))
	}

	readCtx, cancel := context.WithTimeout(ctx, 2*time.Duration(p.rt().WPHTTPTimeoutMS)*time.Millisecond)
	defer cancel()
	post, err := client.GetPost(readCtx, cmd.postID)
	if err != nil {
		code := errorCodeOf(err, "SITE_UNREACHABLE")
		p.logger.Warn("read target post failed", "event", "wp.request_failed",
			"request_id", requestID, "site_id", site.ID, "error_code", code, "error", err.Error())
		if isSecurityDenial(code) {
			p.auditFailure(ctx, &principal.UserID, &site.ID, requestID, code, `{"stage":"propose_read"}`)
		}
		return p.fail(requestID, code, friendlyError(code))
	}

	action, targetAction, payloadJSON, precheck := publishIntent(cmd, post, site.Timezone, p.now())
	if precheck != "" {
		return Reply{RequestID: requestID, Segments: splitSegments(precheck)}
	}

	payloadHash, err := confirm.HashPayload(action, targetTypePost, strconv.FormatInt(post.ID, 10), payloadJSON)
	if err != nil {
		return p.internalError(requestID, "hash payload", err)
	}
	idempotencyKey := confirm.TaskIdempotencyKey(principal.ID, site.ID, action, payloadHash)
	summary := fmt.Sprintf(
		"将要%s\n站点：%s\n文章：%s（ID %d，当前状态：%s）",
		targetAction, siteLine(site.Name), truncateRunes(post.Title, 80), post.ID, statusLabel(post.Status))

	confirmation, err := p.confirmer.Propose(ctx, confirm.Proposal{
		PrincipalID:    principal.ID,
		RelayUserID:    principal.UserID,
		SiteID:         site.ID,
		ActionType:     action,
		TargetType:     targetTypePost,
		TargetID:       strconv.FormatInt(post.ID, 10),
		PayloadJSON:    payloadJSON,
		Summary:        summary,
		IdempotencyKey: idempotencyKey,
	})
	if err != nil {
		return p.internalError(requestID, "propose confirmation", err)
	}
	if reply, ok := p.tryAutoConfirm(ctx, confirmation, site, principal, requestID); ok {
		return reply
	}

	targetType, targetID := targetTypePost, strconv.FormatInt(post.ID, 10)
	p.auditSuccess(ctx, &principal.UserID, &site.ID, requestID, "confirmation.created", &targetType, &targetID,
		fmt.Sprintf(`{"action":%q,"confirmation_id":%d}`, action, confirmation.ID))

	ttl := int(p.confirmer.TTLValue() / time.Second)
	if ttl <= 0 {
		ttl = int(confirm.DefaultTTL / time.Second)
	}
	return Reply{
		RequestID: requestID,
		Segments:  splitSegments(confirmationProposalText(summary, confirmation.ConfirmationCode, ttl)),
	}
}

// publishIntent 生成动作、参数体与前置检查提示；前置检查非空表示无需创建确认。
func publishIntent(cmd command, post wpclient.Post, timezone string, now time.Time) (action, targetAction, payloadJSON, precheck string) {
	switch cmd.kind {
	case cmdPublish:
		action = actionPostPublish
		targetAction = "发布"
		payloadJSON = fmt.Sprintf(`{"post_id":%d,"status":"publish"}`, post.ID)
		switch post.Status {
		case "publish":
			precheck = "该文章已经是发布状态，无需再次发布。"
		case "future":
			precheck = "该文章已设置定时发布，如需改期请先取消定时。"
		case "trash":
			precheck = "文章在回收站中，不能直接发布；请先恢复文章。"
		}
	case cmdSchedulePublish:
		action = actionPostPublish
		localDisplay, gmt, err := scheduleToGMT(cmd.scheduleRaw, timezone, now)
		if err != nil {
			precheck = "定时发布时间无法识别，请用「定时发布 <ID> YYYY-MM-DD HH:MM」格式（站点时区 " + timezoneName(timezone) + "）。"
			return action, targetAction, payloadJSON, precheck
		}
		payloadJSON = fmt.Sprintf(`{"post_id":%d,"status":"future","date_gmt":%q}`, post.ID, gmt)
		targetAction = "定时发布（站点时间 " + localDisplay + "）"
		switch post.Status {
		case "future":
			precheck = "该文章已设置定时发布，如需改期请先取消定时。"
		case "trash":
			precheck = "文章在回收站中，不能定时发布；请先恢复文章。"
		}
	case cmdTrash:
		action = actionPostTrash
		targetAction = "移入回收站（可恢复）"
		payloadJSON = fmt.Sprintf(`{"post_id":%d}`, post.ID)
		if post.Status == "trash" {
			precheck = "该文章已在回收站，无需再次删除。"
		}
	}
	return action, targetAction, payloadJSON, precheck
}

// scheduleToGMT 把站点本地时间解析为 UTC date_gmt（RFC3339 秒级 Z 后缀）。
//
// 支持：YYYY-MM-DD HH:MM[:SS]、YYYY-MM-DDTHH:MM[:SS]、HH:MM（当日）。
// 时区取站点 IANA 时区名，解析失败回落到 UTC；结果必须至少 60 秒后。
func scheduleToGMT(raw, timezone string, now time.Time) (localDisplay, gmt string, err error) {
	location, loadErr := time.LoadLocation(strings.TrimSpace(timezone))
	if loadErr != nil || location == nil {
		location = time.UTC
	}
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", "", errors.New("empty schedule")
	}
	layouts := []string{
		"2006-01-02 15:04",
		"2006-01-02 15:04:05",
		"2006-01-02T15:04",
		"2006-01-02T15:04:05",
	}
	var parsed time.Time
	parsedOK := false
	for _, layout := range layouts {
		if t, parseErr := time.ParseInLocation(layout, raw, location); parseErr == nil {
			parsed = t
			parsedOK = true
			break
		}
	}
	if !parsedOK {
		if t, parseErr := time.ParseInLocation("15:04", raw, location); parseErr == nil {
			year, month, day := now.In(location).Date()
			parsed = time.Date(year, month, day, t.Hour(), t.Minute(), 0, 0, location)
			parsedOK = true
		}
	}
	if !parsedOK {
		return "", "", errors.New("unrecognized schedule")
	}
	if !parsed.After(now.Add(60 * time.Second)) {
		return "", "", errors.New("schedule too soon")
	}
	return parsed.Format("2006-01-02 15:04"), parsed.UTC().Format("2006-01-02T15:04:05Z"), nil
}

// timezoneName 返回可展示的时区名；空或非法时显示 UTC。
func timezoneName(tz string) string {
	location, err := time.LoadLocation(strings.TrimSpace(tz))
	if err != nil || location == nil {
		return "UTC"
	}
	return location.String()
}

// handleCommentPropose 处理「批准/垃圾/删除评论 <ID>」：先读评论生成摘要，再创建待确认记录。
func (p *Processor) handleCommentPropose(
	ctx context.Context,
	cmd command,
	site store.Site,
	principal store.Principal,
	requestID string,
) Reply {
	if code := p.guardAction(ctx, actionCall{Action: actionNameForCmd(cmd), Caller: "command"}, principal, site, requestID); code != "" {
		return p.fail(requestID, code, friendlyError(code))
	}

	username, appPassword, err := p.credentials(site)
	if err != nil {
		p.logger.Error("site credential unavailable",
			"event", "site.credential_unavailable", "request_id", requestID, "site_id", site.ID, "error", err.Error())
		return p.fail(requestID, "SITE_CREDENTIALS_INVALID", friendlyError("SITE_CREDENTIALS_INVALID"))
	}
	client, err := p.factory(site.URL, username, appPassword, site.RouteSecret)
	if err != nil {
		code := errorCodeOf(err, "SITE_SSRF_BLOCKED")
		p.logger.Warn("site client rejected", "event", "site.client_rejected",
			"request_id", requestID, "site_id", site.ID, "error_code", code, "error", err.Error())
		return p.fail(requestID, code, friendlyError(code))
	}

	readCtx, cancel := context.WithTimeout(ctx, 2*time.Duration(p.rt().WPHTTPTimeoutMS)*time.Millisecond)
	defer cancel()
	comment, err := client.GetComment(readCtx, cmd.commentID)
	if err != nil {
		code := errorCodeOf(err, "SITE_UNREACHABLE")
		p.logger.Warn("read target comment failed", "event", "wp.request_failed",
			"request_id", requestID, "site_id", site.ID, "error_code", code, "error", err.Error())
		if isSecurityDenial(code) {
			p.auditFailure(ctx, &principal.UserID, &site.ID, requestID, code, `{"stage":"propose_comment_read"}`)
		}
		return p.fail(requestID, code, friendlyError(code))
	}

	action, targetAction, payloadJSON, precheck := commentIntent(cmd.kind, comment)
	if precheck != "" {
		return Reply{RequestID: requestID, Segments: splitSegments(precheck)}
	}

	payloadHash, err := confirm.HashPayload(action, targetTypeComment, strconv.FormatInt(comment.ID, 10), payloadJSON)
	if err != nil {
		return p.internalError(requestID, "hash payload", err)
	}
	idempotencyKey := confirm.TaskIdempotencyKey(principal.ID, site.ID, action, payloadHash)
	summary := fmt.Sprintf(
		"将要%s\n站点：%s\n评论：#%d（《%s》，作者：%s，当前状态：%s）\n内容摘要：%s",
		targetAction, siteLine(site.Name), comment.ID,
		truncateRunes(comment.PostTitle, 40), truncateRunes(comment.AuthorName, 20),
		commentStatusLabel(comment.Status), truncateRunes(comment.Content, 60))

	confirmation, err := p.confirmer.Propose(ctx, confirm.Proposal{
		PrincipalID:    principal.ID,
		RelayUserID:    principal.UserID,
		SiteID:         site.ID,
		ActionType:     action,
		TargetType:     targetTypeComment,
		TargetID:       strconv.FormatInt(comment.ID, 10),
		PayloadJSON:    payloadJSON,
		Summary:        summary,
		IdempotencyKey: idempotencyKey,
	})
	if err != nil {
		return p.internalError(requestID, "propose confirmation", err)
	}
	if reply, ok := p.tryAutoConfirm(ctx, confirmation, site, principal, requestID); ok {
		return reply
	}

	targetType, targetID := targetTypeComment, strconv.FormatInt(comment.ID, 10)
	p.auditSuccess(ctx, &principal.UserID, &site.ID, requestID, "confirmation.created", &targetType, &targetID,
		fmt.Sprintf(`{"action":%q,"confirmation_id":%d}`, action, confirmation.ID))

	ttl := int(p.confirmer.TTLValue() / time.Second)
	if ttl <= 0 {
		ttl = int(confirm.DefaultTTL / time.Second)
	}
	return Reply{
		RequestID: requestID,
		Segments:  splitSegments(confirmationProposalText(summary, confirmation.ConfirmationCode, ttl)),
	}
}

// handleMediaPropose 上传图片：先下载一次用于预览，再创建确认（执行时重新下载）。
func (p *Processor) handleMediaPropose(
	ctx context.Context,
	cmd command,
	site store.Site,
	principal store.Principal,
	requestID string,
) Reply {
	if code := p.guardAction(ctx, actionCall{Action: actionMediaUpload, Caller: "command"}, principal, site, requestID); code != "" {
		return p.fail(requestID, code, friendlyError(code))
	}

	if strings.TrimSpace(cmd.mediaURL) == "" {
		return p.fail(requestID, "INPUT_MISSING_FIELD", "请提供图片地址：上传媒体 <URL>")
	}
	data, filename, mime, err := p.fetchMedia(ctx, cmd.mediaURL)
	if err != nil {
		p.logger.Warn("media fetch failed", "event", "media.fetch_failed",
			"request_id", requestID, "error", err.Error())
		return p.fail(requestID, "SITE_UNREACHABLE", "下载图片失败："+err.Error())
	}

	action := actionMediaUpload
	payloadJSON := fmt.Sprintf(`{"url":%q}`, cmd.mediaURL)
	payloadHash, err := confirm.HashPayload(action, targetTypeMedia, cmd.mediaURL, payloadJSON)
	if err != nil {
		return p.internalError(requestID, "hash payload", err)
	}
	idempotencyKey := confirm.TaskIdempotencyKey(principal.ID, site.ID, action, payloadHash)
	summary := fmt.Sprintf(
		"将上传图片到媒体库\n站点：%s\n文件名：%s\n类型：%s\n大小：%d 字节",
		siteLine(site.Name), filename, mime, len(data))

	confirmation, err := p.confirmer.Propose(ctx, confirm.Proposal{
		PrincipalID:    principal.ID,
		RelayUserID:    principal.UserID,
		SiteID:         site.ID,
		ActionType:     action,
		TargetType:     targetTypeMedia,
		TargetID:       cmd.mediaURL,
		PayloadJSON:    payloadJSON,
		Summary:        summary,
		IdempotencyKey: idempotencyKey,
	})
	if err != nil {
		return p.internalError(requestID, "propose confirmation", err)
	}
	if reply, ok := p.tryAutoConfirm(ctx, confirmation, site, principal, requestID); ok {
		return reply
	}

	p.auditSuccess(ctx, &principal.UserID, &site.ID, requestID, "confirmation.created", &[]string{targetTypeMedia}[0], &cmd.mediaURL,
		fmt.Sprintf(`{"action":%q,"confirmation_id":%d}`, action, confirmation.ID))

	ttl := int(p.confirmer.TTLValue() / time.Second)
	if ttl <= 0 {
		ttl = int(confirm.DefaultTTL / time.Second)
	}
	return Reply{
		RequestID: requestID,
		Segments:  splitSegments(confirmationProposalText(summary, confirmation.ConfirmationCode, ttl)),
	}
}

// commentIntent 生成评论动作、参数体与前置检查提示。
func commentIntent(kind commandKind, comment wpclient.Comment) (action, targetAction, payloadJSON, precheck string) {
	switch kind {
	case cmdApprove:
		action, targetAction = actionCommentApprove, "批准"
		payloadJSON = fmt.Sprintf(`{"comment_id":%d,"action":"approve"}`, comment.ID)
		if comment.Status == "approve" {
			precheck = "该评论已经处于批准状态，无需重复操作。"
		}
	case cmdSpam:
		action, targetAction = actionCommentSpam, "标记为垃圾评论"
		payloadJSON = fmt.Sprintf(`{"comment_id":%d,"action":"spam"}`, comment.ID)
		if comment.Status == "spam" {
			precheck = "该评论已经标记为垃圾评论，无需重复操作。"
		}
	case cmdCommentTrash:
		action, targetAction = actionCommentTrash, "删除（移入回收站）"
		payloadJSON = fmt.Sprintf(`{"comment_id":%d,"action":"trash"}`, comment.ID)
		if comment.Status == "trash" {
			precheck = "该评论已在回收站，无需再次删除。"
		}
	}
	return action, targetAction, payloadJSON, precheck
}

// handleConfirm 消费确认并创建任务。
func (p *Processor) handleConfirm(
	ctx context.Context,
	cmd command,
	site store.Site,
	principal store.Principal,
	requestID string,
) Reply {
	pending, err := p.confirmer.ListPending(ctx, principal.ID, site.ID)
	if err != nil {
		return p.internalError(requestID, "list pending confirmations", err)
	}
	if len(pending) == 0 {
		return p.fail(requestID, "CONFIRM_NOT_FOUND", noPendingConfirmationText())
	}

	var confirmation store.Confirmation
	if cmd.hasCode {
		found, ok, err := p.confirmer.FindPendingByCode(ctx, principal.ID, site.ID, cmd.code)
		if err != nil {
			return p.internalError(requestID, "find confirmation", err)
		}
		if !ok {
			return p.fail(requestID, "CONFIRM_CODE_INVALID", friendlyError("CONFIRM_CODE_INVALID"))
		}
		confirmation = found
	} else {
		if len(pending) > 1 {
			p.auditDenied(ctx, &principal.UserID, &site.ID, requestID, "CONFIRM_AMBIGUOUS_REPLY",
				`{"reason":"ambiguous_confirmation"}`)
			return Reply{RequestID: requestID, Segments: splitSegments(ambiguousConfirmationText(len(pending)))}
		}
		confirmation = pending[0]
	}

	// 参数完整性校验：从持久化的参数体重算摘要，与提案时保存的摘要比对。
	recomputed, err := confirm.HashPayload(
		confirmation.ActionType, confirmation.TargetType, confirmation.TargetID, confirmation.PayloadJSON)
	if err != nil {
		return p.internalError(requestID, "recompute payload hash", err)
	}

	maxAttempts := p.cfg.TaskMaxAttempts
	if maxAttempts <= 0 {
		maxAttempts = 5
	}
	confirmationID := confirmation.ID
	task, err := p.confirmer.Consume(ctx, confirm.ConsumeInput{
		ConfirmationID: confirmation.ID,
		PrincipalID:    principal.ID,
		SiteID:         site.ID,
		PayloadHash:    recomputed,
		Task: store.CreateTaskInput{
			SiteID:         site.ID,
			UserID:         principal.UserID,
			Action:         confirmation.ActionType,
			PayloadJSON:    confirmation.PayloadJSON,
			PayloadHash:    confirmation.CanonicalPayloadHash,
			IdempotencyKey: confirmation.IdempotencyKey,
			MaxAttempts:    maxAttempts,
			ConfirmationID: &confirmationID,
		},
	})
	if err != nil {
		code := confirmErrorCode(err)
		p.logger.Warn("consume confirmation failed",
			"event", "confirmation.consume_failed",
			"request_id", requestID, "confirmation_id", confirmation.ID, "error_code", code, "error", err.Error())
		p.auditFailure(ctx, &principal.UserID, &site.ID, requestID, code, `{"stage":"consume"}`)
		return p.fail(requestID, code, friendlyError(code))
	}

	p.auditSuccess(ctx, &principal.UserID, &site.ID, requestID, "confirmation.consumed",
		&confirmation.TargetType, &confirmation.TargetID,
		fmt.Sprintf(`{"action":%q,"confirmation_id":%d,"task_id":%d}`,
			confirmation.ActionType, confirmation.ID, task.ID))

	return Reply{
		RequestID: requestID,
		Segments:  splitSegments(confirmationAcceptedText(task.ID, confirmation.ActionType)),
	}
}

// handleCancel 取消一个待确认操作。
func (p *Processor) handleCancel(
	ctx context.Context,
	cmd command,
	site store.Site,
	principal store.Principal,
	requestID string,
) Reply {
	pending, err := p.confirmer.ListPending(ctx, principal.ID, site.ID)
	if err != nil {
		return p.internalError(requestID, "list pending confirmations", err)
	}
	if len(pending) == 0 {
		return p.fail(requestID, "CONFIRM_NOT_FOUND", noPendingConfirmationText())
	}

	var target store.Confirmation
	if cmd.hasCode {
		found, ok, err := p.confirmer.FindPendingByCode(ctx, principal.ID, site.ID, cmd.code)
		if err != nil {
			return p.internalError(requestID, "find confirmation", err)
		}
		if !ok {
			return p.fail(requestID, "CONFIRM_CODE_INVALID", friendlyError("CONFIRM_CODE_INVALID"))
		}
		target = found
	} else {
		if len(pending) > 1 {
			return Reply{RequestID: requestID, Segments: splitSegments(ambiguousConfirmationText(len(pending)))}
		}
		target = pending[0]
	}

	if err := p.confirmer.Cancel(ctx, target.ID); err != nil {
		code := "CONFIRM_ALREADY_CONSUMED"
		if !errors.Is(err, store.ErrConfirmationConsumed) {
			code = "CONFIRM_NOT_FOUND"
		}
		return p.fail(requestID, code, friendlyError(code))
	}
	p.auditSuccess(ctx, &principal.UserID, &site.ID, requestID, "confirmation.cancelled",
		&target.TargetType, &target.TargetID,
		fmt.Sprintf(`{"confirmation_id":%d}`, target.ID))
	return Reply{
		RequestID: requestID,
		Segments:  splitSegments(confirmationCancelledText(len(pending))),
	}
}

// confirmErrorCode 把确认仓储的哨兵错误映射为稳定错误码。
func confirmErrorCode(err error) string {
	switch {
	case errors.Is(err, store.ErrConfirmationExpired):
		return "CONFIRM_EXPIRED"
	case errors.Is(err, store.ErrConfirmationConsumed):
		return "CONFIRM_ALREADY_CONSUMED"
	case errors.Is(err, store.ErrConfirmationMismatch):
		return "CONFIRM_PAYLOAD_MISMATCH"
	case errors.Is(err, store.ErrConfirmationNotFound):
		return "CONFIRM_NOT_FOUND"
	case errors.Is(err, store.ErrTaskConflict):
		return "TASK_CONFLICT"
	default:
		return "INTERNAL_ERROR"
	}
}

// auditSuccess 记录成功的管理/业务动作（确认创建与消费必须留痕）。
func (p *Processor) auditSuccess(
	ctx context.Context,
	userID, siteID *int64,
	requestID, eventType string,
	targetType, targetID *string,
	metadata string,
) {
	in := store.AuditInput{
		ActorType:    "principal",
		ActorID:      userID,
		SiteID:       siteID,
		EventType:    eventType,
		Result:       store.AuditResultSuccess,
		RequestID:    &requestID,
		TargetType:   targetType,
		TargetID:     targetID,
		MetadataJSON: metadata,
	}
	p.audit(ctx, in)
}
