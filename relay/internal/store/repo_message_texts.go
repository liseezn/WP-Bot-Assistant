package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
)

// 消息缓存方向。
const (
	MessageTextIn  = "in"
	MessageTextOut = "out"
)

// MessageTextInput 是一条待缓存的消息正文。
type MessageTextInput struct {
	ChannelAccountID  int64
	Direction         string
	ExternalUserID    string
	ExternalMessageID string
	Text              string
}

// SaveMessageText 写入消息正文缓存（入站按 message_id 幂等更新，出站按时间追加）。
func (s *Store) SaveMessageText(ctx context.Context, in MessageTextInput) error {
	if in.ChannelAccountID <= 0 {
		return errors.New("store: message text requires channel account")
	}
	if in.Direction != MessageTextIn && in.Direction != MessageTextOut {
		return fmt.Errorf("store: invalid message direction %q", in.Direction)
	}
	if in.Text == "" {
		return nil
	}
	now := nowTimestamp()
	if in.Direction == MessageTextIn && in.ExternalMessageID != "" {
		// 先更新后插入：SQLite 的 partial unique index 不便作为 ON CONFLICT 目标。
		result, err := s.db.ExecContext(ctx,
			`UPDATE message_texts SET text = ?
			  WHERE channel_account_id = ? AND direction = 'in' AND external_message_id = ?`,
			in.Text, in.ChannelAccountID, in.ExternalMessageID)
		if err != nil {
			return fmt.Errorf("store: save inbound text: %w", err)
		}
		if affected, _ := result.RowsAffected(); affected > 0 {
			return nil
		}
	}
	if _, err := s.db.ExecContext(ctx,
		`INSERT INTO message_texts
		     (channel_account_id, direction, external_user_id, external_message_id, text, created_at)
		 VALUES (?, ?, ?, ?, ?, ?)`,
		in.ChannelAccountID, in.Direction, in.ExternalUserID, in.ExternalMessageID, in.Text, now); err != nil {
		return fmt.Errorf("store: save message text: %w", err)
	}
	return nil
}

// FindInboundText 按消息 ID 查入站正文（没有返回空串）。
func (s *Store) FindInboundText(ctx context.Context, accountID int64, messageID string) (string, error) {
	if accountID <= 0 || messageID == "" {
		return "", nil
	}
	var text string
	err := s.db.QueryRowContext(ctx,
		`SELECT text FROM message_texts
		  WHERE channel_account_id = ? AND direction = 'in' AND external_message_id = ?`,
		accountID, messageID).Scan(&text)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("store: find inbound text: %w", err)
	}
	return text, nil
}

// LastOutboundText 返回该用户 since 之后最近一条出站回复（没有返回空串）。
func (s *Store) LastOutboundText(ctx context.Context, accountID int64, userID, since string) (string, error) {
	if accountID <= 0 || userID == "" {
		return "", nil
	}
	var text string
	err := s.db.QueryRowContext(ctx,
		`SELECT text FROM message_texts
		  WHERE channel_account_id = ? AND direction = 'out' AND external_user_id = ? AND created_at >= ?
		  ORDER BY created_at DESC, id DESC LIMIT 1`,
		accountID, userID, since).Scan(&text)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("store: last outbound text: %w", err)
	}
	return text, nil
}

// PurgeMessageTexts 删除 created_at 早于 before 的缓存行（保留期由调用方决定）。
func (s *Store) PurgeMessageTexts(ctx context.Context, before string) (int64, error) {
	result, err := s.db.ExecContext(ctx, `DELETE FROM message_texts WHERE created_at < ?`, before)
	if err != nil {
		return 0, fmt.Errorf("store: purge message texts: %w", err)
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return 0, fmt.Errorf("store: purge message texts: %w", err)
	}
	return affected, nil
}
