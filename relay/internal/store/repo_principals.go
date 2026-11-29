package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
)

// channelAccountColumns 是 channel_accounts 表的读取列列表。
const channelAccountColumns = `id, provider, external_account_id, credential_ref, status, last_seen_at, created_at, updated_at`

// principalColumns 是 principals 表的读取列列表。
const principalColumns = `id, user_id, channel_account_id, external_user_id, status, bound_at, revoked_at, created_at, updated_at`

// EnsureChannelAccount 按 (provider, external_account_id) 幂等确保通道账号存在。
//
// 已存在时只刷新 last_seen_at 与 updated_at，status 保持原值：
// 一次成功收发不能把已过期或已撤销的账号「自动复活」，账号状态必须由显式流程变更。
// credential_ref 只是凭据引用，Phase 2 尚未接入真实通道，写空字符串占位。
func (s *Store) EnsureChannelAccount(ctx context.Context, provider, externalAccountID string) (ChannelAccount, error) {
	now := nowTimestamp()
	_, err := s.db.ExecContext(ctx,
		`INSERT INTO channel_accounts
		     (provider, external_account_id, credential_ref, status, last_seen_at, created_at, updated_at)
		 VALUES (?, ?, '', ?, ?, ?, ?)
		 ON CONFLICT (provider, external_account_id) DO UPDATE SET
		     last_seen_at = excluded.last_seen_at,
		     updated_at   = excluded.updated_at`,
		provider, externalAccountID, ChannelAccountStatusActive, now, now, now,
	)
	if err != nil {
		return ChannelAccount{}, fmt.Errorf("store: ensure channel account: %w", err)
	}

	account, err := s.channelAccountByExternalID(ctx, provider, externalAccountID)
	if err != nil {
		return ChannelAccount{}, fmt.Errorf("store: ensure channel account: %w", err)
	}
	return account, nil
}

// FindPrincipal 按 (channel_account_id, external_user_id) 查询绑定关系。
// 未命中返回 (Principal{}, false, nil)：这是「默认拒绝」的正常分支，不是错误。
func (s *Store) FindPrincipal(ctx context.Context, channelAccountID int64, externalUserID string) (Principal, bool, error) {
	principal, err := s.principalByExternalID(ctx, channelAccountID, externalUserID)
	if errors.Is(err, sql.ErrNoRows) {
		return Principal{}, false, nil
	}
	if err != nil {
		return Principal{}, false, fmt.Errorf("store: find principal: %w", err)
	}
	return principal, true, nil
}

// BindPrincipal 把外部身份绑定到 Relay 用户，重复调用幂等。
//
// 行为：不存在则插入 active 绑定；已存在则置 active、bound_at=now、revoked_at=NULL。
// 已存在行的 user_id 不会被覆盖：身份改绑必须走显式的解绑/重新绑定流程，
// 避免一次 upsert 就把已有身份静默转给另一个 Relay 用户（账号接管风险）。
func (s *Store) BindPrincipal(ctx context.Context, channelAccountID int64, externalUserID string, userID int64) (Principal, error) {
	// 先显式校验用户存在，把外键错误转成可读、可判定的错误；
	// 写语句仍受外键约束保护（校验与写入之间用户被删除时由数据库拒绝）。
	if err := s.ensureUserExists(ctx, userID); err != nil {
		return Principal{}, fmt.Errorf("store: bind principal: %w", err)
	}

	now := nowTimestamp()
	_, err := s.db.ExecContext(ctx,
		`INSERT INTO principals
		     (user_id, channel_account_id, external_user_id, status, bound_at, created_at, updated_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?)
		 ON CONFLICT (channel_account_id, external_user_id) DO UPDATE SET
		     status     = excluded.status,
		     bound_at   = excluded.bound_at,
		     revoked_at = NULL,
		     updated_at = excluded.updated_at`,
		userID, channelAccountID, externalUserID, PrincipalStatusActive, now, now, now,
	)
	if err != nil {
		return Principal{}, fmt.Errorf("store: bind principal: %w", err)
	}

	principal, err := s.principalByExternalID(ctx, channelAccountID, externalUserID)
	if err != nil {
		return Principal{}, fmt.Errorf("store: bind principal: %w", err)
	}
	return principal, nil
}

// ensureUserExists 在写入绑定关系前确认 user_id 指向真实用户。
// 不存在时返回的 error 包装了 sql.ErrNoRows，调用方可用 errors.Is 判定。
func (s *Store) ensureUserExists(ctx context.Context, userID int64) error {
	var id int64
	err := s.db.QueryRowContext(ctx, `SELECT id FROM users WHERE id = ?`, userID).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return fmt.Errorf("user %d does not exist: %w", userID, sql.ErrNoRows)
	}
	return err
}

// channelAccountByExternalID 按唯一键读取通道账号，不做错误包装。
func (s *Store) channelAccountByExternalID(ctx context.Context, provider, externalAccountID string) (ChannelAccount, error) {
	var (
		account    ChannelAccount
		lastSeenAt sql.NullString
	)
	err := s.db.QueryRowContext(ctx,
		`SELECT `+channelAccountColumns+`
		   FROM channel_accounts
		  WHERE provider = ? AND external_account_id = ?`,
		provider, externalAccountID,
	).Scan(
		&account.ID, &account.Provider, &account.ExternalAccountID, &account.CredentialRef,
		&account.Status, &lastSeenAt, &account.CreatedAt, &account.UpdatedAt,
	)
	if err != nil {
		return ChannelAccount{}, err
	}
	account.LastSeenAt = stringPtrOrNil(lastSeenAt)
	return account, nil
}

// principalByExternalID 按唯一键读取绑定关系，不做错误包装。
// bound_at 在 pending 状态下可能为 NULL，映射为空字符串。
func (s *Store) principalByExternalID(ctx context.Context, channelAccountID int64, externalUserID string) (Principal, error) {
	var (
		principal Principal
		boundAt   sql.NullString
		revokedAt sql.NullString
	)
	err := s.db.QueryRowContext(ctx,
		`SELECT `+principalColumns+`
		   FROM principals
		  WHERE channel_account_id = ? AND external_user_id = ?`,
		channelAccountID, externalUserID,
	).Scan(
		&principal.ID, &principal.UserID, &principal.ChannelAccountID, &principal.ExternalUserID,
		&principal.Status, &boundAt, &revokedAt, &principal.CreatedAt, &principal.UpdatedAt,
	)
	if err != nil {
		return Principal{}, err
	}
	principal.BoundAt = boundAt.String
	principal.RevokedAt = stringPtrOrNil(revokedAt)
	return principal, nil
}
