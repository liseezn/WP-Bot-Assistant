package relay

import (
	"context"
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
