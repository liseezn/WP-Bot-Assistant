package store

import (
	"context"
	"fmt"
)

// ListActiveSites 返回所有可用站点，供站点事件轮询等后台任务使用。
// 只返回 status='active' 的站点；limit<=0 用 100，最大 1000。
func (s *Store) ListActiveSites(ctx context.Context, limit int) ([]Site, error) {
	if limit <= 0 {
		limit = 100
	}
	if limit > 1000 {
		limit = 1000
	}

	query := `SELECT ` + siteColumns + `
FROM sites s
WHERE s.status = ?
ORDER BY s.id
LIMIT ?`

	rows, err := s.db.QueryContext(ctx, query, SiteStatusActive, limit)
	if err != nil {
		return nil, fmt.Errorf("store: list active sites: %w", err)
	}
	defer func() { _ = rows.Close() }()

	sites := make([]Site, 0)
	for rows.Next() {
		site, err := scanSite(rows)
		if err != nil {
			return nil, fmt.Errorf("store: scan site: %w", err)
		}
		sites = append(sites, site)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("store: iterate sites: %w", err)
	}
	return sites, nil
}
