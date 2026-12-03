// Package ai 封装模型服务调用（OpenAI 兼容 Chat Completions）。
//
// 边界（docs/ai-tools.md、docs/security.md）：
//   - 只把「系统提示词 + 用户文本」发给 Provider，绝不发送凭据、站点密文或内部 ID；
//   - API Key 只出现在 Authorization 头里，不进入日志、错误信息与返回结构；
//   - 超时、限流、服务端错误都映射为稳定错误码，由上层决定是否回退到固定命令。
//
// 本包不做 JSON 结构解析：模型输出必须是 JSON 这件事由 relay 层的编排器校验，
// 这样 Provider 可以被替换（测试用 Fake）而不影响输出契约。
package ai

import (
	"context"
	"errors"
	"fmt"
	"sync"
)

// 稳定错误码（docs/error-codes.md 6.3）。
const (
	// CodeTimeout 表示调用超时。
	CodeTimeout = "AI_TIMEOUT"
	// CodeRateLimited 表示 Provider 限流。
	CodeRateLimited = "AI_RATE_LIMITED"
	// CodeProviderError 表示 Provider 返回错误或响应不符合预期。
	CodeProviderError = "AI_PROVIDER_ERROR"
)

// Error 是模型服务调用失败。
//
// Message 只描述失败类别与状态码，不包含响应正文与 API Key：模型服务有时会把
// 请求内容回显在错误里，转发出去等于把用户文本与内部提示词写进日志。
type Error struct {
	Code       string
	Message    string
	StatusCode int
	Retryable  bool
	Cause      error
}

// Error 实现 error。
func (e *Error) Error() string {
	if e.StatusCode > 0 {
		return fmt.Sprintf("ai: %s: %s (status %d)", e.Code, e.Message, e.StatusCode)
	}
	return fmt.Sprintf("ai: %s: %s", e.Code, e.Message)
}

// Unwrap 保留底层原因，便于日志里区分网络错误与证书错误。
func (e *Error) Unwrap() error { return e.Cause }

// CodeOf 提取稳定错误码；非本包错误返回空字符串。
func CodeOf(err error) string {
	var aiErr *Error
	if errors.As(err, &aiErr) {
		return aiErr.Code
	}
	return ""
}

// Request 是一次单轮调用：系统提示词决定输出契约，用户文本是原始消息。
type Request struct {
	// System 是系统提示词（工具清单、输出格式与安全规则）。
	System string
	// User 是用户消息原文；调用方负责限制长度。
	User string
	// MaxOutputTokens 为 0 时使用客户端配置的上限。
	MaxOutputTokens int
	// History 是当前用户之前的对话轮次（不含本条 User），按时间正序。
	History []Message
}

// Message 是对话历史里的一条（role ∈ system/user/assistant）。
type Message struct {
	Role    string
	Content string
}

// Usage 是本次调用的 Token 用量，用于观测成本（docs/observability.md）。
type Usage struct {
	PromptTokens     int
	CompletionTokens int
	TotalTokens      int
}

// Response 是模型回复。
type Response struct {
	Content string
	Model   string
	Usage   Usage
}

// Provider 是模型服务的最小接口，测试可注入 Fake。
type Provider interface {
	Complete(ctx context.Context, req Request) (Response, error)
}

// Fake 是可编程的 Provider 替身：按顺序返回 Responses，或交给 Fn 决定。
// 并发安全，便于在并行测试中复用。
type Fake struct {
	// Responses 是待返回的回复队列；Fn 非空时忽略。
	Responses []string
	// Fn 可完全接管回复逻辑（例如返回错误）。
	Fn func(ctx context.Context, req Request) (Response, error)
	// DefaultModel 是回复里回填的模型名，留空时为 "fake-model"。
	DefaultModel string

	mu    sync.Mutex
	calls []Request
}

// Complete 实现 Provider。
func (f *Fake) Complete(ctx context.Context, req Request) (Response, error) {
	f.mu.Lock()
	f.calls = append(f.calls, req)
	f.mu.Unlock()

	if f.Fn != nil {
		return f.Fn(ctx, req)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.Responses) == 0 {
		return Response{}, &Error{Code: CodeProviderError, Message: "fake provider has no scripted response"}
	}
	content := f.Responses[0]
	f.Responses = f.Responses[1:]
	model := f.DefaultModel
	if model == "" {
		model = "fake-model"
	}
	return Response{Content: content, Model: model}, nil
}

// Calls 返回已收到的请求副本。
func (f *Fake) Calls() []Request {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]Request, len(f.calls))
	copy(out, f.calls)
	return out
}

// CallCount 返回调用次数。
func (f *Fake) CallCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.calls)
}
