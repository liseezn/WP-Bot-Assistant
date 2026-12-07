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

func TestExtractQuoteFromCornerBrackets(t *testing.T) {
	quote, rest := extractQuoteFromText("「这是被引用的内容」\n把这篇发布")
	if quote != "这是被引用的内容" || rest != "把这篇发布" {
		t.Fatalf("quote=%q rest=%q", quote, rest)
	}
}

func TestExtractQuoteFromSeparatorLine(t *testing.T) {
	quote, rest := extractQuoteFromText("引用的一段内容\n——\n帮我改成正式一点的语气")
	if quote != "引用的一段内容" || rest != "帮我改成正式一点的语气" {
		t.Fatalf("quote=%q rest=%q", quote, rest)
	}
}

func TestExtractQuoteKeepsPlainText(t *testing.T) {
	quote, rest := extractQuoteFromText("你好")
	if quote != "" || rest != "你好" {
		t.Fatalf("quote=%q rest=%q", quote, rest)
	}
}
