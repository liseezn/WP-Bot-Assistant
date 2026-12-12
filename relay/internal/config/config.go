// Package config 负责 Relay 的环境变量配置加载与启动期校验。
//
// 约定（见 docs/config-reference.md 第 2.3、2.5、3 节）：
//   - 只从环境变量读取，不读配置文件，不做静默降级；
//   - 缺失必填项、枚举不命中白名单、数值越界、布尔非法都视为非法配置，启动即退出；
//   - 错误信息只包含变量名与失败原因，绝不包含变量值（避免把值写进日志）。
package config

import (
	"encoding/base64"
	"errors"
	"fmt"
	"net"
	"net/url"
	"strconv"
	"strings"
)

// 白名单取值（docs/config-reference.md 第 3.1、3.2、3.8 节）。
const (
	EnvDev  = "dev"
	EnvTest = "test"
	EnvProd = "prod"

	LogLevelDebug = "debug"
	LogLevelInfo  = "info"
	LogLevelWarn  = "warn"
	LogLevelError = "error"

	LogFormatJSON = "json"
	LogFormatText = "text"

	// iLink SDK 白名单（docs/ilink-validation.md）。取值是「仓库 + 版本」，
	// 必须与验证报告登记的上游版本一致，未登记值拒绝启动。
	IlinkSDKLibX = "lib-x/ilink@v0.2.0"

	// AI Provider 白名单（docs/config-reference.md 3.9）。取值只能是这里登记过的；
	// openai_compatible 用于自建网关，必须显式提供 AI_BASE_URL。
	AIProviderOpenAI     = "openai"
	AIProviderDeepSeek   = "deepseek"
	AIProviderCompatible = "openai_compatible"
)

// 默认值与取值范围（docs/config-reference.md 第 3.2、3.8 节）。
const (
	defaultLogLevel        = LogLevelInfo
	defaultLogFormat       = LogFormatJSON
	defaultHTTPListenAddr  = "127.0.0.1:8080"
	defaultDBBusyTimeoutMS = 5000

	// Phase 2 站点调用与消息处理默认值（docs/config-reference.md 第 3 节）。
	defaultWPHTTPTimeoutMS     = 15000
	defaultWPMaxBodyBytes      = 262144
	defaultWPPerPageMax        = 50
	defaultDedupRetentionHours = 72
	defaultRateLimitPerMinute  = 30
	defaultConfirmationTTL     = 300
	defaultTaskMaxAttempts     = 5
	defaultTaskBackoffBaseMS   = 2000
	defaultSiteEventPollSEC    = 60

	// AI 编排默认值（docs/config-reference.md 3.9）。
	defaultAITimeoutMS       = 30000
	defaultAIMaxOutputTokens = 1024
	defaultAIContextTurns    = 10

	// iLink 通道默认值（docs/config-reference.md 3.4）。
	defaultIlinkSessionFile        = "/data/ilink/session.json"
	defaultIlinkReconnectBackoffMS = 5000

	// MinDBBusyTimeoutMS / MaxDBBusyTimeoutMS 是 DB_BUSY_TIMEOUT_MS 的合法闭区间。
	MinDBBusyTimeoutMS = 1
	MaxDBBusyTimeoutMS = 60000

	// 其余数值项的取值范围（含端点）。
	MinWPHTTPTimeoutMS         = 1000
	MaxWPHTTPTimeoutMS         = 120000
	MinWPMaxBodyBytes          = 1024
	MaxWPMaxBodyBytes          = 10485760
	MinWPPerPageMax            = 1
	MaxWPPerPageMax            = 100
	MinDedupRetentionHours     = 1
	MaxDedupRetentionHours     = 8760
	MinRateLimitPerMinute      = 1
	MaxRateLimitPerMinute      = 6000
	MinConfirmationTTL         = 60
	MaxConfirmationTTL         = 900
	MinTaskMaxAttempts         = 1
	MaxTaskMaxAttempts         = 20
	MinTaskBackoffBaseMS       = 100
	MaxTaskBackoffBaseMS       = 600000
	MinSiteEventPollSEC        = 10
	MaxSiteEventPollSEC        = 3600
	MinIlinkReconnectBackoffMS = 500
	MaxIlinkReconnectBackoffMS = 600000
	MinAITimeoutMS             = 1000
	MaxAITimeoutMS             = 120000
	MinAIMaxOutputTokens       = 0 // 0 = 不限制（不下发 max_tokens）
	MaxAIMaxOutputTokens       = 1000000
	MinAIContextTurns          = 0 // 0 = 不限制
	MaxAIContextTurns          = 10000

	// encryptionKeyBytes 是 AES-256 密钥的字节长度。
	encryptionKeyBytes = 32
)

// 环境变量名（与 docs/config-reference.md 及根目录 .env.example 保持一致）。
const (
	envAppEnv                 = "APP_ENV"
	envLogLevel               = "LOG_LEVEL"
	envLogFormat              = "LOG_FORMAT"
	envHTTPListenAddr         = "HTTP_LISTEN_ADDR"
	envDatabasePath           = "DATABASE_PATH"
	envDBBusyTimeout          = "DB_BUSY_TIMEOUT_MS"
	envDBWALEnabled           = "DB_WAL_ENABLED"
	envMetricsEnabled         = "METRICS_ENABLED"
	envAudioConvertCmd        = "AUDIO_CONVERT_CMD"
	envContextV2Enabled       = "CONTEXT_V2_ENABLED"
	envToolPromptDynamic      = "TOOL_PROMPT_DYNAMIC_ENABLED"
	envQuoteLastReplyFallback = "QUOTE_LAST_REPLY_FALLBACK"

	envEncryptionKey      = "ENCRYPTION_KEY"
	envEncryptionKeyFile  = "ENCRYPTION_KEY_FILE"
	envWPHTTPTimeout      = "WP_HTTP_TIMEOUT_MS"
	envWPMaxBodyBytes     = "WP_MAX_BODY_BYTES"
	envWPPerPageMax       = "WP_PER_PAGE_MAX"
	envSSRFAllowPrivate   = "SSRF_ALLOW_PRIVATE_NETWORKS"
	envDedupRetention     = "DEDUP_RETENTION_HOURS"
	envRateLimitPerMinute = "RATE_LIMIT_PER_MINUTE"
	envConfirmationTTL    = "CONFIRMATION_TTL_SECONDS"
	envTaskMaxAttempts    = "TASK_MAX_ATTEMPTS"
	envTaskBackoffBaseMS  = "TASK_BACKOFF_BASE_MS"
	envSiteEventPollSEC   = "SITE_EVENTS_POLL_SECONDS"

	envIlinkSDK           = "ILINK_SDK"
	envIlinkCredentialRef = "ILINK_CREDENTIAL_REF"
	envIlinkSessionFile   = "ILINK_SESSION_FILE"
	envIlinkReconnectMS   = "ILINK_RECONNECT_BACKOFF_MS"

	envAIEnabled         = "AI_ENABLED"
	envAIProvider        = "AI_PROVIDER"
	envAIBaseURL         = "AI_BASE_URL"
	envAIAPIKey          = "AI_API_KEY"
	envAIModel           = "AI_MODEL"
	envAITimeoutMS       = "AI_TIMEOUT_MS"
	envAIMaxOutputTokens = "AI_MAX_OUTPUT_TOKENS"
	envAIContextTurns    = "AI_CONTEXT_TURNS"
)

// ErrInvalid 是配置非法的哨兵错误，调用方可用 errors.Is 判定。
var ErrInvalid = errors.New("invalid configuration")

// Config 是 Relay 的启动配置。
//
// 覆盖 Phase 2 已落地的能力：SQLite、运维探针、站点调用与消息去重。
// AI、iLink 等后续阶段的配置在接入时补充；凭据类取值（EncryptionKey 等）
// 一律不得写入日志或错误信息。
type Config struct {
	AppEnv          string
	LogLevel        string
	LogFormat       string
	HTTPListenAddr  string
	DatabasePath    string
	DBBusyTimeoutMS int
	DBWALEnabled    bool
	MetricsEnabled  bool
	// AudioConvertCmd 是可选的音频转换命令（含 {in}/{out} 占位符），
	// 用于把微信 SILK/AMR 语音转成浏览器可播放的 MP3；留空则原样上传。
	AudioConvertCmd string
	// ContextV2Enabled 控制是否使用持久化会话上下文（Task Context V2）。
	// 默认开启；存储异常时自动回落到内存上下文。
	ContextV2Enabled bool
	// ToolPromptDynamic 控制是否按用户消息动态挑选工具进提示词（阶段六）。
	// 默认开启；关闭时回退到完整工具清单。
	ToolPromptDynamic bool
	// QuoteLastReplyFallback 开启「引用机器人消息时用该用户最近回复兜底」的启发式。
	// 默认关闭：它可能注入错误引用，导致模型答非所问。
	QuoteLastReplyFallback bool

	// EncryptionKey 是 base64(std) 编码的 32 字节 AES-256 密钥；与 EncryptionKeyFile 二选一。
	EncryptionKey     string
	EncryptionKeyFile string

	WPHTTPTimeoutMS int
	WPMaxBodyBytes  int
	WPPerPageMax    int

	SSRFAllowPrivateNetworks bool

	DedupRetentionHours int
	RateLimitPerMinute  int

	ConfirmationTTLSeconds int
	TaskMaxAttempts        int
	TaskBackoffBaseMS      int

	SiteEventPollSeconds int

	// 通道适配（docs/config-reference.md 3.4）。IlinkSDK 为空表示不启用真实通道，
	// serve 只提供 HTTP 管理端点；本地联调仍可用 channel stdio。
	IlinkSDK                string
	IlinkCredentialRef      string
	IlinkSessionFile        string
	IlinkReconnectBackoffMS int

	// AI 编排（docs/config-reference.md 3.9）。AIEnabled 为 false 时以下字段全部忽略，
	// 处理器只走确定性命令；为 true 时 Provider/APIKey/Model 必填，启动期一次校验完。
	AIEnabled         bool
	AIProvider        string
	AIBaseURL         string
	AIAPIKey          string
	AIModel           string
	AITimeoutMS       int
	AIMaxOutputTokens int
	AIContextTurns    int
}

// ResolvedAIBaseURL 返回实际使用的模型端点：显式配置优先，否则用 Provider 官方端点。
// openai_compatible 没有官方端点，只能由 AI_BASE_URL 指定（启动期已校验必填）。
func (c Config) ResolvedAIBaseURL() string {
	if c.AIBaseURL != "" {
		return c.AIBaseURL
	}
	return aiProviderDefaultBaseURL(c.AIProvider)
}

// AIProviderDefaultBaseURL 返回登记过的 Provider 官方 Chat Completions 端点前缀
// （不含末尾斜杠）；未登记或没有官方端点的取值返回空字符串。
func AIProviderDefaultBaseURL(provider string) string {
	return aiProviderDefaultBaseURL(provider)
}

func aiProviderDefaultBaseURL(provider string) string {
	switch provider {
	case AIProviderOpenAI:
		return "https://api.openai.com/v1"
	case AIProviderDeepSeek:
		return "https://api.deepseek.com/v1"
	default:
		return ""
	}
}

// Problem 描述一个配置校验失败项：只有变量名与失败原因，不含变量值。
type Problem struct {
	Variable string
	Reason   string
}

// ValidationError 汇总启动期发现的全部配置问题（一次报全，避免反复重启试错）。
type ValidationError struct {
	Problems []Problem
}

// Error 实现 error。输出中只有变量名与原因，不含任何取值。
func (e *ValidationError) Error() string {
	parts := make([]string, 0, len(e.Problems))
	for _, p := range e.Problems {
		parts = append(parts, p.Variable+": "+p.Reason)
	}
	return ErrInvalid.Error() + ": " + strings.Join(parts, "; ")
}

// Unwrap 让 errors.Is(err, ErrInvalid) 成立。
func (e *ValidationError) Unwrap() error { return ErrInvalid }

type problems []Problem

func (p *problems) add(variable, reason string) {
	*p = append(*p, Problem{Variable: variable, Reason: reason})
}

func (p problems) err() error {
	if len(p) == 0 {
		return nil
	}
	return &ValidationError{Problems: p}
}

// Load 读取并校验配置。
//
// getenv 与 os.Getenv 语义一致：无法区分「未设置」与「显式空字符串」，两者都按
// 未设置处理。必填项因此报错；可选项回落到默认值（docs/config-reference.md 2.5）。
// 不做 trim 或大小写模糊匹配（布尔值除外，见 parseBoolSetting）。
func Load(getenv func(string) string) (*Config, error) {
	if getenv == nil {
		return nil, errors.New("config: getenv must not be nil")
	}

	var found problems
	cfg := &Config{
		AppEnv:         getenv(envAppEnv),
		LogLevel:       valueOrDefault(getenv(envLogLevel), defaultLogLevel),
		LogFormat:      valueOrDefault(getenv(envLogFormat), defaultLogFormat),
		HTTPListenAddr: valueOrDefault(getenv(envHTTPListenAddr), defaultHTTPListenAddr),
		DatabasePath:   getenv(envDatabasePath),
	}
	cfg.DBBusyTimeoutMS = parseIntSetting(envDBBusyTimeout, getenv(envDBBusyTimeout), defaultDBBusyTimeoutMS, &found)
	cfg.DBWALEnabled = parseBoolSetting(envDBWALEnabled, getenv(envDBWALEnabled), false, &found)
	cfg.MetricsEnabled = parseBoolSetting(envMetricsEnabled, getenv(envMetricsEnabled), false, &found)
	cfg.AudioConvertCmd = strings.TrimSpace(getenv(envAudioConvertCmd))
	cfg.ContextV2Enabled = parseBoolSetting(envContextV2Enabled, getenv(envContextV2Enabled), true, &found)
	cfg.ToolPromptDynamic = parseBoolSetting(envToolPromptDynamic, getenv(envToolPromptDynamic), true, &found)
	cfg.QuoteLastReplyFallback = parseBoolSetting(envQuoteLastReplyFallback, getenv(envQuoteLastReplyFallback), false, &found)
	cfg.EncryptionKey = getenv(envEncryptionKey)
	cfg.EncryptionKeyFile = getenv(envEncryptionKeyFile)
	cfg.WPHTTPTimeoutMS = parseIntSetting(envWPHTTPTimeout, getenv(envWPHTTPTimeout), defaultWPHTTPTimeoutMS, &found)
	cfg.WPMaxBodyBytes = parseIntSetting(envWPMaxBodyBytes, getenv(envWPMaxBodyBytes), defaultWPMaxBodyBytes, &found)
	cfg.WPPerPageMax = parseIntSetting(envWPPerPageMax, getenv(envWPPerPageMax), defaultWPPerPageMax, &found)
	cfg.SSRFAllowPrivateNetworks = parseBoolSetting(envSSRFAllowPrivate, getenv(envSSRFAllowPrivate), false, &found)
	cfg.DedupRetentionHours = parseIntSetting(envDedupRetention, getenv(envDedupRetention), defaultDedupRetentionHours, &found)
	cfg.RateLimitPerMinute = parseIntSetting(envRateLimitPerMinute, getenv(envRateLimitPerMinute), defaultRateLimitPerMinute, &found)
	cfg.ConfirmationTTLSeconds = parseIntSetting(envConfirmationTTL, getenv(envConfirmationTTL), defaultConfirmationTTL, &found)
	cfg.TaskMaxAttempts = parseIntSetting(envTaskMaxAttempts, getenv(envTaskMaxAttempts), defaultTaskMaxAttempts, &found)
	cfg.TaskBackoffBaseMS = parseIntSetting(envTaskBackoffBaseMS, getenv(envTaskBackoffBaseMS), defaultTaskBackoffBaseMS, &found)
	cfg.SiteEventPollSeconds = parseIntSetting(envSiteEventPollSEC, getenv(envSiteEventPollSEC), defaultSiteEventPollSEC, &found)
	cfg.IlinkSDK = getenv(envIlinkSDK)
	cfg.IlinkCredentialRef = getenv(envIlinkCredentialRef)
	cfg.IlinkSessionFile = valueOrDefault(getenv(envIlinkSessionFile), defaultIlinkSessionFile)
	cfg.IlinkReconnectBackoffMS = parseIntSetting(
		envIlinkReconnectMS, getenv(envIlinkReconnectMS), defaultIlinkReconnectBackoffMS, &found)
	cfg.AIEnabled = parseBoolSetting(envAIEnabled, getenv(envAIEnabled), false, &found)
	cfg.AIProvider = getenv(envAIProvider)
	cfg.AIBaseURL = getenv(envAIBaseURL)
	cfg.AIAPIKey = getenv(envAIAPIKey)
	cfg.AIModel = getenv(envAIModel)
	cfg.AITimeoutMS = parseIntSetting(envAITimeoutMS, getenv(envAITimeoutMS), defaultAITimeoutMS, &found)
	cfg.AIMaxOutputTokens = parseIntSetting(
		envAIMaxOutputTokens, getenv(envAIMaxOutputTokens), defaultAIMaxOutputTokens, &found)
	cfg.AIContextTurns = parseIntSetting(
		envAIContextTurns, getenv(envAIContextTurns), defaultAIContextTurns, &found)

	if err := cfg.Validate(); err != nil {
		var invalid *ValidationError
		if errors.As(err, &invalid) {
			found = append(found, invalid.Problems...)
		} else {
			// 理论上不可达：Validate 只返回 ValidationError。
			return nil, fmt.Errorf("config: validate: %w", err)
		}
	}

	if err := found.err(); err != nil {
		return nil, err
	}
	return cfg, nil
}

// Validate 校验已加载配置的取值。
//
// 启动期由 Load 调用；运行期由 /readyz 的 config 检查复用（docs/observability.md 7.2）。
func (c *Config) Validate() error {
	var found problems

	checkEnum(&found, envAppEnv, c.AppEnv, []string{EnvDev, EnvTest, EnvProd}, true)
	checkEnum(&found, envLogLevel, c.LogLevel, []string{LogLevelDebug, LogLevelInfo, LogLevelWarn, LogLevelError}, true)
	checkEnum(&found, envLogFormat, c.LogFormat, []string{LogFormatJSON, LogFormatText}, true)

	if c.DatabasePath == "" {
		found.add(envDatabasePath, "required but not set")
	}

	if c.DBBusyTimeoutMS < MinDBBusyTimeoutMS || c.DBBusyTimeoutMS > MaxDBBusyTimeoutMS {
		found.add(envDBBusyTimeout, fmt.Sprintf("must be within %d..%d", MinDBBusyTimeoutMS, MaxDBBusyTimeoutMS))
	}

	if err := validateListenAddr(c.HTTPListenAddr); err != nil {
		found.add(envHTTPListenAddr, err.Error())
	}

	checkRange(&found, envWPHTTPTimeout, c.WPHTTPTimeoutMS, MinWPHTTPTimeoutMS, MaxWPHTTPTimeoutMS)
	checkRange(&found, envWPMaxBodyBytes, c.WPMaxBodyBytes, MinWPMaxBodyBytes, MaxWPMaxBodyBytes)
	checkRange(&found, envWPPerPageMax, c.WPPerPageMax, MinWPPerPageMax, MaxWPPerPageMax)
	checkRange(&found, envDedupRetention, c.DedupRetentionHours, MinDedupRetentionHours, MaxDedupRetentionHours)
	checkRange(&found, envRateLimitPerMinute, c.RateLimitPerMinute, MinRateLimitPerMinute, MaxRateLimitPerMinute)
	checkRange(&found, envConfirmationTTL, c.ConfirmationTTLSeconds, MinConfirmationTTL, MaxConfirmationTTL)
	checkRange(&found, envTaskMaxAttempts, c.TaskMaxAttempts, MinTaskMaxAttempts, MaxTaskMaxAttempts)
	checkRange(&found, envTaskBackoffBaseMS, c.TaskBackoffBaseMS, MinTaskBackoffBaseMS, MaxTaskBackoffBaseMS)
	checkRange(&found, envSiteEventPollSEC, c.SiteEventPollSeconds, MinSiteEventPollSEC, MaxSiteEventPollSEC)

	checkEncryptionKey(&found, c.EncryptionKey, c.EncryptionKeyFile)

	validateIlink(&found, c)
	validateAI(&found, c)

	return found.err()
}

// validateIlink 校验通道配置；ILINK_SDK 为空时整组忽略（不启用真实通道）。
//
// 凭据文件的内容与权限在适配器启动时校验（config 层只做名称与范围校验，
// 避免把文件内容读进日志或错误信息）。
func validateIlink(found *problems, c *Config) {
	if c.IlinkSDK == "" {
		return
	}
	checkEnum(found, envIlinkSDK, c.IlinkSDK, []string{IlinkSDKLibX}, true)
	if strings.TrimSpace(c.IlinkCredentialRef) == "" {
		found.add(envIlinkCredentialRef, "required when ILINK_SDK is set")
	}
	if strings.TrimSpace(c.IlinkSessionFile) == "" {
		found.add(envIlinkSessionFile, "must not be empty when ILINK_SDK is set")
	}
	checkRange(found, envIlinkReconnectMS, c.IlinkReconnectBackoffMS,
		MinIlinkReconnectBackoffMS, MaxIlinkReconnectBackoffMS)
}

// validateAI 校验 AI 编排配置；AI_ENABLED=false 时整组忽略，避免关闭能力还要先配齐密钥。
func validateAI(found *problems, c *Config) {
	if !c.AIEnabled {
		return
	}
	checkEnum(found, envAIProvider, c.AIProvider,
		[]string{AIProviderOpenAI, AIProviderDeepSeek, AIProviderCompatible}, true)
	checkRange(found, envAITimeoutMS, c.AITimeoutMS, MinAITimeoutMS, MaxAITimeoutMS)
	checkRange(found, envAIMaxOutputTokens, c.AIMaxOutputTokens, MinAIMaxOutputTokens, MaxAIMaxOutputTokens)
	checkRange(found, envAIContextTurns, c.AIContextTurns, MinAIContextTurns, MaxAIContextTurns)

	if c.AIAPIKey == "" {
		found.add(envAIAPIKey, "required when AI_ENABLED=true")
	}

	switch model := c.AIModel; {
	case model == "":
		found.add(envAIModel, "required when AI_ENABLED=true")
	case len([]rune(model)) > 128:
		found.add(envAIModel, "must be at most 128 characters")
	case strings.ContainsAny(model, " \t\r\n"):
		found.add(envAIModel, "must not contain whitespace")
	}

	if c.AIBaseURL == "" {
		if c.AIProvider == AIProviderCompatible {
			found.add(envAIBaseURL, "required when AI_PROVIDER=openai_compatible")
		}
		return
	}
	if err := validateAIBaseURL(c.AIBaseURL); err != nil {
		found.add(envAIBaseURL, err.Error())
	}
}

// validateAIBaseURL 要求 HTTPS、无内嵌凭据、无查询串与片段，避免把 API Key 与提示词
// 发往明文或语义不明确的地址（docs/config-reference.md 3.9）。
func validateAIBaseURL(raw string) error {
	parsed, err := url.Parse(raw)
	if err != nil {
		return errors.New("must be a valid URL")
	}
	if parsed.Scheme != "https" {
		return errors.New("must use https scheme")
	}
	if parsed.Host == "" {
		return errors.New("must include a host")
	}
	if parsed.User != nil {
		return errors.New("must not embed credentials")
	}
	if parsed.RawQuery != "" || parsed.Fragment != "" {
		return errors.New("must not include query or fragment")
	}
	return nil
}

// checkRange 校验整数配置是否落在闭区间内。
func checkRange(found *problems, variable string, value, min, max int) {
	if value < min || value > max {
		found.add(variable, fmt.Sprintf("must be within %d..%d", min, max))
	}
}

// checkEncryptionKey 校验密钥来源：ENCRYPTION_KEY 与 ENCRYPTION_KEY_FILE 恰好设置一个，
// 内联值必须是 base64(std) 编码的 32 字节。文件内容在 secret.LoadKey 打开时校验（启动期）。
func checkEncryptionKey(found *problems, inline, file string) {
	hasInline, hasFile := inline != "", file != ""
	switch {
	case !hasInline && !hasFile:
		found.add(envEncryptionKey, "required: set ENCRYPTION_KEY or ENCRYPTION_KEY_FILE")
		return
	case hasInline && hasFile:
		found.add(envEncryptionKey, "must not be set together with ENCRYPTION_KEY_FILE")
		return
	case !hasInline:
		return
	}
	key, err := base64.StdEncoding.DecodeString(strings.TrimSpace(inline))
	if err != nil {
		found.add(envEncryptionKey, "must be base64(std) encoded")
		return
	}
	if len(key) != encryptionKeyBytes {
		found.add(envEncryptionKey, fmt.Sprintf("must decode to %d bytes", encryptionKeyBytes))
	}
}

func valueOrDefault(value, fallback string) string {
	if value == "" {
		return fallback
	}
	return value
}

func parseIntSetting(variable, raw string, fallback int, found *problems) int {
	if raw == "" {
		return fallback
	}
	n, err := strconv.Atoi(raw)
	if err != nil {
		found.add(variable, "must be a base-10 integer")
		return fallback
	}
	return n
}

// parseBoolSetting 解析布尔配置。
//
// 接受 true / false（大小写不敏感）与 1 / 0；其余拼写（如 yes、on）一律非法，
// 不做猜测（docs/config-reference.md 2.5 把 1/0 是否接受交给代码决定）。
func parseBoolSetting(variable, raw string, fallback bool, found *problems) bool {
	if raw == "" {
		return fallback
	}
	switch strings.ToLower(raw) {
	case "true", "1":
		return true
	case "false", "0":
		return false
	}
	found.add(variable, "must be one of true, false, 1, 0")
	return fallback
}

func checkEnum(found *problems, variable, value string, allowed []string, required bool) {
	if value == "" {
		if required {
			found.add(variable, "required but not set")
		}
		return
	}
	for _, candidate := range allowed {
		if value == candidate {
			return
		}
	}
	found.add(variable, "must be one of "+strings.Join(allowed, ", "))
}

// validateListenAddr 校验 host:port 形式；端口必须是 1..65535 的十进制数字。
// 默认只监听环回地址，监听 0.0.0.0 属于运维决策，不在校验层拦截。
func validateListenAddr(addr string) error {
	if addr == "" {
		return errors.New("required but not set")
	}
	_, port, err := net.SplitHostPort(addr)
	if err != nil {
		return errors.New("must be host:port")
	}
	n, err := strconv.Atoi(port)
	if err != nil {
		return errors.New("port must be a base-10 integer")
	}
	if n < 1 || n > 65535 {
		return errors.New("port must be within 1..65535")
	}
	return nil
}
