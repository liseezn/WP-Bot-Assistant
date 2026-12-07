package relay

import (
	"crypto/rand"
	"encoding/hex"
	"strconv"
	"strings"
)

type commandKind int

const (
	cmdUnknown commandKind = iota
	cmdHelp
	cmdSite
	cmdDrafts
	cmdPost
	cmdCapabilities
	cmdPublish
	cmdTrash
	cmdConfirm
	cmdCancel
	cmdSites
	cmdSwitchSite
	cmdSchedulePublish
	cmdSiteEvents
	cmdUploadMedia
	cmdTranscribe
	cmdVoiceDraft
	cmdShuoshuo
	cmdCreatePost
	cmdUpdatePost
	cmdListPosts
	cmdNewChat
	cmdSEO
	cmdTask
	cmdFriends
	cmdMedia
	cmdCancelTask
	cmdAttachImage
	cmdComments
	cmdComment
	cmdApprove
	cmdSpam
	cmdCommentTrash
	cmdBind
	cmdUnbind
	cmdWriteBlocked
)

type command struct {
	kind        commandKind
	postID      int64
	commentID   int64
	siteID      int64
	page        int
	scheduleRaw string
	mediaURL    string
	content     string
	group       string
	code        string
	hasCode     bool
}

// parseCommand 解析固定命令。Phase 2 不接 AI（AI 编排属于 Phase 3），
// 先用确定性命令保证「消息 → 查询 → 回复」闭环可测试。
func parseCommand(text string) command {
	normalized := strings.Join(strings.Fields(strings.TrimSpace(text)), " ")
	lower := strings.ToLower(normalized)

	switch lower {
	case "", "帮助", "help", "?", "？":
		return command{kind: cmdHelp}
	case "站点", "站点信息", "site":
		return command{kind: cmdSite}
	case "草稿", "草稿列表", "列出草稿", "drafts":
		return command{kind: cmdDrafts, page: 1}
	case "站点列表", "列出站点", "sites":
		return command{kind: cmdSites}
	case "站点事件", "最新事件", "事件", "events":
		return command{kind: cmdSiteEvents}
	case "文章", "文章列表", "最近文章", "posts":
		return command{kind: cmdListPosts, page: 1}
	case "能力", "权限", "capabilities":
		return command{kind: cmdCapabilities}
	}

	for _, prefix := range []string{"草稿 ", "drafts "} {
		if strings.HasPrefix(lower, prefix) {
			rest := strings.TrimSpace(normalized[len(prefix):])
			page, err := strconv.Atoi(rest)
			if err != nil || page <= 0 {
				page = 1
			}
			return command{kind: cmdDrafts, page: page}
		}
	}
	for _, prefix := range []string{"帮助 ", "help "} {
		if strings.HasPrefix(lower, prefix) {
			return command{kind: cmdHelp, group: strings.TrimSpace(normalized[len(prefix):])}
		}
	}
	for _, prefix := range []string{"博友圈", "友链圈", "订阅推送"} {
		if lower == prefix {
			return command{kind: cmdFriends, page: 10}
		}
		if strings.HasPrefix(lower, prefix+" ") {
			rest := strings.TrimSpace(normalized[len(prefix)+1:])
			count, err := strconv.Atoi(rest)
			if err == nil && count > 0 {
				return command{kind: cmdFriends, page: count}
			}
		}
	}
	for _, prefix := range []string{"取消任务", "cancel task"} {
		if lower == prefix {
			return command{kind: cmdCancelTask}
		}
		if strings.HasPrefix(lower, prefix+" ") {
			rest := strings.TrimSpace(normalized[len(prefix)+1:])
			if id, convErr := strconv.ParseInt(rest, 10, 64); convErr == nil && id > 0 {
				return command{kind: cmdCancelTask, postID: id}
			}
		}
	}
	for _, prefix := range []string{"媒体", "附件", "media"} {
		if lower == prefix {
			return command{kind: cmdMedia, page: 1}
		}
		if strings.HasPrefix(lower, prefix+" ") {
			rest := strings.TrimSpace(normalized[len(prefix)+1:])
			page, err := strconv.Atoi(rest)
			if err == nil && page > 0 {
				return command{kind: cmdMedia, page: page}
			}
		}
	}
	for _, prefix := range []string{"插图", "插图片", "attach"} {
		if strings.HasPrefix(lower, prefix+" ") {
			rest := strings.TrimSpace(normalized[len(prefix)+1:])
			fields := strings.Fields(rest)
			if len(fields) >= 2 {
				postID, convErr := strconv.ParseInt(fields[0], 10, 64)
				if convErr == nil && postID > 0 {
					return command{kind: cmdAttachImage, postID: postID, content: strings.Join(fields[1:], " ")}
				}
			}
		}
	}
	if id, ok := parseTrailingID(lower, "任务", "task"); ok {
		return command{kind: cmdTask, postID: id}
	}
	if lower == "任务" || lower == "tasks" {
		return command{kind: cmdTask}
	}
	if id, ok := parseTrailingID(lower, "seo", "seo优化", "优化"); ok {
		return command{kind: cmdSEO, postID: id}
	}
	if id, ok := parseTrailingID(lower, "文章", "post"); ok {
		return command{kind: cmdPost, postID: id}
	}
	if id, ok := parseTrailingID(lower, "切换站点", "使用站点", "切换", "switch"); ok {
		return command{kind: cmdSwitchSite, siteID: id}
	}
	if postID, schedule, ok := parseScheduledPublish(normalized, "定时发布", "定时", "schedule"); ok {
		return command{kind: cmdSchedulePublish, postID: postID, scheduleRaw: schedule}
	}
	for _, prefix := range []string{"更新 ", "修改 "} {
		if strings.HasPrefix(lower, prefix) {
			rest := strings.TrimSpace(normalized[len(prefix):])
			parts := strings.SplitN(rest, "|", 2)
			idText := strings.TrimSpace(strings.TrimPrefix(parts[0], "#"))
			id, err := strconv.ParseInt(idText, 10, 64)
			if err != nil || id <= 0 {
				return command{kind: cmdWriteBlocked}
			}
			content := ""
			if len(parts) == 2 {
				content = strings.TrimSpace(parts[1])
			}
			return command{kind: cmdUpdatePost, postID: id, content: content}
		}
	}
	for _, prefix := range []string{"新建 ", "创建文章 ", "新建文章 ", "写文章 "} {
		if strings.HasPrefix(lower, prefix) {
			return command{kind: cmdCreatePost, content: strings.TrimSpace(normalized[len(prefix):])}
		}
	}
	for _, prefix := range []string{"上传媒体 ", "上传图片 ", "上传 ", "upload "} {
		if strings.HasPrefix(lower, prefix) {
			return command{kind: cmdUploadMedia, mediaURL: strings.TrimSpace(normalized[len(prefix):])}
		}
	}
	for _, prefix := range []string{"转写 ", "语音转写 ", "transcribe "} {
		if strings.HasPrefix(lower, prefix) {
			return command{kind: cmdTranscribe, mediaURL: strings.TrimSpace(normalized[len(prefix):])}
		}
	}
	for _, prefix := range []string{"语音成文 ", "语音 ", "voice "} {
		if strings.HasPrefix(lower, prefix) {
			return command{kind: cmdVoiceDraft, mediaURL: strings.TrimSpace(normalized[len(prefix):])}
		}
	}
	if strings.HasPrefix(lower, "说说 ") {
		return command{kind: cmdShuoshuo, content: strings.TrimSpace(normalized[len("说说 "):])}
	}
	for _, prefix := range []string{"说说草稿 ", "创建说说 "} {
		if strings.HasPrefix(lower, prefix) {
			return command{kind: cmdShuoshuo, content: strings.TrimSpace(normalized[len(prefix):])}
		}
	}
	for _, exact := range []string{"新对话", "清除上下文", "重置对话", "new chat", "reset"} {
		if lower == exact {
			return command{kind: cmdNewChat}
		}
	}
	if lower == "发布" || lower == "publish" {
		// 不带 ID：执行时回退到「当前文章」，或反问要发布哪一篇。
		return command{kind: cmdPublish}
	}
	if id, ok := parseTrailingID(lower, "发布", "publish"); ok {
		return command{kind: cmdPublish, postID: id}
	}
	if lower == "删除" || lower == "trash" {
		return command{kind: cmdTrash}
	}
	if id, ok := parseTrailingID(lower, "删除", "trash"); ok {
		return command{kind: cmdTrash, postID: id}
	}
	// 绑定/解绑是身份流程命令，优先于其它前缀匹配（「绑定 ABCDEFGH」不是通用前缀+数字）。
	if code, ok := parseBindingCode(normalized, "绑定码", "绑定", "bind"); ok {
		return command{kind: cmdBind, code: code.value, hasCode: code.hasCode}
	}
	if lower == "解绑" || lower == "unbind" {
		return command{kind: cmdUnbind}
	}
	if code, ok := parseConfirmationCode(lower, "确认", "confirm", "确认码"); ok {
		return command{kind: cmdConfirm, code: code.value, hasCode: code.hasCode}
	}
	if code, ok := parseConfirmationCode(lower, "取消", "cancel"); ok {
		return command{kind: cmdCancel, code: code.value, hasCode: code.hasCode}
	}

	// 评论相关命令：先匹配更长的「删除评论」，避免被「删除 <ID>」抢先。
	if id, ok := parseTrailingID(lower, "删除评论"); ok {
		return command{kind: cmdCommentTrash, commentID: id}
	}
	if id, ok := parseTrailingID(lower, "批准", "approve"); ok {
		return command{kind: cmdApprove, commentID: id}
	}
	if id, ok := parseTrailingID(lower, "垃圾", "spam"); ok {
		return command{kind: cmdSpam, commentID: id}
	}
	if id, ok := parseTrailingID(lower, "评论", "comment"); ok {
		return command{kind: cmdComment, commentID: id}
	}
	for _, name := range []string{"待审评论", "待审", "评论列表", "comments"} {
		if lower == name {
			return command{kind: cmdComments}
		}
	}

	for _, prefix := range []string{"更新", "修改", "拒绝", "设置"} {
		if strings.HasPrefix(lower, prefix) {
			return command{kind: cmdWriteBlocked}
		}
	}
	return command{kind: cmdUnknown}
}

// parseScheduledPublish 解析「定时发布 <ID> <时间>」；时间串原样保留，由业务层按站点时区解析。
func parseScheduledPublish(text string, prefixes ...string) (int64, string, bool) {
	for _, prefix := range prefixes {
		if !strings.HasPrefix(text, prefix) {
			continue
		}
		rest := strings.TrimSpace(text[len(prefix):])
		fields := strings.Fields(rest)
		if len(fields) < 2 {
			return 0, "", false
		}
		id, err := strconv.ParseInt(strings.TrimPrefix(fields[0], "#"), 10, 64)
		if err != nil || id <= 0 {
			return 0, "", false
		}
		return id, strings.Join(fields[1:], " "), true
	}
	return 0, "", false
}

// parseBindingCode 解析「绑定」「绑定 ABCD-EFGH」两种形式；码保持原样，由
// bindingcode.Normalize 负责大小写与分组符规范化。
func parseBindingCode(text string, prefixes ...string) (confirmationCode, bool) {
	lower := strings.ToLower(strings.TrimSpace(text))
	for _, prefix := range prefixes {
		if lower == prefix {
			return confirmationCode{hasCode: false}, true
		}
		if !strings.HasPrefix(lower, prefix) {
			continue
		}
		rest := strings.TrimSpace(text[len(prefix):])
		if rest == "" {
			return confirmationCode{hasCode: false}, true
		}
		return confirmationCode{value: rest, hasCode: true}, true
	}
	return confirmationCode{}, false
}

// parseTrailingID 解析「发布 123」「文章 #7」这类命令，返回尾部正整数。
func parseTrailingID(text string, prefixes ...string) (int64, bool) {
	for _, prefix := range prefixes {
		if !strings.HasPrefix(text, prefix) {
			continue
		}
		rest := strings.TrimSpace(text[len(prefix):])
		rest = strings.TrimPrefix(rest, "#")
		if rest == "" {
			return 0, false
		}
		id, err := strconv.ParseInt(rest, 10, 64)
		if err != nil || id <= 0 {
			return 0, false
		}
		return id, true
	}
	return 0, false
}

type confirmationCode struct {
	value   string
	hasCode bool
}

// parseConfirmationCode 解析「确认 482913」「确认」两种形式；命令词必须完整匹配，
// 避免「确认收货」这类自然语言被误判为确认命令。
func parseConfirmationCode(text string, prefixes ...string) (confirmationCode, bool) {
	for _, prefix := range prefixes {
		if text == prefix {
			return confirmationCode{hasCode: false}, true
		}
		if !strings.HasPrefix(text, prefix) {
			continue
		}
		rest := strings.TrimSpace(text[len(prefix):])
		if rest == "" {
			return confirmationCode{hasCode: false}, true
		}
		digits := strings.TrimPrefix(rest, "#")
		if len(digits) == 6 && strings.Trim(digits, "0123456789") == "" {
			return confirmationCode{value: digits, hasCode: true}, true
		}
		return confirmationCode{}, false
	}
	return confirmationCode{}, false
}

// newRequestID 生成 `req_` + 32 位小写十六进制，格式与 docs/api-reference.md 1.3 节一致。
func newRequestID() string {
	var buf [16]byte
	if _, err := rand.Read(buf[:]); err != nil {
		// crypto/rand 失败属于不可恢复的环境问题；退回时间无关的常量会破坏可追踪性，
		// 这里保留 panic 由上层恢复，确保不会分配可预测的 request_id。
		panic("relay: crypto/rand unavailable: " + err.Error())
	}
	return "req_" + hex.EncodeToString(buf[:])
}
