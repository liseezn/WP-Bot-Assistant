package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
)

// TaskStepStatus 是步骤状态（与迁移 0012 的 CHECK 一致）。
const (
	TaskStepPending   = "pending"
	TaskStepRunning   = "running"
	TaskStepSucceeded = "succeeded"
	TaskStepFailed    = "failed"
	TaskStepSkipped   = "skipped"
)

// TaskStep 是多步骤任务中的一步。
type TaskStep struct {
	ID         int64
	TaskID     int64
	StepNo     int
	StepType   string
	Status     string
	InputJSON  string
	OutputJSON string
	ErrorCode  string
	StartedAt  string
	FinishedAt string
	CreatedAt  string
	UpdatedAt  string
}

// CreateTaskSteps 为任务批量写入步骤（幂等：已存在则跳过）。
func (s *Store) CreateTaskSteps(ctx context.Context, taskID int64, steps []TaskStepInput) error {
	if taskID <= 0 {
		return errors.New("store: task steps require task")
	}
	now := nowTimestamp()
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("store: create task steps: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	for index, step := range steps {
		input := step.InputJSON
		if input == "" {
			input = "{}"
		}
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO task_steps (task_id, step_no, step_type, status, input_json, output_json, created_at, updated_at)
			 VALUES (?, ?, ?, ?, ?, '{}', ?, ?)
			 ON CONFLICT (task_id, step_no) DO NOTHING`,
			taskID, index+1, step.StepType, TaskStepPending, input, now, now); err != nil {
			return fmt.Errorf("store: insert task step: %w", err)
		}
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("store: create task steps commit: %w", err)
	}
	return nil
}

// TaskStepInput 是创建步骤的最小输入。
type TaskStepInput struct {
	StepType  string
	InputJSON string
}

// ListTaskSteps 返回任务的全部步骤（按 step_no 升序）。
func (s *Store) ListTaskSteps(ctx context.Context, taskID int64) ([]TaskStep, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT id, task_id, step_no, step_type, status, input_json, output_json,
		        COALESCE(error_code, ''), COALESCE(started_at, ''), COALESCE(finished_at, ''),
		        created_at, updated_at
		   FROM task_steps WHERE task_id = ? ORDER BY step_no`, taskID)
	if err != nil {
		return nil, fmt.Errorf("store: list task steps: %w", err)
	}
	defer func() { _ = rows.Close() }()
	steps := make([]TaskStep, 0, 4)
	for rows.Next() {
		var step TaskStep
		if err := rows.Scan(&step.ID, &step.TaskID, &step.StepNo, &step.StepType, &step.Status,
			&step.InputJSON, &step.OutputJSON, &step.ErrorCode, &step.StartedAt, &step.FinishedAt,
			&step.CreatedAt, &step.UpdatedAt); err != nil {
			return nil, fmt.Errorf("store: scan task step: %w", err)
		}
		steps = append(steps, step)
	}
	return steps, rows.Err()
}

// UpdateTaskStep 更新步骤状态（可选输出、错误码与完成时间）。
func (s *Store) UpdateTaskStep(ctx context.Context, stepID int64, status, outputJSON, errorCode string) error {
	if stepID <= 0 {
		return errors.New("store: update task step requires id")
	}
	now := nowTimestamp()
	var (
		query string
		args  []any
	)
	switch status {
	case TaskStepRunning:
		query = `UPDATE task_steps SET status = ?, started_at = ?, updated_at = ? WHERE id = ?`
		args = []any{status, now, now, stepID}
	case TaskStepSucceeded, TaskStepFailed, TaskStepSkipped:
		if outputJSON == "" {
			outputJSON = "{}"
		}
		query = `UPDATE task_steps SET status = ?, output_json = ?, error_code = NULLIF(?, ''), finished_at = ?, updated_at = ? WHERE id = ?`
		args = []any{status, outputJSON, errorCode, now, now, stepID}
	default:
		return fmt.Errorf("store: invalid task step status %q", status)
	}
	result, err := s.db.ExecContext(ctx, query, args...)
	if err != nil {
		return fmt.Errorf("store: update task step: %w", err)
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return fmt.Errorf("store: update task step: %w", err)
	}
	if affected == 0 {
		return sql.ErrNoRows
	}
	return nil
}
