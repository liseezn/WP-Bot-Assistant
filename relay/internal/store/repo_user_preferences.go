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

// GetUserAutoConfirm 返回用户是否开启「自动确认」；未设置返回 false。
func (s *Store) GetUserAutoConfirm(ctx context.Context, userID int64) (bool, error) {
	var enabled int
	err := s.db.QueryRowContext(ctx,
		`SELECT auto_confirm FROM user_preferences WHERE user_id = ?`, userID).Scan(&enabled)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("store: get auto confirm: %w", err)
	}
	return enabled != 0, nil
}

// SetUserAutoConfirm 开启/关闭用户的「自动确认」偏好（UPSERT）。
func (s *Store) SetUserAutoConfirm(ctx context.Context, userID int64, enabled bool) error {
	if userID <= 0 {
		return errors.New("store: auto confirm requires user")
	}
	value := 0
	if enabled {
		value = 1
	}
	_, err := s.db.ExecContext(ctx,
		`INSERT INTO user_preferences (user_id, auto_confirm, updated_at)
		 VALUES (?, ?, ?)
		 ON CONFLICT (user_id) DO UPDATE SET
		     auto_confirm = excluded.auto_confirm,
		     updated_at   = excluded.updated_at`,
		userID, value, nowTimestamp())
	if err != nil {
		return fmt.Errorf("store: set auto confirm: %w", err)
	}
	return nil
}

// UserPreferences 是用户的长期内容偏好（与当前任务/会话上下文区分）。
type UserPreferences struct {
	DefaultSiteID     int64
	AutoConfirm       bool
	DefaultPostStatus string
	DefaultLanguage   string
	WritingStyle      string
}

// GetUserPreferences 返回用户偏好；未设置时返回默认值（draft / zh-CN / 空风格）。
func (s *Store) GetUserPreferences(ctx context.Context, userID int64) (UserPreferences, error) {
	prefs := UserPreferences{DefaultPostStatus: "draft", DefaultLanguage: "zh-CN"}
	var autoConfirm int
	var defaultSite sql.NullInt64
	err := s.db.QueryRowContext(ctx,
		`SELECT default_site_id, auto_confirm, default_post_status, default_language, writing_style
		   FROM user_preferences WHERE user_id = ?`, userID).
		Scan(&defaultSite, &autoConfirm, &prefs.DefaultPostStatus, &prefs.DefaultLanguage, &prefs.WritingStyle)
	if errors.Is(err, sql.ErrNoRows) {
		return prefs, nil
	}
	if err != nil {
		return UserPreferences{}, fmt.Errorf("store: get user preferences: %w", err)
	}
	if defaultSite.Valid {
		prefs.DefaultSiteID = defaultSite.Int64
	}
	prefs.AutoConfirm = autoConfirm != 0
	if prefs.DefaultPostStatus == "" {
		prefs.DefaultPostStatus = "draft"
	}
	if prefs.DefaultLanguage == "" {
		prefs.DefaultLanguage = "zh-CN"
	}
	return prefs, nil
}

// SetUserContentPreferences 保存默认文章状态、语言与写作风格（UPSERT，保留其它偏好）。
func (s *Store) SetUserContentPreferences(ctx context.Context, userID int64, status, language, style string) error {
	if userID <= 0 {
		return errors.New("store: content preferences require user")
	}
	_, err := s.db.ExecContext(ctx,
		`INSERT INTO user_preferences (user_id, default_post_status, default_language, writing_style, updated_at)
		 VALUES (?, ?, ?, ?, ?)
		 ON CONFLICT (user_id) DO UPDATE SET
		     default_post_status = excluded.default_post_status,
		     default_language    = excluded.default_language,
		     writing_style       = excluded.writing_style,
		     updated_at          = excluded.updated_at`,
		userID, status, language, style, nowTimestamp())
	if err != nil {
		return fmt.Errorf("store: set content preferences: %w", err)
	}
	return nil
}
