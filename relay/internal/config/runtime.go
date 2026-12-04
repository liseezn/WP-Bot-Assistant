package config

import (
	"errors"
	"fmt"
	"net/url"
	"strings"
)

// Runtime 是可热更新的运行参数快照：管理台保存后新请求立即生效。
//
// 系统级参数（监听地址、数据库路径、日志、ENCRYPTION_KEY）不在其中，
// 它们需要重启，且密钥变更必须走轮换流程。
type Runtime struct {
	AIEnabled         bool
	AIProvider        string
	AIBaseURL         string
	AIAPIKey          string
	AIModel           string
	AITimeoutMS       int
	AIMaxOutputTokens int
	AIContextTurns    int

	RateLimitPerMinute     int
	ConfirmationTTLSeconds int
	DedupRetentionHours    int

	WPHTTPTimeoutMS int
	WPPerPageMax    int

	SSRFAllowPrivateNetworks bool

	SiteEventPollSeconds int
}

// BaseRuntime 用环境变量加载的配置生成初始运行快照。
func (c Config) BaseRuntime() Runtime {
	return Runtime{
		AIEnabled:                c.AIEnabled,
		AIProvider:               c.AIProvider,
		AIBaseURL:                c.AIBaseURL,
		AIAPIKey:                 c.AIAPIKey,
		AIModel:                  c.AIModel,
		AITimeoutMS:              c.AITimeoutMS,
		AIMaxOutputTokens:        c.AIMaxOutputTokens,
		AIContextTurns:           c.AIContextTurns,
		RateLimitPerMinute:       c.RateLimitPerMinute,
		ConfirmationTTLSeconds:   c.ConfirmationTTLSeconds,
		DedupRetentionHours:      c.DedupRetentionHours,
		WPHTTPTimeoutMS:          c.WPHTTPTimeoutMS,
		WPPerPageMax:             c.WPPerPageMax,
		SSRFAllowPrivateNetworks: c.SSRFAllowPrivateNetworks,
		SiteEventPollSeconds:     c.SiteEventPollSeconds,
	}
}

// ResolvedAIBaseURL 返回实际模型端点：显式值优先，其次 Provider 官方端点。
func (r Runtime) ResolvedAIBaseURL() string {
	if r.AIBaseURL != "" {
		return r.AIBaseURL
	}
	return AIProviderDefaultBaseURL(r.AIProvider)
}

// Validate 校验运行参数；AI 未启用时忽略模型配置。
func (r Runtime) Validate() error {
	var problems []string
	add := func(format string, args ...any) { problems = append(problems, fmt.Sprintf(format, args...)) }

	if r.AIEnabled {
		switch r.AIProvider {
		case AIProviderOpenAI, AIProviderDeepSeek, AIProviderCompatible:
		default:
			add("AI_PROVIDER 必须是 openai、deepseek 或 openai_compatible")
		}
		if r.AIProvider == AIProviderCompatible && r.AIBaseURL == "" {
			add("AI_PROVIDER=openai_compatible 时必须提供 AI_BASE_URL")
		}
		if strings.TrimSpace(r.AIAPIKey) == "" {
			add("启用 AI 时必须提供 AI_API_KEY")
		}
		if strings.TrimSpace(r.AIModel) == "" {
			add("启用 AI 时必须提供 AI_MODEL")
		}
		if r.AIBaseURL != "" {
			if err := validateRuntimeBaseURL(r.AIBaseURL); err != nil {
				add("AI_BASE_URL: %v", err)
			}
		}
		if r.AITimeoutMS < MinAITimeoutMS || r.AITimeoutMS > MaxAITimeoutMS {
			add("AI_TIMEOUT_MS 必须在 %d..%d", MinAITimeoutMS, MaxAITimeoutMS)
		}
		if r.AIMaxOutputTokens < MinAIMaxOutputTokens || r.AIMaxOutputTokens > MaxAIMaxOutputTokens {
			add("AI_MAX_OUTPUT_TOKENS 必须在 %d..%d（0 表示不限制）", MinAIMaxOutputTokens, MaxAIMaxOutputTokens)
		}
		if r.AIContextTurns < MinAIContextTurns || r.AIContextTurns > MaxAIContextTurns {
			add("AI_CONTEXT_TURNS 必须在 %d..%d（0 表示不限制）", MinAIContextTurns, MaxAIContextTurns)
		}
	}
	if r.RateLimitPerMinute < MinRateLimitPerMinute || r.RateLimitPerMinute > MaxRateLimitPerMinute {
		add("RATE_LIMIT_PER_MINUTE 必须在 %d..%d", MinRateLimitPerMinute, MaxRateLimitPerMinute)
	}
	if r.ConfirmationTTLSeconds < MinConfirmationTTL || r.ConfirmationTTLSeconds > MaxConfirmationTTL {
		add("CONFIRMATION_TTL_SECONDS 必须在 %d..%d", MinConfirmationTTL, MaxConfirmationTTL)
	}
	if r.DedupRetentionHours < MinDedupRetentionHours || r.DedupRetentionHours > MaxDedupRetentionHours {
		add("DEDUP_RETENTION_HOURS 必须在 %d..%d", MinDedupRetentionHours, MaxDedupRetentionHours)
	}
	if r.WPHTTPTimeoutMS < MinWPHTTPTimeoutMS || r.WPHTTPTimeoutMS > MaxWPHTTPTimeoutMS {
		add("WP_HTTP_TIMEOUT_MS 必须在 %d..%d", MinWPHTTPTimeoutMS, MaxWPHTTPTimeoutMS)
	}
	if r.WPPerPageMax < MinWPPerPageMax || r.WPPerPageMax > MaxWPPerPageMax {
		add("WP_PER_PAGE_MAX 必须在 %d..%d", MinWPPerPageMax, MaxWPPerPageMax)
	}
	if r.SiteEventPollSeconds < MinSiteEventPollSEC || r.SiteEventPollSeconds > MaxSiteEventPollSEC {
		add("SITE_EVENTS_POLL_SECONDS 必须在 %d..%d", MinSiteEventPollSEC, MaxSiteEventPollSEC)
	}
	if len(problems) > 0 {
		return errors.New(strings.Join(problems, "；"))
	}
	return nil
}

func validateRuntimeBaseURL(raw string) error {
	parsed, err := url.Parse(raw)
	if err != nil {
		return errors.New("必须是合法 URL")
	}
	if parsed.Scheme != "https" {
		return errors.New("必须使用 https")
	}
	if parsed.Host == "" {
		return errors.New("必须包含主机名")
	}
	if parsed.User != nil {
		return errors.New("不得内嵌凭据")
	}
	return nil
}
