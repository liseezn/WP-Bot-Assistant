package relay

import (
	"context"
	"strings"
	"testing"

	"github.com/liseezn/wp-bot-assistant/relay/internal/store"
	"github.com/liseezn/wp-bot-assistant/relay/internal/wpclient"
)

func TestParseShuoshuoCommand(t *testing.T) {
	cmd := parseCommand("说说 今天天气不错")
	if cmd.kind != cmdShuoshuo || cmd.content != "今天天气不错" {
		t.Fatalf("cmd = %+v", cmd)
	}
	if got := parseCommand("说说"); got.kind != cmdUnknown {
		t.Fatalf("empty = %+v", got)
	}
}

func TestHandleShuoshuo(t *testing.T) {
	f := newFixture(t)
	f.fake.created = wpclient.Post{PostSummary: wpclient.PostSummary{ID: 55, Type: "shuoshuo", Status: "draft"}}

	reply := f.processor.Handle(context.Background(), f.inbound("s1", "说说 今天天气不错"))
	if reply.ErrorCode != "" {
		t.Fatalf("reply = %+v", reply)
	}
	joined := strings.Join(reply.Segments, "")
	if !strings.Contains(joined, "说说草稿已创建") || !strings.Contains(joined, "55") {
		t.Fatalf("reply text = %q", joined)
	}
	if f.fake.lastCreateReq.Type != "shuoshuo" || !strings.Contains(f.fake.lastCreateReq.Content, "今天天气不错") || !strings.Contains(f.fake.lastCreateReq.Content, "来自微信BOT") {
		t.Fatalf("create req = %+v", f.fake.lastCreateReq)
	}
	if countAudit(t, f.store, "shuoshuo.created", store.AuditResultSuccess) != 1 {
		t.Fatal("shuoshuo.created audit missing")
	}

	// “说说”后无内容按未识别命令处理（返回帮助），不产生草稿。
	_ = f.processor.Handle(context.Background(), f.inbound("s2", "说说"))
	if f.fake.calls != 1 {
		t.Fatalf("CreatePost calls = %d, want 1", f.fake.calls)
	}
}

func TestAssistantShuoshuoTool(t *testing.T) {
	f, provider := newAIFixture(t, nil)
	f.fake.created = wpclient.Post{PostSummary: wpclient.PostSummary{ID: 88, Type: "shuoshuo", Status: "draft"}}
	provider.Responses = []string{`{"reply":"我来发一条说说。","tool_call":{"name":"wp_create_shuoshuo","arguments":{"content":"今天天气不错"}}}`}

	reply := f.processor.Handle(context.Background(), f.inbound("a1", "帮我发一条说说：今天天气不错"))
	if reply.ErrorCode != "" {
		t.Fatalf("reply = %+v", reply)
	}
	if f.fake.lastCreateReq.Type != "shuoshuo" || !strings.Contains(f.fake.lastCreateReq.Content, "今天天气不错") || !strings.Contains(f.fake.lastCreateReq.Content, "来自微信BOT") {
		t.Fatalf("create req = %+v", f.fake.lastCreateReq)
	}
}
