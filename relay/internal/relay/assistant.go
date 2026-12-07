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
	Plan     *assistantPlan     `json:"plan"`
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
	// 待澄清追问：用户这一句直接作为答案补齐计划参数，不再走模型。
	if pendingJSON := p.contexts.PendingClarification(ctx, principal.ID, site.ID); pendingJSON != "" {
		var pending pendingClarification
		if err := json.Unmarshal([]byte(pendingJSON), &pending); err == nil {
			if plan, filled := answerClarification(pending, userText); filled {
				return p.handlePlan(ctx, plan, site, principal, requestID)
			}
		}
		p.contexts.ClearPendingClarification(ctx, principal.ID, site.ID)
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
	if taskID := p.contexts.CurrentTask(ctx, principal.ID, site.ID); taskID > 0 {
		userText = "（当前任务：#" + strconv.FormatInt(taskID, 10) + "）\n" + userText
	}
	prefs := p.userPreferences(ctx, principal.UserID)
	toolsPrompt := engine.tools.Prompt()
	if p.cfg.ToolPromptDynamic {
		toolsPrompt = engine.tools.PromptFor(userText)
	}
	systemPrompt := assistantSystemPrompt(site.Name, toolsPrompt)
	if strings.TrimSpace(prefs.WritingStyle) != "" {
		systemPrompt += "\n用户偏好写作风格：" + sanitizePromptText(prefs.WritingStyle, 200) + "（回答与草稿尽量贴近该风格）"
	}
	if lang := strings.TrimSpace(prefs.DefaultLanguage); lang != "" && lang != "zh-CN" {
		systemPrompt += "\n用户默认语言：" + sanitizePromptText(lang, 20)
	}
	response, err := engine.provider.Complete(callCtx, ai.Request{
		System:          systemPrompt,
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
	if output.Plan != nil && output.ToolCall == nil {
		reply = p.handlePlan(ctx, output.Plan, site, principal, requestID)
	} else if output.ToolCall == nil {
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

	// 统一动作层：创建/插图/SEO 走与命令完全相同的 Service（校验/风险/执行/审计）。
	if def.Name == tool.ToolCreateDraft || def.Name == tool.ToolCreateShuoshuo {
		createArgs := actionArgs{
			Type:          "post",
			Title:         args.String("title"),
			Content:       args.String("content"),
			Excerpt:       args.String("excerpt"),
			Slug:          args.String("slug"),
			ContentFormat: args.String("content_format"),
			Categories:    args.Ints("categories"),
			Tags:          args.Ints("tags"),
		}
		if def.Name == tool.ToolCreateShuoshuo {
			createArgs = actionArgs{Type: "shuoshuo", Content: args.String("content"), Image: args.String("image")}
		}
		return p.performWriteAction(ctx, actionPostCreate, createArgs,
			actionCall{Action: actionPostCreate, Tool: def.Name, Caller: "ai"},
			toolIdempotencyKey(principal.ID, site.ID, def.Name, argsHash, in.ExternalMessageID),
			site, principal, requestID)
	}
	if def.Name == tool.ToolUploadMedia {
		url := strings.TrimSpace(args.String("url"))
		summary := fmt.Sprintf("将上传媒体到媒体库\n站点：%s\n链接：%s", siteLine(site.Name), url)
		return p.performWriteAction(ctx, actionMediaUpload,
			actionArgs{URL: url, Filename: args.String("filename"), AltText: args.String("alt_text"), SummaryText: summary},
			actionCall{Action: actionMediaUpload, Tool: def.Name, Caller: "ai"},
			toolIdempotencyKey(principal.ID, site.ID, def.Name, argsHash, in.ExternalMessageID),
			site, principal, requestID)
	}
	if def.Name == tool.ToolModerateComment {
		actionType := ""
		switch strings.ToLower(strings.TrimSpace(args.String("action"))) {
		case "approve":
			actionType = actionCommentApprove
		case "spam":
			actionType = actionCommentSpam
		case "trash":
			actionType = actionCommentTrash
		}
		if actionType == "" {
			return p.fail(requestID, "INPUT_OUT_OF_RANGE", "评论动作只支持 approve / spam / trash。")
		}
		return p.performWriteAction(ctx, actionType,
			actionArgs{CommentID: args.Int("comment_id"), CommentAction: args.String("action")},
			actionCall{Action: actionType, Tool: def.Name, Caller: "ai"},
			toolIdempotencyKey(principal.ID, site.ID, def.Name, argsHash, in.ExternalMessageID),
			site, principal, requestID)
	}
	if def.Name == tool.ToolPublishPost || def.Name == tool.ToolTrashPost {
		publishArgs := actionArgs{PostID: args.Int("post_id")}
		if def.Name == tool.ToolPublishPost {
			scheduleRaw := strings.TrimSpace(args.String("schedule_gmt"))
			if scheduleRaw == "" {
				publishArgs.TargetAction = "发布"
			} else {
				parsed, parseErr := time.Parse(time.RFC3339, scheduleRaw)
				if parseErr != nil || !parsed.After(p.now().Add(60*time.Second)) {
					return p.fail(requestID, "INPUT_OUT_OF_RANGE", friendlyError("INPUT_OUT_OF_RANGE"))
				}
				publishArgs.ScheduleGMT = parsed.UTC().Format("2006-01-02T15:04:05Z")
				publishArgs.TargetAction = "定时发布（" + displayTime(publishArgs.ScheduleGMT) + "）"
			}
		}
		return p.performWriteAction(ctx, actionNameForTool(def.Name), publishArgs,
			actionCall{Action: actionNameForTool(def.Name), Tool: def.Name, Caller: "ai"},
			toolIdempotencyKey(principal.ID, site.ID, def.Name, argsHash, in.ExternalMessageID),
			site, principal, requestID)
	}
	if def.Name == tool.ToolAttachImage || def.Name == tool.ToolSetSEO {
		actionType := actionNameForTool(def.Name)
		return p.performWriteAction(ctx, actionType, actionArgsFromTool(def.Name, args),
			actionCall{Action: actionType, Tool: def.Name, Caller: "ai"},
			toolIdempotencyKey(principal.ID, site.ID, def.Name, argsHash, in.ExternalMessageID),
			site, principal, requestID)
	}

	// 统一执行门禁：其余写操作在执行前重新校验站点权限，并记录动作日志。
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
			body = p.renderTaskDetail(callCtx, site.Name, task)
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
	}
	return writeProposal{}, "PERM_TOOL_NOT_ALLOWED"
}
