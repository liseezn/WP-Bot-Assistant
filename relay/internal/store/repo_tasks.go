package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
)

// 任务状态常量：取值必须与 relay/migrations/0001_init.sql 中 tasks.status 的 CHECK
// 以及 docs/queue-and-recovery.md 的状态机一致。数据库是最后一道校验，应用层只使用
// 这里的常量，避免散落字面量。
const (
	// TaskStatusQueued 表示任务已入队、等待 Worker 领取。
	TaskStatusQueued = "queued"
	// TaskStatusRunning 表示任务已被 Worker 领取并执行中。
	TaskStatusRunning = "running"
	// TaskStatusRetryWait 表示可恢复错误后等待下一次执行时间。
	TaskStatusRetryWait = "retry_wait"
	// TaskStatusSucceeded 表示任务执行成功。
	TaskStatusSucceeded = "succeeded"
	// TaskStatusFailed 表示任务永久失败，不再自动重试。
	TaskStatusFailed = "failed"
	// TaskStatusNeedsReconciliation 表示执行中断且远端结果不确定，需人工核对。
	TaskStatusNeedsReconciliation = "needs_reconciliation"
	// TaskStatusCancelled 表示任务在排队阶段被取消。
	TaskStatusCancelled = "cancelled"
)

// ErrTaskConflict 表示幂等键已存在但 payload_hash 不同：同一业务动作的参数已经变化，
// 不得把旧任务当作「相同请求」复用（docs/queue-and-recovery.md「幂等边界」）。
var ErrTaskConflict = errors.New("store: task idempotency conflict")

// errTaskStateConflict 表示任务当前状态不允许执行该状态迁移（如取消一个运行中的任务）。
// 错误信息会带上当前状态，便于调用方转成稳定错误码与排障。
var errTaskStateConflict = errors.New("task is not in a state that allows this transition")

// 任务仓储的默认值与上限（docs/queue-and-recovery.md）。
const (
	// defaultTaskMaxAttempts 是 CreateTask 未指定 MaxAttempts 时的最大尝试次数
	// （与 0001_init.sql 中 max_attempts 的占位默认值一致，实际以策略配置为准）。
	defaultTaskMaxAttempts = 3
	// defaultTaskListLimit 是 ListTasks 未指定 Limit 时的默认页大小。
	defaultTaskListLimit = 20
	// maxTaskListLimit 是 ListTasks 单次返回行数上限，避免一次查询把队列全部拉进内存。
	maxTaskListLimit = 200
	// claimTaskAttempts 是 ClaimNextTask「SELECT → UPDATE」竞争重试次数上限。
	claimTaskAttempts = 3
	// taskTimeoutErrorCode 是超时任务的稳定错误码（docs/error-codes.md 任务域）。
	taskTimeoutErrorCode = "TASK_TIMEOUT"
)

// taskColumns 是 tasks 表的读取列列表（列名为常量拼接，不接受外部输入）。
const taskColumns = `id, site_id, user_id, action, payload_json, payload_hash, status, idempotency_key,
	attempt_count, max_attempts, next_run_at, confirmation_id, last_error_code, result_json,
	started_at, finished_at, reconcile_required, created_at, updated_at`

// sqlNowExpression 是 SQLite 侧 UTC now 表达式：毫秒精度、Z 后缀，与 0001_init.sql
// 中时间列默认值的表达式一致。
//
// 约束：本层不调用 time.Now，凡是签名不接收 now 的状态写入（MarkTaskSucceeded /
// MarkTaskFailed / ScheduleTaskRetry / MarkTaskReconciliation / CancelTask /
// CancelConfirmation）都让数据库在同一个写语句内取时间，保证 updated_at 与
// finished_at / consumed_at 同源；确认仓储复用本常量。
const sqlNowExpression = `strftime('%Y-%m-%dT%H:%M:%fZ','now')`

// Task 是持久化任务队列中的一条任务（tasks 表）。
// 时间字段均为 UTC ISO-8601 文本（毫秒 + Z 后缀），由数据库或调用方写入。
type Task struct {
	ID                int64
	SiteID            int64
	UserID            int64
	Action            string
	PayloadJSON       string
	PayloadHash       string
	Status            string
	IdempotencyKey    string
	AttemptCount      int
	MaxAttempts       int
	NextRunAt         *string
	ConfirmationID    *int64
	LastErrorCode     *string
	ResultJSON        *string
	StartedAt         *string
	FinishedAt        *string
	ReconcileRequired bool
	CreatedAt         string
	UpdatedAt         string
}

// CreateTaskInput 是新建任务的入参。
// MaxAttempts <= 0 时使用 defaultTaskMaxAttempts；时间列由数据库默认值生成
// （签名不接收 now，本层不调用 time.Now）。PayloadJSON 由调用方保证是合法 JSON。
type CreateTaskInput struct {
	SiteID         int64
	UserID         int64
	Action         string
	PayloadJSON    string
	PayloadHash    string
	IdempotencyKey string
	MaxAttempts    int
	NextRunAt      *string
	ConfirmationID *int64
}

// TaskFilter 是任务列表的过滤条件；零值表示「全部状态、全部站点、默认页大小」。
type TaskFilter struct {
	Status string // 空表示全部
	SiteID int64  // 0 表示不过滤
	Limit  int    // <=0 时用 20，最大 200
}

// execQueryer 抽象 *sql.DB 与 *sql.Tx 的最小读写能力。
//
// 存在原因：确认消费要求「校验确认 + 创建任务」在同一个事务内完成，而任务创建本身
// 又必须是幂等的，因此幂等插入逻辑需要在 *sql.DB（自动提交）与 *sql.Tx 之间复用，
// 不能在事务里再调用会自行开事务的公开方法。
type execQueryer interface {
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

// CreateTask 幂等创建任务。
//
// 幂等依据是 tasks.idempotency_key 唯一约束（docs/queue-and-recovery.md「幂等边界」）：
//   - 幂等键不存在：插入 status=queued、attempt_count=0，返回 (task, true, nil)；
//   - 幂等键已存在且 payload_hash 相同：返回已存在任务 (task, false, nil)，不重复插入；
//   - 幂等键已存在但 payload_hash 不同：参数已变化，返回 (Task{}, false, ErrTaskConflict)。
func (s *Store) CreateTask(ctx context.Context, in CreateTaskInput) (Task, bool, error) {
	task, created, err := createTask(ctx, s.db, in)
	if err != nil {
		return Task{}, false, fmt.Errorf("store: create task: %w", err)
	}
	return task, created, nil
}

// GetTask 按内部主键读取任务；不存在时返回包装的 sql.ErrNoRows。
func (s *Store) GetTask(ctx context.Context, id int64) (Task, error) {
	task, err := taskByID(ctx, s.db, id)
	if err != nil {
		return Task{}, fmt.Errorf("store: get task: %w", err)
	}
	return task, nil
}

// ListTasks 按过滤条件返回任务，固定按 id 倒序（最新任务在前）。
//
// Status 为空表示不过滤状态；SiteID 为 0 表示不过滤站点；Limit <= 0 用默认值 20，
// 上限 200。没有结果时返回非 nil 空切片，调用方可直接 range。
func (s *Store) ListTasks(ctx context.Context, filter TaskFilter) ([]Task, error) {
	limit := filter.Limit
	if limit <= 0 {
		limit = defaultTaskListLimit
	}
	if limit > maxTaskListLimit {
		limit = maxTaskListLimit
	}

	conditions := make([]string, 0, 2)
	args := make([]any, 0, 3)
	if filter.Status != "" {
		conditions = append(conditions, "status = ?")
		args = append(args, filter.Status)
	}
	if filter.SiteID > 0 {
		conditions = append(conditions, "site_id = ?")
		args = append(args, filter.SiteID)
	}

	query := `SELECT ` + taskColumns + ` FROM tasks`
	if len(conditions) > 0 {
		query += " WHERE " + strings.Join(conditions, " AND ")
	}
	query += " ORDER BY id DESC LIMIT ?"
	args = append(args, limit)

	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("store: list tasks: %w", err)
	}
	defer rows.Close()

	tasks := make([]Task, 0)
	for rows.Next() {
		task, err := scanTask(rows)
		if err != nil {
			return nil, fmt.Errorf("store: list tasks: %w", err)
		}
		tasks = append(tasks, task)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("store: list tasks: %w", err)
	}
	return tasks, nil
}

// ClaimNextTask 在一个事务内领取下一个可执行任务。
//
// 候选条件：status IN (queued, retry_wait) 且 next_run_at 为空或已到期，按 id 升序取最小一条。
// 领取动作：UPDATE 为 running、attempt_count=attempt_count+1、started_at=now、
// updated_at=now、last_error_code=NULL，返回更新后的任务。
//
// SQLite 的 UPDATE ... ORDER BY ... LIMIT 不保证可用，因此先 SELECT id 再按
// WHERE id=? AND status IN (...) 更新：若状态在两步之间被改变（RowsAffected=0），
// 重新挑选候选项，最多 claimTaskAttempts 次。队列为空时返回 (Task{}, false, nil)。
func (s *Store) ClaimNextTask(ctx context.Context, now string) (Task, bool, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return Task{}, false, fmt.Errorf("store: claim next task: %w", err)
	}
	// 未提交事务统一回滚：成功路径已 Commit，此时 Rollback 只返回 sql.ErrTxDone。
	defer func() { _ = tx.Rollback() }()

	for attempt := 0; attempt < claimTaskAttempts; attempt++ {
		var id int64
		err := tx.QueryRowContext(ctx,
			`SELECT id
			   FROM tasks
			  WHERE status IN (?, ?) AND (next_run_at IS NULL OR next_run_at <= ?)
			  ORDER BY id
			  LIMIT 1`,
			TaskStatusQueued, TaskStatusRetryWait, now,
		).Scan(&id)
		if errors.Is(err, sql.ErrNoRows) {
			return Task{}, false, nil
		}
		if err != nil {
			return Task{}, false, fmt.Errorf("store: claim next task: %w", err)
		}

		result, err := tx.ExecContext(ctx,
			`UPDATE tasks
			    SET status          = ?,
			        attempt_count   = attempt_count + 1,
			        started_at      = ?,
			        updated_at      = ?,
			        last_error_code = NULL
			  WHERE id = ? AND status IN (?, ?)`,
			TaskStatusRunning, now, now, id, TaskStatusQueued, TaskStatusRetryWait,
		)
		if err != nil {
			return Task{}, false, fmt.Errorf("store: claim next task: %w", err)
		}
		affected, err := result.RowsAffected()
		if err != nil {
			return Task{}, false, fmt.Errorf("store: claim next task: %w", err)
		}
		if affected != 1 {
			// 候选行的状态在 SELECT 与 UPDATE 之间变化：重试挑下一个候选。
			continue
		}

		task, err := taskByID(ctx, tx, id)
		if err != nil {
			return Task{}, false, fmt.Errorf("store: claim next task: %w", err)
		}
		if err := tx.Commit(); err != nil {
			return Task{}, false, fmt.Errorf("store: claim next task: %w", err)
		}
		return task, true, nil
	}

	// 连续竞争失败：按「队列暂时为空」处理，下一轮轮询再试，不放大错误。
	return Task{}, false, nil
}

// MarkTaskSucceeded 把任务标记为成功并保存结果摘要。
//
// resultJSON 只应保存排障所需的最小结果摘要（不含正文与凭据）；空字符串写 NULL。
// last_error_code 清空，reconcile_required 复位为 0。
func (s *Store) MarkTaskSucceeded(ctx context.Context, id int64, resultJSON string) error {
	return s.updateTask(ctx, "mark task succeeded",
		`UPDATE tasks
		    SET status             = ?,
		        result_json        = ?,
		        last_error_code    = NULL,
		        finished_at        = `+sqlNowExpression+`,
		        updated_at         = `+sqlNowExpression+`,
		        reconcile_required = 0
		  WHERE id = ?`,
		TaskStatusSucceeded, nullableString(resultJSON), id,
	)
}

// MarkTaskFailed 把任务标记为永久失败并记录稳定错误码。
// 错误码来自 docs/error-codes.md，不得拼接凭据、正文或响应内容。
func (s *Store) MarkTaskFailed(ctx context.Context, id int64, errorCode string) error {
	return s.updateTask(ctx, "mark task failed",
		`UPDATE tasks
		    SET status          = ?,
		        last_error_code = ?,
		        finished_at     = `+sqlNowExpression+`,
		        updated_at      = `+sqlNowExpression+`
		  WHERE id = ?`,
		TaskStatusFailed, nullableString(errorCode), id,
	)
}

// ScheduleTaskRetry 把任务安排为 retry_wait。
//
// nextRunAt 由调用方按指数退避与 Retry-After 计算（docs/queue-and-recovery.md「重试」）；
// started_at 清空，表示本轮执行已结束，等待下一轮领取。
func (s *Store) ScheduleTaskRetry(ctx context.Context, id int64, errorCode, nextRunAt string) error {
	return s.updateTask(ctx, "schedule task retry",
		`UPDATE tasks
		    SET status          = ?,
		        last_error_code = ?,
		        next_run_at     = ?,
		        started_at      = NULL,
		        updated_at      = `+sqlNowExpression+`
		  WHERE id = ?`,
		TaskStatusRetryWait, nullableString(errorCode), nextRunAt, id,
	)
}

// MarkTaskReconciliation 把任务标记为 needs_reconciliation（远端结果不确定，需人工核对）。
// reconcile_required 置 1：崩溃恢复与执行超时都走这里，标记与状态保持一致。
func (s *Store) MarkTaskReconciliation(ctx context.Context, id int64, errorCode string) error {
	return s.updateTask(ctx, "mark task reconciliation",
		`UPDATE tasks
		    SET status             = ?,
		        reconcile_required = 1,
		        last_error_code    = ?,
		        finished_at        = `+sqlNowExpression+`,
		        updated_at         = `+sqlNowExpression+`
		  WHERE id = ?`,
		TaskStatusNeedsReconciliation, nullableString(errorCode), id,
	)
}

// CancelTask 取消一个尚未开始执行的任务。
//
// 只允许 queued / retry_wait：running 已可能产生远端副作用，必须由执行路径落
// needs_reconciliation / failed；已终结状态不可回退。不满足条件时返回的包装错误
// 带上当前状态，便于调用方转成稳定错误码与排障。
func (s *Store) CancelTask(ctx context.Context, id int64) error {
	result, err := s.db.ExecContext(ctx,
		`UPDATE tasks
		    SET status     = ?,
		        updated_at = `+sqlNowExpression+`
		  WHERE id = ? AND status IN (?, ?)`,
		TaskStatusCancelled, id, TaskStatusQueued, TaskStatusRetryWait,
	)
	if err != nil {
		return fmt.Errorf("store: cancel task: %w", err)
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return fmt.Errorf("store: cancel task: %w", err)
	}
	if affected == 1 {
		return nil
	}

	// 未命中：区分「任务不存在」与「状态不允许取消」。
	status, statusErr := s.taskStatusByID(ctx, id)
	if errors.Is(statusErr, sql.ErrNoRows) {
		return fmt.Errorf("store: cancel task: %w", sql.ErrNoRows)
	}
	if statusErr != nil {
		return fmt.Errorf("store: cancel task: %w", statusErr)
	}
	return fmt.Errorf("store: cancel task: task %d in status %q: %w", id, status, errTaskStateConflict)
}

// RecoverStaleRunningTasks 把卡在 running 且开始时间早于 threshold 的任务改为
// needs_reconciliation（崩溃恢复，docs/queue-and-recovery.md「崩溃恢复」）。
//
// 只处理 running：queued / retry_wait 不需要恢复，已终结状态不得覆盖。
// 返回实际受影响行数。threshold 与 now 均由调用方提供，本层不生成时间。
func (s *Store) RecoverStaleRunningTasks(ctx context.Context, threshold, now string) (int64, error) {
	result, err := s.db.ExecContext(ctx,
		`UPDATE tasks
		    SET status             = ?,
		        reconcile_required = 1,
		        last_error_code    = ?,
		        finished_at        = ?,
		        updated_at         = ?
		  WHERE status = ? AND started_at IS NOT NULL AND started_at < ?`,
		TaskStatusNeedsReconciliation, taskTimeoutErrorCode, now, now,
		TaskStatusRunning, threshold,
	)
	if err != nil {
		return 0, fmt.Errorf("store: recover stale running tasks: %w", err)
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return 0, fmt.Errorf("store: recover stale running tasks: %w", err)
	}
	return affected, nil
}

// createTask 是 CreateTask 的幂等插入实现，可在 *sql.DB 或 *sql.Tx 上复用。
// 返回的 error 不做包装，由公开方法补操作上下文；幂等冲突返回 ErrTaskConflict。
func createTask(ctx context.Context, q execQueryer, in CreateTaskInput) (Task, bool, error) {
	maxAttempts := in.MaxAttempts
	if maxAttempts <= 0 {
		maxAttempts = defaultTaskMaxAttempts
	}

	// created_at / updated_at 不显式写入：签名不接收 now，使用 0001_init.sql 的列默认值。
	result, err := q.ExecContext(ctx,
		`INSERT INTO tasks
		     (site_id, user_id, action, payload_json, payload_hash, status, idempotency_key,
		      attempt_count, max_attempts, next_run_at, confirmation_id)
		 VALUES (?, ?, ?, ?, ?, ?, ?, 0, ?, ?, ?)
		 ON CONFLICT (idempotency_key) DO NOTHING`,
		in.SiteID, in.UserID, in.Action, in.PayloadJSON, in.PayloadHash,
		TaskStatusQueued, in.IdempotencyKey, maxAttempts,
		stringValue(in.NextRunAt), int64Value(in.ConfirmationID),
	)
	if err != nil {
		return Task{}, false, err
	}

	affected, err := result.RowsAffected()
	if err != nil {
		return Task{}, false, err
	}
	if affected == 0 {
		// 幂等键已存在：同一参数复用原任务，参数不同视为冲突，不静默覆盖。
		existing, err := taskByIdempotencyKey(ctx, q, in.IdempotencyKey)
		if err != nil {
			return Task{}, false, err
		}
		if existing.PayloadHash != in.PayloadHash {
			return Task{}, false, ErrTaskConflict
		}
		return existing, false, nil
	}

	id, err := result.LastInsertId()
	if err != nil {
		return Task{}, false, err
	}
	task, err := taskByID(ctx, q, id)
	if err != nil {
		return Task{}, false, err
	}
	return task, true, nil
}

// taskByID 读取单行任务，不做错误包装（由调用方补充操作上下文）。
func taskByID(ctx context.Context, q execQueryer, id int64) (Task, error) {
	return scanTask(q.QueryRowContext(ctx, `SELECT `+taskColumns+` FROM tasks WHERE id = ?`, id))
}

// taskByIdempotencyKey 按唯一键读取已存在任务，不做错误包装。
func taskByIdempotencyKey(ctx context.Context, q execQueryer, key string) (Task, error) {
	return scanTask(q.QueryRowContext(ctx,
		`SELECT `+taskColumns+` FROM tasks WHERE idempotency_key = ?`, key))
}

// taskStatusByID 只读取任务状态，用于报错时回显当前状态。
func (s *Store) taskStatusByID(ctx context.Context, id int64) (string, error) {
	var status string
	err := s.db.QueryRowContext(ctx, `SELECT status FROM tasks WHERE id = ?`, id).Scan(&status)
	return status, err
}

// updateTask 执行一条任务状态更新语句，并要求恰好命中一行。
//
// 无命中时返回包装的 sql.ErrNoRows：调用方不能用「更新成功」掩盖「任务不存在」。
// SQL 由本包常量拼接而成，不接受外部输入。
func (s *Store) updateTask(ctx context.Context, operation, query string, args ...any) error {
	result, err := s.db.ExecContext(ctx, query, args...)
	if err != nil {
		return fmt.Errorf("store: %s: %w", operation, err)
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return fmt.Errorf("store: %s: %w", operation, err)
	}
	if affected == 0 {
		return fmt.Errorf("store: %s: %w", operation, sql.ErrNoRows)
	}
	return nil
}

// scanTask 把一行 tasks 记录扫描为 Task，NULL 列映射为 nil 指针。
func scanTask(scanner rowScanner) (Task, error) {
	var (
		task              Task
		nextRunAt         sql.NullString
		confirmationID    sql.NullInt64
		lastErrorCode     sql.NullString
		resultJSON        sql.NullString
		startedAt         sql.NullString
		finishedAt        sql.NullString
		reconcileRequired int64
	)
	err := scanner.Scan(
		&task.ID, &task.SiteID, &task.UserID, &task.Action, &task.PayloadJSON, &task.PayloadHash,
		&task.Status, &task.IdempotencyKey, &task.AttemptCount, &task.MaxAttempts,
		&nextRunAt, &confirmationID, &lastErrorCode, &resultJSON,
		&startedAt, &finishedAt, &reconcileRequired, &task.CreatedAt, &task.UpdatedAt,
	)
	if err != nil {
		return Task{}, err
	}
	task.NextRunAt = stringPtrOrNil(nextRunAt)
	if confirmationID.Valid {
		id := confirmationID.Int64
		task.ConfirmationID = &id
	}
	task.LastErrorCode = stringPtrOrNil(lastErrorCode)
	task.ResultJSON = stringPtrOrNil(resultJSON)
	task.StartedAt = stringPtrOrNil(startedAt)
	task.FinishedAt = stringPtrOrNil(finishedAt)
	task.ReconcileRequired = reconcileRequired != 0
	return task, nil
}

// ErrTaskNotFound 表示任务不存在。
var ErrTaskNotFound = errors.New("store: task not found")

// ErrTaskNotRetryable 表示任务当前状态不允许手工重试。
var ErrTaskNotRetryable = errors.New("store: task is not retryable")

// MarkTaskReconciled 记录人工核对结果（needs_reconciliation 专用）。
//
// outcome:
//   - "succeeded"     外部操作已确认完成 → 任务标成功；
//   - "not_occurred"  确认没有产生副作用 → 任务标失败（可安全重试）；
//   - "unknown"       仍无法判断 → 保持 needs_reconciliation，只更新错误码备注。
func (s *Store) MarkTaskReconciled(ctx context.Context, taskID int64, outcome, note string) error {
	now := nowTimestamp()
	var (
		query string
		args  []any
	)
	switch outcome {
	case "succeeded":
		query = `UPDATE tasks SET status = ?, reconcile_required = 0, last_error_code = NULL,
		                finished_at = ?, updated_at = ? WHERE id = ? AND status = ?`
		args = []any{TaskStatusSucceeded, now, now, taskID, TaskStatusNeedsReconciliation}
	case "not_occurred":
		query = `UPDATE tasks SET status = ?, reconcile_required = 0, last_error_code = ?,
		                finished_at = ?, updated_at = ? WHERE id = ? AND status = ?`
		args = []any{TaskStatusFailed, note, now, now, taskID, TaskStatusNeedsReconciliation}
	default:
		query = `UPDATE tasks SET last_error_code = ?, updated_at = ? WHERE id = ? AND status = ?`
		args = []any{note, now, taskID, TaskStatusNeedsReconciliation}
	}
	result, err := s.db.ExecContext(ctx, query, args...)
	if err != nil {
		return fmt.Errorf("store: mark task reconciled: %w", err)
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return fmt.Errorf("store: mark task reconciled: %w", err)
	}
	if affected == 0 {
		var exists int
		if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM tasks WHERE id = ?`, taskID).Scan(&exists); err != nil {
			return fmt.Errorf("store: mark task reconciled: %w", err)
		}
		if exists == 0 {
			return ErrTaskNotFound
		}
		return fmt.Errorf("store: mark task reconciled: %w", ErrTaskNotRetryable)
	}
	return nil
}

// RetryTask 把失败/取消任务重置为 queued；待核对任务必须先核对，不能直接重试。
func (s *Store) RetryTask(ctx context.Context, taskID int64) error {
	result, err := s.db.ExecContext(ctx,
		`UPDATE tasks
		    SET status = ?, attempt_count = 0, last_error_code = NULL,
		        next_run_at = NULL, started_at = NULL, finished_at = NULL,
		        reconcile_required = 0, updated_at = ?
		  WHERE id = ? AND status IN (?, ?)`,
		TaskStatusQueued, nowTimestamp(), taskID,
		TaskStatusFailed, TaskStatusCancelled)
	if err != nil {
		return fmt.Errorf("store: retry task: %w", err)
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return fmt.Errorf("store: retry task: %w", err)
	}
	if affected == 0 {
		var exists int
		if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM tasks WHERE id = ?`, taskID).Scan(&exists); err != nil {
			return fmt.Errorf("store: retry task: %w", err)
		}
		if exists == 0 {
			return ErrTaskNotFound
		}
		return ErrTaskNotRetryable
	}
	return nil
}
