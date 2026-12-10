package relay

import (
	"context"
	"strings"
	"time"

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

// resolveQuotedText 解析引用：先按被引用消息 ID 精确反查，再回退到该用户 10 分钟内最近的机器人回复。
func (p *Processor) resolveQuotedText(ctx context.Context, externalMessageID, userID string) string {
	account, err := p.store.EnsureChannelAccount(ctx, ProviderDefault, ChannelAccountDefault)
	if err != nil {
		return ""
	}
	if strings.TrimSpace(externalMessageID) != "" {
		if text, findErr := p.store.FindInboundText(ctx, account.ID, externalMessageID); findErr == nil && text != "" {
			return text
		}
	}
	since := p.now().Add(-10 * time.Minute).UTC().Format(timeFormat)
	if text, findErr := p.store.LastOutboundText(ctx, account.ID, userID, since); findErr == nil {
		return text
	}
	return ""
}
