package relay

import (
	"context"
	"strconv"
	"strings"
	"testing"

	"github.com/liseezn/wp-bot-assistant/relay/internal/store"
	"github.com/liseezn/wp-bot-assistant/relay/internal/wpclient"
)

// TestScenarioWriteAttachPublish 覆盖真实使用链路：
// 建草稿 → 记录当前文章 → 追插图 → 裸命令「发布」→ 确认 → Worker 执行发布。
func TestScenarioWriteAttachPublish(t *testing.T) {
	f, provider := newAIFixture(t, nil)
	ctx := context.Background()

	// 1) 模型建草稿。
	f.fake.created = wpclient.Post{PostSummary: wpclient.PostSummary{ID: 77, Title: "缓存入门", Status: "draft"}}
	provider.Responses = []string{`{"reply":"建好了","tool_call":{"name":"wp_create_draft",` +
		`"arguments":{"title":"缓存入门","content":"<p>正文</p>"}}}`}
	reply := f.processor.Handle(ctx, f.inbound("sc-1", "写一篇缓存入门"))
	if reply.ErrorCode != "" {
		t.Fatalf("create reply = %+v", reply)
	}
	if f.fake.lastCreateReq.Title != "缓存入门" {
		t.Fatalf("create req = %+v", f.fake.lastCreateReq)
	}
	if f.fake.lastCreateReq.Status != "draft" {
		t.Fatalf("status = %q, want draft", f.fake.lastCreateReq.Status)
	}
	if current, _ := f.processor.contexts.CurrentPost(ctx, f.principal.ID, f.site.ID); current != 77 {
		t.Fatalf("current post = %d, want 77", current)
	}

	// 2) 指代「这篇文章」追插图（草稿 → 直接执行）。
	f.fake.post = wpclient.Post{PostSummary: wpclient.PostSummary{ID: 77, Title: "缓存入门", Status: "draft"}}
	provider.Responses = []string{`{"reply":"加上了","tool_call":{"name":"wp_attach_image",` +
		`"arguments":{"post_id":77,"url":"https://cdn.example.com/cover.png"}}}`}
	reply = f.processor.Handle(ctx, f.inbound("sc-2", "给这篇文章加封面 https://cdn.example.com/cover.png"))
	if reply.ErrorCode != "" {
		t.Fatalf("attach reply = %+v", reply)
	}
	if f.fake.lastAttachID != 77 || f.fake.lastAttachReq.URL != "https://cdn.example.com/cover.png" {
		t.Fatalf("attach = %d %+v", f.fake.lastAttachID, f.fake.lastAttachReq)
	}

	// 3) 裸命令「发布」回退当前文章 → 确认。
	reply = f.processor.Handle(ctx, f.inbound("sc-3", "发布"))
	text := replyPlainText(reply)
	if pendingConfirmations(t, f) != 1 || !strings.Contains(text, "确认码") {
		t.Fatalf("publish reply = %q pending=%d", text, pendingConfirmations(t, f))
	}
	code := extractConfirmationCode(t, text)

	// 4) 确认 → 任务入队。
	reply = f.processor.Handle(ctx, f.inbound("sc-4", "确认 "+code))
	if reply.ErrorCode != "" || !strings.Contains(replyPlainText(reply), "已受理") {
		t.Fatalf("confirm reply = %+v", reply)
	}
	tasks, err := f.store.ListTasks(ctx, store.TaskFilter{SiteID: f.site.ID, Limit: 5})
	if err != nil || len(tasks) != 1 || tasks[0].Action != actionPostPublish {
		t.Fatalf("tasks = %+v err=%v", tasks, err)
	}

	// 5) Worker 执行：发布打到 WordPress。
	executor := NewExecutor(f.store, f.cipher, f.processor.cfg, f.processor.logger,
		func(url, user, pass, secret string) (WPClient, error) { return f.fake, nil })
	if _, err := executor.Execute(ctx, tasks[0]); err != nil {
		t.Fatalf("execute: %v", err)
	}
	if f.fake.lastPublishID != 77 {
		t.Fatalf("publish id = %d, want 77", f.fake.lastPublishID)
	}

	// 6) 审计链路完整。
	for _, event := range []string{"confirmation.created", "confirmation.consumed"} {
		if countAudit(t, f.store, event, store.AuditResultSuccess) != 1 {
			t.Fatalf("audit %s missing", event)
		}
	}
}

// TestScenarioPlanWorker 覆盖「多步骤计划 → Worker 顺序执行」。
func TestScenarioPlanWorker(t *testing.T) {
	f, provider := newAIFixture(t, nil)
	ctx := context.Background()
	provider.Responses = []string{`{"reply":"我分三步","plan":{"steps":[` +
		`{"type":"create_post","input":{"title":"缓存入门","content":"正文"}},` +
		`{"type":"set_seo","input":{"post_id":88,"seo_title":"缓存入门指南","seo_description":"一文看懂","focus_keyword":"缓存"}},` +
		`{"type":"verify_post","input":{"post_id":88}}]}}`}
	reply := f.processor.Handle(ctx, f.inbound("pl-1", "写一篇缓存入门并设置 SEO"))
	if reply.ErrorCode != "" || !strings.Contains(replyPlainText(reply), "已受理多步骤任务") {
		t.Fatalf("reply = %+v", reply)
	}
	tasks, err := f.store.ListTasks(ctx, store.TaskFilter{SiteID: f.site.ID, Limit: 3})
	if err != nil || len(tasks) != 1 || tasks[0].Action != actionPlanRun {
		t.Fatalf("tasks = %+v err=%v", tasks, err)
	}
	f.fake.post = wpclient.Post{PostSummary: wpclient.PostSummary{ID: 88, Title: "缓存入门", Status: "draft"}}
	executor := NewExecutor(f.store, f.cipher, f.processor.cfg, f.processor.logger,
		func(url, user, pass, secret string) (WPClient, error) { return f.fake, nil })
	if _, err := executor.Execute(ctx, tasks[0]); err != nil {
		t.Fatalf("execute plan: %v", err)
	}
	steps, err := f.store.ListTaskSteps(ctx, tasks[0].ID)
	if err != nil || len(steps) != 3 {
		t.Fatalf("steps = %+v err=%v", steps, err)
	}
	for _, step := range steps {
		if step.Status != store.TaskStepSucceeded {
			t.Fatalf("step %d = %q", step.StepNo, step.Status)
		}
	}
	if f.fake.lastSEOID != 88 {
		t.Fatalf("seo post = %d", f.fake.lastSEOID)
	}

	// 任务详情（微信）能看到步骤进度。
	detail := f.processor.Handle(ctx, f.inbound("pl-2", "任务 "+strconv.FormatInt(tasks[0].ID, 10)))
	if !strings.Contains(replyPlainText(detail), "步骤（3）") {
		t.Fatalf("detail = %q", replyPlainText(detail))
	}
}

// TestScenarioCommentModerationWorker 覆盖「审核评论 → 确认 → Worker 执行」。
func TestScenarioCommentModerationWorker(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	f.fake.comment = wpclient.Comment{ID: 9, Status: "hold", PostTitle: "文章", AuthorName: "访客", Content: "不错的文章"}
	reply := f.processor.Handle(ctx, f.inbound("cm-1", "批准 9"))
	if pendingConfirmations(t, f) != 1 {
		t.Fatalf("pending = %d", pendingConfirmations(t, f))
	}
	code := extractConfirmationCode(t, replyPlainText(reply))
	reply = f.processor.Handle(ctx, f.inbound("cm-2", "确认 "+code))
	if reply.ErrorCode != "" {
		t.Fatalf("confirm = %+v", reply)
	}
	tasks, err := f.store.ListTasks(ctx, store.TaskFilter{SiteID: f.site.ID, Limit: 3})
	if err != nil || len(tasks) != 1 || tasks[0].Action != actionCommentApprove {
		t.Fatalf("tasks = %+v", tasks)
	}
	executor := NewExecutor(f.store, f.cipher, f.processor.cfg, f.processor.logger,
		func(url, user, pass, secret string) (WPClient, error) { return f.fake, nil })
	if _, err := executor.Execute(ctx, tasks[0]); err != nil {
		t.Fatalf("execute comment: %v", err)
	}
	if f.fake.lastModerateID != 9 || f.fake.lastModerateAction != wpclient.CommentApprove {
		t.Fatalf("moderate = %d %q", f.fake.lastModerateID, f.fake.lastModerateAction)
	}
}
