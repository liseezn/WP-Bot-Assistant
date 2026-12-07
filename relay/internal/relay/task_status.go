package relay

import (
	"context"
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
		return Reply{RequestID: requestID, Segments: splitSegments(renderTask(site.Name, task))}
	}
	if current := p.contexts.CurrentTask(ctx, principal.ID, site.ID); current > 0 {
		if task, err := p.store.GetTask(ctx, current); err == nil {
			return Reply{RequestID: requestID, Segments: splitSegments(renderTask(site.Name, task))}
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
