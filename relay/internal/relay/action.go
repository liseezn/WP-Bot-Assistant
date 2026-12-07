package relay

import (
	"context"
	"fmt"

	"github.com/liseezn/wp-bot-assistant/relay/internal/store"
)

// actionCall 描述一次写操作的统一入口信息（命令与 AI 工具共用）。
//
// 说明：这是统一业务执行层（Unified Action Layer）的基础设施。
// 当前阶段先在「执行前」统一做站点权限复核与动作日志，
// 后续阶段再把执行体本身收敛到同一个 Service。
type actionCall struct {
	// Action 是动作名（post.publish / post.attach_image / media.upload ...）。
	Action string
	// Tool 是 AI 工具名（命令路径为空）。
	Tool string
	// Caller 是入口类型："command" 或 "ai"。
	Caller string
}

// verifySiteAccess 在执行写操作前重新校验站点归属（重构文档 §4.4.7）：
// 不能依赖请求开始时解析出的站点，用户可能在排队/确认期间被撤销授权。
func (p *Processor) verifySiteAccess(ctx context.Context, principal store.Principal, site store.Site) error {
	sites, err := p.store.ListSitesForUser(ctx, principal.UserID)
	if err != nil {
		return err
	}
	for _, candidate := range sites {
		if candidate.ID == site.ID {
			return nil
		}
	}
	return fmt.Errorf("relay: principal %d no longer has access to site %d", principal.ID, site.ID)
}

// guardAction 是写操作执行前的统一门禁：站点权限复核 + 动作日志。
//
// 返回非空错误码表示拒绝执行（调用方直接 fail）。
func (p *Processor) guardAction(ctx context.Context, call actionCall, principal store.Principal, site store.Site, requestID string) string {
	if err := p.verifySiteAccess(ctx, principal, site); err != nil {
		p.logger.Warn("action denied: site access revoked",
			"event", "action.denied",
			"request_id", requestID, "site_id", site.ID,
			"action", call.Action, "caller", call.Caller, "error", err.Error())
		p.auditDenied(ctx, &principal.UserID, &site.ID, requestID, "PERM_SITE_SCOPE_DENIED",
			fmt.Sprintf(`{"reason":"site_access_revoked","action":%q,"caller":%q}`, call.Action, call.Caller))
		return "PERM_SITE_SCOPE_DENIED"
	}
	p.logger.Info("action dispatched",
		"event", "action.dispatched",
		"request_id", requestID, "site_id", site.ID,
		"action", call.Action, "tool", call.Tool, "caller", call.Caller)
	return ""
}

// actionNameForTool 把 AI 工具名映射为统一动作名。
func actionNameForTool(name string) string {
	switch name {
	case "wp_create_draft":
		return actionPostCreate
	case "wp_update_post":
		return actionPostUpdate
	case "wp_publish_post":
		return actionPostPublish
	case "wp_trash_post":
		return actionPostTrash
	case "wp_upload_media":
		return actionMediaUpload
	case "wp_create_shuoshuo":
		return actionPostCreate
	case "wp_attach_image":
		return actionPostAttachImage
	case "wp_set_seo":
		return actionPostSetSEO
	case "wp_moderate_comment":
		return actionCommentApprove
	default:
		return name
	}
}

// actionNameForCmd 把固定命令映射为统一动作名。
func actionNameForCmd(cmd command) string {
	switch cmd.kind {
	case cmdPublish:
		return actionPostPublish
	case cmdTrash:
		return actionPostTrash
	case cmdSchedulePublish:
		return "post.schedule"
	case cmdApprove:
		return actionCommentApprove
	case cmdSpam:
		return actionCommentSpam
	case cmdCommentTrash:
		return actionCommentTrash
	default:
		return "unknown"
	}
}
