package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
)

// ConversationSession 是按 (principal, site) 隔离的会话。
type ConversationSession struct {
	ID          int64
	PrincipalID int64
	SiteID      int64
	CreatedAt   string
	UpdatedAt   string
}

// ConversationMessage 是一条会话消息（只存文本）。
type ConversationMessage struct {
	Role      string
	Content   string
	RequestID string
	CreatedAt string
}

// ConversationState 是会话的「当前操作」状态，用于跨请求延续任务。
type ConversationState struct {
	SessionID       int64
	CurrentPostID   int64
	CurrentPostType string
	CurrentTaskID   int64
	LastActionType  string
	LastResultJSON  string
	// PendingClarificationJSON 保存待澄清追问（缺参数时写入，用户下一句补齐后清空）。
	PendingClarificationJSON string
	UpdatedAt                string
}

// EnsureConversationSession 返回 (principal, site) 的会话，不存在则创建。
func (s *Store) EnsureConversationSession(ctx context.Context, principalID, siteID int64) (ConversationSession, error) {
	if principalID <= 0 || siteID <= 0 {
		return ConversationSession{}, errors.New("store: conversation session requires principal and site")
	}
	now := nowTimestamp()
	if _, err := s.db.ExecContext(ctx,
		`INSERT INTO conversation_sessions (principal_id, site_id, created_at, updated_at)
		 VALUES (?, ?, ?, ?)
		 ON CONFLICT (principal_id, site_id) DO UPDATE SET updated_at = excluded.updated_at`,
		principalID, siteID, now, now); err != nil {
		return ConversationSession{}, fmt.Errorf("store: ensure conversation session: %w", err)
	}
	var session ConversationSession
	err := s.db.QueryRowContext(ctx,
		`SELECT id, principal_id, site_id, created_at, updated_at
		   FROM conversation_sessions WHERE principal_id = ? AND site_id = ?`,
		principalID, siteID).Scan(&session.ID, &session.PrincipalID, &session.SiteID, &session.CreatedAt, &session.UpdatedAt)
	if err != nil {
		return ConversationSession{}, fmt.Errorf("store: load conversation session: %w", err)
	}
	return session, nil
}

// AppendConversationMessage 追加一条消息，并按 keepTurns 裁剪历史（keepTurns<=0 不裁剪）。
func (s *Store) AppendConversationMessage(ctx context.Context, sessionID int64, role, content, requestID string, keepTurns int) error {
	if sessionID <= 0 {
		return errors.New("store: conversation message requires session")
	}
	if content == "" {
		return nil
	}
	if _, err := s.db.ExecContext(ctx,
		`INSERT INTO conversation_messages (session_id, role, content, request_id, created_at)
		 VALUES (?, ?, ?, NULLIF(?, ''), ?)`,
		sessionID, role, content, requestID, nowTimestamp()); err != nil {
		return fmt.Errorf("store: append conversation message: %w", err)
	}
	if keepTurns > 0 {
		keep := int64(keepTurns * 2)
		if _, err := s.db.ExecContext(ctx,
			`DELETE FROM conversation_messages
			  WHERE session_id = ? AND id NOT IN (
			      SELECT id FROM conversation_messages WHERE session_id = ? ORDER BY id DESC LIMIT ?
			  )`, sessionID, sessionID, keep); err != nil {
			return fmt.Errorf("store: trim conversation messages: %w", err)
		}
	}
	return nil
}

// ConversationHistory 返回会话最近 maxTurns 轮消息（正序；maxTurns<=0 返回全部）。
func (s *Store) ConversationHistory(ctx context.Context, sessionID int64, maxTurns int) ([]ConversationMessage, error) {
	query := `SELECT role, content, COALESCE(request_id, ''), created_at
	            FROM conversation_messages WHERE session_id = ? ORDER BY id ASC`
	args := []any{sessionID}
	if maxTurns > 0 {
		query = `SELECT role, content, COALESCE(request_id, ''), created_at FROM (
		           SELECT role, content, request_id, created_at, id
		             FROM conversation_messages WHERE session_id = ? ORDER BY id DESC LIMIT ?
		         ) ORDER BY id ASC`
		args = append(args, maxTurns*2)
	}
	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("store: conversation history: %w", err)
	}
	defer func() { _ = rows.Close() }()
	messages := make([]ConversationMessage, 0, 8)
	for rows.Next() {
		var message ConversationMessage
		if err := rows.Scan(&message.Role, &message.Content, &message.RequestID, &message.CreatedAt); err != nil {
			return nil, fmt.Errorf("store: scan conversation message: %w", err)
		}
		messages = append(messages, message)
	}
	return messages, rows.Err()
}

// GetConversationState 返回会话状态；不存在时返回零值。
func (s *Store) GetConversationState(ctx context.Context, sessionID int64) (ConversationState, error) {
	state := ConversationState{SessionID: sessionID}
	err := s.db.QueryRowContext(ctx,
		`SELECT current_post_id, current_post_type, current_task_id, last_action_type, last_result_json,
		        pending_clarification_json, updated_at
		   FROM conversation_state WHERE session_id = ?`, sessionID).
		Scan(&state.CurrentPostID, &state.CurrentPostType, &state.CurrentTaskID,
			&state.LastActionType, &state.LastResultJSON, &state.PendingClarificationJSON, &state.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return state, nil
	}
	if err != nil {
		return ConversationState{}, fmt.Errorf("store: get conversation state: %w", err)
	}
	return state, nil
}

// SetConversationState 写入/更新会话状态。
func (s *Store) SetConversationState(ctx context.Context, state ConversationState) error {
	if state.SessionID <= 0 {
		return errors.New("store: conversation state requires session")
	}
	if state.LastResultJSON == "" {
		state.LastResultJSON = "{}"
	}
	_, err := s.db.ExecContext(ctx,
		`INSERT INTO conversation_state
		     (session_id, current_post_id, current_post_type, current_task_id, last_action_type, last_result_json,
		      pending_clarification_json, updated_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?)
		 ON CONFLICT (session_id) DO UPDATE SET
		     current_post_id   = excluded.current_post_id,
		     current_post_type = excluded.current_post_type,
		     current_task_id   = excluded.current_task_id,
		     last_action_type  = excluded.last_action_type,
		     last_result_json  = excluded.last_result_json,
		     pending_clarification_json = excluded.pending_clarification_json,
		     updated_at        = excluded.updated_at`,
		state.SessionID, state.CurrentPostID, state.CurrentPostType,
		state.CurrentTaskID, state.LastActionType, state.LastResultJSON,
		state.PendingClarificationJSON, nowTimestamp())
	if err != nil {
		return fmt.Errorf("store: set conversation state: %w", err)
	}
	return nil
}

// ClearConversation 清空消息并重置当前状态（「新对话」）。
func (s *Store) ClearConversation(ctx context.Context, sessionID int64) error {
	if _, err := s.db.ExecContext(ctx, `DELETE FROM conversation_messages WHERE session_id = ?`, sessionID); err != nil {
		return fmt.Errorf("store: clear conversation messages: %w", err)
	}
	if _, err := s.db.ExecContext(ctx, `DELETE FROM conversation_state WHERE session_id = ?`, sessionID); err != nil {
		return fmt.Errorf("store: clear conversation state: %w", err)
	}
	return nil
}

// PurgeExpiredConversations 删除 updated_at 早于 before 的会话（级联消息与状态）。
func (s *Store) PurgeExpiredConversations(ctx context.Context, before string) (int64, error) {
	result, err := s.db.ExecContext(ctx, `DELETE FROM conversation_sessions WHERE updated_at < ?`, before)
	if err != nil {
		return 0, fmt.Errorf("store: purge conversations: %w", err)
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return 0, fmt.Errorf("store: purge conversations: %w", err)
	}
	return affected, nil
}
