package relay

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/liseezn/wp-bot-assistant/relay/internal/config"
	"github.com/liseezn/wp-bot-assistant/relay/internal/secret"
	"github.com/liseezn/wp-bot-assistant/relay/internal/store"
	"github.com/liseezn/wp-bot-assistant/relay/internal/wpclient"
)

// ProvisionError 带稳定错误码的初始化错误（CLI 与 Web 安装向导共用）。
type ProvisionError struct {
	Code string
	Err  error
}

// Error 实现 error。
func (e *ProvisionError) Error() string {
	if e.Err == nil {
		return e.Code
	}
	return e.Code + ": " + e.Err.Error()
}

// Unwrap 保留底层错误，便于日志区分网络/证书/鉴权。
func (e *ProvisionError) Unwrap() error { return e.Err }

func provisionError(code string, err error) error {
	if err == nil {
		return nil
	}
	return &ProvisionError{Code: code, Err: err}
}

// RegisterSiteInput 是注册 WordPress 站点所需的最小输入。
type RegisterSiteInput struct {
	BaseURL     string
	Name        string
	Username    string
	AppPassword string
	RouteSecret string
	UserID      int64
	Role        string
	// Source 记录来源（cli / setup），写入审计 metadata。
	Source string
}

// RegisterSite 验证站点可达与凭据有效后，加密保存站点并授权给用户。
//
// 流程（docs/observability.md 的 site.registered 语义）：
//  1. 校验 HTTPS/SSRF；
//  2. 用 Application Password 真实访问 /health 与 /site（不可达或鉴权失败不入库）；
//  3. 加密凭据、写入站点、建立成员关系；
//  4. 写 site.registered 审计。
func RegisterSite(
	ctx context.Context,
	st *store.Store,
	cipher *secret.Cipher,
	cfg config.Config,
	logger *slog.Logger,
	factory ClientFactory,
	in RegisterSiteInput,
) (store.Site, error) {
	if logger == nil {
		logger = slog.Default()
	}
	if st == nil || cipher == nil {
		return store.Site{}, provisionError("INTERNAL_ERROR", errors.New("relay: store and cipher are required"))
	}
	if in.UserID <= 0 {
		return store.Site{}, provisionError("INPUT_MISSING_FIELD", errors.New("user id is required"))
	}
	if !validSiteRole(in.Role) {
		return store.Site{}, provisionError("INPUT_INVALID_TYPE", fmt.Errorf("invalid role %q", in.Role))
	}
	if strings.TrimSpace(in.BaseURL) == "" || strings.TrimSpace(in.Name) == "" ||
		strings.TrimSpace(in.Username) == "" || in.AppPassword == "" {
		return store.Site{}, provisionError("INPUT_MISSING_FIELD", errors.New("site url, name, username and password are required"))
	}
	if factory == nil {
		factory = defaultClientFactory(cfg)
	}

	parsed, err := wpclient.ValidateSiteURL(in.BaseURL, cfg.SSRFAllowPrivateNetworks, nil)
	if err != nil {
		return store.Site{}, provisionError(wpclient.CodeOfOr(err, "SITE_SSRF_BLOCKED"), err)
	}

	client, err := factory(parsed.String(), in.Username, in.AppPassword, in.RouteSecret)
	if err != nil {
		return store.Site{}, provisionError(wpclient.CodeOfOr(err, "SITE_SSRF_BLOCKED"), err)
	}

	timeout := 3 * time.Duration(cfg.WPHTTPTimeoutMS) * time.Millisecond
	checkCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	health, err := client.Health(checkCtx)
	if err != nil {
		return store.Site{}, provisionError(wpclient.CodeOfOr(err, "SITE_UNREACHABLE"), err)
	}
	if !health.OK {
		return store.Site{}, provisionError("SITE_UNREACHABLE", errors.New("site health check reported not ok"))
	}
	info, err := client.Site(checkCtx)
	if err != nil {
		return store.Site{}, provisionError(wpclient.CodeOfOr(err, "SITE_UNREACHABLE"), err)
	}

	sealed, err := cipher.Seal([]byte(in.Username + "\n" + in.AppPassword))
	if err != nil {
		return store.Site{}, provisionError("INTERNAL_ERROR", fmt.Errorf("encrypt credential: %w", err))
	}

	site, err := st.CreateSite(ctx, store.CreateSiteInput{
		URL:           parsed.String(),
		Name:          strings.TrimSpace(in.Name),
		RouteSecret:   strings.TrimSpace(in.RouteSecret),
		CredentialRef: sealed,
		Status:        store.SiteStatusActive,
	})
	if err != nil {
		return store.Site{}, provisionError("INTERNAL_ERROR", fmt.Errorf("create site: %w", err))
	}
	if err := st.UpsertMembership(ctx, site.ID, in.UserID, in.Role); err != nil {
		return store.Site{}, provisionError("INTERNAL_ERROR", fmt.Errorf("grant membership: %w", err))
	}
	_ = st.MarkSiteChecked(ctx, store.MarkSiteCheckedInput{
		ID:            site.ID,
		Status:        store.SiteStatusActive,
		WPVersion:     health.WPVersion,
		PluginVersion: info.PluginVersion,
		APIVersion:    info.APIVersion,
		Timezone:      info.Timezone,
		ErrorCode:     "",
	})

	source := in.Source
	if source == "" {
		source = "cli"
	}
	siteID := site.ID
	metadata := fmt.Sprintf(`{"source":%q,"user_id":%d,"role":%q}`, source, in.UserID, in.Role)
	if err := st.AppendAudit(ctx, store.AuditInput{
		ActorType:    "admin",
		SiteID:       &siteID,
		EventType:    "site.registered",
		Result:       store.AuditResultSuccess,
		MetadataJSON: metadata,
	}); err != nil {
		logger.Error("audit write failed", "event", "audit.write_failed", "site_id", site.ID, "error", err.Error())
	}
	logger.Info("site registered",
		"event", "site.registered",
		"site_id", site.ID,
		"user_id", in.UserID,
		"source", source,
	)
	return site, nil
}

// validSiteRole 校验站点成员角色白名单。
func validSiteRole(role string) bool {
	switch role {
	case store.RoleOwner, store.RoleAdmin, store.RoleEditor, store.RoleReviewer, store.RoleReadOnly:
		return true
	default:
		return false
	}
}

// SiteCheckResult 是一次站点健康检查的结果（管理台展示用）。
type SiteCheckResult struct {
	Status        string
	WPVersion     string
	PluginVersion string
	APIVersion    string
	Timezone      string
}

// CheckSite 真实访问站点 /health 与 /site，并把结果写回 sites 表。
//
// 与 RegisterSite 不同：这里只校验已有站点，不创建/不授权；失败时把站点标记为
// pending 并记录 error_code，便于管理台看到失效原因。
func CheckSite(
	ctx context.Context,
	st *store.Store,
	cipher *secret.Cipher,
	cfg config.Config,
	logger *slog.Logger,
	factory ClientFactory,
	site store.Site,
) (SiteCheckResult, error) {
	if logger == nil {
		logger = slog.Default()
	}
	username, appPassword, err := openCredential(cipher, site)
	if err != nil {
		return SiteCheckResult{}, provisionError("SITE_CREDENTIALS_INVALID", err)
	}
	if factory == nil {
		factory = defaultClientFactory(cfg)
	}
	client, err := factory(site.URL, username, appPassword, site.RouteSecret)
	if err != nil {
		return SiteCheckResult{}, err
	}
	health, err := client.Health(ctx)
	if err != nil {
		code := wpclient.CodeOfOr(err, "SITE_UNREACHABLE")
		_ = st.MarkSiteChecked(ctx, store.MarkSiteCheckedInput{
			ID: site.ID, Status: store.SiteStatusPending, ErrorCode: code,
		})
		return SiteCheckResult{}, provisionError(code, err)
	}
	info, err := client.Site(ctx)
	if err != nil {
		code := wpclient.CodeOfOr(err, "SITE_UNREACHABLE")
		_ = st.MarkSiteChecked(ctx, store.MarkSiteCheckedInput{
			ID: site.ID, Status: store.SiteStatusPending, ErrorCode: code,
		})
		return SiteCheckResult{}, provisionError(code, err)
	}
	result := SiteCheckResult{
		Status: store.SiteStatusActive, WPVersion: health.WPVersion,
		PluginVersion: info.PluginVersion, APIVersion: info.APIVersion, Timezone: info.Timezone,
	}
	_ = st.MarkSiteChecked(ctx, store.MarkSiteCheckedInput{
		ID: site.ID, Status: result.Status, WPVersion: result.WPVersion,
		PluginVersion: result.PluginVersion, APIVersion: result.APIVersion,
		Timezone: result.Timezone,
	})
	logger.Info("site checked", "event", "site.checked", "site_id", site.ID, "status", result.Status)
	return result, nil
}
