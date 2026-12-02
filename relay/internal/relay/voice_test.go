package relay

import (
	"context"
	"strings"
	"testing"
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
