package relay

import "testing"

func TestExtractQuoteFromText(t *testing.T) {
	cases := []struct {
		name  string
		input string
		quote string
		text  string
	}{
		{"bracket", "[引用：被引用的句子] 帮我看看", "被引用的句子", "帮我看看"},
		{"tag", "[引用]引用内容[/引用] 主消息", "引用内容", "主消息"},
		{"line", "> 引用：引用片段\n主消息", "引用片段", "主消息"},
		{"reply", "[Replying to: original] my reply", "original", "my reply"},
		{"none", "普通消息", "", "普通消息"},
	}
	for _, tc := range cases {
		quote, text := extractQuoteFromText(tc.input)
		if quote != tc.quote || text != tc.text {
			t.Fatalf("%s: got (%q, %q), want (%q, %q)", tc.name, quote, text, tc.quote, tc.text)
		}
	}
}
