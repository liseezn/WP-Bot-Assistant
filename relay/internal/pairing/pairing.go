// Package pairing 实现方案 A 的 WordPress 插件回调配对：插件粘贴一次性字符串后，
// 由插件创建 Application Password 并回调本端点完成站点注册。
//
// 安全约束（docs/security.md）：
//   - 配对码只存 SHA-256、一次性、10 分钟有效；先消费再注册，失败不可重试；
//   - 端点只接受 HTTPS 站点，沿用 SSRF 校验与真实 /health、/site 验证；
//   - 按来源 IP 限流，不信任 X-Forwarded-For；错误响应不包含凭据与内部细节；
//   - 凭据用 ENCRYPTION_KEY 加密后入库，响应只返回 site_id。
package pairing

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/liseezn/wp-bot-assistant/relay/internal/config"
	"github.com/liseezn/wp-bot-assistant/relay/internal/relay"
	"github.com/liseezn/wp-bot-assistant/relay/internal/secret"
	"github.com/liseezn/wp-bot-assistant/relay/internal/store"
)

// 端点参数。
const (
	// MaxBodyBytes 是配对请求体上限。
	MaxBodyBytes = 32 << 10
	// RateLimitPerWindow 是单 IP 在窗口内允许的请求数。
	RateLimitPerWindow = 10
	// RateLimitWindow 是限流窗口。
	RateLimitWindow = 5 * time.Minute
	// timestampFormat 与 Relay 其他表一致。
	timestampFormat = "2006-01-02T15:04:05.000Z"
)

// Options 是配对端点的依赖。
type Options struct {
	Store         *store.Store
	Cipher        *secret.Cipher
	Config        config.Config
	ClientFactory relay.ClientFactory
	Runtime       func() config.Runtime
	Logger        *slog.Logger
	Now           func() time.Time
}

// Handler 处理 POST /pair。
type Handler struct {
	store   *store.Store
	cipher  *secret.Cipher
	config  config.Config
	factory relay.ClientFactory
	runtime func() config.Runtime
	logger  *slog.Logger
	now     func() time.Time

	mu       sync.Mutex
	attempts map[string]*window
}

type window struct {
	count int
	start time.Time
}

// New 构造配对端点处理器。
func New(opts Options) (*Handler, error) {
	if opts.Store == nil || opts.Cipher == nil {
		return nil, errors.New("pairing: store and cipher are required")
	}
	if opts.Logger == nil {
		opts.Logger = slog.Default()
	}
	if opts.Now == nil {
		opts.Now = time.Now
	}
	if opts.Runtime == nil {
		base := opts.Config
		opts.Runtime = func() config.Runtime { return base.BaseRuntime() }
	}
	return &Handler{
		store: opts.Store, cipher: opts.Cipher, config: opts.Config,
		factory: opts.ClientFactory, runtime: opts.Runtime,
		logger: opts.Logger, now: opts.Now, attempts: make(map[string]*window),
	}, nil
}

// Handler 返回挂载在 /pair 的处理器。
func (h *Handler) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /pair", h.handlePair)
	return mux
}

type pairRequest struct {
	PairingCode   string `json:"pairing_code"`
	SiteURL       string `json:"site_url"`
	SiteName      string `json:"site_name"`
	RouteSecret   string `json:"route_secret"`
	WPVersion     string `json:"wp_version"`
	PluginVersion string `json:"plugin_version"`
	Username      string `json:"username"`
	AppPassword   string `json:"app_password"`
}

// handlePair 校验配对码与站点凭据，成功后创建站点并把凭据加密入库。
func (h *Handler) handlePair(w http.ResponseWriter, r *http.Request) {
	sourceIP := remoteIP(r)
	if !h.allow(sourceIP) {
		writeError(w, http.StatusTooManyRequests, "RATE_LIMITED", "配对请求过于频繁，请稍后再试")
		return
	}

	var body pairRequest
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, MaxBodyBytes))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, "INPUT_INVALID_TYPE", "请求体不是合法 JSON 或超过大小上限")
		return
	}
	if err := validateRequest(body); err != nil {
		writeError(w, http.StatusBadRequest, "INPUT_MISSING_FIELD", err.Error())
		return
	}

	codeHash := HashCode(NormalizeCode(body.PairingCode))
	now := h.now().UTC().Format(timestampFormat)
	userID, err := h.store.ClaimPairingCode(r.Context(), codeHash, now)
	if err != nil {
		if errors.Is(err, store.ErrPairingCodeInvalid) {
			h.audit(r.Context(), "pairing.failed", "PAIRING_CODE_INVALID", sourceIP, 0, "")
			writeError(w, http.StatusUnauthorized, "PAIRING_CODE_INVALID", "配对码无效、已使用或已过期，请在管理台重新生成")
			return
		}
		h.logger.Error("claim pairing code failed", "event", "pairing.failed", "error", err)
		writeError(w, http.StatusInternalServerError, "INTERNAL_ERROR", "配对失败")
		return
	}

	runtime := h.runtime()
	cfg := h.config
	cfg.SSRFAllowPrivateNetworks = runtime.SSRFAllowPrivateNetworks
	cfg.WPHTTPTimeoutMS = runtime.WPHTTPTimeoutMS

	site, err := relay.RegisterSite(r.Context(), h.store, h.cipher, cfg, h.logger, h.factory,
		relay.RegisterSiteInput{
			BaseURL:     body.SiteURL,
			Name:        body.SiteName,
			Username:    body.Username,
			AppPassword: body.AppPassword,
			RouteSecret: body.RouteSecret,
			UserID:      userID,
			Role:        "owner",
			Source:      "pairing",
		})
	if err != nil {
		code, status := provisionErrorResponse(err)
		h.audit(r.Context(), "pairing.failed", code, sourceIP, userID, "")
		h.logger.Warn("pairing failed", "event", "pairing.failed", "error_code", code)
		writeError(w, status, code, "站点注册失败，请检查地址、插件状态与应用密码")
		return
	}
	if err := h.store.SetPairingCodeSite(r.Context(), codeHash, site.ID); err != nil {
		h.logger.Error("record pairing site failed", "event", "pairing.completed", "error", err)
	}

	h.audit(r.Context(), "pairing.completed", "", sourceIP, userID, site.URL)
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":            true,
		"site_id":       site.ID,
		"site_name":     site.Name,
		"relay_user_id": userID,
	})
}

// validateRequest 校验必填字段与长度，避免把超长输入写入数据库。
func validateRequest(body pairRequest) error {
	if strings.TrimSpace(body.PairingCode) == "" {
		return errors.New("pairing_code 必填")
	}
	if strings.TrimSpace(body.SiteURL) == "" {
		return errors.New("site_url 必填")
	}
	if strings.TrimSpace(body.Username) == "" {
		return errors.New("username 必填")
	}
	if body.AppPassword == "" {
		return errors.New("app_password 必填")
	}
	limits := map[string]struct {
		value string
		max   int
	}{
		"pairing_code":   {body.PairingCode, 64},
		"site_url":       {body.SiteURL, 2048},
		"site_name":      {body.SiteName, 200},
		"wp_version":     {body.WPVersion, 32},
		"plugin_version": {body.PluginVersion, 32},
		"username":       {body.Username, 64},
		"app_password":   {body.AppPassword, 512},
	}
	for field, limit := range limits {
		if len(limit.value) > limit.max {
			return errors.New(field + " 超过长度上限")
		}
	}
	return nil
}

// provisionErrorResponse 把注册错误映射为稳定的 HTTP 状态与错误码。
func provisionErrorResponse(err error) (string, int) {
	var provision *relay.ProvisionError
	if errors.As(err, &provision) {
		switch provision.Code {
		case "SITE_UNREACHABLE":
			return provision.Code, http.StatusBadGateway
		case "SITE_CREDENTIALS_INVALID":
			return provision.Code, http.StatusUnauthorized
		case "SITE_SSRF_BLOCKED", "SITE_VERSION_INCOMPATIBLE", "INPUT_MISSING_FIELD", "INPUT_INVALID_TYPE":
			return provision.Code, http.StatusBadRequest
		case "INTERNAL_ERROR":
			return provision.Code, http.StatusInternalServerError
		}
		return provision.Code, http.StatusBadRequest
	}
	return "INTERNAL_ERROR", http.StatusInternalServerError
}

// NormalizeCode 规范化配对码：去空格、转大写、去掉分隔符。
func NormalizeCode(code string) string {
	code = strings.ToUpper(strings.TrimSpace(code))
	code = strings.ReplaceAll(code, "-", "")
	code = strings.ReplaceAll(code, " ", "")
	return code
}

// HashCode 规范化后计算配对码的 SHA-256（数据库只存哈希）。
func HashCode(code string) string {
	sum := sha256.Sum256([]byte(NormalizeCode(code)))
	return hex.EncodeToString(sum[:])
}

// allow 按来源 IP 做固定窗口限流。
func (h *Handler) allow(ip string) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	now := h.now()
	current, ok := h.attempts[ip]
	if !ok || now.Sub(current.start) >= RateLimitWindow {
		h.attempts[ip] = &window{count: 1, start: now}
		return true
	}
	current.count++
	return current.count <= RateLimitPerWindow
}

// audit 记录配对事件（不写凭据/站点密码）。
func (h *Handler) audit(ctx context.Context, eventType, errorCode, sourceIP string, userID int64, siteURL string) {
	entry := store.AuditInput{
		ActorType: "system",
		EventType: eventType,
		Result:    store.AuditResultSuccess,
	}
	if errorCode != "" {
		entry.Result = store.AuditResultDenied
		entry.ErrorCode = &errorCode
	}
	metadata, _ := json.Marshal(map[string]any{
		"source_ip": sourceIP,
		"user_id":   userID,
		"site_url":  siteURL,
	})
	entry.MetadataJSON = string(metadata)
	if userID > 0 {
		entry.ActorID = &userID
	}
	if err := h.store.AppendAudit(ctx, entry); err != nil {
		h.logger.Error("audit write failed", "event", "audit.write_failed", "error", err)
	}
}

// remoteIP 提取来源 IP；不信任转发头。
func remoteIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

func writeJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
}

func writeError(w http.ResponseWriter, status int, code, message string) {
	writeJSON(w, status, map[string]any{
		"error": map[string]string{"code": code, "message": message},
	})
}
