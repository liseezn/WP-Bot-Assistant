package relay

import (
	"context"
	"strings"
	"testing"
)

func TestParseAttachImageCommand(t *testing.T) {
	cmd := parseCommand("插图 66 1080")
	if cmd.kind != cmdAttachImage || cmd.postID != 66 || cmd.content != "1080" {
		t.Fatalf("cmd = %+v", cmd)
	}
	urlCmd := parseCommand("插图 66 https://cdn.example.com/a.jpg")
	if urlCmd.kind != cmdAttachImage || urlCmd.content != "https://cdn.example.com/a.jpg" {
		t.Fatalf("url cmd = %+v", urlCmd)
	}
}

func TestHandleAttachImage(t *testing.T) {
	f := newFixture(t)
	reply := f.processor.Handle(context.Background(), f.inbound("a1", "插图 42 1080"))
	if reply.ErrorCode != "" {
		t.Fatalf("reply = %+v", reply)
	}
	if f.fake.lastAttachID != 42 || f.fake.lastAttachReq.MediaID != 1080 {
		t.Fatalf("attach = %d %+v", f.fake.lastAttachID, f.fake.lastAttachReq)
	}
	if !strings.Contains(replyPlainText(reply), "图片已插入") {
		t.Fatalf("reply = %q", replyPlainText(reply))
	}

	urlReply := f.processor.Handle(context.Background(), f.inbound("a2", "插图 42 https://cdn.example.com/a.jpg"))
	if urlReply.ErrorCode != "" || f.fake.lastAttachReq.URL != "https://cdn.example.com/a.jpg" {
		t.Fatalf("url reply = %+v req=%+v", urlReply, f.fake.lastAttachReq)
	}
}
