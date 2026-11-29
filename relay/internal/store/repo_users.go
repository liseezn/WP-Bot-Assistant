package store

import (
	"context"
	"fmt"
)

// userColumns 是 users 表的读取列列表；列名常量拼接，不接受外部输入。
const userColumns = `id, display_name, status, created_at, updated_at`

// CreateUser 创建 Relay 内部用户。
//
// 时间列显式写入（UTC ISO-8601，毫秒精度），不依赖数据库默认值，
// 保证返回结构与库内记录一致且可测试。
func (s *Store) CreateUser(ctx context.Context, displayName string) (User, error) {
	now := nowTimestamp()
	result, err := s.db.ExecContext(ctx,
		`INSERT INTO users (display_name, status, created_at, updated_at) VALUES (?, ?, ?, ?)`,
		displayName, userStatusActive, now, now,
	)
	if err != nil {
		return User{}, fmt.Errorf("store: create user: %w", err)
	}

	id, err := result.LastInsertId()
	if err != nil {
		return User{}, fmt.Errorf("store: create user: %w", err)
	}

	user, err := s.userByID(ctx, id)
	if err != nil {
		return User{}, fmt.Errorf("store: create user: %w", err)
	}
	return user, nil
}

// GetUser 按内部主键读取用户；不存在时返回的错误可通过 errors.Is(err, sql.ErrNoRows) 判断。
func (s *Store) GetUser(ctx context.Context, id int64) (User, error) {
	user, err := s.userByID(ctx, id)
	if err != nil {
		return User{}, fmt.Errorf("store: get user: %w", err)
	}
	return user, nil
}

// userByID 读取单行用户，不做错误包装（由调用方补充操作上下文）。
func (s *Store) userByID(ctx context.Context, id int64) (User, error) {
	var user User
	err := s.db.QueryRowContext(ctx,
		`SELECT `+userColumns+` FROM users WHERE id = ?`, id,
	).Scan(&user.ID, &user.DisplayName, &user.Status, &user.CreatedAt, &user.UpdatedAt)
	if err != nil {
		return User{}, err
	}
	return user, nil
}
