package relay

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"

	"github.com/liseezn/wp-bot-assistant/relay/internal/store"
)

// handleTaskList 渲染任务状态：带 ID 时查单个，否则列出最近 5 条。
func (p *Processor) handleTaskList(ctx context.Context, taskID int64, site store.Site, principal store.Principal, requestID string) Reply {
	if taskID > 0 {
		task, err := p.store.GetTask(ctx, taskID)
		if err != nil {
			return p.fail(requestID, "TASK_NOT_FOUND", "没有找到该任务。")
		}
		return Reply{RequestID: requestID, Segments: splitSegments(p.renderTaskDetail(ctx, site.Name, task))}
	}
	if current := p.contexts.CurrentTask(ctx, principal.ID, site.ID); current > 0 {
		if task, err := p.store.GetTask(ctx, current); err == nil {
			return Reply{RequestID: requestID, Segments: splitSegments(p.renderTaskDetail(ctx, site.Name, task))}
		}
	}
	tasks, err := p.store.ListTasks(ctx, store.TaskFilter{SiteID: site.ID, Limit: 5})
	if err != nil {
		return p.internalError(requestID, "list tasks", err)
	}
	if len(tasks) == 0 {
		return Reply{RequestID: requestID, Segments: splitSegments("当前没有任务记录。")}
	}
	lines := []string{fmt.Sprintf("%s最近任务（%d 条）：", siteLine(site.Name), len(tasks))}
	for _, task := range tasks {
		lines = append(lines, fmt.Sprintf("#%d %s %s%s", task.ID, task.Action, taskStatusLabel(task.Status), taskErrorSuffix(task)))
	}
	return Reply{RequestID: requestID, Segments: splitSegments(strings.Join(lines, "\n"))}
}

// renderTask 渲染单个任务的详细状态。
func renderTask(siteName string, task store.Task) string {
	lines := []string{
		fmt.Sprintf("任务 #%d", task.ID),
		"站点：" + siteLine(siteName),
		"动作：" + task.Action,
		"状态：" + taskStatusLabel(task.Status),
		fmt.Sprintf("尝试：%d/%d", task.AttemptCount, task.MaxAttempts),
	}
	if task.LastErrorCode != nil && *task.LastErrorCode != "" {
		lines = append(lines, "错误："+*task.LastErrorCode)
	}
	if task.ReconcileRequired {
		lines = append(lines, "需要人工核对（NEEDS_RECONCILIATION）")
	}
	if task.NextRunAt != nil && *task.NextRunAt != "" {
		lines = append(lines, "下次重试："+*task.NextRunAt)
	}
	lines = append(lines, "更新于 "+task.UpdatedAt)
	return strings.Join(lines, "\n")
}

func taskStatusLabel(status string) string {
	switch status {
	case "queued":
		return "排队中"
	case "running":
		return "执行中"
	case "retry_wait":
		return "等待重试"
	case "succeeded":
		return "已完成"
	case "failed":
		return "失败"
	case "needs_reconciliation":
		return "待人工核对"
	case "cancelled":
		return "已取消"
	default:
		return status
	}
}

func taskErrorSuffix(task store.Task) string {
	if task.LastErrorCode == nil || *task.LastErrorCode == "" {
		return ""
	}
	return "（" + *task.LastErrorCode + "）"
}

// handleCancelTask 取消排队中/等待重试的任务（默认当前任务）。
func (p *Processor) handleCancelTask(ctx context.Context, taskID int64, site store.Site, principal store.Principal, requestID string) Reply {
	if taskID <= 0 {
		taskID = p.contexts.CurrentTask(ctx, principal.ID, site.ID)
	}
	if taskID <= 0 {
		return p.fail(requestID, "TASK_NOT_FOUND", "没有指定任务 ID，当前也没有任务。")
	}
	if err := p.store.CancelTask(ctx, taskID); err != nil {
		switch {
		case errors.Is(err, store.ErrTaskNotFound), errors.Is(err, sql.ErrNoRows):
			return p.fail(requestID, "TASK_NOT_FOUND", "没有找到该任务。")
		default:
			return p.fail(requestID, "TASK_NOT_RETRYABLE", "该任务已开始执行或已结束，不能取消。")
		}
	}
	p.auditSuccess(ctx, &principal.UserID, &site.ID, requestID, "task.cancelled", nil, nil,
		fmt.Sprintf(`{"task_id":%d}`, taskID))
	return Reply{RequestID: requestID, Segments: splitSegments(fmt.Sprintf("任务 #%d 已取消。", taskID))}
}

// renderTaskDetail 渲染任务详情；存在多步骤时追加步骤进度。
func (p *Processor) renderTaskDetail(ctx context.Context, siteName string, task store.Task) string {
	text := renderTask(siteName, task)
	steps, err := p.store.ListTaskSteps(ctx, task.ID)
	if err != nil || len(steps) == 0 {
		return text
	}
	return text + "\n" + renderTaskSteps(steps)
}

// renderTaskSteps 渲染步骤进度（最多 8 行）。
func renderTaskSteps(steps []store.TaskStep) string {
	lines := []string{fmt.Sprintf("步骤（%d）：", len(steps))}
	for _, step := range steps {
		line := fmt.Sprintf("%d. %s %s", step.StepNo, step.StepType, taskStepStatusLabel(step.Status))
		if step.ErrorCode != "" {
			line += "（" + step.ErrorCode + "）"
		}
		lines = append(lines, line)
	}
	return strings.Join(lines, "\n")
}

// taskStepStatusLabel 把步骤状态转为中文。
func taskStepStatusLabel(status string) string {
	switch status {
	case store.TaskStepPending:
		return "待执行"
	case store.TaskStepRunning:
		return "执行中"
	case store.TaskStepSucceeded:
		return "已完成"
	case store.TaskStepFailed:
		return "失败"
	case store.TaskStepSkipped:
		return "已跳过"
	default:
		return status
	}
}
