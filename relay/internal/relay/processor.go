package relay

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/liseezn/wp-bot-assistant/relay/internal/store"
	"github.com/liseezn/wp-bot-assistant/relay/internal/wpclient"
)

// Handle 处理一条入站消息：先去重，再解析身份与站点，最后执行确定性命令。
// 返回值包含给用户的回复分段；错误一律通过 ErrorCode 表达，不 panic、不吞。
func (p *Processor) Handle(ctx context.Context, in Inbound) Reply {
	start := p.now()
	requestID := newRequestID()
	text := strings.TrimSpace(in.Text)

	p.logger.Info("message received",
		"event", "message.received",
		"request_id", requestID,
		"external_message_id", in.ExternalMessageID,
		"message_type", "text",
		"text_length", len([]rune(text)),
		"quote_length", len([]rune(in.Quote)),
	)

	account, err := p.store.EnsureChannelAccount(ctx, ProviderDefault, ChannelAccountDefault)
	if err != nil {
		return p.internalError(requestID, "ensure channel account", err)
	}

	inboundID, duplicate, err := p.store.RecordInbound(ctx, store.RecordInboundInput{
		ChannelAccountID:  account.ID,
		ExternalMessageID: in.ExternalMessageID,
		ExternalUserID:    in.ExternalUserID,
		MessageType:       "text",
		PayloadSHA256:     sha256Hex(text),
		DedupExpiresAt: p.now().UTC().
			Add(time.Duration(p.rt().DedupRetentionHours) * time.Hour).
			Format(timeFormat),
	})
	if err != nil {
		return p.internalError(requestID, "record inbound message", err)
	}
	if duplicate {
		p.logger.Info("message deduplicated",
			"event", "message.dedup_hit",
			"request_id", requestID,
			"external_message_id", in.ExternalMessageID,
		)
		return Reply{RequestID: requestID, Segments: splitSegments(duplicateText()), Replayed: true}
	}

	// 缓存入站正文：引用回复时按 message_id 反查原文（上游 ref_msg 常只带 ID）。
	p.saveInboundText(ctx, in.ExternalMessageID, in.ExternalUserID, text)

	reply := p.process(ctx, in, account, text, requestID)

	if reply.ErrorCode == "" {
		if err := p.store.MarkInboundProcessed(ctx, inboundID); err != nil {
			p.logger.Error("mark inbound processed failed",
				"event", "db.write_failed", "request_id", requestID, "error", err.Error())
		}
	} else if err := p.store.MarkInboundFailed(ctx, inboundID, reply.ErrorCode); err != nil {
		p.logger.Error("mark inbound failed",
			"event", "db.write_failed", "request_id", requestID, "error", err.Error())
	}

	outcome := "success"
	if reply.ErrorCode != "" {
		outcome = "failed"
	}
	duration := p.now().Sub(start)
	p.recordTiming(Timing{
		RequestID: requestID, Outcome: outcome, ErrorCode: reply.ErrorCode,
		DurationMS: duration.Milliseconds(), At: start,
	})
	p.logger.Info("message processed",
		"event", "message.processed",
		"request_id", requestID,
		"outcome", outcome,
		"error_code", reply.ErrorCode,
		"duration_ms", duration.Milliseconds(),
	)
	return reply
}

// process 执行身份解析与命令分发；调用方负责去重与入站状态落库。
func (p *Processor) process(
	ctx context.Context,
	in Inbound,
	account store.ChannelAccount,
	text, requestID string,
) Reply {
	if text == "" {
		return p.fail(requestID, "INPUT_MISSING_FIELD", emptyText())
	}
	p.applyRuntime()

	// 绑定是唯一允许未绑定身份执行的命令（否则用户永远无法自助绑定）；
	// 它自己完成一次性码消费、身份校验与审计。
	cmd := parseCommand(text)
	if cmd.kind == cmdBind {
		return p.handleBind(ctx, in, account, cmd, requestID)
	}

	principal, found, err := p.store.FindPrincipal(ctx, account.ID, in.ExternalUserID)
	if err != nil {
		return p.internalError(requestID, "find principal", err)
	}
	if !found || principal.Status != store.PrincipalStatusActive {
		code := "AUTH_PRINCIPAL_UNBOUND"
		if found {
			code = "AUTH_PRINCIPAL_REVOKED"
		}
		var actorID *int64
		if found {
			actorID = &principal.UserID
		}
		p.auditDenied(ctx, actorID, nil, requestID, code, `{"reason":"binding"}`)
		return p.fail(requestID, code, friendlyError(code))
	}

	// 固定命令优先：确认、取消、帮助与各查询命令绝不交给模型，避免“模型决定是否确认”。
	// AI 只接管固定命令识别不了的文本；AI_ENABLED=false 时保持原有确定性行为。
	switch cmd.kind {
	case cmdHelp:
		if cmd.group != "" {
			return Reply{RequestID: requestID, Segments: splitSegments(helpGroup(cmd.group))}
		}
		if p.aiEnabled() {
			return Reply{RequestID: requestID, Segments: splitSegments(helpTextWithAI())}
		}
		return Reply{RequestID: requestID, Segments: splitSegments(helpText())}
	case cmdUnbind:
		return p.handleUnbind(ctx, principal, requestID)
	case cmdSites:
		return p.handleListSites(ctx, principal, requestID)
	case cmdTranscribe:
		return p.handleTranscribe(ctx, cmd, principal, requestID)
	case cmdNewChat:
		return p.handleNewChat(ctx, principal, requestID)
	case cmdWriteBlocked:
		if !p.aiEnabled() {
			return Reply{RequestID: requestID, Segments: splitSegments(writeBlockedText())}
		}
	case cmdUnknown:
		if !p.aiEnabled() {
			return Reply{RequestID: requestID, Segments: splitSegments("未识别该命令。\n\n" + helpText())}
		}
	}

	if !p.limiter.allow(principal.ID, p.now()) {
		p.auditDenied(ctx, &principal.UserID, nil, requestID, "RATE_LIMITED", `{"reason":"rate_limit"}`)
		return p.fail(requestID, "RATE_LIMITED", friendlyError("RATE_LIMITED"))
	}

	sites, err := p.store.ListSitesForUser(ctx, principal.UserID)
	if err != nil {
		return p.internalError(requestID, "list sites", err)
	}
	if len(sites) == 0 {
		p.auditDenied(ctx, &principal.UserID, nil, requestID, "PERM_SITE_SCOPE_DENIED", `{"reason":"no_site"}`)
		return p.fail(requestID, "PERM_SITE_SCOPE_DENIED", friendlyError("PERM_SITE_SCOPE_DENIED"))
	}
	// 多站点：优先用户显式选择的默认站点；未设置时取最小 site_id（确定性）。
	site := sites[0]
	if defaultID, ok, _ := p.store.GetDefaultSiteID(ctx, principal.UserID); ok {
		for _, candidate := range sites {
			if candidate.ID == defaultID {
				site = candidate
				break
			}
		}
	}

	siteNote := ""
	if len(sites) > 1 {
		siteNote = fmt.Sprintf(
			"\n\n（当前账号关联 %d 个站点，本版默认使用：%s；多站点切换为 P1）",
			len(sites), siteLine(site.Name))
	}

	// 对话优先：AI 开启时，除安全/账号命令外的全部消息先交给模型（带上下文 + 工具）；
	// 模型失败且命令可确定性执行时回落到固定链路，避免静默失败。
	if p.aiEnabled() && aiFirstCommand(cmd.kind) {
		reply := p.handleNaturalLanguage(ctx, in, site, principal, requestID)
		if reply.ErrorCode == "" || cmd.kind == cmdUnknown || cmd.kind == cmdWriteBlocked {
			if siteNote != "" && len(reply.Segments) > 0 {
				reply.Segments[len(reply.Segments)-1] += siteNote
			}
			return reply
		}
	}

	// 写路径：发布/删除先提案确认，确认与取消不访问 WordPress。
	switch cmd.kind {
	case cmdPublish, cmdTrash, cmdSchedulePublish:
		return p.handlePropose(ctx, cmd, site, principal, requestID)
	case cmdUploadMedia:
		return p.handleMediaPropose(ctx, cmd, site, principal, requestID)
	case cmdVoiceDraft:
		return p.handleVoiceDraft(ctx, cmd, site, principal, requestID)
	case cmdShuoshuo:
		return p.handleShuoshuo(ctx, cmd, site, principal, requestID)
	case cmdCreatePost:
		return p.handleCreatePost(ctx, cmd, site, principal, requestID)
	case cmdSEO:
		return p.handleSEO(ctx, cmd, site, principal, requestID)
	case cmdTask:
		return p.handleTaskList(ctx, cmd.postID, site, principal, requestID)
	case cmdCancelTask:
		return p.handleCancelTask(ctx, cmd.postID, site, principal, requestID)
	case cmdFriends:
		return p.handleFriendPosts(ctx, cmd.page, site, requestID)
	case cmdMedia:
		return p.handleMediaList(ctx, cmd.page, "", site, requestID)
	case cmdAttachImage:
		return p.handleAttachImage(ctx, cmd, site, principal, requestID)
	case cmdUpdatePost:
		return p.handleUpdatePost(ctx, cmd, site, principal, requestID)
	case cmdConfirm:
		return p.handleConfirm(ctx, cmd, site, principal, requestID)
	case cmdCancel:
		return p.handleCancel(ctx, cmd, site, principal, requestID)
	case cmdApprove, cmdSpam, cmdCommentTrash:
		return p.handleCommentPropose(ctx, cmd, site, principal, requestID)
	case cmdSwitchSite:
		return p.handleSwitchSite(ctx, cmd, sites, principal, requestID)
	}
	username, appPassword, err := p.credentials(site)
	if err != nil {
		p.logger.Error("site credential unavailable",
			"event", "site.credential_unavailable",
			"request_id", requestID, "site_id", site.ID, "error", err.Error())
		p.auditFailure(ctx, &principal.UserID, &site.ID, requestID, "SITE_CREDENTIALS_INVALID",
			`{"reason":"credential"}`)
		return p.fail(requestID, "SITE_CREDENTIALS_INVALID", friendlyError("SITE_CREDENTIALS_INVALID"))
	}

	client, err := p.factory(site.URL, username, appPassword, site.RouteSecret)
	if err != nil {
		code := errorCodeOf(err, "SITE_SSRF_BLOCKED")
		p.logger.Warn("site client rejected",
			"event", "site.client_rejected", "request_id", requestID, "site_id", site.ID,
			"error_code", code, "error", err.Error())
		p.auditFailure(ctx, &principal.UserID, &site.ID, requestID, code, `{"stage":"client_init"}`)
		return p.fail(requestID, code, friendlyError(code))
	}

	segments, code, wpErr := p.dispatch(ctx, cmd, site, client)
	if wpErr != nil {
		p.logger.Warn("wordpress request failed",
			"event", "wp.request_failed",
			"request_id", requestID,
			"site_id", site.ID,
			"error_code", code,
			"error", wpErr,
		)
		_ = p.store.MarkSiteChecked(ctx, store.MarkSiteCheckedInput{
			ID: site.ID, Status: site.Status, WPVersion: site.WPVersion,
			PluginVersion: site.PluginVersion, APIVersion: site.APIVersion,
			Timezone: site.Timezone, ErrorCode: code,
		})
		if isSecurityDenial(code) {
			p.auditFailure(ctx, &principal.UserID, &site.ID, requestID, code, `{"stage":"wp_call"}`)
		}
		return p.fail(requestID, code, friendlyError(code))
	}

	if siteNote != "" && len(segments) > 0 {
		segments[len(segments)-1] += siteNote
	}
	return Reply{RequestID: requestID, Segments: segments}
}

// dispatch 执行只读命令并渲染回复。
func (p *Processor) dispatch(
	ctx context.Context,
	cmd command,
	site store.Site,
	client WPClient,
) ([]string, string, error) {
	ctx, cancel := context.WithTimeout(ctx, 3*time.Duration(p.rt().WPHTTPTimeoutMS)*time.Millisecond)
	defer cancel()

	switch cmd.kind {
	case cmdSite:
		health, err := client.Health(ctx)
		if err != nil {
			return nil, errorCodeOf(err, "SITE_UNREACHABLE"), err
		}
		info, err := client.Site(ctx)
		if err != nil {
			return nil, errorCodeOf(err, "SITE_UNREACHABLE"), err
		}
		_ = p.store.MarkSiteChecked(ctx, store.MarkSiteCheckedInput{
			ID:            site.ID,
			Status:        store.SiteStatusActive,
			WPVersion:     health.WPVersion,
			PluginVersion: info.PluginVersion,
			APIVersion:    info.APIVersion,
			Timezone:      info.Timezone,
			ErrorCode:     "",
		})
		return splitSegments(renderSite(site.Name, health, info)), "", nil

	case cmdSiteEvents:
		events, err := p.store.ListSiteEventsForSite(ctx, site.ID, 10)
		if err != nil {
			return nil, "INTERNAL_ERROR", err
		}
		return splitSegments(renderSiteEvents(site.Name, events)), "", nil

	case cmdDrafts:
		perPage := 5
		if p.rt().WPPerPageMax < perPage {
			perPage = p.rt().WPPerPageMax
		}
		page := cmd.page
		if page <= 0 {
			page = 1
		}
		list, err := client.ListPosts(ctx, wpclient.ListPostsParams{
			Status: "draft", Page: page, PerPage: perPage, OrderBy: "modified", Order: "desc",
		})
		if err != nil {
			return nil, errorCodeOf(err, "SITE_UNREACHABLE"), err
		}
		return splitSegments(renderDrafts(site.Name, list)), "", nil

	case cmdListPosts:
		perPage := 5
		if p.rt().WPPerPageMax < perPage {
			perPage = p.rt().WPPerPageMax
		}
		page := cmd.page
		if page <= 0 {
			page = 1
		}
		list, err := client.ListPosts(ctx, wpclient.ListPostsParams{
			Status: "any", Page: page, PerPage: perPage, OrderBy: "date", Order: "desc",
		})
		if err != nil {
			return nil, errorCodeOf(err, "SITE_UNREACHABLE"), err
		}
		return splitSegments(renderPostList(site.Name, list)), "", nil

	case cmdPost:
		post, err := client.GetPost(ctx, cmd.postID)
		if err != nil {
			return nil, errorCodeOf(err, "SITE_UNREACHABLE"), err
		}
		return splitSegments(renderPost(site.Name, post)), "", nil

	case cmdCapabilities:
		caps, err := client.Capabilities(ctx)
		if err != nil {
			return nil, errorCodeOf(err, "SITE_UNREACHABLE"), err
		}
		return splitSegments(renderCapabilities(site.Name, caps)), "", nil

	case cmdComments:
		perPage := 5
		if p.rt().WPPerPageMax < perPage {
			perPage = p.rt().WPPerPageMax
		}
		list, err := client.ListComments(ctx, wpclient.ListCommentsParams{
			Status: "hold", Page: 1, PerPage: perPage,
		})
		if err != nil {
			return nil, errorCodeOf(err, "SITE_UNREACHABLE"), err
		}
		return splitSegments(renderComments(site.Name, list)), "", nil

	case cmdComment:
		comment, err := client.GetComment(ctx, cmd.commentID)
		if err != nil {
			return nil, errorCodeOf(err, "SITE_UNREACHABLE"), err
		}
		return splitSegments(renderComment(site.Name, comment)), "", nil

	default:
		return nil, "INPUT_INVALID_TYPE", errors.New("relay: unsupported command")
	}
}

// applyRuntime 把热更新参数应用到限流器与确认服务。
func (p *Processor) applyRuntime() {
	runtime := p.rt()
	p.limiter.setLimit(runtime.RateLimitPerMinute)
	p.bindLimiter.setLimit(runtime.RateLimitPerMinute)
	if runtime.ConfirmationTTLSeconds > 0 {
		p.confirmer.SetTTL(time.Duration(runtime.ConfirmationTTLSeconds) * time.Second)
	}
}

// aiFirstCommand 报告该命令是否应优先交给 AI（有对应工具覆盖）。
//
// 安全/账号命令（帮助、确认、取消、绑定、解绑、新对话）与无工具覆盖的
// 确定性命令（站点列表、切换站点、转写、语音成文、站点事件）保持固定链路。
func aiFirstCommand(kind commandKind) bool {
	switch kind {
	case cmdUnknown, cmdWriteBlocked,
		cmdListPosts, cmdDrafts, cmdPost, cmdCreatePost, cmdUpdatePost,
		cmdPublish, cmdTrash, cmdSchedulePublish, cmdShuoshuo,
		cmdComments, cmdComment, cmdApprove, cmdSpam, cmdCommentTrash,
		cmdSite, cmdCapabilities, cmdUploadMedia:
		return true
	default:
		return false
	}
}

// aiEnabled 报告 AI 编排是否可用（模型客户端 + 热开关同时为真）。
func (p *Processor) aiEnabled() bool {
	return p.aiAssistant() != nil && p.rt().AIEnabled
}

func (p *Processor) fail(requestID, code, text string) Reply {
	return Reply{
		RequestID: requestID,
		Segments:  splitSegments(withRequestID(text, requestID)),
		ErrorCode: code,
	}
}

func (p *Processor) internalError(requestID, stage string, err error) Reply {
	p.logger.Error("internal error",
		"event", "internal.error",
		"request_id", requestID,
		"stage", stage,
		"error", err.Error(),
	)
	return p.fail(requestID, "INTERNAL_ERROR", friendlyError("INTERNAL_ERROR"))
}

// auditDenied 记录安全拒绝（默认拒绝必须留痕，见 docs/observability.md 5.1）。
func (p *Processor) auditDenied(
	ctx context.Context,
	userID, siteID *int64,
	requestID, errorCode, metadata string,
) {
	p.audit(ctx, store.AuditInput{
		ActorType:    "principal",
		ActorID:      userID,
		SiteID:       siteID,
		EventType:    "permission.denied",
		Result:       store.AuditResultDenied,
		ErrorCode:    &errorCode,
		RequestID:    &requestID,
		MetadataJSON: metadata,
	})
}

// auditFailure 记录与安全相关的外部调用失败（例如凭据失效、SSRF 拦截）。
func (p *Processor) auditFailure(
	ctx context.Context,
	userID, siteID *int64,
	requestID, errorCode, metadata string,
) {
	p.audit(ctx, store.AuditInput{
		ActorType:    "principal",
		ActorID:      userID,
		SiteID:       siteID,
		EventType:    "wp.request_failed",
		Result:       store.AuditResultFailure,
		ErrorCode:    &errorCode,
		RequestID:    &requestID,
		MetadataJSON: metadata,
	})
}

func (p *Processor) audit(ctx context.Context, in store.AuditInput) {
	if err := p.store.AppendAudit(ctx, in); err != nil {
		p.logger.Error("audit write failed",
			"event", "audit.write_failed",
			"error", err.Error(),
			"event_type", in.EventType,
		)
	}
}

// sha256Hex 用于入站消息去重指纹（不保存正文）。
func sha256Hex(text string) string {
	sum := sha256.Sum256([]byte(text))
	return hex.EncodeToString(sum[:])
}

// splitCredential 解析凭据明文：用户名与 Application Password 以换行分隔，
// 避免密码中的冒号被误判为分隔符。
func splitCredential(plain string) (username, password string, ok bool) {
	username, password, found := strings.Cut(plain, "\n")
	if !found {
		return "", "", false
	}
	username = strings.TrimSpace(username)
	password = strings.TrimSpace(password)
	if username == "" || password == "" {
		return "", "", false
	}
	return username, password, true
}

// errorCodeOf 提取稳定错误码；没有包装 *wpclient.Error 时回落到调用方给的默认码。
func errorCodeOf(err error, fallback string) string {
	if code := wpclient.CodeOf(err); code != "" {
		return code
	}
	if fallback != "" {
		return fallback
	}
	return "INTERNAL_ERROR"
}

// isSecurityDenial 判断错误码是否属于「权限/凭据类」拒绝，需要写审计。
func isSecurityDenial(code string) bool {
	switch code {
	case "WP_AUTH_FAILED", "SITE_CREDENTIALS_INVALID", "WP_CAPABILITY_DENIED",
		"PERM_WP_CAPABILITY_DENIED", "SITE_SSRF_BLOCKED", "SITE_TLS_INVALID":
		return true
	}
	return false
}
