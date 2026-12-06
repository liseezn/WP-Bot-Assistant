package relay

import (
	"context"
	"testing"

	"github.com/liseezn/wp-bot-assistant/relay/internal/store"
	"github.com/liseezn/wp-bot-assistant/relay/internal/wpclient"
)

func reconcileTaskFixture(t *testing.T) (*fixture, store.Task) {
	t.Helper()
	f := newFixture(t)
	ctx := context.Background()
	created, _, err := f.store.CreateTask(ctx, store.CreateTaskInput{
		SiteID: f.site.ID, UserID: f.user.ID, Action: "post.publish",
		PayloadJSON: `{"post_id":42}`, PayloadHash: "hash", IdempotencyKey: "idem-recon-task-1", MaxAttempts: 3,
	})
	if err != nil {
		t.Fatalf("CreateTask: %v", err)
	}
	if err := f.store.MarkTaskReconciliation(ctx, created.ID, "TASK_TIMEOUT"); err != nil {
		t.Fatalf("MarkTaskReconciliation: %v", err)
	}
	task, err := f.store.GetTask(ctx, created.ID)
	if err != nil {
		t.Fatalf("GetTask: %v", err)
	}
	return f, task
}

func TestReconcilePublishTaskSucceeded(t *testing.T) {
	f, task := reconcileTaskFixture(t)
	f.fake.post = wpclient.Post{PostSummary: wpclient.PostSummary{ID: 42, Status: "publish"}}

	result, err := ReconcileTask(context.Background(), f.store, f.cipher, f.processor.cfg,
		f.processor.logger, func(url, user, pass, secret string) (WPClient, error) {
			return f.fake, nil
		}, task.ID)
	if err != nil {
		t.Fatalf("ReconcileTask: %v", err)
	}
	if result.Outcome != ReconcileSucceeded {
		t.Fatalf("outcome = %q detail=%q", result.Outcome, result.Detail)
	}
	updated, _ := f.store.GetTask(context.Background(), task.ID)
	if updated.Status != store.TaskStatusSucceeded {
		t.Fatalf("task status = %q", updated.Status)
	}
}

func TestReconcilePublishTaskNotOccurred(t *testing.T) {
	f, task := reconcileTaskFixture(t)
	f.fake.post = wpclient.Post{PostSummary: wpclient.PostSummary{ID: 42, Status: "draft"}}

	result, err := ReconcileTask(context.Background(), f.store, f.cipher, f.processor.cfg,
		f.processor.logger, func(url, user, pass, secret string) (WPClient, error) {
			return f.fake, nil
		}, task.ID)
	if err != nil {
		t.Fatalf("ReconcileTask: %v", err)
	}
	if result.Outcome != ReconcileNotOccurred {
		t.Fatalf("outcome = %q", result.Outcome)
	}
	updated, _ := f.store.GetTask(context.Background(), task.ID)
	if updated.Status != store.TaskStatusFailed {
		t.Fatalf("task status = %q", updated.Status)
	}
	if err := f.store.RetryTask(context.Background(), task.ID); err != nil {
		t.Fatalf("retry after not_occurred: %v", err)
	}
}

func TestReconcileRejectsRetryForNeedsReconciliation(t *testing.T) {
	f, task := reconcileTaskFixture(t)
	if err := f.store.RetryTask(context.Background(), task.ID); err == nil {
		t.Fatal("RetryTask should reject needs_reconciliation")
	}
}
