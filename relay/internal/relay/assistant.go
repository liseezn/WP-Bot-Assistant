package relay

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/liseezn/wp-bot-assistant/relay/internal/ai"
	"github.com/liseezn/wp-bot-assistant/relay/internal/confirm"
	"github.com/liseezn/wp-bot-assistant/relay/internal/store"
	"github.com/liseezn/wp-bot-assistant/relay/internal/tool"
	"github.com/liseezn/wp-bot-assistant/relay/internal/wpclient"
)

// assistant 是自然语言编排的依赖：模型 Provider 与封闭工具注册表。
//
// 它只负责“理解意图 + 选择工具”；授权、确认与执行仍走 relay 既有链路：
// 读工具经 wpclient 直接查询，写工具只生成待确认记录，真正执行由 Worker 完成。
type assistant struct {
	provider ai.Provider
	tools    *tool.Registry
}

// assistantOutput 是模型必须输出的严格 JSON 结构（docs/ai-tools.md 1.1）。
type assistantOutput struct {
	Reply    string             `json:"reply"`
	ToolCall *assistantToolCall `json:"tool_call"`
}

type assistantToolCall struct {
	Name      string          `json:"name"`
	Arguments json.RawMessage `json:"arguments"`
}

// assistantMaxReplyRunes 是模型自由文本的上限（docs/ai-tools.md 第 5 节）。
const assistantMaxReplyRunes = 500

// assistantMaxUserRunes 限制进入提示词的用户文本长度，避免上下文被单条消息撑爆。
const assistantMaxUserRunes = 4000

// handleNaturalLanguage 完成一轮「自然语言 → 工具提议 → 受控执行」。
//
// 任何一步失败都不访问 WordPress（确认提案除外），错误码直接映射到用户提示。
func (p *Processor) handleNaturalLanguage(
	ctx context.Context,
	in Inbound,
	site store.Site,
	principal store.Principal,
	requestID string,
) Reply {
	start := p.now()
	timeout := time.Duration(p.rt().AITimeoutMS) * time.Millisecond
	if timeout <= 0 {
		timeout = 30 * time.Second
	}
	callCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	userText := sanitizePromptText(strings.TrimSpace(in.Text), assistantMaxUserRunes)
	if quote := sanitizePromptText(strings.TrimSpace(in.Quote), assistantMaxReplyRunes); quote != "" {
		userText = "（引用消息：" + quote + "）\n" + userText
	}
	p.logger.Info("ai request started",
		"event", "ai.request_started",
		"request_id", requestID,
		"site_id", site.ID,
		"text_length", len([]rune(userText)),
		"quote_length", len([]rune(in.Quote)),
		"attempt", 1,
	)

	engine := p.aiAssistant()
	if engine == nil {
		return p.fail(requestID, "AI_DISABLED", friendlyError("AI_DISABLED"))
	}
	history := p.contexts.History(ctx, principal.ID, site.ID, p.rt().AIContextTurns)
	if postID, postType := p.contexts.CurrentPost(ctx, principal.ID, site.ID); postID > 0 {
		// 服务端注入「当前文章」：让「这篇文章/再加张图」等指代有确定对象。
		userText = "（当前文章：#" + strconv.FormatInt(postID, 10) + "，类型：" + postType + "）\n" + userText
	}
	response, err := engine.provider.Complete(callCtx, ai.Request{
		System:          assistantSystemPrompt(site.Name, engine.tools.Prompt()),
		User:            userText,
		History:         history,
		MaxOutputTokens: p.rt().AIMaxOutputTokens,
	})
	if err != nil {
		code := ai.CodeOf(err)
		if code == "" {
			code = ai.CodeProviderError
		}
		p.logger.Warn("ai request failed",
			"event", "ai.request_failed",
			"request_id", requestID,
			"site_id", site.ID,
			"error_code", code,
			"duration_ms", p.now().Sub(start).Milliseconds(),
			"attempt", 1,
		)
		p.auditAssistantFailure(ctx, &principal.UserID, &site.ID, requestID, "ai.request_failed", code,
			`{"stage":"ai_call"}`)
		return p.fail(requestID, code, friendlyError(code))
	}

	output, parseErr := parseAssistantOutput(response.Content)
	if parseErr != nil {
		p.logger.Warn("ai output rejected",
			"event", "ai.request_failed",
			"request_id", requestID,
			"site_id", site.ID,
			"error_code", "AI_INVALID_OUTPUT",
			"duration_ms", p.now().Sub(start).Milliseconds(),
			"attempt", 1,
		)
		p.auditAssistantFailure(ctx, &principal.UserID, &site.ID, requestID, "ai.request_failed",
			"AI_INVALID_OUTPUT", `{"stage":"parse_output"}`)
		return p.fail(requestID, "AI_INVALID_OUTPUT", friendlyError("AI_INVALID_OUTPUT"))
	}

	var reply Reply
	if output.ToolCall == nil {
		reply = Reply{RequestID: requestID, Segments: splitSegments(output.Reply)}
	} else {
		reply = p.runToolCall(ctx, in, site, principal, requestID, output)
	}
	p.contexts.Append(ctx, principal.ID, site.ID, userText, replyPlainText(reply), requestID, p.rt().AIContextTurns)
	return reply
}

// replyPlainText 把回复分段合并成单行文本，仅用于对话历史（不含格式）。
func replyPlainText(reply Reply) string {
	parts := make([]string, 0, len(reply.Segments))
	for _, segment := range reply.Segments {
		parts = append(parts, segment)
	}
	return strings.Join(parts, " ")
}

// runToolCall 校验模型提议的工具调用并按风险等级分流。
func (p *Processor) runToolCall(
	ctx context.Context,
	in Inbound,
	site store.Site,
	principal store.Principal,
	requestID string,
	output assistantOutput,
) Reply {
	name := strings.TrimSpace(output.ToolCall.Name)

	p.logger.Info("tool proposed",
		"event", "ai.tool_proposed",
		"request_id", requestID,
		"site_id", site.ID,
		"tool_name", name,
	)

	engine := p.aiAssistant()
	if engine == nil {
		return p.fail(requestID, "AI_DISABLED", friendlyError("AI_DISABLED"))
	}
	def, registered := engine.tools.Get(name)
	if !registered || !def.Available {
		p.logger.Warn("tool rejected",
			"event", "tool.validation_failed",
			"request_id", requestID,
			"site_id", site.ID,
			"tool_name", name,
			"error_code", "PERM_TOOL_NOT_ALLOWED",
			"outcome", "denied",
		)
		p.auditToolEvent(ctx, &principal.UserID, &site.ID, requestID, "tool.denied", store.AuditResultDenied,
			strPtr("PERM_TOOL_NOT_ALLOWED"), nil, nil,
			fmt.Sprintf(`{"tool":%q,"reason":"not_registered_or_unavailable"}`, name))
		return p.fail(requestID, "PERM_TOOL_NOT_ALLOWED", friendlyError("PERM_TOOL_NOT_ALLOWED"))
	}

	args, verr := def.ParseArguments(output.ToolCall.Arguments)
	if verr != nil {
		code := tool.ErrCodeOf(verr)
		if code == "" {
			code = tool.CodeToolCallInvalid
		}
		var field string
		var validation *tool.ValidationError
		if errors.As(verr, &validation) {
			field = validation.Field
		}
		p.logger.Warn("tool arguments rejected",
			"event", "tool.validation_failed",
			"request_id", requestID,
			"site_id", site.ID,
			"tool_name", name,
			"field", field,
			"error_code", code,
			"outcome", "denied",
			"reason", verr.Error(),
		)
		p.auditToolEvent(ctx, &principal.UserID, &site.ID, requestID, "tool.denied", store.AuditResultDenied,
			strPtr(code), nil, nil,
			fmt.Sprintf(`{"tool":%q,"reason":"invalid_arguments"}`, name))
		return p.fail(requestID, code, friendlyError(code))
	}

	argsHash := sha256Hex(args.CanonicalJSON())
	p.auditToolEvent(ctx, &principal.UserID, &site.ID, requestID, "tool.proposed", store.AuditResultSuccess,
		nil, nil, nil,
		fmt.Sprintf(`{"tool":%q,"risk":%q,"args_sha256":%q,"requires_confirmation":%t}`,
			def.Name, def.Risk.String(), argsHash, def.RequiresConfirmation))

	client, code := p.siteClient(ctx, site, requestID, principal)
	if client == nil {
		return p.fail(requestID, code, friendlyError(code))
	}

	// 统一执行门禁：写操作在执行前重新校验站点权限，并记录动作日志。
	if def.Risk.Write() {
		call := actionCall{Action: actionNameForTool(def.Name), Tool: def.Name, Caller: "ai"}
		if code := p.guardAction(ctx, call, principal, site, requestID); code != "" {
			return p.fail(requestID, code, friendlyError(code))
		}
	}

	// wp_update_post 的确认策略取决于目标文章当前状态，需要先读再分流。
	if def.Name == tool.ToolUpdatePost {
		return p.handleUpdateTool(ctx, in, def, args, argsHash, output.Reply, client, site, principal, requestID)
	}
	// 已发布内容上的插图/SEO 属于 L2：先读状态，再决定直接执行还是走确认。
	if def.Name == tool.ToolAttachImage || def.Name == tool.ToolSetSEO {
		targetAction := actionPostAttachImage
		if def.Name == tool.ToolSetSEO {
			targetAction = actionPostSetSEO
		}
		post, err := client.GetPost(ctx, args.Int("post_id"))
		if err != nil {
			code := errorCodeOf(err, "SITE_UNREACHABLE")
			return p.fail(requestID, code, friendlyError(code))
		}
		if needsConfirmationFor(targetAction, post.Status) {
			return p.proposeToolAction(ctx, def, args, output.Reply, client, site, principal, requestID)
		}
	}
	if def.RequiresConfirmation {
		return p.proposeToolAction(ctx, def, args, output.Reply, client, site, principal, requestID)
	}
	return p.executeTool(ctx, in, def, args, argsHash, output.Reply, client, site, principal, requestID)
}

// siteClient 解密凭据并创建站点客户端；失败时返回空客户端与稳定错误码。
func (p *Processor) siteClient(ctx context.Context, site store.Site, requestID string, principal store.Principal) (WPClient, string) {
	username, appPassword, err := p.credentials(site)
	if err != nil {
		p.logger.Error("site credential unavailable",
			"event", "site.credential_unavailable",
			"request_id", requestID, "site_id", site.ID, "error", err.Error())
		p.auditAssistantFailure(ctx, &principal.UserID, &site.ID, requestID,
			"site.credential_unavailable", "SITE_CREDENTIALS_INVALID", `{"stage":"credential"}`)
		return nil, "SITE_CREDENTIALS_INVALID"
	}
	client, err := p.factory(site.URL, username, appPassword, site.RouteSecret)
	if err != nil {
		code := errorCodeOf(err, "SITE_SSRF_BLOCKED")
		p.logger.Warn("site client rejected",
			"event", "site.client_rejected", "request_id", requestID, "site_id", site.ID,
			"error_code", code, "error", err.Error())
		p.auditAssistantFailure(ctx, &principal.UserID, &site.ID, requestID,
			"site.client_rejected", code, `{"stage":"client_init"}`)
		return nil, code
	}
	return client, ""
}

// executeTool 执行只读工具与就地执行的写工具（wp_create_draft），并渲染确定性结果。
func (p *Processor) executeTool(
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
	callCtx, cancel := context.WithTimeout(ctx, 3*time.Duration(p.rt().WPHTTPTimeoutMS)*time.Millisecond)
	defer cancel()

	var (
		body string
		err  error
		code string
	)
	switch def.Name {
	case tool.ToolGetSite:
		var health wpclient.Health
		health, err = client.Health(callCtx)
		if err != nil {
			code = errorCodeOf(err, "SITE_UNREACHABLE")
			break
		}
		var info wpclient.Site
		info, err = client.Site(callCtx)
		if err != nil {
			code = errorCodeOf(err, "SITE_UNREACHABLE")
			break
		}
		_ = p.store.MarkSiteChecked(callCtx, store.MarkSiteCheckedInput{
			ID:            site.ID,
			Status:        store.SiteStatusActive,
			WPVersion:     health.WPVersion,
			PluginVersion: info.PluginVersion,
			APIVersion:    info.APIVersion,
			Timezone:      info.Timezone,
			ErrorCode:     "",
		})
		body = renderSite(site.Name, health, info)

	case tool.ToolGetCapability:
		var caps wpclient.Capabilities
		caps, err = client.Capabilities(callCtx)
		if err != nil {
			code = errorCodeOf(err, "SITE_UNREACHABLE")
			break
		}
		body = renderCapabilities(site.Name, caps)

	case tool.ToolListPosts:
		perPage := int(args.Int("per_page"))
		if perPage <= 0 {
			perPage = 5
		}
		page := int(args.Int("page"))
		if page <= 0 {
			page = 1
		}
		var list wpclient.PostList
		list, err = client.ListPosts(callCtx, wpclient.ListPostsParams{
			Type:    args.String("type"),
			Status:  args.String("status"),
			Search:  args.String("search"),
			Page:    page,
			PerPage: perPage,
			OrderBy: args.String("orderby"),
			Order:   args.String("order"),
		})
		if err != nil {
			code = errorCodeOf(err, "SITE_UNREACHABLE")
			break
		}
		body = renderToolPostList(site.Name, list)

	case tool.ToolGetPost:
		var post wpclient.Post
		post, err = client.GetPost(callCtx, args.Int("post_id"))
		if err != nil {
			code = errorCodeOf(err, "SITE_UNREACHABLE")
			break
		}
		body = renderToolPostDetail(site.Name, post, args.Bool("include_content"))

	case tool.ToolListComments:
		perPage := int(args.Int("per_page"))
		if perPage <= 0 {
			perPage = 5
		}
		page := int(args.Int("page"))
		if page <= 0 {
			page = 1
		}
		var list wpclient.CommentList
		list, err = client.ListComments(callCtx, wpclient.ListCommentsParams{
			Status:  args.String("status"),
			Post:    args.Int("post_id"),
			Page:    page,
			PerPage: perPage,
		})
		if err != nil {
			code = errorCodeOf(err, "SITE_UNREACHABLE")
			break
		}
		body = renderToolCommentList(site.Name, list)

	case tool.ToolGetComment:
		var comment wpclient.Comment
		comment, err = client.GetComment(callCtx, args.Int("comment_id"))
		if err != nil {
			code = errorCodeOf(err, "SITE_UNREACHABLE")
			break
		}
		body = renderComment(site.Name, comment)

	case tool.ToolCreateDraft:
		var post wpclient.Post
		post, err = client.CreatePost(callCtx, wpclient.CreatePostRequest{
			Type:          args.String("type"),
			Title:         args.String("title"),
			Content:       args.String("content"),
			Excerpt:       args.String("excerpt"),
			Slug:          args.String("slug"),
			Status:        "draft",
			ContentFormat: args.String("content_format"),
			Categories:    args.Ints("categories"),
			Tags:          args.Ints("tags"),
		}, toolIdempotencyKey(principal.ID, site.ID, def.Name, argsHash, in.ExternalMessageID))
		if err != nil {
			code = errorCodeOf(err, "SITE_UNREACHABLE")
			break
		}
		p.contexts.SetCurrentPost(ctx, principal.ID, site.ID, post.ID, post.Type)
		body = renderCreatedDraft(site.Name, post)

	case tool.ToolListFriendPosts:
		limit := args.Int("limit")
		if limit <= 0 || limit > 20 {
			limit = 10
		}
		posts, friendErr := client.FriendPosts(callCtx, int(limit))
		if friendErr != nil {
			code = errorCodeOf(friendErr, "SITE_UNREACHABLE")
			break
		}
		body = renderFriendPosts(site.Name, posts)

	case tool.ToolAttachImage:
		req := wpclient.AttachImageRequest{
			MediaID: args.Int("media_id"),
			URL:     args.String("url"),
			Alt:     args.String("alt"),
			Caption: args.String("caption"),
		}
		var attached wpclient.Post
		attached, err = client.AttachImage(callCtx, args.Int("post_id"), req,
			toolIdempotencyKey(principal.ID, site.ID, def.Name, argsHash, in.ExternalMessageID))
		if err != nil {
			code = errorCodeOf(err, "SITE_UNREACHABLE")
			break
		}
		p.contexts.SetCurrentPost(ctx, principal.ID, site.ID, attached.ID, "post")
		body = fmt.Sprintf("图片已插入（文章 #%d，状态 %s）。", attached.ID, attached.Status)

	case tool.ToolListMedia:
		page := args.Int("page")
		perPage := args.Int("per_page")
		mediaType := args.String("type")
		if page <= 0 {
			page = 1
		}
		if perPage <= 0 || perPage > 50 {
			perPage = 10
		}
		list, listErr := client.ListMedia(callCtx, int(page), int(perPage), mediaType)
		if listErr != nil {
			code = errorCodeOf(listErr, "SITE_UNREACHABLE")
			break
		}
		body = renderMediaList(site.Name, list, int(page))

	case tool.ToolGetTask:
		taskID := args.Int("task_id")
		if taskID > 0 {
			task, taskErr := p.store.GetTask(callCtx, taskID)
			if taskErr != nil {
				code = "TASK_NOT_FOUND"
				err = taskErr
				break
			}
			body = renderTask(site.Name, task)
			break
		}
		tasks, taskErr := p.store.ListTasks(callCtx, store.TaskFilter{SiteID: site.ID, Limit: 5})
		if taskErr != nil {
			code = "INTERNAL_ERROR"
			err = taskErr
			break
		}
		if len(tasks) == 0 {
			body = "当前没有任务记录。"
			break
		}
		lines := []string{"最近任务："}
		for _, task := range tasks {
			lines = append(lines, fmt.Sprintf("#%d %s %s%s", task.ID, task.Action, taskStatusLabel(task.Status), taskErrorSuffix(task)))
		}
		body = strings.Join(lines, "\n")

	case tool.ToolGetHelp:
		body = helpTopic(args.String("topic"))

	case tool.ToolListSites:
		out, listErr := p.renderSitesForUser(callCtx, principal.UserID)
		if listErr != nil {
			code = "INTERNAL_ERROR"
			err = listErr
			break
		}
		body = out

	case tool.ToolSwitchSite:
		text, ok, switchErr := p.switchUserSite(callCtx, principal, args.Int("site"))
		if switchErr != nil {
			code = "INTERNAL_ERROR"
			err = switchErr
			break
		}
		if !ok {
			code = "PERM_SITE_SCOPE_DENIED"
			err = fmt.Errorf("relay: site %d is not accessible", args.Int("site"))
			break
		}
		p.auditToolEvent(ctx, &principal.UserID, &site.ID, requestID, "site.switched", store.AuditResultSuccess,
			nil, nil, nil, fmt.Sprintf(`{"tool":%q,"site":%d}`, def.Name, args.Int("site")))
		body = text

	case tool.ToolListEvents:
		limit := args.Int("limit")
		if limit <= 0 || limit > 20 {
			limit = 10
		}
		events, listErr := p.store.ListSiteEventsForSite(callCtx, site.ID, int(limit))
		if listErr != nil {
			code = "INTERNAL_ERROR"
			err = listErr
			break
		}
		body = renderSiteEvents(site.Name, events)

	case tool.ToolSetSEO:
		seo, seoErr := client.SetSEO(callCtx, args.Int("post_id"), wpclient.SEORequest{
			Title:        args.String("seo_title"),
			Description:  args.String("seo_description"),
			FocusKeyword: args.String("focus_keyword"),
		}, toolIdempotencyKey(principal.ID, site.ID, def.Name, argsHash, in.ExternalMessageID))
		if seoErr != nil {
			code = errorCodeOf(seoErr, "SITE_UNREACHABLE")
			break
		}
		body = fmt.Sprintf("SEO 已写入（ID %d）\n标题：%s\n描述：%s\n关键词：%s",
			seo.ID, seo.Title, seo.Description, seo.FocusKeyword)

	case tool.ToolCreateShuoshuo:
		var post wpclient.Post
		content := shuoshuoContent(args.String("content"), args.String("image"))
		post, err = client.CreatePost(callCtx, wpclient.CreatePostRequest{
			Type:    "shuoshuo",
			Content: content,
			Source:  "wechat",
			Status:  "draft",
		}, toolIdempotencyKey(principal.ID, site.ID, def.Name, argsHash, in.ExternalMessageID))
		if err != nil {
			code = errorCodeOf(err, "SITE_UNREACHABLE")
			break
		}
		body = renderCreatedDraft(site.Name, post)

	default:
		code = "PERM_TOOL_NOT_ALLOWED"
		err = fmt.Errorf("relay: tool %q has no executor", def.Name)
	}

	if err != nil {
		p.logger.Warn("tool execution failed",
			"event", "wp.request_failed",
			"request_id", requestID,
			"site_id", site.ID,
			"tool_name", def.Name,
			"error_code", code,
			"error", err.Error(),
		)
		p.auditToolEvent(ctx, &principal.UserID, &site.ID, requestID, "tool.failed", store.AuditResultFailure,
			&code, nil, nil, fmt.Sprintf(`{"tool":%q,"args_sha256":%q}`, def.Name, argsHash))
		if isSecurityDenial(code) {
			p.auditFailure(ctx, &principal.UserID, &site.ID, requestID, code, `{"stage":"tool_call"}`)
		}
		return p.fail(requestID, code, friendlyError(code))
	}

	p.auditToolEvent(ctx, &principal.UserID, &site.ID, requestID, "tool.executed", store.AuditResultSuccess,
		nil, nil, nil, fmt.Sprintf(`{"tool":%q,"args_sha256":%q}`, def.Name, argsHash))

	return Reply{
		RequestID: requestID,
		Segments:  splitSegments(assistantReplyText(intro, body)),
	}
}

// proposeToolAction 把高风险写工具转换为一次性确认：先读真实对象生成摘要，再落库。
//
// 不在这里执行任何写操作；真正的写发生在用户回复确认码、Worker 领取任务之后。
func (p *Processor) proposeToolAction(
	ctx context.Context,
	def tool.Definition,
	args tool.Args,
	intro string,
	client WPClient,
	site store.Site,
	principal store.Principal,
	requestID string,
) Reply {
	readCtx, cancel := context.WithTimeout(ctx, 2*time.Duration(p.rt().WPHTTPTimeoutMS)*time.Millisecond)
	defer cancel()

	proposal, code := p.buildWriteProposal(readCtx, def, args, client, site)
	if code != "" {
		p.logger.Warn("write proposal rejected",
			"event", "wp.request_failed",
			"request_id", requestID,
			"site_id", site.ID,
			"tool_name", def.Name,
			"error_code", code,
		)
		p.auditToolEvent(ctx, &principal.UserID, &site.ID, requestID, "tool.failed", store.AuditResultFailure,
			&code, nil, nil, fmt.Sprintf(`{"tool":%q,"stage":"proposal"}`, def.Name))
		if isSecurityDenial(code) {
			p.auditFailure(ctx, &principal.UserID, &site.ID, requestID, code, `{"stage":"proposal_read"}`)
		}
		return p.fail(requestID, code, friendlyError(code))
	}
	if proposal.precheck != "" {
		return Reply{
			RequestID: requestID,
			Segments:  splitSegments(assistantReplyText(intro, proposal.precheck)),
		}
	}

	payloadHash, err := confirm.HashPayload(
		proposal.action, proposal.targetType, proposal.targetID, proposal.payloadJSON)
	if err != nil {
		return p.internalError(requestID, "hash payload", err)
	}
	idempotencyKey := confirm.TaskIdempotencyKey(principal.ID, site.ID, proposal.action, payloadHash)

	confirmation, err := p.confirmer.Propose(ctx, confirm.Proposal{
		PrincipalID:    principal.ID,
		RelayUserID:    principal.UserID,
		SiteID:         site.ID,
		ActionType:     proposal.action,
		TargetType:     proposal.targetType,
		TargetID:       proposal.targetID,
		PayloadJSON:    proposal.payloadJSON,
		Summary:        proposal.summary,
		IdempotencyKey: idempotencyKey,
	})
	if err != nil {
		return p.internalError(requestID, "propose confirmation", err)
	}
	if reply, ok := p.tryAutoConfirm(ctx, confirmation, site, principal, requestID); ok {
		return reply
	}

	p.auditSuccess(ctx, &principal.UserID, &site.ID, requestID, "confirmation.created",
		&proposal.targetType, &proposal.targetID,
		fmt.Sprintf(`{"action":%q,"confirmation_id":%d}`, proposal.action, confirmation.ID))

	ttl := int(p.confirmer.TTLValue() / time.Second)
	if ttl <= 0 {
		ttl = int(confirm.DefaultTTL / time.Second)
	}
	return Reply{
		RequestID: requestID,
		Segments: splitSegments(assistantReplyText(
			intro, confirmationProposalText(proposal.summary, confirmation.ConfirmationCode, ttl))),
	}
}

// writeProposal 是待确认写操作的全部信息；precheck 非空表示无需创建确认。
type writeProposal struct {
	action      string
	targetType  string
	targetID    string
	payloadJSON string
	summary     string
	precheck    string
}

// buildWriteProposal 读取目标对象的真实状态并生成确认摘要与规范化参数体。
func (p *Processor) buildWriteProposal(
	ctx context.Context,
	def tool.Definition,
	args tool.Args,
	client WPClient,
	site store.Site,
) (writeProposal, string) {
	switch def.Name {
	case tool.ToolPublishPost:
		postID := args.Int("post_id")
		post, err := client.GetPost(ctx, postID)
		if err != nil {
			return writeProposal{}, errorCodeOf(err, "SITE_UNREACHABLE")
		}
		return p.publishToolProposal(post, args.String("schedule_gmt"), site.Name)

	case tool.ToolAttachImage:
		postID := args.Int("post_id")
		post, err := client.GetPost(ctx, postID)
		if err != nil {
			return writeProposal{}, errorCodeOf(err, "SITE_UNREACHABLE")
		}
		payload := fmt.Sprintf(`{"post_id":%d,"media_id":%d,"url":%s,"alt":%s,"caption":%s}`,
			post.ID, args.Int("media_id"), jsonString(args.String("url")),
			jsonString(args.String("alt")), jsonString(args.String("caption")))
		target := args.String("url")
		if args.Int("media_id") > 0 {
			target = fmt.Sprintf("media:%d", args.Int("media_id"))
		}
		return writeProposal{
			action:      actionPostAttachImage,
			targetType:  targetTypePost,
			targetID:    strconv.FormatInt(post.ID, 10),
			payloadJSON: payload,
			summary: fmt.Sprintf(
				"将要给已发布文章插入图片\n站点：%s\n文章：%s（ID %d，状态：%s）\n图片：%s",
				siteLine(site.Name), truncateRunes(post.Title, 80), post.ID, statusLabel(post.Status), target),
		}, ""

	case tool.ToolSetSEO:
		postID := args.Int("post_id")
		post, err := client.GetPost(ctx, postID)
		if err != nil {
			return writeProposal{}, errorCodeOf(err, "SITE_UNREACHABLE")
		}
		payload := fmt.Sprintf(`{"post_id":%d,"seo_title":%s,"seo_description":%s,"focus_keyword":%s}`,
			post.ID, jsonString(args.String("seo_title")),
			jsonString(args.String("seo_description")), jsonString(args.String("focus_keyword")))
		return writeProposal{
			action:      actionPostSetSEO,
			targetType:  targetTypePost,
			targetID:    strconv.FormatInt(post.ID, 10),
			payloadJSON: payload,
			summary: fmt.Sprintf(
				"将要修改已发布文章的 SEO\n站点：%s\n文章：%s（ID %d）\n标题：%s\n描述：%s\n关键词：%s",
				siteLine(site.Name), truncateRunes(post.Title, 80), post.ID,
				truncateRunes(args.String("seo_title"), 60),
				truncateRunes(args.String("seo_description"), 80),
				truncateRunes(args.String("focus_keyword"), 40)),
		}, ""

	case tool.ToolTrashPost:
		postID := args.Int("post_id")
		post, err := client.GetPost(ctx, postID)
		if err != nil {
			return writeProposal{}, errorCodeOf(err, "SITE_UNREACHABLE")
		}
		proposal := writeProposal{
			action:      actionPostTrash,
			targetType:  targetTypePost,
			targetID:    strconv.FormatInt(post.ID, 10),
			payloadJSON: fmt.Sprintf(`{"post_id":%d}`, post.ID),
			summary: fmt.Sprintf(
				"将要移入回收站（可恢复）\n站点：%s\n文章：%s（ID %d，当前状态：%s）",
				siteLine(site.Name), truncateRunes(post.Title, 80), post.ID, statusLabel(post.Status)),
		}
		if post.Status == "trash" {
			proposal.precheck = "该文章已在回收站，无需再次删除。"
		}
		return proposal, ""

	case tool.ToolModerateComment:
		commentID := args.Int("comment_id")
		action := args.String("action")
		comment, err := client.GetComment(ctx, commentID)
		if err != nil {
			return writeProposal{}, errorCodeOf(err, "SITE_UNREACHABLE")
		}
		return commentToolProposal(comment, action, site), ""
	}
	return writeProposal{}, "PERM_TOOL_NOT_ALLOWED"
}

// publishToolProposal 处理立即发布与定时发布两种意图。
func (p *Processor) publishToolProposal(post wpclient.Post, scheduleRaw, siteName string) (writeProposal, string) {
	schedule := strings.TrimSpace(scheduleRaw)
	proposal := writeProposal{
		action:     actionPostPublish,
		targetType: targetTypePost,
		targetID:   strconv.FormatInt(post.ID, 10),
	}
	scheduled := ""
	if schedule != "" {
		parsed, err := time.Parse(time.RFC3339, schedule)
		if err != nil {
			return writeProposal{}, "INPUT_OUT_OF_RANGE"
		}
		if !parsed.After(p.now().Add(60 * time.Second)) {
			return writeProposal{}, "INPUT_OUT_OF_RANGE"
		}
		scheduled = parsed.UTC().Format("2006-01-02T15:04:05Z")
		proposal.payloadJSON = fmt.Sprintf(
			`{"post_id":%d,"status":"future","date_gmt":%q}`, post.ID, scheduled)
	} else {
		proposal.payloadJSON = fmt.Sprintf(`{"post_id":%d,"status":"publish"}`, post.ID)
	}

	targetAction := "发布"
	if scheduled != "" {
		targetAction = "定时发布（" + displayTime(scheduled) + "）"
	}
	proposal.summary = fmt.Sprintf(
		"将要%s\n站点：%s\n文章：%s（ID %d，当前状态：%s）",
		targetAction, siteLine(siteName), truncateRunes(post.Title, 80), post.ID, statusLabel(post.Status))

	switch post.Status {
	case "trash":
		proposal.precheck = "文章在回收站中，不能直接发布；请先恢复文章。"
	case "publish":
		if scheduled == "" {
			proposal.precheck = "该文章已经是发布状态，无需再次发布。"
		}
	case "future":
		if scheduled == "" {
			proposal.precheck = "该文章已设置定时发布，如需改期请先取消定时。"
		}
	}
	return proposal, ""
}
