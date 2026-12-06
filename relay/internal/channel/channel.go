// Package channel 定义 Channel Adapter 与 Relay 之间的进程内契约。
//
// 契约见 docs/channel-contract.md：适配器负责连接、登录态、收发与解析，
// Relay 负责身份、权限、AI、WordPress、确认、任务与审计。本包只定义：
//
//   - 统一事件信封（Envelope）及其校验；
//   - 出站 Reply 请求、三态结果（Result）与错误分类；
//   - Adapter 接口与带退避的 Sender；
//   - Fake 与 stdio 两个本地适配器，用于测试与手工联调。
//
// 本包不依赖 relay 业务包，避免形成循环；把事件接到业务处理器的桥接在
// relay.Bridge 中完成。真实 iLink 适配器必须等 Phase 0 验证通过后再实现。
package channel

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"
)

// SchemaVersion 是本契约版本（docs/channel-contract.md 3.1）；主版本不兼容时拒收事件。
const SchemaVersion = "1.0"

// 事件类型枚举（docs/channel-contract.md 3.2）。
const (
	EventMessageText    = "message.text"
	EventMessageImage   = "message.image"
	EventMessageFile    = "message.file"
	EventMessageVoice   = "message.voice"
	EventMessageUnknown = "message.unknown"

	EventSessionConnected         = "session.connected"
	EventSessionDisconnected      = "session.disconnected"
	EventSessionCredentialExpired = "session.credential_expired"
	EventSessionRateLimited       = "session.rate_limited"
	EventSystemError              = "system.error"
)

// 通道域错误码（docs/error-codes.md 第 3 节）。
const (
	CodeNotConnected      = "CHANNEL_NOT_CONNECTED"
	CodeCredentialExpired = "CHANNEL_CREDENTIAL_EXPIRED"
	CodeRateLimited       = "CHANNEL_RATE_LIMITED"
	CodeSendFailed        = "CHANNEL_SEND_FAILED"
	// CodeNotDelivered 表示上游返回成功但缺少 message_id（实际未送达），不可自动重试。
	CodeNotDelivered = "CHANNEL_NOT_DELIVERED"
	// CodeQuotaExhausted 表示会话窗口出站配额耗尽（ret=-2 prepare failed），立即弃投不重试。
	CodeQuotaExhausted = "CHANNEL_QUOTA_EXHAUSTED"
	// CodeInvalidArguments 表示请求参数非法（ret=-2 invalid arguments），不可重试。
	CodeInvalidArguments   = "CHANNEL_INVALID_ARGUMENTS"
	CodeUnsupportedMessage = "CHANNEL_UNSUPPORTED_MESSAGE"
	CodeMessageInvalid     = "CHANNEL_MESSAGE_INVALID"
)

// 出站消息上限（占位值，以 iLink 验证报告为准；docs/channel-contract.md 5.3、6.4）。
const (
	// MaxSegments 是单条回复允许的最大分段数。
	MaxSegments = 5
	// MaxSegmentRunes 是单段文本的最大字符数。
	MaxSegmentRunes = 500
	// MaxEventBytes 是单个事件序列化后的最大字节数。
	MaxEventBytes = 64 * 1024
	// MaxPayloadBytes 是 event.payload 的最大字节数。
	MaxPayloadBytes = 32 * 1024
)

// Reply 格式（docs/channel-contract.md 6.1）。
const (
	FormatText     = "text"
	FormatMarkdown = "markdown"
)

// 发送结果三态（docs/channel-contract.md 6.2）。
type Outcome string

const (
	// OutcomeSent 表示通道已确认送达。
	OutcomeSent Outcome = "sent"
	// OutcomeFailed 表示确定未送达。
	OutcomeFailed Outcome = "failed"
	// OutcomeUnknown 表示已发出但无法确认（不得据此自动重发）。
	OutcomeUnknown Outcome = "unknown"
)

// Error 是通道域错误。Result 里的 failed/unknown 用 ErrorCode 表达，
// error 返回值只用于进程内失败（取消、panic 包装等）。
type Error struct {
	Code          string
	Message       string
	Retryable     bool
	UnknownResult bool
	RetryAfter    time.Duration
	Cause         error
}

// Error 实现 error。
func (e *Error) Error() string {
	if e.Code == "" {
		return "channel: " + e.Message
	}
	return fmt.Sprintf("channel: %s: %s", e.Code, e.Message)
}

// Unwrap 保留底层原因。
func (e *Error) Unwrap() error { return e.Cause }

// ErrSessionExpired 表示上游会话过期；适配器检测到后返回，供上层进入“需要重新扫码”终态。
var ErrSessionExpired = errors.New("channel: session expired")

// RetryableCodes 返回可自动重试的通道错误码（docs/channel-contract.md 6.5）。
func RetryableCodes() []string {
	return []string{CodeSendFailed, CodeRateLimited, CodeNotConnected}
}

// RetryableCode 判断错误码是否可自动重试。
func RetryableCode(code string) bool {
	switch code {
	case CodeSendFailed, CodeRateLimited, CodeNotConnected:
		return true
	default:
		return false
	}
}

// Envelope 是适配器交给 Relay 的统一事件信封（docs/channel-contract.md 3.1）。
//
// 可选字段用指针以便区分「未提供」与「空字符串」；未知字段在解码时被忽略。
type Envelope struct {
	EventID           string          `json:"event_id"`
	SchemaVersion     string          `json:"schema_version"`
	EventType         string          `json:"event_type"`
	ChannelAccountID  string          `json:"channel_account_id"`
	ExternalUserID    *string         `json:"external_user_id,omitempty"`
	ExternalMessageID *string         `json:"external_message_id,omitempty"`
	ConversationRef   *string         `json:"conversation_ref,omitempty"`
	ReceivedAt        string          `json:"received_at"`
	Payload           json.RawMessage `json:"payload"`
	Source            string          `json:"source"`
	DedupKey          string          `json:"dedup_key"`
	RawRef            *string         `json:"raw_ref,omitempty"`
}

// MessageEvent 报告该事件是否属于 message.* 类别。
func (e Envelope) MessageEvent() bool {
	return strings.HasPrefix(e.EventType, "message.")
}

// IsKnownEventType 判断事件类型是否在枚举内。
func IsKnownEventType(eventType string) bool {
	switch eventType {
	case EventMessageText, EventMessageImage, EventMessageFile, EventMessageVoice, EventMessageUnknown,
		EventSessionConnected, EventSessionDisconnected, EventSessionCredentialExpired,
		EventSessionRateLimited, EventSystemError:
		return true
	default:
		return false
	}
}

// ParseEnvelope 解析并校验事件信封。
//
// 校验顺序（docs/channel-contract.md 3.3）：大小 → JSON → schema_version 主版本 →
// 必填字段 → event_type 枚举 → message.* 的消息 ID → 时间格式。任何失败都返回
// *Error{Code: CHANNEL_MESSAGE_INVALID}，调用方记 message.rejected 并丢弃。
func ParseEnvelope(data []byte) (Envelope, error) {
	if len(data) == 0 {
		return Envelope{}, invalid("event payload is empty")
	}
	if len(data) > MaxEventBytes {
		return Envelope{}, invalid(fmt.Sprintf("event exceeds %d bytes", MaxEventBytes))
	}
	var envelope Envelope
	if err := json.Unmarshal(data, &envelope); err != nil {
		return Envelope{}, invalid("event is not valid JSON")
	}
	if err := envelope.Validate(); err != nil {
		return Envelope{}, err
	}
	return envelope, nil
}

// Validate 校验信封必填字段与枚举。
func (e Envelope) Validate() error {
	major := strings.SplitN(e.SchemaVersion, ".", 2)[0]
	if major != strings.SplitN(SchemaVersion, ".", 2)[0] {
		return invalid("unsupported schema_version")
	}
	if strings.TrimSpace(e.EventID) == "" {
		return invalid("event_id is required")
	}
	if strings.TrimSpace(e.ChannelAccountID) == "" {
		return invalid("channel_account_id is required")
	}
	if strings.TrimSpace(e.Source) == "" {
		return invalid("source is required")
	}
	if strings.TrimSpace(e.DedupKey) == "" {
		return invalid("dedup_key is required")
	}
	if strings.TrimSpace(e.ReceivedAt) == "" {
		return invalid("received_at is required")
	}
	if _, err := time.Parse(time.RFC3339, e.ReceivedAt); err != nil {
		return invalid("received_at must be RFC3339 UTC")
	}
	if len(e.Payload) == 0 || string(e.Payload) == "null" {
		return invalid("payload is required")
	}
	if len(e.Payload) > MaxPayloadBytes {
		return invalid(fmt.Sprintf("payload exceeds %d bytes", MaxPayloadBytes))
	}
	if !IsKnownEventType(e.EventType) {
		return invalid("unknown event_type")
	}
	if e.MessageEvent() {
		if e.ExternalUserID == nil || strings.TrimSpace(*e.ExternalUserID) == "" {
			return invalid("external_user_id is required for message events")
		}
		if e.ExternalMessageID == nil || strings.TrimSpace(*e.ExternalMessageID) == "" {
			return invalid("external_message_id is required for message events")
		}
	}
	return nil
}

// Text 返回 message.text 事件的正文。
// Quote 返回引用回复里被引用消息的摘要；非引用消息返回空串。
func (e Envelope) Quote() string {
	var payload struct {
		Quote string `json:"quote"`
	}
	if err := json.Unmarshal(e.Payload, &payload); err != nil {
		return ""
	}
	return strings.TrimSpace(payload.Quote)
}

func (e Envelope) Text() (string, error) {
	if e.EventType != EventMessageText {
		return "", invalid("event is not a text message")
	}
	var payload struct {
		Text string `json:"text"`
	}
	if err := json.Unmarshal(e.Payload, &payload); err != nil {
		return "", invalid("message.text payload is not valid JSON")
	}
	text := strings.TrimSpace(payload.Text)
	if text == "" {
		return "", invalid("message.text payload has empty text")
	}
	if !utf8.ValidString(text) {
		return "", invalid("message.text payload is not valid UTF-8")
	}
	return text, nil
}

// Segment 是回复的一段文本。
type Segment struct {
	Text string `json:"text"`
}

// Reply 是 Relay 交给适配器执行的一次出站投递（docs/channel-contract.md 6.1）。
type Reply struct {
	RequestID        string `json:"request_id"`
	To               string `json:"to"`
	ReplyToMessageID string `json:"reply_to_message_id"`
	// ConversationRef 是适配器侧的路由引用（iLink 为 context_token）：
	// 从入站事件原样带回，适配器发送时使用；不保证人类可读，也不写入日志正文。
	ConversationRef string    `json:"conversation_ref,omitempty"`
	Format          string    `json:"format"`
	Segments        []Segment `json:"segments"`
	Fallback        *Segment  `json:"fallback"`
}

// Validate 校验回复请求的形状与上限。
func (r Reply) Validate() error {
	if strings.TrimSpace(r.To) == "" {
		return invalid("reply.to is required")
	}
	if strings.TrimSpace(r.ReplyToMessageID) == "" {
		return invalid("reply.reply_to_message_id is required")
	}
	switch r.Format {
	case FormatText:
	case FormatMarkdown:
		if r.Fallback == nil || strings.TrimSpace(r.Fallback.Text) == "" {
			return invalid("markdown reply requires a text fallback")
		}
	default:
		return invalid("reply.format must be text or markdown")
	}
	if len(r.Segments) == 0 {
		return invalid("reply.segments must not be empty")
	}
	if len(r.Segments) > MaxSegments {
		return invalid(fmt.Sprintf("reply has more than %d segments", MaxSegments))
	}
	for _, segment := range r.Segments {
		if strings.TrimSpace(segment.Text) == "" {
			return invalid("reply segment must not be empty")
		}
		if utf8.RuneCountInString(segment.Text) > MaxSegmentRunes {
			return invalid(fmt.Sprintf("reply segment exceeds %d characters", MaxSegmentRunes))
		}
	}
	return nil
}

// Result 是一次投递的真实结果（docs/channel-contract.md 6.2）。
type Result struct {
	Result            Outcome `json:"result"`
	ChannelMessageID  *string `json:"channel_message_id,omitempty"`
	ErrorCode         *string `json:"error_code,omitempty"`
	RetryAfterSeconds *int    `json:"retry_after_seconds,omitempty"`
	DeliveredSegments int     `json:"delivered_segments"`
	FallbackUsed      bool    `json:"fallback_used"`
}

// Sent 构造成功结果。
func Sent(channelMessageID string) Result {
	var id *string
	if channelMessageID != "" {
		id = &channelMessageID
	}
	return Result{Result: OutcomeSent, ChannelMessageID: id}
}

// Failed 构造确定失败结果。
func Failed(code string, delivered int) Result {
	return Result{Result: OutcomeFailed, ErrorCode: &code, DeliveredSegments: delivered}
}

// RetryAfter 返回结果里的 Retry-After；没有时返回 0。
func (r Result) RetryAfter() time.Duration {
	if r.RetryAfterSeconds == nil || *r.RetryAfterSeconds <= 0 {
		return 0
	}
	return time.Duration(*r.RetryAfterSeconds) * time.Second
}

// ErrorCodeOf 返回结果里的错误码；没有时返回空字符串。
func (r Result) ErrorCodeOf() string {
	if r.ErrorCode == nil {
		return ""
	}
	return *r.ErrorCode
}

// Handler 接收一个已校验的事件。实现方不得 panic；Bridge 会隔离 panic。
type Handler func(envelope Envelope)

// Adapter 是通道适配器的最小接口。
//
// Run 阻塞运行直到 ctx 取消（优雅停止返回 nil）；每收到一个事件调用 handler，
// 且必须保证同一会话的事件顺序。Send 必须返回真实结果：没有通道确认时不得填 sent。
type Adapter interface {
	// Name 返回实现标识，写入日志与审计（如 ilink-sdk@x.y.z）。
	Name() string
	// Run 运行适配器并持续投递入站事件；ctx 取消时优雅停止并返回 nil。
	Run(ctx context.Context, handler Handler) error
	// Send 投递一次回复；返回真实结果，网络失败用 Result 表达而不是 error。
	Send(ctx context.Context, reply Reply) (Result, error)
}

// invalid 构造 CHANNEL_MESSAGE_INVALID 错误。
func invalid(reason string) *Error {
	return &Error{Code: CodeMessageInvalid, Message: reason}
}

// ErrClosed 表示适配器已停止。
var ErrClosed = errors.New("channel: adapter closed")
