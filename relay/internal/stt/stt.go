// Package stt 提供语音转文字（Speech-to-Text）客户端：默认 OpenAI 兼容
// /audio/transcriptions（Whisper 兼容端点），与 AI Provider 共用 BaseURL/APIKey。
package stt

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"strings"
	"time"
)

// Transcriber 是转写抽象（测试可注入 Fake）。
type Transcriber interface {
	Transcribe(ctx context.Context, audio []byte, filename string) (string, error)
}

// Config 是 OpenAI 兼容转写客户端的配置。
type Config struct {
	BaseURL string
	APIKey  string
	Model   string
	Timeout time.Duration
	// Client 可注入（测试）；nil 时用默认。
	Client *http.Client
}

// OpenAICompatible 调用 {BaseURL}/audio/transcriptions。
type OpenAICompatible struct {
	baseURL string
	apiKey  string
	model   string
	client  *http.Client
}

// New 校验配置并构造转写客户端。
func New(cfg Config) (*OpenAICompatible, error) {
	base := strings.TrimRight(strings.TrimSpace(cfg.BaseURL), "/")
	if base == "" {
		return nil, errors.New("stt: BaseURL is required")
	}
	if strings.TrimSpace(cfg.APIKey) == "" {
		return nil, errors.New("stt: APIKey is required")
	}
	model := strings.TrimSpace(cfg.Model)
	if model == "" {
		model = "whisper-1"
	}
	timeout := cfg.Timeout
	if timeout <= 0 {
		timeout = 30 * time.Second
	}
	client := cfg.Client
	if client == nil {
		client = &http.Client{Timeout: timeout}
	}
	return &OpenAICompatible{baseURL: base, apiKey: cfg.APIKey, model: model, client: client}, nil
}

// Transcribe 上传音频并返回转写文本。
func (c *OpenAICompatible) Transcribe(ctx context.Context, audio []byte, filename string) (string, error) {
	if len(audio) == 0 {
		return "", errors.New("stt: empty audio")
	}
	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	filePart, err := writer.CreateFormFile("file", filename)
	if err != nil {
		return "", err
	}
	if _, err := filePart.Write(audio); err != nil {
		return "", err
	}
	_ = writer.WriteField("model", c.model)
	if err := writer.Close(); err != nil {
		return "", err
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.baseURL+"/audio/transcriptions", &body)
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", writer.FormDataContentType())
	req.Header.Set("Authorization", "Bearer "+c.apiKey)

	resp, err := c.client.Do(req)
	if err != nil {
		return "", err
	}
	defer func() { _ = resp.Body.Close() }()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return "", err
	}
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return "", fmt.Errorf("stt: HTTP %d: %s", resp.StatusCode, truncateSTT(string(raw)))
	}
	var out struct {
		Text string `json:"text"`
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		return "", fmt.Errorf("stt: decode response: %w", err)
	}
	text := strings.TrimSpace(out.Text)
	if text == "" {
		return "", errors.New("stt: empty transcription")
	}
	return text, nil
}

func truncateSTT(s string) string {
	if len(s) > 200 {
		return s[:200]
	}
	return s
}
