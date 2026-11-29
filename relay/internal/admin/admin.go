// Package admin 提供管理台的登录页与会话 API。
//
// 边界：本包只负责认证与页面外壳；配置热更新、iLink、WP 配对在后续迭代接入，
// 所有写接口必须复用这里提供的 requireAuth + CSRF 校验。
package admin

import (
	"context"
	"crypto/rand"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"strings"
	"time"

	"github.com/liseezn/wp-bot-assistant/relay/internal/adminauth"
	"github.com/liseezn/wp-bot-assistant/relay/internal/settings"
	"github.com/liseezn/wp-bot-assistant/relay/internal/store"
)

// Options 是管理台的依赖。
type Options struct {
	Store   *store.Store
	Auth    *adminauth.Service
	Manager *settings.Manager
	Logger  *slog.Logger
	Now     func() time.Time
}

// Handler 是 /admin 的处理器集合。
type Handler struct {
	store   *store.Store
	auth    *adminauth.Service
	manager *settings.Manager
	logger  *slog.Logger
	now     func() time.Time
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
	return &Handler{
		store: opts.Store, auth: opts.Auth, manager: opts.Manager,
		logger: opts.Logger, now: opts.Now,
	}, nil
}

//go:embed admin_page.html
var adminPage string

// Handler 返回挂载在 /admin 下的处理器。
func (h *Handler) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /admin", h.handlePage)
	mux.HandleFunc("GET /admin/api/session", h.handleSession)
	mux.HandleFunc("POST /admin/api/login", h.handleLogin)
	mux.HandleFunc("POST /admin/api/logout", h.handleLogout)
	mux.HandleFunc("GET /admin/api/settings", h.handleSettings)
	mux.HandleFunc("PUT /admin/api/settings", h.handleUpdateSettings)
	return mux
}

func (h *Handler) handlePage(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Security-Policy",
		"default-src 'none'; style-src 'unsafe-inline'; script-src 'unsafe-inline'; img-src https: data:; "+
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
