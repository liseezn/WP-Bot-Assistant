package relay

import (
	"context"
	"strings"

	"github.com/liseezn/wp-bot-assistant/relay/internal/store"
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
	return p.performWriteAction(ctx, actionPostCreate,
		actionArgs{Type: "shuoshuo", Content: content},
		actionCall{Action: actionPostCreate, Caller: "command"},
		"shuoshuo-"+requestID, site, principal, requestID)
}
