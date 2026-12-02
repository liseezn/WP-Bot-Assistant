package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
)

// ErrSiteNotFound 已在 repo_sites.go 定义；这里复用。

// GetDefaultSiteID 返回用户的默认站点 ID；未设置返回 (0, false)。
func (s *Store) GetDefaultSiteID(ctx context.Context, userID int64) (int64, bool, error) {
	var siteID int64
	err := s.db.QueryRowContext(ctx,
		`SELECT default_site_id FROM user_preferences WHERE user_id = ?`, userID).Scan(&siteID)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, false, nil
	}
	if err != nil {
		return 0, false, fmt.Errorf("store: get default site: %w", err)
	}
	if siteID <= 0 {
		return 0, false, nil
	}
	return siteID, true, nil
}

// SetDefaultSite 设置用户的默认站点（UPSERT）；siteID 需是该用户的有效站点，
// 有效性由业务层先校验，仓储层只保证外键完整。
func (s *Store) SetDefaultSite(ctx context.Context, userID, siteID int64) error {
	if userID <= 0 || siteID <= 0 {
		return errors.New("store: default site requires user and site")
	}
	_, err := s.db.ExecContext(ctx,
		`INSERT INTO user_preferences (user_id, default_site_id, updated_at)
		 VALUES (?, ?, ?)
		 ON CONFLICT (user_id) DO UPDATE SET
		     default_site_id = excluded.default_site_id,
		     updated_at      = excluded.updated_at`,
		userID, siteID, nowTimestamp())
	if err != nil {
		return fmt.Errorf("store: set default site: %w", err)
	}
	return nil
}
