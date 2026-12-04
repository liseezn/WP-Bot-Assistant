package relay

import "testing"

func TestInboundMessageType(t *testing.T) {
	cases := map[string]string{
		"message.image": "image",
		"message.voice": "voice",
		"message.file":  "file",
		"message.text":  "text",
	}
	for input, want := range cases {
		if got := inboundMessageType(input); got != want {
			t.Fatalf("inboundMessageType(%q) = %q, want %q", input, got, want)
		}
	}
}

func TestExtractFirstJSONObject(t *testing.T) {
	if got := extractFirstJSONObject("```json\n{\"reply\":\"hi\"}\n```"); got != `{"reply":"hi"}` {
		t.Fatalf("fenced = %q", got)
	}
	if got := extractFirstJSONObject(`前言 {"a":{"b":"}"}} 后记`); got != `{"a":{"b":"}"}}` {
		t.Fatalf("nested = %q", got)
	}
	if got := extractFirstJSONObject("没有 JSON"); got != "" {
		t.Fatalf("plain = %q", got)
	}
}
