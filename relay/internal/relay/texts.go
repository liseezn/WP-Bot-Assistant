package relay

import (
	"fmt"
	"strings"
	"time"

	"github.com/liseezn/wp-bot-assistant/relay/internal/store"
	"github.com/liseezn/wp-bot-assistant/relay/internal/wpclient"
)

const timeFormat = "2006-01-02T15:04:05.000Z"

// helpText 是固定命令说明。Phase 2 没有 AI，用户看到的就是这张命令表。
func helpText() string {
	return strings.Join([]string{
		"支持的命令（两字即用；AI 开启时也可以直接说话）：",
		"说说 内容 ｜ 新建 标题|正文 ｜ 更新 ID|正文",
		"发布 ID ｜ 定时 ID 时间 ｜ 删除 ID",
		"文章 [ID] ｜ 草稿 [页] ｜ 站点 ｜ 评论 [ID]",
		"确认 码 ｜ 取消 码 ｜ 绑定/解绑 码 ｜ 帮助 分组",
		"分组：站点 / 文章 / 说说 / 评论 / 媒体 / 账号",
	}, "\n")
}

// helpGroup 返回某一分组的命令明细；未知分组提示可用分组。
func helpGroup(group string) string {
	group = strings.TrimSpace(group)
	groups := map[string][]string{
		"站点": {"站点 — 站点信息", "站点列表 — 可用站点", "切换 <ID> — 切换默认站点", "事件 — 最近站点事件"},
		"文章": {"文章 [ID] — 列表 / 详情", "新建 <标题>|<正文> — 建草稿", "更新 <ID>|<正文> — 改草稿正文",
			"发布 <ID> — 发布（确认）", "定时 <ID> <时间> — 定时发布（确认）", "删除 <ID> — 回收站（确认）", "草稿 [页] — 最近草稿"},
		"说说": {"说说 <内容> — 建说说草稿", "说说草稿 <内容> — 同上", "发布 <ID> — 发布"},
		"评论": {"待审 — 待审核评论", "评论 <ID> — 详情", "批准 <ID> — 批准（确认）", "垃圾 <ID> — 标记垃圾（确认）", "删除评论 <ID> — 删除（确认）"},
		"媒体": {"上传 <URL> — 上传图片（确认）", "转写 <URL> — 语音转文字", "语音 <URL> — 转写润色成草稿",
			"提示：微信直接发图片/语音即可，无需 URL"},
		"账号": {"绑定 — 绑定说明", "绑定 <码> — 关联账号", "解绑 — 撤销访问", "能力 — 查看权限", "新对话 — 清除 AI 上下文"},
	}
	lines, ok := groups[group]
	if !ok {
		return "可用分组：站点 / 文章 / 说说 / 评论 / 媒体 / 账号\n例如：帮助 文章"
	}
	return strings.Join(lines, "\n")
}

// helpTextWithAI 在固定命令之上补充自然语言用法；只有 AI 编排启用时才展示。
func helpTextWithAI() string {
	return helpText() + "\n\n也可以直接用一句话描述需求（例如「有哪些待审评论」）；" +
		"\n高风险动作（发布、删除、评论审核）仍然只有回复确认码才会执行。"
}

func bindingGuidanceText() string {
	return "绑定说明：\n" +
		"1. 向管理员索取一次性绑定码（管理员执行 wpbot-relay bind code --user-id <ID> 生成）；\n" +
		"2. 回复「绑定 <码>」完成关联；\n" +
		"3. 绑定码一次性有效，重新生成后旧码立即失效。\n" +
		"当前微信尚未绑定，绑定后才能使用查询与写操作命令。"
}

func alreadyBoundText() string {
	return "当前微信已绑定账号。如需换绑，请先回复「解绑」，再使用新的绑定码。"
}

func boundToOtherUserText() string {
	return "该微信已绑定其他账号，不能直接用新绑定码改绑。\n请先回复「解绑」，或联系管理员处理。"
}

func bindingSucceededText(displayName string) string {
	if displayName == "" {
		displayName = "管理员账号"
	}
	return "绑定成功：" + displayName + "。\n发送「帮助」查看可用命令。"
}

func bindingRevokedText(displayName string) string {
	if displayName == "" {
		displayName = "管理员账号"
	}
	return "已解绑：" + displayName + "。\n此微信将无法继续操作；如需恢复，请联系管理员索取新的绑定码。"
}

func noActiveBindingText() string {
	return "当前没有生效的绑定，无需解绑。"
}

func writeBlockedText() string {
	return "「更新/修改」类写操作尚未开放。\n当前可用的写操作：发布 <ID>、删除 <ID>（文章移入回收站）、批准 <ID>、垃圾 <ID>、删除评论 <ID>。"
}

func emptyText() string {
	return "消息内容为空。发送「帮助」查看支持的命令。"
}

func duplicateText() string {
	return "重复消息，已忽略。"
}

// confirmationProposalText 是高风险操作的确认提示：站点、目标、动作、有效期与确认码必须完整展示，
// 避免用户在不清楚影响的情况下确认（docs/confirmation-flow.md 第 4 节）。
func confirmationProposalText(summary, code string, ttlSeconds int) string {
	return summary + fmt.Sprintf(
		"\n\n确认码：%s（%d 分钟内有效）\n回复「确认 %s」执行，回复「取消 %s」放弃。",
		code, ttlSeconds/60, code, code)
}

// confirmationAcceptedText 在确认消费、任务入队后回复用户。
func confirmationAcceptedText(taskID int64, action string) string {
	return fmt.Sprintf("已受理（%s），任务编号 #%d。\n执行结果稍后发布；也可以用 `wpbot-relay task show --id %d` 查看状态。",
		actionLabel(action), taskID, taskID)
}

func actionLabel(action string) string {
	switch action {
	case "post.publish":
		return "发布文章"
	case "post.trash":
		return "移入回收站"
	case "post.update":
		return "更新文章内容"
	case "comment.approve":
		return "批准评论"
	case "comment.spam":
		return "标记垃圾评论"
	case "comment.trash":
		return "删除（回收）评论"
	default:
		return action
	}
}

func renderComments(name string, list wpclient.CommentList) string {
	if len(list.Items) == 0 {
		return fmt.Sprintf("%s当前没有待审核评论。", siteLine(name))
	}
	lines := []string{fmt.Sprintf("%s待审核评论（共 %d 条）：", siteLine(name), list.Pagination.Total)}
	for i, item := range list.Items {
		lines = append(lines, fmt.Sprintf("%d. #%d %s：%s（《%s》）",
			i+1, item.ID, truncateRunes(item.AuthorName, 20),
			truncateRunes(item.Content, 60), truncateRunes(item.PostTitle, 30)))
	}
	return strings.Join(lines, "\n")
}

func renderComment(name string, comment wpclient.Comment) string {
	lines := []string{
		fmt.Sprintf("评论 #%d", comment.ID),
		fmt.Sprintf("站点：%s", siteLine(name)),
		fmt.Sprintf("文章：%s", truncateRunes(comment.PostTitle, 60)),
		fmt.Sprintf("作者：%s（%s）", truncateRunes(comment.AuthorName, 30), comment.AuthorEmailMasked),
		fmt.Sprintf("状态：%s", commentStatusLabel(comment.Status)),
		fmt.Sprintf("时间：%s", displayTime(comment.DateGMT)),
	}
	if comment.Content != "" {
		lines = append(lines, "内容："+truncateRunes(comment.Content, 200))
	}
	return strings.Join(lines, "\n")
}

func commentStatusLabel(status string) string {
	switch status {
	case "hold":
		return "待审核"
	case "approve":
		return "已批准"
	case "spam":
		return "垃圾评论"
	case "trash":
		return "回收站"
	default:
		return status
	}
}

func noPendingConfirmationText() string {
	return "当前没有待确认的操作。发送「帮助」查看可用命令。"
}

func ambiguousConfirmationText(pending int) string {
	return fmt.Sprintf("当前有 %d 个待确认操作，请带上确认码，例如「确认 482913」。", pending)
}

func confirmationCancelledText(pending int) string {
	if pending <= 1 {
		return "已取消待确认操作。"
	}
	return fmt.Sprintf("已取消待确认操作；仍有 %d 个待确认，请用确认码区分。", pending-1)
}

// siteLine 返回「《站点名》」形式的展示名，避免在回复中暴露完整 URL 与凭据。
func siteLine(name string) string {
	if name == "" {
		return "当前站点"
	}
	return "《" + name + "》"
}

func renderSite(name string, health wpclient.Health, info wpclient.Site) string {
	lines := []string{
		fmt.Sprintf("站点：%s", siteLine(name)),
		"连接：正常",
		fmt.Sprintf("插件：%s（API %s）", info.PluginVersion, info.APIVersion),
		fmt.Sprintf("WordPress：%s / PHP %s", health.WPVersion, health.PHPVersion),
		fmt.Sprintf("时区：%s", info.Timezone),
	}
	return strings.Join(lines, "\n")
}

func renderSiteEvents(name string, events []store.SiteEvent) string {
	if len(events) == 0 {
		return fmt.Sprintf("%s最近没有站点事件。", siteLine(name))
	}
	lines := []string{fmt.Sprintf("%s最近站点事件（%d 条）：", siteLine(name), len(events))}
	for i, event := range events {
		label := eventLabel(event.EventType)
		line := fmt.Sprintf("%d. %s %s", i+1, label, event.Summary)
		if event.OccurredAt != "" {
			line += "（" + displayTime(event.OccurredAt) + "）"
		}
		lines = append(lines, line)
	}
	return strings.Join(lines, "\n")
}

func eventLabel(eventType string) string {
	switch eventType {
	case "comment.pending":
		return "待审评论："
	case "post.updated":
		return "文章更新："
	default:
		return eventType + "："
	}
}

// renderPostList 渲染最近文章列表（每行：ID 状态 标题）。
func renderPostList(name string, list wpclient.PostList) string {
	if len(list.Items) == 0 {
		return fmt.Sprintf("%s当前没有文章。", siteLine(name))
	}
	lines := []string{fmt.Sprintf("%s最近文章（共 %d 篇）：", siteLine(name), list.Pagination.Total)}
	for _, item := range list.Items {
		lines = append(lines, fmt.Sprintf("%d %s %s",
			item.ID, statusLabel(item.Status), truncateRunes(item.Title, 60)))
	}
	return strings.Join(lines, "\n")
}

func renderDrafts(name string, list wpclient.PostList) string {
	if len(list.Items) == 0 {
		return fmt.Sprintf("%s当前没有草稿。", siteLine(name))
	}
	lines := []string{fmt.Sprintf("%s最近草稿（共 %d 篇）：", siteLine(name), list.Pagination.Total)}
	for i, item := range list.Items {
		lines = append(lines, fmt.Sprintf("%d. %s（ID %d，修改于 %s）",
			i+1, truncateRunes(item.Title, 60), item.ID, displayTime(item.ModifiedGMT)))
	}
	return strings.Join(lines, "\n")
}

func renderPost(name string, post wpclient.Post) string {
	lines := []string{
		fmt.Sprintf("文章：%s", truncateRunes(post.Title, 80)),
		fmt.Sprintf("站点：%s", siteLine(name)),
		fmt.Sprintf("状态：%s", statusLabel(post.Status)),
		fmt.Sprintf("ID：%d", post.ID),
		fmt.Sprintf("修改：%s", displayTime(post.ModifiedGMT)),
	}
	if post.Excerpt != "" {
		lines = append(lines, "摘要："+truncateRunes(post.Excerpt, 120))
	}
	if post.Link != "" {
		lines = append(lines, "链接："+post.Link)
	}
	return strings.Join(lines, "\n")
}

// renderToolPostList 渲染 AI 工具返回的文章列表（任意状态，不限于草稿）。
func renderToolPostList(name string, list wpclient.PostList) string {
	if len(list.Items) == 0 {
		return fmt.Sprintf("%s没有符合条件的文章。", siteLine(name))
	}
	lines := []string{fmt.Sprintf("%s文章（共 %d 篇）：", siteLine(name), list.Pagination.Total)}
	for i, item := range list.Items {
		lines = append(lines, fmt.Sprintf("%d. %s（ID %d，%s，修改于 %s）",
			i+1, truncateRunes(item.Title, 60), item.ID,
			statusLabel(item.Status), displayTime(item.ModifiedGMT)))
	}
	return strings.Join(lines, "\n")
}

// renderToolPostDetail 渲染文章详情；includeContent 为真时附带正文（最多 4000 字符）。
func renderToolPostDetail(name string, post wpclient.Post, includeContent bool) string {
	text := renderPost(name, post)
	if includeContent && post.Content != "" {
		text += "\n正文：" + truncateRunes(post.Content, 4000)
	}
	return text
}

// renderToolCommentList 渲染 AI 工具返回的评论列表（状态可自定义）。
func renderToolCommentList(name string, list wpclient.CommentList) string {
	if len(list.Items) == 0 {
		return fmt.Sprintf("%s没有符合条件的评论。", siteLine(name))
	}
	lines := []string{fmt.Sprintf("%s评论（共 %d 条）：", siteLine(name), list.Pagination.Total)}
	for i, item := range list.Items {
		lines = append(lines, fmt.Sprintf("%d. #%d %s（%s）：%s（《%s》）",
			i+1, item.ID, truncateRunes(item.AuthorName, 20), commentStatusLabel(item.Status),
			truncateRunes(item.Content, 60), truncateRunes(item.PostTitle, 30)))
	}
	return strings.Join(lines, "\n")
}

// renderUpdatedPost 渲染更新结果：先说明变更字段，再给文章详情。
func renderUpdatedPost(name string, post wpclient.Post, fields string) string {
	return fmt.Sprintf("文章已更新（变更：%s）\n\n%s", fields, renderPost(name, post))
}

// renderCreatedDraft 渲染草稿创建结果，必须给出后台编辑入口。
func renderCreatedDraft(name string, post wpclient.Post) string {
	head := "草稿已创建"
	if title := strings.TrimSpace(post.Title); title != "" {
		head = fmt.Sprintf("草稿已创建：《%s》", truncateRunes(title, 60))
	}
	lines := []string{
		head,
		fmt.Sprintf("ID：%d", post.ID),
		fmt.Sprintf("站点：%s", siteLine(name)),
	}
	if post.EditLink != "" {
		lines = append(lines, "编辑："+post.EditLink)
	} else if post.Link != "" {
		lines = append(lines, "链接："+post.Link)
	}
	return strings.Join(lines, "\n")
}

func renderCapabilities(name string, caps wpclient.Capabilities) string {
	roles := "无"
	if len(caps.User.Roles) > 0 {
		roles = strings.Join(caps.User.Roles, "、")
	}
	publish := "否"
	if caps.User.Can["publish_posts"] {
		publish = "是"
	}
	types := make([]string, 0, len(caps.PostTypes))
	for _, postType := range caps.PostTypes {
		types = append(types, postType.Label)
	}
	if len(types) == 0 {
		types = []string{"无可编辑类型"}
	}
	return strings.Join([]string{
		fmt.Sprintf("账号：%s（%s）", caps.User.DisplayName, roles),
		fmt.Sprintf("可发布：%s", publish),
		fmt.Sprintf("可编辑类型：%s", strings.Join(types, "、")),
		fmt.Sprintf("站点：%s", siteLine(name)),
	}, "\n")
}

func statusLabel(status string) string {
	switch status {
	case "draft":
		return "草稿"
	case "pending":
		return "待审核"
	case "publish":
		return "已发布"
	case "private":
		return "私密"
	case "future":
		return "定时"
	case "trash":
		return "回收站"
	default:
		return status
	}
}

// displayTime 把插件返回的 RFC3339 时间转成稳定展示格式；解析失败时原样返回，
// 不让展示层错误影响业务结果。统一标注 UTC，避免用户误读为本地时间。
func displayTime(raw string) string {
	if raw == "" {
		return "未知"
	}
	parsed, err := time.Parse(time.RFC3339, raw)
	if err != nil {
		return raw
	}
	return parsed.UTC().Format("2006-01-02 15:04") + " UTC"
}

// friendlyError 把稳定错误码翻译成用户可操作的中文提示（见 docs/error-codes.md 第 10 节）。
func friendlyError(code string) string {
	switch code {
	case "AUTH_PRINCIPAL_UNBOUND":
		return "你的微信尚未绑定。请向管理员索取一次性绑定码，然后回复「绑定 <码>」。"
	case "AUTH_PRINCIPAL_REVOKED":
		return "你的访问权限已被撤销。如需恢复，请向管理员索取新的绑定码，回复「绑定 <码>」。"
	case "AUTH_BINDING_CODE_INVALID":
		return "绑定码不正确，请核对后重试。"
	case "AUTH_BINDING_CODE_EXPIRED":
		return "绑定码已过期，请向管理员重新索取。"
	case "AUTH_BINDING_CODE_CONSUMED":
		return "绑定码已被使用，请向管理员重新索取。"
	case "rest_no_route":
		return "站点路径前缀不匹配（插件重装后路径前缀可能变了），请在管理台重新配对站点。"
	case "PERM_SITE_SCOPE_DENIED":
		return "你的账号还没有关联任何站点，请联系管理员添加站点授权。"
	case "PERM_ROLE_DENIED", "WP_CAPABILITY_DENIED":
		return "你的账号没有执行该操作的权限。"
	case "SITE_UNREACHABLE":
		return "站点暂时无法连接，请稍后重试。"
	case "SITE_TLS_INVALID":
		return "站点 HTTPS 证书校验失败，请检查站点证书配置。"
	case "SITE_SSRF_BLOCKED":
		return "站点地址不被允许访问，请检查站点 URL 配置。"
	case "SITE_CREDENTIALS_INVALID", "WP_AUTH_FAILED":
		return "站点认证失败，Application Password 可能已失效，请联系管理员重新授权。"
	case "SITE_RATE_LIMITED", "WP_RATE_LIMITED":
		return "站点限流，请稍后再试。"
	case "SITE_RESPONSE_INVALID", "WP_UPSTREAM_ERROR":
		return "站点返回异常数据，请稍后重试或联系管理员。"
	case "WP_OBJECT_NOT_FOUND":
		return "没有找到对应的文章，请确认 ID 是否正确。"
	case "WP_INVALID_PARAM":
		return "请求参数不合法，请检查后重试。"
	case "CONFIRM_NOT_FOUND":
		return "没有找到待确认的操作。"
	case "CONFIRM_CODE_INVALID":
		return "确认码不正确。"
	case "CONFIRM_EXPIRED":
		return "确认已过期，请重新发起。"
	case "CONFIRM_ALREADY_CONSUMED":
		return "该操作已执行过，不能重复确认。"
	case "CONFIRM_PAYLOAD_MISMATCH":
		return "操作内容与发起时不一致，请重新发起。"
	case "CONFIRM_INVALIDATED":
		return "该确认已失效，请重新发起。"
	case "TASK_CONFLICT":
		return "检测到冲突的重复请求，已拒绝本次操作。"
	case "TASK_FAILED", "TASK_RETRY_EXHAUSTED":
		return "任务执行失败，请稍后重试或联系管理员。"
	case "TASK_NEEDS_RECONCILIATION":
		return "操作结果不确定，已标记人工核对，请勿重复执行。"
	case "RATE_LIMITED":
		return "操作过于频繁，请稍后再试。"
	case "AI_DISABLED":
		return "智能处理未启用，请使用固定命令（发送「帮助」查看）。"
	case "AI_TIMEOUT":
		return "智能处理超时，请稍后重试，或使用固定命令（发送「帮助」）。"
	case "AI_RATE_LIMITED":
		return "智能处理请求过于频繁，请稍后再试。"
	case "AI_PROVIDER_ERROR":
		return "智能处理服务暂时不可用，请稍后重试，或使用固定命令（发送「帮助」）。"
	case "AI_INVALID_OUTPUT":
		return "智能处理返回的结果不符合要求，请换一种说法或使用固定命令重试。"
	case "AI_TOOL_CALL_INVALID", "AI_CONTEXT_TOO_LARGE":
		return "无法执行该请求，请换一种说法或使用固定命令。"
	case "PERM_TOOL_NOT_ALLOWED":
		return "不支持该操作，可发送「帮助」查看可用范围。"
	case "INPUT_INVALID_TYPE", "INPUT_OUT_OF_RANGE", "INPUT_TOO_LONG", "INPUT_UNSAFE_CONTENT":
		return "请求内容不合法，请调整后重试。"
	case "INPUT_MISSING_FIELD":
		return "消息内容为空。"
	default:
		return "处理失败，请稍后重试或联系管理员。"
	}
}

// withRequestID 在失败提示后附上 request_id，便于用户报障时定位日志与审计。
func withRequestID(text, requestID string) string {
	if requestID == "" {
		return text
	}
	return text + "\n（request_id：" + requestID + "）"
}
