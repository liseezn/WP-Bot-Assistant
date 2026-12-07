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

// planRequiredFields 描述每类步骤必须提供的字段（缺失时先问用户，不落任务）。
var planRequiredFields = map[string][]string{
	"create_post":  {"title", "content"},
	"update_post":  {"post_id"},
	"attach_image": {"post_id"},
	"upload_media": {"url"},
	"set_seo":      {"post_id"},
	"verify_post":  {"post_id"},
}

// planMissingField 返回第一个缺失的必要字段与步骤号（都齐全返回空串）。
func planMissingField(plan *assistantPlan) (int, string) {
	for index, step := range plan.Steps {
		var input map[string]any
		if err := json.Unmarshal(step.Input, &input); err != nil {
			return index + 1, "参数格式"
		}
		for _, field := range planRequiredFields[step.Type] {
			value, ok := input[field]
			if !ok {
				return index + 1, field
			}
			if text, isString := value.(string); isString && strings.TrimSpace(text) == "" {
				return index + 1, field
			}
			if number, isNumber := value.(float64); isNumber && number <= 0 {
				return index + 1, field
			}
		}
		if step.Type == "attach_image" {
			_, hasMedia := input["media_id"]
			_, hasURL := input["url"]
			if !hasMedia && !hasURL {
				return index + 1, "media_id 或 url"
			}
		}
	}
	return 0, ""
}

// fieldLabel 把字段名转成用户能看懂的中文提示。
func planFieldLabel(field string) string {
	switch field {
	case "title":
		return "标题"
	case "content":
		return "正文"
	case "post_id":
		return "文章 ID"
	case "url":
		return "图片地址"
	case "media_id", "media_id 或 url":
		return "图片（媒体 ID 或地址）"
	case "seo_title":
		return "SEO 标题"
	default:
		return field
	}
}

// handlePlan 把通过校验的计划落成任务 + 步骤，并提示用户「任务 <ID>」查看进度。
func (p *Processor) handlePlan(ctx context.Context, plan *assistantPlan, site store.Site, principal store.Principal, requestID string) Reply {
	if err := validatePlan(plan); err != nil {
		return p.fail(requestID, "INPUT_OUT_OF_RANGE", "这个多步骤计划无法执行："+err.Error())
	}
	// 语义校验：缺关键参数时先问用户，不创建半成品任务。
	if stepNo, field := planMissingField(plan); field != "" {
		return Reply{RequestID: requestID, Segments: splitSegments(fmt.Sprintf(
			"第 %d 步还缺「%s」。\n请补充后我再开始，例如：\n· 新建 标题|正文", stepNo, planFieldLabel(field)))}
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
