package relay

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/liseezn/wp-bot-assistant/relay/internal/store"
	"github.com/liseezn/wp-bot-assistant/relay/internal/wpclient"
)

func TestAssistantUpdatesDraftInline(t *testing.T) {
	f, provider := newAIFixture(t, nil)
	f.fake.post = wpclient.Post{
		PostSummary: wpclient.PostSummary{ID: 42, Title: "旧标题", Status: "draft"},
	}
	f.fake.updated = wpclient.Post{
		PostSummary: wpclient.PostSummary{
			ID: 42, Title: "新标题", Status: "draft", ModifiedGMT: "2026-11-29T06:00:00Z",
		},
	}
	provider.Responses = []string{`{"reply":"我来改标题。","tool_call":{"name":"wp_update_post",` +
		`"arguments":{"post_id":42,"title":"新标题"}}}`}

	reply := f.processor.Handle(context.Background(), f.inbound("m1", "把 42 号文章的标题改成新标题"))
	if reply.ErrorCode != "" {
		t.Fatalf("ErrorCode = %q, want empty", reply.ErrorCode)
	}
	text := replyText(reply)
	if !strings.Contains(text, "文章已更新") || !strings.Contains(text, "新标题") {
		t.Fatalf("reply = %q", text)
	}
	if f.fake.lastUpdateID != 42 {
		t.Fatalf("UpdatePost id = %d, want 42", f.fake.lastUpdateID)
	}
	if f.fake.lastUpdateReq.Title == nil || *f.fake.lastUpdateReq.Title != "新标题" {
		t.Fatalf("update title = %v", f.fake.lastUpdateReq.Title)
	}
	if f.fake.lastUpdateReq.Content != nil {
		t.Fatalf("absent content must stay nil, got %v", *f.fake.lastUpdateReq.Content)
	}
	if len(f.fake.lastIdeaKey) != 26 {
		t.Fatalf("idempotency key = %q, want 26 chars", f.fake.lastIdeaKey)
	}
	if pendingConfirmations(t, f) != 0 {
		t.Fatal("draft update must not create a confirmation")
	}
	if countAudit(t, f.store, "tool.executed", store.AuditResultSuccess) != 1 {
		t.Fatal("expected tool.executed audit event")
	}
}

func TestAssistantUpdatePassesExpectedVersion(t *testing.T) {
	f, provider := newAIFixture(t, nil)
	f.fake.post = wpclient.Post{
		PostSummary: wpclient.PostSummary{ID: 42, Title: "草稿", Status: "draft"},
	}
	f.fake.updated = wpclient.Post{
		PostSummary: wpclient.PostSummary{ID: 42, Title: "草稿", Status: "draft"},
	}
	provider.Responses = []string{`{"reply":"好。","tool_call":{"name":"wp_update_post",` +
		`"arguments":{"post_id":42,"excerpt":"新摘要","expected_modified_gmt":"2026-11-29T05:00:00Z"}}}`}

	reply := f.processor.Handle(context.Background(), f.inbound("m1", "把 42 号文章摘要改一下"))
	if reply.ErrorCode != "" {
		t.Fatalf("ErrorCode = %q", reply.ErrorCode)
	}
	if f.fake.lastUpdateVersion != "2026-11-29T05:00:00Z" {
		t.Fatalf("expected version = %q", f.fake.lastUpdateVersion)
	}
	if f.fake.lastUpdateReq.Excerpt == nil || *f.fake.lastUpdateReq.Excerpt != "新摘要" {
		t.Fatalf("excerpt = %v", f.fake.lastUpdateReq.Excerpt)
	}
}

func TestAssistantPublishedUpdateRequiresConfirmation(t *testing.T) {
	f, provider := newAIFixture(t, nil)
	f.fake.post = wpclient.Post{
		PostSummary: wpclient.PostSummary{ID: 42, Title: "已发布文章", Status: "publish"},
	}
	provider.Responses = []string{`{"reply":"这篇已发布，我先发起确认。","tool_call":{"name":"wp_update_post",` +
		`"arguments":{"post_id":42,"content":"<p>新正文</p>"}}}`}

	reply := f.processor.Handle(context.Background(), f.inbound("m1", "把 42 号文章的正文换成新正文"))
	if reply.ErrorCode != "" {
		t.Fatalf("ErrorCode = %q", reply.ErrorCode)
	}
	text := replyText(reply)
	if !strings.Contains(text, "确认码：") || !strings.Contains(text, "变更字段：正文") {
		t.Fatalf("reply = %q", text)
	}
	if f.fake.lastUpdateID != 0 {
		t.Fatal("published update must not write before confirmation")
	}
	if pendingConfirmations(t, f) != 1 {
		t.Fatalf("pending confirmations = %d, want 1", pendingConfirmations(t, f))
	}
	if countAudit(t, f.store, "confirmation.created", store.AuditResultSuccess) != 1 {
		t.Fatal("expected confirmation.created audit event")
	}

	code := extractConfirmationCode(t, text)
	confirmed := f.processor.Handle(context.Background(), f.inbound("m2", "确认 "+code))
	if confirmed.ErrorCode != "" || !strings.Contains(replyText(confirmed), "已受理") {
		t.Fatalf("confirm reply = %+v", confirmed)
	}

	tasks, err := f.store.ListTasks(context.Background(), store.TaskFilter{})
	if err != nil {
		t.Fatalf("ListTasks() error = %v", err)
	}
	if len(tasks) != 1 || tasks[0].Action != actionPostUpdate {
		t.Fatalf("tasks = %+v", tasks)
	}
	var payload updateTaskPayload
	if err := json.Unmarshal([]byte(tasks[0].PayloadJSON), &payload); err != nil {
		t.Fatalf("payload json = %q: %v", tasks[0].PayloadJSON, err)
	}
	if payload.PostID != 42 || payload.Update.Content == nil || *payload.Update.Content != "<p>新正文</p>" {
		t.Fatalf("payload = %+v", payload)
	}

	// Worker 侧执行：确认后由任务队列真正调用 PATCH。
	f.fake.updated = wpclient.Post{
		PostSummary: wpclient.PostSummary{
			ID: 42, Title: "已发布文章", Status: "publish", ModifiedGMT: "2026-11-29T06:10:00Z",
		},
	}
	executor := NewExecutor(f.store, f.cipher, f.processor.cfg, discardLogger(),
		func(string, string, string, string) (WPClient, error) { return f.fake, nil })
	if _, err := executor.Execute(context.Background(), tasks[0]); err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	if f.fake.lastUpdateID != 42 {
		t.Fatalf("executor UpdatePost id = %d, want 42", f.fake.lastUpdateID)
	}
	if f.fake.lastUpdateReq.Content == nil || *f.fake.lastUpdateReq.Content != "<p>新正文</p>" {
		t.Fatalf("executor content = %v", f.fake.lastUpdateReq.Content)
	}
	if f.fake.lastIdeaKey != tasks[0].IdempotencyKey {
		t.Fatalf("executor key = %q, want %q", f.fake.lastIdeaKey, tasks[0].IdempotencyKey)
	}
}

func TestAssistantUpdateTrashedPostPrecheck(t *testing.T) {
	f, provider := newAIFixture(t, nil)
	f.fake.post = wpclient.Post{
		PostSummary: wpclient.PostSummary{ID: 42, Title: "回收站文章", Status: "trash"},
	}
	provider.Responses = []string{`{"reply":"我来改。","tool_call":{"name":"wp_update_post",` +
		`"arguments":{"post_id":42,"title":"新标题"}}}`}

	reply := f.processor.Handle(context.Background(), f.inbound("m1", "把 42 号文章标题改掉"))
	if reply.ErrorCode != "" {
		t.Fatalf("ErrorCode = %q", reply.ErrorCode)
	}
	if !strings.Contains(replyText(reply), "回收站") {
		t.Fatalf("reply = %q", replyText(reply))
	}
	if f.fake.lastUpdateID != 0 || pendingConfirmations(t, f) != 0 {
		t.Fatal("trashed post must not be updated or confirmed")
	}
}

func TestExecutorUpdate(t *testing.T) {
	f := newFixture(t)
	f.fake.updated = wpclient.Post{PostSummary: wpclient.PostSummary{
		ID: 11, Title: "新标题", Status: "draft", ModifiedGMT: "2026-11-29T06:00:00Z",
	}}
	executor := NewExecutor(f.store, f.cipher, f.processor.cfg, discardLogger(),
		func(string, string, string, string) (WPClient, error) { return f.fake, nil })

	task, created, err := f.store.CreateTask(context.Background(), store.CreateTaskInput{
		SiteID: f.site.ID, UserID: f.user.ID,
		Action:      actionPostUpdate,
		PayloadJSON: `{"post_id":11,"update":{"title":"新标题"},"expected_modified_gmt":"2026-11-29T05:00:00Z"}`,
		PayloadHash: "hash-update", IdempotencyKey: "cf_test_update", MaxAttempts: 3,
	})
	if err != nil || !created {
		t.Fatalf("CreateTask() = (%+v, %t, %v)", task, created, err)
	}
	result, err := executor.Execute(context.Background(), task)
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	var decoded map[string]any
	if err := json.Unmarshal([]byte(result), &decoded); err != nil {
		t.Fatalf("result json = %q", result)
	}
	if decoded["title"] != "新标题" {
		t.Fatalf("result = %v", decoded)
	}
	if f.fake.lastUpdateID != 11 || f.fake.lastIdeaKey != "cf_test_update" {
		t.Fatalf("update call id=%d key=%q", f.fake.lastUpdateID, f.fake.lastIdeaKey)
	}
	if f.fake.lastUpdateVersion != "2026-11-29T05:00:00Z" {
		t.Fatalf("expected version = %q", f.fake.lastUpdateVersion)
	}
	if countAudit(t, f.store, "task.succeeded", store.AuditResultSuccess) != 1 {
		t.Fatal("expected task.succeeded audit event")
	}
}
