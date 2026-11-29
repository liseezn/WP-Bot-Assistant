package wpclient

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"net"
	"strconv"
	"strings"
	"syscall"
)

// 站点连接层错误码（docs/error-codes.md 第 8.1 节）。
//
// 这里只登记已发布的码，不新增码；插件业务层的 WP_* 码由插件响应原样带回，
// 客户端不硬编码判定。
const (
	CodeSiteUnreachable        = "SITE_UNREACHABLE"
	CodeSiteTLSInvalid         = "SITE_TLS_INVALID"
	CodeSiteSSRFBlocked        = "SITE_SSRF_BLOCKED"
	CodeSiteCredentialsInvalid = "SITE_CREDENTIALS_INVALID"
	CodeSiteResponseInvalid    = "SITE_RESPONSE_INVALID"
	CodeSiteRateLimited        = "SITE_RATE_LIMITED"
)

// Error 是 wpclient 的统一错误类型，字段与 docs/error-codes.md 第 1.2 节的
// 错误信封一一对应，便于上层原样透传或改写。
//
// Code、Message、RequestID、Retryable、Details 在处理插件返回的错误信封时
// 保持插件原值；本地判定的错误（网络、TLS、SSRF、响应格式）使用 SITE_* 码。
type Error struct {
	// Code 是稳定错误码；只允许 docs/error-codes.md 登记过的值。
	Code string
	// Message 是面向开发者的简述，不含凭据与正文。
	Message string
	// RequestID 是插件返回的追踪 ID，本地判定错误时为空。
	RequestID string
	// StatusCode 是实际 HTTP 状态码；网络层错误为 0。
	StatusCode int
	// Retryable 表示是否允许自动重试；插件信封优先使用插件声明值。
	Retryable bool
	// Details 是结构化补充信息；本地判定错误只放白名单字段。
	Details map[string]any
	// Cause 是底层错误，供 errors.Is/As 与日志排查使用。
	Cause error
}

// Error 实现 error 接口，输出不含凭据、请求体或响应体。
func (e *Error) Error() string {
	if e == nil {
		return "<nil>"
	}
	var b strings.Builder
	b.WriteString("wpclient: ")
	if e.Code != "" {
		b.WriteString(e.Code)
	} else {
		b.WriteString("UNKNOWN")
	}
	if e.StatusCode > 0 {
		b.WriteString(" (http ")
		b.WriteString(strconv.Itoa(e.StatusCode))
		b.WriteString(")")
	}
	if e.Message != "" {
		b.WriteString(": ")
		b.WriteString(e.Message)
	}
	if e.Cause != nil {
		b.WriteString(": ")
		b.WriteString(e.Cause.Error())
	}
	if e.RequestID != "" {
		b.WriteString(" [request_id=")
		b.WriteString(e.RequestID)
		b.WriteString("]")
	}
	return b.String()
}

// Unwrap 返回底层错误，支持 errors.Is/As 穿透。
func (e *Error) Unwrap() error {
	if e == nil {
		return nil
	}
	return e.Cause
}

// CodeOf 返回错误链中最外层 *Error 的 Code；err 为 nil 或不是 *Error 时返回 ""。
func CodeOf(err error) string {
	if err == nil {
		return ""
	}
	var target *Error
	if errors.As(err, &target) && target != nil {
		return target.Code
	}
	return ""
}

// IsRetryable 表示是否允许自动重试；err 为 nil 或不是 *Error 时返回 false。
func IsRetryable(err error) bool {
	if err == nil {
		return false
	}
	var target *Error
	if errors.As(err, &target) && target != nil {
		return target.Retryable
	}
	return false
}

// mapTransportError 把 http.Client.Do 返回的错误映射为 *Error。
//
// 规则（见任务规格第 3 条）：
//   - 证书未知/非法/主机名不匹配/TLS 记录头异常 → SITE_TLS_INVALID（不可重试）；
//   - context.DeadlineExceeded、net.Error.Timeout() → SITE_UNREACHABLE（可重试）；
//   - syscall.ECONNREFUSED / ECONNRESET → SITE_UNREACHABLE（可重试）；
//   - 其它 → SITE_UNREACHABLE（可重试）。
//
// 若链路中已经带有 *Error（例如拨号阶段的 SSRF 拦截），原样返回，保留其错误码。
func mapTransportError(err error) *Error {
	var existing *Error
	if errors.As(err, &existing) && existing != nil {
		return existing
	}

	cause := err
	var (
		unknownAuthority x509.UnknownAuthorityError
		certInvalid      x509.CertificateInvalidError
		hostnameInvalid  x509.HostnameError
		recordHeader     tls.RecordHeaderError
	)
	if errors.As(err, &unknownAuthority) ||
		errors.As(err, &certInvalid) ||
		errors.As(err, &hostnameInvalid) ||
		errors.As(err, &recordHeader) {
		return &Error{
			Code:      CodeSiteTLSInvalid,
			Message:   "站点 TLS 证书校验失败",
			Retryable: false,
			Cause:     cause,
		}
	}

	var netErr net.Error
	if errors.Is(err, context.DeadlineExceeded) || (errors.As(err, &netErr) && netErr.Timeout()) {
		return &Error{
			Code:      CodeSiteUnreachable,
			Message:   "站点请求超时",
			Retryable: true,
			Cause:     cause,
		}
	}
	if errors.Is(err, syscall.ECONNREFUSED) || errors.Is(err, syscall.ECONNRESET) {
		return &Error{
			Code:      CodeSiteUnreachable,
			Message:   "站点连接被拒绝或重置",
			Retryable: true,
			Cause:     cause,
		}
	}
	return &Error{
		Code:      CodeSiteUnreachable,
		Message:   "站点不可达",
		Retryable: true,
		Cause:     cause,
	}
}

// CodeOfOr 返回稳定错误码；没有包装 *Error 时返回 fallback。
func CodeOfOr(err error, fallback string) string {
	if code := CodeOf(err); code != "" {
		return code
	}
	return fallback
}
