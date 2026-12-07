package relay

import (
	"regexp"
	"strings"
)

var (
	quoteBracketPattern = regexp.MustCompile(`(?s)^\s*[\[【]引用[:：]\s*(.+?)[\]】]\s*(.*)$`)
	quoteTagPattern     = regexp.MustCompile(`(?s)^\s*\[引用\](.+?)\[/引用\]\s*(.*)$`)
	quoteReplyPattern   = regexp.MustCompile(`(?s)^\s*\[Replying to[:\s]*(.+?)\]\s*(.*)$`)
	quoteLinePattern    = regexp.MustCompile(`(?s)^\s*(?:>\s*引用[:：]?\s*(.+?))\n(.*)$`)
	// 微信客户端常见：引用内容用「」包起来，或引用段与回复段之间用分隔线。
	quoteCornerPattern = regexp.MustCompile(`(?s)^\s*[「『](.+?)[」』]\s*\n?\s*(.*)$`)
	quoteSepPattern    = regexp.MustCompile(`(?s)^\s*(.+?)\n\s*(?:-{3,}|—{2,}|_{3,})\s*\n(.*)$`)
)

// extractQuoteFromText 解析上游（渠道适配器）嵌进正文的引用标记。
//
// 有些微信适配器把被引用内容拼进消息正文而不是单独字段，形如：
//
//	[引用：原片段] 主消息
//	> 引用：原片段\n主消息
//	「原片段」主消息
//	原片段\n——\n主消息
//
// 返回 (引用内容, 去掉引用后的正文)。
func extractQuoteFromText(text string) (string, string) {
	text = strings.TrimSpace(text)
	if text == "" {
		return "", ""
	}
	for _, pattern := range []*regexp.Regexp{
		quoteBracketPattern, quoteTagPattern, quoteReplyPattern, quoteLinePattern,
		quoteCornerPattern, quoteSepPattern,
	} {
		if match := pattern.FindStringSubmatch(text); match != nil {
			quote := strings.TrimSpace(match[1])
			rest := strings.TrimSpace(match[2])
			if quote != "" && rest != "" {
				return quote, rest
			}
		}
	}
	return "", text
}
