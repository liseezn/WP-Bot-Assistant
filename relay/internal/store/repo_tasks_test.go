package store

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"testing"
)

// newTaskInput 构造一个测试用任务入参；payload 固定为发布意图，便于断言。
func newTaskInput(siteID, userID int64, idempotencyKey, payloadHash string) CreateTaskInput {
	return CreateTaskInput{
		SiteID:         siteID,
		UserID:         userID,
		Action:         "post.publish",
		PayloadJSON:    `{"post_id":42,"status":"publish"}`,
		PayloadHash:    payloadHash,
		IdempotencyKey: idempotencyKey,
	}
}

// mustCreateTask 创建测试任务，失败或未真正插入即终止当前测试。
func mustCreateTask(t *testing.T, st *Store, in CreateTaskInput) Task {
	t.Helper()
	task, created, err := st.CreateTask(context.Background(), in)
	if err != nil {
		t.Fatalf("CreateTask(%q) error = %v", in.IdempotencyKey, err)
	}
	if !created {
		t.Fatalf("CreateTask(%q) created = false, want true", in.IdempotencyKey)
	}
	return task
}

func TestCreateTaskIsIdempotentAndDetectsConflict(t *testing.T) {
	st := openMigratedStore(t)
	ctx := context.Background()
	user := mustCreateUser(t, st, "TaskOwner")
	site := mustCreateSite(t, st, "https://task-create.example", "TaskCreate")

	hash := strings.Repeat("a", 64)
	in := newTaskInput(site.ID, user.ID, "idem-create-1", hash)

	task, created, err := st.CreateTask(ctx, in)
	if err != nil {
		t.Fatalf("CreateTask() error = %v", err)
	}
	if !created {
		t.Fatal("CreateTask() created = false, want true for a new idempotency key")
	}
	if task.ID <= 0 {
		t.Fatalf("ID = %d, want positive", task.ID)
	}
	if task.SiteID != site.ID || task.UserID != user.ID || task.Action != in.Action {
		t.Fatalf("task = %+v, want site %d user %d action %q", task, site.ID, user.ID, in.Action)
	}
	if task.PayloadJSON != in.PayloadJSON || task.PayloadHash != hash {
		t.Fatalf("payload = (%q, %q), want (%q, %q)",
			task.PayloadJSON, task.PayloadHash, in.PayloadJSON, hash)
	}
	if task.Status != TaskStatusQueued {
		t.Fatalf("Status = %q, want %q", task.Status, TaskStatusQueued)
	}
	if task.IdempotencyKey != in.IdempotencyKey {
		t.Fatalf("IdempotencyKey = %q, want %q", task.IdempotencyKey, in.IdempotencyKey)
	}
	if task.AttemptCount != 0 {
		t.Fatalf("AttemptCount = %d, want 0", task.AttemptCount)
	}
	if task.MaxAttempts != defaultTaskMaxAttempts {
		t.Fatalf("MaxAttempts = %d, want default %d", task.MaxAttempts, defaultTaskMaxAttempts)
	}
	if task.NextRunAt != nil || task.ConfirmationID != nil || task.LastErrorCode != nil ||
		task.ResultJSON != nil || task.StartedAt != nil || task.FinishedAt != nil {
		t.Fatalf("nullable fields of a new queued task = %+v, want all nil", task)
	}
	if task.ReconcileRequired {
		t.Fatal("ReconcileRequired = true, want false")
	}
	requireTimestamp(t, "created_at", task.CreatedAt)
	requireTimestamp(t, "updated_at", task.UpdatedAt)
	if got := countRows(t, st, `SELECT COUNT(*) FROM tasks`); got != 1 {
		t.Fatalf("tasks rows = %d, want 1 after first insert", got)
	}

	// 同幂等键、同 payload_hash：复用原任务，不新增行、不刷新 created_at。
	again, created, err := st.CreateTask(ctx, in)
	if err != nil {
		t.Fatalf("second CreateTask() error = %v", err)
	}
	if created {
		t.Fatal("second CreateTask() created = true, want false for an existing idempotency key")
	}
	if again.ID != task.ID {
		t.Fatalf("second ID = %d, want %d (idempotent replay must reuse the task)", again.ID, task.ID)
	}
	if again.CreatedAt != task.CreatedAt {
		t.Fatalf("CreatedAt = %q, want unchanged %q", again.CreatedAt, task.CreatedAt)
	}
	if got := countRows(t, st, `SELECT COUNT(*) FROM tasks`); got != 1 {
		t.Fatalf("tasks rows = %d, want 1 after idempotent replay", got)
	}

	// 同幂等键、不同 payload_hash：参数已变化，必须冲突而不是静默复用。
	conflictIn := in
	conflictIn.PayloadJSON = `{"post_id":42,"status":"draft"}`
	conflictIn.PayloadHash = strings.Repeat("b", 64)
	zero, created, err := st.CreateTask(ctx, conflictIn)
	if !errors.Is(err, ErrTaskConflict) {
		t.Fatalf("CreateTask(conflict) error = %v, want errors.Is(err, ErrTaskConflict)", err)
	}
	if created {
		t.Fatal("CreateTask(conflict) created = true, want false")
	}
	if zero != (Task{}) {
		t.Fatalf("CreateTask(conflict) = %+v, want zero Task", zero)
	}
	if got := countRows(t, st, `SELECT COUNT(*) FROM tasks`); got != 1 {
		t.Fatalf("tasks rows = %d, want 1 after conflict", got)
	}
	stored, err := st.GetTask(ctx, task.ID)
	if err != nil {
		t.Fatalf("GetTask() after conflict error = %v", err)
	}
	if stored.PayloadHash != hash {
		t.Fatalf("stored PayloadHash = %q, want original %q", stored.PayloadHash, hash)
	}

	// 自定义 MaxAttempts 与 NextRunAt 正常落库。
	nextRunAt := "2030-01-01T00:00:00.000Z"
	custom, created, err := st.CreateTask(ctx, CreateTaskInput{
		SiteID:         site.ID,
		UserID:         user.ID,
		Action:         "post.trash",
		PayloadJSON:    `{"post_id":7}`,
		PayloadHash:    strings.Repeat("c", 64),
		IdempotencyKey: "idem-create-2",
		MaxAttempts:    5,
		NextRunAt:      &nextRunAt,
	})
	if err != nil {
		t.Fatalf("CreateTask(custom) error = %v", err)
	}
	if !created {
		t.Fatal("CreateTask(custom) created = false, want true")
	}
	if custom.MaxAttempts != 5 {
		t.Fatalf("MaxAttempts = %d, want 5", custom.MaxAttempts)
	}
	if custom.NextRunAt == nil || *custom.NextRunAt != nextRunAt {
		t.Fatalf("NextRunAt = %v, want %q", custom.NextRunAt, nextRunAt)
	}
}

func TestGetTaskReportsNotFound(t *testing.T) {
	st := openMigratedStore(t)
	if _, err := st.GetTask(context.Background(), 424242); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("GetTask(unknown) error = %v, want errors.Is(err, sql.ErrNoRows)", err)
	}
}

func TestListTasksFiltersAndOrdersDesc(t *testing.T) {
	st := openMigratedStore(t)
	ctx := context.Background()
	user := mustCreateUser(t, st, "ListOwner")
	siteA := mustCreateSite(t, st, "https://list-a.example", "ListA")
	siteB := mustCreateSite(t, st, "https://list-b.example", "ListB")

	first := mustCreateTask(t, st, newTaskInput(siteA.ID, user.ID, "list-1", strings.Repeat("a", 64)))
	second := mustCreateTask(t, st, newTaskInput(siteA.ID, user.ID, "list-2", strings.Repeat("b", 64)))
	third := mustCreateTask(t, st, newTaskInput(siteB.ID, user.ID, "list-3", strings.Repeat("c", 64)))

	all, err := st.ListTasks(ctx, TaskFilter{})
	if err != nil {
		t.Fatalf("ListTasks() error = %v", err)
	}
	if len(all) != 3 {
		t.Fatalf("ListTasks() len = %d, want 3", len(all))
	}
	if all[0].ID != third.ID || all[1].ID != second.ID || all[2].ID != first.ID {
		t.Fatalf("ListTasks() ids = [%d, %d, %d], want [%d, %d, %d] in descending order",
			all[0].ID, all[1].ID, all[2].ID, third.ID, second.ID, first.ID)
	}

	bySite, err := st.ListTasks(ctx, TaskFilter{SiteID: siteA.ID})
	if err != nil {
		t.Fatalf("ListTasks(site) error = %v", err)
	}
	if len(bySite) != 2 || bySite[0].ID != second.ID || bySite[1].ID != first.ID {
		t.Fatalf("ListTasks(site A) = %+v, want [%d, %d]", bySite, second.ID, first.ID)
	}

	byStatus, err := st.ListTasks(ctx, TaskFilter{Status: TaskStatusQueued})
	if err != nil {
		t.Fatalf("ListTasks(queued) error = %v", err)
	}
	if len(byStatus) != 3 {
		t.Fatalf("ListTasks(queued) len = %d, want 3", len(byStatus))
	}

	// 状态迁移后过滤条件必须生效。
	if err := st.MarkTaskFailed(ctx, first.ID, "WP_FORBIDDEN"); err != nil {
		t.Fatalf("MarkTaskFailed() error = %v", err)
	}
	queued, err := st.ListTasks(ctx, TaskFilter{Status: TaskStatusQueued})
	if err != nil {
		t.Fatalf("ListTasks(queued after failure) error = %v", err)
	}
	if len(queued) != 2 || queued[0].ID != third.ID || queued[1].ID != second.ID {
		t.Fatalf("ListTasks(queued after failure) = %+v, want [%d, %d]", queued, third.ID, second.ID)
	}
	failed, err := st.ListTasks(ctx, TaskFilter{Status: TaskStatusFailed})
	if err != nil {
		t.Fatalf("ListTasks(failed) error = %v", err)
	}
	if len(failed) != 1 || failed[0].ID != first.ID {
		t.Fatalf("ListTasks(failed) = %+v, want only task %d", failed, first.ID)
	}

	// 空结果必须是非 nil 切片。
	none, err := st.ListTasks(ctx, TaskFilter{Status: TaskStatusSucceeded})
	if err != nil {
		t.Fatalf("ListTasks(succeeded) error = %v", err)
	}
	if none == nil {
		t.Fatal("ListTasks(succeeded) = nil, want non-nil empty slice")
	}
	if len(none) != 0 {
		t.Fatalf("ListTasks(succeeded) len = %d, want 0", len(none))
	}

	// Limit <= 0 用默认值；Limit=1 只取最新一条。
	limited, err := st.ListTasks(ctx, TaskFilter{Limit: 1})
	if err != nil {
		t.Fatalf("ListTasks(limit 1) error = %v", err)
	}
	if len(limited) != 1 || limited[0].ID != third.ID {
		t.Fatalf("ListTasks(limit 1) = %+v, want only task %d", limited, third.ID)
	}
	defaulted, err := st.ListTasks(ctx, TaskFilter{Limit: -5})
	if err != nil {
		t.Fatalf("ListTasks(limit -5) error = %v", err)
	}
	if len(defaulted) != 3 {
		t.Fatalf("ListTasks(limit -5) len = %d, want 3 (default limit)", len(defaulted))
	}
}

func TestClaimNextTaskPicksLowestIDAndSkipsFuture(t *testing.T) {
	st := openMigratedStore(t)
	ctx := context.Background()
	user := mustCreateUser(t, st, "ClaimOwner")
	site := mustCreateSite(t, st, "https://claim.example", "Claim")

	now := "2026-11-29T07:00:00.000Z"

	// 空队列返回 (zero, false, nil)，不是错误。
	empty, ok, err := st.ClaimNextTask(ctx, now)
	if err != nil {
		t.Fatalf("ClaimNextTask(empty) error = %v", err)
	}
	if ok {
		t.Fatal("ClaimNextTask(empty) ok = true, want false")
	}
	if empty != (Task{}) {
		t.Fatalf("ClaimNextTask(empty) = %+v, want zero Task", empty)
	}

	// 未到 next_run_at 的最小 id 任务不得被领取。
	future := "2026-11-29T08:00:00.000Z"
	futureIn := newTaskInput(site.ID, user.ID, "claim-future", strings.Repeat("a", 64))
	futureIn.NextRunAt = &future
	futureTask := mustCreateTask(t, st, futureIn)
	firstQueued := mustCreateTask(t, st, newTaskInput(site.ID, user.ID, "claim-1", strings.Repeat("b", 64)))
	secondQueued := mustCreateTask(t, st, newTaskInput(site.ID, user.ID, "claim-2", strings.Repeat("c", 64)))

	claimed, ok, err := st.ClaimNextTask(ctx, now)
	if err != nil {
		t.Fatalf("ClaimNextTask() error = %v", err)
	}
	if !ok {
		t.Fatal("ClaimNextTask() ok = false, want true for a due queued task")
	}
	if claimed.ID != firstQueued.ID {
		t.Fatalf("ClaimNextTask() id = %d, want smallest due id %d (future task %d must be skipped)",
			claimed.ID, firstQueued.ID, futureTask.ID)
	}
	if claimed.Status != TaskStatusRunning {
		t.Fatalf("Status = %q, want %q", claimed.Status, TaskStatusRunning)
	}
	if claimed.AttemptCount != 1 {
		t.Fatalf("AttemptCount = %d, want 1 after claim", claimed.AttemptCount)
	}
	if claimed.StartedAt == nil || *claimed.StartedAt != now {
		t.Fatalf("StartedAt = %v, want %q", claimed.StartedAt, now)
	}
	if claimed.UpdatedAt != now {
		t.Fatalf("UpdatedAt = %q, want claim time %q", claimed.UpdatedAt, now)
	}
	if claimed.LastErrorCode != nil {
		t.Fatalf("LastErrorCode = %v, want nil after claim", *claimed.LastErrorCode)
	}

	claimedSecond, ok, err := st.ClaimNextTask(ctx, now)
	if err != nil {
		t.Fatalf("second ClaimNextTask() error = %v", err)
	}
	if !ok || claimedSecond.ID != secondQueued.ID {
		t.Fatalf("second ClaimNextTask() = (%d, %v), want (%d, true)", claimedSecond.ID, ok, secondQueued.ID)
	}

	// 剩下的唯一候选尚未到期：队列视为空。
	if _, ok, err := st.ClaimNextTask(ctx, now); err != nil || ok {
		t.Fatalf("ClaimNextTask(not due) = (ok=%v, err=%v), want (false, nil)", ok, err)
	}
	futureStored, err := st.GetTask(ctx, futureTask.ID)
	if err != nil {
		t.Fatalf("GetTask(future) error = %v", err)
	}
	if futureStored.Status != TaskStatusQueued || futureStored.AttemptCount != 0 {
		t.Fatalf("future task = %+v, want untouched queued task", futureStored)
	}

	// retry_wait 到期后可再次领取，attempt_count 继续自增，上次错误码清空。
	retryAt := "2026-11-29T07:30:00.000Z"
	if err := st.ScheduleTaskRetry(ctx, claimedSecond.ID, "WP_RATE_LIMITED", retryAt); err != nil {
		t.Fatalf("ScheduleTaskRetry() error = %v", err)
	}
	retriedAt := "2026-11-29T07:45:00.000Z"
	retried, ok, err := st.ClaimNextTask(ctx, retriedAt)
	if err != nil {
		t.Fatalf("ClaimNextTask(retry) error = %v", err)
	}
	if !ok || retried.ID != claimedSecond.ID {
		t.Fatalf("ClaimNextTask(retry) = (%d, %v), want (%d, true)", retried.ID, ok, claimedSecond.ID)
	}
	if retried.AttemptCount != 2 {
		t.Fatalf("AttemptCount = %d, want 2 after second claim", retried.AttemptCount)
	}
	if retried.Status != TaskStatusRunning || retried.LastErrorCode != nil {
		t.Fatalf("retried task = %+v, want running with cleared error code", retried)
	}
	if retried.StartedAt == nil || *retried.StartedAt != retriedAt {
		t.Fatalf("StartedAt = %v, want %q", retried.StartedAt, retriedAt)
	}
}

func TestMarkTaskSucceededStoresResultAndFinishedAt(t *testing.T) {
	st := openMigratedStore(t)
	ctx := context.Background()
	user := mustCreateUser(t, st, "SuccessOwner")
	site := mustCreateSite(t, st, "https://success.example", "Success")
	task := mustCreateTask(t, st, newTaskInput(site.ID, user.ID, "success-1", strings.Repeat("a", 64)))

	now := "2026-11-29T07:00:00.000Z"
	if _, ok, err := st.ClaimNextTask(ctx, now); err != nil || !ok {
		t.Fatalf("ClaimNextTask() = (ok=%v, err=%v), want (true, nil)", ok, err)
	}

	result := `{"post_id":42,"link":"https://success.example/?p=42"}`
	if err := st.MarkTaskSucceeded(ctx, task.ID, result); err != nil {
		t.Fatalf("MarkTaskSucceeded() error = %v", err)
	}

	got, err := st.GetTask(ctx, task.ID)
	if err != nil {
		t.Fatalf("GetTask() error = %v", err)
	}
	if got.Status != TaskStatusSucceeded {
		t.Fatalf("Status = %q, want %q", got.Status, TaskStatusSucceeded)
	}
	if got.ResultJSON == nil || *got.ResultJSON != result {
		t.Fatalf("ResultJSON = %v, want %q", got.ResultJSON, result)
	}
	if got.LastErrorCode != nil {
		t.Fatalf("LastErrorCode = %v, want nil after success", *got.LastErrorCode)
	}
	if got.FinishedAt == nil {
		t.Fatal("FinishedAt = nil, want completion timestamp")
	}
	requireTimestamp(t, "finished_at", *got.FinishedAt)
	requireTimestamp(t, "updated_at", got.UpdatedAt)
	if got.ReconcileRequired {
		t.Fatal("ReconcileRequired = true, want false after success")
	}
	if got.StartedAt == nil {
		t.Fatal("StartedAt = nil, want claim timestamp preserved")
	}

	if err := st.MarkTaskSucceeded(ctx, task.ID+9999, "{}"); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("MarkTaskSucceeded(unknown) error = %v, want errors.Is(err, sql.ErrNoRows)", err)
	}
}

func TestMarkTaskFailedRecordsStableErrorCode(t *testing.T) {
	st := openMigratedStore(t)
	ctx := context.Background()
	user := mustCreateUser(t, st, "FailOwner")
	site := mustCreateSite(t, st, "https://fail.example", "Fail")
	task := mustCreateTask(t, st, newTaskInput(site.ID, user.ID, "fail-1", strings.Repeat("a", 64)))

	if _, ok, err := st.ClaimNextTask(ctx, "2026-11-29T07:00:00.000Z"); err != nil || !ok {
		t.Fatalf("ClaimNextTask() = (ok=%v, err=%v), want (true, nil)", ok, err)
	}
	if err := st.MarkTaskFailed(ctx, task.ID, "WP_FORBIDDEN"); err != nil {
		t.Fatalf("MarkTaskFailed() error = %v", err)
	}

	got, err := st.GetTask(ctx, task.ID)
	if err != nil {
		t.Fatalf("GetTask() error = %v", err)
	}
	if got.Status != TaskStatusFailed {
		t.Fatalf("Status = %q, want %q", got.Status, TaskStatusFailed)
	}
	if got.LastErrorCode == nil || *got.LastErrorCode != "WP_FORBIDDEN" {
		t.Fatalf("LastErrorCode = %v, want WP_FORBIDDEN", got.LastErrorCode)
	}
	if got.FinishedAt == nil {
		t.Fatal("FinishedAt = nil, want failure timestamp")
	}
	requireTimestamp(t, "finished_at", *got.FinishedAt)
	if got.ResultJSON != nil {
		t.Fatalf("ResultJSON = %v, want nil for a failed task", *got.ResultJSON)
	}
}

func TestScheduleTaskRetrySetsRetryWait(t *testing.T) {
	st := openMigratedStore(t)
	ctx := context.Background()
	user := mustCreateUser(t, st, "RetryOwner")
	site := mustCreateSite(t, st, "https://retry.example", "Retry")
	task := mustCreateTask(t, st, newTaskInput(site.ID, user.ID, "retry-1", strings.Repeat("a", 64)))

	if _, ok, err := st.ClaimNextTask(ctx, "2026-11-29T07:00:00.000Z"); err != nil || !ok {
		t.Fatalf("ClaimNextTask() = (ok=%v, err=%v), want (true, nil)", ok, err)
	}

	nextRunAt := "2026-11-29T07:05:00.000Z"
	if err := st.ScheduleTaskRetry(ctx, task.ID, "WP_RATE_LIMITED", nextRunAt); err != nil {
		t.Fatalf("ScheduleTaskRetry() error = %v", err)
	}

	got, err := st.GetTask(ctx, task.ID)
	if err != nil {
		t.Fatalf("GetTask() error = %v", err)
	}
	if got.Status != TaskStatusRetryWait {
		t.Fatalf("Status = %q, want %q", got.Status, TaskStatusRetryWait)
	}
	if got.NextRunAt == nil || *got.NextRunAt != nextRunAt {
		t.Fatalf("NextRunAt = %v, want %q", got.NextRunAt, nextRunAt)
	}
	if got.LastErrorCode == nil || *got.LastErrorCode != "WP_RATE_LIMITED" {
		t.Fatalf("LastErrorCode = %v, want WP_RATE_LIMITED", got.LastErrorCode)
	}
	if got.StartedAt != nil {
		t.Fatalf("StartedAt = %v, want nil while waiting for retry", *got.StartedAt)
	}
	if got.FinishedAt != nil {
		t.Fatalf("FinishedAt = %v, want nil while waiting for retry", *got.FinishedAt)
	}
	requireTimestamp(t, "updated_at", got.UpdatedAt)
}

func TestMarkTaskReconciliationSetsFlag(t *testing.T) {
	st := openMigratedStore(t)
	ctx := context.Background()
	user := mustCreateUser(t, st, "ReconcileOwner")
	site := mustCreateSite(t, st, "https://reconcile.example", "Reconcile")
	task := mustCreateTask(t, st, newTaskInput(site.ID, user.ID, "reconcile-1", strings.Repeat("a", 64)))

	if _, ok, err := st.ClaimNextTask(ctx, "2026-11-29T07:00:00.000Z"); err != nil || !ok {
		t.Fatalf("ClaimNextTask() = (ok=%v, err=%v), want (true, nil)", ok, err)
	}
	if err := st.MarkTaskReconciliation(ctx, task.ID, "TASK_TIMEOUT"); err != nil {
		t.Fatalf("MarkTaskReconciliation() error = %v", err)
	}

	got, err := st.GetTask(ctx, task.ID)
	if err != nil {
		t.Fatalf("GetTask() error = %v", err)
	}
	if got.Status != TaskStatusNeedsReconciliation {
		t.Fatalf("Status = %q, want %q", got.Status, TaskStatusNeedsReconciliation)
	}
	if !got.ReconcileRequired {
		t.Fatal("ReconcileRequired = false, want true")
	}
	if got.LastErrorCode == nil || *got.LastErrorCode != "TASK_TIMEOUT" {
		t.Fatalf("LastErrorCode = %v, want TASK_TIMEOUT", got.LastErrorCode)
	}
	if got.FinishedAt == nil {
		t.Fatal("FinishedAt = nil, want reconciliation timestamp")
	}
	requireTimestamp(t, "finished_at", *got.FinishedAt)
}

func TestCancelTaskOnlyForQueuedAndRetryWait(t *testing.T) {
	st := openMigratedStore(t)
	ctx := context.Background()
	user := mustCreateUser(t, st, "CancelOwner")
	site := mustCreateSite(t, st, "https://cancel.example", "Cancel")

	queued := mustCreateTask(t, st, newTaskInput(site.ID, user.ID, "cancel-1", strings.Repeat("a", 64)))
	if err := st.CancelTask(ctx, queued.ID); err != nil {
		t.Fatalf("CancelTask(queued) error = %v", err)
	}
	queuedStored, err := st.GetTask(ctx, queued.ID)
	if err != nil {
		t.Fatalf("GetTask(queued) error = %v", err)
	}
	if queuedStored.Status != TaskStatusCancelled {
		t.Fatalf("Status = %q, want %q", queuedStored.Status, TaskStatusCancelled)
	}

	// retry_wait 也可取消。
	retryTask := mustCreateTask(t, st, newTaskInput(site.ID, user.ID, "cancel-2", strings.Repeat("b", 64)))
	if _, ok, err := st.ClaimNextTask(ctx, "2026-11-29T07:00:00.000Z"); err != nil || !ok {
		t.Fatalf("ClaimNextTask(retry task) = (ok=%v, err=%v), want (true, nil)", ok, err)
	}
	if err := st.ScheduleTaskRetry(ctx, retryTask.ID, "WP_RATE_LIMITED", "2026-11-29T07:05:00.000Z"); err != nil {
		t.Fatalf("ScheduleTaskRetry() error = %v", err)
	}
	if err := st.CancelTask(ctx, retryTask.ID); err != nil {
		t.Fatalf("CancelTask(retry_wait) error = %v", err)
	}
	retryStored, err := st.GetTask(ctx, retryTask.ID)
	if err != nil {
		t.Fatalf("GetTask(retry) error = %v", err)
	}
	if retryStored.Status != TaskStatusCancelled {
		t.Fatalf("Status = %q, want %q", retryStored.Status, TaskStatusCancelled)
	}

	// running 不可取消：错误必须包含当前状态。
	runningTask := mustCreateTask(t, st, newTaskInput(site.ID, user.ID, "cancel-3", strings.Repeat("c", 64)))
	if _, ok, err := st.ClaimNextTask(ctx, "2026-11-29T06:00:00.000Z"); err != nil || !ok {
		t.Fatalf("ClaimNextTask(running task) = (ok=%v, err=%v), want (true, nil)", ok, err)
	}
	err = st.CancelTask(ctx, runningTask.ID)
	if err == nil {
		t.Fatal("CancelTask(running) error = nil, want error")
	}
	if !strings.Contains(err.Error(), TaskStatusRunning) {
		t.Fatalf("CancelTask(running) error = %q, want current status %q in message", err, TaskStatusRunning)
	}
	runningStored, err := st.GetTask(ctx, runningTask.ID)
	if err != nil {
		t.Fatalf("GetTask(running) error = %v", err)
	}
	if runningStored.Status != TaskStatusRunning {
		t.Fatalf("Status = %q, want %q after rejected cancel", runningStored.Status, TaskStatusRunning)
	}

	// 终态不可再次取消；不存在的任务返回包装的 sql.ErrNoRows。
	if err := st.CancelTask(ctx, queued.ID); err == nil || !strings.Contains(err.Error(), TaskStatusCancelled) {
		t.Fatalf("CancelTask(cancelled) error = %v, want error containing %q", err, TaskStatusCancelled)
	}
	if err := st.CancelTask(ctx, queued.ID+9999); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("CancelTask(unknown) error = %v, want errors.Is(err, sql.ErrNoRows)", err)
	}
}

func TestRecoverStaleRunningTasksOnlyReclaimsStaleRunning(t *testing.T) {
	st := openMigratedStore(t)
	ctx := context.Background()
	user := mustCreateUser(t, st, "RecoverOwner")
	site := mustCreateSite(t, st, "https://recover.example", "Recover")

	startedAt := "2026-11-29T07:00:00.000Z"
	staleTask := mustCreateTask(t, st, newTaskInput(site.ID, user.ID, "recover-1", strings.Repeat("a", 64)))
	queuedTask := mustCreateTask(t, st, newTaskInput(site.ID, user.ID, "recover-2", strings.Repeat("b", 64)))

	claimed, ok, err := st.ClaimNextTask(ctx, startedAt)
	if err != nil || !ok {
		t.Fatalf("ClaimNextTask() = (ok=%v, err=%v), want (true, nil)", ok, err)
	}
	if claimed.ID != staleTask.ID {
		t.Fatalf("claimed id = %d, want %d", claimed.ID, staleTask.ID)
	}

	// 阈值等于 started_at：严格小于才回收，因此本次不应命中。
	if recovered, err := st.RecoverStaleRunningTasks(ctx, startedAt, "2026-11-29T07:30:00.000Z"); err != nil {
		t.Fatalf("RecoverStaleRunningTasks(boundary) error = %v", err)
	} else if recovered != 0 {
		t.Fatalf("RecoverStaleRunningTasks(boundary) = %d, want 0", recovered)
	}

	// 阈值晚于 started_at：回收为 needs_reconciliation。
	threshold := "2026-11-29T07:30:00.000Z"
	now := "2026-11-29T08:00:00.000Z"
	recovered, err := st.RecoverStaleRunningTasks(ctx, threshold, now)
	if err != nil {
		t.Fatalf("RecoverStaleRunningTasks() error = %v", err)
	}
	if recovered != 1 {
		t.Fatalf("RecoverStaleRunningTasks() = %d, want 1", recovered)
	}

	recoveredTask, err := st.GetTask(ctx, staleTask.ID)
	if err != nil {
		t.Fatalf("GetTask(stale) error = %v", err)
	}
	if recoveredTask.Status != TaskStatusNeedsReconciliation {
		t.Fatalf("Status = %q, want %q", recoveredTask.Status, TaskStatusNeedsReconciliation)
	}
	if !recoveredTask.ReconcileRequired {
		t.Fatal("ReconcileRequired = false, want true")
	}
	if recoveredTask.LastErrorCode == nil || *recoveredTask.LastErrorCode != taskTimeoutErrorCode {
		t.Fatalf("LastErrorCode = %v, want %q", recoveredTask.LastErrorCode, taskTimeoutErrorCode)
	}
	if recoveredTask.FinishedAt == nil || *recoveredTask.FinishedAt != now {
		t.Fatalf("FinishedAt = %v, want %q", recoveredTask.FinishedAt, now)
	}
	if recoveredTask.UpdatedAt != now {
		t.Fatalf("UpdatedAt = %q, want %q", recoveredTask.UpdatedAt, now)
	}

	// queued 任务不受影响。
	queuedStored, err := st.GetTask(ctx, queuedTask.ID)
	if err != nil {
		t.Fatalf("GetTask(queued) error = %v", err)
	}
	if queuedStored.Status != TaskStatusQueued || queuedStored.ReconcileRequired ||
		queuedStored.LastErrorCode != nil || queuedStored.FinishedAt != nil {
		t.Fatalf("queued task = %+v, want untouched queued task", queuedStored)
	}

	// 再执行一次：没有 running 任务，返回 0。
	if recovered, err := st.RecoverStaleRunningTasks(ctx, "2026-11-29T09:00:00.000Z", "2026-11-29T10:00:00.000Z"); err != nil {
		t.Fatalf("second RecoverStaleRunningTasks() error = %v", err)
	} else if recovered != 0 {
		t.Fatalf("second RecoverStaleRunningTasks() = %d, want 0", recovered)
	}
}
