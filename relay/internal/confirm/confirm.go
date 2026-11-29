// Package confirm 实现高风险操作的服务端确认。
//
// 不变量（docs/confirmation-flow.md）：
//   - 确认由服务端持久化，模型不能通过输出 confirmed=true 或自然语言声称同意来绕过；
//   - 确认绑定规范化参数摘要，任何参数变化都使原确认失效；
//   - 确认一次性消费，消费与任务创建在同一个数据库事务内完成；
//   - 过期、解绑、站点凭据失效都会使待确认失效。
package confirm

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math/big"
	"strings"
	"sync"
	"time"

	"github.com/liseezn/wp-bot-assistant/relay/internal/store"
)

// 默认与约束。
const (
	DefaultTTL        = 300 * time.Second
	CodeDigits        = 6
	defaultProposeTry = 5
	maxCodeValue      = 1_000_000
	timeFormat        = "2006-01-02T15:04:05.000Z"
)

// Service 封装确认的创建、查询、消费与取消。
type Service struct {
	Store        *store.Store
	Now          func() time.Time
	ProposeTries int

	mu  sync.RWMutex
	ttl time.Duration
}

// NewService 构造确认服务；ttl <= 0 时使用 DefaultTTL。
func NewService(st *store.Store, ttl time.Duration) *Service {
	if ttl <= 0 {
		ttl = DefaultTTL
	}
	return &Service{Store: st, ttl: ttl, Now: time.Now, ProposeTries: defaultProposeTry}
}

// SetTTL 热更新确认有效期；ttl <= 0 时回落到 DefaultTTL。
func (s *Service) SetTTL(ttl time.Duration) {
	if ttl <= 0 {
		ttl = DefaultTTL
	}
	s.mu.Lock()
	s.ttl = ttl
	s.mu.Unlock()
}

// TTLValue 返回当前确认有效期。
func (s *Service) TTLValue() time.Duration {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.ttl
}

// ttlValue 是内部读取入口。
func (s *Service) ttlValue() time.Duration { return s.TTLValue() }

// Proposal 是一次确认提案。
type Proposal struct {
	PrincipalID    int64
	RelayUserID    int64
	SiteID         int64
	ActionType     string
	TargetType     string
	TargetID       string
	PayloadJSON    string
	Summary        string
	IdempotencyKey string
}

// HashPayload 计算规范化参数摘要：对 action_type、target_type、target_id 与参数体做稳定 JSON 编码后取 SHA-256。
// payloadJSON 必须是一个 JSON 对象（或空字符串，视为 {}）；非法 JSON 直接报错，不写入坏摘要。
func HashPayload(actionType, targetType, targetID, payloadJSON string) (string, error) {
	if strings.TrimSpace(payloadJSON) == "" {
		payloadJSON = "{}"
	}
	var payload any
	if err := json.Unmarshal([]byte(payloadJSON), &payload); err != nil {
		return "", fmt.Errorf("confirm: invalid payload json: %w", err)
	}
	canonical := map[string]any{
		"action_type": actionType,
		"target_type": targetType,
		"target_id":   targetID,
		"payload":     payload,
	}
	encoded, err := json.Marshal(canonical)
	if err != nil {
		return "", fmt.Errorf("confirm: canonicalize payload: %w", err)
	}
	sum := sha256.Sum256(encoded)
	return hex.EncodeToString(sum[:]), nil
}

// TaskIdempotencyKey 由「主体 + 站点 + 动作 + 参数摘要」派生，保证同一次提案重复消费最多产生一个任务。
func TaskIdempotencyKey(principalID, siteID int64, actionType, payloadHash string) string {
	raw := fmt.Sprintf("confirm|%d|%d|%s|%s", principalID, siteID, actionType, payloadHash)
	sum := sha256.Sum256([]byte(raw))
	return "cf_" + hex.EncodeToString(sum[:16])
}

// NewCode 生成 6 位十进制确认码（100000–999999），使用 crypto/rand，避免可预测。
func NewCode() (string, error) {
	n, err := rand.Int(rand.Reader, big.NewInt(maxCodeValue-100_000))
	if err != nil {
		return "", fmt.Errorf("confirm: generate code: %w", err)
	}
	return fmt.Sprintf("%06d", n.Int64()+100_000), nil
}

// Propose 创建待确认记录。确认码冲突时重试（唯一约束兜底）。
func (s *Service) Propose(ctx context.Context, p Proposal) (store.Confirmation, error) {
	if p.ActionType == "" || p.TargetType == "" || p.TargetID == "" {
		return store.Confirmation{}, fmt.Errorf("confirm: action/target are required")
	}
	if p.PrincipalID <= 0 || p.RelayUserID <= 0 || p.SiteID <= 0 {
		return store.Confirmation{}, fmt.Errorf("confirm: principal/relay user/site are required")
	}
	if p.IdempotencyKey == "" {
		return store.Confirmation{}, fmt.Errorf("confirm: idempotency key is required")
	}

	hash, err := HashPayload(p.ActionType, p.TargetType, p.TargetID, p.PayloadJSON)
	if err != nil {
		return store.Confirmation{}, err
	}
	payloadJSON := strings.TrimSpace(p.PayloadJSON)
	if payloadJSON == "" {
		payloadJSON = "{}"
	}
	expiresAt := s.now().Add(s.ttlValue()).Format(timeFormat)

	tries := s.ProposeTries
	if tries <= 0 {
		tries = defaultProposeTry
	}
	var lastErr error
	for i := 0; i < tries; i++ {
		code, err := NewCode()
		if err != nil {
			return store.Confirmation{}, err
		}
		confirmation, err := s.Store.CreateConfirmation(ctx, store.CreateConfirmationInput{
			PrincipalID:          p.PrincipalID,
			RelayUserID:          p.RelayUserID,
			SiteID:               p.SiteID,
			ActionType:           p.ActionType,
			TargetType:           p.TargetType,
			TargetID:             p.TargetID,
			CanonicalPayloadHash: hash,
			PayloadJSON:          payloadJSON,
			Summary:              p.Summary,
			ConfirmationCode:     code,
			ExpiresAt:            expiresAt,
			IdempotencyKey:       p.IdempotencyKey,
		})
		if err == nil {
			return confirmation, nil
		}
		lastErr = err
		if !isCodeCollision(err) {
			return store.Confirmation{}, err
		}
	}
	return store.Confirmation{}, fmt.Errorf("confirm: could not allocate unique code: %w", lastErr)
}

// FindPendingByCode 按确认码查待确认记录（只返回该主体在该站点下的记录）。
func (s *Service) FindPendingByCode(
	ctx context.Context, principalID, siteID int64, code string,
) (store.Confirmation, bool, error) {
	return s.Store.FindPendingConfirmationByCode(ctx, principalID, siteID, strings.TrimSpace(code))
}

// ListPending 列出主体在该站点下的全部待确认记录（用于「只有一个待确认」的短回复场景）。
func (s *Service) ListPending(ctx context.Context, principalID, siteID int64) ([]store.Confirmation, error) {
	return s.Store.ListPendingConfirmations(ctx, principalID, siteID)
}

// ConsumeInput 是消费确认并创建任务的入参。
type ConsumeInput struct {
	ConfirmationID int64
	PrincipalID    int64
	SiteID         int64
	PayloadHash    string
	Task           store.CreateTaskInput
}

// Consume 一次性消费确认并创建任务（同一数据库事务，由 store 保证）。
func (s *Service) Consume(ctx context.Context, in ConsumeInput) (store.Task, error) {
	in.Task.NextRunAt = nil
	return s.Store.ConsumeConfirmationAndCreateTask(ctx, store.ConsumeConfirmationInput{
		ConfirmationID: in.ConfirmationID,
		PrincipalID:    in.PrincipalID,
		SiteID:         in.SiteID,
		PayloadHash:    in.PayloadHash,
		Now:            s.now().Format(timeFormat),
		Task:           in.Task,
	})
}

// Cancel 取消待确认记录。
func (s *Service) Cancel(ctx context.Context, id int64) error {
	return s.Store.CancelConfirmation(ctx, id)
}

// Expire 清理已过期确认并返回数量。
func (s *Service) Expire(ctx context.Context) (int64, error) {
	return s.Store.ExpireConfirmations(ctx, s.now().Format(timeFormat))
}

func (s *Service) now() time.Time {
	if s.Now == nil {
		return time.Now().UTC()
	}
	return s.Now().UTC()
}

func isCodeCollision(err error) bool {
	return err != nil && strings.Contains(err.Error(), "confirmations.confirmation_code")
}
