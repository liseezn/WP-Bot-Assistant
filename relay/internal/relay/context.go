package relay

import (
	"context"
	"log/slog"
	"sync"

	"github.com/liseezn/wp-bot-assistant/relay/internal/ai"
	"github.com/liseezn/wp-bot-assistant/relay/internal/store"
)

// contextService 是会话上下文的统一入口（Task Context V2）。
//
// 会话按 (principal_id, site_id) 隔离并持久化到 SQLite：重启不丢，
// 不同站点之间不会混用「当前文章」。存储不可用时回落到内存缓存，
// 保证消息处理不被上下文问题阻断。
type contextService struct {
	store    *store.Store
	logger   *slog.Logger
	enabled  bool
	fallback *conversationStore

	mu    sync.Mutex
	cache map[int64]store.ConversationSession
}

func newContextService(st *store.Store, logger *slog.Logger, enabled bool, fallback *conversationStore) *contextService {
	if fallback == nil {
		fallback = newConversationStore()
	}
	return &contextService{
		store:    st,
		logger:   logger,
		enabled:  enabled,
		fallback: fallback,
		cache:    make(map[int64]store.ConversationSession),
	}
}

func (c *contextService) persistent() bool {
	return c.enabled && c.store != nil
}

// session 返回 (principal, site) 的会话；失败时返回 ok=false（调用方回落到内存）。
func (c *contextService) session(ctx context.Context, principalID, siteID int64) (store.ConversationSession, bool) {
	if !c.persistent() {
		return store.ConversationSession{}, false
	}
	session, err := c.store.EnsureConversationSession(ctx, principalID, siteID)
	if err != nil {
		if c.logger != nil {
			c.logger.Warn("conversation session unavailable, fallback to memory",
				"event", "context.session_failed", "error", err.Error())
		}
		return store.ConversationSession{}, false
	}
	c.mu.Lock()
	c.cache[principalID*1_000_003+siteID] = session
	c.mu.Unlock()
	return session, true
}

// History 返回会话历史（正序），失败时回落到内存历史。
func (c *contextService) History(ctx context.Context, principalID, siteID int64, maxTurns int) []ai.Message {
	if session, ok := c.session(ctx, principalID, siteID); ok {
		messages, err := c.store.ConversationHistory(ctx, session.ID, maxTurns)
		if err == nil {
			history := make([]ai.Message, 0, len(messages))
			for _, message := range messages {
				history = append(history, ai.Message{Role: message.Role, Content: message.Content})
			}
			return history
		}
	}
	return c.fallback.History(principalID)
}

// Append 记录一轮对话。
func (c *contextService) Append(ctx context.Context, principalID, siteID int64, user, assistant, requestID string, maxTurns int) {
	if session, ok := c.session(ctx, principalID, siteID); ok {
		_ = c.store.AppendConversationMessage(ctx, session.ID, "user", user, requestID, maxTurns)
		_ = c.store.AppendConversationMessage(ctx, session.ID, "assistant", assistant, requestID, maxTurns)
	}
	c.fallback.Append(principalID, user, assistant, maxTurns)
}

// Reset 清空会话（「新对话」）。
func (c *contextService) Reset(ctx context.Context, principalID, siteID int64) error {
	c.fallback.Reset(principalID)
	if session, ok := c.session(ctx, principalID, siteID); ok {
		return c.store.ClearConversation(ctx, session.ID)
	}
	return nil
}

// SetCurrentPost 记录当前操作的文章（用于「这篇文章」等指代）。
func (c *contextService) SetCurrentPost(ctx context.Context, principalID, siteID, postID int64, postType string) {
	session, ok := c.session(ctx, principalID, siteID)
	if !ok {
		return
	}
	state, err := c.store.GetConversationState(ctx, session.ID)
	if err != nil {
		return
	}
	state.CurrentPostID = postID
	state.CurrentPostType = postType
	_ = c.store.SetConversationState(ctx, state)
}

// SetCurrentTask 记录当前任务（用于「刚才那个任务好了吗」等指代）。
func (c *contextService) SetCurrentTask(ctx context.Context, principalID, siteID, taskID int64) {
	session, ok := c.session(ctx, principalID, siteID)
	if !ok {
		return
	}
	state, err := c.store.GetConversationState(ctx, session.ID)
	if err != nil {
		return
	}
	state.CurrentTaskID = taskID
	_ = c.store.SetConversationState(ctx, state)
}

// CurrentTask 返回当前任务 ID（没有则 0）。
func (c *contextService) CurrentTask(ctx context.Context, principalID, siteID int64) int64 {
	session, ok := c.session(ctx, principalID, siteID)
	if !ok {
		return 0
	}
	state, err := c.store.GetConversationState(ctx, session.ID)
	if err != nil {
		return 0
	}
	return state.CurrentTaskID
}

// SetPendingClarification 记录待澄清追问（JSON）。
func (c *contextService) SetPendingClarification(ctx context.Context, principalID, siteID int64, payload string) {
	session, ok := c.session(ctx, principalID, siteID)
	if !ok {
		return
	}
	state, err := c.store.GetConversationState(ctx, session.ID)
	if err != nil {
		return
	}
	state.PendingClarificationJSON = payload
	_ = c.store.SetConversationState(ctx, state)
}

// PendingClarification 返回待澄清追问（没有则空串）。
func (c *contextService) PendingClarification(ctx context.Context, principalID, siteID int64) string {
	session, ok := c.session(ctx, principalID, siteID)
	if !ok {
		return ""
	}
	state, err := c.store.GetConversationState(ctx, session.ID)
	if err != nil {
		return ""
	}
	return state.PendingClarificationJSON
}

// ClearPendingClarification 清空待澄清追问。
func (c *contextService) ClearPendingClarification(ctx context.Context, principalID, siteID int64) {
	c.SetPendingClarification(ctx, principalID, siteID, "")
}

// CurrentPost 返回当前文章 ID 与类型（没有则 0/""）。
func (c *contextService) CurrentPost(ctx context.Context, principalID, siteID int64) (int64, string) {
	session, ok := c.session(ctx, principalID, siteID)
	if !ok {
		return 0, ""
	}
	state, err := c.store.GetConversationState(ctx, session.ID)
	if err != nil {
		return 0, ""
	}
	return state.CurrentPostID, state.CurrentPostType
}
