package channel

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	ilink "github.com/lib-x/ilink"
)

func testIlinkLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}

// writeIlinkToken 写入 0600 的测试凭据文件。
func writeIlinkToken(t *testing.T, token string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "token.json")
	if err := SaveIlinkToken(path, ilink.Token{BotToken: token}); err != nil {
		t.Fatalf("SaveIlinkToken() error = %v", err)
	}
	return path
}

// fakeIlinkServer 是 iLink API 的最小替身：按队列回 getupdates，记录 sendmessage。
type fakeIlinkServer struct {
	mu           sync.Mutex
	authHeader   string
	authType     string
	sendBody     map[string]any
	sendCalls    int
	updatesQueue []string
	updatesCalls int
	sendStatus   int
	server       *httptest.Server
}

func newFakeIlinkServer(t *testing.T) *fakeIlinkServer {
	t.Helper()
	fake := &fakeIlinkServer{sendStatus: http.StatusOK}
	fake.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fake.mu.Lock()
		fake.authHeader = r.Header.Get("Authorization")
		fake.authType = r.Header.Get("AuthorizationType")
		fake.mu.Unlock()

		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/ilink/bot/getupdates":
			fake.mu.Lock()
			index := fake.updatesCalls
			fake.updatesCalls++
			body := ""
			if index < len(fake.updatesQueue) {
				body = fake.updatesQueue[index]
			}
			fake.mu.Unlock()
			if body == "" {
				body = `{"ret":0,"msgs":[],"get_updates_buf":"done"}`
			}
			_, _ = w.Write([]byte(body))
		case "/ilink/bot/sendmessage":
			var payload map[string]any
			_ = json.NewDecoder(r.Body).Decode(&payload)
			fake.mu.Lock()
			fake.sendBody = payload
			fake.sendCalls++
			status := fake.sendStatus
			fake.mu.Unlock()
			if status != http.StatusOK {
				w.WriteHeader(status)
				return
			}
			_, _ = w.Write([]byte(`{"ret":0,"message_id":"msg-123"}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(fake.server.Close)
	return fake
}

func (f *fakeIlinkServer) queue(body string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.updatesQueue = append(f.updatesQueue, body)
}

func (f *fakeIlinkServer) failSend(status int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.sendStatus = status
}

func (f *fakeIlinkServer) snapshot() (authHeader, authType string, sendBody map[string]any) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.authHeader, f.authType, f.sendBody
}

// textUpdate 构造一条文本消息的 getupdates 响应。
func textUpdate(messageID int64, text string) string {
	return `{"ret":0,"get_updates_buf":"cursor-1","longpolling_timeout_ms":1,"msgs":[{
		"message_id":` + strconv.FormatInt(messageID, 10) + `,
		"from_user_id":"user@im.wechat",
		"to_user_id":"bot@im.bot",
		"create_time_ms":1700000000000,
		"context_token":"ctx-token-1",
		"item_list":[{"type":1,"text_item":{"text":"` + text + `"}}]
	}]}`
}

func newTestIlinkAdapter(t *testing.T, tokenPath, baseURL string) *IlinkAdapter {
	t.Helper()
	adapter, err := NewIlinkAdapter(IlinkConfig{
		CredentialFile: tokenPath,
		BaseURL:        baseURL,
		Logger:         testIlinkLogger(),
	})
	if err != nil {
		t.Fatalf("NewIlinkAdapter() error = %v", err)
	}
	return adapter
}

func TestIlinkAdapterRunConvertsTextMessage(t *testing.T) {
	fake := newFakeIlinkServer(t)
	fake.queue(textUpdate(12345, "帮助"))
	adapter := newTestIlinkAdapter(t, writeIlinkToken(t, "test-token"), fake.server.URL)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	var events []Envelope
	done := make(chan error, 1)
	go func() {
		done <- adapter.Run(ctx, func(envelope Envelope) {
			events = append(events, envelope)
			if envelope.EventType == EventMessageText {
				cancel()
			}
		})
	}()

	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("Run() error = %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Run() did not stop")
	}

	if len(events) != 2 {
		t.Fatalf("events = %d, want session.connected + message.text", len(events))
	}
	if events[0].EventType != EventSessionConnected {
		t.Fatalf("first event = %q", events[0].EventType)
	}
	message := events[1]
	if message.EventType != EventMessageText {
		t.Fatalf("event type = %q", message.EventType)
	}
	if message.ExternalUserID == nil || *message.ExternalUserID != "user@im.wechat" {
		t.Fatalf("external user = %v", message.ExternalUserID)
	}
	if message.ExternalMessageID == nil || *message.ExternalMessageID != "12345" {
		t.Fatalf("external message = %v", message.ExternalMessageID)
	}
	if message.DedupKey != "default:12345" {
		t.Fatalf("dedup key = %q", message.DedupKey)
	}
	if message.ConversationRef == nil || *message.ConversationRef != "ctx-token-1" {
		t.Fatalf("conversation ref = %v", message.ConversationRef)
	}
	if message.Source != IlinkSDKVersion {
		t.Fatalf("source = %q", message.Source)
	}
	if _, err := time.Parse(time.RFC3339, message.ReceivedAt); err != nil {
		t.Fatalf("received_at = %q: %v", message.ReceivedAt, err)
	}
	text, err := message.Text()
	if err != nil || text != "帮助" {
		t.Fatalf("Text() = %q, %v", text, err)
	}

	authHeader, authType, _ := fake.snapshot()
	if authHeader != "Bearer test-token" || authType != "ilink_bot_token" {
		t.Fatalf("auth = %q / %q", authHeader, authType)
	}
}

func TestIlinkAdapterSend(t *testing.T) {
	fake := newFakeIlinkServer(t)
	adapter := newTestIlinkAdapter(t, writeIlinkToken(t, "test-token"), fake.server.URL)

	result, err := adapter.Send(context.Background(), Reply{
		RequestID:        "req_1",
		To:               "user@im.wechat",
		ReplyToMessageID: "12345",
		ConversationRef:  "ctx-token-1",
		Format:           FormatText,
		Segments:         []Segment{{Text: "第一段"}, {Text: "第二段"}},
	})
	if err != nil || result.Result != OutcomeSent {
		t.Fatalf("Send() = %+v, %v", result, err)
	}

	_, authType, body := fake.snapshot()
	if authType != "ilink_bot_token" {
		t.Fatalf("authType = %q", authType)
	}
	msg, ok := body["msg"].(map[string]any)
	if !ok {
		t.Fatalf("body = %v", body)
	}
	if msg["to_user_id"] != "user@im.wechat" || msg["context_token"] != "ctx-token-1" {
		t.Fatalf("msg = %v", msg)
	}
	if msg["from_user_id"] != "" {
		t.Fatalf("from_user_id = %v", msg["from_user_id"])
	}
	if cid, _ := msg["client_id"].(string); cid == "" {
		t.Fatalf("client_id missing or empty: %v", msg["client_id"])
	}
	if base, _ := body["base_info"].(map[string]any); base == nil || base["channel_version"] != "2.4.6" || base["bot_agent"] == "" {
		t.Fatalf("base_info = %v", body["base_info"])
	}
	if msg["message_type"] != float64(2) || msg["message_state"] != float64(2) {
		t.Fatalf("msg type/state = %v/%v", msg["message_type"], msg["message_state"])
	}
	// 协议要求“出站单条 item 一条消息”：两个分段应拆成两次请求，各带 1 个 item。
	fake.mu.Lock()
	calls := fake.sendCalls
	fake.mu.Unlock()
	if calls != 2 {
		t.Fatalf("sendCalls = %d, want 2", calls)
	}
	items, _ := msg["item_list"].([]any)
	if len(items) != 1 {
		t.Fatalf("items = %v, want single item", msg["item_list"])
	}
	first, _ := items[0].(map[string]any)
	text, _ := first["text_item"].(map[string]any)
	if text["text"] != "第二段" {
		t.Fatalf("item = %v, want last segment", first)
	}
}

func TestIlinkAdapterSendFailure(t *testing.T) {
	fake := newFakeIlinkServer(t)
	fake.failSend(http.StatusInternalServerError)
	adapter := newTestIlinkAdapter(t, writeIlinkToken(t, "test-token"), fake.server.URL)

	result, err := adapter.Send(context.Background(), Reply{
		RequestID:        "req_1",
		To:               "user@im.wechat",
		ReplyToMessageID: "12345",
		Format:           FormatText,
		Segments:         []Segment{{Text: "hello"}},
	})
	if err != nil {
		t.Fatalf("Send() error = %v", err)
	}
	if result.Result != OutcomeFailed || result.ErrorCodeOf() != CodeSendFailed {
		t.Fatalf("result = %+v", result)
	}
}

func TestIlinkAdapterInvalidReply(t *testing.T) {
	adapter := newTestIlinkAdapter(t, writeIlinkToken(t, "test-token"), "http://127.0.0.1:1")
	result, err := adapter.Send(context.Background(), Reply{})
	if err != nil || result.Result != OutcomeFailed || result.ErrorCodeOf() != CodeMessageInvalid {
		t.Fatalf("Send() = %+v, %v", result, err)
	}
}

func TestIlinkAdapterSessionTimeoutEmitsCredentialExpired(t *testing.T) {
	fake := newFakeIlinkServer(t)
	fake.queue(`{"ret":0,"errcode":-14}`)
	adapter := newTestIlinkAdapter(t, writeIlinkToken(t, "test-token"), fake.server.URL)

	var events []Envelope
	err := adapter.Run(context.Background(), func(envelope Envelope) {
		events = append(events, envelope)
	})
	if !errors.Is(err, ErrSessionExpired) {
		t.Fatalf("Run() error = %v, want ErrSessionExpired", err)
	}
	if len(events) != 1 || events[0].EventType != EventSessionCredentialExpired {
		t.Fatalf("events = %+v", events)
	}
}

func TestIlinkAdapterIgnoresGroupMessages(t *testing.T) {
	fake := newFakeIlinkServer(t)
	fake.queue(`{"ret":0,"get_updates_buf":"c1","msgs":[{
		"message_id":777,
		"from_user_id":"user@im.wechat",
		"group_id":"group@chatroom",
		"create_time_ms":1700000000000,
		"context_token":"ctx",
		"item_list":[{"type":1,"text_item":{"text":"群消息"}}]
	}]}`)
	fake.queue(`{"ret":0,"errcode":-14}`)
	adapter := newTestIlinkAdapter(t, writeIlinkToken(t, "test-token"), fake.server.URL)

	var events []Envelope
	_ = adapter.Run(context.Background(), func(envelope Envelope) {
		events = append(events, envelope)
	})
	for _, event := range events {
		if event.EventType == EventMessageText {
			t.Fatalf("group message must not be converted: %+v", event)
		}
	}
}

func TestIlinkEnvelopeMediaMapping(t *testing.T) {
	adapter := &IlinkAdapter{accountID: "default", logger: testIlinkLogger()}
	base := ilink.Message{
		MessageID:    99,
		From:         "user@im.wechat",
		CreateTimeMs: 1700000000000,
		ContextToken: "ctx",
	}
	cases := []struct {
		name      string
		items     []ilink.Item
		wantType  string
		wantField string
	}{
		{
			name: "image",
			items: []ilink.Item{{Type: ilink.ItemTypeImage, Image: &ilink.ImageItem{
				Media: &ilink.CDNMedia{FullURL: "https://cdn.example/img"},
			}}},
			wantType:  EventMessageImage,
			wantField: "media_ref",
		},
		{
			name: "voice",
			items: []ilink.Item{{Type: ilink.ItemTypeVoice, Voice: &ilink.VoiceItem{
				Media: &ilink.CDNMedia{EncryptQueryParam: "enc"}, PlaytimeMs: 1200,
			}}},
			wantType:  EventMessageVoice,
			wantField: "media_ref",
		},
		{
			name: "file",
			items: []ilink.Item{{Type: ilink.ItemTypeFile, File: &ilink.FileItem{
				Media: &ilink.CDNMedia{EncryptQueryParam: "enc"}, FileName: "report.pdf", Size: 1024,
			}}},
			wantType:  EventMessageFile,
			wantField: "file_name",
		},
		{
			name:     "video is unverified",
			items:    []ilink.Item{{Type: ilink.ItemTypeVideo, Video: &ilink.VideoItem{}}},
			wantType: EventMessageUnknown,
		},
		{
			name:     "empty message",
			items:    nil,
			wantType: EventMessageUnknown,
		},
	}

	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			msg := base
			msg.Items = testCase.items
			envelope, ok := adapter.envelopeFromMessage(&msg)
			if !ok {
				t.Fatal("envelopeFromMessage() = false")
			}
			if envelope.EventType != testCase.wantType {
				t.Fatalf("event type = %q, want %q", envelope.EventType, testCase.wantType)
			}
			if envelope.EventType != EventMessageText {
				var payload map[string]any
				if err := json.Unmarshal(envelope.Payload, &payload); err != nil {
					t.Fatalf("payload = %s", envelope.Payload)
				}
				if testCase.wantField != "" {
					if _, ok := payload[testCase.wantField]; !ok {
						t.Fatalf("payload missing %q: %v", testCase.wantField, payload)
					}
				}
			}
		})
	}

	if _, ok := adapter.envelopeFromMessage(&ilink.Message{From: "", MessageID: 1}); ok {
		t.Fatal("message without sender must be rejected")
	}
}

func TestIlinkCredentialFile(t *testing.T) {
	path := writeIlinkToken(t, "secret-token")
	token, err := LoadIlinkToken(path)
	if err != nil || token.BotToken != "secret-token" {
		t.Fatalf("LoadIlinkToken() = %+v, %v", token, err)
	}

	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("stat: %v", err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("permissions = %v, want 0600", info.Mode().Perm())
	}

	// 组/其他用户可读必须拒绝。
	if err := os.Chmod(path, 0o644); err != nil {
		t.Fatalf("chmod: %v", err)
	}
	if _, err := LoadIlinkToken(path); err == nil {
		t.Fatal("group/world readable credential file must be rejected")
	}

	bad := filepath.Join(t.TempDir(), "bad.json")
	if err := os.WriteFile(bad, []byte(`{"bot_token":"   "}`), 0o600); err != nil {
		t.Fatalf("write: %v", err)
	}
	if _, err := LoadIlinkToken(bad); err == nil {
		t.Fatal("empty bot_token must be rejected")
	}

	if _, err := NewIlinkAdapter(IlinkConfig{CredentialFile: filepath.Join(t.TempDir(), "missing.json")}); err == nil {
		t.Fatal("missing credential file must be rejected")
	}
}

func TestIlinkEnvelopeValidation(t *testing.T) {
	adapter := &IlinkAdapter{accountID: "default", logger: testIlinkLogger()}
	msg := ilink.Message{
		MessageID: 7, From: "user@im.wechat", CreateTimeMs: 1700000000000,
		Items: []ilink.Item{{Type: ilink.ItemTypeText, Text: &ilink.TextItem{Text: "hi"}}},
	}
	envelope, ok := adapter.envelopeFromMessage(&msg)
	if !ok {
		t.Fatal("envelopeFromMessage() = false")
	}
	if err := envelope.Validate(); err != nil {
		t.Fatalf("envelope must satisfy contract: %v", err)
	}
}

func TestClassifySendFailure(t *testing.T) {
	cases := []struct {
		code   int
		errmsg string
		want   string
	}{
		{-14, "session expired", CodeCredentialExpired},
		{-2, "prepare failed", CodeQuotaExhausted},
		{-2, "unknown error", CodeQuotaExhausted},
		{-12, "", CodeRateLimited},
		{-2, "rate limited", CodeRateLimited},
		{-2, "invalid arguments", CodeInvalidArguments},
		{-1, "something", CodeSendFailed},
	}
	for _, tc := range cases {
		if got := classifySendFailure(tc.code, tc.errmsg); got != tc.want {
			t.Fatalf("classify(%d,%q) = %q, want %q", tc.code, tc.errmsg, got, tc.want)
		}
	}
}

func TestIlinkAdapterSendQuotaExhausted(t *testing.T) {
	fake := newFakeIlinkServer(t)
	adapter := newTestIlinkAdapter(t, writeIlinkToken(t, "test-token"), fake.server.URL)
	fake.mu.Lock()
	fake.server.Config.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/ilink/bot/sendmessage" {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"ret":-2,"errmsg":"prepare failed"}`))
			return
		}
		w.WriteHeader(http.StatusNotFound)
	})
	fake.mu.Unlock()

	result, err := adapter.Send(context.Background(), Reply{
		RequestID: "req_1", To: "user@im.wechat", ReplyToMessageID: "1",
		Format: FormatText, Segments: []Segment{{Text: "hello"}},
	})
	if err != nil || result.Result != OutcomeFailed || result.ErrorCodeOf() != CodeQuotaExhausted {
		t.Fatalf("result = %+v, %v", result, err)
	}
}

func TestIlinkAdapterSendMissingMessageID(t *testing.T) {
	fake := newFakeIlinkServer(t)
	adapter := newTestIlinkAdapter(t, writeIlinkToken(t, "test-token"), fake.server.URL)

	// 覆盖默认响应，模拟 ret=0 但无 message_id。
	fake.mu.Lock()
	fake.server.Config.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/ilink/bot/sendmessage" {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"ret":0}`))
			return
		}
		w.WriteHeader(http.StatusNotFound)
	})
	fake.mu.Unlock()

	result, err := adapter.Send(context.Background(), Reply{
		RequestID: "req_1", To: "user@im.wechat", ReplyToMessageID: "1",
		Format: FormatText, Segments: []Segment{{Text: "hello"}},
	})
	if err != nil {
		t.Fatalf("Send() error = %v", err)
	}
	if result.Result != OutcomeSent {
		t.Fatalf("result = %+v, want sent (ret=0 即成功，官方响应无 message_id)", result)
	}
}

func TestIlinkAdapterSendCredentialExpired(t *testing.T) {
	fake := newFakeIlinkServer(t)
	adapter := newTestIlinkAdapter(t, writeIlinkToken(t, "test-token"), fake.server.URL)
	fake.mu.Lock()
	fake.server.Config.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/ilink/bot/sendmessage" {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"ret":-14,"errmsg":"expired"}`))
			return
		}
		w.WriteHeader(http.StatusNotFound)
	})
	fake.mu.Unlock()

	result, err := adapter.Send(context.Background(), Reply{
		RequestID: "req_1", To: "user@im.wechat", ReplyToMessageID: "1",
		Format: FormatText, Segments: []Segment{{Text: "hello"}},
	})
	if err != nil || result.Result != OutcomeFailed || result.ErrorCodeOf() != CodeCredentialExpired {
		t.Fatalf("result = %+v, %v", result, err)
	}
}

func refUpdate(messageID int64, refID string) string {
	return `{"ret":0,"get_updates_buf":"cursor-1","longpolling_timeout_ms":1,"msgs":[{
		"message_id":` + strconv.FormatInt(messageID, 10) + `,
		"from_user_id":"user@im.wechat",
		"to_user_id":"bot@im.bot",
		"create_time_ms":1700000000000,
		"context_token":"ctx-token-1",
		"item_list":[{"type":1,"text_item":{"text":"引用测试"},"ref_msg":{"message_item":{"msg_id":"` + refID + `"}}}]}]}`
}

// TestIlinkRunKeepsRawRef 验证 capture transport 在真实 SDK 轮询链路上生效：
// 引用原始结构（ref_msg）应出现在 envelope payload 里。
func TestIlinkRunKeepsRawRef(t *testing.T) {
	fake := newFakeIlinkServer(t)
	fake.queue(refUpdate(9911, "7537540251794095112"))
	adapter := newTestIlinkAdapter(t, writeIlinkToken(t, "test-token"), fake.server.URL)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var payload map[string]any
	done := make(chan error, 1)
	go func() {
		done <- adapter.Run(ctx, func(envelope Envelope) {
			if envelope.EventType == EventMessageText {
				_ = json.Unmarshal(envelope.Payload, &payload)
				cancel()
			}
		})
	}()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("Run() error = %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Run() did not stop")
	}
	if payload["has_ref"] != true {
		t.Fatalf("payload = %v", payload)
	}
	if payload["ref_message_id"] != "7537540251794095112" {
		t.Fatalf("ref_message_id = %v", payload["ref_message_id"])
	}
	if payload["ref_raw"] == nil || !strings.Contains(payload["ref_raw"].(string), "ref_msg") {
		t.Fatalf("ref_raw = %v", payload["ref_raw"])
	}
}

// TestIlinkRunLargeMessageIDRef 复现线上问题：message_id 超过 2^53 时，
// 原始报文按 ID 查引用信息必须命中（此前 float64 会抹掉末位，ref_raw 恒为 null）。
func TestIlinkRunLargeMessageIDRef(t *testing.T) {
	fake := newFakeIlinkServer(t)
	const bigMessageID = "7538626795208550664"
	fake.queue(`{"ret":0,"get_updates_buf":"cursor-1","longpolling_timeout_ms":1,"msgs":[{
		"message_id":` + bigMessageID + `,
		"from_user_id":"user@im.wechat",
		"to_user_id":"bot@im.bot",
		"create_time_ms":1700000000000,
		"context_token":"ctx-token-1",
		"item_list":[{"type":1,"text_item":{"text":"引用测试"},"ref_msg":{"title":"被引用的原文"}}]}]}`)
	adapter := newTestIlinkAdapter(t, writeIlinkToken(t, "test-token"), fake.server.URL)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var payload map[string]any
	done := make(chan error, 1)
	go func() {
		done <- adapter.Run(ctx, func(envelope Envelope) {
			if envelope.EventType == EventMessageText {
				_ = json.Unmarshal(envelope.Payload, &payload)
				cancel()
			}
		})
	}()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("Run() error = %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Run() did not stop")
	}
	if payload["quote"] != "被引用的原文" {
		t.Fatalf("quote = %v (payload=%v)", payload["quote"], payload)
	}
	if payload["ref_raw"] == nil {
		t.Fatalf("ref_raw = nil (payload=%v)", payload)
	}
}
