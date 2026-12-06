// Package relay 是 Relay 的业务处理层：把一条入站消息转换为受控的 WordPress
// 只读查询，并生成确定性的中文回复。
//
// 本包不依赖通道实现（Channel Adapter）与 HTTP 层，输入输出都是普通结构体，
// 便于用假通道与假站点做端到端测试。信任边界见 docs/architecture.md：
// 模型与通道都不能替代服务端授权，本包的每次处理都会重新解析身份与站点。
package relay

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"sync/atomic"
	"time"

	"github.com/liseezn/wp-bot-assistant/relay/internal/ai"
	"github.com/liseezn/wp-bot-assistant/relay/internal/config"
	"github.com/liseezn/wp-bot-assistant/relay/internal/confirm"
	"github.com/liseezn/wp-bot-assistant/relay/internal/secret"
	"github.com/liseezn/wp-bot-assistant/relay/internal/store"
	"github.com/liseezn/wp-bot-assistant/relay/internal/stt"
	"github.com/liseezn/wp-bot-assistant/relay/internal/tool"
	"github.com/liseezn/wp-bot-assistant/relay/internal/wpclient"
)

// 渠道提供方与占位账号。
//
// Phase 2 尚未接入真实 iLink 通道：通道账号使用固定占位值，等 Channel Adapter
// 落地后由适配器提供真实的 external_account_id（见 docs/channel-contract.md）。
const (
	ProviderDefault       = "ilink"
	ChannelAccountDefault = "default"
)

// Inbound 是一条待处理的入站文本消息。
type Inbound struct {
	ExternalUserID    string
	ExternalMessageID string
	Text              string
	// Quote 是微信“引用回复”里被引用消息的摘要（普通消息为空）。
	Quote string
}

// Reply 是给用户的确定性回复。
type Reply struct {
	RequestID string
	Segments  []string
	Replayed  bool
	ErrorCode string
}

// WPClient 是 relay 对 WordPress 站点客户端的最小依赖，便于测试替换。
type WPClient interface {
	Health(ctx context.Context) (wpclient.Health, error)
	Site(ctx context.Context) (wpclient.Site, error)
	Capabilities(ctx context.Context) (wpclient.Capabilities, error)
	ListPosts(ctx context.Context, p wpclient.ListPostsParams) (wpclient.PostList, error)
	GetPost(ctx context.Context, id int64) (wpclient.Post, error)
	CreatePost(ctx context.Context, req wpclient.CreatePostRequest, idempotencyKey string) (wpclient.Post, error)
	UpdatePost(
		ctx context.Context, id int64, req wpclient.UpdatePostRequest, expectedVersion, idempotencyKey string,
	) (wpclient.Post, error)
	PublishPost(ctx context.Context, id int64, req wpclient.PublishRequest, idempotencyKey string) (wpclient.Post, error)
	TrashPost(ctx context.Context, id int64, forceDelete bool, idempotencyKey string) (wpclient.TrashResult, error)

	ListComments(ctx context.Context, p wpclient.ListCommentsParams) (wpclient.CommentList, error)
	GetComment(ctx context.Context, id int64) (wpclient.Comment, error)
	ModerateComment(
		ctx context.Context, id int64, action wpclient.CommentStatusAction, idempotencyKey string,
	) (wpclient.CommentStatusResult, error)
	ListEvents(ctx context.Context, p wpclient.ListEventsParams) (wpclient.EventList, error)
	UploadMedia(ctx context.Context, p wpclient.UploadMediaParams, idempotencyKey string) (wpclient.Media, error)
	SetSEO(ctx context.Context, id int64, p wpclient.SEORequest, idempotencyKey string) (wpclient.SEO, error)
	FriendPosts(ctx context.Context, limit int) ([]wpclient.FriendPost, error)
	ListMedia(ctx context.Context, page, perPage int, mediaType string) (wpclient.MediaList, error)
	AttachImage(ctx context.Context, id int64, req wpclient.AttachImageRequest, idempotencyKey string) (wpclient.Post, error)
}

// ClientFactory 根据站点、凭据与随机路径前缀创建客户端；生产实现会做 SSRF 校验与安全拨号。
type ClientFactory func(baseURL, username, appPassword, routeSecret string) (WPClient, error)

// Options 是 Processor 的依赖。
type Options struct {
	Store         *store.Store
	Cipher        *secret.Cipher
	Config        config.Config
	Logger        *slog.Logger
	ClientFactory ClientFactory
	// AIProvider 是模型服务客户端；Config.AIEnabled 为 true 时必须提供，
	// 否则启动失败（不允许“配置开了但静默不生效”）。
	AIProvider ai.Provider
	// AITools 可注入自定义工具注册表（测试用）；为空时使用 tool.Default()。
	AITools *tool.Registry
	// STT 是语音转写客户端；为空时转写命令返回“未启用”。
	STT stt.Transcriber
	// Runtime 提供热更新参数；为空时使用 Config 的静态快照。
	Runtime func() config.Runtime
	// Confirmer 可注入自定义确认服务（测试用）；为空时按配置 TTL 创建。
	Confirmer *confirm.Service
	// Now 可注入时钟，测试用；为空时使用 time.Now。
	Now func() time.Time
}

// Processor 处理入站消息。
type Processor struct {
	store       *store.Store
	cipher      *secret.Cipher
	cfg         config.Config
	logger      *slog.Logger
	factory     ClientFactory
	now         func() time.Time
	limiter     *rateLimiter
	bindLimiter *rateLimiter
	confirmer   *confirm.Service

	timingMu sync.Mutex
	timings  []Timing

	runtimeFn     func() config.Runtime
	aiTools       *tool.Registry
	fetchImage    func(ctx context.Context, raw string) ([]byte, string, string, error)
	fetchAudio    func(ctx context.Context, raw string) ([]byte, string, string, error)
	fetchMedia    func(ctx context.Context, raw string) ([]byte, string, string, error)
	sttClient     stt.Transcriber
	assistant     atomic.Pointer[assistant]
	conversations *conversationStore
	contexts      *contextService
}

// NewProcessor 校验依赖并返回处理器。
func NewProcessor(opts Options) (*Processor, error) {
	if opts.Store == nil {
		return nil, errors.New("relay: store is required")
	}
	if opts.Cipher == nil {
		return nil, errors.New("relay: cipher is required")
	}
	if opts.Logger == nil {
		opts.Logger = slog.Default()
	}
	if opts.Now == nil {
		opts.Now = time.Now
	}
	if opts.ClientFactory == nil {
		opts.ClientFactory = defaultClientFactory(opts.Config)
	}
	runtimeFn := opts.Runtime
	if runtimeFn == nil {
		cfg := opts.Config
		runtimeFn = func() config.Runtime { return cfg.BaseRuntime() }
	}
	aiTools := opts.AITools
	if aiTools == nil {
		aiTools = tool.Default()
	}
	assist, err := buildAssistant(opts)
	if err != nil {
		return nil, err
	}
	confirmer := opts.Confirmer
	if confirmer == nil {
		ttl := time.Duration(opts.Config.ConfirmationTTLSeconds) * time.Second
		confirmer = confirm.NewService(opts.Store, ttl)
	}
	processor := &Processor{
		store:       opts.Store,
		cipher:      opts.Cipher,
		cfg:         opts.Config,
		logger:      opts.Logger,
		factory:     opts.ClientFactory,
		now:         opts.Now,
		limiter:     newRateLimiter(opts.Config.RateLimitPerMinute, time.Minute),
		bindLimiter: newRateLimiter(opts.Config.RateLimitPerMinute, time.Minute),
		confirmer:   confirmer,
		runtimeFn:   runtimeFn,
		aiTools:     aiTools,
		fetchImage: func(ctx context.Context, raw string) ([]byte, string, string, error) {
			return downloadImage(ctx, raw, runtimeFn().SSRFAllowPrivateNetworks)
		},
		fetchAudio: func(ctx context.Context, raw string) ([]byte, string, string, error) {
			return downloadAudio(ctx, raw, runtimeFn().SSRFAllowPrivateNetworks)
		},
		fetchMedia: func(ctx context.Context, raw string) ([]byte, string, string, error) {
			return downloadMedia(ctx, raw, runtimeFn().SSRFAllowPrivateNetworks)
		},
		sttClient:     opts.STT,
		conversations: newConversationStore(),
		contexts:      newContextService(opts.Store, opts.Logger, opts.Config.ContextV2Enabled, newConversationStore()),
	}
	processor.assistant.Store(assist)
	return processor, nil
}

// Timing 是一条入站消息的处理耗时（管理台诊断用，最多保留最近 20 条）。
type Timing struct {
	RequestID  string    `json:"request_id"`
	Outcome    string    `json:"outcome"`
	ErrorCode  string    `json:"error_code,omitempty"`
	DurationMS int64     `json:"duration_ms"`
	At         time.Time `json:"at"`
}

// recordTiming 写入环形缓冲（固定 20 条）。
func (p *Processor) recordTiming(timing Timing) {
	p.timingMu.Lock()
	defer p.timingMu.Unlock()
	const capacity = 20
	p.timings = append(p.timings, timing)
	if len(p.timings) > capacity {
		p.timings = p.timings[len(p.timings)-capacity:]
	}
}

// RecentTimings 返回最近消息处理耗时（倒序）。
func (p *Processor) RecentTimings() []Timing {
	p.timingMu.Lock()
	defer p.timingMu.Unlock()
	out := make([]Timing, 0, len(p.timings))
	for index := len(p.timings) - 1; index >= 0; index-- {
		out = append(out, p.timings[index])
	}
	return out
}

// rt 返回当前热更新参数快照。
func (p *Processor) rt() config.Runtime {
	if p.runtimeFn == nil {
		return p.cfg.BaseRuntime()
	}
	return p.runtimeFn()
}

// aiAssistant 返回当前 AI 编排器；未启用时返回 nil。
func (p *Processor) aiAssistant() *assistant {
	return p.assistant.Load()
}

// SetSTT 热替换语音转写客户端；nil 表示停用转写。
func (p *Processor) SetSTT(client stt.Transcriber) {
	p.sttClient = client
}

// SetAIProvider 热替换模型客户端：nil 表示关闭 AI 编排（回落到固定命令）。
func (p *Processor) SetAIProvider(provider ai.Provider) {
	if provider == nil {
		p.assistant.Store(nil)
		return
	}
	registry := p.aiTools
	if registry == nil {
		registry = tool.Default()
	}
	p.assistant.Store(&assistant{provider: provider, tools: registry})
}

// buildAssistant 根据配置装配 AI 编排；AI_ENABLED=false 时返回 nil（只走固定命令）。
func buildAssistant(opts Options) (*assistant, error) {
	// 只要注入了 provider 就构造编排器；是否启用由运行期快照（ai.enabled）在分发层判断。
	// 这样后台热开启 AI 后无需重启即可生效，也不依赖启动时的 AI_ENABLED 环境变量。
	if opts.AIProvider == nil {
		if opts.Config.AIEnabled {
			// 环境变量显式开启却没注入 provider 属于配置错误，直接拒绝启动。
			return nil, errors.New("relay: AI_ENABLED requires a provider")
		}
		return nil, nil
	}
	registry := opts.AITools
	if registry == nil {
		registry = tool.Default()
	}
	return &assistant{provider: opts.AIProvider, tools: registry}, nil
}

// defaultClientFactory 用配置构造真实客户端：站点 URL 先过 SSRF 校验，再做安全拨号。
func defaultClientFactory(cfg config.Config) ClientFactory {
	return func(baseURL, username, appPassword, routeSecret string) (WPClient, error) {
		parsed, err := wpclient.ValidateSiteURL(baseURL, cfg.SSRFAllowPrivateNetworks, nil)
		if err != nil {
			return nil, err
		}
		return wpclient.New(wpclient.Config{
			BaseURL:              parsed,
			Username:             username,
			AppPassword:          appPassword,
			HTTPTimeout:          time.Duration(cfg.WPHTTPTimeoutMS) * time.Millisecond,
			MaxBodyBytes:         int64(cfg.WPMaxBodyBytes),
			AllowPrivateNetworks: cfg.SSRFAllowPrivateNetworks,
			RouteSecret:          routeSecret,
		})
	}
}

// credentials 从站点记录的密文里解出 WordPress 用户名与 Application Password。
func (p *Processor) credentials(site store.Site) (string, string, error) {
	return openCredential(p.cipher, site)
}

// openCredential 解密站点凭据；Processor 与任务执行器共用同一套格式（用户名\n密码）。
func openCredential(cipher *secret.Cipher, site store.Site) (string, string, error) {
	if site.CredentialRef == "" {
		return "", "", fmt.Errorf("site %d has no credential reference", site.ID)
	}
	plain, err := cipher.Open(site.CredentialRef)
	if err != nil {
		return "", "", fmt.Errorf("decrypt credential for site %d: %w", site.ID, err)
	}
	username, password, ok := splitCredential(string(plain))
	if !ok {
		return "", "", fmt.Errorf("site %d credential is malformed", site.ID)
	}
	return username, password, nil
}
