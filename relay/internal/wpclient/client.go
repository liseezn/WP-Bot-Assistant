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
	"bytes"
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
	// RouteSecret 是插件随机路径前缀（10 位）；为空走无前缀路径（插件将返回 404）。
	RouteSecret string
}

// Client 是 wpbot/v1 的 HTTP 客户端，可并发使用。
type Client struct {
	baseURL      *url.URL
	username     string
	appPassword  string
	routeSecret  string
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
	if cfg.RouteSecret != "" && len(cfg.RouteSecret) != 10 {
		return nil, errors.New("wpclient: RouteSecret 必须为 10 个字符")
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
		routeSecret:  cfg.RouteSecret,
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

// CreatePostRequest 对应 POST /posts 的请求体（docs/api-reference.md 4.5）。
//
// Status 只应取 draft 或 pending：创建即发布必须走 /publish，避免绕过确认；
// 本客户端不预判其余业务规则，交由插件返回稳定错误码。
type CreatePostRequest struct {
	Type          string  `json:"type,omitempty"`
	Title         string  `json:"title"`
	Content       string  `json:"content"`
	Excerpt       string  `json:"excerpt,omitempty"`
	Slug          string  `json:"slug,omitempty"`
	Status        string  `json:"status,omitempty"`
	ContentFormat string  `json:"content_format,omitempty"`
	Categories    []int64 `json:"categories,omitempty"`
	Tags          []int64 `json:"tags,omitempty"`
	// Source 是来源标记（"wechat" 时插件把「来自微信BOT」显示在日期/阅读量区域）。
	Source string `json:"source,omitempty"`
}

// CreatePost 调用 POST /wp-json/wpbot/v1/posts 创建草稿（docs/api-reference.md 4.5）。
//
// idempotencyKey 必填，作为 Idempotency-Key 头发送；为空时直接返回 WP_INVALID_PARAM，
// 不发请求。2xx 响应按 Post 解析并校验最小必填字段。
func (c *Client) CreatePost(ctx context.Context, req CreatePostRequest, idempotencyKey string) (Post, error) {
	if idempotencyKey == "" {
		return Post{}, invalidParamError("Idempotency-Key 不能为空")
	}
	payload, err := json.Marshal(req)
	if err != nil {
		// CreatePostRequest 只含字符串、字符串切片与整数切片，编码不会失败；留作防御。
		return Post{}, &Error{
			Code:      CodeSiteResponseInvalid,
			Message:   "无法编码创建请求体",
			Retryable: false,
			Cause:     err,
		}
	}

	u := c.endpoint("posts")
	var out Post
	status, err := c.postJSON(ctx, u, payload, idempotencyKey, &out)
	if err != nil {
		return Post{}, err
	}
	if verr := validateCreatedPost(out); verr != nil {
		verr.StatusCode = status
		return Post{}, verr
	}
	return out, nil
}

// validateCreatedPost 校验创建响应：必须有合法 id 与非空状态。
// 草稿没有公开链接，因此不要求 link。
func validateCreatedPost(p Post) *Error {
	switch {
	case p.ID <= 0:
		return responseInvalidError("站点创建响应缺少合法的 id")
	case p.Status == "":
		return responseInvalidError("站点创建响应缺少 status")
	}
	return nil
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

// PublishRequest 对应 POST /posts/{id}/publish 的请求体（docs/api-reference.md 4.8）。
type PublishRequest struct {
	// Status 取 publish 或 future；非法值由插件返回 WP_INVALID_PARAM，客户端不预判。
	Status string `json:"status"`
	// DateGMT 是 ISO 8601 UTC 时间，status=future 时必填；为 nil 时整个字段省略，
	// 与插件契约里 date_gmt 可缺省的语义一致。
	DateGMT *string `json:"date_gmt,omitempty"`
}

// TrashResult 对应 POST /posts/{id}/trash 的成功响应（docs/api-reference.md 4.9）。
type TrashResult struct {
	ID          int64  `json:"id"`
	Status      string `json:"status"`
	Changed     bool   `json:"changed"`
	ModifiedGMT string `json:"modified_gmt"`
}

// trashRequest 是 POST /posts/{id}/trash 的请求体（docs/api-reference.md 4.9）；
// V1.0 不支持物理删除，force_delete 固定为 false。
type trashRequest struct {
	ForceDelete bool `json:"force_delete"`
}

// 本地判定的插件业务层错误码（docs/error-codes.md 8.2）。
//
// 只登记这两个：它们可以在发请求前由客户端确定（空幂等键、不支持的 force_delete），
// 提前失败能避免无谓的站点往返；其它 WP_* 码仍由插件错误信封原样带回。
const (
	codeWPInvalidParam = "WP_INVALID_PARAM"
	codeWPNotSupported = "WP_NOT_SUPPORTED"
)

// PublishPost 调用 POST /wp-json/wpbot/v1/posts/{id}/publish（docs/api-reference.md 4.8）。
//
// idempotencyKey 必填（docs/api-reference.md 1.3、1.6），作为 Idempotency-Key 头发送；
// 为空时直接返回 WP_INVALID_PARAM，不发请求。id 必须为正整数。
//
// 2xx 响应按 Post 解析并校验必填字段；幂等重放（响应头 Idempotent-Replayed: true）
// 不是错误，照常返回首次结果。
func (c *Client) PublishPost(ctx context.Context, id int64, req PublishRequest, idempotencyKey string) (Post, error) {
	if id <= 0 {
		return Post{}, invalidParamError("文章 ID 必须为正整数")
	}
	if idempotencyKey == "" {
		return Post{}, invalidParamError("Idempotency-Key 不能为空")
	}
	payload, err := json.Marshal(req)
	if err != nil {
		// PublishRequest 只含 string 与 *string，编码不会失败；留作防御。
		return Post{}, &Error{
			Code:      CodeSiteResponseInvalid,
			Message:   "无法编码发布请求体",
			Retryable: false,
			Cause:     err,
		}
	}

	u := c.endpoint("posts", strconv.FormatInt(id, 10), "publish")
	var out Post
	status, err := c.postJSON(ctx, u, payload, idempotencyKey, &out)
	if err != nil {
		return Post{}, err
	}
	if verr := validatePublishedPost(out); verr != nil {
		verr.StatusCode = status
		return Post{}, verr
	}
	return out, nil
}

// TrashPost 调用 POST /wp-json/wpbot/v1/posts/{id}/trash（docs/api-reference.md 4.9）。
//
// forceDelete 当前只允许 false：V1.0 不提供物理删除，为 true 时不发请求，
// 直接返回 WP_NOT_SUPPORTED。idempotencyKey 规则与 PublishPost 相同。
//
// 已经是 trash 状态的响应（changed=false）仍按成功解析（4.9）。
func (c *Client) TrashPost(ctx context.Context, id int64, forceDelete bool, idempotencyKey string) (TrashResult, error) {
	if id <= 0 {
		return TrashResult{}, invalidParamError("文章 ID 必须为正整数")
	}
	if forceDelete {
		return TrashResult{}, &Error{
			Code:      codeWPNotSupported,
			Message:   "V1.0 不支持物理删除文章（force_delete=true）",
			Retryable: false,
		}
	}
	if idempotencyKey == "" {
		return TrashResult{}, invalidParamError("Idempotency-Key 不能为空")
	}
	payload, err := json.Marshal(trashRequest{ForceDelete: false})
	if err != nil {
		// trashRequest 只含 bool，编码不会失败；留作防御。
		return TrashResult{}, &Error{
			Code:      CodeSiteResponseInvalid,
			Message:   "无法编码回收站请求体",
			Retryable: false,
			Cause:     err,
		}
	}

	u := c.endpoint("posts", strconv.FormatInt(id, 10), "trash")
	var out TrashResult
	status, err := c.postJSON(ctx, u, payload, idempotencyKey, &out)
	if err != nil {
		return TrashResult{}, err
	}
	if verr := validateTrashResult(out); verr != nil {
		verr.StatusCode = status
		return TrashResult{}, verr
	}
	return out, nil
}

// validatePublishedPost 校验发布响应的必填字段（docs/api-reference.md 3.1、4.8）。
// 2xx 但缺 id/status/link 或 *_gmt 不是合法时间，都视为响应不符合契约。
func validatePublishedPost(p Post) *Error {
	switch {
	case p.ID <= 0:
		return responseInvalidError("站点发布响应缺少合法的 id")
	case p.Status == "":
		return responseInvalidError("站点发布响应缺少 status")
	case p.Link == "":
		return responseInvalidError("站点发布响应缺少 link")
	}
	if err := checkGMT("date_gmt", p.DateGMT); err != nil {
		return err
	}
	return checkGMT("modified_gmt", p.ModifiedGMT)
}

// validateTrashResult 校验回收站响应的必填字段（docs/api-reference.md 4.9）。
func validateTrashResult(r TrashResult) *Error {
	switch {
	case r.ID <= 0:
		return responseInvalidError("站点回收站响应缺少合法的 id")
	case r.Status == "":
		return responseInvalidError("站点回收站响应缺少 status")
	}
	return checkGMT("modified_gmt", r.ModifiedGMT)
}

// checkGMT 校验 *_gmt 字段是否为 ISO 8601 时间（docs/api-reference.md 1.7）；
// 字段缺失时放行（由各响应自己的必填校验决定），存在但格式非法时判为响应无效。
func checkGMT(field, value string) *Error {
	if value == "" {
		return nil
	}
	if _, err := time.Parse(time.RFC3339, value); err != nil {
		return &Error{
			Code:      CodeSiteResponseInvalid,
			Message:   "站点响应字段 " + field + " 不是合法的 ISO 8601 时间",
			Retryable: false,
			Cause:     err,
		}
	}
	return nil
}

// responseInvalidError 构造响应不符合契约的错误；HTTP 状态由调用方补充。
func responseInvalidError(message string) *Error {
	return &Error{Code: CodeSiteResponseInvalid, Message: message, Retryable: false}
}

// invalidParamError 构造本地判定的 WP_INVALID_PARAM 错误（不发请求）。
func invalidParamError(message string) *Error {
	return &Error{Code: codeWPInvalidParam, Message: message, Retryable: false}
}

// endpoint 返回基地址拼接固定 API 前缀后的 URL；路径拼接交给 url.URL，避免手写字符串。
func (c *Client) endpoint(elem ...string) *url.URL {
	parts := make([]string, 0, 2+len(elem))
	parts = append(parts, apiPrefix)
	if c.routeSecret != "" {
		parts = append(parts, c.routeSecret)
	}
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

	_, err = c.doJSON(req, out)
	return err
}

// getJSONWithStatus 与 getJSON 使用同一套请求构造与错误映射，区别是同时返回实际
// HTTP 状态码：2xx 字段校验失败的调用方需要用它补齐 Error.StatusCode。
func (c *Client) getJSONWithStatus(ctx context.Context, u *url.URL, out any) (int, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return 0, &Error{
			Code:      CodeSiteSSRFBlocked,
			Message:   "无法构造站点请求 URL",
			Retryable: false,
			Cause:     err,
		}
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", c.userAgent)
	req.SetBasicAuth(c.username, c.appPassword)

	return c.doJSON(req, out)
}

// postJSON 发起带 Idempotency-Key 的 JSON POST 请求（docs/api-reference.md 1.3、1.6），
// 返回实际 HTTP 状态码（无响应时为 0），便于调用方在 2xx 字段校验失败时补齐 StatusCode。
func (c *Client) postJSON(ctx context.Context, u *url.URL, payload []byte, idempotencyKey string, out any) (int, error) {
	req, reqErr := c.newWriteRequest(ctx, http.MethodPost, u, payload, idempotencyKey)
	if reqErr != nil {
		return 0, reqErr
	}
	return c.doJSON(req, out)
}

// newWriteRequest 构造带认证与幂等头的写请求；PATCH 与 POST 共用同一套头。
func (c *Client) newWriteRequest(
	ctx context.Context, method string, u *url.URL, payload []byte, idempotencyKey string,
) (*http.Request, *Error) {
	req, err := http.NewRequestWithContext(ctx, method, u.String(), bytes.NewReader(payload))
	if err != nil {
		return nil, &Error{
			Code:      CodeSiteSSRFBlocked,
			Message:   "无法构造站点请求 URL",
			Retryable: false,
			Cause:     err,
		}
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", c.userAgent)
	req.Header.Set("Idempotency-Key", idempotencyKey)
	req.SetBasicAuth(c.username, c.appPassword)
	return req, nil
}

// UpdatePostRequest 对应 PATCH /posts/{id} 的请求体（docs/api-reference.md 4.7）。
//
// 指针字段用于区分「未提供」与「显式清空」：分类/标签传空数组表示清空，
// 不传则保持原值。状态字段故意不存在：公开状态变更只能走 /publish。
type UpdatePostRequest struct {
	Title         *string  `json:"title,omitempty"`
	Content       *string  `json:"content,omitempty"`
	Excerpt       *string  `json:"excerpt,omitempty"`
	Slug          *string  `json:"slug,omitempty"`
	ContentFormat *string  `json:"content_format,omitempty"`
	Categories    *[]int64 `json:"categories,omitempty"`
	Tags          *[]int64 `json:"tags,omitempty"`
}

// UpdatePost 调用 PATCH /wp-json/wpbot/v1/posts/{id} 更新文章内容（docs/api-reference.md 4.7）。
//
// idempotencyKey 必填；expectedVersion 非空时作为 X-WPBot-Expected-Version 发送，
// 插件在版本不一致时返回 409 WP_VERSION_CONFLICT。2xx 响应按 Post 解析并校验必填字段。
func (c *Client) UpdatePost(
	ctx context.Context, id int64, req UpdatePostRequest, expectedVersion, idempotencyKey string,
) (Post, error) {
	if id <= 0 {
		return Post{}, invalidParamError("文章 ID 必须为正整数")
	}
	if idempotencyKey == "" {
		return Post{}, invalidParamError("Idempotency-Key 不能为空")
	}
	payload, err := json.Marshal(req)
	if err != nil {
		// UpdatePostRequest 只含字符串、字符串切片指针与整数切片指针，编码不会失败；留作防御。
		return Post{}, &Error{
			Code:      CodeSiteResponseInvalid,
			Message:   "无法编码更新请求体",
			Retryable: false,
			Cause:     err,
		}
	}

	u := c.endpoint("posts", strconv.FormatInt(id, 10))
	httpReq, reqErr := c.newWriteRequest(ctx, http.MethodPatch, u, payload, idempotencyKey)
	if reqErr != nil {
		return Post{}, reqErr
	}
	if expectedVersion != "" {
		httpReq.Header.Set("X-WPBot-Expected-Version", expectedVersion)
	}

	var out Post
	status, err := c.doJSON(httpReq, &out)
	if err != nil {
		return Post{}, err
	}
	if verr := validateUpdatedPost(out); verr != nil {
		verr.StatusCode = status
		return Post{}, verr
	}
	return out, nil
}

// validateUpdatedPost 校验更新响应的最小必填字段。
func validateUpdatedPost(p Post) *Error {
	switch {
	case p.ID <= 0:
		return responseInvalidError("站点更新响应缺少合法的 id")
	case p.Status == "":
		return responseInvalidError("站点更新响应缺少 status")
	}
	return nil
}

// doJSON 发送已构造的请求，把 2xx 响应解码到 out，并返回实际状态码。
//
// 超时、TLS、SSRF 拨号、响应体上限、Content-Type 规则与错误信封映射都在这里统一处理，
// GET 与写操作共用同一套规则。幂等重放（响应头 Idempotent-Replayed: true）不是错误：
// 2xx 且 body 为首次结果，照常解析。
func (c *Client) doJSON(req *http.Request, out any) (int, error) {
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return 0, mapTransportError(err)
	}
	defer resp.Body.Close()
	status := resp.StatusCode

	body, err := io.ReadAll(io.LimitReader(resp.Body, c.maxBodyBytes+1))
	if err != nil {
		return status, mapTransportError(err)
	}
	if int64(len(body)) > c.maxBodyBytes {
		return status, &Error{
			Code:       CodeSiteResponseInvalid,
			Message:    fmt.Sprintf("站点响应体超过上限 %d 字节", c.maxBodyBytes),
			StatusCode: status,
			Retryable:  false,
		}
	}

	if status < 200 || status > 299 {
		return status, c.statusError(resp, body)
	}

	if !isJSONContentType(resp.Header.Get("Content-Type")) {
		return status, &Error{
			Code:       CodeSiteResponseInvalid,
			Message:    "站点响应的 Content-Type 不是 JSON",
			StatusCode: status,
			Retryable:  false,
		}
	}
	if err := json.Unmarshal(body, out); err != nil {
		return status, &Error{
			Code:       CodeSiteResponseInvalid,
			Message:    "站点响应不是合法 JSON 或字段类型不符",
			StatusCode: status,
			Retryable:  false,
			Cause:      err,
		}
	}
	return status, nil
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

// ListComments 调用 GET /wp-json/wpbot/v1/comments（docs/api-reference.md 4.10）。
//
// 查询参数只发送非零值：Status 为空、Post=0、Page=0、PerPage=0 时省略，
// 由插件使用默认值（status=hold、page=1、per_page=20）。
func (c *Client) ListComments(ctx context.Context, p ListCommentsParams) (CommentList, error) {
	u := c.endpoint("comments")

	query := url.Values{}
	if p.Status != "" {
		query.Set("status", p.Status)
	}
	if p.Post > 0 {
		query.Set("post", strconv.FormatInt(p.Post, 10))
	}
	if p.Page > 0 {
		query.Set("page", strconv.Itoa(p.Page))
	}
	if p.PerPage > 0 {
		query.Set("per_page", strconv.Itoa(p.PerPage))
	}
	u.RawQuery = query.Encode()

	var out CommentList
	if err := c.getJSON(ctx, u, &out); err != nil {
		return CommentList{}, err
	}
	return out, nil
}

// GetComment 调用 GET /wp-json/wpbot/v1/comments/{id}（docs/api-reference.md 4.11）。
//
// id 必须为正整数；否则本地返回 WP_INVALID_PARAM，不发请求。
func (c *Client) GetComment(ctx context.Context, id int64) (Comment, error) {
	if id <= 0 {
		return Comment{}, invalidParamError("评论 ID 必须为正整数")
	}
	var out Comment
	u := c.endpoint("comments", strconv.FormatInt(id, 10))
	if err := c.getJSON(ctx, u, &out); err != nil {
		return Comment{}, err
	}
	return out, nil
}

// ModerateComment 调用 POST /wp-json/wpbot/v1/comments/{id}/{action}
// （docs/api-reference.md 4.12–4.14）。
//
// action 只允许 approve/spam/trash，idempotencyKey 去空白后必须非空；任一不满足
// 都在本地返回 WP_INVALID_PARAM，不发请求。请求体固定为 {}（插件不接受其他字段），
// 响应按 CommentStatusResult 解析；已处于目标状态的响应 changed=false 仍按成功处理。
func (c *Client) ModerateComment(
	ctx context.Context,
	id int64,
	action CommentStatusAction,
	idempotencyKey string,
) (CommentStatusResult, error) {
	if id <= 0 {
		return CommentStatusResult{}, invalidParamError("评论 ID 必须为正整数")
	}
	switch action {
	case CommentApprove, CommentSpam, CommentTrash:
	default:
		return CommentStatusResult{}, invalidParamError("不支持的评论审核动作：" + string(action))
	}
	if strings.TrimSpace(idempotencyKey) == "" {
		return CommentStatusResult{}, invalidParamError("Idempotency-Key 不能为空")
	}

	u := c.endpoint("comments", strconv.FormatInt(id, 10), string(action))
	var out CommentStatusResult
	// 请求体是固定常量 {}，没有编码失败分支；postJSON 负责 Content-Type 与幂等键头。
	if _, err := c.postJSON(ctx, u, []byte("{}"), idempotencyKey, &out); err != nil {
		return CommentStatusResult{}, err
	}
	return out, nil
}

// ListEvents 调用 GET /wp-json/wpbot/v1/events（docs/api-reference.md 4.15）。
//
// Since 非空才发送；Limit>0 才发送；Types 非空时以逗号连接（如
// "comment.pending,post.updated"）。2xx 响应要求 next_since 非空，
// items 可以为空数组；缺失 next_since 或任一事件缺 event_id 视为 SITE_RESPONSE_INVALID。
func (c *Client) ListEvents(ctx context.Context, p ListEventsParams) (EventList, error) {
	u := c.endpoint("events")

	query := url.Values{}
	if p.Since != "" {
		query.Set("since", p.Since)
	}
	if p.Limit > 0 {
		query.Set("limit", strconv.Itoa(p.Limit))
	}
	if joined := strings.Join(p.Types, ","); joined != "" {
		query.Set("types", joined)
	}
	u.RawQuery = query.Encode()

	var out EventList
	status, err := c.getJSONWithStatus(ctx, u, &out)
	if err != nil {
		return EventList{}, err
	}
	if verr := validateEventList(out); verr != nil {
		verr.StatusCode = status
		return EventList{}, verr
	}
	return out, nil
}

// validateEventList 校验事件响应的必填字段（docs/api-reference.md 4.15）。
// next_since 是下次轮询游标，缺失会让 Relay 无法推进；event_id 是去重键，缺失则丢弃。
func validateEventList(list EventList) *Error {
	if strings.TrimSpace(list.NextSince) == "" {
		return responseInvalidError("站点事件响应缺少 next_since")
	}
	for i, event := range list.Items {
		if strings.TrimSpace(event.EventID) == "" {
			return responseInvalidError(fmt.Sprintf("站点事件响应第 %d 条缺少 event_id", i+1))
		}
	}
	return nil
}
