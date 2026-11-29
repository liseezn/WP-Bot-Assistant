package store

import (
	"context"
	"database/sql"
	"fmt"
)

// Setting 是一条可热更新的运行配置。
type Setting struct {
	Key       string
	Value     string
	Secret    bool
	UpdatedAt string
}

// ListSettings 读取全部运行配置。
func (s *Store) ListSettings(ctx context.Context) ([]Setting, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT key, value, secret, updated_at FROM app_settings ORDER BY key`)
	if err != nil {
		return nil, fmt.Errorf("store: list settings: %w", err)
	}
	defer func() { _ = rows.Close() }()

	var out []Setting
	for rows.Next() {
		var setting Setting
		if err := rows.Scan(&setting.Key, &setting.Value, &setting.Secret, &setting.UpdatedAt); err != nil {
			return nil, fmt.Errorf("store: scan setting: %w", err)
		}
		out = append(out, setting)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("store: iterate settings: %w", err)
	}
	return out, nil
}

// UpsertSettings 在一个事务里写入多条运行配置。
func (s *Store) UpsertSettings(ctx context.Context, settings []Setting, updatedBy int64) error {
	if len(settings) == 0 {
		return nil
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("store: upsert settings: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	now := nowTimestamp()
	var userID any
	if updatedBy > 0 {
		userID = updatedBy
	}
	for _, setting := range settings {
		secret := 0
		if setting.Secret {
			secret = 1
		}
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO app_settings (key, value, secret, updated_at, updated_by)
			 VALUES (?, ?, ?, ?, ?)
			 ON CONFLICT (key) DO UPDATE SET
			     value      = excluded.value,
			     secret     = excluded.secret,
			     updated_at = excluded.updated_at,
			     updated_by = excluded.updated_by`,
			setting.Key, setting.Value, secret, now, userID,
		); err != nil {
			return fmt.Errorf("store: upsert setting %q: %w", setting.Key, err)
		}
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("store: upsert settings: %w", err)
	}
	return nil
}

// DeleteSetting 删除一条运行配置（回落到环境变量默认值）。
func (s *Store) DeleteSetting(ctx context.Context, key string) error {
	if _, err := s.db.ExecContext(ctx, `DELETE FROM app_settings WHERE key = ?`, key); err != nil {
		return fmt.Errorf("store: delete setting: %w", err)
	}
	return nil
}

// SettingExists 报告某个 key 是否存在（测试与诊断用）。
func (s *Store) SettingExists(ctx context.Context, key string) (bool, error) {
	var one int
	err := s.db.QueryRowContext(ctx, `SELECT 1 FROM app_settings WHERE key = ?`, key).Scan(&one)
	if err == sql.ErrNoRows {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("store: check setting: %w", err)
	}
	return true, nil
}
