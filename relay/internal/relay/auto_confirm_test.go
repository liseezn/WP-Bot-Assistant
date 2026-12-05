package relay

import (
	"context"
	"strconv"
	"strings"
	"testing"

	"github.com/liseezn/wp-bot-assistant/relay/internal/store"
	"github.com/liseezn/wp-bot-assistant/relay/internal/wpclient"
)

func autoConfirmFixture(t *testing.T, enabled bool) *fixture {
	t.Helper()
	f := newFixture(t)
	f.fake.post = wpclient.Post{PostSummary: wpclient.PostSummary{ID: 42, Title: "季度更新", Status: "draft"}}
	if err := f.store.SetUserAutoConfirm(context.Background(), f.user.ID, enabled); err != nil {
		t.Fatalf("SetUserAutoConfirm: %v", err)
	}
	return f
}

func TestAutoConfirmExecutesTask(t *testing.T) {
	f := autoConfirmFixture(t, true)
	reply := f.processor.Handle(context.Background(), f.inbound("a1", "发布 42"))
	if reply.ErrorCode != "" {
		t.Fatalf("reply = %+v", reply)
	}
	if !strings.Contains(replyPlainText(reply), "已自动确认并提交") {
		t.Fatalf("reply = %q", replyPlainText(reply))
	}
	if pendingConfirmations(t, f) != 0 {
		t.Fatalf("pending confirmations = %d, want 0", pendingConfirmations(t, f))
	}
	tasks, err := f.store.ListTasks(context.Background(), store.TaskFilter{Limit: 10})
	if err != nil || len(tasks) != 1 || tasks[0].Action != "post.publish" {
		t.Fatalf("tasks = %+v err=%v", tasks, err)
	}
	if countAudit(t, f.store, "confirmation.auto_confirmed", store.AuditResultSuccess) != 1 {
		t.Fatal("confirmation.auto_confirmed audit missing")
	}
}

func TestAutoConfirmOffKeepsCode(t *testing.T) {
	f := autoConfirmFixture(t, false)
	reply := f.processor.Handle(context.Background(), f.inbound("a1", "发布 42"))
	if reply.ErrorCode != "" {
		t.Fatalf("reply = %+v", reply)
	}
	if !strings.Contains(replyPlainText(reply), "确认码") {
		t.Fatalf("reply = %q", replyPlainText(reply))
	}
	if pendingConfirmations(t, f) != 1 {
		t.Fatalf("pending confirmations = %d, want 1", pendingConfirmations(t, f))
	}
}

func TestHelpTopic(t *testing.T) {
	if got := helpTopic("发布"); !strings.Contains(got, "发布") {
		t.Fatalf("helpTopic(发布) = %q", got)
	}
	if got := helpTopic("全部"); !strings.Contains(got, "命令") {
		t.Fatalf("helpTopic(全部) missing 命令")
	}
}

func TestAssistantMetaTools(t *testing.T) {
	f, provider := newAIFixture(t, nil)

	provider.Responses = []string{`{"reply":"我查一下用法","tool_call":{"name":"get_help","arguments":{"topic":"发布"}}}`}
	help := f.processor.Handle(context.Background(), f.inbound("h1", "怎么发布文章"))
	if help.ErrorCode != "" || !strings.Contains(replyPlainText(help), "发布") {
		t.Fatalf("help reply = %+v", help)
	}

	provider.Responses = []string{`{"reply":"","tool_call":{"name":"wp_list_sites","arguments":{}}}`}
	sites := f.processor.Handle(context.Background(), f.inbound("h2", "我有哪些站点"))
	if sites.ErrorCode != "" || !strings.Contains(replyPlainText(sites), "可用站点") {
		t.Fatalf("sites reply = %+v", sites)
	}

	provider.Responses = []string{`{"reply":"","tool_call":{"name":"wp_switch_site","arguments":{"site":` + strconv.FormatInt(f.site.ID, 10) + `}}}`}
	switched := f.processor.Handle(context.Background(), f.inbound("h3", "切换到默认站点"))
	if switched.ErrorCode != "" || !strings.Contains(replyPlainText(switched), "已切换") {
		t.Fatalf("switch reply = %+v", switched)
	}
}
