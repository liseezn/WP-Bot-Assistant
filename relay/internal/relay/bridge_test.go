package relay

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/liseezn/wp-bot-assistant/relay/internal/channel"
	"github.com/liseezn/wp-bot-assistant/relay/internal/store"
)

type bridgeFixture struct {
	*fixture
	adapter *channel.Fake
	bridge  *Bridge
}

// newBridgeFixture 启动一个带 Fake 通道适配器的桥接器。
func newBridgeFixture(t *testing.T, sender *channel.Sender) *bridgeFixture {
	t.Helper()
	f := newFixture(t)
	adapter := channel.NewFake()
	bridge, err := NewBridge(BridgeOptions{
		Processor: f.processor,
		Adapter:   adapter,
		Sender:    sender,
		Logger:    discardLogger(),
	})
	if err != nil {
		t.Fatalf("NewBridge() error = %v", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		_ = bridge.Run(ctx)
		close(done)
	}()

	deadline := time.Now().Add(2 * time.Second)
	for !adapter.Running() && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	if !adapter.Running() {
		cancel()
		t.Fatal("fake adapter did not start")
	}
	t.Cleanup(func() {
		cancel()
		<-done
	})
	return &bridgeFixture{fixture: f, adapter: adapter, bridge: bridge}
}

// textEvent 构造一个通过契约校验的文本消息事件。
func textEvent(t *testing.T, messageID, text string) channel.Envelope {
	t.Helper()
	payload, err := json.Marshal(map[string]string{"text": text})
	if err != nil {
		t.Fatalf("marshal payload: %v", err)
	}
	user := "wx_user_1"
	message := messageID
	conversation := "ctx-token-1"
	return channel.Envelope{
		EventID:           "evt_" + messageID,
		SchemaVersion:     channel.SchemaVersion,
		EventType:         channel.EventMessageText,
		ChannelAccountID:  ChannelAccountDefault,
		ExternalUserID:    &user,
		ExternalMessageID: &message,
		ReceivedAt:        "2026-11-29T09:00:00.000Z",
		Payload:           payload,
		ConversationRef:   &conversation,
		Source:            "fake@test",
		DedupKey:          ChannelAccountDefault + ":" + messageID,
	}
}

// sessionEvent 构造一个会话事件。
func sessionEvent(t *testing.T, eventType string) channel.Envelope {
	t.Helper()
	payload, err := json.Marshal(map[string]string{"reason": "test"})
	if err != nil {
		t.Fatalf("marshal payload: %v", err)
	}
	return channel.Envelope{
		EventID:          "evt_" + eventType,
		SchemaVersion:    channel.SchemaVersion,
		EventType:        eventType,
		ChannelAccountID: ChannelAccountDefault,
		ReceivedAt:       "2026-11-29T09:00:00.000Z",
		Payload:          payload,
		Source:           "fake@test",
		DedupKey:         "session:" + eventType,
	}
}

func TestBridgeTextMessageReplies(t *testing.T) {
	b := newBridgeFixture(t, nil)
	if !b.adapter.Emit(textEvent(t, "msg_1", "帮助")) {
		t.Fatal("Emit() = false")
	}

	sent := b.adapter.Sent()
	if len(sent) != 1 {
		t.Fatalf("sent = %d, want 1", len(sent))
	}
	reply := sent[0]
	if reply.To != "wx_user_1" || reply.ReplyToMessageID != "msg_1" || reply.Format != channel.FormatText {
		t.Fatalf("reply = %+v", reply)
	}
	if reply.ConversationRef != "ctx-token-1" {
		t.Fatalf("conversation ref = %q, want passthrough", reply.ConversationRef)
	}
	if !strings.HasPrefix(reply.RequestID, "req_") {
		t.Fatalf("request id = %q", reply.RequestID)
	}
	joined := ""
	for _, segment := range reply.Segments {
		joined += segment.Text
	}
	if !strings.Contains(joined, "支持的命令") {
		t.Fatalf("reply text = %q", joined)
	}
	if b.fake.calls != 0 {
		t.Fatalf("WordPress calls = %d, want 0", b.fake.calls)
	}
}

func TestBridgeDuplicateMessage(t *testing.T) {
	b := newBridgeFixture(t, nil)

	first := textEvent(t, "msg_dup", "帮助")
	first.EventID = "evt_first"
	if !b.adapter.Emit(first) {
		t.Fatal("Emit() = false")
	}
	second := textEvent(t, "msg_dup", "帮助")
	second.EventID = "evt_second"
	if !b.adapter.Emit(second) {
		t.Fatal("Emit() = false")
	}

	sent := b.adapter.Sent()
	if len(sent) != 2 {
		t.Fatalf("sent = %d, want 2", len(sent))
	}
	secondText := ""
	for _, segment := range sent[1].Segments {
		secondText += segment.Text
	}
	if !strings.Contains(secondText, "重复消息") {
		t.Fatalf("second reply = %q, want dedup notice", secondText)
	}
}

func TestBridgeUnsupportedMessage(t *testing.T) {
	b := newBridgeFixture(t, nil)

	payload, _ := json.Marshal(map[string]string{"media_ref": "media_1"})
	user, message := "wx_user_1", "msg_image"
	envelope := channel.Envelope{
		EventID:           "evt_image",
		SchemaVersion:     channel.SchemaVersion,
		EventType:         channel.EventMessageUnknown,
		ChannelAccountID:  ChannelAccountDefault,
		ExternalUserID:    &user,
		ExternalMessageID: &message,
		ReceivedAt:        "2026-11-29T09:00:00.000Z",
		Payload:           payload,
		Source:            "fake@test",
		DedupKey:          "default:msg_image",
	}
	if !b.adapter.Emit(envelope) {
		t.Fatal("Emit() = false")
	}

	sent := b.adapter.Sent()
	if len(sent) != 1 {
		t.Fatalf("sent = %d, want 1", len(sent))
	}
	if !strings.Contains(sent[0].Segments[0].Text, "暂不支持") {
		t.Fatalf("notice = %q", sent[0].Segments[0].Text)
	}
	if b.fake.calls != 0 {
		t.Fatalf("WordPress calls = %d, want 0", b.fake.calls)
	}
	if countAudit(t, b.store, "message.rejected", store.AuditResultDenied) != 1 {
		t.Fatal("expected message.rejected audit event")
	}
}

func TestBridgeCredentialExpiredPauses(t *testing.T) {
	b := newBridgeFixture(t, nil)

	if !b.adapter.Emit(sessionEvent(t, channel.EventSessionCredentialExpired)) {
		t.Fatal("Emit() = false")
	}
	if !b.bridge.pausedState() {
		t.Fatal("bridge must pause after credential expiry")
	}
	if countAudit(t, b.store, "session.credential_expired", store.AuditResultFailure) != 1 {
		t.Fatal("expected session.credential_expired audit event")
	}

	if !b.adapter.Emit(textEvent(t, "msg_paused", "帮助")) {
		t.Fatal("Emit() = false")
	}
	paused := b.adapter.Sent()
	if len(paused) != 1 || !strings.Contains(paused[0].Segments[0].Text, "重新授权") {
		t.Fatalf("paused reply = %+v", paused)
	}
	if b.fake.calls != 0 {
		t.Fatalf("paused bridge must not call WordPress, calls = %d", b.fake.calls)
	}

	// 重新连接后恢复业务处理。
	if !b.adapter.Emit(sessionEvent(t, channel.EventSessionConnected)) {
		t.Fatal("Emit() = false")
	}
	if b.bridge.pausedState() {
		t.Fatal("bridge must resume after session.connected")
	}
	if !b.adapter.Emit(textEvent(t, "msg_resumed", "帮助")) {
		t.Fatal("Emit() = false")
	}
	if len(b.adapter.Sent()) != 2 {
		t.Fatalf("sent = %d, want 2", len(b.adapter.Sent()))
	}
}

func TestBridgeRejectsForeignAccount(t *testing.T) {
	b := newBridgeFixture(t, nil)

	envelope := textEvent(t, "msg_foreign", "帮助")
	envelope.ChannelAccountID = "other_account"
	if !b.adapter.Emit(envelope) {
		t.Fatal("Emit() = false")
	}
	if len(b.adapter.Sent()) != 0 {
		t.Fatal("foreign account events must not produce replies")
	}
	if countAudit(t, b.store, "message.rejected", store.AuditResultDenied) != 1 {
		t.Fatal("expected message.rejected audit event")
	}
}

func TestBridgeRejectsUnknownEventType(t *testing.T) {
	b := newBridgeFixture(t, nil)

	envelope := sessionEvent(t, "message.video")
	if !b.adapter.Emit(envelope) {
		t.Fatal("Emit() = false")
	}
	if len(b.adapter.Sent()) != 0 {
		t.Fatal("unknown event type must not produce replies")
	}
	if countAudit(t, b.store, "message.rejected", store.AuditResultDenied) != 1 {
		t.Fatal("expected message.rejected audit event")
	}
}

func TestBridgeSendFailureIsAudited(t *testing.T) {
	f := newFixture(t)
	adapter := channel.NewFake()
	adapter.Script(channel.Failed(channel.CodeSendFailed, 0), channel.Failed(channel.CodeSendFailed, 0),
		channel.Failed(channel.CodeSendFailed, 0), channel.Failed(channel.CodeSendFailed, 0),
		channel.Failed(channel.CodeSendFailed, 0))
	sender := channel.NewSender(channel.SenderOptions{
		Adapter: adapter,
		Logger:  discardLogger(),
		Sleep:   func(context.Context, time.Duration) error { return nil },
	})
	bridge, err := NewBridge(BridgeOptions{
		Processor: f.processor,
		Adapter:   adapter,
		Sender:    sender,
		Logger:    discardLogger(),
	})
	if err != nil {
		t.Fatalf("NewBridge() error = %v", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		_ = bridge.Run(ctx)
		close(done)
	}()
	defer func() {
		cancel()
		<-done
	}()

	deadline := time.Now().Add(2 * time.Second)
	for !adapter.Running() && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	if !adapter.Emit(textEvent(t, "msg_fail", "帮助")) {
		t.Fatal("Emit() = false")
	}

	if len(adapter.Sent()) != senderAttempts() {
		t.Fatalf("sent = %d, want %d attempts", len(adapter.Sent()), senderAttempts())
	}
	if countAudit(t, f.store, "channel.send_failed", store.AuditResultFailure) != 1 {
		t.Fatal("expected channel.send_failed audit event")
	}
}

// senderAttempts 是默认发送器的最大尝试次数（与 channel.Sender 默认值一致）。
func senderAttempts() int { return 5 }
