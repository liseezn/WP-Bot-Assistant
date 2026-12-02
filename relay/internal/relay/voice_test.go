package relay

import (
	"context"
	"strings"
	"testing"

	"github.com/liseezn/wp-bot-assistant/relay/internal/ai"
	"github.com/liseezn/wp-bot-assistant/relay/internal/store"
)

type fakeSTT struct {
	text string
	err  error
}

func (f *fakeSTT) Transcribe(context.Context, []byte, string) (string, error) {
	return f.text, f.err
}

func TestParseTranscribeCommand(t *testing.T) {
	if got := parseCommand("转写 https://a.com/x.m4a"); got.kind != cmdTranscribe || got.mediaURL != "https://a.com/x.m4a" {
		t.Fatalf("cmd = %+v", got)
	}
	if got := parseCommand("语音转写 https://a.com/x.m4a"); got.kind != cmdTranscribe {
		t.Fatalf("语音转写 = %+v", got)
	}
}

func TestHandleTranscribe(t *testing.T) {
	f := newFixture(t)
	f.processor.sttClient = &fakeSTT{text: "你好世界"}
	f.processor.fetchAudio = func(ctx context.Context, raw string) ([]byte, string, string, error) {
		return []byte("audio"), "a.m4a", "audio/mp4", nil
	}
	reply := f.processor.Handle(context.Background(), f.inbound("v1", "转写 https://a.com/x.m4a"))
	if reply.ErrorCode != "" || !strings.Contains(strings.Join(reply.Segments, ""), "你好世界") {
		t.Fatalf("reply = %+v", reply)
	}

	f.processor.sttClient = nil
	disabled := f.processor.Handle(context.Background(), f.inbound("v2", "转写 https://a.com/x.m4a"))
	if disabled.ErrorCode != "AI_DISABLED" {
		t.Fatalf("disabled reply = %+v", disabled)
	}
}

func TestHandleVoiceDraft(t *testing.T) {
	fakeProvider := &ai.Fake{Responses: []string{`{"title":"咖啡","content":"<p>咖啡很好喝</p>"}`}}
	f, _ := newAIFixture(t, fakeProvider)
	f.processor.sttClient = &fakeSTT{text: "今天写一篇关于咖啡的文章"}
	f.processor.fetchAudio = func(ctx context.Context, raw string) ([]byte, string, string, error) {
		return []byte("audio"), "a.m4a", "audio/mp4", nil
	}
	reply := f.processor.Handle(context.Background(), f.inbound("v1", "语音成文 https://a.com/x.m4a"))
	if reply.ErrorCode != "" {
		t.Fatalf("reply = %+v", reply)
	}
	joined := strings.Join(reply.Segments, "")
	if !strings.Contains(joined, "咖啡") || !strings.Contains(joined, "确认") {
		t.Fatalf("summary = %q", joined)
	}
	if countAudit(t, f.store, "confirmation.created", store.AuditResultSuccess) != 1 {
		t.Fatal("confirmation.created audit missing")
	}
}
