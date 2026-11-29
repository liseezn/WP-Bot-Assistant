package task

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/liseezn/wp-bot-assistant/relay/internal/config"
	"github.com/liseezn/wp-bot-assistant/relay/internal/store"
)

type scriptedResult struct {
	result string
	err    error
	panics bool
	delay  time.Duration
}

type scriptedExecutor struct {
	script []scriptedResult
	calls  int
}

func (e *scriptedExecutor) Execute(ctx context.Context, _ store.Task) (string, error) {
	index := e.calls
	e.calls++
	if index >= len(e.script) {
		index = len(e.script) - 1
	}
	step := e.script[index]
	if step.delay > 0 {
		select {
		case <-time.After(step.delay):
		case <-ctx.Done():
			return "", ctx.Err()
		}
	}
	if step.panics {
		panic("boom")
	}
	return step.result, step.err
}

type workerFixture struct {
	store  *store.Store
	site   store.Site
	user   store.User
	now    time.Time
	worker *Worker
	exec   *scriptedExecutor
}

func newWorkerFixture(t *testing.T, script ...scriptedResult) *workerFixture {
	t.Helper()
	cfg := config.Config{
		AppEnv:          config.EnvTest,
		DatabasePath:    filepath.Join(t.TempDir(), "wpbot.db"),
		DBBusyTimeoutMS: 5000,
	}
	st, err := store.Open(cfg)
	if err != nil {
		t.Fatalf("store.Open() error = %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	if _, err := st.MigrateUp(context.Background()); err != nil {
		t.Fatalf("MigrateUp() error = %v", err)
	}
	ctx := context.Background()
	user, err := st.CreateUser(ctx, "任务测试")
	if err != nil {
		t.Fatalf("CreateUser() error = %v", err)
	}
	site, err := st.CreateSite(ctx, store.CreateSiteInput{
		URL: "https://example.com", Name: "示例站", Status: store.SiteStatusActive,
	})
	if err != nil {
		t.Fatalf("CreateSite() error = %v", err)
	}

	exec := &scriptedExecutor{script: script}
	now := time.Date(2026, 11, 29, 6, 0, 0, 0, time.UTC)
	w := &Worker{
		Store:        st,
		Executor:     exec,
		MaxAttempts:  3,
		BackoffBase:  2 * time.Second,
		Now:          func() time.Time { return now },
		PollInterval: time.Second,
		JobTimeout:   time.Second,
		Jitter:       func(int64) int64 { return 0 },
	}
	return &workerFixture{store: st, site: site, user: user, now: now, worker: w, exec: exec}
}

func (f *workerFixture) createTask(t *testing.T, maxAttempts int) store.Task {
	t.Helper()
	task, created, err := f.store.CreateTask(context.Background(), store.CreateTaskInput{
		SiteID: f.site.ID, UserID: f.user.ID,
		Action:         "post.publish",
		PayloadJSON:    `{"post_id":11,"status":"publish"}`,
		PayloadHash:    "hash-1",
		IdempotencyKey: "cf_key_1",
		MaxAttempts:    maxAttempts,
	})
	if err != nil || !created {
		t.Fatalf("CreateTask() = (%+v, %t, %v)", task, created, err)
	}
	return task
}

func (f *workerFixture) getTask(t *testing.T, id int64) store.Task {
	t.Helper()
	task, err := f.store.GetTask(context.Background(), id)
	if err != nil {
		t.Fatalf("GetTask() error = %v", err)
	}
	return task
}

func TestWorkerSuccess(t *testing.T) {
	f := newWorkerFixture(t, scriptedResult{result: `{"id":11,"status":"publish"}`})
	task := f.createTask(t, 3)

	processed, err := f.worker.RunOnce(context.Background())
	if err != nil || !processed {
		t.Fatalf("RunOnce() = (%t, %v)", processed, err)
	}
	got := f.getTask(t, task.ID)
	if got.Status != store.TaskStatusSucceeded {
		t.Fatalf("status = %q, want succeeded", got.Status)
	}
	if got.ResultJSON == nil || *got.ResultJSON == "" {
		t.Fatal("result_json is empty")
	}
	if got.AttemptCount != 1 {
		t.Fatalf("attempt_count = %d, want 1", got.AttemptCount)
	}
	if got.FinishedAt == nil {
		t.Fatal("finished_at is empty")
	}
}

func TestWorkerRetryThenSuccess(t *testing.T) {
	f := newWorkerFixture(t,
		scriptedResult{err: RetryableError("SITE_UNREACHABLE", 0, errors.New("timeout"))},
		scriptedResult{result: `{"id":11}`},
	)
	task := f.createTask(t, 3)

	if _, err := f.worker.RunOnce(context.Background()); err != nil {
		t.Fatalf("first RunOnce error = %v", err)
	}
	got := f.getTask(t, task.ID)
	if got.Status != store.TaskStatusRetryWait {
		t.Fatalf("status = %q, want retry_wait", got.Status)
	}
	if got.NextRunAt == nil {
		t.Fatal("next_run_at is empty")
	}
	if got.LastErrorCode == nil || *got.LastErrorCode != "SITE_UNREACHABLE" {
		t.Fatalf("last_error_code = %v", got.LastErrorCode)
	}

	// 未到 next_run_at 时不应被领取。
	if processed, _ := f.worker.RunOnce(context.Background()); processed {
		t.Fatal("task claimed before next_run_at")
	}
	f.now = f.now.Add(10 * time.Second)
	f.worker.Now = func() time.Time { return f.now }

	if processed, err := f.worker.RunOnce(context.Background()); err != nil || !processed {
		t.Fatalf("second RunOnce() = (%t, %v)", processed, err)
	}
	got = f.getTask(t, task.ID)
	if got.Status != store.TaskStatusSucceeded {
		t.Fatalf("status = %q, want succeeded", got.Status)
	}
	if got.AttemptCount != 2 {
		t.Fatalf("attempt_count = %d, want 2", got.AttemptCount)
	}
}

func TestWorkerRetryExhausted(t *testing.T) {
	f := newWorkerFixture(t, scriptedResult{err: RetryableError("SITE_RATE_LIMITED", 0, errors.New("429"))})
	task := f.createTask(t, 1)

	if _, err := f.worker.RunOnce(context.Background()); err != nil {
		t.Fatalf("RunOnce() error = %v", err)
	}
	got := f.getTask(t, task.ID)
	if got.Status != store.TaskStatusFailed {
		t.Fatalf("status = %q, want failed", got.Status)
	}
	if got.LastErrorCode == nil || *got.LastErrorCode != CodeTaskRetryExhausted {
		t.Fatalf("last_error_code = %v, want %s", got.LastErrorCode, CodeTaskRetryExhausted)
	}
}

func TestWorkerPermanentFailure(t *testing.T) {
	f := newWorkerFixture(t, scriptedResult{err: PermanentError("WP_CAPABILITY_DENIED", errors.New("403"))})
	task := f.createTask(t, 3)

	if _, err := f.worker.RunOnce(context.Background()); err != nil {
		t.Fatalf("RunOnce() error = %v", err)
	}
	got := f.getTask(t, task.ID)
	if got.Status != store.TaskStatusFailed {
		t.Fatalf("status = %q, want failed", got.Status)
	}
	if got.LastErrorCode == nil || *got.LastErrorCode != "WP_CAPABILITY_DENIED" {
		t.Fatalf("last_error_code = %v", got.LastErrorCode)
	}
}

func TestWorkerExecutorPanic(t *testing.T) {
	f := newWorkerFixture(t, scriptedResult{panics: true})
	task := f.createTask(t, 3)

	if _, err := f.worker.RunOnce(context.Background()); err != nil {
		t.Fatalf("RunOnce() error = %v", err)
	}
	got := f.getTask(t, task.ID)
	if got.Status != store.TaskStatusFailed {
		t.Fatalf("status = %q, want failed", got.Status)
	}
	if got.LastErrorCode == nil || *got.LastErrorCode != CodeInternal {
		t.Fatalf("last_error_code = %v", got.LastErrorCode)
	}
}

func TestWorkerTimeoutNeedsReconciliation(t *testing.T) {
	f := newWorkerFixture(t, scriptedResult{result: "ignored", delay: 100 * time.Millisecond})
	f.worker.JobTimeout = 10 * time.Millisecond
	task := f.createTask(t, 3)

	if _, err := f.worker.RunOnce(context.Background()); err != nil {
		t.Fatalf("RunOnce() error = %v", err)
	}
	got := f.getTask(t, task.ID)
	if got.Status != store.TaskStatusNeedsReconciliation {
		t.Fatalf("status = %q, want needs_reconciliation", got.Status)
	}
	if !got.ReconcileRequired {
		t.Fatal("reconcile_required = false")
	}
	if got.LastErrorCode == nil || *got.LastErrorCode != CodeTaskTimeout {
		t.Fatalf("last_error_code = %v", got.LastErrorCode)
	}
}

func TestWorkerRecoverStaleRunning(t *testing.T) {
	f := newWorkerFixture(t, scriptedResult{result: "{}"})
	task := f.createTask(t, 3)
	if _, ok, err := f.store.ClaimNextTask(context.Background(),
		formatTime(f.now)); err != nil || !ok {
		t.Fatalf("ClaimNextTask() = (ok=%t, err=%v)", ok, err)
	}
	// 把 started_at 改到很久以前，模拟进程崩溃后残留的 running 任务。
	old := formatTime(f.now.Add(-time.Hour))
	if _, err := f.store.DB().Exec(`UPDATE tasks SET started_at = ? WHERE id = ?`, old, task.ID); err != nil {
		t.Fatalf("update started_at: %v", err)
	}

	count, err := f.worker.Recover(context.Background())
	if err != nil {
		t.Fatalf("Recover() error = %v", err)
	}
	if count != 1 {
		t.Fatalf("recovered = %d, want 1", count)
	}
	got := f.getTask(t, task.ID)
	if got.Status != store.TaskStatusNeedsReconciliation {
		t.Fatalf("status = %q", got.Status)
	}
}

func TestBackoff(t *testing.T) {
	noJitter := func(int64) int64 { return 0 }
	tests := []struct {
		attempt int
		base    time.Duration
		wantMin time.Duration
		wantMax time.Duration
	}{
		{attempt: 1, base: time.Second, wantMin: 800 * time.Millisecond, wantMax: 1200 * time.Millisecond},
		{attempt: 3, base: time.Second, wantMin: 3200 * time.Millisecond, wantMax: 4800 * time.Millisecond},
		{attempt: 1, base: 0, wantMin: time.Millisecond, wantMax: time.Millisecond},
	}
	for _, tc := range tests {
		got := Backoff(tc.attempt, tc.base, noJitter)
		if got < tc.wantMin || got > tc.wantMax {
			t.Fatalf("Backoff(%d, %s) = %s, want within %s..%s",
				tc.attempt, tc.base, got, tc.wantMin, tc.wantMax)
		}
	}
	// 上限 5 分钟。
	if got := Backoff(20, time.Minute, noJitter); got > maxBackoff {
		t.Fatalf("Backoff cap = %s, want <= %s", got, maxBackoff)
	}
}

func TestFormatTime(t *testing.T) {
	got := formatTime(time.Date(2026, 11, 29, 6, 0, 0, 123000000, time.UTC))
	if got != "2026-11-29T06:00:00.123Z" {
		t.Fatalf("formatTime() = %q", got)
	}
}
