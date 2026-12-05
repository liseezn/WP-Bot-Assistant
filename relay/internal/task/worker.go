package task

import (
	"context"
	"errors"
	"log/slog"
	"math/rand/v2"
	"time"

	"github.com/liseezn/wp-bot-assistant/relay/internal/store"
)

// 默认参数与上限。
const (
	DefaultPollInterval      = 2 * time.Second
	DefaultJobTimeout        = 60 * time.Second
	DefaultRecoveryThreshold = 10 * time.Minute
	defaultMaxAttempts       = 5
	defaultBackoffBase       = 2 * time.Second
	maxBackoff               = 5 * time.Minute
	maxRetryAfter            = 30 * time.Minute
)

// Executor 执行一个任务并返回结果 JSON（写库用，不含凭据）。
type Executor interface {
	Execute(ctx context.Context, t store.Task) (resultJSON string, err error)
}

// Worker 是单进程任务执行器。
type Worker struct {
	Store    *store.Store
	Executor Executor
	Logger   *slog.Logger
	Now      func() time.Time
	Jitter   func(span int64) int64 // 测试可注入；nil 时使用 math/rand/v2

	PollInterval      time.Duration
	JobTimeout        time.Duration
	RecoveryThreshold time.Duration
	MaxAttempts       int
	BackoffBase       time.Duration

	// ConfirmExpireInterval > 0 时，Worker 会顺带清理过期确认；0 表示不处理。
	ConfirmExpireInterval time.Duration
	lastConfirmExpire     time.Time
}

// defaults 填充零值字段，保证测试与生产都不依赖隐式默认。
func (w *Worker) defaults() {
	if w.Logger == nil {
		w.Logger = slog.Default()
	}
	if w.Now == nil {
		w.Now = time.Now
	}
	if w.Jitter == nil {
		w.Jitter = func(span int64) int64 {
			if span <= 0 {
				return 0
			}
			return rand.Int64N(span)
		}
	}
	if w.PollInterval <= 0 {
		w.PollInterval = DefaultPollInterval
	}
	if w.JobTimeout <= 0 {
		w.JobTimeout = DefaultJobTimeout
	}
	if w.RecoveryThreshold <= 0 {
		w.RecoveryThreshold = DefaultRecoveryThreshold
	}
	if w.MaxAttempts <= 0 {
		w.MaxAttempts = defaultMaxAttempts
	}
	if w.BackoffBase <= 0 {
		w.BackoffBase = defaultBackoffBase
	}
}

// Run 启动 Worker 主循环：先做崩溃恢复，再持续 claim → execute → 落状态。
// 收到 ctx 取消后返回 nil；单次迭代错误只记录日志，不终止循环。
func (w *Worker) Run(ctx context.Context) error {
	w.defaults()

	recovered, err := w.Recover(ctx)
	if err != nil {
		w.Logger.Error("task recovery failed", "event", "task.recovery_failed", "error", err)
	} else if recovered > 0 {
		w.Logger.Warn("stale running tasks moved to reconciliation",
			"event", "task.reconciliation_required", "count", recovered)
	}

	ticker := time.NewTicker(w.PollInterval)
	defer ticker.Stop()

	for {
		for {
			processed, err := w.RunOnce(ctx)
			if err != nil {
				w.Logger.Error("task worker iteration failed",
					"event", "task.worker_error", "error", err)
				break
			}
			if !processed {
				break
			}
		}
		select {
		case <-ctx.Done():
			return nil
		case <-ticker.C:
		}
	}
}

// Recover 把超时仍处于 running 的任务标记为 NEEDS_RECONCILIATION。
func (w *Worker) Recover(ctx context.Context) (int64, error) {
	now := w.Now().UTC()
	threshold := now.Add(-w.RecoveryThreshold)
	return w.Store.RecoverStaleRunningTasks(ctx, formatTime(threshold), formatTime(now))
}

// RunOnce 领取并执行一个到期任务；返回 false 表示当前没有可执行任务。
func (w *Worker) RunOnce(ctx context.Context) (bool, error) {
	w.defaults()
	now := w.Now().UTC()

	t, ok, err := w.Store.ClaimNextTask(ctx, formatTime(now))
	if err != nil {
		return false, err
	}
	if !ok {
		w.maybeExpireConfirmations(ctx, now)
		return false, nil
	}

	w.Logger.Info("task started",
		"event", "task.started",
		"task_id", t.ID,
		"site_id", t.SiteID,
		"action", t.Action,
		"attempt", t.AttemptCount,
	)

	execCtx, cancel := context.WithTimeout(ctx, w.JobTimeout)
	defer cancel()
	result, execErr := w.safeExecute(execCtx, t)
	// 执行器忽略 ctx 直接返回成功但已超时：远端结果不可判定，按超时处理（进入人工核对）。
	if execErr == nil && execCtx.Err() != nil {
		execErr = execCtx.Err()
	}
	if execErr == nil {
		if err := w.Store.MarkTaskSucceeded(ctx, t.ID, result); err != nil {
			return true, err
		}
		w.Logger.Info("task succeeded",
			"event", "task.succeeded", "task_id", t.ID, "action", t.Action)
		return true, nil
	}

	code, retryable, retryAfter, reconcile := classify(execErr, execCtx)
	if reconcile {
		if err := w.Store.MarkTaskReconciliation(ctx, t.ID, code); err != nil {
			return true, err
		}
		w.Logger.Error("task needs reconciliation",
			"event", "task.reconciliation_required",
			"task_id", t.ID, "action", t.Action, "error_code", code)
		return true, nil
	}

	attempt := t.AttemptCount
	maxAttempts := t.MaxAttempts
	if maxAttempts <= 0 {
		maxAttempts = w.MaxAttempts
	}
	if retryable && attempt < maxAttempts {
		delay := w.retryDelay(attempt, retryAfter)
		next := formatTime(w.Now().UTC().Add(delay))
		if err := w.Store.ScheduleTaskRetry(ctx, t.ID, code, next); err != nil {
			return true, err
		}
		w.Logger.Warn("task retry scheduled",
			"event", "task.retry_scheduled",
			"task_id", t.ID, "action", t.Action,
			"error_code", code, "attempt", attempt, "delay_ms", delay.Milliseconds())
		return true, nil
	}

	failCode := code
	if retryable {
		failCode = CodeTaskRetryExhausted
	}
	if err := w.Store.MarkTaskFailed(ctx, t.ID, failCode); err != nil {
		return true, err
	}
	w.Logger.Error("task failed",
		"event", "task.failed",
		"task_id", t.ID, "action", t.Action,
		"error_code", failCode, "cause", code, "attempt", attempt,
		"error", errorText(execErr))
	return true, nil
}

// errorText 返回错误文案（不含敏感凭据），用于失败日志定位插件侧原因。
func errorText(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

// safeExecute 隔离执行器 panic，避免单个任务打挂整个 Worker。
func (w *Worker) safeExecute(ctx context.Context, t store.Task) (result string, err error) {
	defer func() {
		if recovered := recover(); recovered != nil {
			err = PermanentError(CodeInternal, errors.New("executor panic"))
			w.Logger.Error("task executor panicked",
				"event", "task.executor_panic", "task_id", t.ID, "panic", recovered)
		}
	}()
	return w.Executor.Execute(ctx, t)
}

// classify 把执行错误映射为「错误码、是否可重试、Retry-After、是否需人工核对」。
func classify(err error, execCtx context.Context) (code string, retryable bool, retryAfter time.Duration, reconcile bool) {
	var execErr *ExecError
	if errors.As(err, &execErr) {
		code, retryable, retryAfter = execErr.Code, execErr.Retryable, execErr.RetryAfter
		if code == "" {
			code = CodeTaskFailed
		}
	} else {
		code = CodeTaskFailed
	}

	// 执行超时说明远端可能已经产生副作用但无法确认，必须人工核对，不能自动重发。
	if errors.Is(execCtx.Err(), context.DeadlineExceeded) || errors.Is(err, context.DeadlineExceeded) {
		return CodeTaskTimeout, false, 0, true
	}
	if code == CodeTaskTimeout {
		return code, false, 0, true
	}
	if code == CodeTaskReconcile {
		return code, false, 0, true
	}
	return code, retryable, retryAfter, false
}

// retryDelay 计算下一次执行时间：遵守 Retry-After，否则指数退避并叠加 ±20% 抖动。
func (w *Worker) retryDelay(attempt int, retryAfter time.Duration) time.Duration {
	if retryAfter > 0 {
		return min(retryAfter, maxRetryAfter)
	}
	return Backoff(attempt, w.BackoffBase, w.Jitter)
}

// Backoff 返回指数退避时长：base * 2^(attempt-1)，上限 5 分钟，叠加 ±20% 抖动。
func Backoff(attempt int, base time.Duration, jitter func(span int64) int64) time.Duration {
	if attempt < 1 {
		attempt = 1
	}
	delay := base
	for i := 1; i < attempt && delay < maxBackoff; i++ {
		delay *= 2
	}
	if delay > maxBackoff {
		delay = maxBackoff
	}
	span := int64(delay) / 5 // ±20%
	if span > 0 && jitter != nil {
		delay += time.Duration(jitter(span*2) - span)
	}
	if delay < time.Millisecond {
		delay = time.Millisecond
	}
	return delay
}

// maybeExpireConfirmations 低频清理过期确认，避免待确认记录无限增长。
func (w *Worker) maybeExpireConfirmations(ctx context.Context, now time.Time) {
	if w.ConfirmExpireInterval <= 0 {
		return
	}
	if !w.lastConfirmExpire.IsZero() && now.Sub(w.lastConfirmExpire) < w.ConfirmExpireInterval {
		return
	}
	w.lastConfirmExpire = now
	expired, err := w.Store.ExpireConfirmations(ctx, formatTime(now))
	if err != nil {
		w.Logger.Error("expire confirmations failed",
			"event", "confirmation.expire_failed", "error", err)
		return
	}
	if expired > 0 {
		w.Logger.Info("confirmations expired",
			"event", "confirmation.expired", "count", expired)
	}
}

// formatTime 统一任务时间格式（UTC、毫秒、Z 后缀），与 SQLite 中的存储格式一致。
func formatTime(t time.Time) string {
	return t.UTC().Format("2006-01-02T15:04:05.000Z")
}
