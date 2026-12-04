package relay

import (
	"context"
	"strings"
	"testing"

	"github.com/liseezn/wp-bot-assistant/relay/internal/store"
	"github.com/liseezn/wp-bot-assistant/relay/internal/wpclient"
)

func TestParseCreatePostCommand(t *testing.T) {
	cmd := parseCommand("创建文章 我的标题|正文内容")
	if cmd.kind != cmdCreatePost || cmd.content != "我的标题|正文内容" {
		t.Fatalf("cmd = %+v", cmd)
	}
	if got := parseCommand("说说草稿 今天不错"); got.kind != cmdShuoshuo || got.content != "今天不错" {
		t.Fatalf("说说草稿 = %+v", got)
	}
}

func TestHandleCreatePost(t *testing.T) {
	f := newFixture(t)
	f.fake.created = wpclient.Post{PostSummary: wpclient.PostSummary{
		ID: 66, Type: "post", Status: "draft", Title: "我的标题",
		EditLink: "https://example.com/wp-admin/post.php?post=66&action=edit",
	}}
	reply := f.processor.Handle(context.Background(), f.inbound("p1", "创建文章 我的标题|正文内容"))
	if reply.ErrorCode != "" {
		t.Fatalf("reply = %+v", reply)
	}
	text := strings.Join(reply.Segments, "")
	if !strings.Contains(text, "文章草稿已创建（ID 66）") || !strings.Contains(text, "发布 66") || !strings.Contains(text, "文章 66") {
		t.Fatalf("reply text = %q", text)
	}
	if f.fake.lastCreateReq.Type != "post" || f.fake.lastCreateReq.Title != "我的标题" || f.fake.lastCreateReq.Content != "正文内容" {
		t.Fatalf("create req = %+v", f.fake.lastCreateReq)
	}
	if countAudit(t, f.store, "post.created", store.AuditResultSuccess) != 1 {
		t.Fatal("post.created audit missing")
	}
}

func TestSplitCreateInput(t *testing.T) {
	title, content := splitCreateInput("  标题|正文  ")
	if title != "标题" || content != "正文" {
		t.Fatalf("split = %q/%q", title, content)
	}
	title, content = splitCreateInput("只有标题")
	if title != "只有标题" || content != "" {
		t.Fatalf("no-pipe split = %q/%q", title, content)
	}
}
