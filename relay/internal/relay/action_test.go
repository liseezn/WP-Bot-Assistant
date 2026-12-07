package relay

import (
	"context"
	"strconv"
	"strings"
	"testing"

	"github.com/liseezn/wp-bot-assistant/relay/internal/store"
	"github.com/liseezn/wp-bot-assistant/relay/internal/wpclient"
)

func TestCommandWriteDeniedAfterMembershipRevoked(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	f.fake.post = wpclient.Post{PostSummary: wpclient.PostSummary{ID: 42, Status: "draft", Title: "草稿"}}
	if err := f.store.DeleteMembership(ctx, f.site.ID, f.user.ID); err != nil {
		t.Fatalf("DeleteMembership: %v", err)
	}
	reply := f.processor.Handle(ctx, f.inbound("d1", "发布 42"))
	if reply.ErrorCode != "PERM_SITE_SCOPE_DENIED" {
		t.Fatalf("reply = %+v, want PERM_SITE_SCOPE_DENIED", reply)
	}
	if pendingConfirmations(t, f) != 0 {
		t.Fatalf("confirmation created despite revoked access")
	}
}

func TestToolWriteDeniedAfterMembershipRevoked(t *testing.T) {
	f, provider := newAIFixture(t, nil)
	ctx := context.Background()
	if err := f.store.DeleteMembership(ctx, f.site.ID, f.user.ID); err != nil {
		t.Fatalf("DeleteMembership: %v", err)
	}
	provider.Responses = []string{`{"reply":"","tool_call":{"name":"wp_create_draft","arguments":{"title":"t","content":"c"}}}`}
	reply := f.processor.Handle(ctx, f.inbound("d2", "写一篇"))
	if reply.ErrorCode != "PERM_SITE_SCOPE_DENIED" {
		t.Fatalf("reply = %+v, want PERM_SITE_SCOPE_DENIED", reply)
	}
	if f.fake.lastCreateReq.Title != "" {
		t.Fatalf("write executed despite revoked access")
	}
}

func TestExecutorDeniesTaskAfterMembershipRevoked(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	created, _, err := f.store.CreateTask(ctx, store.CreateTaskInput{
		SiteID: f.site.ID, UserID: f.user.ID, Action: actionPostPublish,
		PayloadJSON: `{"post_id":42}`, PayloadHash: "hash", IdempotencyKey: "idem-revoked-exec", MaxAttempts: 3,
	})
	if err != nil {
		t.Fatalf("CreateTask: %v", err)
	}
	if err := f.store.DeleteMembership(ctx, f.site.ID, f.user.ID); err != nil {
		t.Fatalf("DeleteMembership: %v", err)
	}
	executor := NewExecutor(f.store, f.cipher, f.processor.cfg, f.processor.logger,
		func(url, user, pass, secret string) (WPClient, error) { return f.fake, nil })
	if _, err := executor.Execute(ctx, created); err == nil {
		t.Fatal("executor should deny task after membership revoked")
	}
}

func TestActionServiceBothEntriesExecuteSameAction(t *testing.T) {
	// 命令与 AI 工具都走 performWriteAction：草稿上插图应产生同一种审计事件。
	commandFixture, _ := newAIFixture(t, nil)
	commandFixture.fake.post = wpclient.Post{PostSummary: wpclient.PostSummary{ID: 42, Status: "draft", Title: "草稿"}}
	reply := commandFixture.processor.Handle(context.Background(), commandFixture.inbound("cmd-1", "插图 42 1080"))
	if reply.ErrorCode != "" {
		t.Fatalf("command reply = %+v", reply)
	}
	if countAudit(t, commandFixture.store, "post.image_attached", store.AuditResultSuccess) != 1 {
		t.Fatal("command path audit missing")
	}

	toolFixture, provider := newAIFixture(t, nil)
	toolFixture.fake.post = wpclient.Post{PostSummary: wpclient.PostSummary{ID: 42, Status: "draft", Title: "草稿"}}
	provider.Responses = []string{`{"reply":"","tool_call":{"name":"wp_attach_image","arguments":{"post_id":42,"media_id":1080}}}`}
	toolReply := toolFixture.processor.Handle(context.Background(), toolFixture.inbound("tool-1", "给 42 插图"))
	if toolReply.ErrorCode != "" {
		t.Fatalf("tool reply = %+v", toolReply)
	}
	if countAudit(t, toolFixture.store, "post.image_attached", store.AuditResultSuccess) != 1 {
		t.Fatal("tool path audit missing")
	}
}

func TestUpdateBothEntriesShareActionService(t *testing.T) {
	// 已发布文章：命令与工具都应走确认，且不写 WordPress。
	commandFixture := newFixture(t)
	commandFixture.fake.post = wpclient.Post{PostSummary: wpclient.PostSummary{ID: 42, Status: "publish", Title: "已发布"}}
	reply := commandFixture.processor.Handle(context.Background(), commandFixture.inbound("u-cmd", "更新 42|<p>新正文</p>"))
	if reply.ErrorCode != "" {
		t.Fatalf("command reply = %+v", reply)
	}
	if pendingConfirmations(t, commandFixture) != 1 {
		t.Fatalf("command pending = %d, want 1", pendingConfirmations(t, commandFixture))
	}
	if commandFixture.fake.lastUpdateID != 0 {
		t.Fatal("command must not write before confirmation")
	}
	if countAudit(t, commandFixture.store, "confirmation.created", store.AuditResultSuccess) != 1 {
		t.Fatal("confirmation.created audit missing")
	}

	toolFixture, provider := newAIFixture(t, nil)
	toolFixture.fake.post = wpclient.Post{PostSummary: wpclient.PostSummary{ID: 42, Status: "publish", Title: "已发布"}}
	provider.Responses = []string{`{"reply":"好。","tool_call":{"name":"wp_update_post","arguments":{"post_id":42,"content":"<p>新正文</p>"}}}`}
	toolReply := toolFixture.processor.Handle(context.Background(), toolFixture.inbound("u-tool", "改正文"))
	if toolReply.ErrorCode != "" {
		t.Fatalf("tool reply = %+v", toolReply)
	}
	if pendingConfirmations(t, toolFixture) != 1 {
		t.Fatalf("tool pending = %d, want 1", pendingConfirmations(t, toolFixture))
	}
	if toolFixture.fake.lastUpdateID != 0 {
		t.Fatal("tool must not write before confirmation")
	}
}

func TestCommentModerationBothEntriesShareActionService(t *testing.T) {
	// 命令：待审核评论 → 确认，不直接审核。
	commandFixture := newFixture(t)
	commandFixture.fake.comment = wpclient.Comment{ID: 5, Status: "hold", PostTitle: "文章", AuthorName: "访客", Content: "写得好"}
	reply := commandFixture.processor.Handle(context.Background(), commandFixture.inbound("c-cmd", "批准 5"))
	if reply.ErrorCode != "" {
		t.Fatalf("command reply = %+v", reply)
	}
	if pendingConfirmations(t, commandFixture) != 1 {
		t.Fatalf("command pending = %d, want 1", pendingConfirmations(t, commandFixture))
	}
	if commandFixture.fake.lastModerateID != 0 {
		t.Fatal("command must not moderate before confirmation")
	}

	// 工具：同样的评论 → 确认，不直接审核。
	toolFixture, provider := newAIFixture(t, nil)
	toolFixture.fake.comment = wpclient.Comment{ID: 5, Status: "hold", PostTitle: "文章", AuthorName: "访客", Content: "写得好"}
	provider.Responses = []string{`{"reply":"好。","tool_call":{"name":"wp_moderate_comment","arguments":{"comment_id":5,"action":"approve"}}}`}
	toolReply := toolFixture.processor.Handle(context.Background(), toolFixture.inbound("c-tool", "批准这条评论"))
	if toolReply.ErrorCode != "" {
		t.Fatalf("tool reply = %+v", toolReply)
	}
	if pendingConfirmations(t, toolFixture) != 1 {
		t.Fatalf("tool pending = %d, want 1", pendingConfirmations(t, toolFixture))
	}
	if toolFixture.fake.lastModerateID != 0 {
		t.Fatal("tool must not moderate before confirmation")
	}
}

func TestCommentModerationPrecheckSkipsConfirmation(t *testing.T) {
	f := newFixture(t)
	f.fake.comment = wpclient.Comment{ID: 5, Status: "approve", PostTitle: "文章", AuthorName: "访客"}
	reply := f.processor.Handle(context.Background(), f.inbound("c-pre", "批准 5"))
	if reply.ErrorCode != "" {
		t.Fatalf("reply = %+v", reply)
	}
	if pendingConfirmations(t, f) != 0 {
		t.Fatalf("pending = %d, want 0", pendingConfirmations(t, f))
	}
	if !strings.Contains(replyPlainText(reply), "已经处于批准状态") {
		t.Fatalf("reply = %q", replyPlainText(reply))
	}
}

func TestMediaUploadBothEntriesShareActionService(t *testing.T) {
	// 命令：上传前必须确认，摘要含文件名/类型/大小。
	commandFixture := newFixture(t)
	commandFixture.processor.fetchMedia = func(_ context.Context, raw string) ([]byte, string, string, error) {
		return []byte("data"), "cover.png", "image/png", nil
	}
	reply := commandFixture.processor.Handle(context.Background(), commandFixture.inbound("m-cmd", "上传 https://cdn.example.com/cover.png"))
	if reply.ErrorCode != "" {
		t.Fatalf("command reply = %+v", reply)
	}
	text := replyPlainText(reply)
	if pendingConfirmations(t, commandFixture) != 1 || !strings.Contains(text, "cover.png") || !strings.Contains(text, "image/png") {
		t.Fatalf("command reply = %q pending=%d", text, pendingConfirmations(t, commandFixture))
	}

	// 工具：同样只创建确认。
	toolFixture, provider := newAIFixture(t, nil)
	toolFixture.processor.fetchMedia = func(_ context.Context, raw string) ([]byte, string, string, error) {
		return []byte("data"), "cover.png", "image/png", nil
	}
	provider.Responses = []string{`{"reply":"好。","tool_call":{"name":"wp_upload_media","arguments":{"url":"https://cdn.example.com/cover.png"}}}`}
	toolReply := toolFixture.processor.Handle(context.Background(), toolFixture.inbound("m-tool", "上传封面"))
	if toolReply.ErrorCode != "" {
		t.Fatalf("tool reply = %+v", toolReply)
	}
	if pendingConfirmations(t, toolFixture) != 1 {
		t.Fatalf("tool pending = %d, want 1", pendingConfirmations(t, toolFixture))
	}
}

func TestCreateUsesDefaultPostStatusPreference(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	if err := f.store.SetUserContentPreferences(ctx, f.user.ID, "pending", "zh-CN", ""); err != nil {
		t.Fatalf("SetUserContentPreferences: %v", err)
	}
	reply := f.processor.Handle(ctx, f.inbound("pref-1", "新建 偏好测试|正文"))
	if reply.ErrorCode != "" {
		t.Fatalf("reply = %+v", reply)
	}
	if f.fake.lastCreateReq.Status != "pending" {
		t.Fatalf("create status = %q, want pending", f.fake.lastCreateReq.Status)
	}
}

func TestWritingStyleInjectedIntoPrompt(t *testing.T) {
	f, provider := newAIFixture(t, nil)
	ctx := context.Background()
	if err := f.store.SetUserContentPreferences(ctx, f.user.ID, "draft", "zh-CN", "简洁、口语化"); err != nil {
		t.Fatalf("SetUserContentPreferences: %v", err)
	}
	provider.Responses = []string{`{"reply":"好"}`}
	if reply := f.processor.Handle(ctx, f.inbound("style-1", "你好")); reply.ErrorCode != "" {
		t.Fatalf("reply = %+v", reply)
	}
	calls := provider.Calls()
	last := calls[len(calls)-1]
	if !strings.Contains(last.System, "简洁、口语化") {
		t.Fatalf("system prompt missing writing style: %q", last.System)
	}
}

func TestCancelTaskCommand(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	created, _, err := f.store.CreateTask(ctx, store.CreateTaskInput{
		SiteID: f.site.ID, UserID: f.user.ID, Action: actionPostPublish,
		PayloadJSON: `{"post_id":1}`, PayloadHash: "hash", IdempotencyKey: "idem-cancel-cmd", MaxAttempts: 3,
	})
	if err != nil {
		t.Fatalf("CreateTask: %v", err)
	}
	reply := f.processor.Handle(ctx, f.inbound("cancel-1", "取消任务 "+strconv.FormatInt(created.ID, 10)))
	if reply.ErrorCode != "" {
		t.Fatalf("reply = %+v", reply)
	}
	if !strings.Contains(replyPlainText(reply), "已取消") {
		t.Fatalf("reply = %q", replyPlainText(reply))
	}
	updated, _ := f.store.GetTask(ctx, created.ID)
	if updated.Status != store.TaskStatusCancelled {
		t.Fatalf("status = %q", updated.Status)
	}
	if countAudit(t, f.store, "task.cancelled", store.AuditResultSuccess) != 1 {
		t.Fatal("task.cancelled audit missing")
	}
}

func TestCancelTaskCommandUsesCurrentTask(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	created, _, err := f.store.CreateTask(ctx, store.CreateTaskInput{
		SiteID: f.site.ID, UserID: f.user.ID, Action: actionPostPublish,
		PayloadJSON: `{"post_id":1}`, PayloadHash: "hash", IdempotencyKey: "idem-cancel-current", MaxAttempts: 3,
	})
	if err != nil {
		t.Fatalf("CreateTask: %v", err)
	}
	f.processor.contexts.SetCurrentTask(ctx, f.principal.ID, f.site.ID, created.ID)
	reply := f.processor.Handle(ctx, f.inbound("cancel-2", "取消任务"))
	if reply.ErrorCode != "" {
		t.Fatalf("reply = %+v", reply)
	}
	updated, _ := f.store.GetTask(ctx, created.ID)
	if updated.Status != store.TaskStatusCancelled {
		t.Fatalf("status = %q", updated.Status)
	}
}

func TestTaskDetailShowsSteps(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	created, _, err := f.store.CreateTask(ctx, store.CreateTaskInput{
		SiteID: f.site.ID, UserID: f.user.ID, Action: actionPostPublish,
		PayloadJSON: `{"post_id":1}`, PayloadHash: "hash", IdempotencyKey: "idem-steps-detail", MaxAttempts: 3,
	})
	if err != nil {
		t.Fatalf("CreateTask: %v", err)
	}
	if err := f.store.CreateTaskSteps(ctx, created.ID, []store.TaskStepInput{
		{StepType: "generate_content"},
		{StepType: "create_post"},
		{StepType: "set_seo"},
	}); err != nil {
		t.Fatalf("CreateTaskSteps: %v", err)
	}
	reply := f.processor.Handle(ctx, f.inbound("steps-1", "任务 "+strconv.FormatInt(created.ID, 10)))
	if reply.ErrorCode != "" {
		t.Fatalf("reply = %+v", reply)
	}
	text := replyPlainText(reply)
	if !strings.Contains(text, "步骤（3）") || !strings.Contains(text, "create_post") {
		t.Fatalf("reply = %q", text)
	}
}
