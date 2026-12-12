package channel

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/lib-x/ilink"
)

func newCaptureClient(t *testing.T, body string) *http.Client {
	t.Helper()
	capture := newRawQuoteCapture()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, body)
	}))
	t.Cleanup(server.Close)
	client := &http.Client{Transport: &captureTransport{base: http.DefaultTransport, capture: capture}}
	response, err := client.Get(server.URL + "/ilink/bot/getupdates")
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	_, _ = io.Copy(io.Discard, response.Body)
	_ = response.Body.Close()
	t.Cleanup(func() {})
	// 把 capture 放在测试的闭包里返回。
	captureClientTestCapture = capture
	return client
}

var captureClientTestCapture *rawQuoteCapture

func TestCaptureMessageLevelRefer(t *testing.T) {
	_ = newCaptureClient(t, `{"ret":0,"msgs":[{"message_id":11,"from_user_id":"u","refer_msg":{"title":"被引用的原文"},"item_list":[{"type":1,"text_item":{"text":"继续改"}}]}]}`)
	if got := captureClientTestCapture.quoteFor(11); got != "被引用的原文" {
		t.Fatalf("quote = %q (quoteFor)", got)
	}
}

func TestCaptureItemRefMsg(t *testing.T) {
	_ = newCaptureClient(t, `{"ret":0,"msgs":[{"message_id":12,"item_list":[{"type":1,"text_item":{"text":"回复"},"ref_msg":{"title":"条目引用"}}]}]}`)
	if got := captureClientTestCapture.quoteFor(12); got != "条目引用" {
		t.Fatalf("quote = %q", got)
	}
}

func TestCaptureReferXML(t *testing.T) {
	_ = newCaptureClient(t, `{"ret":0,"msgs":[{"message_id":13,"item_list":[{"type":57,"text_item":{"text":"<msg><appmsg><title>卡片标题</title><refermsg><title>引用的标题</title></refermsg></appmsg></msg>"}}]}]}`)
	if got := captureClientTestCapture.quoteFor(13); got != "引用的标题" {
		t.Fatalf("quote = %q", got)
	}
}

func TestCaptureKeepsKeys(t *testing.T) {
	_ = newCaptureClient(t, `{"ret":0,"msgs":[{"message_id":14,"from_user_id":"u","item_list":[{"type":1}]}]}`)
	keys := captureClientTestCapture.keysFor(14)
	joined := strings.Join(keys, ",")
	if !strings.Contains(joined, "item_list") || !strings.Contains(joined, "message_id") {
		t.Fatalf("keys = %v", keys)
	}
}

func TestAdapterUsesRawQuoteFallback(t *testing.T) {
	adapter := &IlinkAdapter{quotes: newRawQuoteCapture(), accountID: "default"}
	adapter.quotes.remember(15, "原始引用", "", "", []string{"message_id", "item_list"})
	msg := &ilink.Message{
		MessageID: 15, From: "u1",
		Items: []ilink.Item{{Type: ilink.ItemTypeText, Text: &ilink.TextItem{Text: "帮我发布"}}},
	}
	envelope, ok := adapter.envelopeFromMessage(msg)
	if !ok {
		t.Fatal("envelope must be built")
	}
	if envelope.Quote() != "原始引用" {
		t.Fatalf("quote = %q", envelope.Quote())
	}
}

func TestAdapterResolvesQuoteByRefID(t *testing.T) {
	// 场景：用户先发一条被引用消息（有 ID 与正文），再引用它回复。
	// 入站 ref_msg 只带被引用消息 ID，不含原文 → 用本地缓存反查。
	adapter := &IlinkAdapter{quotes: newRawQuoteCapture(), accountID: "default", recentTexts: map[string]string{}}
	first := &ilink.Message{
		MessageID: 1001, From: "u1",
		Items: []ilink.Item{{Type: ilink.ItemTypeText, Text: &ilink.TextItem{Text: "这是一篇讲缓存的文章"}}},
	}
	if _, ok := adapter.envelopeFromMessage(first); !ok {
		t.Fatal("first message must convert")
	}

	// 第二条：引用第一条，ref_msg 只有 message_item.msg_id。
	refID := "1001"
	adapter.quotes.remember(1002, "", refID, "", nil)
	second := &ilink.Message{
		MessageID: 1002, From: "u1",
		Items: []ilink.Item{{
			Type:   ilink.ItemTypeText,
			Text:   &ilink.TextItem{Text: "帮我把这篇改成正式语气"},
			RefMsg: &ilink.RefMessage{Item: &ilink.Item{MsgID: refID}},
		}},
	}
	envelope, ok := adapter.envelopeFromMessage(second)
	if !ok {
		t.Fatal("second message must convert")
	}
	if envelope.Quote() != "这是一篇讲缓存的文章" {
		t.Fatalf("quote = %q", envelope.Quote())
	}
}

func TestExtractRefMessageIDFromRaw(t *testing.T) {
	_ = newCaptureClient(t, `{"ret":0,"msgs":[{"message_id":21,"item_list":[{"type":1,"text_item":{"text":"回复"},"ref_msg":{"message_item":{"msg_id":"7536377267130550024"}}}]}]}`)
	if got := captureClientTestCapture.refIDFor(21); got != "7536377267130550024" {
		t.Fatalf("refID = %q", got)
	}
}

func TestAdapterResolvesQuoteOfBotReply(t *testing.T) {
	// 用户引用机器人上一条回复：上游不回传出站 message_id，按最近回复兜底。
	adapter := &IlinkAdapter{
		quotes: newRawQuoteCapture(), accountID: "default",
		recentTexts: map[string]string{}, lastOutbound: map[string]outboundReply{},
		lastReplyFallback: true,
	}
	adapter.rememberOutbound("u1", "文章已创建（ID 42），下一步：发布 42")
	msg := &ilink.Message{
		MessageID: 2001, From: "u1",
		Items: []ilink.Item{{
			Type:   ilink.ItemTypeText,
			Text:   &ilink.TextItem{Text: "把这篇文章发布"},
			RefMsg: &ilink.RefMessage{Item: &ilink.Item{MsgID: "999"}},
		}},
	}
	envelope, ok := adapter.envelopeFromMessage(msg)
	if !ok {
		t.Fatal("envelope must be built")
	}
	if !strings.Contains(envelope.Quote(), "文章已创建") {
		t.Fatalf("quote = %q", envelope.Quote())
	}
}

func TestAdapterDoesNotInjectQuoteWithoutRef(t *testing.T) {
	adapter := &IlinkAdapter{
		quotes: newRawQuoteCapture(), accountID: "default",
		recentTexts: map[string]string{}, lastOutbound: map[string]outboundReply{},
	}
	adapter.rememberOutbound("u1", "上一条回复")
	msg := &ilink.Message{
		MessageID: 2002, From: "u1",
		Items: []ilink.Item{{Type: ilink.ItemTypeText, Text: &ilink.TextItem{Text: "普通消息"}}},
	}
	envelope, _ := adapter.envelopeFromMessage(msg)
	if envelope.Quote() != "" {
		t.Fatalf("quote = %q, want empty", envelope.Quote())
	}
}

func TestLastReplyFallbackOffByDefault(t *testing.T) {
	adapter := &IlinkAdapter{
		quotes: newRawQuoteCapture(), accountID: "default",
		recentTexts: map[string]string{}, lastOutbound: map[string]outboundReply{},
	}
	adapter.rememberOutbound("u1", "上一条机器人回复")
	msg := &ilink.Message{
		MessageID: 2003, From: "u1",
		Items: []ilink.Item{{
			Type:   ilink.ItemTypeText,
			Text:   &ilink.TextItem{Text: "引用测试"},
			RefMsg: &ilink.RefMessage{Item: &ilink.Item{MsgID: "999"}},
		}},
	}
	envelope, _ := adapter.envelopeFromMessage(msg)
	if envelope.Quote() != "" {
		t.Fatalf("quote = %q, want empty (fallback default off)", envelope.Quote())
	}
}

func TestCaptureKeepsRefRaw(t *testing.T) {
	_ = newCaptureClient(t, `{"ret":0,"msgs":[{"message_id":31,"item_list":[{"type":1,"text_item":{"text":"回复"},"ref_msg":{"message_item":{"msg_type":49,"title":"原标题"}}}]}]}`)
	raw := captureClientTestCapture.refRawFor(31)
	if !strings.Contains(raw, "ref_msg") || !strings.Contains(raw, "原标题") {
		t.Fatalf("refRaw = %q", raw)
	}
}
