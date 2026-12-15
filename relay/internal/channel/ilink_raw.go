package channel

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"sync"
)

// rawQuoteCapture 保存 getupdates 原始响应里每条消息的引用候选与字段名。
//
// SDK 只把已知字段映射成结构体，遇到上游新增/变体的引用字段会丢弃；
// 这里保留原始 JSON 的引用信息，供 envelopeFromMessage 兜底使用。
type rawQuoteCapture struct {
	mu       sync.Mutex
	quotes   map[int64]string
	refIDs   map[int64]string
	refRaw   map[int64]string
	msgKeys  map[int64][]string
	maxItems int
	order    []int64
}

func newRawQuoteCapture() *rawQuoteCapture {
	return &rawQuoteCapture{
		quotes:   make(map[int64]string, 64),
		refIDs:   make(map[int64]string, 64),
		refRaw:   make(map[int64]string, 64),
		msgKeys:  make(map[int64][]string, 64),
		maxItems: 256,
	}
}

// quoteFor 返回该消息在原始报文里的引用文本（没有则空串）。
func (c *rawQuoteCapture) quoteFor(messageID int64) string {
	if c == nil {
		return ""
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.quotes[messageID]
}

// refIDFor 返回该消息 ref_msg 里被引用消息的 ID（没有则空串）。
func (c *rawQuoteCapture) refIDFor(messageID int64) string {
	if c == nil {
		return ""
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.refIDs[messageID]
}

// refRawFor 返回该消息 ref 相关的原始 JSON（截断），用于排障。
func (c *rawQuoteCapture) refRawFor(messageID int64) string {
	if c == nil {
		return ""
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.refRaw[messageID]
}

// keysFor 返回该消息在原始报文里的顶层字段名（诊断用）。
func (c *rawQuoteCapture) keysFor(messageID int64) []string {
	if c == nil {
		return nil
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.msgKeys[messageID]
}

func (c *rawQuoteCapture) remember(messageID int64, quote, refID, refRaw string, keys []string) {
	if c == nil || messageID == 0 {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.order) >= c.maxItems {
		oldest := c.order[0]
		c.order = c.order[1:]
		delete(c.quotes, oldest)
		delete(c.refIDs, oldest)
		delete(c.refRaw, oldest)
		delete(c.msgKeys, oldest)
	}
	c.order = append(c.order, messageID)
	if quote != "" {
		c.quotes[messageID] = quote
	}
	if refID != "" {
		c.refIDs[messageID] = refID
	}
	if refRaw != "" {
		c.refRaw[messageID] = refRaw
	}
	if len(keys) > 0 {
		c.msgKeys[messageID] = keys
	}
}

// captureTransport 包装 SDK 的 HTTP transport，在 getupdates 响应里提取引用信息。
type captureTransport struct {
	base    http.RoundTripper
	capture *rawQuoteCapture
}

func (t *captureTransport) RoundTrip(request *http.Request) (*http.Response, error) {
	base := t.base
	if base == nil {
		base = http.DefaultTransport
	}
	response, err := base.RoundTrip(request)
	if err != nil || response == nil || response.Body == nil {
		return response, err
	}
	if !strings.Contains(request.URL.Path, "getupdates") {
		return response, nil
	}
	body, readErr := io.ReadAll(io.LimitReader(response.Body, 8<<20))
	_ = response.Body.Close()
	if readErr != nil {
		response.Body = io.NopCloser(bytes.NewReader(nil))
		return response, nil
	}
	t.captureParse(body)
	response.Body = io.NopCloser(bytes.NewReader(body))
	return response, nil
}

// captureParse 从原始 getupdates 响应解析每条消息的引用文本与字段名。
func (t *captureTransport) captureParse(body []byte) {
	if t.capture == nil || len(body) == 0 {
		return
	}
	decoder := json.NewDecoder(bytes.NewReader(body))
	decoder.UseNumber() // 消息 ID 可能超过 2^53，按字符串保留避免精度丢失。
	var root map[string]any
	if err := decoder.Decode(&root); err != nil {
		return
	}
	msgs, ok := root["msgs"].([]any)
	if !ok {
		return
	}
	for _, raw := range msgs {
		message, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		messageID := int64(numberField(message["message_id"]))
		if messageID == 0 {
			continue
		}
		refID := extractRefMessageID(message)
		refRaw := extractRefRaw(message)
		keys := make([]string, 0, len(message))
		for key := range message {
			keys = append(keys, key)
		}
		t.capture.remember(messageID, extractRawQuote(message), refID, refRaw, keys)
	}
}

// extractRefMessageID 从 ref_msg 里取被引用消息的 ID（通常只有 ID，没有原文）。
func extractRefMessageID(message map[string]any) string {
	items, ok := message["item_list"].([]any)
	if !ok {
		return ""
	}
	for _, raw := range items {
		item, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		ref, ok := item["ref_msg"].(map[string]any)
		if !ok {
			continue
		}
		if id := idField(ref["msg_id"]); id != "" {
			return id
		}
		if sub, ok := ref["message_item"].(map[string]any); ok {
			if id := idField(sub["msg_id"]); id != "" {
				return id
			}
		}
	}
	for key, value := range message {
		lower := strings.ToLower(key)
		if !strings.Contains(lower, "ref") && !strings.Contains(lower, "quot") {
			continue
		}
		if ref, ok := value.(map[string]any); ok {
			if id := idField(ref["msg_id"]); id != "" {
				return id
			}
			if sub, ok := ref["message_item"].(map[string]any); ok {
				if id := idField(sub["msg_id"]); id != "" {
					return id
				}
			}
		}
	}
	return ""
}

// idField 把 JSON 里的 ID 统一成字符串（json.Number 保留原始数字）。
func idField(value any) string {
	switch typed := value.(type) {
	case string:
		return strings.TrimSpace(typed)
	case json.Number:
		return typed.String()
	case float64:
		return strconv.FormatFloat(typed, 'f', -1, 64)
	default:
		return ""
	}
}

// extractRawQuote 在一条原始消息里查找引用文本。
func extractRawQuote(message map[string]any) string {
	// 1) 消息级引用字段（refer / ref / quote / refer_msg ...）。
	for key, value := range message {
		lower := strings.ToLower(key)
		if !strings.Contains(lower, "ref") && !strings.Contains(lower, "quot") && !strings.Contains(lower, "refer") {
			continue
		}
		if quote := quoteFromValue(value); quote != "" {
			return quote
		}
	}
	// 2) item 里的 ref_msg（SDK 已解析时无需兜底，这里兜底未映射的结构）。
	items, ok := message["item_list"].([]any)
	if !ok {
		return ""
	}
	for _, raw := range items {
		item, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		for key, value := range item {
			lower := strings.ToLower(key)
			if !strings.Contains(lower, "ref") && !strings.Contains(lower, "quot") {
				continue
			}
			if quote := quoteFromValue(value); quote != "" {
				return quote
			}
		}
		// 3) 微信卡片/引用 XML：<refermsg><title>..</title>..</refermsg>
		if text, ok := item["text_item"].(map[string]any); ok {
			if raw, ok := text["text"].(string); ok && strings.Contains(raw, "refermsg") {
				if quote := quoteFromReferXML(raw); quote != "" {
					return quote
				}
			}
		}
	}
	return ""
}

// quoteFromValue 从引用对象里取可读文本。
func quoteFromValue(value any) string {
	switch typed := value.(type) {
	case string:
		text := strings.TrimSpace(typed)
		if strings.Contains(text, "refermsg") {
			return quoteFromReferXML(text)
		}
		return truncateRef(text, 500)
	case map[string]any:
		for _, key := range []string{"title", "text", "content", "msg", "display_name"} {
			if inner, ok := typed[key]; ok {
				if quote := quoteFromValue(inner); quote != "" {
					return quote
				}
			}
		}
		for _, inner := range typed {
			if quote := quoteFromValue(inner); quote != "" {
				return quote
			}
		}
	case []any:
		for _, inner := range typed {
			if quote := quoteFromValue(inner); quote != "" {
				return quote
			}
		}
	}
	return ""
}

var (
	referBlockPattern = regexp.MustCompile(`(?s)<refermsg>(.*?)</refermsg>`)
	referTitlePattern = regexp.MustCompile(`(?s)<title>\s*(?:<!\[CDATA\[)?(.*?)(?:\]\]>)?\s*</title>`)
)

// quoteFromReferXML 从微信卡片 XML 里提取被引用标题。
func quoteFromReferXML(raw string) string {
	// 只取 <refermsg> 里的 title：卡片本身也有 <title>（卡片标题），不能混用。
	if block := referBlockPattern.FindStringSubmatch(raw); block != nil {
		raw = block[1]
	}
	match := referTitlePattern.FindStringSubmatch(raw)
	if match == nil || len(match) < 2 {
		return ""
	}
	title := strings.TrimSpace(match[1])
	if title == "" {
		return ""
	}
	return truncateRef(title, 500)
}

// numberField 读取原始 JSON 里的数字字段。
func numberField(value any) int64 {
	switch typed := value.(type) {
	case json.Number:
		// 必须用 Int64：消息 ID 常超过 2^53，转 float64 会丢末位，导致按 ID 取不到引用信息。
		if parsed, err := typed.Int64(); err == nil {
			return parsed
		}
		if parsed, err := typed.Float64(); err == nil {
			return int64(parsed)
		}
		return 0
	case float64:
		return int64(typed)
	case string:
		parsed, _ := strconv.ParseInt(typed, 10, 64)
		return parsed
	default:
		return 0
	}
}

// extractRefRaw 返回消息里 ref 相关结构的原始 JSON（截断 800 字符），用于排障。
func extractRefRaw(message map[string]any) string {
	var found any
	for key, value := range message {
		lower := strings.ToLower(key)
		if strings.Contains(lower, "ref") || strings.Contains(lower, "quot") {
			found = map[string]any{key: value}
			break
		}
	}
	if found == nil {
		items, ok := message["item_list"].([]any)
		if !ok {
			return ""
		}
		for _, raw := range items {
			item, ok := raw.(map[string]any)
			if !ok {
				continue
			}
			for key, value := range item {
				lower := strings.ToLower(key)
				if strings.Contains(lower, "ref") || strings.Contains(lower, "quot") {
					found = map[string]any{"item." + key: value}
					break
				}
			}
			if found != nil {
				break
			}
		}
	}
	if found == nil {
		return ""
	}
	encoded, err := json.Marshal(found)
	if err != nil {
		return ""
	}
	return truncateRef(string(encoded), 800)
}
