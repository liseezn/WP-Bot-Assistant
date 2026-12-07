// Package setup 提供首次安装的 Web 向导：创建管理员、注册站点、登录 iLink 与生成绑定码。
//
// 安全边界（docs/deployment.md）：
//   - 只有存在一次性安装令牌文件时启用；全部写操作要求 X-Setup-Token；
//   - 已完成安装（令牌文件删除）后 API 返回 410，页面只显示完成状态；
//   - 向导只监听 Relay 的管理端口（默认环回），不要暴露到公网；
//   - 令牌与凭据只写入 0600 文件，不写日志、不回显。
package setup

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/liseezn/wp-bot-assistant/relay/internal/adminauth"
	"github.com/liseezn/wp-bot-assistant/relay/internal/bindingcode"
	"github.com/liseezn/wp-bot-assistant/relay/internal/channel"
	"github.com/liseezn/wp-bot-assistant/relay/internal/config"
	"github.com/liseezn/wp-bot-assistant/relay/internal/relay"
	"github.com/liseezn/wp-bot-assistant/relay/internal/secret"
	"github.com/liseezn/wp-bot-assistant/relay/internal/store"
	qrcode "github.com/skip2/go-qrcode"
)

// 安装向导默认路径。
const (
	// DefaultTokenFile 是一次性安装令牌文件（0600）；存在时启用向导。
	DefaultTokenFile = "/data/setup-token"
	// DefaultIlinkCredentialFile 是扫码登录后写入的 iLink 凭据文件。
	DefaultIlinkCredentialFile = "/data/ilink/token.json"

	setupTokenBytes     = 24
	loginSessionTimeout = 8 * time.Minute
	qrWaitTimeout       = 15 * time.Second
)

// LoginFunc 执行一次扫码登录：拿到二维码后调用 onQR，再阻塞到确认或失败。
type LoginFunc func(ctx context.Context, onQR func(scanURL, qrCode string)) error

// Options 是安装向导的依赖。
type Options struct {
	Store  *store.Store
	Cipher *secret.Cipher
	Config config.Config
	Logger *slog.Logger

	// TokenFile 为空时使用 DefaultTokenFile。
	TokenFile string
	// IlinkCredentialFile 为空时使用 DefaultIlinkCredentialFile。
	IlinkCredentialFile string
	// ClientFactory 可注入假站点客户端（测试用）；为空时使用生产实现。
	ClientFactory relay.ClientFactory
	// Login 可注入假的 iLink 登录（测试用）；为空时使用真实扫码登录。
	Login LoginFunc
	// SaveAI 保存 AI 运行配置（由 main 注入 settings.Manager）；为空时接口返回 NOT_ENABLED。
	SaveAI SaveAIFunc
	// Now 可注入时钟（测试用）。
	Now func() time.Time
}

// Server 是安装向导的 HTTP 处理器集合。
// SaveAIFunc 保存 AI 配置（provider/base_url/api_key/model）。
type SaveAIFunc func(ctx context.Context, provider, baseURL, apiKey, model string) error

type Server struct {
	store               *store.Store
	cipher              *secret.Cipher
	cfg                 config.Config
	logger              *slog.Logger
	tokenFile           string
	ilinkCredentialFile string
	clientFactory       relay.ClientFactory
	login               LoginFunc
	saveAI              SaveAIFunc
	now                 func() time.Time

	mu       sync.Mutex
	token    string
	enabled  bool
	sessions map[string]*loginSession
	closed   bool
}

type loginSession struct {
	id      string
	mu      sync.Mutex
	status  string // waiting / succeeded / failed
	scanURL string
	qrCode  string
	message string
	cancel  context.CancelFunc
}

// New 读取一次性令牌并构造向导；令牌文件不存在时返回「已禁用」的实例（不报错）。
func New(opts Options) (*Server, error) {
	if opts.Store == nil || opts.Cipher == nil {
		return nil, errors.New("setup: store and cipher are required")
	}
	if opts.Logger == nil {
		opts.Logger = slog.Default()
	}
	if opts.Now == nil {
		opts.Now = time.Now
	}
	if opts.TokenFile == "" {
		opts.TokenFile = DefaultTokenFile
	}
	if opts.IlinkCredentialFile == "" {
		opts.IlinkCredentialFile = DefaultIlinkCredentialFile
	}
	if opts.Login == nil {
		opts.Login = defaultLogin(opts.IlinkCredentialFile)
	}

	server := &Server{
		store:               opts.Store,
		cipher:              opts.Cipher,
		cfg:                 opts.Config,
		logger:              opts.Logger,
		tokenFile:           opts.TokenFile,
		ilinkCredentialFile: opts.IlinkCredentialFile,
		clientFactory:       opts.ClientFactory,
		login:               opts.Login,
		saveAI:              opts.SaveAI,
		now:                 opts.Now,
		sessions:            make(map[string]*loginSession),
	}

	data, err := os.ReadFile(opts.TokenFile)
	if errors.Is(err, os.ErrNotExist) {
		return server, nil
	}
	if err != nil {
		return nil, fmt.Errorf("setup: read token file: %w", err)
	}
	server.token = strings.TrimSpace(string(data))
	server.enabled = server.token != ""
	return server, nil
}

// Enabled 报告向导当前是否可用（安装令牌存在）。
func (s *Server) Enabled() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.enabled && !s.closed
}

// Close 取消进行中的扫码登录；由 serve 在关闭时调用。
func (s *Server) Close() {
	s.mu.Lock()
	s.closed = true
	sessions := make([]*loginSession, 0, len(s.sessions))
	for _, session := range s.sessions {
		sessions = append(sessions, session)
	}
	s.sessions = make(map[string]*loginSession)
	s.mu.Unlock()
	for _, session := range sessions {
		session.cancel()
	}
}

// EnsureTokenFile 在首次安装时生成一次性令牌文件（0600）。
//
// 已有用户或文件已存在时不做任何事；返回 true 表示本次新建了令牌。
func EnsureTokenFile(path string, now func() time.Time) (bool, error) {
	if path == "" {
		path = DefaultTokenFile
	}
	if _, err := os.Stat(path); err == nil {
		return false, nil
	} else if !errors.Is(err, os.ErrNotExist) {
		return false, fmt.Errorf("setup: stat token file: %w", err)
	}
	buffer := make([]byte, setupTokenBytes)
	if _, err := rand.Read(buffer); err != nil {
		return false, fmt.Errorf("setup: generate setup token: %w", err)
	}
	token := hex.EncodeToString(buffer)
	if err := os.MkdirAll(directoryOf(path), 0o700); err != nil {
		return false, fmt.Errorf("setup: create token directory: %w", err)
	}
	if err := os.WriteFile(path, []byte(token+"\n"), 0o600); err != nil {
		return false, fmt.Errorf("setup: write token file: %w", err)
	}
	return true, nil
}

func directoryOf(path string) string {
	index := strings.LastIndex(path, "/")
	if index <= 0 {
		return "."
	}
	return path[:index]
}

//go:embed setup_page.html
var setupPage string

// Handler 返回挂载在 /setup 下的处理器。
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /setup", s.handlePage)
	mux.HandleFunc("GET /setup/api/status", s.handleStatus)
	mux.HandleFunc("POST /setup/api/admin", s.handleAdmin)
	mux.HandleFunc("POST /setup/api/site", s.handleSite)
	mux.HandleFunc("POST /setup/api/binding-code", s.handleBindingCode)
	mux.HandleFunc("POST /setup/api/ilink/login", s.handleIlinkLogin)
	mux.HandleFunc("GET /setup/api/ilink/login/{id}", s.handleIlinkLoginStatus)
	mux.HandleFunc("GET /setup/api/ilink/qr/{id}", s.handleIlinkQR)
	mux.HandleFunc("POST /setup/api/complete", s.handleComplete)
	mux.HandleFunc("POST /setup/api/check", s.handleSelfCheck)
	mux.HandleFunc("POST /setup/api/ai", s.handleAIConfig)
	return mux
}

func (s *Server) handlePage(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Security-Policy",
		"default-src 'none'; style-src 'unsafe-inline'; script-src 'unsafe-inline'; img-src 'self' https: data:; connect-src 'self'; frame-ancestors 'none'")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("X-Frame-Options", "DENY")
	w.Header().Set("Referrer-Policy", "no-referrer")
	_, _ = io.WriteString(w, setupPage)
}

func (s *Server) handleStatus(w http.ResponseWriter, r *http.Request) {
	users, err := s.countUsers(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, "INTERNAL_ERROR", "读取用户数失败")
		return
	}
	sites, err := s.countSites(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, "INTERNAL_ERROR", "读取站点数失败")
		return
	}
	credential := false
	if info, err := os.Stat(s.ilinkCredentialFile); err == nil && info.Mode().IsRegular() {
		credential = true
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"enabled":          s.Enabled(),
		"users":            users,
		"sites":            sites,
		"ilink_credential": credential,
	})
}

// requireToken 校验安装令牌；未启用返回 410，令牌错误返回 401。
func (s *Server) requireToken(w http.ResponseWriter, r *http.Request) bool {
	s.mu.Lock()
	enabled, token, closed := s.enabled, s.token, s.closed
	s.mu.Unlock()
	if !enabled || closed {
		writeError(w, http.StatusGone, "SETUP_COMPLETED", "安装已完成，向导不再可用；请使用 CLI 管理")
		return false
	}
	provided := r.Header.Get("X-Setup-Token")
	if subtle.ConstantTimeCompare([]byte(provided), []byte(token)) != 1 {
		writeError(w, http.StatusUnauthorized, "SETUP_TOKEN_INVALID", "安装令牌不正确")
		return false
	}
	return true
}

func (s *Server) handleAdmin(w http.ResponseWriter, r *http.Request) {
	if !s.requireToken(w, r) {
		return
	}
	var body struct {
		Name     string `json:"name"`
		Password string `json:"password"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeError(w, http.StatusBadRequest, "INPUT_INVALID_TYPE", "请求体不是合法 JSON")
		return
	}
	name := strings.TrimSpace(body.Name)
	if name == "" {
		writeError(w, http.StatusBadRequest, "INPUT_MISSING_FIELD", "显示名不能为空")
		return
	}
	if len(body.Password) < adminauth.MinPasswordLength {
		writeError(w, http.StatusBadRequest, "INPUT_OUT_OF_RANGE",
			"管理口令至少 12 位（用于 /admin 登录）")
		return
	}
	users, err := s.countUsers(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, "INTERNAL_ERROR", "读取用户数失败")
		return
	}
	if users > 0 {
		writeError(w, http.StatusConflict, "SETUP_ALREADY_INITIALIZED", "管理员已存在，请直接使用")
		return
	}
	hash, salt, iterations, err := adminauth.HashPassword(body.Password)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "INTERNAL_ERROR", "生成管理口令失败")
		return
	}
	user, err := s.store.CreateUser(r.Context(), name)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "INTERNAL_ERROR", "创建管理员失败")
		return
	}
	if err := s.store.SaveAdminCredential(r.Context(), store.AdminCredential{
		UserID: user.ID, PasswordHash: hash, Salt: salt, Iterations: iterations,
	}); err != nil {
		writeError(w, http.StatusInternalServerError, "INTERNAL_ERROR", "保存管理口令失败")
		return
	}
	s.audit(r.Context(), "admin.user_created", nil,
		fmt.Sprintf(`{"source":"setup","user_id":%d}`, user.ID))
	writeJSON(w, http.StatusOK, map[string]any{"user_id": user.ID, "name": user.DisplayName})
}

func (s *Server) handleSite(w http.ResponseWriter, r *http.Request) {
	if !s.requireToken(w, r) {
		return
	}
	var body struct {
		URL         string `json:"url"`
		Name        string `json:"name"`
		Username    string `json:"username"`
		AppPassword string `json:"app_password"`
		UserID      int64  `json:"user_id"`
		Role        string `json:"role"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeError(w, http.StatusBadRequest, "INPUT_INVALID_TYPE", "请求体不是合法 JSON")
		return
	}
	if body.Role == "" {
		body.Role = store.RoleOwner
	}
	site, err := relay.RegisterSite(r.Context(), s.store, s.cipher, s.cfg, s.logger, s.clientFactory,
		relay.RegisterSiteInput{
			BaseURL: body.URL, Name: body.Name, Username: body.Username,
			AppPassword: body.AppPassword, UserID: body.UserID, Role: body.Role, Source: "setup",
		})
	if err != nil {
		writeProvisionError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"site_id": site.ID, "name": site.Name, "url": site.URL, "role": body.Role,
	})
}

func (s *Server) handleBindingCode(w http.ResponseWriter, r *http.Request) {
	if !s.requireToken(w, r) {
		return
	}
	var body struct {
		UserID int64 `json:"user_id"`
		TTL    int   `json:"ttl_seconds"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeError(w, http.StatusBadRequest, "INPUT_INVALID_TYPE", "请求体不是合法 JSON")
		return
	}
	if body.UserID <= 0 {
		writeError(w, http.StatusBadRequest, "INPUT_MISSING_FIELD", "user_id 必填")
		return
	}
	if body.TTL < 60 || body.TTL > 3600 {
		body.TTL = 600
	}
	user, err := s.store.GetUser(r.Context(), body.UserID)
	if err != nil {
		writeError(w, http.StatusNotFound, "AUTH_PRINCIPAL_UNBOUND", "用户不存在")
		return
	}
	raw, err := bindingcode.Generate()
	if err != nil {
		writeError(w, http.StatusInternalServerError, "INTERNAL_ERROR", "生成绑定码失败")
		return
	}
	expiresAt := store.FormatTimestamp(s.now().Add(time.Duration(body.TTL) * time.Second))
	record, err := s.store.CreateBindingCode(r.Context(), store.CreateBindingCodeInput{
		UserID: user.ID, CodeHash: bindingcode.Hash(raw), CreatedBy: "setup", ExpiresAt: expiresAt,
	})
	if err != nil {
		writeError(w, http.StatusInternalServerError, "INTERNAL_ERROR", "保存绑定码失败")
		return
	}
	s.audit(r.Context(), "binding.code_created", nil,
		fmt.Sprintf(`{"source":"setup","binding_code_id":%d,"user_id":%d,"expires_at":%q}`,
			record.ID, user.ID, expiresAt))
	writeJSON(w, http.StatusOK, map[string]any{
		"binding_code": bindingcode.Format(raw),
		"user_id":      user.ID,
		"expires_at":   expiresAt,
		"ttl_seconds":  body.TTL,
	})
}

func (s *Server) handleIlinkLogin(w http.ResponseWriter, r *http.Request) {
	if !s.requireToken(w, r) {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), loginSessionTimeout)
	session := &loginSession{
		id:      randomHex(12),
		status:  "waiting",
		message: "等待扫码确认",
		cancel:  cancel,
	}
	qrReady := make(chan struct{})
	go func() {
		err := s.login(ctx, func(scanURL, qrCode string) {
			session.mu.Lock()
			session.scanURL = scanURL
			session.qrCode = qrCode
			session.mu.Unlock()
			select {
			case <-qrReady:
			default:
				close(qrReady)
			}
		})
		session.mu.Lock()
		if err != nil {
			session.status = "failed"
			session.message = "扫码登录失败：" + err.Error()
		} else {
			session.status = "succeeded"
			session.message = "登录成功，凭据已保存"
		}
		session.mu.Unlock()
	}()

	s.mu.Lock()
	if s.sessions == nil {
		s.sessions = make(map[string]*loginSession)
	}
	s.sessions[session.id] = session
	s.mu.Unlock()

	select {
	case <-qrReady:
	case <-time.After(qrWaitTimeout):
		writeError(w, http.StatusGatewayTimeout, "CHANNEL_NOT_CONNECTED", "获取二维码超时，请重试")
		return
	case <-r.Context().Done():
		return
	}

	session.mu.Lock()
	defer session.mu.Unlock()
	writeJSON(w, http.StatusOK, map[string]any{
		"session_id": session.id,
		"status":     session.status,
		"scan_url":   session.scanURL,
		"qrcode":     session.qrCode,
	})
}

// handleIlinkQR 由 Relay 本地渲染二维码 PNG。
//
// 二维码内容使用官方页面 URL（scan_url），而不是原始 qrcode token：
// 编码 token 时微信扫码只会显示一串字符。
func (s *Server) handleIlinkQR(w http.ResponseWriter, r *http.Request) {
	if !s.requireToken(w, r) {
		return
	}
	s.mu.Lock()
	session := s.sessions[r.PathValue("id")]
	s.mu.Unlock()
	if session == nil {
		writeError(w, http.StatusNotFound, "AUTH_SESSION_NOT_FOUND", "登录会话不存在或已过期")
		return
	}
	session.mu.Lock()
	code := session.scanURL
	if code == "" {
		code = session.qrCode
	}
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

func (s *Server) handleIlinkLoginStatus(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	session := s.sessions[r.PathValue("id")]
	s.mu.Unlock()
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

func (s *Server) handleComplete(w http.ResponseWriter, r *http.Request) {
	if !s.requireToken(w, r) {
		return
	}
	users, err := s.countUsers(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, "INTERNAL_ERROR", "读取用户数失败")
		return
	}
	if users == 0 {
		writeError(w, http.StatusBadRequest, "INPUT_MISSING_FIELD", "请先创建管理员")
		return
	}
	if err := os.Remove(s.tokenFile); err != nil && !errors.Is(err, os.ErrNotExist) {
		writeError(w, http.StatusInternalServerError, "INTERNAL_ERROR", "关闭安装向导失败")
		return
	}
	s.mu.Lock()
	s.enabled = false
	s.token = ""
	s.mu.Unlock()
	s.audit(r.Context(), "setup.completed", nil, `{"source":"setup"}`)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

// countUsers 返回用户总数（只读查询，不经过仓储复用）。
func (s *Server) countUsers(ctx context.Context) (int, error) {
	var count int
	err := s.store.DB().QueryRowContext(ctx, `SELECT COUNT(*) FROM users`).Scan(&count)
	return count, err
}

func (s *Server) countSites(ctx context.Context) (int, error) {
	var count int
	err := s.store.DB().QueryRowContext(ctx, `SELECT COUNT(*) FROM sites`).Scan(&count)
	return count, err
}

// audit 记录安装向导的管理动作（actor_type=admin）。
func (s *Server) audit(ctx context.Context, eventType string, siteID *int64, metadata string) {
	if err := s.store.AppendAudit(ctx, store.AuditInput{
		ActorType:    "admin",
		SiteID:       siteID,
		EventType:    eventType,
		Result:       store.AuditResultSuccess,
		MetadataJSON: metadata,
	}); err != nil {
		s.logger.Error("audit write failed", "event", "audit.write_failed", "error", err)
	}
}

// defaultLogin 使用真实 iLink SDK 扫码登录并保存 0600 凭据。
func defaultLogin(credentialFile string) LoginFunc {
	return func(ctx context.Context, onQR func(scanURL, qrCode string)) error {
		return channel.LoginAndSave(ctx, credentialFile, onQR)
	}
}

// decodeJSON 解析请求体，拒绝空体与未知字段。
func decodeJSON(r *http.Request, dst any) error {
	decoder := json.NewDecoder(io.LimitReader(r.Body, 1<<20))
	decoder.DisallowUnknownFields()
	return decoder.Decode(dst)
}

// writeProvisionError 把站点注册错误映射为 HTTP 状态与稳定错误码。
func writeProvisionError(w http.ResponseWriter, err error) {
	var provision *relay.ProvisionError
	if !errors.As(err, &provision) {
		writeError(w, http.StatusInternalServerError, "INTERNAL_ERROR", "注册站点失败")
		return
	}
	status := http.StatusBadRequest
	switch {
	case strings.HasPrefix(provision.Code, "INPUT_"):
		status = http.StatusBadRequest
	case provision.Code == "SITE_SSRF_BLOCKED" || strings.HasPrefix(provision.Code, "PERM_"):
		status = http.StatusForbidden
	case provision.Code == "SITE_CREDENTIALS_INVALID":
		status = http.StatusUnauthorized
	case strings.HasPrefix(provision.Code, "SITE_"):
		status = http.StatusBadGateway
	}
	message := provision.Err
	if message == nil {
		message = errors.New(provision.Code)
	}
	writeError(w, status, provision.Code, message.Error())
}

// writeJSON 返回 JSON 响应。
func writeJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
}

// writeError 返回统一错误结构。
func writeError(w http.ResponseWriter, status int, code, message string) {
	writeJSON(w, status, map[string]any{
		"error": map[string]string{"code": code, "message": message},
	})
}

// randomHex 生成指定字节数的十六进制随机串。
func randomHex(size int) string {
	buffer := make([]byte, size)
	if _, err := rand.Read(buffer); err != nil {
		return fmt.Sprintf("%d", time.Now().UnixNano())
	}
	return hex.EncodeToString(buffer)
}

// setupCheck 是一项自检结果。
type setupCheck struct {
	Name   string `json:"name"`
	OK     bool   `json:"ok"`
	Detail string `json:"detail"`
}

// handleSelfCheck 运行配置自检（不写任何配置）：微信凭据、管理员、站点连通性、AI 配置。
func (s *Server) handleSelfCheck(w http.ResponseWriter, r *http.Request) {
	if !s.requireToken(w, r) {
		return
	}
	ctx := r.Context()
	checks := make([]setupCheck, 0, 4)

	// 1) 微信 iLink 凭据是否已保存。
	if _, err := os.Stat(s.ilinkCredentialFile); err == nil {
		checks = append(checks, setupCheck{Name: "微信连接", OK: true, Detail: "凭据已保存"})
	} else {
		checks = append(checks, setupCheck{Name: "微信连接", OK: false, Detail: "尚未扫码登录"})
	}

	// 2) 管理员口令是否已设置（存在任一已设口令的账号即视为完成）。
	hasAdmin := false
	if users, err := s.store.ListUsers(ctx, 50); err == nil {
		for _, user := range users {
			if _, credErr := s.store.GetAdminCredentialByUserID(ctx, user.ID); credErr == nil {
				hasAdmin = true
				break
			}
		}
	}
	checks = append(checks, setupCheck{Name: "管理员", OK: hasAdmin,
		Detail: map[bool]string{true: "口令已设置", false: "尚未设置管理员口令"}[hasAdmin]})

	// 3) 站点连通性（最多检查 3 个站点）。
	sites, listErr := s.store.ListSites(ctx, 50)
	if listErr != nil {
		checks = append(checks, setupCheck{Name: "WordPress 站点", OK: false, Detail: "读取站点失败：" + listErr.Error()})
	} else if len(sites) == 0 {
		checks = append(checks, setupCheck{Name: "WordPress 站点", OK: false, Detail: "还没有接入站点"})
	} else {
		limit := len(sites)
		if limit > 3 {
			limit = 3
		}
		for _, site := range sites[:limit] {
			result, err := relay.CheckSite(ctx, s.store, s.cipher, s.cfg, s.logger, s.clientFactory, site)
			if err != nil {
				checks = append(checks, setupCheck{Name: "站点 " + site.Name, OK: false, Detail: err.Error()})
				continue
			}
			checks = append(checks, setupCheck{Name: "站点 " + site.Name, OK: result.Status == store.SiteStatusActive,
				Detail: "状态 " + result.Status + "，插件 " + result.PluginVersion})
		}
	}

	// 4) AI 配置是否完整（来自环境变量；管理台改过以运行配置为准）。
	aiOK := s.cfg.AIEnabled && s.cfg.AIProvider != "" && s.cfg.AIModel != ""
	aiDetail := "已启用（" + s.cfg.AIModel + "）"
	if !aiOK {
		aiDetail = "未启用或缺少模型配置（可在管理台「系统设置」补充）"
	}
	checks = append(checks, setupCheck{Name: "AI", OK: aiOK, Detail: aiDetail})

	writeJSON(w, http.StatusOK, map[string]any{"checks": checks, "ok": allChecksOK(checks)})
}

// allChecksOK 判断是否全部自检通过。
func allChecksOK(checks []setupCheck) bool {
	for _, check := range checks {
		if !check.OK {
			return false
		}
	}
	return true
}

// handleAIConfig 保存 AI 配置（不返回密钥本身）。
func (s *Server) handleAIConfig(w http.ResponseWriter, r *http.Request) {
	if !s.requireToken(w, r) {
		return
	}
	if s.saveAI == nil {
		writeError(w, http.StatusServiceUnavailable, "CFG_NOT_ENABLED", "当前进程未启用运行配置保存")
		return
	}
	var body struct {
		Provider string `json:"provider"`
		BaseURL  string `json:"base_url"`
		APIKey   string `json:"api_key"`
		Model    string `json:"model"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeError(w, http.StatusBadRequest, "INPUT_INVALID_TYPE", "请求体不是合法 JSON")
		return
	}
	provider := strings.TrimSpace(body.Provider)
	model := strings.TrimSpace(body.Model)
	if provider == "" || model == "" {
		writeError(w, http.StatusBadRequest, "INPUT_MISSING_FIELD", "provider 与 model 必填")
		return
	}
	if err := s.saveAI(r.Context(), provider, strings.TrimSpace(body.BaseURL), strings.TrimSpace(body.APIKey), model); err != nil {
		writeError(w, http.StatusInternalServerError, "INTERNAL_ERROR", "保存 AI 配置失败："+err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "provider": provider, "model": model})
}

// ConfigureSaveAIForTest 仅用于测试注入保存回调。
func (s *Server) ConfigureSaveAIForTest(save SaveAIFunc) error {
	if s.token == "" && !s.enabled {
		return errors.New("setup: not enabled")
	}
	s.saveAI = save
	return nil
}
