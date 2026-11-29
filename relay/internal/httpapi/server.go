// Package httpapi 提供 Relay 的运维 HTTP 端点：/healthz、/readyz、/metrics。
//
// 端点语义严格区分（docs/observability.md 第 7 节），不得互相替代：
//   - /healthz：只判断进程存活与 HTTP 可响应，不查数据库、不访问外部系统；
//   - /readyz：依赖就绪（database、migrations、config），任一失败返回 503；
//   - /metrics：仅在 METRICS_ENABLED=true 时注册路由，关闭时该路径返回 404。
//
// 所有响应都带 X-Request-Id：合法入站 ID 原样回显，否则服务端生成 req_ + 随机十六进制。
package httpapi

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"regexp"
	"strings"
	"sync/atomic"
	"time"

	"github.com/liseezn/wp-bot-assistant/relay/internal/config"
	"github.com/liseezn/wp-bot-assistant/relay/internal/store"
)

// 请求 ID 约定（docs/observability.md 2.2 与 API 参考的请求头约定）。
const (
	// RequestIDHeader 是响应头：回显或新生成的链路 ID，供日志串联。
	RequestIDHeader = "X-Request-Id"
	// InboundRequestIDHeader 是调用方可选传入的链路 ID。
	InboundRequestIDHeader = "X-WPBot-Request-Id"

	requestIDPrefix      = "req_"
	requestIDRandomBytes = 16
)

// readyCheckTimeout 是就绪检查总预算（docs/observability.md 7.2 建议 3 秒）。
const readyCheckTimeout = 3 * time.Second

// 顶层 error_code（取值见 docs/error-codes.md 第 9 节）。
const (
	codeDBBusy           = "INTERNAL_DB_BUSY"
	codeMigrationPending = "INTERNAL_DB_MIGRATION_PENDING"
	codeConfigInvalid    = "CFG_INVALID"
)

// eventReadinessFailed 遵循 docs/observability.md 4.1 的 <domain>.<action> 形式。
const eventReadinessFailed = "server.readiness_failed"

// requestIDPattern 约束入站请求 ID：1-64 个字符，只允许 [A-Za-z0-9._:-]。
// 不合法的值一律丢弃并重新生成，避免把任意客户端输入写进日志与响应头。
var requestIDPattern = regexp.MustCompile(`^[A-Za-z0-9._:-]{1,64}$`)

// BuildInfo 是构建信息，由 main 通过 -ldflags -X 注入。
type BuildInfo struct {
	Version   string
	Commit    string
	BuildTime string
}

// VersionString 返回「版本+短 commit」形式，用于日志、/readyz 与指标标签。
func (b BuildInfo) VersionString() string {
	version := b.Version
	if version == "" {
		version = "unknown"
	}
	if b.Commit != "" {
		return version + "+" + b.Commit
	}
	return version
}

// newHandler 组装运维端点。
//
// store 必须已完成迁移校验（serve 在启动前检查并拒绝在迁移未最新时启动），
// 本包只做只读检查，不执行迁移、不访问 WordPress、不调用模型。
// inbound 非空且处于 dev 环境、只监听环回时，额外注册本地联调端点（见 dev.go）。
func newHandler(
	st *store.Store,
	cfg config.Config,
	logger *slog.Logger,
	build BuildInfo,
	inbound InboundHandler,
	extra []Route,
) http.Handler {
	if logger == nil {
		logger = slog.New(slog.NewTextHandler(io.Discard, nil))
	}

	s := &server{store: st, cfg: cfg, logger: logger, build: build, inbound: inbound}
	// 进程能走到这里，说明配置已通过启动校验、迁移已是最新；就绪状态随后由 /readyz 刷新。
	s.ready.Store(true)

	mux := http.NewServeMux()
	// 使用带方法的模式：非 GET/HEAD 请求由 ServeMux 返回 405，不需要自行判断。
	mux.HandleFunc("GET /healthz", s.handleHealthz)
	mux.HandleFunc("GET /readyz", s.handleReadyz)
	if cfg.MetricsEnabled {
		mux.HandleFunc("GET /metrics", s.handleMetrics)
	}
	for _, route := range extra {
		if route.Pattern == "" || route.Handler == nil {
			continue
		}
		mux.Handle(route.Pattern, route.Handler)
	}
	if inbound != nil && cfg.AppEnv == config.EnvDev && isLoopbackListen(cfg.HTTPListenAddr) {
		mux.HandleFunc("POST /dev/message", s.handleDevMessage)
		logger.Warn("dev inbound endpoint enabled",
			"event", "server.dev_endpoint_enabled",
			"path", "/dev/message",
			"reason", "APP_ENV=dev and loopback listen address",
		)
	}

	return withRequestID(mux)
}

type server struct {
	store   *store.Store
	cfg     config.Config
	logger  *slog.Logger
	build   BuildInfo
	inbound InboundHandler
	// ready 缓存最近一次 /readyz 的结果，供 /metrics 读取。
	// 抓取与就绪采样解耦，避免探针频率放大数据库压力（docs/observability.md 7.3）。
	ready atomic.Bool
}

// --- 请求 ID ---------------------------------------------------------------

type requestIDContextKey struct{}

func withRequestID(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		id := resolveRequestID(r.Header.Get(InboundRequestIDHeader))
		w.Header().Set(RequestIDHeader, id)
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), requestIDContextKey{}, id)))
	})
}

// resolveRequestID 回显合法的入站 ID，否则生成新 ID。
func resolveRequestID(inbound string) string {
	if requestIDPattern.MatchString(inbound) {
		return inbound
	}
	return newRequestID()
}

func newRequestID() string {
	buf := make([]byte, requestIDRandomBytes)
	if _, err := rand.Read(buf); err != nil {
		// Go 1.24 起 crypto/rand.Read 内部失败会直接 panic，这里是防御性兜底：
		// 仍然返回十六进制形态，绝不退化为可预测的递增 ID。
		return requestIDPrefix + fmt.Sprintf("%016x", time.Now().UTC().UnixNano())
	}
	return requestIDPrefix + hex.EncodeToString(buf)
}

func requestIDFromContext(ctx context.Context) string {
	id, _ := ctx.Value(requestIDContextKey{}).(string)
	return id
}

// --- 存活探针 ---------------------------------------------------------------

func (s *server) handleHealthz(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	_, _ = io.WriteString(w, "ok")
}

// --- 就绪探针 ---------------------------------------------------------------

type readyzChecks struct {
	Database   bool `json:"database"`
	Migrations bool `json:"migrations"`
	Config     bool `json:"config"`
}

type readyzResponse struct {
	Status  string       `json:"status"`
	Checks  readyzChecks `json:"checks"`
	Version string       `json:"version"`
	// ErrorCode 仅在未就绪时出现，取值来自错误码目录；内部细节只进日志。
	ErrorCode string `json:"error_code,omitempty"`
}

func (s *server) handleReadyz(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), readyCheckTimeout)
	defer cancel()

	// config：对已加载配置做运行期复核，不重新读取环境变量。
	configErr := s.cfg.Validate()

	var databaseErr, migrationErr error
	if s.store == nil {
		databaseErr = errors.New("store is not configured")
		migrationErr = databaseErr
	} else {
		databaseErr = s.store.CheckWritable(ctx)
		applied, expected, err := s.store.SchemaVersion(ctx)
		switch {
		case err != nil:
			migrationErr = err
		case applied != expected:
			migrationErr = fmt.Errorf("schema_version=%d expected=%d", applied, expected)
		}
	}

	resp := readyzResponse{
		Version: s.build.VersionString(),
		Checks: readyzChecks{
			Database:   databaseErr == nil,
			Migrations: migrationErr == nil,
			Config:     configErr == nil,
		},
	}

	ready := resp.Checks.Database && resp.Checks.Migrations && resp.Checks.Config
	s.ready.Store(ready)

	if ready {
		resp.Status = "ready"
		writeJSON(w, http.StatusOK, resp)
		return
	}

	resp.Status = "not_ready"
	resp.ErrorCode = readinessErrorCode(resp.Checks)
	// 失败原因只写日志与 error_code，响应体不回显内部细节（路径、SQL、异常文本）。
	s.logger.WarnContext(ctx, "readiness check failed",
		"event", eventReadinessFailed,
		"request_id", requestIDFromContext(r.Context()),
		"error_code", resp.ErrorCode,
		"outcome", "failed",
		"details", firstErrorText(databaseErr, migrationErr, configErr),
	)
	writeJSON(w, http.StatusServiceUnavailable, resp)
}

// readinessErrorCode 把失败项映射为错误码目录中的稳定码，优先级同检查顺序。
func readinessErrorCode(checks readyzChecks) string {
	switch {
	case !checks.Database:
		return codeDBBusy
	case !checks.Migrations:
		return codeMigrationPending
	default:
		return codeConfigInvalid
	}
}

// firstErrorText 返回首个失败原因，按 maxLogFieldBytes 截断（docs/observability.md 3.2 R5）。
func firstErrorText(errs ...error) string {
	for _, err := range errs {
		if err == nil {
			continue
		}
		text := err.Error()
		const maxLogFieldBytes = 512
		if len(text) > maxLogFieldBytes {
			text = text[:maxLogFieldBytes] + " [truncated]"
		}
		return text
	}
	return "unknown failure"
}

// --- 指标 -------------------------------------------------------------------

func (s *server) handleMetrics(w http.ResponseWriter, _ *http.Request) {
	ready := 0
	if s.ready.Load() {
		ready = 1
	}

	var body strings.Builder
	body.WriteString("# HELP wpbot_up 1 if the relay process is up and serving HTTP.\n")
	body.WriteString("# TYPE wpbot_up gauge\n")
	body.WriteString("wpbot_up 1\n")
	body.WriteString("# HELP wpbot_ready 1 if the last readiness check passed, 0 otherwise.\n")
	body.WriteString("# TYPE wpbot_ready gauge\n")
	fmt.Fprintf(&body, "wpbot_ready %d\n", ready)
	body.WriteString("# HELP wpbot_build_info Build information of the running relay.\n")
	body.WriteString("# TYPE wpbot_build_info gauge\n")
	fmt.Fprintf(&body, "wpbot_build_info{version=\"%s\"} 1\n", escapeLabelValue(s.build.VersionString()))

	w.Header().Set("Content-Type", "text/plain; version=0.0.4; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
	_, _ = io.WriteString(w, body.String())
}

// escapeLabelValue 转义 Prometheus 标签值中的反斜杠、双引号与换行。
func escapeLabelValue(value string) string {
	return strings.NewReplacer(`\`, `\\`, `"`, `\"`, "\n", `\n`).Replace(value)
}

func writeJSON(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	// 状态码已发出后无法再改；响应结构全部是可编码的基本类型，编码失败只可能是
	// 极端情况（如磁盘/管道断开），由调用方的连接错误体现。
	_ = json.NewEncoder(w).Encode(body)
}
