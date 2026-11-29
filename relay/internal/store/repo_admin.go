package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
)

// 管理台相关哨兵错误。
var (
	// ErrAdminCredentialNotFound 表示该用户尚未设置管理口令。
	ErrAdminCredentialNotFound = errors.New("store: admin credential not found")
	// ErrAdminNameAmbiguous 表示显示名对应多个用户，无法用于登录。
	ErrAdminNameAmbiguous = errors.New("store: display name matches multiple users")
	// ErrAdminSessionNotFound 表示会话不存在或已过期。
	ErrAdminSessionNotFound = errors.New("store: admin session not found")
)

// AdminCredential 是管理员口令派生值（不存明文）。
type AdminCredential struct {
	UserID       int64
	PasswordHash string
	Salt         string
	Iterations   int
	UpdatedAt    string
}

// AdminSession 是登录会话的元数据（不包含 Cookie 中的原始 token）。
type AdminSession struct {
	ID          int64
	UserID      int64
	DisplayName string
	CSRF        string
	CreatedAt   string
	ExpiresAt   string
}

// SaveAdminCredential 新增或更新管理员口令派生值。
func (s *Store) SaveAdminCredential(ctx context.Context, cred AdminCredential) error {
	if cred.UserID <= 0 || cred.PasswordHash == "" || cred.Salt == "" || cred.Iterations <= 0 {
		return errors.New("store: admin credential is incomplete")
	}
	if err := s.ensureUserExists(ctx, cred.UserID); err != nil {
		return fmt.Errorf("store: save admin credential: %w", err)
	}
	now := nowTimestamp()
	_, err := s.db.ExecContext(ctx,
		`INSERT INTO admin_credentials (user_id, password_hash, salt, iterations, updated_at)
		 VALUES (?, ?, ?, ?, ?)
		 ON CONFLICT (user_id) DO UPDATE SET
		     password_hash = excluded.password_hash,
		     salt          = excluded.salt,
		     iterations    = excluded.iterations,
		     updated_at    = excluded.updated_at`,
		cred.UserID, cred.PasswordHash, cred.Salt, cred.Iterations, now,
	)
	if err != nil {
		return fmt.Errorf("store: save admin credential: %w", err)
	}
	return nil
}

// GetAdminCredentialByUserID 读取指定用户的口令派生值。
func (s *Store) GetAdminCredentialByUserID(ctx context.Context, userID int64) (AdminCredential, error) {
	var cred AdminCredential
	err := s.db.QueryRowContext(ctx,
		`SELECT user_id, password_hash, salt, iterations, updated_at
		   FROM admin_credentials WHERE user_id = ?`, userID,
	).Scan(&cred.UserID, &cred.PasswordHash, &cred.Salt, &cred.Iterations, &cred.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return AdminCredential{}, ErrAdminCredentialNotFound
	}
	if err != nil {
		return AdminCredential{}, fmt.Errorf("store: get admin credential: %w", err)
	}
	return cred, nil
}

// GetAdminCredentialByName 按显示名查找唯一管理员口令。
//
// 显示名不唯一：命中多行时返回 ErrAdminNameAmbiguous，调用方按凭据无效处理，
// 避免把口令校验结果与用户存在性混在一起泄露。
func (s *Store) GetAdminCredentialByName(ctx context.Context, displayName string) (AdminCredential, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT ac.user_id, ac.password_hash, ac.salt, ac.iterations, ac.updated_at
		   FROM admin_credentials ac
		   JOIN users u ON u.id = ac.user_id
		  WHERE u.display_name = ?
		  LIMIT 2`, displayName,
	)
	if err != nil {
		return AdminCredential{}, fmt.Errorf("store: find admin credential: %w", err)
	}
	defer func() { _ = rows.Close() }()

	var creds []AdminCredential
	for rows.Next() {
		var cred AdminCredential
		if err := rows.Scan(&cred.UserID, &cred.PasswordHash, &cred.Salt,
			&cred.Iterations, &cred.UpdatedAt); err != nil {
			return AdminCredential{}, fmt.Errorf("store: scan admin credential: %w", err)
		}
		creds = append(creds, cred)
	}
	if err := rows.Err(); err != nil {
		return AdminCredential{}, fmt.Errorf("store: iterate admin credentials: %w", err)
	}
	switch len(creds) {
	case 0:
		return AdminCredential{}, ErrAdminCredentialNotFound
	case 1:
		return creds[0], nil
	default:
		return AdminCredential{}, ErrAdminNameAmbiguous
	}
}

// CreateAdminSession 写入会话（只存 token 哈希与 CSRF token）。
func (s *Store) CreateAdminSession(ctx context.Context, userID int64, tokenHash, csrf, expiresAt string) (AdminSession, error) {
	now := nowTimestamp()
	result, err := s.db.ExecContext(ctx,
		`INSERT INTO admin_sessions (token_hash, user_id, csrf_token, created_at, expires_at, last_seen_at)
		 VALUES (?, ?, ?, ?, ?, ?)`,
		tokenHash, userID, csrf, now, expiresAt, now,
	)
	if err != nil {
		return AdminSession{}, fmt.Errorf("store: create admin session: %w", err)
	}
	id, err := result.LastInsertId()
	if err != nil {
		return AdminSession{}, fmt.Errorf("store: create admin session: %w", err)
	}
	var displayName string
	if err := s.db.QueryRowContext(ctx,
		`SELECT display_name FROM users WHERE id = ?`, userID).Scan(&displayName); err != nil {
		return AdminSession{}, fmt.Errorf("store: load session user: %w", err)
	}
	return AdminSession{
		ID: id, UserID: userID, DisplayName: displayName, CSRF: csrf,
		CreatedAt: now, ExpiresAt: expiresAt,
	}, nil
}

// GetAdminSession 按 token 哈希读取未过期会话。
func (s *Store) GetAdminSession(ctx context.Context, tokenHash, now string) (AdminSession, error) {
	var session AdminSession
	err := s.db.QueryRowContext(ctx,
		`SELECT s.id, s.user_id, u.display_name, s.csrf_token, s.created_at, s.expires_at
		   FROM admin_sessions s
		   JOIN users u ON u.id = s.user_id
		  WHERE s.token_hash = ? AND s.expires_at > ?`,
		tokenHash, now,
	).Scan(&session.ID, &session.UserID, &session.DisplayName,
		&session.CSRF, &session.CreatedAt, &session.ExpiresAt)
	if errors.Is(err, sql.ErrNoRows) {
		return AdminSession{}, ErrAdminSessionNotFound
	}
	if err != nil {
		return AdminSession{}, fmt.Errorf("store: get admin session: %w", err)
	}
	return session, nil
}

// TouchAdminSession 更新最近活跃时间（不改变过期时间）。
func (s *Store) TouchAdminSession(ctx context.Context, sessionID int64) error {
	_, err := s.db.ExecContext(ctx,
		`UPDATE admin_sessions SET last_seen_at = ? WHERE id = ?`, nowTimestamp(), sessionID)
	if err != nil {
		return fmt.Errorf("store: touch admin session: %w", err)
	}
	return nil
}

// DeleteAdminSession 按 token 哈希删除会话。
func (s *Store) DeleteAdminSession(ctx context.Context, tokenHash string) error {
	_, err := s.db.ExecContext(ctx,
		`DELETE FROM admin_sessions WHERE token_hash = ?`, tokenHash)
	if err != nil {
		return fmt.Errorf("store: delete admin session: %w", err)
	}
	return nil
}

// DeleteExpiredAdminSessions 清理过期会话，返回删除行数。
func (s *Store) DeleteExpiredAdminSessions(ctx context.Context, now string) (int64, error) {
	result, err := s.db.ExecContext(ctx,
		`DELETE FROM admin_sessions WHERE expires_at <= ?`, now)
	if err != nil {
		return 0, fmt.Errorf("store: clean admin sessions: %w", err)
	}
	return result.RowsAffected()
}

// CountAdminCredentials 返回已设置管理口令的账号数。
func (s *Store) CountAdminCredentials(ctx context.Context) (int, error) {
	var count int
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM admin_credentials`).Scan(&count); err != nil {
		return 0, fmt.Errorf("store: count admin credentials: %w", err)
	}
	return count, nil
}

// DeleteAdminSessionsByUserID 删除某用户的全部会话（改密/禁用后强制重新登录）。
func (s *Store) DeleteAdminSessionsByUserID(ctx context.Context, userID int64) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM admin_sessions WHERE user_id = ?`, userID)
	if err != nil {
		return fmt.Errorf("store: delete admin sessions: %w", err)
	}
	return nil
}
