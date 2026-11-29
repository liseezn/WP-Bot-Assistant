package relay

import (
	"context"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"fmt"

	"github.com/liseezn/wp-bot-assistant/relay/internal/bindingcode"
	"github.com/liseezn/wp-bot-assistant/relay/internal/store"
)

// handleBind 处理「绑定」与「绑定 <码>」。
//
// 一次性绑定码由管理员用 CLI 生成（wpbot-relay bind code），明文只出现一次；
// 库中只存 SHA-256 哈希。绑定成功立即生效，后续消息按新身份处理。
func (p *Processor) handleBind(
	ctx context.Context,
	in Inbound,
	account store.ChannelAccount,
	cmd command,
	requestID string,
) Reply {
	if !cmd.hasCode {
		return Reply{RequestID: requestID, Segments: splitSegments(bindingGuidanceText())}
	}

	// 未绑定的外部身份没有 principal ID，用外部 ID 派生限流键，防止暴力猜码。
	if !p.bindLimiter.allow(externalUserKey(in.ExternalUserID), p.now()) {
		p.auditDenied(ctx, nil, nil, requestID, "RATE_LIMITED", `{"reason":"binding_rate_limit"}`)
		return p.fail(requestID, "RATE_LIMITED", friendlyError("RATE_LIMITED"))
	}

	existing, found, err := p.store.FindPrincipal(ctx, account.ID, in.ExternalUserID)
	if err != nil {
		return p.internalError(requestID, "find principal", err)
	}
	if found && existing.Status == store.PrincipalStatusActive {
		p.auditBindingRejected(ctx, &existing.UserID, requestID, "AUTH_BINDING_CODE_CONSUMED",
			"already_bound")
		return Reply{RequestID: requestID, Segments: splitSegments(alreadyBoundText())}
	}

	hash := bindingcode.Hash(cmd.code)
	if hash == "" {
		p.auditBindingRejected(ctx, nil, requestID, "AUTH_BINDING_CODE_INVALID", "malformed_code")
		return p.fail(requestID, "AUTH_BINDING_CODE_INVALID", friendlyError("AUTH_BINDING_CODE_INVALID"))
	}

	user, principal, err := p.store.ConsumeBindingCode(
		ctx, hash, account.ID, in.ExternalUserID, store.FormatTimestamp(p.now()))
	if err != nil {
		if errors.Is(err, store.ErrPrincipalAlreadyBound) {
			p.auditBindingRejected(ctx, nil, requestID, "AUTH_BINDING_CODE_INVALID", "already_bound_other_user")
			return Reply{RequestID: requestID, Segments: splitSegments(boundToOtherUserText())}
		}
		code := bindingConsumeErrorCode(err)
		p.logger.Warn("binding code rejected",
			"event", "message.rejected",
			"request_id", requestID,
			"error_code", code,
			"outcome", "denied",
		)
		p.auditBindingRejected(ctx, nil, requestID, code, "binding_code")
		return p.fail(requestID, code, friendlyError(code))
	}

	p.auditSuccess(ctx, &principal.UserID, nil, requestID, "binding.created", nil, nil,
		fmt.Sprintf(`{"source":"chat","principal_id":%d,"user_id":%d,"channel_account_id":%d}`,
			principal.ID, user.ID, account.ID))
	p.logger.Info("binding created",
		"event", "binding.created",
		"request_id", requestID,
		"principal_id", principal.ID,
		"user_id", user.ID,
	)
	return Reply{RequestID: requestID, Segments: splitSegments(bindingSucceededText(user.DisplayName))}
}

// handleUnbind 处理「解绑」：立即撤销访问权限，保留记录供审计。
func (p *Processor) handleUnbind(
	ctx context.Context,
	principal store.Principal,
	requestID string,
) Reply {
	updated, changed, err := p.store.RevokePrincipal(ctx, principal.ChannelAccountID, principal.ExternalUserID)
	if err != nil {
		if errors.Is(err, store.ErrPrincipalNotFound) {
			p.auditDenied(ctx, &principal.UserID, nil, requestID, "AUTH_PRINCIPAL_UNBOUND",
				`{"reason":"unbind_missing"}`)
			return p.fail(requestID, "AUTH_PRINCIPAL_UNBOUND", friendlyError("AUTH_PRINCIPAL_UNBOUND"))
		}
		return p.internalError(requestID, "revoke principal", err)
	}
	if !changed {
		return Reply{RequestID: requestID, Segments: splitSegments(noActiveBindingText())}
	}

	display := ""
	if user, err := p.store.GetUser(ctx, updated.UserID); err == nil {
		display = user.DisplayName
	}
	p.auditSuccess(ctx, &updated.UserID, nil, requestID, "binding.revoked", nil, nil,
		fmt.Sprintf(`{"source":"chat","principal_id":%d,"user_id":%d}`, updated.ID, updated.UserID))
	p.logger.Warn("principal revoked",
		"event", "binding.revoked",
		"request_id", requestID,
		"principal_id", updated.ID,
		"user_id", updated.UserID,
		"outcome", "success",
	)
	return Reply{RequestID: requestID, Segments: splitSegments(bindingRevokedText(display))}
}

// bindingConsumeErrorCode 把仓储哨兵错误映射为稳定错误码。
func bindingConsumeErrorCode(err error) string {
	switch {
	case errors.Is(err, store.ErrBindingCodeExpired):
		return "AUTH_BINDING_CODE_EXPIRED"
	case errors.Is(err, store.ErrBindingCodeConsumed):
		return "AUTH_BINDING_CODE_CONSUMED"
	case errors.Is(err, store.ErrBindingCodeRevoked):
		return "AUTH_BINDING_CODE_INVALID"
	case errors.Is(err, store.ErrBindingCodeNotFound):
		return "AUTH_BINDING_CODE_INVALID"
	default:
		return "INTERNAL_ERROR"
	}
}

// externalUserKey 把通道外部用户 ID 派生为限流键（与 principal ID 分离使用）。
func externalUserKey(externalUserID string) int64 {
	sum := sha256.Sum256([]byte(externalUserID))
	key := int64(binary.BigEndian.Uint64(sum[:8]))
	if key == 0 {
		return 1
	}
	return key
}

// auditBindingRejected 把绑定失败记为 message.rejected（安全边界判定，必须审计）。
// 只把外部用户 ID 的哈希写进 metadata，避免在审计表里冗余保存通道标识。
func (p *Processor) auditBindingRejected(
	ctx context.Context,
	userID *int64,
	requestID, errorCode, reason string,
) {
	code := errorCode
	in := store.AuditInput{
		ActorType:    "principal",
		ActorID:      userID,
		EventType:    "message.rejected",
		Result:       store.AuditResultDenied,
		ErrorCode:    &code,
		RequestID:    &requestID,
		MetadataJSON: fmt.Sprintf(`{"stage":"binding","reason":%q}`, reason),
	}
	p.audit(ctx, in)
}
