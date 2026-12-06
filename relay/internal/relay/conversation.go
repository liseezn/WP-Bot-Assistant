package relay

import (
	"context"
	"sync"

	"github.com/liseezn/wp-bot-assistant/relay/internal/ai"
	"github.com/liseezn/wp-bot-assistant/relay/internal/store"
)

// defaultConversationTurns 是未配置时的默认保留轮次（1 轮 = 1 user + 1 assistant）。
const defaultConversationTurns = 10

// conversationStore 是进程内按用户维度的对话上下文缓存（“像聊天一样”）。
//
// 有界、只存文本、按用户隔离；重启即清空（V1.0 不落库，避免引入敏感正文持久化）。
type conversationStore struct {
	mu    sync.Mutex
	turns map[int64][]ai.Message
}

func newConversationStore() *conversationStore {
	return &conversationStore{turns: make(map[int64][]ai.Message)}
}

// History 返回该用户之前的对话（正序，最多 conversationMaxTurns 轮）。
func (c *conversationStore) History(userID int64) []ai.Message {
	c.mu.Lock()
	defer c.mu.Unlock()
	turns := c.turns[userID]
	out := make([]ai.Message, len(turns))
	copy(out, turns)
	return out
}

// Append 记录一轮对话；超出 maxTurns 上限丢弃最旧一轮。
func (c *conversationStore) Append(userID int64, user, assistant string, maxTurns int) {
	if user == "" && assistant == "" {
		return
	}
	if maxTurns < 0 {
		maxTurns = defaultConversationTurns
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	turns := c.turns[userID]
	turns = append(turns, ai.Message{Role: "user", Content: user})
	turns = append(turns, ai.Message{Role: "assistant", Content: assistant})
	if maxTurns > 0 {
		max := maxTurns * 2
		if len(turns) > max {
			turns = turns[len(turns)-max:]
		}
	}
	c.turns[userID] = turns
}

// handleNewChat 清空该用户所有会话上下文（消息与当前文章状态）。
func (p *Processor) handleNewChat(ctx context.Context, principal store.Principal, requestID string) Reply {
	p.conversations.Reset(principal.UserID)
	if sites, err := p.store.ListSitesForUser(ctx, principal.UserID); err == nil {
		for _, site := range sites {
			if err := p.contexts.Reset(ctx, principal.ID, site.ID); err != nil {
				p.logger.Warn("reset conversation failed",
					"event", "context.reset_failed", "site_id", site.ID, "error", err.Error())
			}
		}
	}
	return Reply{RequestID: requestID, Segments: splitSegments("已开始新对话，之前的上下文已清除。")}
}

// Reset 清空某用户上下文（例如「新对话」）。
func (c *conversationStore) Reset(userID int64) {
	c.mu.Lock()
	defer c.mu.Unlock()
	delete(c.turns, userID)
}
