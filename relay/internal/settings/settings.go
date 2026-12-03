// Package settings 管理可热更新的运行配置：存 SQLite、密文保存敏感值、原子生效。
//
// 设计（docs/security.md 管理台一节）：
//   - 环境变量是基线，数据库覆盖基线；删除某个 key 即回落到环境变量；
//   - 敏感值（AI_API_KEY）用 ENCRYPTION_KEY 密封后入库，接口只返回是否已配置；
//   - 每次保存先完整校验候选运行快照，校验通过才落库并原子切换；
//   - 切换后通知订阅者（如重建 AI Provider），失败不回滚已保存的旧快照。
package settings

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"sort"
	"strings"
	"sync"

	"github.com/liseezn/wp-bot-assistant/relay/internal/config"
	"github.com/liseezn/wp-bot-assistant/relay/internal/secret"
	"github.com/liseezn/wp-bot-assistant/relay/internal/store"
)

// 可热更新的配置键（与 docs/config-reference.md 对应）。
const (
	KeyAIEnabled         = "ai.enabled"
	KeyAIProvider        = "ai.provider"
	KeyAIBaseURL         = "ai.base_url"
	KeyAIAPIKey          = "ai.api_key"
	KeyAIModel           = "ai.model"
	KeyAITimeoutMS       = "ai.timeout_ms"
	KeyAIMaxOutputTokens = "ai.max_output_tokens"
	KeyAIContextTurns    = "ai.context_turns"

	KeyRateLimitPerMinute     = "rate_limit.per_minute"
	KeyConfirmationTTLSeconds = "confirmation.ttl_seconds"
	KeyDedupRetentionHours    = "dedup.retention_hours"

	KeyWPHTTPTimeoutMS = "wp.http_timeout_ms"
	KeyWPPerPageMax    = "wp.per_page_max"

	KeySSRFAllowPrivate = "ssrf.allow_private_networks"

	KeySiteEventPollSeconds = "site_events.poll_seconds"
)

// SecretKeys 是需要密文保存的键。
var SecretKeys = map[string]bool{KeyAIAPIKey: true}

// AllKeys 是允许热更新的全部键（顺序稳定，便于文档与测试）。
var AllKeys = []string{
	KeyAIEnabled, KeyAIProvider, KeyAIBaseURL, KeyAIAPIKey, KeyAIModel,
	KeyAITimeoutMS, KeyAIMaxOutputTokens, KeyAIContextTurns,
	KeyRateLimitPerMinute, KeyConfirmationTTLSeconds, KeyDedupRetentionHours,
	KeyWPHTTPTimeoutMS, KeyWPPerPageMax, KeySSRFAllowPrivate, KeySiteEventPollSeconds,
}

// Manager 持有当前运行快照与原始覆盖值。
type Manager struct {
	base   config.Config
	store  *store.Store
	cipher *secret.Cipher
	logger *slog.Logger

	mu       sync.RWMutex
	runtime  config.Runtime
	stored   map[string]string
	onChange []func(config.Runtime)
}

// New 读取数据库覆盖值并构造管理器；配置非法时拒绝启动（不静默忽略）。
func New(
	base config.Config,
	st *store.Store,
	cipher *secret.Cipher,
	logger *slog.Logger,
) (*Manager, error) {
	if st == nil || cipher == nil {
		return nil, errors.New("settings: store and cipher are required")
	}
	if logger == nil {
		logger = slog.Default()
	}
	m := &Manager{
		base:   base,
		store:  st,
		cipher: cipher,
		logger: logger,
		stored: make(map[string]string),
	}
	rows, err := st.ListSettings(context.Background())
	if err != nil {
		return nil, fmt.Errorf("settings: load: %w", err)
	}
	for _, row := range rows {
		if known, _ := keyKnown(row.Key); !known {
			continue
		}
		m.stored[row.Key] = row.Value
	}
	runtime, err := m.buildRuntime(m.stored)
	if err != nil {
		return nil, fmt.Errorf("settings: invalid stored settings: %w", err)
	}
	m.runtime = runtime
	return m, nil
}

// Runtime 返回当前运行快照（只读值拷贝）。
func (m *Manager) Runtime() config.Runtime {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.runtime
}

// OverriddenKeys 返回被数据库覆盖的键（供管理台展示来源）。
func (m *Manager) OverriddenKeys() []string {
	m.mu.RLock()
	defer m.mu.RUnlock()
	keys := make([]string, 0, len(m.stored))
	for key := range m.stored {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}

// Values 返回可展示的有效值：敏感键只返回空值，另有 SecretConfigured 标记。
func (m *Manager) Values() map[string]any {
	runtime := m.Runtime()
	values := map[string]any{
		KeyAIEnabled:              runtime.AIEnabled,
		KeyAIProvider:             runtime.AIProvider,
		KeyAIBaseURL:              runtime.AIBaseURL,
		KeyAIAPIKey:               "",
		KeyAIModel:                runtime.AIModel,
		KeyAITimeoutMS:            runtime.AITimeoutMS,
		KeyAIMaxOutputTokens:      runtime.AIMaxOutputTokens,
		KeyAIContextTurns:         runtime.AIContextTurns,
		KeyRateLimitPerMinute:     runtime.RateLimitPerMinute,
		KeyConfirmationTTLSeconds: runtime.ConfirmationTTLSeconds,
		KeyDedupRetentionHours:    runtime.DedupRetentionHours,
		KeyWPHTTPTimeoutMS:        runtime.WPHTTPTimeoutMS,
		KeyWPPerPageMax:           runtime.WPPerPageMax,
		KeySSRFAllowPrivate:       runtime.SSRFAllowPrivateNetworks,
		KeySiteEventPollSeconds:   runtime.SiteEventPollSeconds,
	}
	values[KeyAIAPIKey+"_configured"] = runtime.AIAPIKey != ""
	return values
}

// Update 校验并保存一组覆盖值；返回实际变更的键。
//
// 值为 JSON 编码：bool/number/string。敏感键传空字符串表示删除该覆盖（回落到环境变量）。
func (m *Manager) Update(
	ctx context.Context,
	userID int64,
	patch map[string]json.RawMessage,
) ([]string, error) {
	if len(patch) == 0 {
		return nil, errors.New("settings: empty patch")
	}

	keys := make([]string, 0, len(patch))
	for key := range patch {
		if known, _ := keyKnown(key); !known {
			return nil, fmt.Errorf("settings: unknown key %q", key)
		}
		keys = append(keys, key)
	}
	sort.Strings(keys)

	m.mu.Lock()
	next := make(map[string]string, len(m.stored))
	for key, value := range m.stored {
		next[key] = value
	}
	rows := make([]store.Setting, 0, len(keys))
	for _, key := range keys {
		raw := patch[key]
		if SecretKeys[key] {
			var value string
			if err := json.Unmarshal(raw, &value); err != nil {
				m.mu.Unlock()
				return nil, fmt.Errorf("settings: %s must be a string", key)
			}
			if strings.TrimSpace(value) == "" {
				delete(next, key)
				rows = append(rows, store.Setting{Key: key, Value: "", Secret: true})
				continue
			}
			sealed, err := m.cipher.Seal([]byte(value))
			if err != nil {
				m.mu.Unlock()
				return nil, fmt.Errorf("settings: encrypt %s: %w", key, err)
			}
			encoded, _ := json.Marshal(sealed)
			next[key] = string(encoded)
			rows = append(rows, store.Setting{Key: key, Value: string(encoded), Secret: true})
			continue
		}
		canonical, err := canonicalJSON(raw)
		if err != nil {
			m.mu.Unlock()
			return nil, fmt.Errorf("settings: %s is not valid JSON", key)
		}
		next[key] = canonical
		rows = append(rows, store.Setting{Key: key, Value: canonical})
	}
	runtime, err := m.buildRuntime(next)
	if err != nil {
		m.mu.Unlock()
		return nil, err
	}
	m.mu.Unlock()

	if err := m.store.UpsertSettings(ctx, rows, userID); err != nil {
		return nil, err
	}

	m.mu.Lock()
	m.stored = next
	m.runtime = runtime
	listeners := append([]func(config.Runtime){}, m.onChange...)
	m.mu.Unlock()

	m.audit(ctx, userID, keys)
	for _, listener := range listeners {
		listener(runtime)
	}
	return keys, nil
}

// Subscribe 注册运行快照变更回调（用于重建 AI Provider 等）。
func (m *Manager) Subscribe(fn func(config.Runtime)) {
	if fn == nil {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.onChange = append(m.onChange, fn)
}

// buildRuntime 从基线 + 覆盖值构建候选快照并校验。
func (m *Manager) buildRuntime(stored map[string]string) (config.Runtime, error) {
	runtime := m.base.BaseRuntime()
	for key, raw := range stored {
		value, err := m.decode(key, raw)
		if err != nil {
			return config.Runtime{}, err
		}
		if err := apply(&runtime, key, value); err != nil {
			return config.Runtime{}, err
		}
	}
	if err := runtime.Validate(); err != nil {
		return config.Runtime{}, err
	}
	return runtime, nil
}

// decode 把存储值还原为 Go 值（敏感值先解密）。
func (m *Manager) decode(key, raw string) (any, error) {
	var value any
	if err := json.Unmarshal([]byte(raw), &value); err != nil {
		return nil, fmt.Errorf("%s: invalid stored JSON", key)
	}
	if SecretKeys[key] {
		sealed, ok := value.(string)
		if !ok || sealed == "" {
			return "", nil
		}
		plain, err := m.cipher.Open(sealed)
		if err != nil {
			return nil, fmt.Errorf("%s: decrypt failed: %w", key, err)
		}
		return string(plain), nil
	}
	return value, nil
}

// apply 把一个值写入候选快照。
func apply(runtime *config.Runtime, key string, value any) error {
	var ok bool
	switch key {
	case KeyAIEnabled:
		runtime.AIEnabled, ok = value.(bool)
	case KeyAIProvider:
		runtime.AIProvider, ok = value.(string)
	case KeyAIBaseURL:
		runtime.AIBaseURL, ok = value.(string)
	case KeyAIAPIKey:
		runtime.AIAPIKey, ok = value.(string)
	case KeyAIModel:
		runtime.AIModel, ok = value.(string)
	case KeyAITimeoutMS:
		runtime.AITimeoutMS, ok = asInt(value)
	case KeyAIMaxOutputTokens:
		runtime.AIMaxOutputTokens, ok = asInt(value)
	case KeyAIContextTurns:
		runtime.AIContextTurns, ok = asInt(value)
	case KeyRateLimitPerMinute:
		runtime.RateLimitPerMinute, ok = asInt(value)
	case KeyConfirmationTTLSeconds:
		runtime.ConfirmationTTLSeconds, ok = asInt(value)
	case KeyDedupRetentionHours:
		runtime.DedupRetentionHours, ok = asInt(value)
	case KeyWPHTTPTimeoutMS:
		runtime.WPHTTPTimeoutMS, ok = asInt(value)
	case KeyWPPerPageMax:
		runtime.WPPerPageMax, ok = asInt(value)
	case KeySSRFAllowPrivate:
		runtime.SSRFAllowPrivateNetworks, ok = value.(bool)
	case KeySiteEventPollSeconds:
		runtime.SiteEventPollSeconds, ok = asInt(value)
	default:
		return fmt.Errorf("settings: unknown key %q", key)
	}
	if !ok {
		return fmt.Errorf("settings: %s has wrong type", key)
	}
	return nil
}

func asInt(value any) (int, bool) {
	number, ok := value.(float64)
	if !ok || number != float64(int(number)) {
		return 0, false
	}
	return int(number), true
}

// canonicalJSON 把输入 JSON 规范化（数字/字符串/布尔统一编码）。
func canonicalJSON(raw json.RawMessage) (string, error) {
	var value any
	decoder := json.NewDecoder(strings.NewReader(string(raw)))
	decoder.UseNumber()
	if err := decoder.Decode(&value); err != nil {
		return "", err
	}
	encoded, err := json.Marshal(value)
	if err != nil {
		return "", err
	}
	return string(encoded), nil
}

func keyKnown(key string) (bool, bool) {
	for _, candidate := range AllKeys {
		if candidate == key {
			_, secret := SecretKeys[key]
			return true, secret
		}
	}
	return false, false
}

// audit 记录配置变更（只记键名，不记值）。
func (m *Manager) audit(ctx context.Context, userID int64, keys []string) {
	encoded, _ := json.Marshal(map[string]any{"keys": keys})
	var actor *int64
	if userID > 0 {
		actor = &userID
	}
	if err := m.store.AppendAudit(ctx, store.AuditInput{
		ActorType:    "admin",
		ActorID:      actor,
		EventType:    "settings.updated",
		Result:       store.AuditResultSuccess,
		MetadataJSON: string(encoded),
	}); err != nil {
		m.logger.Error("audit write failed", "event", "audit.write_failed", "error", err)
	}
}
