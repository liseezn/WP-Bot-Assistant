package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
)

// ErrPairingCodeInvalid 表示配对码不存在、已使用、已撤销或已过期。
var ErrPairingCodeInvalid = errors.New("store: pairing code invalid")

// PairingCode 是一条 WordPress 插件一次性配对码。
type PairingCode struct {
	ID        int64
	UserID    int64
	Status    string
	CreatedAt string
	ExpiresAt string
}

// CreatePairingCode 写入一条待用配对码，并撤销该用户此前的待用码。
func (s *Store) CreatePairingCode(ctx context.Context, userID int64, codeHash, expiresAt string) (PairingCode, error) {
	if userID <= 0 || codeHash == "" || expiresAt == "" {
		return PairingCode{}, errors.New("store: pairing code is incomplete")
	}
	if err := s.ensureUserExists(ctx, userID); err != nil {
		return PairingCode{}, fmt.Errorf("store: create pairing code: %w", err)
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return PairingCode{}, fmt.Errorf("store: create pairing code: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	if _, err := tx.ExecContext(ctx,
		`UPDATE pairing_codes SET status = 'revoked'
		  WHERE user_id = ? AND status = 'pending'`, userID); err != nil {
		return PairingCode{}, fmt.Errorf("store: revoke pairing codes: %w", err)
	}
	now := nowTimestamp()
	result, err := tx.ExecContext(ctx,
		`INSERT INTO pairing_codes (code_hash, user_id, status, created_at, expires_at)
		 VALUES (?, ?, 'pending', ?, ?)`, codeHash, userID, now, expiresAt)
	if err != nil {
		return PairingCode{}, fmt.Errorf("store: create pairing code: %w", err)
	}
	id, err := result.LastInsertId()
	if err != nil {
		return PairingCode{}, fmt.Errorf("store: create pairing code: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return PairingCode{}, fmt.Errorf("store: create pairing code: %w", err)
	}
	return PairingCode{ID: id, UserID: userID, Status: "pending", CreatedAt: now, ExpiresAt: expiresAt}, nil
}

// ClaimPairingCode 原子地消费配对码，返回创建者 user_id。
//
// 先消费再注册站点：注册失败也不会留下可重试的有效码（fail closed），
// 管理员重新生成即可。
func (s *Store) ClaimPairingCode(ctx context.Context, codeHash, now string) (int64, error) {
	if codeHash == "" {
		return 0, ErrPairingCodeInvalid
	}
	result, err := s.db.ExecContext(ctx,
		`UPDATE pairing_codes
		    SET status = 'consumed', consumed_at = ?
		  WHERE code_hash = ? AND status = 'pending' AND expires_at > ?`,
		now, codeHash, now)
	if err != nil {
		return 0, fmt.Errorf("store: claim pairing code: %w", err)
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return 0, fmt.Errorf("store: claim pairing code: %w", err)
	}
	if affected == 0 {
		return 0, ErrPairingCodeInvalid
	}
	var userID int64
	if err := s.db.QueryRowContext(ctx,
		`SELECT user_id FROM pairing_codes WHERE code_hash = ?`, codeHash).Scan(&userID); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return 0, ErrPairingCodeInvalid
		}
		return 0, fmt.Errorf("store: load pairing code: %w", err)
	}
	return userID, nil
}

// SetPairingCodeSite 记录配对码最终创建的站点。
func (s *Store) SetPairingCodeSite(ctx context.Context, codeHash string, siteID int64) error {
	if _, err := s.db.ExecContext(ctx,
		`UPDATE pairing_codes SET consumed_site_id = ? WHERE code_hash = ?`, siteID, codeHash); err != nil {
		return fmt.Errorf("store: set pairing site: %w", err)
	}
	return nil
}
