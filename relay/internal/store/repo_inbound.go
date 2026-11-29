package store

import (
	"context"
	"database/sql"
	"fmt"
)

// RecordInbound 记录一条入站消息并执行去重。
//
// 去重依据是 (channel_account_id, external_message_id) 唯一约束，
// 按 docs/queue-and-recovery.md「消息去重」：重复投递返回已有行的 id，
// 由调用方回放已有处理结果，绝不重新执行写操作。
// 首次插入的 processing_status 为 received。
func (s *Store) RecordInbound(ctx context.Context, in RecordInboundInput) (id int64, duplicate bool, err error) {
	now := nowTimestamp()
	result, err := s.db.ExecContext(ctx,
		`INSERT INTO inbound_messages
		     (channel_account_id, external_message_id, external_user_id, message_type,
		      payload_sha256, dedup_expires_at, processing_status, received_at, created_at, updated_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		 ON CONFLICT (channel_account_id, external_message_id) DO NOTHING`,
		in.ChannelAccountID, in.ExternalMessageID, in.ExternalUserID, in.MessageType,
		in.PayloadSHA256, in.DedupExpiresAt, InboundStatusReceived, now, now, now,
	)
	if err != nil {
		return 0, false, fmt.Errorf("store: record inbound: %w", err)
	}

	affected, err := result.RowsAffected()
	if err != nil {
		return 0, false, fmt.Errorf("store: record inbound: %w", err)
	}
	if affected == 0 {
		// 冲突即重复投递：读回已存在行的 id，duplicate=true。
		existingID, err := s.inboundIDByExternalMessage(ctx, in.ChannelAccountID, in.ExternalMessageID)
		if err != nil {
			return 0, false, fmt.Errorf("store: record inbound: %w", err)
		}
		return existingID, true, nil
	}

	insertedID, err := result.LastInsertId()
	if err != nil {
		return 0, false, fmt.Errorf("store: record inbound: %w", err)
	}
	return insertedID, false, nil
}

// MarkInboundProcessed 把入站消息标记为已处理，并清空上一次失败留下的错误码。
func (s *Store) MarkInboundProcessed(ctx context.Context, id int64) error {
	return s.markInbound(ctx, id, InboundStatusProcessed, "")
}

// MarkInboundFailed 把入站消息标记为处理失败并记录稳定错误码。
// 错误码来自错误码目录，不得拼接凭据、正文或响应内容。
func (s *Store) MarkInboundFailed(ctx context.Context, id int64, errorCode string) error {
	return s.markInbound(ctx, id, InboundStatusFailed, errorCode)
}

// markInbound 更新入站消息的处理状态；目标行不存在时返回包装的 sql.ErrNoRows。
func (s *Store) markInbound(ctx context.Context, id int64, status, errorCode string) error {
	now := nowTimestamp()
	result, err := s.db.ExecContext(ctx,
		`UPDATE inbound_messages
		    SET processing_status = ?,
		        error_code        = ?,
		        updated_at        = ?
		  WHERE id = ?`,
		status, nullableString(errorCode), now, id,
	)
	if err != nil {
		return fmt.Errorf("store: mark inbound %s: %w", status, err)
	}

	affected, err := result.RowsAffected()
	if err != nil {
		return fmt.Errorf("store: mark inbound %s: %w", status, err)
	}
	if affected == 0 {
		return fmt.Errorf("store: mark inbound %s: %w", status, sql.ErrNoRows)
	}
	return nil
}

// inboundIDByExternalMessage 按去重键读取已存在消息的 id。
func (s *Store) inboundIDByExternalMessage(ctx context.Context, channelAccountID int64, externalMessageID string) (int64, error) {
	var id int64
	err := s.db.QueryRowContext(ctx,
		`SELECT id FROM inbound_messages WHERE channel_account_id = ? AND external_message_id = ?`,
		channelAccountID, externalMessageID,
	).Scan(&id)
	if err != nil {
		return 0, err
	}
	return id, nil
}
