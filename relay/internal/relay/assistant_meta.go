package relay

import (
	"context"
	_ "embed"
	"fmt"
	"strings"

	"github.com/liseezn/wp-bot-assistant/relay/internal/store"
)

// usageKnowledge 是内置使用手册，供 AI 回答「怎么用」类问题。
//
//go:embed knowledge/usage.md
var usageKnowledge string

// helpTopic 按二级标题切片返回主题内容；未知主题返回全部。
func helpTopic(topic string) string {
	topic = strings.TrimSpace(topic)
	if topic == "" || topic == "全部" {
		return truncateRunes(usageKnowledge, 4000)
	}
	sections := strings.Split(usageKnowledge, "\n## ")
	for i, section := range sections {
		if i == 0 {
			continue
		}
		title := strings.SplitN(section, "\n", 2)[0]
		if strings.Contains(title, topic) {
			return truncateRunes("## "+section, 2000)
		}
	}
	return truncateRunes(usageKnowledge, 4000)
}

// renderSitesForUser 渲染用户可操作站点列表。
func (p *Processor) renderSitesForUser(ctx context.Context, userID int64) (string, error) {
	sites, err := p.store.ListSitesForUser(ctx, userID)
	if err != nil {
		return "", err
	}
	if len(sites) == 0 {
		return "当前没有可用站点。", nil
	}
	lines := make([]string, 0, len(sites)+1)
	lines = append(lines, fmt.Sprintf("可用站点（%d 个）：", len(sites)))
	for _, site := range sites {
		lines = append(lines, fmt.Sprintf("#%d %s %s", site.ID, site.Name, site.Status))
	}
	return strings.Join(lines, "\n"), nil
}

// switchUserSite 校验站点归属并设为默认站点。
func (p *Processor) switchUserSite(ctx context.Context, principal store.Principal, siteID int64) (string, bool, error) {
	sites, err := p.store.ListSitesForUser(ctx, principal.UserID)
	if err != nil {
		return "", false, err
	}
	for _, candidate := range sites {
		if candidate.ID == siteID {
			if err := p.store.SetDefaultSite(ctx, principal.UserID, siteID); err != nil {
				return "", false, err
			}
			return fmt.Sprintf("已切换到站点 #%d（%s），后续操作默认使用它。", candidate.ID, siteLine(candidate.Name)), true, nil
		}
	}
	return "", false, nil
}
