// Package admin 提供管理台的登录页与会话 API。
//
// 边界：本包只负责认证与页面外壳；配置热更新、iLink、WP 配对在后续迭代接入，
// 所有写接口必须复用这里提供的 requireAuth + CSRF 校验。
package admin

import (
	"context"
	"crypto/rand"
	"database/sql"
	"embed"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"os"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/liseezn/wp-bot-assistant/relay/internal/adminauth"
	"github.com/liseezn/wp-bot-assistant/relay/internal/bindingcode"
	"github.com/liseezn/wp-bot-assistant/relay/internal/pairing"
	"github.com/liseezn/wp-bot-assistant/relay/internal/relay"
	"github.com/liseezn/wp-bot-assistant/relay/internal/settings"
	"github.com/liseezn/wp-bot-assistant/relay/internal/store"
	qrcode "github.com/skip2/go-qrcode"
)

// LoginFunc 执行一次 iLink 扫码登录：拿到二维码后回调 onQR，再阻塞到确认或失败。
type LoginFunc func(ctx context.Context, onQR func(scanURL, qrCode string)) error

// MessageTiming 是最近一条消息的处理耗时（诊断用）。
type MessageTiming struct {
	RequestID  string `json:"request_id"`
	Outcome    string `json:"outcome"`
	ErrorCode  string `json:"error_code,omitempty"`
	DurationMS int64  `json:"duration_ms"`
	At         string `json:"at"`
}

// LogEntry 是一条日志（管理台「日志」标签页展示）。
type LogEntry struct {
	Ts      string            `json:"ts"`
	Level   string            `json:"level"`
	Message string            `json:"message"`
	Fields  map[string]string `json:"fields,omitempty"`
}

// SiteCheckResult 是一次站点健康检查的结果。
type SiteCheckResult struct {
	Status        string `json:"status"`
	WPVersion     string `json:"wp_version"`
	PluginVersion string `json:"plugin_version"`
	APIVersion    string `json:"api_version"`
	Timezone      string `json:"timezone"`
}

// AITestFunc 用当前运行配置做一次最小模型调用，返回模型名、耗时与错误。
type AITestFunc func(ctx context.Context, prompt string) (model string, latencyMS int64, err error)

// IlinkController 是通道适配器的运行时启停接口（channelrt.Supervisor 实现）。
type IlinkController interface {
	Start(ctx context.Context) error
	Stop(ctx context.Context) error
	Running() bool
	LastError() string
	// CredentialExpired 报告是否处于“会话过期，需要重新扫码”的终态。
	CredentialExpired() bool
}

// Options 是管理台的依赖。
type Options struct {
	Store   *store.Store
	Auth    *adminauth.Service
	Manager *settings.Manager
	Logger  *slog.Logger
	Now     func() time.Time

	// IlinkLogin 为空表示未编译/未启用 iLink 登录（接口返回 503）。
	IlinkLogin         LoginFunc
	IlinkCredentialRef string
	IlinkSDK           string
	// IlinkController 为空时管理台不提供启停按钮（只读状态）。
	IlinkController IlinkController

	// SiteCheck 为空时管理台不提供站点健康检查按钮。
	SiteCheck func(ctx context.Context, siteID int64) (SiteCheckResult, error)
	// Reconcile 为空时管理台不提供「核对状态」按钮（待核对任务专用）。
	Reconcile func(ctx context.Context, taskID int64) (ReconcileResult, error)
	// AITest 为空时管理台不提供 AI 测试按钮。
	AITest func(ctx context.Context, prompt string) (model string, latencyMS int64, err error)
	// Timings 返回最近消息处理耗时（可为空）。
	Timings func() []MessageTiming
	// Logs 返回最近日志（可为空）。
	Logs func() []LogEntry

	// Version 是 Relay 版本号（构建时注入），StartedAt 是进程启动时间。
	Version   string
	StartedAt time.Time
	// ChannelDiagnostics 返回最近入站消息的引用诊断（可为空）。
	ChannelDiagnostics func() []map[string]any
}

// ilinkSession 是一次扫码登录的进度。
type ilinkSession struct {
	id      string
	scanURL string
	qrCode  string
	status  string
	message string
	cancel  context.CancelFunc

	mu sync.Mutex
}

// Handler 是 /admin 的处理器集合。
// ReconcileResult 是待核对任务的核对结论。
type ReconcileResult struct {
	Outcome string `json:"outcome"`
	Detail  string `json:"detail"`
}

type Handler struct {
	store              *store.Store
	auth               *adminauth.Service
	manager            *settings.Manager
	logger             *slog.Logger
	now                func() time.Time
	version            string
	startedAt          time.Time
	channelDiagnostics func() []map[string]any

	ilinkLogin    LoginFunc
	ilinkRef      string
	ilinkSDK      string
	ilinkControl  IlinkController
	aiTest        func(ctx context.Context, prompt string) (model string, latencyMS int64, err error)
	siteCheck     func(ctx context.Context, siteID int64) (SiteCheckResult, error)
	reconcile     func(ctx context.Context, taskID int64) (ReconcileResult, error)
	timings       func() []MessageTiming
	logs          func() []LogEntry
	ilinkMu       sync.Mutex
	ilinkSessions map[string]*ilinkSession
}

// New 校验依赖并返回管理台处理器。
func New(opts Options) (*Handler, error) {
	if opts.Store == nil || opts.Auth == nil {
		return nil, errors.New("admin: store and auth are required")
	}
	if opts.Logger == nil {
		opts.Logger = slog.Default()
	}
	if opts.Now == nil {
		opts.Now = time.Now
	}
	if opts.StartedAt.IsZero() {
		opts.StartedAt = opts.Now()
	}
	return &Handler{
		store: opts.Store, auth: opts.Auth, manager: opts.Manager,
		logger: opts.Logger, now: opts.Now,
		version: opts.Version, startedAt: opts.StartedAt,
		ilinkLogin: opts.IlinkLogin, ilinkRef: opts.IlinkCredentialRef,
		ilinkSDK: opts.IlinkSDK, ilinkControl: opts.IlinkController,
		channelDiagnostics: opts.ChannelDiagnostics,
		aiTest:             opts.AITest, siteCheck: opts.SiteCheck, reconcile: opts.Reconcile,
		timings: opts.Timings, logs: opts.Logs,
		ilinkSessions: make(map[string]*ilinkSession),
	}, nil
}

//go:embed admin_page.html
var adminPage string

//go:embed static
var staticFS embed.FS

// Handler 返回挂载在 /admin 下的处理器。
func (h *Handler) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /admin", h.handlePage)
	mux.HandleFunc("GET /admin/api/session", h.handleSession)
	mux.HandleFunc("POST /admin/api/login", h.handleLogin)
	mux.HandleFunc("POST /admin/api/logout", h.handleLogout)
	mux.HandleFunc("GET /admin/api/settings", h.handleSettings)
	mux.HandleFunc("PUT /admin/api/settings", h.handleUpdateSettings)
	mux.HandleFunc("GET /admin/api/ilink/status", h.handleIlinkStatus)
	mux.HandleFunc("POST /admin/api/ilink/start", h.handleIlinkStart)
	mux.HandleFunc("POST /admin/api/ilink/stop", h.handleIlinkStop)
	mux.HandleFunc("POST /admin/api/ilink/login", h.handleIlinkLogin)
	mux.HandleFunc("GET /admin/api/ilink/login/{id}", h.handleIlinkLoginStatus)
	mux.HandleFunc("GET /admin/api/ilink/qr/{id}", h.handleIlinkQR)
	mux.HandleFunc("POST /admin/api/pairing-code", h.handlePairingCode)
	mux.HandleFunc("POST /admin/api/binding-code", h.handleBindingCode)
	mux.HandleFunc("GET /admin/api/sites", h.handleSites)
	mux.HandleFunc("POST /admin/api/sites/{id}/check", h.handleSiteCheck)
	mux.HandleFunc("POST /admin/api/sites/{id}/status", h.handleSiteStatus)
	mux.HandleFunc("PATCH /admin/api/sites/{id}", h.handleSiteUpdate)
	mux.HandleFunc("DELETE /admin/api/sites/{id}", h.handleSiteDelete)
	mux.HandleFunc("GET /admin/api/tasks", h.handleTasks)
	mux.HandleFunc("POST /admin/api/tasks/{id}/retry", h.handleTaskRetry)
	mux.HandleFunc("POST /admin/api/tasks/{id}/reconcile", h.handleTaskReconcile)
	mux.HandleFunc("POST /admin/api/tasks/{id}/cancel", h.handleTaskCancel)
	mux.HandleFunc("GET /admin/api/system", h.handleSystemInfo)
	mux.HandleFunc("GET /admin/api/diagnostics/quote", h.handleQuoteDiagnostics)
	mux.HandleFunc("GET /admin/api/users", h.handleUsers)
	mux.HandleFunc("PATCH /admin/api/users/{id}", h.handleUserUpdate)
	mux.HandleFunc("GET /admin/api/principals", h.handlePrincipals)
	mux.HandleFunc("POST /admin/api/principals/{id}/revoke", h.handlePrincipalRevoke)
	mux.HandleFunc("GET /admin/api/audit", h.handleAudit)
	mux.HandleFunc("GET /admin/api/timings", h.handleTimings)
	mux.HandleFunc("GET /admin/api/logs", h.handleLogs)
	mux.HandleFunc("POST /admin/api/ai/test", h.handleAITest)
	staticRoot, err := fs.Sub(staticFS, "static")
	if err == nil {
		staticHandler := http.StripPrefix("/admin/static/", http.FileServer(http.FS(staticRoot)))
		mux.HandleFunc("GET /admin/static/", func(w http.ResponseWriter, r *http.Request) {
			// 静态资源随二进制更新：禁止长缓存，避免升级后仍跑旧前端（白屏/缺新功能）。
			w.Header().Set("Cache-Control", "no-cache, must-revalidate")
			staticHandler.ServeHTTP(w, r)
		})
	}
	return mux
}

func (h *Handler) handlePage(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	// 管理台为预编译单页（JSX 在构建期编译）：React/ReactDOM/Lucide/应用脚本
	// 一律由本进程 /admin/static/ 提供，不依赖外网 CDN，也不需要 unsafe-eval。
	w.Header().Set("Content-Security-Policy",
		"default-src 'none'; style-src 'self' 'unsafe-inline'; "+
			"script-src 'self'; "+
			"font-src 'self' data:; img-src 'self' https: data:; "+
			"connect-src 'self'; frame-ancestors 'none'")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("X-Frame-Options", "DENY")
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.Header().Set("Permissions-Policy", "camera=(), microphone=(), geolocation=()")
	_, _ = io.WriteString(w, adminPage)
}

// handleSession 返回当前登录状态；未登录也返回 200，便于页面渲染。
func (h *Handler) handleSession(w http.ResponseWriter, r *http.Request) {
	hasCredential, err := h.auth.HasCredential(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, "INTERNAL_ERROR", "读取管理员状态失败")
		return
	}
	session, err := h.currentSession(r)
	if err != nil {
		writeJSON(w, http.StatusOK, map[string]any{
			"authenticated":  false,
			"has_credential": hasCredential,
		})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"authenticated":  true,
		"has_credential": true,
		"user":           map[string]any{"id": session.UserID, "name": session.DisplayName},
		"csrf":           session.CSRF,
		"expires_at":     session.ExpiresAt,
	})
}

// handleLogin 校验口令并下发 HttpOnly 会话 Cookie。
func (h *Handler) handleLogin(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Username string `json:"username"`
		Password string `json:"password"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeError(w, http.StatusBadRequest, "INPUT_INVALID_TYPE", "请求体不是合法 JSON")
		return
	}
	name := strings.TrimSpace(body.Username)
	if name == "" || body.Password == "" {
		writeError(w, http.StatusBadRequest, "INPUT_MISSING_FIELD", "用户名与口令必填")
		return
	}
	sourceIP := remoteIP(r)
	session, token, err := h.auth.Login(r.Context(), name, body.Password, sourceIP)
	if err != nil {
		switch {
		case errors.Is(err, adminauth.ErrTooManyAttempts):
			h.audit(r.Context(), "admin.login_failed", "RATE_LIMITED", sourceIP, name)
			writeError(w, http.StatusTooManyRequests, "RATE_LIMITED", "登录尝试过于频繁，请稍后再试")
		case errors.Is(err, adminauth.ErrInvalidCredentials):
			h.audit(r.Context(), "admin.login_failed", "AUTH_PRINCIPAL_UNBOUND", sourceIP, name)
			writeError(w, http.StatusUnauthorized, "AUTH_PRINCIPAL_UNBOUND", "用户名或口令错误")
		default:
			h.logger.Error("admin login failed", "event", "admin.login_failed", "error", err)
			writeError(w, http.StatusInternalServerError, "INTERNAL_ERROR", "登录失败")
		}
		return
	}

	http.SetCookie(w, &http.Cookie{
		Name:     adminauth.SessionCookieName,
		Value:    token,
		Path:     "/admin",
		MaxAge:   h.auth.SessionMaxAge(),
		HttpOnly: true,
		Secure:   h.auth.SecureCookies(),
		SameSite: http.SameSiteStrictMode,
	})
	h.audit(r.Context(), "admin.login_succeeded", "", sourceIP, session.DisplayName)
	writeJSON(w, http.StatusOK, map[string]any{
		"user":       map[string]any{"id": session.UserID, "name": session.DisplayName},
		"csrf":       session.CSRF,
		"expires_at": session.ExpiresAt,
	})
}

// handleSites 返回站点列表（不返回凭据引用）。
func (h *Handler) handleSites(w http.ResponseWriter, r *http.Request) {
	if _, ok := h.requireAuth(w, r); !ok {
		return
	}
	sites, err := h.store.ListSites(r.Context(), 200)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "INTERNAL_ERROR", "读取站点列表失败")
		return
	}
	out := make([]map[string]any, 0, len(sites))
	for _, site := range sites {
		out = append(out, map[string]any{
			"id": site.ID, "name": site.Name, "url": site.URL,
			"status": site.Status, "wp_version": site.WPVersion,
			"plugin_version": site.PluginVersion, "api_version": site.APIVersion,
			"timezone": site.Timezone, "note": site.Note,
			"route_secret":    site.RouteSecret,
			"last_checked_at": site.LastCheckedAt,
			"last_error_code": site.LastErrorCode, "created_at": site.CreatedAt,
		})
	}
	writeJSON(w, http.StatusOK, map[string]any{"sites": out})
}

// handleSiteCheck 对单个站点做真实健康检查并回写结果。
func (h *Handler) handleSiteCheck(w http.ResponseWriter, r *http.Request) {
	session, ok := h.requireAuth(w, r)
	if !ok {
		return
	}
	if !h.requireCSRF(w, r, session) {
		return
	}
	if h.siteCheck == nil {
		writeError(w, http.StatusServiceUnavailable, "INTERNAL_ERROR", "当前构建不支持站点检查")
		return
	}
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		writeError(w, http.StatusBadRequest, "INPUT_INVALID_TYPE", "站点 ID 不合法")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	result, err := h.siteCheck(ctx, id)
	if err != nil {
		code := "SITE_UNREACHABLE"
		var provision *relay.ProvisionError
		if errors.As(err, &provision) {
			code = provision.Code
		}
		h.auditMetadata(r.Context(), "site.check_failed", &code, map[string]any{
			"source_ip": remoteIP(r), "site_id": id,
		})
		writeError(w, http.StatusBadGateway, code, "站点检查失败："+err.Error())
		return
	}
	h.auditMetadata(r.Context(), "site.checked", nil, map[string]any{
		"source_ip": remoteIP(r), "site_id": id, "status": result.Status,
	})
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "site": result})
}

// handleSiteStatus 启用/停用站点（停用后不参与业务）。
func (h *Handler) handleSiteStatus(w http.ResponseWriter, r *http.Request) {
	session, ok := h.requireAuth(w, r)
	if !ok {
		return
	}
	if !h.requireCSRF(w, r, session) {
		return
	}
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		writeError(w, http.StatusBadRequest, "INPUT_INVALID_TYPE", "站点 ID 不合法")
		return
	}
	var body struct {
		Status string `json:"status"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeError(w, http.StatusBadRequest, "INPUT_INVALID_TYPE", "请求体不是合法 JSON")
		return
	}
	if body.Status != store.SiteStatusActive && body.Status != store.SiteStatusDisabled {
		writeError(w, http.StatusBadRequest, "INPUT_INVALID_TYPE", "status 只能是 active 或 disabled")
		return
	}
	if err := h.store.SetSiteStatus(r.Context(), id, body.Status); err != nil {
		if errors.Is(err, store.ErrSiteNotFound) {
			writeError(w, http.StatusNotFound, "WP_OBJECT_NOT_FOUND", "站点不存在")
			return
		}
		writeError(w, http.StatusInternalServerError, "INTERNAL_ERROR", "更新站点状态失败")
		return
	}
	h.auditMetadata(r.Context(), "site.status_changed", nil, map[string]any{
		"source_ip": remoteIP(r), "site_id": id, "status": body.Status,
	})
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "site_id": id, "status": body.Status})
}

// handleSiteUpdate 更新站点名称与备注。
func (h *Handler) handleSiteUpdate(w http.ResponseWriter, r *http.Request) {
	session, ok := h.requireAuth(w, r)
	if !ok {
		return
	}
	if !h.requireCSRF(w, r, session) {
		return
	}
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		writeError(w, http.StatusBadRequest, "INPUT_INVALID_TYPE", "站点 ID 不合法")
		return
	}
	var body struct {
		Name string `json:"name"`
		Note string `json:"note"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeError(w, http.StatusBadRequest, "INPUT_INVALID_TYPE", "请求体不是合法 JSON")
		return
	}
	name := strings.TrimSpace(body.Name)
	if name == "" {
		writeError(w, http.StatusBadRequest, "INPUT_MISSING_FIELD", "站点名称不能为空")
		return
	}
	if len(name) > 200 || len(body.Note) > 500 {
		writeError(w, http.StatusBadRequest, "INPUT_OUT_OF_RANGE", "名称或备注过长")
		return
	}
	if err := h.store.UpdateSiteMeta(r.Context(), id, name, body.Note); err != nil {
		if errors.Is(err, store.ErrSiteNotFound) {
			writeError(w, http.StatusNotFound, "WP_OBJECT_NOT_FOUND", "站点不存在")
			return
		}
		writeError(w, http.StatusInternalServerError, "INTERNAL_ERROR", "更新站点失败")
		return
	}
	h.auditMetadata(r.Context(), "site.updated", nil, map[string]any{
		"source_ip": remoteIP(r), "site_id": id,
	})
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "site_id": id})
}

// handleSiteDelete 删除站点；有任务/确认记录时拒绝。
func (h *Handler) handleSiteDelete(w http.ResponseWriter, r *http.Request) {
	session, ok := h.requireAuth(w, r)
	if !ok {
		return
	}
	if !h.requireCSRF(w, r, session) {
		return
	}
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		writeError(w, http.StatusBadRequest, "INPUT_INVALID_TYPE", "站点 ID 不合法")
		return
	}
	force := r.URL.Query().Get("force") == "1" || r.URL.Query().Get("force") == "true"
	deleteSite := h.store.DeleteSite
	if force {
		deleteSite = h.store.DeleteSiteForce
	}
	if err := deleteSite(r.Context(), id); err != nil {
		switch {
		case errors.Is(err, store.ErrSiteNotFound):
			writeError(w, http.StatusNotFound, "WP_OBJECT_NOT_FOUND", "站点不存在")
		case errors.Is(err, store.ErrSiteInUse):
			writeError(w, http.StatusConflict, "SITE_IN_USE", "该站点仍有任务或确认记录，请先停用而不是删除")
		default:
			writeError(w, http.StatusInternalServerError, "INTERNAL_ERROR", "删除站点失败")
		}
		return
	}
	h.auditMetadata(r.Context(), "site.deleted", nil, map[string]any{
		"source_ip": remoteIP(r), "site_id": id,
	})
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "site_id": id})
}

// handleTasks 返回最近任务（不含 payload）。
func (h *Handler) handleTasks(w http.ResponseWriter, r *http.Request) {
	if _, ok := h.requireAuth(w, r); !ok {
		return
	}
	tasks, err := h.store.ListTasks(r.Context(), store.TaskFilter{Limit: 50})
	if err != nil {
		writeError(w, http.StatusInternalServerError, "INTERNAL_ERROR", "读取任务失败")
		return
	}
	out := make([]map[string]any, 0, len(tasks))
	for _, task := range tasks {
		steps, _ := h.store.ListTaskSteps(r.Context(), task.ID)
		stepOut := make([]map[string]any, 0, len(steps))
		failedStep := ""
		for _, step := range steps {
			if step.Status == store.TaskStepFailed && failedStep == "" {
				failedStep = step.StepType
			}
			stepOut = append(stepOut, map[string]any{
				"step_no": step.StepNo, "type": step.StepType, "status": step.Status,
				"error_code": step.ErrorCode,
			})
		}
		out = append(out, map[string]any{
			"steps": stepOut, "failed_step": failedStep,
			"id": task.ID, "site_id": task.SiteID, "user_id": task.UserID,
			"action": task.Action, "status": task.Status,
			"attempt_count": task.AttemptCount, "max_attempts": task.MaxAttempts,
			"next_run_at": task.NextRunAt, "last_error_code": task.LastErrorCode,
			"reconcile_required": task.ReconcileRequired,
			"created_at":         task.CreatedAt, "updated_at": task.UpdatedAt,
		})
	}
	writeJSON(w, http.StatusOK, map[string]any{"tasks": out})
}

// handleUserUpdate 更新用户偏好（目前仅自动确认开关）。
func (h *Handler) handleUserUpdate(w http.ResponseWriter, r *http.Request) {
	session, ok := h.requireAuth(w, r)
	if !ok {
		return
	}
	if !h.requireCSRF(w, r, session) {
		return
	}
	userID, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || userID <= 0 {
		writeError(w, http.StatusBadRequest, "INVALID_PARAM", "用户 ID 非法")
		return
	}
	var body struct {
		AutoConfirm       *bool   `json:"auto_confirm"`
		DefaultPostStatus *string `json:"default_post_status"`
		DefaultLanguage   *string `json:"default_language"`
		WritingStyle      *string `json:"writing_style"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 8192)).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, "INVALID_PARAM", "请求体不是合法 JSON")
		return
	}
	target := strconv.FormatInt(userID, 10)
	updated := map[string]any{"id": userID}

	if body.AutoConfirm != nil {
		if err := h.store.SetUserAutoConfirm(r.Context(), userID, *body.AutoConfirm); err != nil {
			writeError(w, http.StatusInternalServerError, "INTERNAL_ERROR", "保存用户偏好失败")
			return
		}
		h.auditMetadata(r.Context(), "user.auto_confirm_changed", &target, map[string]any{
			"user_id": userID, "auto_confirm": *body.AutoConfirm,
		})
		updated["auto_confirm"] = *body.AutoConfirm
	}

	if body.DefaultPostStatus != nil || body.DefaultLanguage != nil || body.WritingStyle != nil {
		prefs, err := h.store.GetUserPreferences(r.Context(), userID)
		if err != nil {
			writeError(w, http.StatusInternalServerError, "INTERNAL_ERROR", "读取用户偏好失败")
			return
		}
		status := prefs.DefaultPostStatus
		if body.DefaultPostStatus != nil {
			status = strings.TrimSpace(*body.DefaultPostStatus)
			if status != "draft" && status != "pending" {
				writeError(w, http.StatusBadRequest, "INPUT_OUT_OF_RANGE", "默认文章状态只支持 draft / pending")
				return
			}
		}
		language := prefs.DefaultLanguage
		if body.DefaultLanguage != nil {
			language = truncateString(strings.TrimSpace(*body.DefaultLanguage), 20)
		}
		style := prefs.WritingStyle
		if body.WritingStyle != nil {
			style = truncateString(strings.TrimSpace(*body.WritingStyle), 500)
		}
		if err := h.store.SetUserContentPreferences(r.Context(), userID, status, language, style); err != nil {
			writeError(w, http.StatusInternalServerError, "INTERNAL_ERROR", "保存内容偏好失败")
			return
		}
		h.auditMetadata(r.Context(), "user.content_preferences_changed", &target, map[string]any{
			"user_id": userID, "default_post_status": status, "default_language": language,
		})
		updated["default_post_status"] = status
		updated["default_language"] = language
		updated["writing_style"] = style
	}

	if len(updated) == 1 {
		writeError(w, http.StatusBadRequest, "INVALID_PARAM", "需要至少一个偏好字段")
		return
	}
	writeJSON(w, http.StatusOK, updated)
}

// handleUsers 返回用户列表。
func (h *Handler) handleUsers(w http.ResponseWriter, r *http.Request) {
	if _, ok := h.requireAuth(w, r); !ok {
		return
	}
	users, err := h.store.ListUsers(r.Context(), 100)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "INTERNAL_ERROR", "读取用户失败")
		return
	}
	out := make([]map[string]any, 0, len(users))
	for _, user := range users {
		autoConfirm, _ := h.store.GetUserAutoConfirm(r.Context(), user.ID)
		prefs, _ := h.store.GetUserPreferences(r.Context(), user.ID)
		out = append(out, map[string]any{
			"id": user.ID, "display_name": user.DisplayName,
			"status": user.Status, "created_at": user.CreatedAt,
			"auto_confirm":        autoConfirm,
			"default_post_status": prefs.DefaultPostStatus,
			"default_language":    prefs.DefaultLanguage,
			"writing_style":       prefs.WritingStyle,
		})
	}
	writeJSON(w, http.StatusOK, map[string]any{"users": out})
}

// handlePrincipals 返回已绑定的微信身份列表。
func (h *Handler) handlePrincipals(w http.ResponseWriter, r *http.Request) {
	if _, ok := h.requireAuth(w, r); !ok {
		return
	}
	principals, err := h.store.ListPrincipals(r.Context(), 100)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "INTERNAL_ERROR", "读取身份失败")
		return
	}
	out := make([]map[string]any, 0, len(principals))
	for _, principal := range principals {
		out = append(out, map[string]any{
			"id": principal.ID, "user_id": principal.UserID,
			"display_name":     principal.DisplayName,
			"external_user_id": principal.ExternalUserID,
			"status":           principal.Status, "bound_at": principal.BoundAt,
			"revoked_at": principal.RevokedAt,
		})
	}
	writeJSON(w, http.StatusOK, map[string]any{"principals": out})
}

// handlePrincipalRevoke 撤销（解绑）某个微信身份。
func (h *Handler) handlePrincipalRevoke(w http.ResponseWriter, r *http.Request) {
	session, ok := h.requireAuth(w, r)
	if !ok {
		return
	}
	if !h.requireCSRF(w, r, session) {
		return
	}
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		writeError(w, http.StatusBadRequest, "INPUT_INVALID_TYPE", "身份 ID 不合法")
		return
	}
	if err := h.store.RevokePrincipalByID(r.Context(), id); err != nil {
		if errors.Is(err, store.ErrPrincipalNotFound) {
			writeError(w, http.StatusNotFound, "AUTH_PRINCIPAL_UNBOUND", "身份不存在或已撤销")
			return
		}
		writeError(w, http.StatusInternalServerError, "INTERNAL_ERROR", "撤销身份失败")
		return
	}
	h.auditMetadata(r.Context(), "principal.revoked", nil, map[string]any{
		"source_ip": remoteIP(r), "principal_id": id,
	})
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "principal_id": id})
}

// handleTaskRetry 把失败/取消/待对账任务重置为 queued。
func (h *Handler) handleTaskRetry(w http.ResponseWriter, r *http.Request) {
	session, ok := h.requireAuth(w, r)
	if !ok {
		return
	}
	if !h.requireCSRF(w, r, session) {
		return
	}
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		writeError(w, http.StatusBadRequest, "INPUT_INVALID_TYPE", "任务 ID 不合法")
		return
	}
	if err := h.store.RetryTask(r.Context(), id); err != nil {
		switch {
		case errors.Is(err, store.ErrTaskNotFound):
			writeError(w, http.StatusNotFound, "TASK_NOT_FOUND", "任务不存在")
		case errors.Is(err, store.ErrTaskNotRetryable):
			writeError(w, http.StatusConflict, "TASK_NOT_RETRYABLE", "该任务状态不允许重试")
		default:
			writeError(w, http.StatusInternalServerError, "INTERNAL_ERROR", "重试任务失败")
		}
		return
	}
	h.auditMetadata(r.Context(), "task.retried", nil, map[string]any{
		"source_ip": remoteIP(r), "task_id": id,
	})
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "task_id": id})
}

// handleTaskReconcile 对待核对任务查询 WordPress 真实状态（不重新执行）。
func (h *Handler) handleTaskReconcile(w http.ResponseWriter, r *http.Request) {
	session, ok := h.requireAuth(w, r)
	if !ok {
		return
	}
	if !h.requireCSRF(w, r, session) {
		return
	}
	if h.reconcile == nil {
		writeError(w, http.StatusServiceUnavailable, "NOT_ENABLED", "核对功能未启用")
		return
	}
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		writeError(w, http.StatusBadRequest, "INPUT_INVALID_TYPE", "任务 ID 不合法")
		return
	}
	result, err := h.reconcile(r.Context(), id)
	if err != nil {
		switch {
		case errors.Is(err, store.ErrTaskNotFound):
			writeError(w, http.StatusNotFound, "TASK_NOT_FOUND", "任务不存在")
		case errors.Is(err, store.ErrTaskNotRetryable):
			writeError(w, http.StatusConflict, "TASK_NOT_RECONCILABLE", "该任务不处于待核对状态")
		default:
			writeError(w, http.StatusInternalServerError, "INTERNAL_ERROR", "核对任务失败")
		}
		return
	}
	h.auditMetadata(r.Context(), "task.reconciled", nil, map[string]any{
		"source_ip": remoteIP(r), "task_id": id, "outcome": result.Outcome,
	})
	writeJSON(w, http.StatusOK, map[string]any{
		"ok": true, "task_id": id, "outcome": result.Outcome, "detail": result.Detail,
	})
}

// handleQuoteDiagnostics 返回最近引用相关的原始结构，便于一次性定位（无需翻日志）。
func (h *Handler) handleQuoteDiagnostics(w http.ResponseWriter, r *http.Request) {
	if _, ok := h.requireAuth(w, r); !ok {
		return
	}
	entries := []map[string]any{}
	if h.channelDiagnostics != nil {
		entries = h.channelDiagnostics()
	}
	applied, expected, _ := h.store.SchemaVersion(r.Context())
	writeJSON(w, http.StatusOK, map[string]any{
		"version":      h.version,
		"schema":       map[string]any{"applied": applied, "expected": expected},
		"generated_at": h.now().UTC().Format("2006-01-02T15:04:05.000Z"),
		"entries":      entries,
		"note":         "entries 为最近 20 条入站消息：ref_raw 是上游 ref 结构的原始 JSON（截断 800）；为空表示上游未给出 ref 字段或该条不是文本消息。",
	})
}

// handleSystemInfo 返回系统信息：版本、运行环境、数据库版本、站点与 AI 概要。
func (h *Handler) handleSystemInfo(w http.ResponseWriter, r *http.Request) {
	if _, ok := h.requireAuth(w, r); !ok {
		return
	}
	ctx := r.Context()
	applied, expected, err := h.store.SchemaVersion(ctx)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "INTERNAL_ERROR", "读取数据库版本失败")
		return
	}
	sites, err := h.store.ListSites(ctx, 200)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "INTERNAL_ERROR", "读取站点失败")
		return
	}
	siteOut := make([]map[string]any, 0, len(sites))
	for _, site := range sites {
		siteOut = append(siteOut, map[string]any{
			"id": site.ID, "name": site.Name, "url": site.URL, "status": site.Status,
			"wp_version": site.WPVersion, "plugin_version": site.PluginVersion,
		})
	}
	runtimeConfig := h.manager.Runtime()
	uptime := int64(0)
	if !h.startedAt.IsZero() {
		uptime = int64(h.now().Sub(h.startedAt).Seconds())
		if uptime < 0 {
			uptime = 0
		}
	}
	startedAt := ""
	if !h.startedAt.IsZero() {
		startedAt = h.startedAt.UTC().Format("2006-01-02T15:04:05.000Z")
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"relay_version":  h.version,
		"go_version":     runtime.Version(),
		"os_arch":        runtime.GOOS + "/" + runtime.GOARCH,
		"started_at":     startedAt,
		"uptime_seconds": uptime,
		"schema": map[string]any{
			"applied": applied, "expected": expected,
			"up_to_date": applied == expected,
		},
		"ai": map[string]any{
			"enabled": runtimeConfig.AIEnabled, "provider": runtimeConfig.AIProvider,
			"model": runtimeConfig.AIModel, "timeout_ms": runtimeConfig.AITimeoutMS,
			"max_output_tokens": runtimeConfig.AIMaxOutputTokens,
		},
		"limits": map[string]any{
			"rate_limit_per_minute":    runtimeConfig.RateLimitPerMinute,
			"confirmation_ttl_seconds": runtimeConfig.ConfirmationTTLSeconds,
			"dedup_retention_hours":    runtimeConfig.DedupRetentionHours,
			"wp_http_timeout_ms":       runtimeConfig.WPHTTPTimeoutMS,
			"wp_per_page_max":          runtimeConfig.WPPerPageMax,
			"ssrf_allow_private":       runtimeConfig.SSRFAllowPrivateNetworks,
		},
		"sites": siteOut,
	})
}

// handleTaskCancel 取消排队中/等待重试的任务。
func (h *Handler) handleTaskCancel(w http.ResponseWriter, r *http.Request) {
	session, ok := h.requireAuth(w, r)
	if !ok {
		return
	}
	if !h.requireCSRF(w, r, session) {
		return
	}
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		writeError(w, http.StatusBadRequest, "INPUT_INVALID_TYPE", "任务 ID 不合法")
		return
	}
	if err := h.store.CancelTask(r.Context(), id); err != nil {
		switch {
		case errors.Is(err, store.ErrTaskNotFound), errors.Is(err, sql.ErrNoRows):
			writeError(w, http.StatusNotFound, "TASK_NOT_FOUND", "任务不存在")
		default:
			writeError(w, http.StatusConflict, "TASK_NOT_CANCELABLE", "任务已开始或已结束，不能取消")
		}
		return
	}
	h.auditMetadata(r.Context(), "task.cancelled", nil, map[string]any{
		"source_ip": remoteIP(r), "task_id": id,
	})
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "task_id": id})
}

// handleAudit 返回最近审计记录（只读）。
func (h *Handler) handleAudit(w http.ResponseWriter, r *http.Request) {
	if _, ok := h.requireAuth(w, r); !ok {
		return
	}
	records, err := h.store.ListAudit(r.Context(), 50)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "INTERNAL_ERROR", "读取审计失败")
		return
	}
	out := make([]map[string]any, 0, len(records))
	for _, record := range records {
		out = append(out, map[string]any{
			"id": record.ID, "actor_type": record.ActorType, "actor_id": record.ActorID,
			"event_type": record.EventType, "result": record.Result,
			"error_code": record.ErrorCode, "metadata": record.MetadataJSON,
			"created_at": record.CreatedAt,
		})
	}
	writeJSON(w, http.StatusOK, map[string]any{"audit": out})
}

// handleLogs 返回最近日志（倒序）。
func (h *Handler) handleLogs(w http.ResponseWriter, r *http.Request) {
	if _, ok := h.requireAuth(w, r); !ok {
		return
	}
	entries := []LogEntry{}
	if h.logs != nil {
		entries = h.logs()
	}
	writeJSON(w, http.StatusOK, map[string]any{"logs": entries})
}

// handleTimings 返回最近消息处理耗时（诊断“回复慢”用）。
func (h *Handler) handleTimings(w http.ResponseWriter, r *http.Request) {
	if _, ok := h.requireAuth(w, r); !ok {
		return
	}
	timings := []MessageTiming{}
	if h.timings != nil {
		timings = h.timings()
	}
	writeJSON(w, http.StatusOK, map[string]any{"timings": timings})
}

// handleAITest 用当前运行配置做一次最小模型调用，验证 Key/端点/模型是否可用。
func (h *Handler) handleAITest(w http.ResponseWriter, r *http.Request) {
	session, ok := h.requireAuth(w, r)
	if !ok {
		return
	}
	if !h.requireCSRF(w, r, session) {
		return
	}
	if h.aiTest == nil {
		writeError(w, http.StatusServiceUnavailable, "AI_DISABLED", "当前构建不支持 AI 测试")
		return
	}
	var body struct {
		Prompt string `json:"prompt"`
	}
	if r.ContentLength != 0 {
		if err := decodeJSON(r, &body); err != nil {
			writeError(w, http.StatusBadRequest, "INPUT_INVALID_TYPE", "请求体不是合法 JSON")
			return
		}
	}
	prompt := strings.TrimSpace(body.Prompt)
	if prompt == "" {
		prompt = "只回复：pong"
	}
	if len(prompt) > 500 {
		prompt = prompt[:500]
	}
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	model, latency, err := h.aiTest(ctx, prompt)
	if err != nil {
		h.logger.Warn("ai test failed", "event", "ai.test_failed", "error", err)
		writeError(w, http.StatusBadGateway, "AI_UPSTREAM_ERROR", "模型调用失败："+err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok": true, "model": model, "latency_ms": latency,
	})
}

// handleBindingCode 生成一次性微信绑定码；user_id 省略时绑定当前管理员。
func (h *Handler) handleBindingCode(w http.ResponseWriter, r *http.Request) {
	session, ok := h.requireAuth(w, r)
	if !ok {
		return
	}
	if !h.requireCSRF(w, r, session) {
		return
	}
	var body struct {
		UserID     int64 `json:"user_id"`
		TTLSeconds int   `json:"ttl_seconds"`
	}
	if r.ContentLength != 0 {
		if err := decodeJSON(r, &body); err != nil {
			writeError(w, http.StatusBadRequest, "INPUT_INVALID_TYPE", "请求体不是合法 JSON")
			return
		}
	}
	userID := body.UserID
	if userID <= 0 {
		userID = session.UserID
	}
	if _, err := h.store.GetUser(r.Context(), userID); err != nil {
		writeError(w, http.StatusBadRequest, "AUTH_PRINCIPAL_UNBOUND", "用户不存在")
		return
	}
	ttl := body.TTLSeconds
	if ttl <= 0 {
		ttl = 600
	}
	if ttl < 60 {
		ttl = 60
	}
	if ttl > 3600 {
		ttl = 3600
	}
	raw, err := bindingcode.Generate()
	if err != nil {
		writeError(w, http.StatusInternalServerError, "INTERNAL_ERROR", "生成绑定码失败")
		return
	}
	expiresAt := store.FormatTimestamp(h.now().UTC().Add(time.Duration(ttl) * time.Second))
	if _, err := h.store.CreateBindingCode(r.Context(), store.CreateBindingCodeInput{
		UserID:    userID,
		CodeHash:  bindingcode.Hash(raw),
		CreatedBy: "admin",
		ExpiresAt: expiresAt,
	}); err != nil {
		h.logger.Error("create binding code failed", "event", "admin.bind_failed", "error", err)
		writeError(w, http.StatusInternalServerError, "INTERNAL_ERROR", "生成绑定码失败")
		return
	}
	code := bindingcode.Format(raw)
	h.auditMetadata(r.Context(), "binding.code_created", nil, map[string]any{
		"source_ip": remoteIP(r), "user_id": userID, "ttl": ttl,
	})
	writeJSON(w, http.StatusOK, map[string]any{
		"binding_code": code,
		"user_id":      userID,
		"expires_at":   expiresAt,
		"instruction":  "在微信里发送：绑定 " + code,
	})
}

// handlePairingCode 生成一次性 WordPress 配对码与可粘贴字符串。
func (h *Handler) handlePairingCode(w http.ResponseWriter, r *http.Request) {
	session, ok := h.requireAuth(w, r)
	if !ok {
		return
	}
	if !h.requireCSRF(w, r, session) {
		return
	}
	var body struct {
		TTLSeconds int `json:"ttl_seconds"`
	}
	if r.ContentLength != 0 {
		if err := decodeJSON(r, &body); err != nil {
			writeError(w, http.StatusBadRequest, "INPUT_INVALID_TYPE", "请求体不是合法 JSON")
			return
		}
	}
	ttl := body.TTLSeconds
	if ttl <= 0 {
		ttl = 600
	}
	if ttl < 120 {
		ttl = 120
	}
	if ttl > 1800 {
		ttl = 1800
	}
	code := randomPairingCode()
	expiresAt := h.now().UTC().Add(time.Duration(ttl) * time.Second).Format("2006-01-02T15:04:05.000Z")
	if _, err := h.store.CreatePairingCode(r.Context(), session.UserID,
		pairing.HashCode(code), expiresAt); err != nil {
		h.logger.Error("create pairing code failed", "event", "pairing.code_created", "error", err)
		writeError(w, http.StatusInternalServerError, "INTERNAL_ERROR", "生成配对码失败")
		return
	}

	origin := requestOrigin(r)
	pairingString := encodePairingString(origin, code)
	h.auditMetadata(r.Context(), "pairing.code_created", nil, map[string]any{
		"source_ip": remoteIP(r),
		"ttl":       ttl,
	})
	writeJSON(w, http.StatusOK, map[string]any{
		"pairing_code":   code,
		"pairing_string": pairingString,
		"expires_at":     expiresAt,
		"relay_origin":   origin,
	})
}

// encodePairingString 生成插件可解析的字符串：wpbot1:<base64url({"u":origin,"c":code})>。
func encodePairingString(origin, code string) string {
	payload, _ := json.Marshal(map[string]string{"u": origin, "c": code})
	return "wpbot1:" + base64.RawURLEncoding.EncodeToString(payload)
}

// requestOrigin 推导配对回调地址：优先反向代理声明的 https，其次当前连接协议。
func requestOrigin(r *http.Request) string {
	scheme := "http"
	if r.TLS != nil {
		scheme = "https"
	}
	if forwarded := strings.ToLower(strings.TrimSpace(r.Header.Get("X-Forwarded-Proto"))); forwarded == "https" {
		scheme = "https"
	}
	return scheme + "://" + r.Host
}

// randomPairingCode 生成 5-5 分组、去除易混字符的配对码（约 50 bit）。
func randomPairingCode() string {
	const alphabet = "23456789ABCDEFGHJKLMNPQRSTUVWXYZ"
	buffer := make([]byte, 10)
	if _, err := rand.Read(buffer); err != nil {
		panic("admin: crypto/rand unavailable: " + err.Error())
	}
	out := make([]byte, 0, 11)
	for index, value := range buffer {
		if index == 5 {
			out = append(out, '-')
		}
		out = append(out, alphabet[int(value)%len(alphabet)])
	}
	return string(out)
}

// auditMetadata 记录管理台事件（metadata 由调用方给出）。
func (h *Handler) auditMetadata(ctx context.Context, eventType string, errorCode *string, metadata map[string]any) {
	encoded, _ := json.Marshal(metadata)
	entry := store.AuditInput{
		ActorType:    "admin",
		EventType:    eventType,
		Result:       store.AuditResultSuccess,
		MetadataJSON: string(encoded),
	}
	if errorCode != nil {
		entry.Result = store.AuditResultDenied
		entry.ErrorCode = errorCode
	}
	if err := h.store.AppendAudit(ctx, entry); err != nil {
		h.logger.Error("audit write failed", "event", "audit.write_failed", "error", err)
	}
}

// handleIlinkStatus 返回 iLink 通道状态（不返回凭据内容）。
func (h *Handler) handleIlinkStatus(w http.ResponseWriter, r *http.Request) {
	if _, ok := h.requireAuth(w, r); !ok {
		return
	}
	writeJSON(w, http.StatusOK, h.ilinkStatusPayload())
}

// ilinkStatusPayload 汇总凭据、环境变量与运行态。
func (h *Handler) ilinkStatusPayload() map[string]any {
	exists := false
	if h.ilinkRef != "" {
		if info, err := os.Stat(h.ilinkRef); err == nil && info.Mode().IsRegular() {
			exists = true
		}
	}
	running := h.ilinkControl != nil && h.ilinkControl.Running()
	lastError := ""
	credentialExpired := false
	if h.ilinkControl != nil {
		lastError = h.ilinkControl.LastError()
		credentialExpired = h.ilinkControl.CredentialExpired()
	}
	return map[string]any{
		"credential_ref":     h.ilinkRef,
		"credential_exists":  exists,
		"sdk_configured":     strings.TrimSpace(h.ilinkSDK) != "",
		"controllable":       h.ilinkControl != nil,
		"running":            running,
		"enabled":            running,
		"last_error":         lastError,
		"credential_expired": credentialExpired,
	}
}

// handleIlinkStart 运行时启动通道（需要已扫码凭据；不需要重启）。
func (h *Handler) handleIlinkStart(w http.ResponseWriter, r *http.Request) {
	session, ok := h.requireAuth(w, r)
	if !ok {
		return
	}
	if !h.requireCSRF(w, r, session) {
		return
	}
	if h.ilinkControl == nil {
		writeError(w, http.StatusServiceUnavailable, "CHANNEL_NOT_CONNECTED", "当前构建不支持运行时启停")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	if err := h.ilinkControl.Start(ctx); err != nil {
		h.logger.Warn("ilink start failed", "event", "channel.start_failed", "error", err)
		writeError(w, http.StatusBadGateway, "CHANNEL_NOT_CONNECTED", "启动失败：请确认已扫码登录且通道配置有效")
		return
	}
	h.auditMetadata(r.Context(), "channel.start_requested", nil, map[string]any{
		"source_ip": remoteIP(r), "username": session.DisplayName,
	})
	writeJSON(w, http.StatusOK, h.ilinkStatusPayload())
}

// handleIlinkStop 运行时停止通道（保存的凭据保留，可再次启动）。
func (h *Handler) handleIlinkStop(w http.ResponseWriter, r *http.Request) {
	session, ok := h.requireAuth(w, r)
	if !ok {
		return
	}
	if !h.requireCSRF(w, r, session) {
		return
	}
	if h.ilinkControl == nil {
		writeError(w, http.StatusServiceUnavailable, "CHANNEL_NOT_CONNECTED", "当前构建不支持运行时启停")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	if err := h.ilinkControl.Stop(ctx); err != nil {
		h.logger.Warn("ilink stop failed", "event", "channel.stop_failed", "error", err)
		writeError(w, http.StatusInternalServerError, "INTERNAL_ERROR", "停止超时，请查看容器日志")
		return
	}
	h.auditMetadata(r.Context(), "channel.stop_requested", nil, map[string]any{
		"source_ip": remoteIP(r), "username": session.DisplayName,
	})
	writeJSON(w, http.StatusOK, h.ilinkStatusPayload())
}

// handleIlinkLogin 发起扫码登录并返回二维码；登录在后台继续，用状态接口轮询。
func (h *Handler) handleIlinkLogin(w http.ResponseWriter, r *http.Request) {
	session, ok := h.requireAuth(w, r)
	if !ok {
		return
	}
	if !h.requireCSRF(w, r, session) {
		return
	}
	if h.ilinkLogin == nil {
		writeError(w, http.StatusServiceUnavailable, "CHANNEL_NOT_CONNECTED", "当前构建未启用 iLink 登录")
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Minute)
	loginSession := &ilinkSession{
		id: randomHex(12), status: "waiting", message: "等待扫码确认", cancel: cancel,
	}
	qrReady := make(chan struct{})
	go func() {
		err := h.ilinkLogin(ctx, func(scanURL, qrCode string) {
			loginSession.mu.Lock()
			loginSession.scanURL = scanURL
			loginSession.qrCode = qrCode
			loginSession.mu.Unlock()
			select {
			case <-qrReady:
			default:
				close(qrReady)
			}
		})
		loginSession.mu.Lock()
		if err != nil {
			loginSession.status = "failed"
			loginSession.message = "扫码登录失败：" + err.Error()
		} else {
			loginSession.status = "succeeded"
			loginSession.message = "登录成功，凭据已保存"
		}
		loginSession.mu.Unlock()
	}()

	h.ilinkMu.Lock()
	h.ilinkSessions[loginSession.id] = loginSession
	h.ilinkMu.Unlock()

	select {
	case <-qrReady:
	case <-time.After(15 * time.Second):
		cancel()
		writeError(w, http.StatusGatewayTimeout, "CHANNEL_NOT_CONNECTED", "获取二维码超时，请重试")
		return
	case <-r.Context().Done():
		cancel()
		return
	}

	loginSession.mu.Lock()
	defer loginSession.mu.Unlock()
	writeJSON(w, http.StatusOK, map[string]any{
		"session_id": loginSession.id,
		"status":     loginSession.status,
		"scan_url":   loginSession.scanURL,
		"qrcode":     loginSession.qrCode,
	})
}

// handleIlinkQR 由 Relay 本地渲染二维码 PNG。
//
// 二维码内容必须与微信官方页面一致：官方页面的 URL（scan_url），而不是原始
// qrcode token——直接编码 token 时微信扫码只会显示一串字符。
func (h *Handler) handleIlinkQR(w http.ResponseWriter, r *http.Request) {
	if _, ok := h.requireAuth(w, r); !ok {
		return
	}
	h.ilinkMu.Lock()
	session := h.ilinkSessions[r.PathValue("id")]
	h.ilinkMu.Unlock()
	if session == nil {
		writeError(w, http.StatusNotFound, "AUTH_SESSION_NOT_FOUND", "登录会话不存在或已过期")
		return
	}
	session.mu.Lock()
	code := ilinkQRContent(session.scanURL, session.qrCode)
	session.mu.Unlock()
	if code == "" {
		writeError(w, http.StatusNotFound, "CHANNEL_NOT_CONNECTED", "二维码尚未生成")
		return
	}
	png, err := qrcode.Encode(code, qrcode.Medium, 320)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "INTERNAL_ERROR", "生成二维码失败")
		return
	}
	w.Header().Set("Content-Type", "image/png")
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write(png)
}

// ilinkQRContent 返回二维码应编码的内容：优先官方页面 URL（scan_url）。
//
// 直接编码原始 qrcode token 时，微信扫码只会显示字符串而不会进入授权流程。
func ilinkQRContent(scanURL, qrCode string) string {
	if strings.TrimSpace(scanURL) != "" {
		return scanURL
	}
	return qrCode
}

// handleIlinkLoginStatus 返回扫码进度。
func (h *Handler) handleIlinkLoginStatus(w http.ResponseWriter, r *http.Request) {
	if _, ok := h.requireAuth(w, r); !ok {
		return
	}
	h.ilinkMu.Lock()
	session := h.ilinkSessions[r.PathValue("id")]
	h.ilinkMu.Unlock()
	if session == nil {
		writeError(w, http.StatusNotFound, "AUTH_SESSION_NOT_FOUND", "登录会话不存在或已过期")
		return
	}
	session.mu.Lock()
	defer session.mu.Unlock()
	writeJSON(w, http.StatusOK, map[string]any{
		"status":   session.status,
		"scan_url": session.scanURL,
		"qrcode":   session.qrCode,
		"message":  session.message,
	})
}

// handleSettings 返回当前有效配置（敏感值只返回是否已配置）。
func (h *Handler) handleSettings(w http.ResponseWriter, r *http.Request) {
	if _, ok := h.requireAuth(w, r); !ok {
		return
	}
	if h.manager == nil {
		writeError(w, http.StatusServiceUnavailable, "INTERNAL_ERROR", "热更新配置未初始化")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"values":     h.manager.Values(),
		"overridden": h.manager.OverriddenKeys(),
	})
}

// handleUpdateSettings 校验并保存运行配置；只接受白名单键。
func (h *Handler) handleUpdateSettings(w http.ResponseWriter, r *http.Request) {
	session, ok := h.requireAuth(w, r)
	if !ok {
		return
	}
	if !h.requireCSRF(w, r, session) {
		return
	}
	if h.manager == nil {
		writeError(w, http.StatusServiceUnavailable, "INTERNAL_ERROR", "热更新配置未初始化")
		return
	}
	var body struct {
		Values map[string]json.RawMessage `json:"values"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeError(w, http.StatusBadRequest, "INPUT_INVALID_TYPE", "请求体不是合法 JSON")
		return
	}
	if len(body.Values) == 0 {
		writeError(w, http.StatusBadRequest, "INPUT_MISSING_FIELD", "values 不能为空")
		return
	}
	updated, err := h.manager.Update(r.Context(), session.UserID, body.Values)
	if err != nil {
		writeError(w, http.StatusBadRequest, "INPUT_OUT_OF_RANGE", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"updated":    updated,
		"values":     h.manager.Values(),
		"overridden": h.manager.OverriddenKeys(),
	})
}

// handleLogout 需要登录 + CSRF，删除会话并清除 Cookie。
func (h *Handler) handleLogout(w http.ResponseWriter, r *http.Request) {
	session, ok := h.requireAuth(w, r)
	if !ok {
		return
	}
	if !h.requireCSRF(w, r, session) {
		return
	}
	token := cookieToken(r)
	if err := h.auth.Logout(r.Context(), token); err != nil {
		writeError(w, http.StatusInternalServerError, "INTERNAL_ERROR", "退出失败")
		return
	}
	http.SetCookie(w, &http.Cookie{
		Name:     adminauth.SessionCookieName,
		Value:    "",
		Path:     "/admin",
		MaxAge:   -1,
		HttpOnly: true,
		Secure:   h.auth.SecureCookies(),
		SameSite: http.SameSiteStrictMode,
	})
	h.audit(r.Context(), "admin.logout", "", remoteIP(r), session.DisplayName)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

// requireAuth 校验会话；失败返回 401 并写 JSON。
func (h *Handler) requireAuth(w http.ResponseWriter, r *http.Request) (store.AdminSession, bool) {
	session, err := h.currentSession(r)
	if err != nil {
		writeError(w, http.StatusUnauthorized, "AUTH_SESSION_NOT_FOUND", "请先登录")
		return store.AdminSession{}, false
	}
	return session, true
}

// requireCSRF 校验写操作 CSRF 头。
func (h *Handler) requireCSRF(w http.ResponseWriter, r *http.Request, session store.AdminSession) bool {
	if err := adminauth.CheckCSRF(session, r.Header.Get(adminauth.CSRFHeader)); err != nil {
		h.audit(r.Context(), "admin.csrf_rejected", "PERM_CONFIRMATION_REQUIRED", remoteIP(r), session.DisplayName)
		writeError(w, http.StatusForbidden, "PERM_CONFIRMATION_REQUIRED", "CSRF 校验失败，请刷新页面")
		return false
	}
	return true
}

func (h *Handler) currentSession(r *http.Request) (store.AdminSession, error) {
	return h.auth.Authenticate(r.Context(), cookieToken(r))
}

func cookieToken(r *http.Request) string {
	cookie, err := r.Cookie(adminauth.SessionCookieName)
	if err != nil {
		return ""
	}
	return cookie.Value
}

// remoteIP 提取来源 IP；不信任 X-Forwarded-For，避免伪造绕过登录限流。
func remoteIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

// audit 记录管理台安全事件（actor_type=admin）。
func (h *Handler) audit(ctx context.Context, eventType, errorCode, sourceIP, name string) {
	entry := store.AuditInput{
		ActorType: "admin",
		EventType: eventType,
		Result:    store.AuditResultSuccess,
	}
	if errorCode != "" {
		entry.Result = store.AuditResultDenied
		entry.ErrorCode = &errorCode
	}
	metadata, err := json.Marshal(map[string]string{
		"source_ip": sourceIP,
		"username":  name,
	})
	if err == nil {
		entry.MetadataJSON = string(metadata)
	}
	if err := h.store.AppendAudit(ctx, entry); err != nil {
		h.logger.Error("audit write failed", "event", "audit.write_failed", "error", err)
	}
}

// decodeJSON 解析请求体并拒绝未知字段。
func decodeJSON(r *http.Request, dst any) error {
	decoder := json.NewDecoder(io.LimitReader(r.Body, 64<<10))
	decoder.DisallowUnknownFields()
	return decoder.Decode(dst)
}

func writeJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
}

func writeError(w http.ResponseWriter, status int, code, message string) {
	writeJSON(w, status, map[string]any{
		"error": map[string]string{"code": code, "message": message},
	})
}

// randomHex 生成 n 字节随机十六进制串（供后续设置接口复用）。
func randomHex(n int) string {
	buffer := make([]byte, n)
	if _, err := rand.Read(buffer); err != nil {
		return hex.EncodeToString([]byte(time.Now().UTC().String()))
	}
	return hex.EncodeToString(buffer)
}

// truncateString 按字符截断（管理台偏好字段长度上限）。
func truncateString(value string, max int) string {
	runes := []rune(value)
	if len(runes) <= max {
		return value
	}
	return string(runes[:max])
}
