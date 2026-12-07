package relay

import (
	"fmt"
	"strings"

	"github.com/liseezn/wp-bot-assistant/relay/internal/wpclient"
)

// 统一回复文案：成功 / 失败 / 待确认 / 需要澄清。
//
// 目标（重构文档 §3.2、§13.2）：说清「发生了什么、影响哪个对象、下一步做什么」，
// 不暴露工具名与内部错误细节。

// replySuccess 生成成功回复：做了什么 + 站点 + 下一步。
func replySuccess(what, siteName, next string) string {
	lines := []string{what}
	if siteName != "" {
		lines = append(lines, "站点："+siteLine(siteName))
	}
	if next != "" {
		lines = append(lines, next)
	}
	return strings.Join(lines, "\n")
}

// replyFailure 生成失败回复：发生了什么 + 是否已产生副作用 + 可以做什么。
func replyFailure(what, reason string, retryable bool) string {
	lines := []string{what}
	if reason != "" {
		lines = append(lines, "原因："+reason)
	}
	if retryable {
		lines = append(lines, "可以稍后重试。")
	} else {
		lines = append(lines, "这次没有产生改动。")
	}
	return strings.Join(lines, "\n")
}

// replyClarifyPost 在缺少目标文章时反问，并列出候选（最多 5 条）。
func replyClarifyPost(action string, candidates []wpclient.PostSummary) string {
	if len(candidates) == 0 {
		return fmt.Sprintf("要%s哪一篇？当前没有可用的文章。\n可以说「新建 标题|正文」先建一篇。", action)
	}
	lines := []string{fmt.Sprintf("要%s哪一篇？", action)}
	for _, post := range candidates {
		title := strings.TrimSpace(post.Title)
		if title == "" {
			title = "（无标题）"
		}
		lines = append(lines, fmt.Sprintf("· #%d %s（%s）", post.ID, truncateRunes(title, 30), statusLabel(post.Status)))
	}
	lines = append(lines, fmt.Sprintf("回复「%s <ID>」即可。", actionCommandName(action)))
	return strings.Join(lines, "\n")
}

// actionCommandName 把动作描述转换为命令名（用于提示）。
func actionCommandName(action string) string {
	switch action {
	case "发布":
		return "发布"
	case "删除":
		return "删除"
	case "更新":
		return "更新"
	default:
		return action
	}
}
