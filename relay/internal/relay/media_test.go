package relay

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/liseezn/wp-bot-assistant/relay/internal/store"
)

func TestParseUploadMediaCommand(t *testing.T) {
	cmd := parseCommand("上传媒体 https://img.example.com/a.png")
	if cmd.kind != cmdUploadMedia || cmd.mediaURL != "https://img.example.com/a.png" {
		t.Fatalf("cmd = %+v", cmd)
	}
	if got := parseCommand("上传图片 https://img.example.com/b.jpg"); got.kind != cmdUploadMedia || got.mediaURL != "https://img.example.com/b.jpg" {
		t.Fatalf("upload image = %+v", got)
	}
	if got := parseCommand("上传媒体"); got.kind != cmdUnknown {
		t.Fatalf("no url = %+v", got)
	}
}

func TestHandleMediaPropose(t *testing.T) {
	f := newFixture(t)
	f.processor.fetchImage = func(ctx context.Context, raw string) ([]byte, string, string, error) {
		return []byte("fake-image"), "photo.png", "image/png", nil
	}
	reply := f.processor.Handle(context.Background(), f.inbound("m1", "上传媒体 https://img.example.com/photo.png"))
	if reply.ErrorCode != "" {
		t.Fatalf("reply = %+v", reply)
	}
	joined := strings.Join(reply.Segments, "")
	if !strings.Contains(joined, "photo.png") || !strings.Contains(joined, "确认") {
		t.Fatalf("summary = %q", joined)
	}
	if countAudit(t, f.store, "confirmation.created", store.AuditResultSuccess) != 1 {
		t.Fatal("confirmation.created audit missing")
	}

	f.processor.fetchImage = func(ctx context.Context, raw string) ([]byte, string, string, error) {
		return nil, "", "", errors.New("download failed")
	}
	denied := f.processor.Handle(context.Background(), f.inbound("m2", "上传媒体 https://img.example.com/x.png"))
	if denied.ErrorCode != "SITE_UNREACHABLE" {
		t.Fatalf("fetch fail reply = %+v", denied)
	}
}
