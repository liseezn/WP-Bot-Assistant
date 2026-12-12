package relay

import (
	"context"
	"strings"

	"github.com/liseezn/wp-bot-assistant/relay/internal/store"
)

// saveInboundText 缓存入站正文（带 message_id），供引用按 ID 反查。
func (p *Processor) saveInboundText(ctx context.Context, externalMessageID, userID, text string) {
	account, err := p.store.EnsureChannelAccount(ctx, ProviderDefault, ChannelAccountDefault)
	if err != nil {
		return
	}
	_ = p.store.SaveMessageText(ctx, store.MessageTextInput{
		ChannelAccountID:  account.ID,
		Direction:         store.MessageTextIn,
		ExternalUserID:    userID,
		ExternalMessageID: externalMessageID,
		Text:              truncateRunes(text, 500),
	})
}

// saveOutboundText 缓存机器人回复正文，供「引用机器人消息」时兜底反查。
func (p *Processor) saveOutboundText(ctx context.Context, userID string, texts []string) {
	if len(texts) == 0 {
		return
	}
	account, err := p.store.EnsureChannelAccount(ctx, ProviderDefault, ChannelAccountDefault)
	if err != nil {
		return
	}
	for _, text := range texts {
		text = strings.TrimSpace(text)
		if text == "" {
			continue
		}
		_ = p.store.SaveMessageText(ctx, store.MessageTextInput{
			ChannelAccountID: account.ID,
			Direction:        store.MessageTextOut,
			ExternalUserID:   userID,
			Text:             truncateRunes(text, 500),
		})
	}
}

// resolveQuotedText 按被引用消息 ID 精确反查缓存正文。
//
// 不再用「最近一条机器人回复」兜底：日志显示它会注入错误引用，
// 导致模型对着自己的上一条回复作答。需要时由通道层显式开启。
func (p *Processor) resolveQuotedText(ctx context.Context, externalMessageID string) string {
	account, err := p.store.EnsureChannelAccount(ctx, ProviderDefault, ChannelAccountDefault)
	if err != nil {
		return ""
	}
	if strings.TrimSpace(externalMessageID) == "" {
		return ""
	}
	if text, findErr := p.store.FindInboundText(ctx, account.ID, externalMessageID); findErr == nil {
		return text
	}
	return ""
}
