package relay

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/liseezn/wp-bot-assistant/relay/internal/store"
	"github.com/liseezn/wp-bot-assistant/relay/internal/wpclient"
)

func TestValidatePlan(t *testing.T) {
	if err := validatePlan(&assistantPlan{}); err == nil {
		t.Fatal("empty plan must fail")
	}
	tooMany := &assistantPlan{}
	for i := 0; i < 9; i++ {
		tooMany.Steps = append(tooMany.Steps, assistantPlanStep{Type: "create_post", Input: json.RawMessage(`{}`)})
	}
	if err := validatePlan(tooMany); err == nil {
		t.Fatal("9 steps must fail")
	}
	if err := validatePlan(&assistantPlan{Steps: []assistantPlanStep{{Type: "rm_rf", Input: json.RawMessage(`{}`)}}}); err == nil {
		t.Fatal("unsupported type must fail")
	}
	if err := validatePlan(&assistantPlan{Steps: []assistantPlanStep{{Type: "create_post", Input: json.RawMessage(`"x"`)}}}); err == nil {
		t.Fatal("non-object input must fail")
	}
	ok := &assistantPlan{Steps: []assistantPlanStep{
		{Type: "upload_media", Input: json.RawMessage(`{"url":"https://x/a.png"}`)},
		{Type: "create_post", Input: json.RawMessage(`{"title":"t","content":"c"}`)},
		{Type: "set_seo", Input: json.RawMessage(`{"post_id":1}`)},
	}}
	if err := validatePlan(ok); err != nil {
		t.Fatalf("valid plan: %v", err)
	}
}

func TestAssistantPlanCreatesTaskWithSteps(t *testing.T) {
	f, provider := newAIFixture(t, nil)
	provider.Responses = []string{`{"reply":"我分几步来做","plan":{"steps":[` +
		`{"type":"create_post","input":{"title":"标题","content":"正文"}},` +
		`{"type":"set_seo","input":{"post_id":1,"seo_title":"SEO"}}]}}`}
	reply := f.processor.Handle(context.Background(), f.inbound("plan-1", "帮我建文章并设置 SEO"))
	if reply.ErrorCode != "" {
		t.Fatalf("reply = %+v", reply)
	}
	text := replyPlainText(reply)
	if !strings.Contains(text, "已受理多步骤任务") || !strings.Contains(text, "create_post") {
		t.Fatalf("reply = %q", text)
	}
	tasks, err := f.store.ListTasks(context.Background(), store.TaskFilter{SiteID: f.site.ID, Limit: 5})
	if err != nil || len(tasks) != 1 || tasks[0].Action != actionPlanRun {
		t.Fatalf("tasks = %+v err=%v", tasks, err)
	}
	steps, err := f.store.ListTaskSteps(context.Background(), tasks[0].ID)
	if err != nil || len(steps) != 2 || steps[0].StepType != "create_post" {
		t.Fatalf("steps = %+v err=%v", steps, err)
	}
}

func TestExecutorRunsPlanSteps(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	plan := assistantPlan{Steps: []assistantPlanStep{
		{Type: "create_post", Input: json.RawMessage(`{"title":"标题","content":"正文"}`)},
		{Type: "set_seo", Input: json.RawMessage(`{"post_id":7,"seo_title":"SEO"}`)},
	}}
	payload, _ := json.Marshal(plan)
	created, _, err := f.store.CreateTask(ctx, store.CreateTaskInput{
		SiteID: f.site.ID, UserID: f.user.ID, Action: actionPlanRun,
		PayloadJSON: string(payload), PayloadHash: "hash", IdempotencyKey: "idem-plan-exec", MaxAttempts: 3,
	})
	if err != nil {
		t.Fatalf("CreateTask: %v", err)
	}
	if err := f.store.CreateTaskSteps(ctx, created.ID, []store.TaskStepInput{
		{StepType: "create_post", InputJSON: `{"title":"标题","content":"正文"}`},
		{StepType: "set_seo", InputJSON: `{"post_id":7,"seo_title":"SEO"}`},
	}); err != nil {
		t.Fatalf("CreateTaskSteps: %v", err)
	}
	executor := NewExecutor(f.store, f.cipher, f.processor.cfg, f.processor.logger,
		func(url, user, pass, secret string) (WPClient, error) { return f.fake, nil })
	if _, err := executor.Execute(ctx, created); err != nil {
		t.Fatalf("Execute: %v", err)
	}
	steps, _ := f.store.ListTaskSteps(ctx, created.ID)
	for _, step := range steps {
		if step.Status != store.TaskStepSucceeded {
			t.Fatalf("step %d status = %q", step.StepNo, step.Status)
		}
	}
	if f.fake.lastSEOID != 7 {
		t.Fatalf("seo id = %d", f.fake.lastSEOID)
	}
}

func TestExecutorMarksFailedPlanStep(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	plan := assistantPlan{Steps: []assistantPlanStep{
		{Type: "set_seo", Input: json.RawMessage(`{"post_id":7,"seo_title":"SEO"}`)},
	}}
	payload, _ := json.Marshal(plan)
	created, _, err := f.store.CreateTask(ctx, store.CreateTaskInput{
		SiteID: f.site.ID, UserID: f.user.ID, Action: actionPlanRun,
		PayloadJSON: string(payload), PayloadHash: "hash", IdempotencyKey: "idem-plan-fail", MaxAttempts: 3,
	})
	if err != nil {
		t.Fatalf("CreateTask: %v", err)
	}
	if err := f.store.CreateTaskSteps(ctx, created.ID, []store.TaskStepInput{
		{StepType: "set_seo", InputJSON: `{"post_id":7}`},
	}); err != nil {
		t.Fatalf("CreateTaskSteps: %v", err)
	}
	f.fake.seoErr = &wpclient.Error{Code: "WP_UPSTREAM_ERROR", Message: "boom"}
	executor := NewExecutor(f.store, f.cipher, f.processor.cfg, f.processor.logger,
		func(url, user, pass, secret string) (WPClient, error) { return f.fake, nil })
	if _, err := executor.Execute(ctx, created); err == nil {
		t.Fatal("Execute should fail")
	}
	steps, _ := f.store.ListTaskSteps(ctx, created.ID)
	if steps[0].Status != store.TaskStepFailed || steps[0].ErrorCode != "WP_UPSTREAM_ERROR" {
		t.Fatalf("step = %+v", steps[0])
	}
}

func TestPlanMissingFieldAsksBeforeCreatingTask(t *testing.T) {
	f, provider := newAIFixture(t, nil)
	provider.Responses = []string{`{"reply":"我分两步","plan":{"steps":[` +
		`{"type":"create_post","input":{"content":"只有正文"}},` +
		`{"type":"set_seo","input":{"post_id":1}}]}}`}
	reply := f.processor.Handle(context.Background(), f.inbound("plan-miss", "帮我建文章并设置 SEO"))
	if reply.ErrorCode != "" {
		t.Fatalf("reply = %+v", reply)
	}
	text := replyPlainText(reply)
	if !strings.Contains(text, "第 1 步还缺「标题」") {
		t.Fatalf("reply = %q", text)
	}
	tasks, err := f.store.ListTasks(context.Background(), store.TaskFilter{SiteID: f.site.ID, Limit: 5})
	if err != nil || len(tasks) != 0 {
		t.Fatalf("tasks = %+v err=%v, want none", tasks, err)
	}
}

func TestPlanMissingFieldForImage(t *testing.T) {
	plan := &assistantPlan{Steps: []assistantPlanStep{
		{Type: "attach_image", Input: json.RawMessage(`{"post_id":1}`)},
	}}
	if _, field := planMissingField(plan); field != "media_id 或 url" {
		t.Fatalf("field = %q", field)
	}
}

func TestPlanClarificationAnsweredNextMessage(t *testing.T) {
	f, provider := newAIFixture(t, nil)
	ctx := context.Background()
	provider.Responses = []string{`{"reply":"我分两步","plan":{"steps":[` +
		`{"type":"create_post","input":{"content":"正文"}},` +
		`{"type":"set_seo","input":{"post_id":1}}]}}`}
	reply := f.processor.Handle(ctx, f.inbound("cl-1", "帮我建文章并设置 SEO"))
	if !strings.Contains(replyPlainText(reply), "还缺「标题」") {
		t.Fatalf("reply = %q", replyPlainText(reply))
	}
	if pending := f.processor.contexts.PendingClarification(ctx, f.principal.ID, f.site.ID); pending == "" {
		t.Fatal("pending clarification not stored")
	}

	// 下一句直接回答标题 → 补齐并落任务，不再调用模型。
	provider.Responses = nil
	reply = f.processor.Handle(ctx, f.inbound("cl-2", "缓存入门"))
	if reply.ErrorCode != "" {
		t.Fatalf("fill reply = %+v", reply)
	}
	if !strings.Contains(replyPlainText(reply), "已受理多步骤任务") {
		t.Fatalf("reply = %q", replyPlainText(reply))
	}
	tasks, err := f.store.ListTasks(ctx, store.TaskFilter{SiteID: f.site.ID, Limit: 5})
	if err != nil || len(tasks) != 1 {
		t.Fatalf("tasks = %+v err=%v", tasks, err)
	}
	steps, _ := f.store.ListTaskSteps(ctx, tasks[0].ID)
	var input map[string]any
	if err := json.Unmarshal([]byte(steps[0].InputJSON), &input); err != nil {
		t.Fatalf("step input: %v", err)
	}
	if input["title"] != "缓存入门" || input["content"] != "正文" {
		t.Fatalf("step input = %v", input)
	}
	if pending := f.processor.contexts.PendingClarification(ctx, f.principal.ID, f.site.ID); pending != "" {
		t.Fatalf("pending should be cleared, got %q", pending)
	}
}

func TestNewChatClearsPendingClarification(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	f.processor.contexts.SetPendingClarification(ctx, f.principal.ID, f.site.ID, `{"step_no":1,"field":"title","plan":{"steps":[]}}`)
	if reply := f.processor.Handle(ctx, f.inbound("cl-3", "新对话")); reply.ErrorCode != "" {
		t.Fatalf("new chat = %+v", reply)
	}
	if pending := f.processor.contexts.PendingClarification(ctx, f.principal.ID, f.site.ID); pending != "" {
		t.Fatalf("pending after new chat = %q", pending)
	}
}
