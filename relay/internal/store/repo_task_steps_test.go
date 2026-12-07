package store

import (
	"context"
	"testing"
)

func TestTaskStepsLifecycle(t *testing.T) {
	st := openMigratedStore(t)
	ctx := context.Background()
	user, _ := st.CreateUser(ctx, "步骤用户")
	site, err := st.CreateSite(ctx, CreateSiteInput{
		URL: "https://steps.example.com", Name: "步骤站", RouteSecret: "abcdefghij", CredentialRef: "cred-steps",
	})
	if err != nil {
		t.Fatalf("CreateSite: %v", err)
	}
	task, _, err := st.CreateTask(ctx, CreateTaskInput{
		SiteID: site.ID, UserID: user.ID, Action: "post.create",
		PayloadJSON: `{}`, PayloadHash: "hash", IdempotencyKey: "idem-steps-1", MaxAttempts: 3,
	})
	if err != nil {
		t.Fatalf("CreateTask: %v", err)
	}
	if err := st.CreateTaskSteps(ctx, task.ID, []TaskStepInput{
		{StepType: "generate_content", InputJSON: `{"topic":"AI"}`},
		{StepType: "create_post"},
		{StepType: "set_seo"},
	}); err != nil {
		t.Fatalf("CreateTaskSteps: %v", err)
	}
	steps, err := st.ListTaskSteps(ctx, task.ID)
	if err != nil || len(steps) != 3 {
		t.Fatalf("steps = %+v err=%v", steps, err)
	}
	if steps[0].StepType != "generate_content" || steps[0].Status != TaskStepPending {
		t.Fatalf("first step = %+v", steps[0])
	}
	if err := st.UpdateTaskStep(ctx, steps[0].ID, TaskStepRunning, "", ""); err != nil {
		t.Fatalf("running: %v", err)
	}
	if err := st.UpdateTaskStep(ctx, steps[0].ID, TaskStepSucceeded, `{"title":"x"}`, ""); err != nil {
		t.Fatalf("succeeded: %v", err)
	}
	if err := st.UpdateTaskStep(ctx, steps[1].ID, TaskStepFailed, "", "WP_UPSTREAM_ERROR"); err != nil {
		t.Fatalf("failed: %v", err)
	}
	steps, _ = st.ListTaskSteps(ctx, task.ID)
	if steps[0].Status != TaskStepSucceeded || steps[0].OutputJSON != `{"title":"x"}` {
		t.Fatalf("step0 = %+v", steps[0])
	}
	if steps[1].Status != TaskStepFailed || steps[1].ErrorCode != "WP_UPSTREAM_ERROR" {
		t.Fatalf("step1 = %+v", steps[1])
	}
	// 幂等：重复写入不产生重复行。
	if err := st.CreateTaskSteps(ctx, task.ID, []TaskStepInput{{StepType: "generate_content"}}); err != nil {
		t.Fatalf("CreateTaskSteps again: %v", err)
	}
	steps, _ = st.ListTaskSteps(ctx, task.ID)
	if len(steps) != 3 {
		t.Fatalf("steps after replay = %d", len(steps))
	}
}
