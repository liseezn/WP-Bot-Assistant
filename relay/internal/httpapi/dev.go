package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"strings"
	"unicode/utf8"

	"github.com/liseezn/wp-bot-assistant/relay/internal/config"
	"github.com/liseezn/wp-bot-assistant/relay/internal/store"
)

// 本地联调端点的约束：只在 dev 环境、只监听环回地址时注册。
// 它不是产品接口，属于「无真实通道时的验收工具」，随 Channel Adapter 落地后保留为调试入口。
const (
	devBodyMaxBytes = 64 << 10
	devTextMaxRunes = 4000
	devIDMaxLength  = 128
)

// InboundRequest 是联调端点接收的一条文本消息。
type InboundRequest struct {
	ExternalUserID    string `json:"external_user_id"`
	ExternalMessageID string `json:"external_message_id"`
	Text              string `json:"text"`
}

// InboundResponse 是联调端点返回的确定性回复。
type InboundResponse struct {
	RequestID string   `json:"request_id"`
	Replayed  bool     `json:"replayed"`
	Segments  []string `json:"segments"`
	ErrorCode string   `json:"error_code,omitempty"`
}

// InboundHandler 是 Relay 业务层的最小接口，由 main 注入，避免 httpapi 依赖业务包。
type InboundHandler interface {
	HandleInbound(ctx context.Context, req InboundRequest) InboundResponse
}

// Route 是额外挂载的管理路由（例如首次安装向导）。
type Route struct {
	Pattern string
	Handler http.Handler
}

// New 组装运维端点（无本地联调入口）。
func New(st *store.Store, cfg config.Config, logger *slog.Logger, build BuildInfo, extra ...Route) http.Handler {
	return newHandler(st, cfg, logger, build, nil, extra)
}

// NewWithInbound 在 New 的基础上注入消息处理器；仅 dev + 环回监听时开放 /dev/message。
func NewWithInbound(
	st *store.Store,
	cfg config.Config,
	logger *slog.Logger,
	build BuildInfo,
	inbound InboundHandler,
	extra ...Route,
) http.Handler {
	return newHandler(st, cfg, logger, build, inbound, extra)
}

// isLoopbackListen 判断监听地址是否只绑定环回，避免把联调端点暴露到网络。
func isLoopbackListen(addr string) bool {
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		return false
	}
	if host == "localhost" {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// handleDevMessage 处理 POST /dev/message：解析一条消息并同步返回回复。
//
// 语义与真实通道一致：按 external_message_id 去重，重复投递返回 replayed=true。
// 请求体限制 64 KiB，字段长度受限，未知字段直接拒绝（不猜测、不忽略）。
func (s *server) handleDevMessage(w http.ResponseWriter, r *http.Request) {
	requestID := requestIDFromContext(r.Context())
	w.Header().Set("Cache-Control", "no-store")

	body := http.MaxBytesReader(w, r.Body, devBodyMaxBytes)
	decoder := json.NewDecoder(body)
	decoder.DisallowUnknownFields()

	var req InboundRequest
	if err := decoder.Decode(&req); err != nil {
		var maxErr *http.MaxBytesError
		if errors.As(err, &maxErr) {
			writeDevError(w, http.StatusRequestEntityTooLarge, "INPUT_TOO_LONG",
				"请求体超过 64 KiB 上限", requestID)
			return
		}
		writeDevError(w, http.StatusBadRequest, "INPUT_INVALID_TYPE",
			"请求体不是合法 JSON 或包含未知字段", requestID)
		return
	}
	if code, message := validateInbound(&req); code != "" {
		writeDevError(w, http.StatusBadRequest, code, message, requestID)
		return
	}

	resp := s.inbound.HandleInbound(r.Context(), req)
	if resp.RequestID == "" {
		resp.RequestID = requestID
	}
	writeJSON(w, http.StatusOK, resp)
}

// validateInbound 校验必填字段与长度；返回空 code 表示通过。
func validateInbound(req *InboundRequest) (code, message string) {
	req.ExternalUserID = strings.TrimSpace(req.ExternalUserID)
	req.ExternalMessageID = strings.TrimSpace(req.ExternalMessageID)
	if req.ExternalUserID == "" || req.ExternalMessageID == "" {
		return "INPUT_MISSING_FIELD", "external_user_id 与 external_message_id 必填"
	}
	if len(req.ExternalUserID) > devIDMaxLength || len(req.ExternalMessageID) > devIDMaxLength {
		return "INPUT_TOO_LONG", "external_user_id 与 external_message_id 不得超过 128 字节"
	}
	if utf8.RuneCountInString(req.Text) > devTextMaxRunes {
		return "INPUT_TOO_LONG", "text 不得超过 4000 字符"
	}
	return "", ""
}

// writeDevError 返回联调端点的错误结构；不属于插件 wpbot/v1 契约，不对外承诺。
func writeDevError(w http.ResponseWriter, status int, code, message, requestID string) {
	writeJSON(w, status, map[string]any{
		"code":       code,
		"message":    message,
		"request_id": requestID,
		"retryable":  false,
	})
}
