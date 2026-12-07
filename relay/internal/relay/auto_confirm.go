package relay

import (
	"context"
	"fmt"

	"github.com/liseezn/wp-bot-assistant/relay/internal/confirm"
	"github.com/liseezn/wp-bot-assistant/relay/internal/store"
)

// tryAutoConfirm 在用户开启「自动确认」时，直接消费确认并创建任务。
//
// 返回 (reply, true) 表示已自动提交；(_, false) 表示保持原有确认码流程。
// 任何一步失败都回落到确认码流程，不静默吞掉。
func (p *Processor) tryAutoConfirm(
	ctx context.Context,
	confirmation store.Confirmation,
	site store.Site,
	principal store.Principal,
	requestID string,
) (Reply, bool) {
	enabled, err := p.store.GetUserAutoConfirm(ctx, principal.UserID)
	if err != nil || !enabled {
		return Reply{}, false
	}

	recomputed, err := confirm.HashPayload(
		confirmation.ActionType, confirmation.TargetType, confirmation.TargetID, confirmation.PayloadJSON)
	if err != nil {
		return Reply{}, false
	}
	maxAttempts := p.cfg.TaskMaxAttempts
	if maxAttempts <= 0 {
		maxAttempts = 5
	}
	confirmationID := confirmation.ID
	task, err := p.confirmer.Consume(ctx, confirm.ConsumeInput{
		ConfirmationID: confirmation.ID,
		PrincipalID:    principal.ID,
		SiteID:         site.ID,
		PayloadHash:    recomputed,
		Task: store.CreateTaskInput{
			SiteID:         site.ID,
			UserID:         principal.UserID,
			Action:         confirmation.ActionType,
			PayloadJSON:    confirmation.PayloadJSON,
			PayloadHash:    confirmation.CanonicalPayloadHash,
			IdempotencyKey: confirmation.IdempotencyKey,
			MaxAttempts:    maxAttempts,
			ConfirmationID: &confirmationID,
		},
	})
	if err != nil {
		p.logger.Warn("auto confirm failed, fallback to code",
			"event", "confirmation.auto_confirm_failed",
			"request_id", requestID, "confirmation_id", confirmation.ID, "error", err.Error())
		return Reply{}, false
	}

	p.contexts.SetCurrentTask(ctx, principal.ID, site.ID, task.ID)
	p.auditSuccess(ctx, &principal.UserID, &site.ID, requestID, "confirmation.auto_confirmed",
		&confirmation.TargetType, &confirmation.TargetID,
		fmt.Sprintf(`{"action":%q,"confirmation_id":%d,"task_id":%d}`,
			confirmation.ActionType, confirmation.ID, task.ID))

	return Reply{
		RequestID: requestID,
		Segments: splitSegments(fmt.Sprintf(
			"已自动确认并提交（任务 #%d）。\n可在后台「用户」页关闭自动确认。",
			task.ID)),
	}, true
}
