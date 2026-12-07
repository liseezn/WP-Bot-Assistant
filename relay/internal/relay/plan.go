package relay

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/liseezn/wp-bot-assistant/relay/internal/confirm"
	"github.com/liseezn/wp-bot-assistant/relay/internal/store"
)

// planStepTypes 是多步骤任务允许的步骤类型（白名单，模型不能自由定义）。
var planStepTypes = map[string]bool{
	"create_post":  true,
	"update_post":  true,
	"attach_image": true,
	"upload_media": true,
	"set_seo":      true,
	"verify_post":  true,
}

// maxPlanSteps 是单任务步骤上限。
const maxPlanSteps = 8

// actionPlanRun 是多步骤任务的 tasks.action。
const actionPlanRun = "plan.run"

// assistantPlan 是模型给出的多步骤计划。
type assistantPlan struct {
	Steps []assistantPlanStep `json:"steps"`
}

type assistantPlanStep struct {
	Type  string          `json:"type"`
	Input json.RawMessage `json:"input"`
}

// validatePlan 校验计划：类型白名单、步数上限、输入必须是 JSON 对象。
func validatePlan(plan *assistantPlan) error {
	if plan == nil || len(plan.Steps) == 0 {
		return fmt.Errorf("relay: plan has no steps")
	}
	if len(plan.Steps) > maxPlanSteps {
		return fmt.Errorf("relay: plan has too many steps (%d > %d)", len(plan.Steps), maxPlanSteps)
	}
	for index, step := range plan.Steps {
		if !planStepTypes[step.Type] {
			return fmt.Errorf("relay: plan step %d has unsupported type %q", index+1, step.Type)
		}
		trimmed := strings.TrimSpace(string(step.Input))
		if trimmed == "" || trimmed == "null" {
			return fmt.Errorf("relay: plan step %d has no input", index+1)
		}
		if !strings.HasPrefix(trimmed, "{") {
			return fmt.Errorf("relay: plan step %d input must be an object", index+1)
		}
	}
	return nil
}

// handlePlan 把通过校验的计划落成任务 + 步骤，并提示用户「任务 <ID>」查看进度。
func (p *Processor) handlePlan(ctx context.Context, plan *assistantPlan, site store.Site, principal store.Principal, requestID string) Reply {
	if err := validatePlan(plan); err != nil {
		return p.fail(requestID, "INPUT_OUT_OF_RANGE", "这个多步骤计划无法执行："+err.Error())
	}
	payloadJSON, err := json.Marshal(plan)
	if err != nil {
		return p.internalError(requestID, "encode plan", err)
	}
	payloadHash, err := confirm.HashPayload(actionPlanRun, targetTypePost, requestID, string(payloadJSON))
	if err != nil {
		return p.internalError(requestID, "hash plan payload", err)
	}
	idempotencyKey := confirm.TaskIdempotencyKey(principal.ID, site.ID, actionPlanRun, payloadHash)
	maxAttempts := p.cfg.TaskMaxAttempts
	if maxAttempts <= 0 {
		maxAttempts = 5
	}
	created, _, err := p.store.CreateTask(ctx, store.CreateTaskInput{
		SiteID: site.ID, UserID: principal.UserID, Action: actionPlanRun,
		PayloadJSON: string(payloadJSON), PayloadHash: payloadHash,
		IdempotencyKey: idempotencyKey, MaxAttempts: maxAttempts,
	})
	if err != nil {
		return p.internalError(requestID, "create plan task", err)
	}
	steps := make([]store.TaskStepInput, 0, len(plan.Steps))
	for _, step := range plan.Steps {
		steps = append(steps, store.TaskStepInput{StepType: step.Type, InputJSON: string(step.Input)})
	}
	if err := p.store.CreateTaskSteps(ctx, created.ID, steps); err != nil {
		return p.internalError(requestID, "create plan steps", err)
	}
	p.contexts.SetCurrentTask(ctx, principal.ID, site.ID, created.ID)
	p.auditSuccess(ctx, &principal.UserID, &site.ID, requestID, "plan.created", nil, nil,
		fmt.Sprintf(`{"task_id":%d,"steps":%d}`, created.ID, len(steps)))

	lines := []string{fmt.Sprintf("已受理多步骤任务 #%d（%d 步）：", created.ID, len(steps))}
	for index, step := range plan.Steps {
		lines = append(lines, fmt.Sprintf("%d. %s", index+1, step.Type))
	}
	lines = append(lines, fmt.Sprintf("查看进度：任务 %d", created.ID))
	return Reply{RequestID: requestID, Segments: splitSegments(strings.Join(lines, "\n"))}
}

// planStepTimeout 是单步超时（上传/写入较慢，给足时间）。
func planStepTimeout(runtimeTimeoutMS int) time.Duration {
	if runtimeTimeoutMS <= 0 {
		runtimeTimeoutMS = 15000
	}
	return time.Duration(runtimeTimeoutMS*3) * time.Millisecond
}

var _ = strconv.Itoa
