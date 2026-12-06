package relay

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/liseezn/wp-bot-assistant/relay/internal/confirm"
	"github.com/liseezn/wp-bot-assistant/relay/internal/store"
)

// proposeAction 为任意写动作创建一次性确认（复用自动确认与回复文案）。
func (p *Processor) proposeAction(
	ctx context.Context,
	action, targetType, targetID, payloadJSON, summary string,
	site store.Site, principal store.Principal, requestID string,
) Reply {
	payloadHash, err := confirm.HashPayload(action, targetType, targetID, payloadJSON)
	if err != nil {
		return p.internalError(requestID, "hash payload", err)
	}
	idempotencyKey := confirm.TaskIdempotencyKey(principal.ID, site.ID, action, payloadHash)
	confirmation, err := p.confirmer.Propose(ctx, confirm.Proposal{
		PrincipalID:    principal.ID,
		RelayUserID:    principal.UserID,
		SiteID:         site.ID,
		ActionType:     action,
		TargetType:     targetType,
		TargetID:       targetID,
		PayloadJSON:    payloadJSON,
		Summary:        summary,
		IdempotencyKey: idempotencyKey,
	})
	if err != nil {
		return p.internalError(requestID, "propose confirmation", err)
	}
	if reply, ok := p.tryAutoConfirm(ctx, confirmation, site, principal, requestID); ok {
		return reply
	}
	p.auditSuccess(ctx, &principal.UserID, &site.ID, requestID, "confirmation.created",
		&targetType, &targetID, fmt.Sprintf(`{"action":%q,"confirmation_id":%d}`, action, confirmation.ID))
	ttl := int(p.confirmer.TTLValue() / time.Second)
	if ttl <= 0 {
		ttl = int(confirm.DefaultTTL / time.Second)
	}
	return Reply{
		RequestID: requestID,
		Segments:  splitSegments(confirmationProposalText(summary, confirmation.ConfirmationCode, ttl)),
	}
}

// jsonString 把字符串编码成 JSON 字面量（用于拼 payload）。
func jsonString(value string) string {
	encoded, err := json.Marshal(value)
	if err != nil {
		return `""`
	}
	return string(encoded)
}
