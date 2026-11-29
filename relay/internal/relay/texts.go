package relay

import (
	"fmt"
	"strings"
	"time"

	"github.com/liseezn/wp-bot-assistant/relay/internal/wpclient"
)

const timeFormat = "2006-01-02T15:04:05.000Z"

// helpText 是固定命令说明。Phase 2 没有 AI，用户看到的就是这张命令表。
func helpText() string {
	return strings.Join([]string{
		"支持的命令：",
		"站点 — 查看站点连接与版本",
		"草稿 — 列出最近 5 篇草稿",
		"文章 <ID> — 查看文章摘要",
		"能力 — 查看当前账号权限",
		"帮助 — 显示本说明",
	}, "\n")
}

func writeBlockedText() string {
	return "发布、删除、审核等写操作需要服务端确认，将在 Phase 3 开放。\n当前仅支持只读命令，发送「帮助」查看可用命令。"
}

func emptyText() string {
	return "消息内容为空。发送「帮助」查看支持的命令。"
}

func duplicateText() string {
	return "重复消息，已忽略。"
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
		return "你的微信尚未绑定站点管理员账号，请联系管理员完成绑定。"
	case "AUTH_PRINCIPAL_REVOKED":
		return "你的访问权限已被撤销，请联系管理员。"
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
	case "RATE_LIMITED":
		return "操作过于频繁，请稍后再试。"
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
