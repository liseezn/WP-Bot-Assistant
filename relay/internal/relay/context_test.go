package relay

import (
	"context"
	"strconv"
	"strings"
	"testing"

	"github.com/liseezn/wp-bot-assistant/relay/internal/store"
	"github.com/liseezn/wp-bot-assistant/relay/internal/wpclient"
)

func TestContextServiceIsolationPerSite(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	otherSite, err := f.store.CreateSite(ctx, store.CreateSiteInput{
		URL: "https://other.example.com", Name: "另一站", RouteSecret: "abcdefghij", CredentialRef: "cred-other",
	})
	if err != nil {
		t.Fatalf("CreateSite: %v", err)
	}

	f.processor.contexts.SetCurrentPost(ctx, f.principal.ID, f.site.ID, 66, "post")
	postID, postType := f.processor.contexts.CurrentPost(ctx, f.principal.ID, f.site.ID)
	if postID != 66 || postType != "post" {
		t.Fatalf("site A current post = %d/%q", postID, postType)
	}
	otherID, _ := f.processor.contexts.CurrentPost(ctx, f.principal.ID, otherSite.ID)
	if otherID != 0 {
		t.Fatalf("site B must not inherit current post, got %d", otherID)
	}
}

func TestContextHistoryIsIsolatedPerSite(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	f.processor.contexts.Append(ctx, f.principal.ID, f.site.ID, "站点A的问题", "站点A的回答", "req-1", 5)
	history := f.processor.contexts.History(ctx, f.principal.ID, f.site.ID, 5)
	if len(history) != 2 {
		t.Fatalf("history = %+v", history)
	}
	otherSite, err := f.store.CreateSite(ctx, store.CreateSiteInput{
		URL: "https://other2.example.com", Name: "另一个站", RouteSecret: "abcdefghij", CredentialRef: "cred-other2",
	})
	if err != nil {
		t.Fatalf("CreateSite: %v", err)
	}
	otherHistory := f.processor.contexts.History(ctx, f.principal.ID, otherSite.ID, 5)
	if len(otherHistory) != 0 {
		t.Fatalf("other site history = %+v", otherHistory)
	}
}

func TestNewChatClearsCurrentPost(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	f.processor.contexts.SetCurrentPost(ctx, f.principal.ID, f.site.ID, 88, "post")

	reply := f.processor.Handle(ctx, f.inbound("n1", "新对话"))
	if reply.ErrorCode != "" {
		t.Fatalf("reply = %+v", reply)
	}
	postID, _ := f.processor.contexts.CurrentPost(ctx, f.principal.ID, f.site.ID)
	if postID != 0 {
		t.Fatalf("current post after new chat = %d, want 0", postID)
	}
}

func TestCurrentPostInjectedIntoPrompt(t *testing.T) {
	f, provider := newAIFixture(t, nil)
	ctx := context.Background()
	f.processor.contexts.SetCurrentPost(ctx, f.principal.ID, f.site.ID, 77, "post")
	provider.Responses = []string{`{"reply":"收到"}`}
	reply := f.processor.Handle(ctx, f.inbound("c1", "再改改"))
	if reply.ErrorCode != "" {
		t.Fatalf("reply = %+v", reply)
	}
	calls := provider.Calls()
	if len(calls) == 0 {
		t.Fatal("no ai request recorded")
	}
	last := calls[len(calls)-1]
	if !strings.Contains(last.User, "当前文章：#77") {
		t.Fatalf("prompt = %q", last.User)
	}
}

func TestConfirmSetsCurrentTask(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	f.fake.post = wpclient.Post{PostSummary: wpclient.PostSummary{ID: 42, Status: "draft", Title: "草稿"}}

	proposal := f.processor.Handle(ctx, f.inbound("t-c1", "发布 42"))
	if proposal.ErrorCode != "" {
		t.Fatalf("proposal = %+v", proposal)
	}
	code := extractConfirmationCode(t, replyPlainText(proposal))
	confirmed := f.processor.Handle(ctx, f.inbound("t-c2", "确认 "+code))
	if confirmed.ErrorCode != "" {
		t.Fatalf("confirm = %+v", confirmed)
	}
	taskID := f.processor.contexts.CurrentTask(ctx, f.principal.ID, f.site.ID)
	if taskID <= 0 {
		t.Fatalf("current task = %d, want >0", taskID)
	}
	reply := f.processor.Handle(ctx, f.inbound("t-c3", "任务"))
	if !strings.Contains(replyPlainText(reply), "#"+strconv.FormatInt(taskID, 10)) {
		t.Fatalf("任务 reply = %q", replyPlainText(reply))
	}
}

func TestNewChatClearsCurrentTask(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	f.processor.contexts.SetCurrentTask(ctx, f.principal.ID, f.site.ID, 99)
	if got := f.processor.contexts.CurrentTask(ctx, f.principal.ID, f.site.ID); got != 99 {
		t.Fatalf("current task = %d", got)
	}
	if reply := f.processor.Handle(ctx, f.inbound("t-n1", "新对话")); reply.ErrorCode != "" {
		t.Fatalf("new chat = %+v", reply)
	}
	if got := f.processor.contexts.CurrentTask(ctx, f.principal.ID, f.site.ID); got != 0 {
		t.Fatalf("current task after new chat = %d", got)
	}
}

func TestCurrentTaskInjectedIntoPrompt(t *testing.T) {
	f, provider := newAIFixture(t, nil)
	ctx := context.Background()
	f.processor.contexts.SetCurrentTask(ctx, f.principal.ID, f.site.ID, 55)
	provider.Responses = []string{`{"reply":"好的"}`}
	reply := f.processor.Handle(ctx, f.inbound("t-p1", "刚才那个任务好了吗"))
	if reply.ErrorCode != "" {
		t.Fatalf("reply = %+v", reply)
	}
	calls := provider.Calls()
	last := calls[len(calls)-1]
	if !strings.Contains(last.User, "当前任务：#55") {
		t.Fatalf("prompt = %q", last.User)
	}
}

func TestBarePublishUsesCurrentPost(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	f.fake.post = wpclient.Post{PostSummary: wpclient.PostSummary{ID: 42, Status: "draft", Title: "草稿"}}
	f.processor.contexts.SetCurrentPost(ctx, f.principal.ID, f.site.ID, 42, "post")

	reply := f.processor.Handle(ctx, f.inbound("bp1", "发布"))
	if reply.ErrorCode != "" {
		t.Fatalf("reply = %+v", reply)
	}
	if pendingConfirmations(t, f) != 1 {
		t.Fatalf("pending = %d, want 1 (current post)", pendingConfirmations(t, f))
	}
	if !strings.Contains(replyPlainText(reply), "确认码") {
		t.Fatalf("reply = %q", replyPlainText(reply))
	}
}

func TestBarePublishWithoutCurrentPostAsksWhichOne(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	f.fake.posts = wpclient.PostList{Items: []wpclient.PostSummary{
		{ID: 11, Title: "季度更新", Status: "draft"},
		{ID: 12, Title: "月度总结", Status: "draft"},
	}}
	reply := f.processor.Handle(ctx, f.inbound("bp2", "发布"))
	if reply.ErrorCode != "" {
		t.Fatalf("reply = %+v", reply)
	}
	text := replyPlainText(reply)
	if !strings.Contains(text, "要发布哪一篇") || !strings.Contains(text, "#11") || !strings.Contains(text, "发布 <ID>") {
		t.Fatalf("reply = %q", text)
	}
	if pendingConfirmations(t, f) != 0 {
		t.Fatalf("pending = %d, want 0", pendingConfirmations(t, f))
	}
}

func TestBarePublishWithoutCandidatesGuidesCreate(t *testing.T) {
	f := newFixture(t)
	f.fake.posts = wpclient.PostList{}
	reply := f.processor.Handle(context.Background(), f.inbound("bp3", "发布"))
	if reply.ErrorCode != "" {
		t.Fatalf("reply = %+v", reply)
	}
	if !strings.Contains(replyPlainText(reply), "新建") {
		t.Fatalf("reply = %q", replyPlainText(reply))
	}
}

func TestDynamicToolPromptInjected(t *testing.T) {
	f, provider := newAIFixture(t, nil)
	provider.Responses = []string{`{"reply":"好"}`}
	if reply := f.processor.Handle(context.Background(), f.inbound("dyn-1", "帮我发布这篇文章")); reply.ErrorCode != "" {
		t.Fatalf("reply = %+v", reply)
	}
	calls := provider.Calls()
	last := calls[len(calls)-1]
	if !strings.Contains(last.System, "wp_publish_post") {
		t.Fatalf("system prompt missing publish tool")
	}
	if strings.Contains(last.System, "wp_set_seo") {
		t.Fatalf("system prompt should not include unrelated tools")
	}
}
