package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
)

// 绑定码状态（binding_codes.status）。
const (
	BindingCodeStatusPending  = "pending"
	BindingCodeStatusConsumed = "consumed"
	BindingCodeStatusRevoked  = "revoked"
	BindingCodeStatusExpired  = "expired"
)

// 绑定码相关哨兵错误，调用方可映射为 AUTH_BINDING_CODE_* 稳定错误码。
var (
	// ErrBindingCodeNotFound 表示绑定码不存在（含已撤销、格式错误的哈希）。
	ErrBindingCodeNotFound = errors.New("store: binding code not found")
	// ErrBindingCodeExpired 表示绑定码已过期。
	ErrBindingCodeExpired = errors.New("store: binding code expired")
	// ErrBindingCodeConsumed 表示绑定码已被使用。
	ErrBindingCodeConsumed = errors.New("store: binding code already consumed")
	// ErrBindingCodeRevoked 表示绑定码被管理员撤销或已被新码替代。
	ErrBindingCodeRevoked = errors.New("store: binding code revoked")
	// ErrPrincipalNotFound 表示外部身份没有绑定记录。
	ErrPrincipalNotFound = errors.New("store: principal not found")
)

// BindingCode 是一次性绑定码记录（不包含明文码）。
type BindingCode struct {
	ID           int64
	UserID       int64
	CreatedBy    string
	Status       string
	CreatedAt    string
	ExpiresAt    string
	ConsumedAt   *string
	ConsumedByID *int64
}

// CreateBindingCodeInput 是生成绑定码所需的参数。
type CreateBindingCodeInput struct {
	UserID    int64
	CodeHash  string
	CreatedBy string
	ExpiresAt string
}

// CreateBindingCode 写入一条待用绑定码，并在同一事务里撤销该用户此前的待用码。
//
// 语义：同一用户同一时刻只有最新一张码有效，管理员重新生成后旧码立即失效；
// 这避免了「旧截图仍可绑定」的长期风险。
func (s *Store) CreateBindingCode(ctx context.Context, in CreateBindingCodeInput) (BindingCode, error) {
	if in.UserID <= 0 {
		return BindingCode{}, errors.New("store: binding code requires a user")
	}
	if in.CodeHash == "" {
		return BindingCode{}, errors.New("store: binding code requires a hash")
	}
	if in.ExpiresAt == "" {
		return BindingCode{}, errors.New("store: binding code requires an expiry")
	}
	if in.CreatedBy == "" {
		in.CreatedBy = "cli"
	}
	if err := s.ensureUserExists(ctx, in.UserID); err != nil {
		return BindingCode{}, fmt.Errorf("store: create binding code: %w", err)
	}

	now := nowTimestamp()
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return BindingCode{}, fmt.Errorf("store: create binding code: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	if _, err := tx.ExecContext(ctx,
		`UPDATE binding_codes
		    SET status = ?
		  WHERE user_id = ? AND status = ?`,
		BindingCodeStatusRevoked, in.UserID, BindingCodeStatusPending,
	); err != nil {
		return BindingCode{}, fmt.Errorf("store: revoke previous binding codes: %w", err)
	}

	result, err := tx.ExecContext(ctx,
		`INSERT INTO binding_codes (code_hash, user_id, created_by, status, created_at, expires_at)
		 VALUES (?, ?, ?, ?, ?, ?)`,
		in.CodeHash, in.UserID, in.CreatedBy, BindingCodeStatusPending, now, in.ExpiresAt,
	)
	if err != nil {
		return BindingCode{}, fmt.Errorf("store: create binding code: %w", err)
	}
	id, err := result.LastInsertId()
	if err != nil {
		return BindingCode{}, fmt.Errorf("store: create binding code: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return BindingCode{}, fmt.Errorf("store: create binding code: %w", err)
	}

	return BindingCode{
		ID:        id,
		UserID:    in.UserID,
		CreatedBy: in.CreatedBy,
		Status:    BindingCodeStatusPending,
		CreatedAt: now,
		ExpiresAt: in.ExpiresAt,
	}, nil
}

// ConsumeBindingCode 消费绑定码并把外部身份绑定到码对应的用户。
//
// 事务内完成「校验状态/过期 → 绑定身份 → 标记已消费」，保证一码一用：
// 两个并发请求最多只有一个成功。已绑定到其他用户的身份不会被静默改绑，
// 必须先在聊天里解绑或走管理员流程。
func (s *Store) ConsumeBindingCode(
	ctx context.Context, codeHash string, channelAccountID int64, externalUserID, now string,
) (User, Principal, error) {
	if codeHash == "" || externalUserID == "" {
		return User{}, Principal{}, ErrBindingCodeNotFound
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return User{}, Principal{}, fmt.Errorf("store: consume binding code: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	var (
		codeID    int64
		userID    int64
		status    string
		expiresAt string
	)
	err = tx.QueryRowContext(ctx,
		`SELECT id, user_id, status, expires_at FROM binding_codes WHERE code_hash = ?`,
		codeHash,
	).Scan(&codeID, &userID, &status, &expiresAt)
	if errors.Is(err, sql.ErrNoRows) {
		return User{}, Principal{}, ErrBindingCodeNotFound
	}
	if err != nil {
		return User{}, Principal{}, fmt.Errorf("store: consume binding code: %w", err)
	}
	switch status {
	case BindingCodeStatusPending:
	case BindingCodeStatusConsumed:
		return User{}, Principal{}, ErrBindingCodeConsumed
	case BindingCodeStatusRevoked:
		return User{}, Principal{}, ErrBindingCodeRevoked
	case BindingCodeStatusExpired:
		return User{}, Principal{}, ErrBindingCodeExpired
	default:
		return User{}, Principal{}, ErrBindingCodeNotFound
	}
	if expiresAt <= now {
		if _, err := tx.ExecContext(ctx,
			`UPDATE binding_codes SET status = ? WHERE id = ?`,
			BindingCodeStatusExpired, codeID,
		); err != nil {
			return User{}, Principal{}, fmt.Errorf("store: expire binding code: %w", err)
		}
		if err := tx.Commit(); err != nil {
			return User{}, Principal{}, fmt.Errorf("store: expire binding code: %w", err)
		}
		return User{}, Principal{}, ErrBindingCodeExpired
	}

	// 已绑定到其他用户的身份：不静默改绑（账号接管风险），由用户先解绑。
	var existingUserID int64
	err = tx.QueryRowContext(ctx,
		`SELECT user_id FROM principals WHERE channel_account_id = ? AND external_user_id = ?`,
		channelAccountID, externalUserID,
	).Scan(&existingUserID)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return User{}, Principal{}, fmt.Errorf("store: inspect principal: %w", err)
	}
	if existingUserID != 0 && existingUserID != userID {
		return User{}, Principal{}, ErrPrincipalAlreadyBound
	}

	principal, err := bindPrincipalTx(ctx, tx, channelAccountID, externalUserID, userID, now)
	if err != nil {
		return User{}, Principal{}, fmt.Errorf("store: consume binding code: %w", err)
	}

	if _, err := tx.ExecContext(ctx,
		`UPDATE binding_codes
		    SET status = ?, consumed_at = ?, consumed_principal_id = ?
		  WHERE id = ?`,
		BindingCodeStatusConsumed, now, principal.ID, codeID,
	); err != nil {
		return User{}, Principal{}, fmt.Errorf("store: mark binding code consumed: %w", err)
	}

	var user User
	var createdAt, updatedAt string
	if err := tx.QueryRowContext(ctx,
		`SELECT id, display_name, status, created_at, updated_at FROM users WHERE id = ?`, userID,
	).Scan(&user.ID, &user.DisplayName, &user.Status, &createdAt, &updatedAt); err != nil {
		return User{}, Principal{}, fmt.Errorf("store: load bound user: %w", err)
	}
	user.CreatedAt, user.UpdatedAt = createdAt, updatedAt

	if err := tx.Commit(); err != nil {
		return User{}, Principal{}, fmt.Errorf("store: consume binding code: %w", err)
	}
	return user, principal, nil
}

// ErrPrincipalAlreadyBound 表示该外部身份已绑定到另一个 Relay 用户。
var ErrPrincipalAlreadyBound = errors.New("store: principal already bound to another user")

// bindPrincipalTx 在事务内建立或恢复绑定关系；语义与 BindPrincipal 一致。
func bindPrincipalTx(
	ctx context.Context, tx *sql.Tx, channelAccountID int64, externalUserID string, userID int64, now string,
) (Principal, error) {
	_, err := tx.ExecContext(ctx,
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
		return Principal{}, err
	}

	var (
		principal Principal
		boundAt   sql.NullString
		revokedAt sql.NullString
	)
	err = tx.QueryRowContext(ctx,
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
	if revokedAt.Valid {
		value := revokedAt.String
		principal.RevokedAt = &value
	}
	return principal, nil
}

// RevokePrincipal 解绑外部身份：状态置 revoked、记录撤销时间。
//
// 返回 changed=false 表示本来就没有 active 绑定（幂等）；不存在则返回 ErrPrincipalNotFound。
func (s *Store) RevokePrincipal(
	ctx context.Context, channelAccountID int64, externalUserID string,
) (Principal, bool, error) {
	now := nowTimestamp()
	result, err := s.db.ExecContext(ctx,
		`UPDATE principals
		    SET status = ?, revoked_at = ?, updated_at = ?
		  WHERE channel_account_id = ? AND external_user_id = ? AND status = ?`,
		PrincipalStatusRevoked, now, now, channelAccountID, externalUserID, PrincipalStatusActive,
	)
	if err != nil {
		return Principal{}, false, fmt.Errorf("store: revoke principal: %w", err)
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return Principal{}, false, fmt.Errorf("store: revoke principal: %w", err)
	}

	principal, findErr := s.principalByExternalID(ctx, channelAccountID, externalUserID)
	if errors.Is(findErr, sql.ErrNoRows) {
		return Principal{}, false, ErrPrincipalNotFound
	}
	if findErr != nil {
		return Principal{}, false, fmt.Errorf("store: revoke principal: %w", findErr)
	}
	return principal, affected > 0, nil
}
