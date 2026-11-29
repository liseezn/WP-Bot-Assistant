// Package task 是 Relay 的任务队列与执行 Worker。
//
// 设计约束（docs/queue-and-recovery.md）：
//   - 单进程 Worker，使用 SQLite 任务表，不引入 Redis/Kafka；
//   - 只重试可恢复错误（超时、限流、临时 5xx），认证/权限/参数错误不自动重试；
//   - 指数退避 + 随机抖动，遵守 Retry-After；
//   - 执行中断且无法判断远端结果时进入 NEEDS_RECONCILIATION，不盲目重发。
package task

import (
	"errors"
	"time"
)

// ExecError 是执行器返回的结构化错误，Worker 据此决定重试 / 失败 / 人工核对。
type ExecError struct {
	Code       string
	Retryable  bool
	RetryAfter time.Duration
	Err        error
}

// Error 实现 error；没有底层错误时用 Code 作为消息。
func (e *ExecError) Error() string {
	if e.Err != nil {
		return e.Code + ": " + e.Err.Error()
	}
	return e.Code
}

// Unwrap 支持 errors.As/Is 穿透到底层错误（例如 *wpclient.Error）。
func (e *ExecError) Unwrap() error { return e.Err }

// RetryableError 构造一个可重试错误。
func RetryableError(code string, retryAfter time.Duration, err error) *ExecError {
	return &ExecError{Code: code, Retryable: true, RetryAfter: retryAfter, Err: err}
}

// PermanentError 构造一个不可重试错误。
func PermanentError(code string, err error) *ExecError {
	return &ExecError{Code: code, Err: err}
}

// ErrNoExecutor 表示动作没有注册执行器（属于配置或契约错误，不重试）。
var ErrNoExecutor = errors.New("task: no executor registered for action")

// 与 docs/error-codes.md 对齐的兜底错误码。
const (
	CodeTaskFailed         = "TASK_FAILED"
	CodeTaskTimeout        = "TASK_TIMEOUT"
	CodeTaskRetryExhausted = "TASK_RETRY_EXHAUSTED"
	CodeTaskReconcile      = "TASK_NEEDS_RECONCILIATION"
	CodeInternal           = "INTERNAL_ERROR"
	CodeToolNotAllowed     = "PERM_TOOL_NOT_ALLOWED"
)
