package relay

import (
	"context"
	"strings"
	"testing"

	"github.com/liseezn/wp-bot-assistant/relay/internal/wpclient"
)

func TestParseMediaCommand(t *testing.T) {
	if cmd := parseCommand("媒体"); cmd.kind != cmdMedia || cmd.page != 1 {
		t.Fatalf("媒体 = %+v", cmd)
	}
	if cmd := parseCommand("媒体 3"); cmd.kind != cmdMedia || cmd.page != 3 {
		t.Fatalf("媒体 3 = %+v", cmd)
	}
	if cmd := parseCommand("附件"); cmd.kind != cmdMedia {
		t.Fatalf("附件 = %+v", cmd)
	}
}

func TestHandleMediaList(t *testing.T) {
	f := newFixture(t)
	f.fake.mediaItems = []wpclient.MediaItem{
		{ID: 9, Title: "封面图", URL: "https://blog.example.com/a.png", Mime: "image/png", Date: "2026-12-06 10:00:00"},
	}
	reply := f.processor.Handle(context.Background(), f.inbound("m1", "媒体"))
	if reply.ErrorCode != "" {
		t.Fatalf("reply = %+v", reply)
	}
	text := replyPlainText(reply)
	if !strings.Contains(text, "#9") || !strings.Contains(text, "图片") || !strings.Contains(text, "封面图") {
		t.Fatalf("reply = %q", text)
	}
}

func TestShuoshuoContentWithImage(t *testing.T) {
	content := shuoshuoContent("今天不错", "https://blog.example.com/x.jpg")
	if !strings.Contains(content, "今天不错") || !strings.Contains(content, `<img src="https://blog.example.com/x.jpg"`) {
		t.Fatalf("content = %q", content)
	}
	if got := shuoshuoContent("只有文字", ""); got != "只有文字" {
		t.Fatalf("no image content = %q", got)
	}
}
