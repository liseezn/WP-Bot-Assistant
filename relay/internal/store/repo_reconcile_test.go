package store

import (
	"context"
	"errors"
	"testing"
)

func reconcileFixtureTask(t *testing.T, st *Store, status string) Task {
	t.Helper()
	ctx := context.Background()
	user, err := st.CreateUser(ctx, "核对用户")
	if err != nil {
		t.Fatalf("CreateUser: %v", err)
	}
	site, err := st.CreateSite(ctx, CreateSiteInput{
		URL: "https://r.example.com", Name: "核对站", RouteSecret: "abcdefghij", CredentialRef: "cred-r",
	})
	if err != nil {
		t.Fatalf("CreateSite: %v", err)
	}
	created, _, err := st.CreateTask(ctx, CreateTaskInput{
		SiteID: site.ID, UserID: user.ID, Action: "post.publish",
		PayloadJSON: `{"post_id":42}`, PayloadHash: "hash", IdempotencyKey: "idem-reconcile-1", MaxAttempts: 3,
	})
	if err != nil {
		t.Fatalf("CreateTask: %v", err)
	}
	if err := st.MarkTaskReconciliation(ctx, created.ID, "TASK_TIMEOUT"); err != nil {
		t.Fatalf("MarkTaskReconciliation: %v", err)
	}
	task, err := st.GetTask(ctx, created.ID)
	if err != nil {
		t.Fatalf("GetTask: %v", err)
	}
	if task.Status != TaskStatusNeedsReconciliation {
		t.Fatalf("task status = %q", task.Status)
	}
	return task
}

func TestRetryTaskRejectsNeedsReconciliation(t *testing.T) {
	st := openMigratedStore(t)
	task := reconcileFixtureTask(t, st, TaskStatusNeedsReconciliation)
	if err := st.RetryTask(context.Background(), task.ID); !errors.Is(err, ErrTaskNotRetryable) {
		t.Fatalf("RetryTask = %v, want ErrTaskNotRetryable", err)
	}
}

func TestMarkTaskReconciledOutcomes(t *testing.T) {
	st := openMigratedStore(t)
	ctx := context.Background()

	task := reconcileFixtureTask(t, st, TaskStatusNeedsReconciliation)
	if err := st.MarkTaskReconciled(ctx, task.ID, "succeeded", ""); err != nil {
		t.Fatalf("MarkTaskReconciled succeeded: %v", err)
	}
	updated, _ := st.GetTask(ctx, task.ID)
	if updated.Status != TaskStatusSucceeded {
		t.Fatalf("status = %q, want succeeded", updated.Status)
	}

	task2 := reconcileFixtureTask(t, st, TaskStatusNeedsReconciliation)
	if err := st.MarkTaskReconciled(ctx, task2.ID, "not_occurred", "未产生副作用"); err != nil {
		t.Fatalf("MarkTaskReconciled not_occurred: %v", err)
	}
	updated2, _ := st.GetTask(ctx, task2.ID)
	if updated2.Status != TaskStatusFailed {
		t.Fatalf("status = %q, want failed", updated2.Status)
	}
	if err := st.RetryTask(ctx, task2.ID); err != nil {
		t.Fatalf("RetryTask after not_occurred: %v", err)
	}

	task3 := reconcileFixtureTask(t, st, TaskStatusNeedsReconciliation)
	if err := st.MarkTaskReconciled(ctx, task3.ID, "unknown", "仍无法判断"); err != nil {
		t.Fatalf("MarkTaskReconciled unknown: %v", err)
	}
	updated3, _ := st.GetTask(ctx, task3.ID)
	if updated3.Status != TaskStatusNeedsReconciliation {
		t.Fatalf("status = %q, want needs_reconciliation", updated3.Status)
	}
}

func TestCancelTask(t *testing.T) {
	st := openMigratedStore(t)
	ctx := context.Background()
	user, _ := st.CreateUser(ctx, "取消用户")
	site, err := st.CreateSite(ctx, CreateSiteInput{
		URL: "https://cancel.example.com", Name: "取消站", RouteSecret: "abcdefghij", CredentialRef: "cred-cancel",
	})
	if err != nil {
		t.Fatalf("CreateSite: %v", err)
	}
	created, _, err := st.CreateTask(ctx, CreateTaskInput{
		SiteID: site.ID, UserID: user.ID, Action: "post.publish",
		PayloadJSON: `{"post_id":1}`, PayloadHash: "hash", IdempotencyKey: "idem-cancel-1", MaxAttempts: 3,
	})
	if err != nil {
		t.Fatalf("CreateTask: %v", err)
	}
	if err := st.CancelTask(ctx, created.ID); err != nil {
		t.Fatalf("CancelTask queued: %v", err)
	}
	updated, _ := st.GetTask(ctx, created.ID)
	if updated.Status != TaskStatusCancelled {
		t.Fatalf("status = %q, want cancelled", updated.Status)
	}
	if err := st.CancelTask(ctx, created.ID); err == nil {
		t.Fatal("cancelling twice should report state conflict")
	}
}
