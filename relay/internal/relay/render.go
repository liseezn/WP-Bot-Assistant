package relay

import (
	"strings"
	"sync"
	"time"
)

// 回复分段约束：单段最多 500 字符、最多 5 段，避免一次回复刷屏或撑爆通道限制。
const (
	maxSegmentRunes = 500
	maxSegments     = 5
)

type limiterWindow struct {
	count int
	reset time.Time
}

// rateLimiter 是按主体计数的固定窗口限流器，仅用于本地保护，
// 不是安全边界：真正的授权仍在权限与站点能力检查里。
type rateLimiter struct {
	mu     sync.Mutex
	limit  int
	period time.Duration
	window map[int64]limiterWindow
	lastGC time.Time
}

func newRateLimiter(limit int, period time.Duration) *rateLimiter {
	if limit <= 0 {
		limit = 1
	}
	return &rateLimiter{limit: limit, period: period, window: make(map[int64]limiterWindow)}
}

// allow 判断主体在本窗口内是否还有配额，并消耗一次配额。
func (l *rateLimiter) allow(id int64, now time.Time) bool {
	l.mu.Lock()
	defer l.mu.Unlock()

	l.gc(now)
	entry, ok := l.window[id]
	if !ok || now.After(entry.reset) {
		l.window[id] = limiterWindow{count: 1, reset: now.Add(l.period)}
		return true
	}
	if entry.count >= l.limit {
		return false
	}
	entry.count++
	l.window[id] = entry
	return true
}

// setLimit 热更新每分钟配额。
func (l *rateLimiter) setLimit(limit int) {
	if limit <= 0 {
		limit = 1
	}
	l.mu.Lock()
	l.limit = limit
	l.mu.Unlock()
}

// gc 以低频方式清理过期窗口，避免长期运行时 map 无界增长。
func (l *rateLimiter) gc(now time.Time) {
	if now.Sub(l.lastGC) < l.period {
		return
	}
	l.lastGC = now
	for id, entry := range l.window {
		if now.After(entry.reset) {
			delete(l.window, id)
		}
	}
}

// splitSegments 把回复文本按空行与长度切成通道可发送的分段。
func splitSegments(text string) []string {
	text = strings.TrimSpace(text)
	if text == "" {
		return nil
	}
	paragraphs := strings.Split(text, "\n\n")
	segments := make([]string, 0, 4)
	var current strings.Builder

	flush := func() {
		if current.Len() == 0 {
			return
		}
		segments = append(segments, strings.TrimSpace(current.String()))
		current.Reset()
	}

	for _, paragraph := range paragraphs {
		paragraph = strings.TrimSpace(paragraph)
		if paragraph == "" {
			continue
		}
		if lines := []rune(paragraph); len(lines) > maxSegmentRunes {
			for _, chunk := range chunkRunes(lines, maxSegmentRunes) {
				flush()
				segments = append(segments, chunk)
			}
			continue
		}
		if current.Len() > 0 {
			current.WriteString("\n\n")
		}
		current.WriteString(paragraph)
		if current.Len() >= maxSegmentRunes/2 {
			flush()
		}
	}
	flush()

	if len(segments) > maxSegments {
		segments = segments[:maxSegments]
		segments[maxSegments-1] = truncateRunes(segments[maxSegments-1], maxSegmentRunes-20) + "\n（回复过长，已截断）"
	}
	return segments
}

func chunkRunes(text []rune, size int) []string {
	var out []string
	for start := 0; start < len(text); start += size {
		end := start + size
		if end > len(text) {
			end = len(text)
		}
		out = append(out, string(text[start:end]))
	}
	return out
}

func truncateRunes(text string, max int) string {
	runes := []rune(text)
	if len(runes) <= max {
		return text
	}
	return string(runes[:max]) + "…"
}
