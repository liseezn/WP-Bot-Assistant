package ai

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"time"
)

// 客户端默认值与上限。
const (
	defaultTimeout         = 30 * time.Second
	defaultMaxOutputTokens = 1024
	// maxResponseBytes 限制读取的响应体积，避免异常端点耗尽内存。
	maxResponseBytes = 1 << 20
)

// Config 是 OpenAI 兼容客户端的构造参数。
type Config struct {
	// BaseURL 是端点前缀，例如 https://api.openai.com/v1；以 /chat/completions 结尾时按完整端点使用。
	BaseURL string
	APIKey  string
	Model   string
	// Timeout 为 0 时使用 30 秒默认值。
	Timeout time.Duration
	// MaxOutputTokens 为 0 时使用 1024 默认值。
	MaxOutputTokens int
	// HTTPClient 为空时使用默认客户端（默认 Transport，带连接复用）。
	HTTPClient *http.Client
}

// Client 是 OpenAI 兼容 Chat Completions 客户端。
type Client struct {
	endpoint        string
	apiKey          string
	model           string
	timeout         time.Duration
	maxOutputTokens int
	httpClient      *http.Client
}

// New 校验参数并返回客户端；错误信息只含缺失项名称，不含取值。
func New(cfg Config) (*Client, error) {
	base := strings.TrimRight(strings.TrimSpace(cfg.BaseURL), "/")
	if base == "" {
		return nil, errors.New("ai: base url is required")
	}
	if strings.TrimSpace(cfg.APIKey) == "" {
		return nil, errors.New("ai: api key is required")
	}
	if strings.TrimSpace(cfg.Model) == "" {
		return nil, errors.New("ai: model is required")
	}
	endpoint := base
	if !strings.HasSuffix(base, "/chat/completions") {
		endpoint += "/chat/completions"
	}
	timeout := cfg.Timeout
	if timeout <= 0 {
		timeout = defaultTimeout
	}
	// 负数表示“不限制”（请求里不下发 max_tokens）；0 使用默认值。
	maxOutputTokens := cfg.MaxOutputTokens
	switch {
	case maxOutputTokens < 0:
		maxOutputTokens = 0
	case maxOutputTokens == 0:
		maxOutputTokens = defaultMaxOutputTokens
	}
	httpClient := cfg.HTTPClient
	if httpClient == nil {
		httpClient = &http.Client{}
	}
	return &Client{
		endpoint:        endpoint,
		apiKey:          cfg.APIKey,
		model:           cfg.Model,
		timeout:         timeout,
		maxOutputTokens: maxOutputTokens,
		httpClient:      httpClient,
	}, nil
}

// Endpoint 返回实际调用的 URL，供日志与测试断言使用（不含密钥）。
func (c *Client) Endpoint() string { return c.endpoint }

type chatMessage struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

type chatRequest struct {
	Model       string        `json:"model"`
	Messages    []chatMessage `json:"messages"`
	MaxTokens   int           `json:"max_tokens,omitempty"`
	Temperature float64       `json:"temperature"`
}

type chatResponse struct {
	Model   string `json:"model"`
	Choices []struct {
		Message struct {
			Content string `json:"content"`
		} `json:"message"`
		FinishReason string `json:"finish_reason"`
	} `json:"choices"`
	Usage struct {
		PromptTokens     int `json:"prompt_tokens"`
		CompletionTokens int `json:"completion_tokens"`
		TotalTokens      int `json:"total_tokens"`
	} `json:"usage"`
}

// Complete 发起一次单轮对话。超时、限流与服务端错误都返回 *Error。
func (c *Client) Complete(ctx context.Context, req Request) (Response, error) {
	ctx, cancel := context.WithTimeout(ctx, c.timeout)
	defer cancel()

	maxTokens := req.MaxOutputTokens
	switch {
	case maxTokens < 0:
		maxTokens = 0 // 不限制：omitempty 不会有 max_tokens 字段
	case maxTokens == 0:
		maxTokens = c.maxOutputTokens
	}
	messages := make([]chatMessage, 0, len(req.History)+2)
	messages = append(messages, chatMessage{Role: "system", Content: req.System})
	for _, m := range req.History {
		if m.Role == "user" || m.Role == "assistant" {
			messages = append(messages, chatMessage{Role: m.Role, Content: m.Content})
		}
	}
	messages = append(messages, chatMessage{Role: "user", Content: req.User})
	payload, err := json.Marshal(chatRequest{
		Model:       c.model,
		Messages:    messages,
		MaxTokens:   maxTokens,
		Temperature: 0,
	})
	if err != nil {
		// 请求体只含字符串，编码不会失败；留作防御。
		return Response{}, &Error{Code: CodeProviderError, Message: "cannot encode request", Cause: err}
	}

	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, c.endpoint, bytes.NewReader(payload))
	if err != nil {
		return Response{}, &Error{Code: CodeProviderError, Message: "cannot build request", Cause: err}
	}
	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("Accept", "application/json")
	httpReq.Header.Set("Authorization", "Bearer "+c.apiKey)

	resp, err := c.httpClient.Do(httpReq)
	if err != nil {
		return Response{}, transportError(err)
	}
	defer func() { _ = resp.Body.Close() }()

	body, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes))
	if err != nil {
		return Response{}, &Error{
			Code:       CodeProviderError,
			Message:    "cannot read response",
			StatusCode: resp.StatusCode,
			Cause:      err,
		}
	}

	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return Response{}, statusError(resp.StatusCode)
	}

	var decoded chatResponse
	if err := json.Unmarshal(body, &decoded); err != nil {
		return Response{}, &Error{
			Code:       CodeProviderError,
			Message:    "provider returned malformed response",
			StatusCode: resp.StatusCode,
			Cause:      err,
		}
	}
	if len(decoded.Choices) == 0 {
		return Response{}, &Error{
			Code:       CodeProviderError,
			Message:    "provider returned no choices",
			StatusCode: resp.StatusCode,
		}
	}
	content := decoded.Choices[0].Message.Content
	if strings.TrimSpace(content) == "" {
		return Response{}, &Error{
			Code:       CodeProviderError,
			Message:    "provider returned empty content",
			StatusCode: resp.StatusCode,
		}
	}
	return Response{
		Content: content,
		Model:   decoded.Model,
		Usage: Usage{
			PromptTokens:     decoded.Usage.PromptTokens,
			CompletionTokens: decoded.Usage.CompletionTokens,
			TotalTokens:      decoded.Usage.TotalTokens,
		},
	}, nil
}

// transportError 把网络层失败映射为超时或服务不可用。
func transportError(err error) *Error {
	if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) {
		return &Error{Code: CodeTimeout, Message: "provider call timed out", Retryable: true, Cause: err}
	}
	var netErr net.Error
	if errors.As(err, &netErr) && netErr.Timeout() {
		return &Error{Code: CodeTimeout, Message: "provider call timed out", Retryable: true, Cause: err}
	}
	return &Error{Code: CodeProviderError, Message: "provider unreachable", Retryable: true, Cause: err}
}

// statusError 把非 2xx 响应映射为稳定错误码；不回显响应正文，避免泄露提示词。
func statusError(status int) *Error {
	switch {
	case status == http.StatusTooManyRequests:
		return &Error{Code: CodeRateLimited, Message: "provider rate limited", StatusCode: status, Retryable: true}
	case status == http.StatusUnauthorized || status == http.StatusForbidden:
		return &Error{Code: CodeProviderError, Message: "provider rejected credentials", StatusCode: status}
	case status >= 500 || status == http.StatusRequestTimeout:
		return &Error{Code: CodeProviderError, Message: "provider unavailable", StatusCode: status, Retryable: true}
	default:
		return &Error{Code: CodeProviderError, Message: "provider rejected request", StatusCode: status}
	}
}

// String 便于日志里输出客户端摘要（不含密钥）。
func (c *Client) String() string {
	return fmt.Sprintf("ai.Client{endpoint=%s, model=%s}", c.endpoint, c.model)
}
