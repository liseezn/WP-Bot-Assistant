package relay

import (
	"context"
	"strings"
	"testing"
)

func TestAssistantKeepsConversationContext(t *testing.T) {
	f, provider := newAIFixture(t, nil)
	provider.Responses = []string{`{"reply":"好的，记住了。"}`, `{"reply":"你刚才说的是你好。"}`}

	first := f.processor.Handle(context.Background(), f.inbound("c1", "你好"))
	if first.ErrorCode != "" {
		t.Fatalf("first reply = %+v", first)
	}
	second := f.processor.Handle(context.Background(), f.inbound("c2", "我刚才说了什么"))
	if second.ErrorCode != "" {
		t.Fatalf("second reply = %+v", second)
	}

	calls := provider.Calls()
	if len(calls) != 2 {
		t.Fatalf("provider calls = %d, want 2", len(calls))
	}
	if len(calls[0].History) != 0 {
		t.Fatalf("first call history = %v, want empty", calls[0].History)
	}
	history := calls[1].History
	if len(history) != 2 || history[0].Role != "user" || history[0].Content != "你好" ||
		history[1].Role != "assistant" || !strings.Contains(history[1].Content, "记住了") {
		t.Fatalf("second call history = %+v", history)
	}
}

func TestNewChatResetsContext(t *testing.T) {
	f, provider := newAIFixture(t, nil)
	provider.Responses = []string{`{"reply":"第一条回复"}`, `{"reply":"第二条回复"}`}

	_ = f.processor.Handle(context.Background(), f.inbound("c1", "你好"))
	reset := f.processor.Handle(context.Background(), f.inbound("c2", "新对话"))
	if reset.ErrorCode != "" || !strings.Contains(replyPlainText(reset), "已开始新对话") {
		t.Fatalf("reset reply = %+v", reset)
	}
	_ = f.processor.Handle(context.Background(), f.inbound("c3", "重新开始"))

	calls := provider.Calls()
	if len(calls) != 2 {
		t.Fatalf("provider calls = %d, want 2", len(calls))
	}
	if len(calls[1].History) != 0 {
		t.Fatalf("history after reset = %+v, want empty", calls[1].History)
	}
}
