package relay

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"sync/atomic"
	"time"

	"github.com/liseezn/wp-bot-assistant/relay/internal/channel"
	"github.com/liseezn/wp-bot-assistant/relay/internal/store"
)

// Bridge 把 Channel Adapter 的入站事件接到业务处理器，并把回复交回适配器。
//
// 职责边界（docs/channel-contract.md）：适配器负责连接与收发，Relay 负责身份、
// 权限、AI、WordPress、确认与审计。Bridge 只做协议适配与失败记录，
// 不重新解释业务语义，也不替适配器重试（重试由 channel.Sender 按契约执行）。
type Bridge struct {
	processor *Processor
	adapter   channel.Adapter
	sender    *channel.Sender
	logger    *slog.Logger
	// paused 在凭据失效后置位：停止业务处理，直到适配器报告重新连接。
	paused atomic.Bool
}

// BridgeOptions 是 Bridge 的构造参数。
type BridgeOptions struct {
	Processor *Processor
	Adapter   channel.Adapter
	// Sender 可注入自定义发送器（测试用）；为空时按默认策略创建。
	Sender *channel.Sender
	Logger *slog.Logger
}

// NewBridge 校验依赖并返回桥接器。
func NewBridge(opts BridgeOptions) (*Bridge, error) {
	if opts.Processor == nil {
		return nil, errors.New("relay: bridge requires a processor")
	}
	if opts.Adapter == nil {
		return nil, errors.New("relay: bridge requires a channel adapter")
	}
	logger := opts.Logger
	if logger == nil {
		logger = slog.Default()
	}
	sender := opts.Sender
	if sender == nil {
		sender = channel.NewSender(channel.SenderOptions{Adapter: opts.Adapter, Logger: logger})
	}
	return &Bridge{
		processor: opts.Processor,
		adapter:   opts.Adapter,
		sender:    sender,
		logger:    logger,
	}, nil
}

// Run 启动适配器并阻塞到 ctx 取消或适配器返回。
func (b *Bridge) Run(ctx context.Context) error {
	b.logger.Info("channel adapter starting",
		"event", "channel.adapter_started",
		"adapter", b.adapter.Name(),
	)
	err := b.adapter.Run(ctx, b.dispatch)
	if ctx.Err() != nil {
		return nil
	}
	if err != nil {
		b.logger.Error("channel adapter stopped",
			"event", "channel.adapter_stopped",
			"adapter", b.adapter.Name(),
			"error", err.Error(),
		)
		if errors.Is(err, channel.ErrSessionExpired) {
			return ErrSessionExpired
		}
	}
	return err
}

// ErrSessionExpired 表示通道会话过期（errcode -14），需要重新扫码；监督器据此进入终态。
var ErrSessionExpired = errors.New("relay: channel session expired")

// pausedState 报告是否处于凭据失效后的暂停状态。
func (b *Bridge) pausedState() bool { return b.paused.Load() }

// dispatch 按事件类型分流；message.* 进入业务处理，session.* 只更新状态。
func (b *Bridge) dispatch(envelope channel.Envelope) {
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()

	// V1.0 只有一个通道账号：其他账号的事件不得进入业务处理（避免串号）。
	if envelope.ChannelAccountID != ChannelAccountDefault {
		b.reject(ctx, envelope, channel.CodeMessageInvalid, "unknown channel account")
		return
	}

	switch envelope.EventType {
	case channel.EventMessageText:
		b.handleText(ctx, envelope)
	case channel.EventMessageImage, channel.EventMessageVoice, channel.EventMessageFile:
		b.handleMedia(ctx, envelope)
	case channel.EventMessageUnknown:
		var payload map[string]any
		_ = json.Unmarshal(envelope.Payload, &payload)
		b.logger.Warn("channel message unsupported",
			"event", "channel.message_unsupported",
			"channel_account_id", envelope.ChannelAccountID,
			"reason", payload["reason"],
			"item_types", payload["item_types"],
			"has_ref", payload["has_ref"],
		)
		b.handleUnsupported(ctx, envelope)
	case channel.EventSessionConnected:
		b.paused.Store(false)
		b.logger.Info("channel session connected",
			"event", "session.connected",
			"channel_account_id", envelope.ChannelAccountID,
			"source", envelope.Source,
		)
	case channel.EventSessionDisconnected:
		b.logger.Warn("channel session disconnected",
			"event", "session.disconnected",
			"channel_account_id", envelope.ChannelAccountID,
			"source", envelope.Source,
		)
	case channel.EventSessionCredentialExpired:
		b.paused.Store(true)
		b.logger.Error("channel credential expired",
			"event", "session.credential_expired",
			"channel_account_id", envelope.ChannelAccountID,
			"error_code", channel.CodeCredentialExpired,
		)
		b.processor.auditBridgeEvent(ctx, envelope, "session.credential_expired",
			store.AuditResultFailure, channel.CodeCredentialExpired,
			map[string]any{"reason": "credential_expired"})
	case channel.EventSessionRateLimited:
		b.logger.Warn("channel rate limited",
			"event", "session.rate_limited",
			"channel_account_id", envelope.ChannelAccountID,
		)
	case channel.EventSystemError:
		b.logger.Warn("channel system error",
			"event", "channel.system_error",
			"channel_account_id", envelope.ChannelAccountID,
		)
	default:
		b.reject(ctx, envelope, channel.CodeMessageInvalid, "unknown event type")
	}
}

// handleText 处理文本消息：去重、身份解析、业务处理与回复都在 Processor 内完成。
func (b *Bridge) handleText(ctx context.Context, envelope channel.Envelope) {
	text, err := envelope.Text()
	if err != nil {
		b.reject(ctx, envelope, channel.CodeMessageInvalid, err.Error())
		return
	}
	if envelope.ExternalUserID == nil || envelope.ExternalMessageID == nil {
		b.reject(ctx, envelope, channel.CodeMessageInvalid, "missing message identifiers")
		return
	}
	if b.pausedState() {
		b.sendNotice(ctx, envelope, "微信登录已失效，正在等待管理员重新授权，请稍后再试。")
		return
	}

	quote := envelope.Quote()
	if quote == "" {
		// 上游 ref_msg 常只带被引用消息 ID：按 ID 精确反查，再回退最近回复（持久化，重启不丢）。
		var payload map[string]any
		_ = json.Unmarshal(envelope.Payload, &payload)
		refID, _ := payload["ref_message_id"].(string)
		hasRef, _ := payload["has_ref"].(bool)
		if refID != "" || hasRef {
			quote = b.processor.resolveQuotedText(ctx, refID)
			if quote != "" {
				b.logger.Info("channel quote resolved",
					"event", "channel.quote_resolved",
					"channel_account_id", envelope.ChannelAccountID,
					"ref_message_id", refID,
					"has_ref", hasRef,
				)
			} else {
				b.logger.Warn("channel quote missing",
					"event", "channel.quote_missing",
					"channel_account_id", envelope.ChannelAccountID,
					"ref_message_id", refID,
					"has_ref", hasRef,
					"item_types", payload["item_types"],
					"msg_keys", payload["msg_keys"],
					"ref_raw", payload["ref_raw"],
				)
			}
		}
		// 兜底：部分适配器把引用内容拼进正文（[引用：...] / > 引用：...）。
		if extracted, rest := extractQuoteFromText(text); extracted != "" {
			quote, text = extracted, rest
		}
	}
	reply := b.processor.Handle(ctx, Inbound{
		ExternalUserID:    *envelope.ExternalUserID,
		ExternalMessageID: *envelope.ExternalMessageID,
		Text:              text,
		Quote:             quote,
	})
	b.sendReply(ctx, envelope, reply)
}

// handleUnsupported 处理未通过验证的消息类型：回复固定提示，不猜测语义。
func (b *Bridge) handleUnsupported(ctx context.Context, envelope channel.Envelope) {
	b.reject(ctx, envelope, channel.CodeUnsupportedMessage, "unsupported message type")
	if b.pausedState() {
		return
	}
	if envelope.ExternalUserID == nil || envelope.ExternalMessageID == nil {
		return
	}
	b.sendNotice(ctx, envelope, "暂不支持该消息类型，请发送文字、图片或语音。\n如果这是引用回复，请直接把要引用的内容一起打出来（例如：把《文章标题》发布）。")
}

// handleMedia 把原生图片/语音消息交给 Processor（下载解密 → 上传媒体库 / 转写草稿）。
func (b *Bridge) handleMedia(ctx context.Context, envelope channel.Envelope) {
	if b.pausedState() {
		return
	}
	if envelope.ExternalUserID == nil || envelope.ExternalMessageID == nil {
		return
	}
	var payload map[string]any
	if err := json.Unmarshal(envelope.Payload, &payload); err != nil {
		b.sendNotice(ctx, envelope, "无法解析媒体消息，请重发。")
		return
	}
	reply := b.processor.HandleMedia(ctx, Inbound{
		ExternalUserID:    *envelope.ExternalUserID,
		ExternalMessageID: *envelope.ExternalMessageID,
	}, envelope.EventType, payload)
	if reply.Replayed || len(reply.Segments) == 0 {
		return
	}
	b.sendSegments(ctx, envelope, reply.RequestID, reply.Segments)
}

// reject 记录被拒收的事件（message.rejected 属于安全边界判定，必须审计）。
func (b *Bridge) reject(ctx context.Context, envelope channel.Envelope, code, reason string) {
	b.logger.Warn("channel message rejected",
		"event", "message.rejected",
		"event_id", envelope.EventID,
		"channel_account_id", envelope.ChannelAccountID,
		"error_code", code,
		"reason", reason,
	)
	b.processor.auditBridgeEvent(ctx, envelope, "message.rejected",
		store.AuditResultDenied, code,
		map[string]any{"stage": "channel_event", "reason": reason})
}

// sendNotice 发送一条固定提示（不经过业务处理器）。
func (b *Bridge) sendNotice(ctx context.Context, envelope channel.Envelope, text string) {
	requestID := newRequestID()
	b.sendSegments(ctx, envelope, requestID, []string{text})
}

// sendReply 把 Processor 回复转换为通道 Reply 并记录最终投递结果。
func (b *Bridge) sendReply(ctx context.Context, envelope channel.Envelope, reply Reply) {
	if len(reply.Segments) == 0 {
		b.logger.Warn("channel reply has no segments",
			"event", "channel.reply_invalid",
			"request_id", reply.RequestID,
			"error_code", channel.CodeMessageInvalid,
		)
		return
	}
	b.sendSegments(ctx, envelope, reply.RequestID, reply.Segments)
}

// sendSegments 投递分段并审计最终失败/未知结果。
func (b *Bridge) sendSegments(ctx context.Context, envelope channel.Envelope, requestID string, texts []string) {
	if envelope.ExternalUserID == nil || envelope.ExternalMessageID == nil {
		return
	}
	segments := make([]channel.Segment, 0, len(texts))
	for _, text := range texts {
		// 通道契约：单段 ≤500 字符；这里做最后一道兜底，避免整条回复被拒。
		if len([]rune(text)) > channel.MaxSegmentRunes {
			text = truncateRunes(text, channel.MaxSegmentRunes-10) + "\n（已截断）"
		}
		segments = append(segments, channel.Segment{Text: text})
	}
	hasContext := conversationRef(envelope) != ""
	if !hasContext {
		// iLink 回复依赖 context_token 路由到具体会话；缺失时上游可能“成功但不显示”。
		b.logger.Warn("channel reply has no conversation context",
			"event", "channel.reply_no_context",
			"request_id", requestID,
			"to", *envelope.ExternalUserID,
		)
	}
	result, err := b.sender.Send(ctx, channel.Reply{
		RequestID:        requestID,
		To:               *envelope.ExternalUserID,
		ReplyToMessageID: *envelope.ExternalMessageID,
		ConversationRef:  conversationRef(envelope),
		Format:           channel.FormatText,
		Segments:         segments,
	})
	if err != nil {
		b.logger.Error("channel send interrupted",
			"event", "channel.send_failed",
			"request_id", requestID,
			"error", err.Error(),
		)
		return
	}
	if result.Result == channel.OutcomeSent {
		messageID := ""
		if result.ChannelMessageID != nil {
			messageID = *result.ChannelMessageID
		}
		b.processor.saveOutboundText(ctx, *envelope.ExternalUserID, texts)
		b.logger.Info("channel reply sent",
			"event", "channel.sent",
			"request_id", requestID,
			"to", *envelope.ExternalUserID,
			"has_context_token", hasContext,
			"message_id", messageID,
		)
		return
	}

	code := result.ErrorCodeOf()
	if code == "" {
		code = channel.CodeSendFailed
	}
	unknown := result.Result == channel.OutcomeUnknown
	eventType := "channel.send_failed"
	if unknown {
		eventType = "channel.send_unknown"
	}
	b.logger.Warn("channel reply not delivered",
		"event", eventType,
		"request_id", requestID,
		"error_code", code,
		"unknown_result", unknown,
		"delivered_segments", result.DeliveredSegments,
	)
	b.processor.auditBridgeEvent(ctx, envelope, eventType,
		store.AuditResultFailure, code, map[string]any{
			"result":             string(result.Result),
			"delivered_segments": result.DeliveredSegments,
			"unknown_result":     unknown,
		})
}

// auditBridgeEvent 记录通道层事件。通道事件没有 principal 上下文，
// actor_type 记为 system；event_id 与实现标识放进 metadata 便于追溯。
func (p *Processor) auditBridgeEvent(
	ctx context.Context,
	envelope channel.Envelope,
	eventType, result, errorCode string,
	detail map[string]any,
) {
	payload := map[string]any{
		"event_id":           envelope.EventID,
		"channel_account_id": envelope.ChannelAccountID,
		"source":             envelope.Source,
	}
	for key, value := range detail {
		payload[key] = value
	}
	encoded, err := json.Marshal(payload)
	if err != nil {
		encoded = []byte("{}")
	}
	p.audit(ctx, store.AuditInput{
		ActorType:    "system",
		EventType:    eventType,
		Result:       result,
		ErrorCode:    &errorCode,
		MetadataJSON: string(encoded),
	})
}

// conversationRef 返回事件里的适配器路由引用（可能为空，例如 stdio 适配器）。
func conversationRef(envelope channel.Envelope) string {
	if envelope.ConversationRef == nil {
		return ""
	}
	return *envelope.ConversationRef
}
