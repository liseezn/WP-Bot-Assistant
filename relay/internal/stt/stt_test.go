package stt

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestOpenAICompatibleTranscribe(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/audio/transcriptions" {
			t.Fatalf("path = %q", r.URL.Path)
		}
		if r.Header.Get("Authorization") != "Bearer test-key" {
			t.Fatalf("auth = %q", r.Header.Get("Authorization"))
		}
		raw, _ := io.ReadAll(r.Body)
		body := string(raw)
		if !strings.Contains(body, "name=\"model\"") || !strings.Contains(body, "whisper-1") {
			t.Fatalf("missing model field")
		}
		if !strings.Contains(body, "name=\"file\"") {
			t.Fatalf("missing file field")
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"text":"你好世界"}`))
	}))
	defer srv.Close()

	client, err := New(Config{BaseURL: srv.URL, APIKey: "test-key", Model: "whisper-1"})
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}
	text, err := client.Transcribe(context.Background(), []byte("fake-audio"), "a.m4a")
	if err != nil {
		t.Fatalf("Transcribe() error = %v", err)
	}
	if text != "你好世界" {
		t.Fatalf("text = %q", text)
	}
}

func TestNewValidation(t *testing.T) {
	if _, err := New(Config{BaseURL: "", APIKey: "k"}); err == nil {
		t.Fatal("missing base URL must fail")
	}
	if _, err := New(Config{BaseURL: "https://x", APIKey: ""}); err == nil {
		t.Fatal("missing API key must fail")
	}
}
