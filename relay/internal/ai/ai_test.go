package ai

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"
)

const testAPIKey = "sk-test-secret-value"

func newTestClient(t *testing.T, baseURL string) *Client {
	t.Helper()
	client, err := New(Config{
		BaseURL:         baseURL,
		APIKey:          testAPIKey,
		Model:           "test-model",
		Timeout:         2 * time.Second,
		MaxOutputTokens: 512,
	})
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}
	return client
}

func TestClientComplete(t *testing.T) {
	var (
		gotMethod  string
		gotPath    string
		gotAuth    string
		gotBody    map[string]any
		gotContent string
	)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotMethod = r.Method
		gotPath = r.URL.Path
		gotAuth = r.Header.Get("Authorization")
		raw, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(raw, &gotBody)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{
			"model":"test-model",
			"choices":[{"message":{"content":"{\"reply\":\"你好\",\"tool_call\":null}"},"finish_reason":"stop"}],
			"usage":{"prompt_tokens":11,"completion_tokens":7,"total_tokens":18}
		}`))
	}))
	defer server.Close()

	client := newTestClient(t, server.URL+"/v1")
	gotContent = client.Endpoint()
	if !strings.HasSuffix(gotContent, "/v1/chat/completions") {
		t.Fatalf("Endpoint() = %q", gotContent)
	}

	response, err := client.Complete(context.Background(), Request{
		System:          "系统提示词",
		User:            "帮我看看草稿",
		MaxOutputTokens: 256,
	})
	if err != nil {
		t.Fatalf("Complete() error = %v", err)
	}
	if response.Content != `{"reply":"你好","tool_call":null}` || response.Model != "test-model" {
		t.Fatalf("response = %+v", response)
	}
	if response.Usage.TotalTokens != 18 || response.Usage.PromptTokens != 11 {
		t.Fatalf("usage = %+v", response.Usage)
	}
	if gotMethod != http.MethodPost || gotPath != "/v1/chat/completions" {
		t.Fatalf("request = %s %s", gotMethod, gotPath)
	}
	if gotAuth != "Bearer "+testAPIKey {
		t.Fatalf("Authorization = %q", gotAuth)
	}
	messages, _ := gotBody["messages"].([]any)
	if len(messages) != 2 {
		t.Fatalf("messages = %+v", gotBody["messages"])
	}
	system, _ := messages[0].(map[string]any)
	if system["role"] != "system" || system["content"] != "系统提示词" {
		t.Fatalf("system message = %+v", system)
	}
	if gotBody["model"] != "test-model" || gotBody["max_tokens"] != float64(256) {
		t.Fatalf("body = %+v", gotBody)
	}
	if gotBody["temperature"] != float64(0) {
		t.Fatalf("temperature = %v, want 0", gotBody["temperature"])
	}
}

func TestCompleteSendsHistoryInOrder(t *testing.T) {
	var gotMessages []any
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		raw, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(raw, &body)
		gotMessages, _ = body["messages"].([]any)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"model":"m","choices":[{"message":{"content":"ok"}}]}`))
	}))
	defer server.Close()

	client := newTestClient(t, server.URL+"/v1")
	_, err := client.Complete(context.Background(), Request{
		System: "sys",
		User:   "第二轮",
		History: []Message{
			{Role: "user", Content: "第一轮"},
			{Role: "assistant", Content: "收到"},
		},
	})
	if err != nil {
		t.Fatalf("Complete() error = %v", err)
	}
	if len(gotMessages) != 4 {
		t.Fatalf("messages = %+v", gotMessages)
	}
	want := []string{"system", "user", "assistant", "user"}
	for i, role := range want {
		item, _ := gotMessages[i].(map[string]any)
		if item["role"] != role {
			t.Fatalf("messages[%d] role = %v, want %s", i, item["role"], role)
		}
	}
}

func TestClientAcceptsFullEndpoint(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/custom/chat/completions" {
			t.Errorf("path = %q", r.URL.Path)
		}
		_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"ok"}}]}`))
	}))
	defer server.Close()

	client := newTestClient(t, server.URL+"/custom/chat/completions")
	if _, err := client.Complete(context.Background(), Request{User: "hi"}); err != nil {
		t.Fatalf("Complete() error = %v", err)
	}
}

func TestClientErrorMapping(t *testing.T) {
	tests := []struct {
		name      string
		status    int
		wantCode  string
		retryable bool
	}{
		{name: "rate limited", status: http.StatusTooManyRequests, wantCode: CodeRateLimited, retryable: true},
		{name: "server error", status: http.StatusInternalServerError, wantCode: CodeProviderError, retryable: true},
		{name: "bad gateway", status: http.StatusBadGateway, wantCode: CodeProviderError, retryable: true},
		{name: "unauthorized", status: http.StatusUnauthorized, wantCode: CodeProviderError},
		{name: "forbidden", status: http.StatusForbidden, wantCode: CodeProviderError},
		{name: "bad request", status: http.StatusBadRequest, wantCode: CodeProviderError},
	}
	for _, testCase := range tests {
		t.Run(testCase.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(testCase.status)
				// 错误响应里故意回显密钥与提示词：客户端不得把它带进错误信息。
				_, _ = w.Write([]byte(`{"error":{"message":"bad key ` + testAPIKey + ` prompt 帮我看看"}}`))
			}))
			defer server.Close()

			client := newTestClient(t, server.URL)
			_, err := client.Complete(context.Background(), Request{User: "帮我看看"})
			if err == nil {
				t.Fatal("Complete() error = nil")
			}
			if code := CodeOf(err); code != testCase.wantCode {
				t.Fatalf("code = %q, want %q", code, testCase.wantCode)
			}
			var aiErr *Error
			if !strings.Contains(err.Error(), "status "+strconv.Itoa(testCase.status)) {
				t.Fatalf("error = %v, want status", err)
			}
			if errors.As(err, &aiErr) && aiErr.Retryable != testCase.retryable {
				t.Fatalf("Retryable = %t, want %t", aiErr.Retryable, testCase.retryable)
			}
			if strings.Contains(err.Error(), testAPIKey) || strings.Contains(err.Error(), "帮我看看") {
				t.Fatalf("error leaks request or key: %v", err)
			}
		})
	}
}

func TestClientMalformedResponses(t *testing.T) {
	bodies := map[string]string{
		"invalid json":    `not json`,
		"no choices":      `{"choices":[]}`,
		"empty content":   `{"choices":[{"message":{"content":"   "}}]}`,
		"missing message": `{"choices":[{}]}`,
	}
	for name, body := range bodies {
		t.Run(name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				_, _ = w.Write([]byte(body))
			}))
			defer server.Close()

			client := newTestClient(t, server.URL)
			_, err := client.Complete(context.Background(), Request{User: "hi"})
			if code := CodeOf(err); code != CodeProviderError {
				t.Fatalf("code = %q, want %s (err %v)", code, CodeProviderError, err)
			}
		})
	}
}

func TestClientTimeout(t *testing.T) {
	release := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-release:
		case <-r.Context().Done():
		case <-time.After(2 * time.Second):
		}
	}))
	defer func() { close(release); server.Close() }()

	client, err := New(Config{
		BaseURL: server.URL,
		APIKey:  testAPIKey,
		Model:   "test-model",
		Timeout: 50 * time.Millisecond,
	})
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}
	_, err = client.Complete(context.Background(), Request{User: "hi"})
	if code := CodeOf(err); code != CodeTimeout {
		t.Fatalf("code = %q, want %s (err %v)", code, CodeTimeout, err)
	}
}

func TestNewValidation(t *testing.T) {
	tests := []struct {
		name string
		cfg  Config
	}{
		{name: "missing base url", cfg: Config{APIKey: "k", Model: "m"}},
		{name: "missing key", cfg: Config{BaseURL: "https://example.com/v1", Model: "m"}},
		{name: "missing model", cfg: Config{BaseURL: "https://example.com/v1", APIKey: "k"}},
	}
	for _, testCase := range tests {
		t.Run(testCase.name, func(t *testing.T) {
			if _, err := New(testCase.cfg); err == nil {
				t.Fatal("New() error = nil")
			}
		})
	}
}

func TestFakeProvider(t *testing.T) {
	fake := &Fake{Responses: []string{"first", "second"}}
	first, err := fake.Complete(context.Background(), Request{User: "u1"})
	if err != nil || first.Content != "first" {
		t.Fatalf("first = %+v, %v", first, err)
	}
	second, err := fake.Complete(context.Background(), Request{User: "u2"})
	if err != nil || second.Content != "second" {
		t.Fatalf("second = %+v, %v", second, err)
	}
	if _, err := fake.Complete(context.Background(), Request{User: "u3"}); err == nil {
		t.Fatal("expected error when script is exhausted")
	}
	if fake.CallCount() != 3 {
		t.Fatalf("CallCount() = %d, want 3", fake.CallCount())
	}
	if calls := fake.Calls(); calls[0].User != "u1" || calls[1].User != "u2" {
		t.Fatalf("calls = %+v", calls)
	}
}

func TestFakeProviderFn(t *testing.T) {
	want := &Error{Code: CodeRateLimited, Message: "limited"}
	fake := &Fake{Fn: func(context.Context, Request) (Response, error) { return Response{}, want }}
	_, err := fake.Complete(context.Background(), Request{})
	if err != want {
		t.Fatalf("err = %v, want injected error", err)
	}
}
