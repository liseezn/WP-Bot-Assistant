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

// ListUsers 返回用户列表（管理台）。
func (s *Store) ListUsers(ctx context.Context, limit int) ([]User, error) {
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	rows, err := s.db.QueryContext(ctx,
		`SELECT id, display_name, status, created_at, updated_at
		   FROM users ORDER BY id ASC LIMIT ?`, limit)
	if err != nil {
		return nil, fmt.Errorf("store: list users: %w", err)
	}
	defer func() { _ = rows.Close() }()
	users := make([]User, 0)
	for rows.Next() {
		var user User
		if err := rows.Scan(&user.ID, &user.DisplayName, &user.Status, &user.CreatedAt, &user.UpdatedAt); err != nil {
			return nil, fmt.Errorf("store: scan user: %w", err)
		}
		users = append(users, user)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("store: iterate users: %w", err)
	}
	return users, nil
}

// PrincipalRow 是身份列表行（含用户显示名）。
type PrincipalRow struct {
	ID               int64
	UserID           int64
	DisplayName      string
	ChannelAccountID int64
	ExternalUserID   string
	Status           string
	BoundAt          string
	RevokedAt        *string
}

// ListPrincipals 返回最近绑定的微信身份（管理台）。
func (s *Store) ListPrincipals(ctx context.Context, limit int) ([]PrincipalRow, error) {
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	rows, err := s.db.QueryContext(ctx,
		`SELECT p.id, p.user_id, u.display_name, p.channel_account_id,
		        p.external_user_id, p.status, COALESCE(p.bound_at, ''), p.revoked_at
		   FROM principals p
		   JOIN users u ON u.id = p.user_id
		  ORDER BY p.id DESC LIMIT ?`, limit)
	if err != nil {
		return nil, fmt.Errorf("store: list principals: %w", err)
	}
	defer func() { _ = rows.Close() }()
	principals := make([]PrincipalRow, 0)
	for rows.Next() {
		var row PrincipalRow
		if err := rows.Scan(&row.ID, &row.UserID, &row.DisplayName, &row.ChannelAccountID,
			&row.ExternalUserID, &row.Status, &row.BoundAt, &row.RevokedAt); err != nil {
			return nil, fmt.Errorf("store: scan principal: %w", err)
		}
		principals = append(principals, row)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("store: iterate principals: %w", err)
	}
	return principals, nil
}

// RevokePrincipalByID 按主键撤销身份（等价解绑），返回是否命中。
func (s *Store) RevokePrincipalByID(ctx context.Context, principalID int64) error {
	result, err := s.db.ExecContext(ctx,
		`UPDATE principals SET status = ?, revoked_at = ?, updated_at = ?
		  WHERE id = ? AND status = ?`,
		PrincipalStatusRevoked, nowTimestamp(), nowTimestamp(), principalID, PrincipalStatusActive)
	if err != nil {
		return fmt.Errorf("store: revoke principal: %w", err)
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return fmt.Errorf("store: revoke principal: %w", err)
	}
	if affected == 0 {
		return ErrPrincipalNotFound
	}
	return nil
}
