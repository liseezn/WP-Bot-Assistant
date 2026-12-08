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
	adapter.quotes.remember(15, "原始引用", []string{"message_id", "item_list"})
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
