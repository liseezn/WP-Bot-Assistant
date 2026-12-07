package relay

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/liseezn/wp-bot-assistant/relay/internal/store"
	"github.com/liseezn/wp-bot-assistant/relay/internal/tool"
	"github.com/liseezn/wp-bot-assistant/relay/internal/wpclient"
)

// actionTarget 是动作作用的真实对象（文章或评论）。
type actionTarget struct {
	Post    *wpclient.Post
	Comment *wpclient.Comment
}

// actionArgs 是统一动作的参数集合（命令与 AI 工具共用）。
type actionArgs struct {
	PostID         int64
	MediaID        int64
	URL            string
	Alt            string
	Caption        string
	SEOTitle       string
	SEODescription string
	FocusKeyword   string

	// 创建类参数（post.create，含说说）。
	Type          string
	Status        string
	Title         string
	Content       string
	Excerpt       string
	Slug          string
	ContentFormat string
	Image         string
	Categories    []int64
	Tags          []int64

	// 发布/回收参数。
	PayloadJSON  string
	ScheduleGMT  string
	ScheduleAt   string
	TargetAction string
	Precheck     string
	// PreloadedPost 允许调用方复用已读取的文章，避免重复 GET。
	PreloadedPost *wpclient.Post

	// TargetID 允许动作显式指定目标标识（如媒体 URL）。
	TargetID string

	// 媒体参数。
	Filename    string
	AltText     string
	SummaryText string

	// 评论参数。
	CommentID     int64
	CommentAction string

	// 更新参数。
	Update              *wpclient.UpdatePostRequest
	ExpectedModifiedGMT string
	FieldLabel          string
	ReplyPrefix         string
}

// actionSpec 描述一个写动作的校验、确认摘要与执行方式。
//
// 这是统一业务执行层（Unified Action Layer）的收敛目标：
// 命令与 AI 工具只负责把输入变成 actionArgs，业务语义全部集中在这里。
type actionSpec struct {
	// AuditEvent 返回成功执行后的审计事件名（沿用既有可观测性词表）。
	AuditEvent func(actionArgs) string
	// Validate 校验参数，返回空串表示通过，否则返回稳定错误码。
	Validate func(actionArgs) string
	// Payload 生成确认/任务使用的参数体。
	Payload func(target actionTarget, args actionArgs) string
	// Precheck 给出「无需确认」的前置提示（例如文章已发布）。
	Precheck func(target actionTarget, args actionArgs) string
	// Summary 生成确认摘要。
	Summary func(site store.Site, target actionTarget, args actionArgs) string
	// Execute 直接执行（目标未公开时），返回更新后的文章与用户可见结果。
	Execute func(ctx context.Context, client WPClient, site store.Site, target actionTarget, args actionArgs, idempotencyKey string) (wpclient.Post, string, error)
	// ExecuteWithProcessor 用于需要 Processor 能力（如下载媒体）的动作。
	ExecuteWithProcessor func(p *Processor, ctx context.Context, client WPClient, site store.Site, args actionArgs, idempotencyKey string) (wpclient.Post, string, error)
}

// writeActionSpecs 是命令与 AI 工具共用的动作实现表。
var writeActionSpecs = map[string]actionSpec{
	actionPostAttachImage: {
		AuditEvent: func(actionArgs) string { return "post.image_attached" },
		Validate: func(args actionArgs) string {
			if args.PostID <= 0 {
				return "INPUT_MISSING_FIELD"
			}
			if args.MediaID <= 0 && strings.TrimSpace(args.URL) == "" {
				return "INPUT_MISSING_FIELD"
			}
			return ""
		},
		Payload: func(target actionTarget, args actionArgs) string {
			post := *target.Post
			return fmt.Sprintf(`{"post_id":%d,"media_id":%d,"url":%s,"alt":%s,"caption":%s}`,
				post.ID, args.MediaID, jsonString(args.URL), jsonString(args.Alt), jsonString(args.Caption))
		},
		Summary: func(site store.Site, target actionTarget, args actionArgs) string {
			post := *target.Post
			imageTarget := args.URL
			if args.MediaID > 0 {
				imageTarget = fmt.Sprintf("media:%d", args.MediaID)
			}
			return fmt.Sprintf("将要给已发布文章插入图片\n站点：%s\n文章：%s（ID %d，状态：%s）\n图片：%s",
				siteLine(site.Name), truncateRunes(post.Title, 80), post.ID, statusLabel(post.Status), imageTarget)
		},
		Execute: func(ctx context.Context, client WPClient, _ store.Site, target actionTarget, args actionArgs, idem string) (wpclient.Post, string, error) {
			post := *target.Post
			postID := args.PostID
			if postID <= 0 {
				postID = post.ID
			}
			attached, err := client.AttachImage(ctx, postID, wpclient.AttachImageRequest{
				MediaID: args.MediaID, URL: args.URL, Alt: args.Alt, Caption: args.Caption,
			}, idem)
			if err != nil {
				return wpclient.Post{}, "", err
			}
			return attached, fmt.Sprintf("图片已插入（文章 #%d，状态 %s）。", attached.ID, attached.Status), nil
		},
	},
	actionPostSetSEO: {
		AuditEvent: func(actionArgs) string { return "seo.updated" },
		Validate: func(args actionArgs) string {
			if args.PostID <= 0 {
				return "INPUT_MISSING_FIELD"
			}
			if strings.TrimSpace(args.SEOTitle) == "" && strings.TrimSpace(args.SEODescription) == "" {
				return "INPUT_MISSING_FIELD"
			}
			return ""
		},
		Payload: func(target actionTarget, args actionArgs) string {
			post := *target.Post
			return fmt.Sprintf(`{"post_id":%d,"seo_title":%s,"seo_description":%s,"focus_keyword":%s}`,
				post.ID, jsonString(args.SEOTitle), jsonString(args.SEODescription), jsonString(args.FocusKeyword))
		},
		Summary: func(site store.Site, target actionTarget, args actionArgs) string {
			post := *target.Post
			return fmt.Sprintf("将要修改已发布文章的 SEO\n站点：%s\n文章：%s（ID %d）\n标题：%s\n描述：%s\n关键词：%s",
				siteLine(site.Name), truncateRunes(post.Title, 80), post.ID,
				truncateRunes(args.SEOTitle, 60), truncateRunes(args.SEODescription, 80),
				truncateRunes(args.FocusKeyword, 40))
		},
		Execute: func(ctx context.Context, client WPClient, _ store.Site, target actionTarget, args actionArgs, idem string) (wpclient.Post, string, error) {
			post := *target.Post
			postID := args.PostID
			if postID <= 0 {
				postID = post.ID
			}
			seo, err := client.SetSEO(ctx, postID, wpclient.SEORequest{
				Title: args.SEOTitle, Description: args.SEODescription, FocusKeyword: args.FocusKeyword,
			}, idem)
			if err != nil {
				return wpclient.Post{}, "", err
			}
			return wpclient.Post{PostSummary: wpclient.PostSummary{ID: seo.ID, Title: seo.Title, Status: "seo"}},
				fmt.Sprintf("SEO 已写入（ID %d）\n标题：%s\n描述：%s\n关键词：%s",
					seo.ID, truncateRunes(seo.Title, 80), truncateRunes(seo.Description, 120), truncateRunes(seo.FocusKeyword, 40)), nil
		},
	},
	actionMediaUpload: {
		AuditEvent: func(actionArgs) string { return "media.uploaded" },
		Validate: func(args actionArgs) string {
			if strings.TrimSpace(args.URL) == "" {
				return "INPUT_MISSING_FIELD"
			}
			return ""
		},
		Payload: func(_ actionTarget, args actionArgs) string {
			return fmt.Sprintf(`{"url":%s,"filename":%s,"alt_text":%s}`,
				jsonString(args.URL), jsonString(args.Filename), jsonString(args.AltText))
		},
		Summary: func(site store.Site, _ actionTarget, args actionArgs) string {
			if strings.TrimSpace(args.SummaryText) != "" {
				return args.SummaryText
			}
			return fmt.Sprintf("将上传媒体到媒体库\n站点：%s\n链接：%s", siteLine(site.Name), args.URL)
		},
		ExecuteWithProcessor: func(p *Processor, ctx context.Context, client WPClient, site store.Site, args actionArgs, idem string) (wpclient.Post, string, error) {
			data, filename, mime, err := p.fetchMedia(ctx, args.URL)
			if err != nil {
				return wpclient.Post{}, "", err
			}
			if args.Filename != "" {
				filename = args.Filename
			}
			media, err := client.UploadMedia(ctx, wpclient.UploadMediaParams{
				Filename: filename, MimeType: mime, DataBase64: string(data),
			}, idem)
			if err != nil {
				return wpclient.Post{}, "", err
			}
			return wpclient.Post{PostSummary: wpclient.PostSummary{ID: media.ID, Status: "media", Title: filename}},
				fmt.Sprintf("媒体已上传（ID %d）：\n%s", media.ID, media.URL), nil
		},
	},
	actionCommentApprove: commentModerationSpec("approve", "批准", "该评论已经处于批准状态，无需重复操作。"),
	actionCommentSpam:    commentModerationSpec("spam", "标记为垃圾评论", "该评论已经标记为垃圾评论，无需重复操作。"),
	actionCommentTrash:   commentModerationSpec("trash", "删除（移入回收站）", "该评论已在回收站，无需再次删除。"),
	actionPostUpdate: {
		AuditEvent: func(actionArgs) string { return "post.updated" },
		Validate: func(args actionArgs) string {
			if args.PostID <= 0 || args.Update == nil {
				return "INPUT_MISSING_FIELD"
			}
			return ""
		},
		Precheck: func(target actionTarget, _ actionArgs) string {
			post := *target.Post
			if post.Status == "trash" {
				return "文章在回收站中，不能直接更新；请先恢复文章。"
			}
			return ""
		},
		Payload: func(target actionTarget, args actionArgs) string {
			post := *target.Post
			payload := updateTaskPayload{PostID: post.ID, ExpectedModifiedGMT: args.ExpectedModifiedGMT}
			if args.Update != nil {
				payload.Update = *args.Update
			}
			encoded, err := json.Marshal(payload)
			if err != nil {
				return "{}"
			}
			return string(encoded)
		},
		Summary: func(site store.Site, target actionTarget, args actionArgs) string {
			post := *target.Post
			label := args.FieldLabel
			if label == "" {
				label = "无"
			}
			return fmt.Sprintf("将要更新已发布文章\n站点：%s\n文章：%s（ID %d，当前状态：%s）\n变更字段：%s",
				siteLine(site.Name), truncateRunes(post.Title, 80), post.ID, statusLabel(post.Status), label)
		},
		Execute: func(ctx context.Context, client WPClient, site store.Site, target actionTarget, args actionArgs, idem string) (wpclient.Post, string, error) {
			post := *target.Post
			if args.Update == nil {
				return wpclient.Post{}, "", fmt.Errorf("relay: update payload missing")
			}
			updated, err := client.UpdatePost(ctx, post.ID, *args.Update, args.ExpectedModifiedGMT, idem)
			if err != nil {
				return wpclient.Post{}, "", err
			}
			return updated, renderUpdatedPost(site.Name, updated, args.FieldLabel), nil
		},
	},
	actionPostPublish: {
		AuditEvent: func(actionArgs) string { return "post.published" },
		Validate: func(args actionArgs) string {
			if args.PostID <= 0 {
				return "INPUT_MISSING_FIELD"
			}
			return ""
		},
		Payload: func(target actionTarget, args actionArgs) string {
			post := *target.Post
			if strings.TrimSpace(args.PayloadJSON) != "" {
				return args.PayloadJSON
			}
			if strings.TrimSpace(args.ScheduleGMT) != "" {
				return fmt.Sprintf(`{"post_id":%d,"status":"future","date_gmt":%q}`, post.ID, args.ScheduleGMT)
			}
			return fmt.Sprintf(`{"post_id":%d,"status":"publish"}`, post.ID)
		},
		Precheck: func(target actionTarget, args actionArgs) string {
			post := *target.Post
			return publishPrecheck(post.Status, strings.TrimSpace(args.ScheduleGMT) != "")
		},
		Summary: func(site store.Site, target actionTarget, args actionArgs) string {
			post := *target.Post
			targetText := args.TargetAction
			if targetText == "" {
				targetText = "发布"
			}
			return fmt.Sprintf("将要%s\n站点：%s\n文章：%s（ID %d，当前状态：%s）",
				targetText, siteLine(site.Name), truncateRunes(post.Title, 80), post.ID, statusLabel(post.Status))
		},
		Execute: func(ctx context.Context, client WPClient, _ store.Site, target actionTarget, args actionArgs, idem string) (wpclient.Post, string, error) {
			post := *target.Post
			request := wpclient.PublishRequest{Status: "publish"}
			if args.ScheduleGMT != "" {
				gmt := args.ScheduleGMT
				request = wpclient.PublishRequest{Status: "future", DateGMT: &gmt}
			}
			published, err := client.PublishPost(ctx, post.ID, request, idem)
			if err != nil {
				return wpclient.Post{}, "", err
			}
			return published, fmt.Sprintf("已发布（ID %d，状态 %s）。", published.ID, published.Status), nil
		},
	},
	actionPostTrash: {
		AuditEvent: func(actionArgs) string { return "post.trashed" },
		Validate: func(args actionArgs) string {
			if args.PostID <= 0 {
				return "INPUT_MISSING_FIELD"
			}
			return ""
		},
		Payload: func(target actionTarget, _ actionArgs) string {
			post := *target.Post
			return fmt.Sprintf(`{"post_id":%d}`, post.ID)
		},
		Precheck: func(target actionTarget, _ actionArgs) string {
			post := *target.Post
			if post.Status == "trash" {
				return "该文章已在回收站，无需再次删除。"
			}
			return ""
		},
		Summary: func(site store.Site, target actionTarget, _ actionArgs) string {
			post := *target.Post
			return fmt.Sprintf("将要移入回收站（可恢复）\n站点：%s\n文章：%s（ID %d，当前状态：%s）",
				siteLine(site.Name), truncateRunes(post.Title, 80), post.ID, statusLabel(post.Status))
		},
		Execute: func(ctx context.Context, client WPClient, _ store.Site, target actionTarget, _ actionArgs, idem string) (wpclient.Post, string, error) {
			post := *target.Post
			result, err := client.TrashPost(ctx, post.ID, false, idem)
			if err != nil {
				return wpclient.Post{}, "", err
			}
			return wpclient.Post{PostSummary: wpclient.PostSummary{ID: post.ID, Status: result.Status}},
				fmt.Sprintf("已移入回收站（ID %d）。", post.ID), nil
		},
	},
	actionPostCreate: {
		AuditEvent: func(args actionArgs) string {
			if args.Type == "shuoshuo" {
				return "shuoshuo.created"
			}
			return "post.created"
		},
		Validate: func(args actionArgs) string {
			status := args.Status
			if status == "" {
				status = "draft"
			}
			if status != "draft" && status != "pending" {
				return "INPUT_OUT_OF_RANGE"
			}
			if args.Type == "shuoshuo" {
				if strings.TrimSpace(args.Content) == "" && strings.TrimSpace(args.Image) == "" {
					return "INPUT_MISSING_FIELD"
				}
				return ""
			}
			if strings.TrimSpace(args.Title) == "" {
				return "INPUT_MISSING_FIELD"
			}
			return ""
		},
		Payload: func(_ actionTarget, args actionArgs) string {
			return fmt.Sprintf(`{"type":%s,"title":%s,"content":%s}`,
				jsonString(args.Type), jsonString(args.Title), jsonString(args.Content))
		},
		Summary: func(site store.Site, _ actionTarget, args actionArgs) string {
			return fmt.Sprintf("将创建草稿\n站点：%s\n标题：%s", siteLine(site.Name), truncateRunes(args.Title, 60))
		},
		Execute: func(ctx context.Context, client WPClient, site store.Site, _ actionTarget, args actionArgs, idem string) (wpclient.Post, string, error) {
			status := args.Status
			if status == "" {
				status = "draft"
			}
			request := wpclient.CreatePostRequest{
				Type:          args.Type,
				Title:         args.Title,
				Content:       args.Content,
				Excerpt:       args.Excerpt,
				Slug:          args.Slug,
				Status:        status,
				ContentFormat: args.ContentFormat,
				Categories:    args.Categories,
				Tags:          args.Tags,
			}
			if args.Type == "shuoshuo" {
				request.Title = ""
				request.Content = shuoshuoContent(args.Content, args.Image)
				request.Source = "wechat"
			}
			post, err := client.CreatePost(ctx, request, idem)
			if err != nil {
				return wpclient.Post{}, "", err
			}
			if args.Type == "shuoshuo" {
				lines := []string{fmt.Sprintf("说说草稿已创建（ID %d）", post.ID), "站点：" + siteLine(site.Name)}
				if post.EditLink != "" {
					lines = append(lines, "编辑："+post.EditLink)
				}
				lines = append(lines,
					fmt.Sprintf("发布：发布 %d", post.ID),
					fmt.Sprintf("查看：文章 %d", post.ID),
				)
				return post, strings.Join(lines, "\n"), nil
			}
			return post, createdDraftText(post, site.Name), nil
		},
	},
}

// performWriteAction 是命令与 AI 工具共用的写动作执行入口。
//
// 流程：站点权限门禁 → 参数校验 → 读取目标文章 → 风险判断 → 确认或执行 → 审计。
func (p *Processor) performWriteAction(
	ctx context.Context,
	actionType string,
	args actionArgs,
	call actionCall,
	idempotencyKey string,
	site store.Site,
	principal store.Principal,
	requestID string,
) Reply {
	spec, ok := writeActionSpecs[actionType]
	if !ok {
		return p.fail(requestID, "PERM_TOOL_NOT_ALLOWED", "该操作暂不支持")
	}
	if code := p.guardAction(ctx, call, principal, site, requestID); code != "" {
		return p.fail(requestID, code, friendlyError(code))
	}
	if actionType == actionPostCreate && strings.TrimSpace(args.Status) == "" {
		if prefs := p.userPreferences(ctx, principal.UserID); prefs.DefaultPostStatus != "" {
			args.Status = prefs.DefaultPostStatus
		}
	}
	if code := spec.Validate(args); code != "" {
		return p.fail(requestID, code, "参数不完整，请检查后重试。")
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

	target := actionTarget{}
	post := wpclient.Post{}
	if args.PreloadedPost != nil {
		post = *args.PreloadedPost
	} else if args.PostID > 0 {
		readCtx, cancelRead := context.WithTimeout(ctx, 2*time.Duration(p.rt().WPHTTPTimeoutMS)*time.Millisecond)
		var readErr error
		post, readErr = client.GetPost(readCtx, args.PostID)
		cancelRead()
		if readErr != nil {
			code := errorCodeOf(readErr, "SITE_UNREACHABLE")
			return p.fail(requestID, code, friendlyError(code))
		}
	}
	if strings.HasPrefix(actionType, "comment.") {
		if args.CommentID <= 0 {
			return p.fail(requestID, "INPUT_MISSING_FIELD", "需要评论 ID。")
		}
		readCtx, cancelRead := context.WithTimeout(ctx, 2*time.Duration(p.rt().WPHTTPTimeoutMS)*time.Millisecond)
		comment, readErr := client.GetComment(readCtx, args.CommentID)
		cancelRead()
		if readErr != nil {
			code := errorCodeOf(readErr, "SITE_UNREACHABLE")
			return p.fail(requestID, code, friendlyError(code))
		}
		target.Comment = &comment
		post = wpclient.Post{PostSummary: wpclient.PostSummary{ID: comment.ID, Title: comment.PostTitle, Status: comment.Status}}
	}
	if post.ID > 0 || args.PostID > 0 {
		target.Post = &post
	}

	precheck := args.Precheck
	if precheck == "" && spec.Precheck != nil {
		precheck = spec.Precheck(target, args)
	}
	if precheck != "" {
		text := precheck
		if args.ReplyPrefix != "" {
			text = assistantReplyText(args.ReplyPrefix, precheck)
		}
		return Reply{RequestID: requestID, Segments: splitSegments(text)}
	}
	if riskOf(actionType, post.Status).RequiresConfirmation() {
		targetType := targetTypePost
		switch {
		case strings.HasPrefix(actionType, "comment."):
			targetType = targetTypeComment
		case actionType == actionMediaUpload:
			targetType = targetTypeMedia
		}
		summary := spec.Summary(site, target, args)
		if strings.TrimSpace(args.SummaryText) != "" {
			summary = args.SummaryText
		}
		targetID := strconv.FormatInt(post.ID, 10)
		if actionType == actionMediaUpload {
			targetID = args.URL
			if targetID == "" {
				targetID = args.TargetID
			}
		}
		reply := p.proposeAction(ctx, actionType, targetType, targetID,
			spec.Payload(target, args), summary, site, principal, requestID)
		if args.ReplyPrefix != "" && len(reply.Segments) > 0 {
			reply.Segments = splitSegments(assistantReplyText(args.ReplyPrefix, replyPlainText(reply)))
		}
		return reply
	}

	writeCtx, cancelWrite := context.WithTimeout(ctx, 3*time.Duration(p.rt().WPHTTPTimeoutMS)*time.Millisecond)
	defer cancelWrite()
	var (
		updated wpclient.Post
		body    string
	)
	if spec.ExecuteWithProcessor != nil {
		updated, body, err = spec.ExecuteWithProcessor(p, writeCtx, client, site, args, idempotencyKey)
	} else {
		updated, body, err = spec.Execute(writeCtx, client, site, target, args, idempotencyKey)
	}
	if err != nil {
		code := errorCodeOf(err, "SITE_UNREACHABLE")
		p.logger.Warn("action execution failed", "event", "wp.request_failed",
			"request_id", requestID, "site_id", site.ID, "action", actionType, "error_code", code, "error", err.Error())
		return p.fail(requestID, code, friendlyError(code))
	}
	p.contexts.SetCurrentPost(ctx, principal.ID, site.ID, updated.ID, updated.Type)
	auditEvent := "action.executed"
	if spec.AuditEvent != nil {
		if name := spec.AuditEvent(args); name != "" {
			auditEvent = name
		}
	}
	p.auditSuccess(ctx, &principal.UserID, &site.ID, requestID, auditEvent,
		&[]string{targetTypePost}[0], nil,
		fmt.Sprintf(`{"action":%q,"post_id":%d}`, actionType, updated.ID))
	if call.Caller == "ai" && auditEvent != "tool.executed" {
		p.auditSuccess(ctx, &principal.UserID, &site.ID, requestID, "tool.executed",
			&[]string{targetTypePost}[0], nil,
			fmt.Sprintf(`{"action":%q,"tool":%q,"post_id":%d}`, actionType, call.Tool, updated.ID))
	}
	if args.ReplyPrefix != "" {
		body = assistantReplyText(args.ReplyPrefix, body)
	}
	return Reply{RequestID: requestID, Segments: splitSegments(body)}
}

// actionArgsFromTool 把工具参数转换为统一动作参数。
func actionArgsFromTool(name string, args tool.Args) actionArgs {
	out := actionArgs{PostID: args.Int("post_id")}
	switch name {
	case tool.ToolAttachImage:
		out.MediaID = args.Int("media_id")
		out.URL = args.String("url")
		out.Alt = args.String("alt")
		out.Caption = args.String("caption")
	case tool.ToolSetSEO:
		out.SEOTitle = args.String("seo_title")
		out.SEODescription = args.String("seo_description")
		out.FocusKeyword = args.String("focus_keyword")
	}
	return out
}

// publishPrecheck 给出发布/定时发布无需确认时的提示。
func publishPrecheck(status string, scheduled bool) string {
	if scheduled {
		switch status {
		case "future":
			return "该文章已设置定时发布，如需改期请先取消定时。"
		case "trash":
			return "文章在回收站中，不能定时发布；请先恢复文章。"
		}
		return ""
	}
	switch status {
	case "publish":
		return "该文章已经是发布状态，无需再次发布。"
	case "future":
		return "该文章已设置定时发布，如需改期请先取消定时。"
	case "trash":
		return "文章在回收站中，不能直接发布；请先恢复文章。"
	}
	return ""
}

// commentModerationSpec 生成评论审核动作的统一实现。
func commentModerationSpec(action, targetAction, alreadyText string) actionSpec {
	return actionSpec{
		AuditEvent: func(actionArgs) string { return "comment.moderated" },
		Validate: func(args actionArgs) string {
			if args.CommentID <= 0 {
				return "INPUT_MISSING_FIELD"
			}
			return ""
		},
		Precheck: func(target actionTarget, _ actionArgs) string {
			if target.Comment != nil && target.Comment.Status == action {
				return alreadyText
			}
			return ""
		},
		Payload: func(_ actionTarget, args actionArgs) string {
			return fmt.Sprintf(`{"comment_id":%d,"action":%q}`, args.CommentID, action)
		},
		Summary: func(site store.Site, target actionTarget, args actionArgs) string {
			comment := target.Comment
			if comment == nil {
				return fmt.Sprintf("将要%s\n站点：%s", targetAction, siteLine(site.Name))
			}
			return fmt.Sprintf("将要%s\n站点：%s\n评论：#%d（《%s》，作者：%s，当前状态：%s）\n内容摘要：%s",
				targetAction, siteLine(site.Name), comment.ID,
				truncateRunes(comment.PostTitle, 40), truncateRunes(comment.AuthorName, 20),
				commentStatusLabel(comment.Status), truncateRunes(comment.Content, 60))
		},
		Execute: func(ctx context.Context, client WPClient, _ store.Site, target actionTarget, args actionArgs, idem string) (wpclient.Post, string, error) {
			result, err := client.ModerateComment(ctx, args.CommentID, wpclient.CommentStatusAction(action), idem)
			if err != nil {
				return wpclient.Post{}, "", err
			}
			return wpclient.Post{}, fmt.Sprintf("评论 #%d 已%s（当前状态：%s）。",
				result.ID, targetAction, commentStatusLabel(result.Status)), nil
		},
	}
}

// userPreferences 读取用户长期偏好；失败时返回默认值（不阻断主流程）。
func (p *Processor) userPreferences(ctx context.Context, userID int64) store.UserPreferences {
	prefs, err := p.store.GetUserPreferences(ctx, userID)
	if err != nil {
		return store.UserPreferences{DefaultPostStatus: "draft", DefaultLanguage: "zh-CN"}
	}
	return prefs
}
