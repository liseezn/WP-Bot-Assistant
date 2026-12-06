package relay

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/liseezn/wp-bot-assistant/relay/internal/store"
	"github.com/liseezn/wp-bot-assistant/relay/internal/wpclient"
)

// wechatBotAttribution 是经微信 Bot 发布的说说所带的来源标记（追加到正文末尾）。
const wechatBotAttribution = "\n\n来自微信BOT"

// shuoshuoContent 把可选的图片地址拼进说说正文（Argon 说说支持 HTML）。
func shuoshuoContent(text, image string) string {
	content := strings.TrimSpace(text)
	image = strings.TrimSpace(image)
	if image == "" {
		return content
	}
	figure := `<figure class="wp-block-image"><img src="` + image + `" alt=""/></figure>`
	if content == "" {
		return figure
	}
	return content + "\n" + figure
}

// withWeChatBotAttribution 保留给历史调用（新路径改用 source 标记，不再写正文）。
func withWeChatBotAttribution(content string) string {
	if strings.Contains(content, "来自微信BOT") {
		return content
	}
	return content + wechatBotAttribution
}

// handleShuoshuo 处理「说说 <内容>」：把一句话发布为 Argon 主题的说说（shuoshuo 草稿）。
//
// 说说先存为草稿（低风险，无需确认），再提示用「发布 <ID>」走既有确认流程公开。
func (p *Processor) handleShuoshuo(
	ctx context.Context,
	cmd command,
	site store.Site,
	principal store.Principal,
	requestID string,
) Reply {
	content := strings.TrimSpace(cmd.content)
	if content == "" {
		return p.fail(requestID, "INPUT_MISSING_FIELD", "请提供内容：说说 <一句话>")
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
		Type:    "shuoshuo",
		Content: content,
		Source:  "wechat",
	}, "shuoshuo-"+requestID)
	if err == nil {
		p.contexts.SetCurrentPost(ctx, principal.ID, site.ID, post.ID, "shuoshuo")
	}
	if err != nil {
		code := errorCodeOf(err, "SITE_UNREACHABLE")
		p.logger.Warn("create shuoshuo failed", "event", "wp.request_failed",
			"request_id", requestID, "site_id", site.ID, "error_code", code, "error", err.Error())
		if isSecurityDenial(code) {
			p.auditFailure(ctx, &principal.UserID, &site.ID, requestID, code, `{"stage":"create_shuoshuo"}`)
		}
		return p.fail(requestID, code, friendlyError(code))
	}

	p.auditSuccess(ctx, &principal.UserID, &site.ID, requestID, "shuoshuo.created", &[]string{targetTypePost}[0], nil,
		fmt.Sprintf(`{"post_id":%d,"type":%q}`, post.ID, post.Type))

	lines := []string{fmt.Sprintf("说说草稿已创建（ID %d）", post.ID), "站点：" + siteLine(site.Name)}
	if post.EditLink != "" {
		lines = append(lines, "编辑："+post.EditLink)
	}
	lines = append(lines,
		fmt.Sprintf("发布：发布 %d", post.ID),
		fmt.Sprintf("查看：文章 %d", post.ID),
	)
	return Reply{RequestID: requestID, Segments: splitSegments(strings.Join(lines, "\n"))}
}
