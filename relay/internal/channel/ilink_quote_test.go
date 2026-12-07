package channel

import (
	"testing"

	"github.com/lib-x/ilink"
)

func TestIlinkEventFromMessageQuote(t *testing.T) {
	msg := &ilink.Message{Items: []ilink.Item{{
		Type:   ilink.ItemTypeText,
		Text:   &ilink.TextItem{Text: "帮助"},
		RefMsg: &ilink.RefMessage{Title: "被引用的内容"},
	}}}
	event, payload, ok := ilinkEventFromMessage(msg)
	if !ok || event != EventMessageText {
		t.Fatalf("event = %q ok=%t", event, ok)
	}
	if payload["text"] != "帮助" {
		t.Fatalf("text = %v", payload["text"])
	}
	if payload["quote"] != "被引用的内容" {
		t.Fatalf("quote = %v", payload["quote"])
	}
}

func TestIlinkEventFromMessageNoQuote(t *testing.T) {
	msg := &ilink.Message{Items: []ilink.Item{{
		Type: ilink.ItemTypeText, Text: &ilink.TextItem{Text: "你好"},
	}}}
	_, payload, ok := ilinkEventFromMessage(msg)
	if !ok || payload["quote"] != nil {
		t.Fatalf("payload = %v", payload)
	}
}

func TestIlinkEventFromMessageRefOnly(t *testing.T) {
	// 只有 ref_msg、没有正文：按引用内容作为文本处理，避免整条消息被丢弃。
	msg := &ilink.Message{Items: []ilink.Item{{
		Type:   ilink.ItemTypeText,
		RefMsg: &ilink.RefMessage{Title: "被引用的原文"},
	}}}
	event, payload, ok := ilinkEventFromMessage(msg)
	if !ok || event != EventMessageText {
		t.Fatalf("event = %q ok=%t", event, ok)
	}
	if payload["text"] != "被引用的原文" || payload["quote"] != "被引用的原文" || payload["from_ref"] != true {
		t.Fatalf("payload = %v", payload)
	}
}

func TestIlinkEventUnknownCarriesDiagnostics(t *testing.T) {
	msg := &ilink.Message{Items: []ilink.Item{{Type: ilink.ItemType(57)}}}
	event, payload, ok := ilinkEventFromMessage(msg)
	if !ok || event != EventMessageUnknown {
		t.Fatalf("event = %q ok=%t", event, ok)
	}
	if payload["reason"] != "no_supported_item" || payload["item_types"] != "57" {
		t.Fatalf("payload = %v", payload)
	}
}
