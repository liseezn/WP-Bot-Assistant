// Package logring 在内存里保留最近 N 条日志，供管理台「日志」标签页查看。
package logring

import (
	"context"
	"log/slog"
	"sync"
	"time"
)

// Entry 是一条可展示的日志。
type Entry struct {
	Ts      string            `json:"ts"`
	Level   string            `json:"level"`
	Message string            `json:"message"`
	Fields  map[string]string `json:"fields,omitempty"`
}

var ring = struct {
	sync.Mutex
	buf []Entry
	cap int
}{cap: 500}

// Wrap 返回一个在写入下游 handler 的同时把日志追加到内存环形缓冲区的 handler。
func Wrap(next slog.Handler, capacity int) slog.Handler {
	if capacity <= 0 {
		capacity = 500
	}
	ring.Lock()
	ring.cap = capacity
	ring.Unlock()
	return &captureHandler{next: next}
}

// Recent 返回最近日志（倒序，最新在前）。
func Recent(limit int) []Entry {
	if limit <= 0 || limit > 500 {
		limit = 200
	}
	ring.Lock()
	defer ring.Unlock()
	out := make([]Entry, 0, limit)
	for i := len(ring.buf) - 1; i >= 0 && len(out) < limit; i-- {
		out = append(out, ring.buf[i])
	}
	return out
}

// excludedAttrs 是每行都重复的进程级属性，不进入单条展示字段。
var excludedAttrs = map[string]bool{
	"service": true, "env": true, "version": true,
}

type captureHandler struct {
	next slog.Handler
}

func (h *captureHandler) Enabled(ctx context.Context, level slog.Level) bool {
	return h.next.Enabled(ctx, level)
}

func (h *captureHandler) Handle(ctx context.Context, record slog.Record) error {
	fields := map[string]string{}
	record.Attrs(func(attr slog.Attr) bool {
		if excludedAttrs[attr.Key] {
			return true
		}
		switch attr.Value.Kind() {
		case slog.KindString, slog.KindInt64, slog.KindBool, slog.KindFloat64:
			fields[attr.Key] = attr.Value.String()
		}
		return true
	})
	if len(fields) == 0 {
		fields = nil
	}
	ring.Lock()
	ring.buf = append(ring.buf, Entry{
		Ts:      record.Time.Format(time.RFC3339),
		Level:   record.Level.String(),
		Message: record.Message,
		Fields:  fields,
	})
	if len(ring.buf) > ring.cap {
		ring.buf = ring.buf[len(ring.buf)-ring.cap:]
	}
	ring.Unlock()
	return h.next.Handle(ctx, record)
}

func (h *captureHandler) WithAttrs(attrs []slog.Attr) slog.Handler {
	return &captureHandler{next: h.next.WithAttrs(attrs)}
}

func (h *captureHandler) WithGroup(name string) slog.Handler {
	return &captureHandler{next: h.next.WithGroup(name)}
}
