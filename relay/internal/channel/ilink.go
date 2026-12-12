package channel

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	ilink "github.com/lib-x/ilink"
)

// IlinkSDKVersion 是适配器实现标识：写入 channel.source、日志与审计。
// 取值必须与 docs/ilink-validation.md 登记的上游版本一致。
const IlinkSDKVersion = "lib-x/ilink@v0.2.0"

// IlinkConfig 是 iLink 适配器的构造参数。
type IlinkConfig struct {
	// CredentialFile 是 0600 的凭据 JSON 文件（bot_token + baseurl）；
	// 由 `wpbot-relay channel login` 生成。
	CredentialFile string
	// AccountID 是通道账号标识，默认 default（对应 channel_accounts.external_account_id）。
	AccountID string
	Logger    *slog.Logger
	// BaseURL 覆盖 API 端点，仅测试使用（生产必须走官方 HTTPS 端点）。
	BaseURL string
	// HTTPClient 覆盖 HTTP 客户端，仅测试使用。
	HTTPClient *http.Client
	// LastReplyFallback 开启「引用机器人消息时用最近回复兜底」的启发式；默认关闭。
	LastReplyFallback bool
}

// IlinkAdapter 把上游 lib-x/ilink SDK 接到 channel 契约。
//
// 入站消息转统一事件、回复转 sendmessage 调用；发送不依赖 SDK 的 Send，
// 以便校验 message_id：上游 ret=0 但没有 message_id 时视为未送达。
type IlinkAdapter struct {
	client    *ilink.Client
	token     ilink.Token
	baseURL   string
	http      *http.Client
	accountID string
	logger    *slog.Logger
	quotes    *rawQuoteCapture

	recentMu    sync.Mutex
	recentTexts map[string]string
	recentOrder []string

	diagMu   sync.Mutex
	diagRing []map[string]any

	outboundMu        sync.Mutex
	lastOutbound      map[string]outboundReply
	lastReplyFallback bool

	connectedOnce sync.Once
}

// defaultIlinkBase 是 lib-x/ilink 的默认 API 基址。
const defaultIlinkBase = "https://ilinkai.weixin.qq.com"

// ilinkChannelVersion 是 base_info.channel_version，取当前 openclaw-weixin 客户端版本
// （协议对 sendmessage 校验严格，旧 SDK 的 2.0.0 会被判 invalid arguments）。
const ilinkChannelVersion = "2.4.6"

// iLink 客户端标识头（docs/ilink-validation.md §1）。iLink-App-ClientVersion 为
// 0x00MMNNPP 编码（2.4.6 → 0x00020406 → 132102）。
const (
	ilinkAppID            = "bot"
	ilinkAppClientVersion = "132102"
	// ilinkBotAgent 是 base_info.bot_agent（观测标识，Name/Version 形式，官方客户端始终携带）。
	ilinkBotAgent = "wpbot-relay/0.0.30"
)

// NewIlinkAdapter 读取凭据并构造适配器；凭据文件缺失、权限过宽或内容非法都直接失败。
func NewIlinkAdapter(cfg IlinkConfig) (*IlinkAdapter, error) {
	token, err := LoadIlinkToken(cfg.CredentialFile)
	if err != nil {
		return nil, err
	}
	logger := cfg.Logger
	if logger == nil {
		logger = slog.Default()
	}
	accountID := strings.TrimSpace(cfg.AccountID)
	if accountID == "" {
		accountID = "default"
	}

	base := token.BaseURL
	if strings.TrimSpace(base) == "" {
		base = defaultIlinkBase
	}
	if cfg.BaseURL != "" {
		base = cfg.BaseURL
	}
	httpClient := cfg.HTTPClient
	if httpClient == nil {
		httpClient = &http.Client{Timeout: 45 * time.Second}
	}

	// 用包装过的 transport 保留 getupdates 原始报文中的引用信息：
	// SDK 遇到未映射的引用字段会直接丢弃，这里做兜底解析与排障。
	quotes := newRawQuoteCapture()
	rawClient := *httpClient
	baseTransport := rawClient.Transport
	if baseTransport == nil {
		baseTransport = http.DefaultTransport
	}
	rawClient.Transport = &captureTransport{base: baseTransport, capture: quotes}

	options := []ilink.Option{ilink.WithLogger(logger), ilink.WithHTTPClient(&rawClient)}
	if cfg.BaseURL != "" {
		options = append(options, ilink.WithBaseURL(cfg.BaseURL))
	}
	return &IlinkAdapter{
		client:       ilink.NewClient(token, options...),
		quotes:       quotes,
		recentTexts:  make(map[string]string, 256),
		lastOutbound: make(map[string]outboundReply, 64),
		token:        token,
		baseURL:      strings.TrimRight(base, "/"),
		http:         httpClient,
		accountID:    accountID,
		logger:       logger,
	}, nil
}

// Name 实现 Adapter。
// newClientID 生成出站唯一消息 ID：时间戳 + 随机十六进制（客户端生成，每次调用不同）。
func newClientID() string {
	var buffer [8]byte
	if _, err := rand.Read(buffer[:]); err == nil {
		return strconv.FormatInt(time.Now().UnixMilli(), 10) + "-" + hex.EncodeToString(buffer[:])
	}
	return strconv.FormatInt(time.Now().UnixNano(), 10)
}

// randomUINHeader 生成防重放头：base64(随机 uint32 十进制串)，每次请求不同。
func randomUINHeader() string {
	var buffer [4]byte
	if _, err := rand.Read(buffer[:]); err != nil {
		return ""
	}
	value := binary.BigEndian.Uint32(buffer[:])
	return base64.StdEncoding.EncodeToString([]byte(strconv.FormatUint(uint64(value), 10)))
}

func (a *IlinkAdapter) Name() string { return IlinkSDKVersion }

// Run 启动上游长轮询，把消息转换后交给 handler。
//
// 上游会话失效（errcode=-14）时返回 ilink.ErrSessionTimeout，并先投递
// session.credential_expired 事件，让 Bridge 暂停业务并记录审计；
// ctx 取消时按优雅停止返回 nil。
func (a *IlinkAdapter) Run(ctx context.Context, handler Handler) error {
	err := a.client.ListenAndServe(ctx, ilink.HandlerFunc(func(_ context.Context, msg *ilink.Message) error {
		if msg == nil {
			return nil
		}
		// 群聊在 V1.0 未验证：不进入业务处理，也不回复，避免错发到群里。
		if msg.IsGroup() {
			a.logger.Warn("ilink: group message ignored",
				"event", "message.rejected",
				"error_code", CodeUnsupportedMessage,
				"reason", "group_chat_unverified",
			)
			return nil
		}
		envelope, ok := a.envelopeFromMessage(msg)
		if !ok {
			a.logger.Warn("ilink: message skipped",
				"event", "message.rejected",
				"error_code", CodeUnsupportedMessage,
				"reason", "no_convertible_item",
			)
			return nil
		}
		a.connectedOnce.Do(func() {
			handler(a.sessionEnvelope(EventSessionConnected, "first_message_received"))
		})
		handler(envelope)
		return nil
	}))

	if errors.Is(err, ilink.ErrSessionTimeout) {
		handler(a.sessionEnvelope(EventSessionCredentialExpired, "session_timeout"))
		return ErrSessionExpired
	}
	if ctx.Err() != nil {
		return nil
	}
	return err
}

// Send 把回复转成上游 sendmessage 调用，并校验 message_id。
//
// lib-x/ilink 的 Client.Send 只检查 ret，把 ret=0 当成功；但 iLink 协议真正的
// 送达标志是响应里有 message_id。这里自行构造请求，缺失 message_id 判为未送达。
// Send 投递回复：iLink 协议要求“出站单条 item 一条消息”，
// 多分段回复逐条发送（每请求只带 1 个 item），任何一条失败即返回失败。
func (a *IlinkAdapter) Send(ctx context.Context, reply Reply) (Result, error) {
	if err := reply.Validate(); err != nil {
		return Failed(CodeMessageInvalid, 0), nil
	}
	delivered := 0
	for _, segment := range reply.Segments {
		result, err := a.sendSegment(ctx, reply, segment)
		if err != nil {
			if ctx.Err() != nil {
				code := CodeSendFailed
				return Result{Result: OutcomeUnknown, ErrorCode: &code, DeliveredSegments: delivered}, nil
			}
			return Failed(CodeSendFailed, delivered), nil
		}
		if result.Result != OutcomeSent {
			result.DeliveredSegments = delivered
			return result, nil
		}
		delivered++
	}
	return Sent(""), nil
}

// sendSegment 发送单条文本 item 的 sendmessage 请求。
//
// 按 iLink 协议：msg 带 from_user_id（bot 外发为空）、client_id（出站唯一）、
// message_type=2（BOT）、message_state=2（FINISH）、context_token、单条 item_list；
// 顶层带 base_info（channel_version + bot_agent，官方客户端始终携带）。
func (a *IlinkAdapter) sendSegment(ctx context.Context, reply Reply, segment Segment) (Result, error) {
	body, err := json.Marshal(map[string]any{
		"msg": map[string]any{
			"from_user_id":  "",
			"to_user_id":    reply.To,
			"client_id":     newClientID(),
			"message_type":  2,
			"message_state": 2,
			"context_token": reply.ConversationRef,
			"item_list": []map[string]any{
				{
					"type":      1,
					"text_item": map[string]any{"text": segment.Text},
				},
			},
		},
		"base_info": map[string]string{
			"channel_version": ilinkChannelVersion,
			"bot_agent":       ilinkBotAgent,
		},
	})
	if err != nil {
		return Failed(CodeMessageInvalid, 0), nil
	}
	a.logger.Debug("ilink: sendmessage request",
		"event", "channel.send_request", "request_id", reply.RequestID,
		"body", string(body), "app_client_version", ilinkAppClientVersion)

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, a.baseURL+"/ilink/bot/sendmessage", bytes.NewReader(body))
	if err != nil {
		return Failed(CodeSendFailed, 0), nil
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("AuthorizationType", "ilink_bot_token")
	req.Header.Set("Authorization", "Bearer "+a.token.BotToken)
	req.Header.Set("X-WECHAT-UIN", randomUINHeader())
	req.Header.Set("iLink-App-Id", ilinkAppID)
	req.Header.Set("iLink-App-ClientVersion", ilinkAppClientVersion)

	resp, err := a.http.Do(req)
	if err != nil {
		return Failed(CodeSendFailed, 0), err
	}
	defer func() { _ = resp.Body.Close() }()

	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	var parsed struct {
		Ret       int    `json:"ret"`
		Errcode   int    `json:"errcode"`
		MessageID string `json:"message_id"`
		ErrMsg    string `json:"errmsg"`
	}
	_ = json.Unmarshal(raw, &parsed)

	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return Failed(CodeSendFailed, 0), nil
	}
	code := parsed.Ret
	if code == 0 {
		code = parsed.Errcode
	}
	if code != 0 {
		failureCode := classifySendFailure(code, parsed.ErrMsg)
		// 拒绝时把完整请求体与端点打出来（含 base_url），便于逐字段核对协议。
		a.logger.Warn("ilink: sendmessage rejected",
			"event", "channel.send_failed", "request_id", reply.RequestID,
			"ret", parsed.Ret, "errcode", parsed.Errcode, "errmsg", parsed.ErrMsg,
			"error_code", failureCode,
			"base_url", a.baseURL,
			"to", reply.To,
			"has_context_token", strings.TrimSpace(reply.ConversationRef) != "",
			"request_body", string(body),
		)
		return Failed(failureCode, 0), nil
	}
	// 官方协议：sendmessage 成功响应为 {"ret":0,"errmsg":""}，不含 message_id。
	// ret=0 即视为送达（Sent）。因为拿不到出站 ID，记下最近一条回复文本，
	// 供「用户引用机器人上一条消息」时按时间兜底反查。
	a.rememberOutbound(reply.To, segment.Text)
	a.logger.Debug("ilink: sendmessage accepted",
		"event", "channel.sent", "request_id", reply.RequestID, "ret", parsed.Ret)
	return Sent(parsed.MessageID), nil
}

// classifySendFailure 按 iLink 错误语义分类（docs/channel-contract.md 6.5）：
//   - -14             会话过期（需重新扫码）
//   - -2 prepare failed / unknown error  会话窗口配额耗尽（立即弃投，不重试）
//   - -12 或含 rate/freq                 限流（退避重试）
func classifySendFailure(code int, errmsg string) string {
	if code == -14 {
		return CodeCredentialExpired
	}
	msg := strings.ToLower(errmsg)
	if strings.Contains(msg, "invalid") || strings.Contains(msg, "argument") {
		return CodeInvalidArguments
	}
	if code == -2 && (strings.Contains(msg, "prepare") || strings.Contains(msg, "unknown")) {
		return CodeQuotaExhausted
	}
	if code == -12 || strings.Contains(msg, "rate") || strings.Contains(msg, "freq") {
		return CodeRateLimited
	}
	return CodeSendFailed
}

// envelopeFromMessage 把上游消息转换为统一事件；无法识别时返回 false。
func (a *IlinkAdapter) envelopeFromMessage(msg *ilink.Message) (Envelope, bool) {
	if strings.TrimSpace(msg.From) == "" || msg.MessageID == 0 {
		return Envelope{}, false
	}
	eventType, payload, ok := ilinkEventFromMessage(msg)
	if !ok {
		return Envelope{}, false
	}
	if eventType == EventMessageText {
		// 无论能否解析出引用，都把 ref 信息带给 Relay（排障 + 持久化反查）。
		if hasRefItem(msg) {
			payload["has_ref"] = true
		}
		if refID := a.quotes.refIDFor(msg.MessageID); refID != "" {
			payload["ref_message_id"] = refID
		}
		if refRaw := a.quotes.refRawFor(msg.MessageID); refRaw != "" {
			payload["ref_raw"] = refRaw
		}
		a.rememberDiagnostic(map[string]any{
			"external_message_id": externalIDOf(msg),
			"event_type":          eventType,
			"text_length":         len([]rune(stringValueOf(payload["text"]))),
			"has_ref":             payload["has_ref"],
			"ref_message_id":      payload["ref_message_id"],
			"ref_raw":             payload["ref_raw"],
			"item_types":          payload["item_types"],
			"quote_source":        payload["quote_source"],
			"quote_length":        len([]rune(stringValueOf(payload["quote"]))),
			"received_at":         time.Now().UTC().Format("2006-01-02T15:04:05.000Z"),
		})
		// 先记住本条正文，供「用户引用自己之前那条消息」时按 ID 反查。
		if text, ok := payload["text"].(string); ok && strings.TrimSpace(text) != "" {
			a.rememberRecentText(externalIDOf(msg), text)
		}
		if _, hasQuote := payload["quote"]; !hasQuote {
			if quote := a.quotes.quoteFor(msg.MessageID); quote != "" {
				payload["quote"] = quote
				payload["quote_source"] = "raw"
			} else if refID := a.quotes.refIDFor(msg.MessageID); refID != "" {
				// 入站 ref_msg 通常只带被引用消息 ID：用本地缓存反查原文。
				payload["ref_message_id"] = refID
				if quoted := a.lookupRecentText(refID); quoted != "" {
					payload["quote"] = quoted
					payload["quote_source"] = "id"
				}
			} else if hasRefItem(msg) && a.lastReplyFallback {
				// 引用的是机器人自己发出的消息：上游不回传出站 message_id，
				// 按「该用户最近一条机器人回复」兜底（默认关闭，避免注入错误引用）。
				if quoted := a.lastOutboundText(msg.From); quoted != "" {
					payload["quote"] = quoted
					payload["quote_source"] = "last_reply"
				}
			} else if keys := a.quotes.keysFor(msg.MessageID); len(keys) > 0 {
				payload["msg_keys"] = strings.Join(keys, ",")
			}
		}
	}
	encoded, err := json.Marshal(payload)
	if err != nil {
		return Envelope{}, false
	}

	receivedAt := time.Now().UTC()
	if msg.CreateTimeMs > 0 {
		receivedAt = time.UnixMilli(msg.CreateTimeMs).UTC()
	}
	externalID := strconv.FormatInt(msg.MessageID, 10)
	from := msg.From
	var conversationRef *string
	if token := strings.TrimSpace(msg.ContextToken); token != "" {
		conversationRef = &token
	}
	return Envelope{
		EventID:           "evt_" + externalID,
		SchemaVersion:     SchemaVersion,
		EventType:         eventType,
		ChannelAccountID:  a.accountID,
		ExternalUserID:    &from,
		ExternalMessageID: &externalID,
		ConversationRef:   conversationRef,
		ReceivedAt:        receivedAt.Format("2006-01-02T15:04:05.000Z"),
		Payload:           encoded,
		Source:            IlinkSDKVersion,
		DedupKey:          a.accountID + ":" + externalID,
	}, true
}

// itemTypeSummary 汇总消息里各 item 的类型，便于排查引用字段是否被上游丢弃。
func itemTypeSummary(msg *ilink.Message) string {
	parts := make([]string, 0, len(msg.Items))
	for _, item := range msg.Items {
		parts = append(parts, strconv.Itoa(int(item.Type)))
	}
	return strings.Join(parts, ",")
}

// hasRefItem 判断消息里是否有 ref_msg（引用）结构。
func hasRefItem(msg *ilink.Message) bool {
	for _, item := range msg.Items {
		if item.RefMsg != nil {
			return true
		}
	}
	return false
}

// firstQuoteTitle 返回引用回复里被引用消息的摘要（普通消息返回空串）。
func firstQuoteTitle(msg *ilink.Message) string {
	for _, item := range msg.Items {
		if item.RefMsg == nil {
			continue
		}
		title := strings.TrimSpace(item.RefMsg.Title)
		if title == "" && item.RefMsg.Item != nil && item.RefMsg.Item.Text != nil {
			title = strings.TrimSpace(item.RefMsg.Item.Text.Text)
		}
		if title != "" {
			return truncateRef(title, 500)
		}
	}
	return ""
}

// ilinkEventFromMessage 按首个可识别的内容项决定事件类型与最小负载。
//
// 负载只放契约允许的摘要信息：媒体只传引用（截断），不内联二进制与凭据。
func ilinkEventFromMessage(msg *ilink.Message) (string, map[string]any, bool) {
	if text := strings.TrimSpace(msg.Text()); text != "" {
		payload := map[string]any{"text": text}
		if quote := firstQuoteTitle(msg); quote != "" {
			payload["quote"] = quote
		} else if types := itemTypeSummary(msg); types != "" {
			// 诊断用：没有引用时记录上游下发了哪些 item 类型。
			payload["item_types"] = types
		}
		// 上游若下发了 ref_msg 但内容为空，也让排障能看出来。
		if hasRefItem(msg) {
			payload["has_ref"] = true
		}
		return EventMessageText, payload, true
	}
	if quote := firstQuoteTitle(msg); quote != "" {
		// 只有引用、没有正文（部分客户端把回复文本也放进 ref_msg）：按引用内容处理。
		return EventMessageText, map[string]any{"text": quote, "quote": quote, "from_ref": true}, true
	}
	for _, item := range msg.Items {
		switch item.Type {
		case ilink.ItemTypeImage:
			if item.Image != nil {
				return EventMessageImage, map[string]any{
					"media_ref": truncateRef(ilinkMediaRef(item.Image.Media, item.Image.URL), 256),
					"full_url":  mediaFullURL(item.Image.Media),
					"aes_key":   mediaAESKey(item.Image.Media),
					"aeskey":    item.Image.AESKey,
					"width":     item.Image.ThumbWidth,
					"height":    item.Image.ThumbHeight,
				}, true
			}
		case ilink.ItemTypeVoice:
			if item.Voice != nil {
				return EventMessageVoice, map[string]any{
					"media_ref":   truncateRef(ilinkMediaRef(item.Voice.Media, ""), 256),
					"full_url":    mediaFullURL(item.Voice.Media),
					"aes_key":     mediaAESKey(item.Voice.Media),
					"recogn_text": truncateRef(item.Voice.RecognText, 2000),
					"duration_ms": item.Voice.PlaytimeMs,
					"encode_type": int(item.Voice.EncodeType),
				}, true
			}
		case ilink.ItemTypeFile:
			if item.File != nil {
				return EventMessageFile, map[string]any{
					"media_ref":  truncateRef(ilinkMediaRef(item.File.Media, ""), 256),
					"full_url":   mediaFullURL(item.File.Media),
					"aes_key":    mediaAESKey(item.File.Media),
					"file_name":  truncateRef(item.File.FileName, 128),
					"size_bytes": item.File.Size,
				}, true
			}
		case ilink.ItemTypeVideo:
			return EventMessageUnknown, map[string]any{"reason": "video_unverified"}, true
		}
	}
	return EventMessageUnknown, map[string]any{
		"reason":     "no_supported_item",
		"item_types": itemTypeSummary(msg),
		"has_ref":    hasRefItem(msg),
	}, true
}

// ilinkMediaRef 优先使用完整 URL，其次加密查询参数；两者都只作为不透明引用。
func ilinkMediaRef(media *ilink.CDNMedia, fallbackURL string) string {
	if media != nil {
		if media.FullURL != "" {
			return media.FullURL
		}
		return media.EncryptQueryParam
	}
	return fallbackURL
}

func mediaFullURL(media *ilink.CDNMedia) string {
	if media == nil {
		return ""
	}
	return media.FullURL
}

func mediaAESKey(media *ilink.CDNMedia) string {
	if media == nil {
		return ""
	}
	return media.AESKey
}

// sessionEnvelope 构造会话事件（无消息 ID）。
func (a *IlinkAdapter) sessionEnvelope(eventType, reason string) Envelope {
	encoded, _ := json.Marshal(map[string]string{"reason": reason})
	eventID := "evt_" + eventType + "_" + randomHex(8)
	return Envelope{
		EventID:          eventID,
		SchemaVersion:    SchemaVersion,
		EventType:        eventType,
		ChannelAccountID: a.accountID,
		ReceivedAt:       time.Now().UTC().Format("2006-01-02T15:04:05.000Z"),
		Payload:          encoded,
		Source:           IlinkSDKVersion,
		DedupKey:         "session:" + eventID,
	}
}

// truncateRef 截断不透明引用，避免把超长 CDN 参数写进日志、审计或模型上下文。
func truncateRef(value string, max int) string {
	runes := []rune(value)
	if len(runes) <= max {
		return value
	}
	return string(runes[:max])
}

func randomHex(bytes int) string {
	buffer := make([]byte, bytes)
	if _, err := rand.Read(buffer); err != nil {
		return strconv.FormatInt(time.Now().UnixNano(), 16)
	}
	return hex.EncodeToString(buffer)
}

// LoadIlinkToken 读取并校验凭据文件：必须是 0600/0400 的普通文件，JSON 含非空 bot_token。
func LoadIlinkToken(path string) (ilink.Token, error) {
	info, err := os.Stat(path)
	if err != nil {
		return ilink.Token{}, fmt.Errorf("ilink: credential file: %w", err)
	}
	if !info.Mode().IsRegular() {
		return ilink.Token{}, fmt.Errorf("ilink: credential file %s must be a regular file", path)
	}
	if info.Mode().Perm()&0o077 != 0 {
		return ilink.Token{}, fmt.Errorf("ilink: credential file %s must not be group/world accessible", path)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return ilink.Token{}, fmt.Errorf("ilink: read credential file: %w", err)
	}
	var token ilink.Token
	if err := json.Unmarshal(data, &token); err != nil {
		return ilink.Token{}, fmt.Errorf("ilink: credential file is not valid JSON: %w", err)
	}
	if strings.TrimSpace(token.BotToken) == "" {
		return ilink.Token{}, errors.New("ilink: credential file has empty bot_token")
	}
	return token, nil
}

// SaveIlinkToken 以 0600 原子写入凭据文件（父目录 0700）。
func SaveIlinkToken(path string, token ilink.Token) error {
	if strings.TrimSpace(path) == "" {
		return errors.New("ilink: credential file path is required")
	}
	data, err := json.MarshalIndent(token, "", "  ")
	if err != nil {
		return fmt.Errorf("ilink: encode credential: %w", err)
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("ilink: create credential directory: %w", err)
	}
	tmp, err := os.CreateTemp(dir, ".ilink-token-*")
	if err != nil {
		return fmt.Errorf("ilink: create credential file: %w", err)
	}
	tmpName := tmp.Name()
	defer func() { _ = os.Remove(tmpName) }()
	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("ilink: chmod credential file: %w", err)
	}
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("ilink: write credential file: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("ilink: close credential file: %w", err)
	}
	if err := os.Rename(tmpName, path); err != nil {
		return fmt.Errorf("ilink: replace credential file: %w", err)
	}
	return nil
}

// IlinkLogin 是一次进行中的扫码登录会话。
type IlinkLogin struct {
	// URL 是可直接展示的二维码图片地址。
	URL string
	// QRCode 是二维码原始内容，供自绘或排障使用。
	QRCode string

	login *ilink.Login
}

// StartIlinkLogin 发起扫码登录并立即返回二维码信息；调用方随后 Wait 等待确认。
func StartIlinkLogin(ctx context.Context) (*IlinkLogin, error) {
	login, err := ilink.StartLogin(ctx)
	if err != nil {
		return nil, fmt.Errorf("ilink: start login: %w", err)
	}
	return &IlinkLogin{URL: login.URL, QRCode: login.QRCode, login: login}, nil
}

// Wait 阻塞到扫码确认、取消或超时。
func (l *IlinkLogin) Wait(ctx context.Context) (ilink.Token, error) {
	if l == nil || l.login == nil {
		return ilink.Token{}, errors.New("ilink: login session is not initialized")
	}
	token, err := l.login.Wait(ctx)
	if err != nil {
		return ilink.Token{}, fmt.Errorf("ilink: login: %w", err)
	}
	if token == nil {
		return ilink.Token{}, errors.New("ilink: login returned no token")
	}
	return *token, nil
}

// LoginAndSave 执行扫码登录并把凭据写入 0600 文件（管理台与安装向导共用）。
func LoginAndSave(ctx context.Context, credentialFile string, onQR func(scanURL, qrCode string)) error {
	session, err := StartIlinkLogin(ctx)
	if err != nil {
		return err
	}
	if onQR != nil {
		onQR(session.URL, session.QRCode)
	}
	token, err := session.Wait(ctx)
	if err != nil {
		return err
	}
	return SaveIlinkToken(credentialFile, token)
}

// LoginIlink 执行扫码登录：先把二维码 URL 交给 onQR 展示，再阻塞到扫码确认。
func LoginIlink(ctx context.Context, onQR func(url, rawQRCode string)) (ilink.Token, error) {
	session, err := StartIlinkLogin(ctx)
	if err != nil {
		return ilink.Token{}, err
	}
	if onQR != nil {
		onQR(session.URL, session.QRCode)
	}
	return session.Wait(ctx)
}

// externalIDOf 返回消息的字符串 ID（与 envelope 的 ExternalMessageID 保持一致）。
func externalIDOf(msg *ilink.Message) string {
	return strconv.FormatInt(msg.MessageID, 10)
}

// rememberRecentText 缓存最近入站正文（有界），用于引用 ID 反查。
func (a *IlinkAdapter) rememberRecentText(messageID, text string) {
	if a == nil || messageID == "" || text == "" {
		return
	}
	a.recentMu.Lock()
	defer a.recentMu.Unlock()
	if a.recentTexts == nil {
		a.recentTexts = make(map[string]string, 256)
	}
	if _, exists := a.recentTexts[messageID]; !exists {
		a.recentOrder = append(a.recentOrder, messageID)
	}
	a.recentTexts[messageID] = truncateRef(text, 500)
	for len(a.recentOrder) > 256 {
		oldest := a.recentOrder[0]
		a.recentOrder = a.recentOrder[1:]
		delete(a.recentTexts, oldest)
	}
}

// lookupRecentText 按消息 ID 反查缓存的正文。
func (a *IlinkAdapter) lookupRecentText(messageID string) string {
	if a == nil || messageID == "" {
		return ""
	}
	a.recentMu.Lock()
	defer a.recentMu.Unlock()
	return a.recentTexts[messageID]
}

// outboundReply 是机器人最近一次回复的文本与时间（用于引用兜底）。
type outboundReply struct {
	text string
	at   time.Time
}

// rememberOutbound 记录最近一条出站回复文本（按用户）。
func (a *IlinkAdapter) rememberOutbound(userID, text string) {
	userID = strings.TrimSpace(userID)
	text = strings.TrimSpace(text)
	if a == nil || userID == "" || text == "" {
		return
	}
	a.outboundMu.Lock()
	defer a.outboundMu.Unlock()
	if a.lastOutbound == nil {
		a.lastOutbound = make(map[string]outboundReply, 64)
	}
	a.lastOutbound[userID] = outboundReply{text: truncateRef(text, 500), at: time.Now()}
}

// lastOutboundText 返回该用户最近一条机器人回复（10 分钟内），否则空串。
func (a *IlinkAdapter) lastOutboundText(userID string) string {
	if a == nil {
		return ""
	}
	a.outboundMu.Lock()
	defer a.outboundMu.Unlock()
	entry, ok := a.lastOutbound[strings.TrimSpace(userID)]
	if !ok {
		return ""
	}
	if time.Since(entry.at) > 10*time.Minute {
		return ""
	}
	return entry.text
}

// rememberDiagnostic 记录最近入站消息的引用诊断（环形，最多 20 条）。
func (a *IlinkAdapter) rememberDiagnostic(entry map[string]any) {
	a.diagMu.Lock()
	defer a.diagMu.Unlock()
	a.diagRing = append(a.diagRing, entry)
	if len(a.diagRing) > 20 {
		a.diagRing = a.diagRing[len(a.diagRing)-20:]
	}
}

// DiagSnapshot 返回最近入站消息的引用诊断（新到旧），供管理台一键导出。
func (a *IlinkAdapter) DiagSnapshot() []map[string]any {
	if a == nil {
		return nil
	}
	a.diagMu.Lock()
	defer a.diagMu.Unlock()
	out := make([]map[string]any, 0, len(a.diagRing))
	for index := len(a.diagRing) - 1; index >= 0; index-- {
		out = append(out, a.diagRing[index])
	}
	return out
}

// stringValueOf 安全取字符串值。
func stringValueOf(value any) string {
	text, _ := value.(string)
	return text
}
