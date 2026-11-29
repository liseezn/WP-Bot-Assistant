package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
)

// 确认状态常量：取值必须与 relay/migrations/0001_init.sql 中 confirmations.status 的
// CHECK 以及 docs/confirmation-flow.md 的状态机一致。
const (
	// ConfirmationStatusProposed 表示提案已生成、尚未发给用户（仅用于状态机文档；
	// CreateConfirmation 直接写 pending_confirmation，不落 proposed）。
	ConfirmationStatusProposed = "proposed"
	// ConfirmationStatusPendingConfirmation 表示等待用户确认，是唯一可消费/可取消的状态。
	ConfirmationStatusPendingConfirmation = "pending_confirmation"
	// ConfirmationStatusConfirmed 表示确认已被消费、已绑定任务。
	ConfirmationStatusConfirmed = "confirmed"
	// ConfirmationStatusExecuting 表示确认对应的任务正在执行（由任务层语义映射）。
	ConfirmationStatusExecuting = "executing"
	// ConfirmationStatusSucceeded 表示确认对应的任务执行成功。
	ConfirmationStatusSucceeded = "succeeded"
	// ConfirmationStatusCancelled 表示用户在确认前取消。
	ConfirmationStatusCancelled = "cancelled"
	// ConfirmationStatusExpired 表示确认超过 expires_at 未消费。
	ConfirmationStatusExpired = "expired"
	// ConfirmationStatusInvalidated 表示因解绑、凭据失效或对象变化而失效。
	ConfirmationStatusInvalidated = "invalidated"
	// ConfirmationStatusFailed 表示执行阶段失败（重试由任务层承担）。
	ConfirmationStatusFailed = "failed"
)

// 确认仓储的哨兵错误，便于调用方用 errors.Is 分类映射错误码（docs/error-codes.md）。
var (
	// ErrConfirmationNotFound 表示确认记录不存在，或不属于当前 principal / 站点作用域。
	ErrConfirmationNotFound = errors.New("store: confirmation not found")
	// ErrConfirmationConsumed 表示确认已不是 pending_confirmation（已消费、已取消或已失效）。
	ErrConfirmationConsumed = errors.New("store: confirmation already consumed")
	// ErrConfirmationExpired 表示确认已超过 expires_at。
	ErrConfirmationExpired = errors.New("store: confirmation expired")
	// ErrConfirmationMismatch 表示参数摘要与确认记录不一致，参数已变化。
	ErrConfirmationMismatch = errors.New("store: confirmation payload mismatch")
)

// errConfirmationStateConflict 表示确认当前状态不允许该状态迁移（如取消已消费的确认）。
var errConfirmationStateConflict = errors.New("confirmation is not in a state that allows this transition")

// confirmationColumns 是 confirmations 表的读取列列表（列名为常量拼接，不接受外部输入）。
// payload_json 由迁移 0002 新增（执行所需的最小参数体，不含凭据与正文）。
const confirmationColumns = `id, task_id, principal_id, relay_user_id, site_id, action_type,
	target_type, target_id, canonical_payload_hash, payload_json, summary, confirmation_code, status,
	expires_at, consumed_at, idempotency_key, created_at, updated_at`

// Confirmation 是一次性高风险操作确认记录（confirmations 表）。
// CanonicalPayloadHash 绑定完整参数摘要，任何参数变化都使原确认不可复用；
// PayloadJSON 保存执行所需的最小参数体，消费时用于重建任务参数（迁移 0002）。
type Confirmation struct {
	ID                   int64
	TaskID               *int64
	PrincipalID          int64
	RelayUserID          int64
	SiteID               int64
	ActionType           string
	TargetType           string
	TargetID             string
	CanonicalPayloadHash string
	PayloadJSON          string
	Summary              string
	ConfirmationCode     string
	Status               string
	ExpiresAt            string
	ConsumedAt           *string
	IdempotencyKey       string
	CreatedAt            string
	UpdatedAt            string
}

// CreateConfirmationInput 是创建待确认记录的入参。
// 时间列由 SQLite 默认值生成（签名不接收 now，本层不调用 time.Now）。
// PayloadJSON 为空时写 '{}'（与 migrations/0002_confirmation_payload.sql 的列默认值一致）。
type CreateConfirmationInput struct {
	PrincipalID          int64
	RelayUserID          int64
	SiteID               int64
	ActionType           string
	TargetType           string
	TargetID             string
	CanonicalPayloadHash string
	PayloadJSON          string
	Summary              string
	ConfirmationCode     string
	ExpiresAt            string
	IdempotencyKey       string
}

// ConsumeConfirmationInput 是「消费确认并创建任务」的入参。
// PayloadHash 必须与确认记录的 canonical_payload_hash 一致，否则视为参数已变化。
// Task 中的 ConfirmationID 由本层强制指向被消费的确认，调用方传入值会被覆盖。
type ConsumeConfirmationInput struct {
	ConfirmationID int64
	PrincipalID    int64
	SiteID         int64
	PayloadHash    string
	Now            string
	Task           CreateTaskInput
}

// CreateConfirmation 创建一条待确认记录，直接写 status=pending_confirmation。
//
// proposed 只用于状态机文档：服务端在落库时已经完成提案，不存在需要用户可见的
// proposed 中间态。created_at / updated_at 由 SQLite 列默认值生成（毫秒 + Z）。
// payload_json 为空时写 '{}'：仅加列不校验内容，JSON 合法性由应用层负责。
func (s *Store) CreateConfirmation(ctx context.Context, in CreateConfirmationInput) (Confirmation, error) {
	payloadJSON := in.PayloadJSON
	if strings.TrimSpace(payloadJSON) == "" {
		payloadJSON = "{}"
	}

	result, err := s.db.ExecContext(ctx,
		`INSERT INTO confirmations
		     (principal_id, relay_user_id, site_id, action_type, target_type, target_id,
		      canonical_payload_hash, payload_json, summary, confirmation_code, status,
		      expires_at, idempotency_key)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		in.PrincipalID, in.RelayUserID, in.SiteID, in.ActionType, in.TargetType, in.TargetID,
		in.CanonicalPayloadHash, payloadJSON, in.Summary, in.ConfirmationCode,
		ConfirmationStatusPendingConfirmation, in.ExpiresAt, in.IdempotencyKey,
	)
	if err != nil {
		return Confirmation{}, fmt.Errorf("store: create confirmation: %w", err)
	}

	id, err := result.LastInsertId()
	if err != nil {
		return Confirmation{}, fmt.Errorf("store: create confirmation: %w", err)
	}

	confirmation, err := confirmationByID(ctx, s.db, id)
	if err != nil {
		return Confirmation{}, fmt.Errorf("store: create confirmation: %w", err)
	}
	return confirmation, nil
}

// FindPendingConfirmationByCode 按「主体 + 站点 + 确认码」查待确认记录。
//
// 带 principal_id 与 site_id 作用域是授权要求：确认码绑定发起用户与会话，
// 不能凭一个码跨用户或跨站点消费。只命中 status=pending_confirmation；
// 未命中返回 (Confirmation{}, false, nil)，这是正常分支而非错误。
func (s *Store) FindPendingConfirmationByCode(
	ctx context.Context,
	principalID, siteID int64,
	code string,
) (Confirmation, bool, error) {
	confirmation, err := scanConfirmation(s.db.QueryRowContext(ctx,
		`SELECT `+confirmationColumns+`
		   FROM confirmations
		  WHERE principal_id = ? AND site_id = ? AND confirmation_code = ? AND status = ?`,
		principalID, siteID, code, ConfirmationStatusPendingConfirmation,
	))
	if errors.Is(err, sql.ErrNoRows) {
		return Confirmation{}, false, nil
	}
	if err != nil {
		return Confirmation{}, false, fmt.Errorf("store: find pending confirmation: %w", err)
	}
	return confirmation, true, nil
}

// ListPendingConfirmations 列出主体在指定站点下全部待确认记录，按 id 升序。
//
// 升序保证「只有一个待确认事项」的短回复场景按创建顺序解释。
// 没有结果时返回非 nil 空切片，调用方可直接 range。
func (s *Store) ListPendingConfirmations(ctx context.Context, principalID, siteID int64) ([]Confirmation, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT `+confirmationColumns+`
		   FROM confirmations
		  WHERE principal_id = ? AND site_id = ? AND status = ?
		  ORDER BY id`,
		principalID, siteID, ConfirmationStatusPendingConfirmation,
	)
	if err != nil {
		return nil, fmt.Errorf("store: list pending confirmations: %w", err)
	}
	defer rows.Close()

	confirmations := make([]Confirmation, 0)
	for rows.Next() {
		confirmation, err := scanConfirmation(rows)
		if err != nil {
			return nil, fmt.Errorf("store: list pending confirmations: %w", err)
		}
		confirmations = append(confirmations, confirmation)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("store: list pending confirmations: %w", err)
	}
	return confirmations, nil
}

// ConsumeConfirmationAndCreateTask 在一个事务内消费确认并创建任务。
//
// 顺序（docs/confirmation-flow.md「并发与重放」）：
//  1. 按 id + principal + site 作用域读取确认，不存在 → ErrConfirmationNotFound；
//  2. 状态不是 pending_confirmation（含已消费）→ ErrConfirmationConsumed；
//  3. 已过期 → 置 expired 并提交，返回 ErrConfirmationExpired；
//  4. 参数摘要不一致 → ErrConfirmationMismatch（回滚，确认保持待确认）；
//  5. 置 confirmed、consumed_at=now、updated_at=now（带 status 条件，防并发重复消费）；
//  6. 幂等插入任务（同事务内复用 createTask；冲突则回滚并返回 ErrTaskConflict）；
//  7. 回填确认的 task_id；
//  8. 提交并返回任务。
//
// 事务内只使用 tx 执行 SQL，不调用会自行开事务的公开方法，避免单连接下的自锁。
func (s *Store) ConsumeConfirmationAndCreateTask(ctx context.Context, in ConsumeConfirmationInput) (Task, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return Task{}, fmt.Errorf("store: consume confirmation: %w", err)
	}
	// 未提交事务统一回滚：成功路径已 Commit，此时 Rollback 只返回 sql.ErrTxDone。
	defer func() { _ = tx.Rollback() }()

	confirmation, err := confirmationByIDForPrincipal(ctx, tx, in.ConfirmationID, in.PrincipalID, in.SiteID)
	if errors.Is(err, sql.ErrNoRows) {
		return Task{}, fmt.Errorf("store: consume confirmation: %w", ErrConfirmationNotFound)
	}
	if err != nil {
		return Task{}, fmt.Errorf("store: consume confirmation: %w", err)
	}

	if confirmation.Status != ConfirmationStatusPendingConfirmation {
		// 一次性语义：已消费 / 已取消 / 已失效的确认不得再产生任务。
		return Task{}, fmt.Errorf("store: consume confirmation: %w", ErrConfirmationConsumed)
	}

	// ISO-8601 同格式时间文本可直接按字典序比较，等价于时间先后。
	if confirmation.ExpiresAt <= in.Now {
		if _, err := tx.ExecContext(ctx,
			`UPDATE confirmations
			    SET status     = ?,
			        updated_at = ?
			  WHERE id = ? AND status = ?`,
			ConfirmationStatusExpired, in.Now, confirmation.ID, ConfirmationStatusPendingConfirmation,
		); err != nil {
			return Task{}, fmt.Errorf("store: consume confirmation: %w", err)
		}
		if err := tx.Commit(); err != nil {
			return Task{}, fmt.Errorf("store: consume confirmation: %w", err)
		}
		return Task{}, fmt.Errorf("store: consume confirmation: %w", ErrConfirmationExpired)
	}

	if confirmation.CanonicalPayloadHash != in.PayloadHash {
		// 参数变化即失效：不把确认置 invalidated（状态机允许，但本方法只负责拒绝消费），
		// 回滚后记录仍为 pending_confirmation，由调用方决定是否显式失效。
		return Task{}, fmt.Errorf("store: consume confirmation: %w", ErrConfirmationMismatch)
	}

	result, err := tx.ExecContext(ctx,
		`UPDATE confirmations
		    SET status      = ?,
		        consumed_at = ?,
		        updated_at  = ?
		  WHERE id = ? AND status = ?`,
		ConfirmationStatusConfirmed, in.Now, in.Now, confirmation.ID, ConfirmationStatusPendingConfirmation,
	)
	if err != nil {
		return Task{}, fmt.Errorf("store: consume confirmation: %w", err)
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return Task{}, fmt.Errorf("store: consume confirmation: %w", err)
	}
	if affected != 1 {
		// 带 status 条件的更新未命中：确认在本事务读取后被消费过。
		return Task{}, fmt.Errorf("store: consume confirmation: %w", ErrConfirmationConsumed)
	}

	taskInput := in.Task
	confirmationID := confirmation.ID
	taskInput.ConfirmationID = &confirmationID
	task, _, err := createTask(ctx, tx, taskInput)
	if err != nil {
		// 含 ErrTaskConflict：回滚后确认仍是 pending_confirmation，可换参数重新发起。
		return Task{}, fmt.Errorf("store: consume confirmation: %w", err)
	}

	if _, err := tx.ExecContext(ctx,
		`UPDATE confirmations SET task_id = ? WHERE id = ?`,
		task.ID, confirmation.ID,
	); err != nil {
		return Task{}, fmt.Errorf("store: consume confirmation: %w", err)
	}

	if err := tx.Commit(); err != nil {
		return Task{}, fmt.Errorf("store: consume confirmation: %w", err)
	}
	return task, nil
}

// CancelConfirmation 取消一条待确认记录。
//
// 只有 pending_confirmation 可取消；已消费、已过期、已失效的记录不可回退
// （保留记录供审计）。不满足条件时返回的包装错误带上当前状态。
func (s *Store) CancelConfirmation(ctx context.Context, id int64) error {
	result, err := s.db.ExecContext(ctx,
		`UPDATE confirmations
		    SET status     = ?,
		        updated_at = `+sqlNowExpression+`
		  WHERE id = ? AND status = ?`,
		ConfirmationStatusCancelled, id, ConfirmationStatusPendingConfirmation,
	)
	if err != nil {
		return fmt.Errorf("store: cancel confirmation: %w", err)
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return fmt.Errorf("store: cancel confirmation: %w", err)
	}
	if affected == 1 {
		return nil
	}

	// 未命中：区分「确认不存在」与「状态不允许取消」。
	status, statusErr := s.confirmationStatusByID(ctx, id)
	if errors.Is(statusErr, sql.ErrNoRows) {
		return fmt.Errorf("store: cancel confirmation: %w", sql.ErrNoRows)
	}
	if statusErr != nil {
		return fmt.Errorf("store: cancel confirmation: %w", statusErr)
	}
	return fmt.Errorf("store: cancel confirmation: confirmation %d in status %q: %w",
		id, status, errConfirmationStateConflict)
}

// ExpireConfirmations 把已到期的待确认记录置为 expired，返回受影响行数。
//
// 只处理 pending_confirmation 且 expires_at <= now：已消费、已取消、已失效的记录
// 与未到期的记录都不动。now 由调用方提供，本层不生成时间。
func (s *Store) ExpireConfirmations(ctx context.Context, now string) (int64, error) {
	result, err := s.db.ExecContext(ctx,
		`UPDATE confirmations
		    SET status     = ?,
		        updated_at = ?
		  WHERE status = ? AND expires_at <= ?`,
		ConfirmationStatusExpired, now, ConfirmationStatusPendingConfirmation, now,
	)
	if err != nil {
		return 0, fmt.Errorf("store: expire confirmations: %w", err)
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return 0, fmt.Errorf("store: expire confirmations: %w", err)
	}
	return affected, nil
}

// confirmationByID 读取单行确认，不做错误包装（由调用方补充操作上下文）。
func confirmationByID(ctx context.Context, q execQueryer, id int64) (Confirmation, error) {
	return scanConfirmation(q.QueryRowContext(ctx,
		`SELECT `+confirmationColumns+` FROM confirmations WHERE id = ?`, id))
}

// confirmationByIDForPrincipal 按 id + principal + site 作用域读取确认。
// 作用域不匹配按「不存在」处理（默认拒绝），不泄露其他用户的确认记录是否存在。
func confirmationByIDForPrincipal(ctx context.Context, q execQueryer, id, principalID, siteID int64) (Confirmation, error) {
	return scanConfirmation(q.QueryRowContext(ctx,
		`SELECT `+confirmationColumns+`
		   FROM confirmations
		  WHERE id = ? AND principal_id = ? AND site_id = ?`,
		id, principalID, siteID,
	))
}

// confirmationStatusByID 只读取确认状态，用于报错时回显当前状态。
func (s *Store) confirmationStatusByID(ctx context.Context, id int64) (string, error) {
	var status string
	err := s.db.QueryRowContext(ctx, `SELECT status FROM confirmations WHERE id = ?`, id).Scan(&status)
	return status, err
}

// scanConfirmation 把一行 confirmations 记录扫描为 Confirmation，NULL 列映射为 nil 指针。
func scanConfirmation(scanner rowScanner) (Confirmation, error) {
	var (
		confirmation Confirmation
		taskID       sql.NullInt64
		consumedAt   sql.NullString
	)
	err := scanner.Scan(
		&confirmation.ID, &taskID, &confirmation.PrincipalID, &confirmation.RelayUserID,
		&confirmation.SiteID, &confirmation.ActionType, &confirmation.TargetType,
		&confirmation.TargetID, &confirmation.CanonicalPayloadHash, &confirmation.PayloadJSON,
		&confirmation.Summary, &confirmation.ConfirmationCode, &confirmation.Status,
		&confirmation.ExpiresAt, &consumedAt, &confirmation.IdempotencyKey,
		&confirmation.CreatedAt, &confirmation.UpdatedAt,
	)
	if err != nil {
		return Confirmation{}, err
	}
	if taskID.Valid {
		id := taskID.Int64
		confirmation.TaskID = &id
	}
	confirmation.ConsumedAt = stringPtrOrNil(consumedAt)
	return confirmation, nil
}
