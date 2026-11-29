// Package wpclient 是 WordPress 插件 wpbot/v1 REST API 的 HTTP 客户端，
// 并提供站点基地址的 SSRF 校验。
//
// 契约来源：docs/api-reference.md（端点、字段名、状态码）、
// docs/error-codes.md（SITE_* 与 WP_* 错误码）、docs/security.md（SSRF）。
//
// 安全约束：
//   - 只允许 https，且只接受已通过 ValidateSiteURL 的基地址；
//   - 自定义拨号器在每次建连前重新解析并校验 IP（防 DNS rebinding），
//     随后用校验通过的 IP 建 TCP 连接，TLS 仍按域名校验证书；
//   - 不使用环境代理（避免请求被 HTTP_PROXY 劫持到未校验主机）；
//   - 不自动跟随重定向，3xx 视为响应不符合契约。
//
// 本包只依赖标准库，不 import 本项目其它 internal 包。
package wpclient

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// 默认值与上限，取值与 docs/config-reference.md 3.6 的 WP_* 默认值一致。
const (
	// DefaultHTTPTimeout 是单次站点请求的默认超时。
	DefaultHTTPTimeout = 15 * time.Second
	// DefaultMaxBodyBytes 是响应体默认上限（256 KiB），与插件请求体上限一致。
	DefaultMaxBodyBytes int64 = 262144
	// DefaultUserAgent 是默认 User-Agent。
	DefaultUserAgent = "wpbot-relay/0.1"

	// dialTimeout 是单次 TCP 建连超时；请求总体超时由 Config.HTTPTimeout 控制。
	dialTimeout = 10 * time.Second
	// apiPrefix 是 wpbot/v1 的固定路径前缀（docs/api-reference.md 1.1）。
	apiPrefix = "wp-json/wpbot/v1"
)

// Config 是 New 的入参。
type Config struct {
	// BaseURL 必填，通常来自 ValidateSiteURL。
	BaseURL *url.URL
	// Username 是 WordPress 用户名。
	Username string
	// AppPassword 是 WordPress Application Password。
	AppPassword string
	// HTTPTimeout 是单次请求超时，默认 15s。
	HTTPTimeout time.Duration
	// MaxBodyBytes 是响应体上限，默认 262144；<=0 用默认值。
	MaxBodyBytes int64
	// AllowPrivateNetworks 必须与 ValidateSiteURL 的 allowPrivate 保持一致，
	// 拨号阶段的二次校验使用同一策略；仅自托管或测试场景打开。
	AllowPrivateNetworks bool
	// Resolver 用于拨号前的二次解析，nil 时用 net.DefaultResolver。
	Resolver Resolver
	// RootCAs 可选，仅测试注入自签证书；nil 时使用系统根证书。
	RootCAs *x509.CertPool
	// UserAgent 可选，默认 "wpbot-relay/0.1"。
	UserAgent string
}

// Client 是 wpbot/v1 的 HTTP 客户端，可并发使用。
type Client struct {
	baseURL      *url.URL
	username     string
	appPassword  string
	userAgent    string
	httpClient   *http.Client
	maxBodyBytes int64
	allowPrivate bool
	resolver     Resolver
}

// New 校验配置并返回客户端。
//
// 配置层面的问题（BaseURL 为空、非 https、带 userinfo/查询串等）返回普通
// error：它属于启动期配置错误，不是站点运行期错误，因此不占用 SITE_* 码。
func New(cfg Config) (*Client, error) {
	if cfg.BaseURL == nil {
		return nil, errors.New("wpclient: Config.BaseURL 必填（通常来自 ValidateSiteURL）")
	}
	base := *cfg.BaseURL
	if !strings.EqualFold(base.Scheme, "https") {
		return nil, errors.New("wpclient: BaseURL 必须使用 https")
	}
	if base.Hostname() == "" {
		return nil, errors.New("wpclient: BaseURL 缺少主机名")
	}
	if base.User != nil {
		return nil, errors.New("wpclient: BaseURL 不得包含用户名或密码")
	}
	if base.RawQuery != "" || base.ForceQuery || base.Fragment != "" || base.RawFragment != "" {
		return nil, errors.New("wpclient: BaseURL 不得包含查询串或片段")
	}
	base.User = nil
	base.RawQuery = ""
	base.Fragment = ""
	base.RawFragment = ""
	base.ForceQuery = false

	timeout := cfg.HTTPTimeout
	if timeout <= 0 {
		timeout = DefaultHTTPTimeout
	}
	maxBodyBytes := cfg.MaxBodyBytes
	if maxBodyBytes <= 0 {
		maxBodyBytes = DefaultMaxBodyBytes
	}
	userAgent := cfg.UserAgent
	if userAgent == "" {
		userAgent = DefaultUserAgent
	}
	resolver := cfg.Resolver
	if resolver == nil {
		resolver = net.DefaultResolver
	}

	c := &Client{
		baseURL:      &base,
		username:     cfg.Username,
		appPassword:  cfg.AppPassword,
		userAgent:    userAgent,
		maxBodyBytes: maxBodyBytes,
		allowPrivate: cfg.AllowPrivateNetworks,
		resolver:     resolver,
	}

	transport := &http.Transport{
		// 显式禁用代理：环境变量里的 HTTP(S)_PROXY 会绕过我们的 SSRF 校验。
		Proxy:       nil,
		DialContext: c.dialContext,
		// TLS 只用于传输层；证书与主机名校验由 Transport 按 URL 域名完成，
		// 拨号目标是校验过的 IP，不影响证书校验。
		TLSClientConfig: &tls.Config{
			RootCAs:    cfg.RootCAs,
			MinVersion: tls.VersionTLS12,
		},
		ForceAttemptHTTP2:   false,
		DisableCompression:  true,
		TLSHandshakeTimeout: timeout,
		MaxIdleConns:        8,
		MaxIdleConnsPerHost: 4,
		IdleConnTimeout:     90 * time.Second,
	}
	c.httpClient = &http.Client{
		Transport: transport,
		Timeout:   timeout,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			// 不跟随任何重定向；3xx 交由响应处理判定为 SITE_RESPONSE_INVALID。
			return http.ErrUseLastResponse
		},
	}
	return c, nil
}

// BaseURL 返回规范化后的站点基地址（无末尾多余的 "/"）。
func (c *Client) BaseURL() string {
	return c.baseURL.String()
}

// Health 调用 GET /wp-json/wpbot/v1/health（docs/api-reference.md 4.1）。
func (c *Client) Health(ctx context.Context) (Health, error) {
	var out Health
	if err := c.getJSON(ctx, c.endpoint("health"), &out); err != nil {
		return Health{}, err
	}
	return out, nil
}

// Site 调用 GET /wp-json/wpbot/v1/site（docs/api-reference.md 4.2）。
func (c *Client) Site(ctx context.Context) (Site, error) {
	var out Site
	if err := c.getJSON(ctx, c.endpoint("site"), &out); err != nil {
		return Site{}, err
	}
	return out, nil
}

// Capabilities 调用 GET /wp-json/wpbot/v1/capabilities（docs/api-reference.md 4.3）。
func (c *Client) Capabilities(ctx context.Context) (Capabilities, error) {
	var out Capabilities
	if err := c.getJSON(ctx, c.endpoint("capabilities"), &out); err != nil {
		return Capabilities{}, err
	}
	return out, nil
}

// ListPosts 调用 GET /wp-json/wpbot/v1/posts（docs/api-reference.md 4.4）。
func (c *Client) ListPosts(ctx context.Context, p ListPostsParams) (PostList, error) {
	u := c.endpoint("posts")

	query := url.Values{}
	if p.Type != "" {
		query.Set("type", p.Type)
	}
	if p.Status != "" {
		query.Set("status", p.Status)
	}
	if p.Search != "" {
		query.Set("search", p.Search)
	}
	if p.Page > 0 {
		query.Set("page", strconv.Itoa(p.Page))
	}
	if p.PerPage > 0 {
		query.Set("per_page", strconv.Itoa(p.PerPage))
	}
	if p.OrderBy != "" {
		query.Set("orderby", p.OrderBy)
	}
	if p.Order != "" {
		query.Set("order", p.Order)
	}
	if p.Author > 0 {
		query.Set("author", strconv.FormatInt(p.Author, 10))
	}
	u.RawQuery = query.Encode()

	var out PostList
	if err := c.getJSON(ctx, u, &out); err != nil {
		return PostList{}, err
	}
	return out, nil
}

// GetPost 调用 GET /wp-json/wpbot/v1/posts/{id}（docs/api-reference.md 4.6）。
func (c *Client) GetPost(ctx context.Context, id int64) (Post, error) {
	var out Post
	u := c.endpoint("posts", strconv.FormatInt(id, 10))
	if err := c.getJSON(ctx, u, &out); err != nil {
		return Post{}, err
	}
	return out, nil
}

// endpoint 返回基地址拼接固定 API 前缀后的 URL；路径拼接交给 url.URL，避免手写字符串。
func (c *Client) endpoint(elem ...string) *url.URL {
	parts := make([]string, 0, 1+len(elem))
	parts = append(parts, apiPrefix)
	parts = append(parts, elem...)
	return c.baseURL.JoinPath(parts...)
}

// getJSON 发起 GET 请求并把 2xx 响应解码到 out；所有失败都返回 *Error。
func (c *Client) getJSON(ctx context.Context, u *url.URL, out any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return &Error{
			Code:      CodeSiteSSRFBlocked,
			Message:   "无法构造站点请求 URL",
			Retryable: false,
			Cause:     err,
		}
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", c.userAgent)
	req.SetBasicAuth(c.username, c.appPassword)

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return mapTransportError(err)
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(io.LimitReader(resp.Body, c.maxBodyBytes+1))
	if err != nil {
		return mapTransportError(err)
	}
	if int64(len(body)) > c.maxBodyBytes {
		return &Error{
			Code:       CodeSiteResponseInvalid,
			Message:    fmt.Sprintf("站点响应体超过上限 %d 字节", c.maxBodyBytes),
			StatusCode: resp.StatusCode,
			Retryable:  false,
		}
	}

	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return c.statusError(resp, body)
	}

	if !isJSONContentType(resp.Header.Get("Content-Type")) {
		return &Error{
			Code:       CodeSiteResponseInvalid,
			Message:    "站点响应的 Content-Type 不是 JSON",
			StatusCode: resp.StatusCode,
			Retryable:  false,
		}
	}
	if err := json.Unmarshal(body, out); err != nil {
		return &Error{
			Code:       CodeSiteResponseInvalid,
			Message:    "站点响应不是合法 JSON 或字段类型不符",
			StatusCode: resp.StatusCode,
			Retryable:  false,
			Cause:      err,
		}
	}
	return nil
}

// errorEnvelope 是插件错误信封（docs/api-reference.md 1.5、docs/error-codes.md 1.2）。
type errorEnvelope struct {
	Code      string         `json:"code"`
	Message   string         `json:"message"`
	RequestID string         `json:"request_id"`
	Retryable bool           `json:"retryable"`
	Details   map[string]any `json:"details"`
}

// statusError 把非 2xx 响应映射为 *Error。
//
// 优先使用插件错误信封（原样保留 code/message/request_id/retryable/details），
// 否则按状态码回落到 SITE_* 码。无论哪种情况，StatusCode 都写实际 HTTP 状态，
// 避免信封与状态码不一致时丢失真实状态。
func (c *Client) statusError(resp *http.Response, body []byte) *Error {
	if env, ok := parseErrorEnvelope(body); ok {
		return &Error{
			Code:       env.Code,
			Message:    env.Message,
			RequestID:  env.RequestID,
			StatusCode: resp.StatusCode,
			Retryable:  env.Retryable,
			Details:    env.Details,
		}
	}

	switch {
	case resp.StatusCode == http.StatusUnauthorized:
		return &Error{
			Code:       CodeSiteCredentialsInvalid,
			Message:    "站点认证失败，Application Password 可能已失效",
			StatusCode: resp.StatusCode,
			Retryable:  false,
		}
	case resp.StatusCode == http.StatusForbidden:
		return &Error{
			Code:       CodeSiteCredentialsInvalid,
			Message:    "站点拒绝该账号访问（403）",
			StatusCode: resp.StatusCode,
			Retryable:  false,
		}
	case resp.StatusCode == http.StatusTooManyRequests:
		e := &Error{
			Code:       CodeSiteRateLimited,
			Message:    "插件侧限流",
			StatusCode: resp.StatusCode,
			Retryable:  true,
		}
		if seconds, ok := parseRetryAfter(resp.Header.Get("Retry-After")); ok {
			e.Details = map[string]any{"retry_after": seconds}
		}
		return e
	case resp.StatusCode >= 500:
		return &Error{
			Code:       CodeSiteResponseInvalid,
			Message:    "站点服务端错误",
			StatusCode: resp.StatusCode,
			Retryable:  true,
		}
	default:
		// 其余 4xx 与 3xx（不跟随重定向）都属于响应不符合契约。
		return &Error{
			Code:       CodeSiteResponseInvalid,
			Message:    "站点响应不符合契约",
			StatusCode: resp.StatusCode,
			Retryable:  false,
		}
	}
}

// parseErrorEnvelope 解析插件错误信封；body 不是信封（含 code 为空）时返回 false。
func parseErrorEnvelope(body []byte) (errorEnvelope, bool) {
	if len(body) == 0 {
		return errorEnvelope{}, false
	}
	var env errorEnvelope
	if err := json.Unmarshal(body, &env); err != nil {
		return errorEnvelope{}, false
	}
	if strings.TrimSpace(env.Code) == "" {
		return errorEnvelope{}, false
	}
	return env, true
}

// parseRetryAfter 解析 Retry-After 的秒数形式；HTTP-date 或非法值返回 false。
func parseRetryAfter(value string) (int, bool) {
	value = strings.TrimSpace(value)
	if value == "" {
		return 0, false
	}
	seconds, err := strconv.Atoi(value)
	if err != nil || seconds < 0 {
		return 0, false
	}
	return seconds, true
}

// isJSONContentType 判断 Content-Type 是否是 JSON；缺失时返回 true（宽松放行，
// 真正解析失败仍会报 SITE_RESPONSE_INVALID），存在但不是 JSON 时返回 false。
func isJSONContentType(contentType string) bool {
	contentType = strings.TrimSpace(contentType)
	if contentType == "" {
		return true
	}
	mediaType, _, err := mime.ParseMediaType(contentType)
	if err != nil {
		return false
	}
	mediaType = strings.ToLower(mediaType)
	return mediaType == "application/json" || strings.HasSuffix(mediaType, "+json")
}

// dialContext 是防 DNS rebinding 的关键：每次建连都重新解析并校验 IP，
// 再用校验过的 IP 建 TCP 连接。TLS ServerName 由 Transport 取 URL 主机名，
// 因此证书仍按域名校验。
func (c *Client) dialContext(ctx context.Context, network, addr string) (net.Conn, error) {
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return nil, &Error{
			Code:      CodeSiteSSRFBlocked,
			Message:   "站点地址缺少可解析的主机与端口",
			Retryable: false,
			Cause:     err,
		}
	}
	if port == "" {
		port = "443"
	}

	ips, err := c.resolveForDial(ctx, host)
	if err != nil {
		return nil, err
	}

	var lastErr error
	for _, ip := range ips {
		if ip == nil {
			continue
		}
		// 只连接校验通过的 IP；命中的 IP 被跳过。这样即使解析结果里混入私网
		// 地址，TCP 连接也不会打到它上面。全部不可用时返回 SSRF 错误。
		if reason, blocked := blockReason(ip, c.allowPrivate); blocked {
			lastErr = &Error{
				Code:      CodeSiteSSRFBlocked,
				Message:   "站点地址命中 SSRF 拒绝列表：" + reason,
				Retryable: false,
			}
			continue
		}
		dialer := &net.Dialer{Timeout: dialTimeout, KeepAlive: 30 * time.Second}
		conn, dialErr := dialer.DialContext(ctx, network, net.JoinHostPort(ip.String(), port))
		if dialErr == nil {
			return conn, nil
		}
		lastErr = dialErr
	}
	if lastErr == nil {
		lastErr = &Error{
			Code:      CodeSiteUnreachable,
			Message:   "站点域名未解析到可用地址",
			Retryable: true,
		}
	}
	return nil, lastErr
}

// resolveForDial 解析拨号目标；IP 字面量直接返回，不做 DNS 查询。
func (c *Client) resolveForDial(ctx context.Context, host string) ([]net.IP, error) {
	if ip := net.ParseIP(host); ip != nil {
		return []net.IP{ip}, nil
	}
	ips, err := c.resolver.LookupIP(ctx, "ip", host)
	if err != nil {
		return nil, &Error{
			Code:      CodeSiteUnreachable,
			Message:   "站点域名解析失败",
			Retryable: true,
			Cause:     err,
		}
	}
	if len(ips) == 0 {
		return nil, &Error{
			Code:      CodeSiteUnreachable,
			Message:   "站点域名未解析到任何地址",
			Retryable: true,
		}
	}
	return ips, nil
}
