package channel

import (
	"bytes"
	"context"
	"encoding/json"
	"strings"
	"testing"
)

func TestStdioRunAndSend(t *testing.T) {
	envelope := validTextEnvelope()
	encoded, err := json.Marshal(envelope)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	input := strings.NewReader(string(encoded) + "\n\n{not json}\n")

	var output bytes.Buffer
	adapter := NewStdio(input, &output)
	if adapter.Name() != "stdio" {
		t.Fatalf("Name() = %q", adapter.Name())
	}

	var handled []Envelope
	err = adapter.Run(context.Background(), func(event Envelope) {
		handled = append(handled, event)
		if _, sendErr := adapter.Send(context.Background(), Reply{
			RequestID:        "req_stdio",
			To:               "wx_user_1",
			ReplyToMessageID: "msg_1",
			Format:           FormatText,
			Segments:         []Segment{{Text: "回复正文"}},
		}); sendErr != nil {
			t.Errorf("Send() error = %v", sendErr)
		}
	})
	if err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	if len(handled) != 1 {
		t.Fatalf("handled = %d, want 1", len(handled))
	}

	lines := strings.Split(strings.TrimSpace(output.String()), "\n")
	if len(lines) != 2 {
		t.Fatalf("output lines = %d, want 2 (%q)", len(lines), output.String())
	}

	var replyLine stdioLine
	if err := json.Unmarshal([]byte(lines[0]), &replyLine); err != nil {
		t.Fatalf("reply line is not JSON: %v", err)
	}
	if replyLine.Type != "reply" || replyLine.Reply == nil || replyLine.Result == nil {
		t.Fatalf("reply line = %+v", replyLine)
	}
	if replyLine.Result.Result != OutcomeSent || replyLine.Reply.RequestID != "req_stdio" {
		t.Fatalf("reply line = %+v", replyLine)
	}

	var errorLine stdioLine
	if err := json.Unmarshal([]byte(lines[1]), &errorLine); err != nil {
		t.Fatalf("error line is not JSON: %v", err)
	}
	if errorLine.Type != "error" || errorLine.Code != CodeMessageInvalid {
		t.Fatalf("error line = %+v", errorLine)
	}
}

func TestStdioRunStopsOnContext(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	adapter := NewStdio(strings.NewReader("{}\n"), &bytes.Buffer{})
	// ctx 已取消：第一行读取后立即优雅退出。
	if err := adapter.Run(ctx, func(Envelope) {}); err != nil {
		t.Fatalf("Run() error = %v", err)
	}
}
