package relay

import (
	"context"
	"fmt"
	"strings"

	"github.com/liseezn/wp-bot-assistant/relay/internal/store"
)

// handleListSites 列出用户可访问的站点；只读，不审计。
func (p *Processor) handleListSites(ctx context.Context, principal store.Principal, requestID string) Reply {
	sites, err := p.store.ListSitesForUser(ctx, principal.UserID)
	if err != nil {
		return p.internalError(requestID, "list sites", err)
	}
	if len(sites) == 0 {
		return Reply{RequestID: requestID, Segments: splitSegments("当前账号还没有关联站点。请联系管理员注册站点。")}
	}
	defaultID, hasDefault, _ := p.store.GetDefaultSiteID(ctx, principal.UserID)
	lines := []string{"可用的站点："}
	for _, site := range sites {
		marker := ""
		if (hasDefault && site.ID == defaultID) || (!hasDefault && site.ID == sites[0].ID) {
			marker = "（当前）"
		}
		lines = append(lines, fmt.Sprintf("%d. %s%s", site.ID, siteLine(site.Name), marker))
	}
	lines = append(lines, "回复「切换站点 <ID>」切换默认站点。")
	return Reply{RequestID: requestID, Segments: splitSegments(strings.Join(lines, "\n"))}
}

// handleSwitchSite 设置默认站点；siteID 必须是该用户关联且未停用的站点。
func (p *Processor) handleSwitchSite(ctx context.Context, cmd command, sites []store.Site, principal store.Principal, requestID string) Reply {
	if cmd.siteID <= 0 {
		return p.fail(requestID, "INPUT_MISSING_FIELD", "请提供站点 ID：切换站点 <ID>（用「站点列表」查看）")
	}
	var target *store.Site
	for _, site := range sites {
		if site.ID == cmd.siteID {
			copy := site
			target = &copy
			break
		}
	}
	if target == nil {
		p.auditDenied(ctx, &principal.UserID, &cmd.siteID, requestID,
			"PERM_SITE_SCOPE_DENIED", `{"reason":"switch_site"}`)
		return p.fail(requestID, "PERM_SITE_SCOPE_DENIED", friendlyError("PERM_SITE_SCOPE_DENIED"))
	}
	if err := p.store.SetDefaultSite(ctx, principal.UserID, target.ID); err != nil {
		return p.internalError(requestID, "set default site", err)
	}
	p.auditSuccess(ctx, &principal.UserID, &target.ID, requestID, "site.switched",
		nil, nil, fmt.Sprintf(`{"site_id":%d}`, target.ID))
	return Reply{RequestID: requestID, Segments: splitSegments(
		fmt.Sprintf("已切换到%s。之后的查询与写操作都作用于该站点。", siteLine(target.Name)))}
}
