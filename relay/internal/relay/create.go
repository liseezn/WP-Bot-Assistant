package relay

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/liseezn/wp-bot-assistant/relay/internal/store"
	"github.com/liseezn/wp-bot-assistant/relay/internal/wpclient"
)

// handleCreatePost 处理「创建文章 <标题>|<正文>」：创建草稿并返回 ID、编辑链接与后续操作。
//
// 格式：`创建文章 标题|正文`；正文允许为空（先建标题草稿，再用 AI 或后台补正文）。
func (p *Processor) handleCreatePost(
	ctx context.Context,
	cmd command,
	site store.Site,
	principal store.Principal,
	requestID string,
) Reply {
	if code := p.guardAction(ctx, actionCall{Action: actionPostCreate, Caller: "command"}, principal, site, requestID); code != "" {
		return p.fail(requestID, code, friendlyError(code))
	}

	title, content := splitCreateInput(cmd.content)
	if title == "" {
		return p.fail(requestID, "INPUT_MISSING_FIELD",
			"请提供标题：创建文章 标题|正文（正文可空，如「创建文章 我的标题|」）")
	}
	username, appPassword, err := p.credentials(site)
	if err != nil {
		p.logger.Error("site credential unavailable", "event", "site.credential_unavailable",
			"request_id", requestID, "site_id", site.ID, "error", err.Error())
		return p.fail(requestID, "SITE_CREDENTIALS_INVALID", friendlyError("SITE_CREDENTIALS_INVALID"))
	}
	client, err := p.factory(site.URL, username, appPassword, site.RouteSecret)
	if err != nil {
		code := errorCodeOf(err, "SITE_SSRF_BLOCKED")
		return p.fail(requestID, code, friendlyError(code))
	}

	writeCtx, cancel := context.WithTimeout(ctx, time.Duration(p.rt().WPHTTPTimeoutMS)*time.Millisecond)
	defer cancel()
	post, err := client.CreatePost(writeCtx, wpclient.CreatePostRequest{
		Type:    "post",
		Title:   title,
		Content: content,
	}, "create-post-"+requestID)
	if err != nil {
		code := errorCodeOf(err, "SITE_UNREACHABLE")
		p.logger.Warn("create post failed", "event", "wp.request_failed",
			"request_id", requestID, "site_id", site.ID, "error_code", code, "error", err.Error())
		if isSecurityDenial(code) {
			p.auditFailure(ctx, &principal.UserID, &site.ID, requestID, code, `{"stage":"create_post"}`)
		}
		return p.fail(requestID, code, friendlyError(code))
	}

	p.auditSuccess(ctx, &principal.UserID, &site.ID, requestID, "post.created", &[]string{targetTypePost}[0], nil,
		fmt.Sprintf(`{"post_id":%d,"type":%q}`, post.ID, post.Type))
	p.contexts.SetCurrentPost(ctx, principal.ID, site.ID, post.ID, post.Type)

	return Reply{RequestID: requestID, Segments: splitSegments(createdDraftText(post, site.Name))}
}

// splitCreateInput 解析「标题|正文」；无分隔符时整段视为标题、正文为空。
func splitCreateInput(raw string) (title, content string) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", ""
	}
	if idx := strings.Index(raw, "|"); idx >= 0 {
		return strings.TrimSpace(raw[:idx]), strings.TrimSpace(raw[idx+1:])
	}
	return raw, ""
}

// createdDraftText 生成创建成功后的说明：ID、标题、编辑链接与发布方式。
func createdDraftText(post wpclient.Post, siteName string) string {
	lines := []string{
		fmt.Sprintf("文章草稿已创建（ID %d）", post.ID),
		"站点：" + siteLine(siteName),
		"标题：" + truncateRunes(post.Title, 80),
	}
	if post.EditLink != "" {
		lines = append(lines, "编辑："+post.EditLink)
	}
	lines = append(lines,
		fmt.Sprintf("发布：发布 %d", post.ID),
		fmt.Sprintf("查看：文章 %d", post.ID),
	)
	return strings.Join(lines, "\n")
}
