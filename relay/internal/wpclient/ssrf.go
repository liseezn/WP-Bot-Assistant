package wpclient

import (
	"context"
	"net"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// Resolver 抽象 DNS 解析，便于测试注入；net.DefaultResolver 满足该接口。
type Resolver interface {
	LookupIP(ctx context.Context, network, host string) ([]net.IP, error)
}

// dnsLookupTimeout 限制 ValidateSiteURL 内部的解析时长，避免 DNS 卡住调用方。
const dnsLookupTimeout = 10 * time.Second

// blockedCIDRs 是 net.IP 内置判定未覆盖、但必须显式拒绝的网段
// （docs/security.md「SSRF」）。
var blockedCIDRs = []*net.IPNet{
	mustParseCIDR("169.254.0.0/16"), // 链路本地，含 169.254.169.254 云元数据
	mustParseCIDR("100.64.0.0/10"),  // CGNAT / 运营商级 NAT
	mustParseCIDR("192.0.0.0/24"),   // IETF 协议分配
	mustParseCIDR("198.18.0.0/15"),  // 网络设备基准测试保留
}

// mustParseCIDR 解析内置常量网段；失败说明代码写错，直接 panic。
func mustParseCIDR(cidr string) *net.IPNet {
	_, network, err := net.ParseCIDR(cidr)
	if err != nil {
		panic("wpclient: 内置 CIDR 非法: " + cidr)
	}
	return network
}

// ValidateSiteURL 校验并规范化 WordPress 站点基地址，规则见 docs/security.md：
//
//   - 只允许 https；其它协议、空 scheme、带 userinfo 的 URL 一律拒绝；
//   - 禁止查询串与 fragment（站点基地址不应带它们）；
//   - 保留 path 支持子目录站点，去掉末尾 "/"，为空时补 "/"；
//   - host 为空、端口不在 1..65535 都拒绝；
//   - host 若是 IP 字面量直接校验；否则用 resolver（nil 时用
//     net.DefaultResolver）解析出全部 IP，只要有一个命中私网/环回/链路本地/
//     未指定/组播/保留网段就拒绝。allowPrivate=true 时放行私网与环回，但仍
//     拒绝云元数据地址、链路本地与 0.0.0.0 等。
//
// 协议、主机与私网/元数据不合规统一返回 Code 为 SITE_SSRF_BLOCKED 的 *Error；
// DNS 解析失败返回 SITE_UNREACHABLE。成功时返回规范化后的 *url.URL。
func ValidateSiteURL(raw string, allowPrivate bool, resolver Resolver) (*url.URL, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil, ssrfBlockedError("站点地址为空")
	}
	// 裸 "#" 在 parse 之后会丢失（不会留下 Fragment），但它在 URL 语法上就是
	// fragment 分隔符，因此先按原始字符串拒绝。
	if strings.Contains(raw, "#") {
		return nil, ssrfBlockedError("站点基地址不得包含查询串或片段")
	}

	u, err := url.Parse(raw)
	if err != nil {
		return nil, ssrfBlockedError("站点地址不是合法的 URL")
	}
	if u.Opaque != "" {
		return nil, ssrfBlockedError("站点地址不是分层 URL")
	}
	if !strings.EqualFold(u.Scheme, "https") {
		return nil, ssrfBlockedError("站点地址必须使用 https")
	}
	if u.User != nil {
		return nil, ssrfBlockedError("站点地址不得包含用户名或密码")
	}
	if u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || u.RawFragment != "" {
		return nil, ssrfBlockedError("站点基地址不得包含查询串或片段")
	}

	host := u.Hostname()
	if host == "" {
		return nil, ssrfBlockedError("站点地址缺少主机名")
	}
	port := u.Port()
	if port != "" {
		n, err := strconv.Atoi(port)
		if err != nil || n < 1 || n > 65535 {
			return nil, ssrfBlockedError("站点地址端口非法（必须为 1..65535）")
		}
	}

	ips, err := lookupHostIPs(host, resolver)
	if err != nil {
		return nil, err
	}
	for _, ip := range ips {
		if ip == nil {
			continue
		}
		if reason, blocked := blockReason(ip, allowPrivate); blocked {
			return nil, &Error{
				Code:       CodeSiteSSRFBlocked,
				Message:    "站点地址命中 SSRF 拒绝列表：" + reason,
				StatusCode: 0,
				Retryable:  false,
			}
		}
	}

	return normalizeSiteURL(u, host, port), nil
}

// lookupHostIPs 解析 host 的全部 IP：IP 字面量直接返回，否则交给 resolver。
func lookupHostIPs(host string, resolver Resolver) ([]net.IP, error) {
	if ip := net.ParseIP(host); ip != nil {
		return []net.IP{ip}, nil
	}
	if resolver == nil {
		resolver = net.DefaultResolver
	}
	ctx, cancel := context.WithTimeout(context.Background(), dnsLookupTimeout)
	defer cancel()
	ips, err := resolver.LookupIP(ctx, "ip", host)
	if err != nil {
		return nil, &Error{
			Code:       CodeSiteUnreachable,
			Message:    "站点域名解析失败",
			StatusCode: 0,
			Retryable:  true,
			Cause:      err,
		}
	}
	if len(ips) == 0 {
		return nil, &Error{
			Code:       CodeSiteUnreachable,
			Message:    "站点域名未解析到任何地址",
			StatusCode: 0,
			Retryable:  true,
		}
	}
	return ips, nil
}

// normalizeSiteURL 返回去掉 userinfo、查询串与 fragment，并规范化 path 的副本。
//
// 主机名统一小写；IPv6 字面量补回方括号；path 去掉末尾多余的 "/"，为空时补 "/"。
func normalizeSiteURL(u *url.URL, host, port string) *url.URL {
	canonicalHost := strings.ToLower(host)
	var hostPort string
	switch {
	case port != "":
		hostPort = net.JoinHostPort(canonicalHost, port)
	case strings.Contains(canonicalHost, ":"):
		// 无端口的 IPv6 字面量需要方括号才能被 URL 正确序列化。
		hostPort = "[" + canonicalHost + "]"
	default:
		hostPort = canonicalHost
	}

	path := strings.TrimRight(u.Path, "/")
	if path == "" {
		path = "/"
	}

	normalized := &url.URL{
		Scheme: "https",
		Host:   hostPort,
		Path:   path,
	}
	return normalized
}

// blockReason 判断 ip 是否命中 SSRF 拒绝列表；命中时返回中文原因。
//
// allowPrivate=true 只放行私网与环回，链路本地（含云元数据）、未指定地址、
// 组播与显式保留网段仍然拒绝。
func blockReason(ip net.IP, allowPrivate bool) (string, bool) {
	if ip4 := ip.To4(); ip4 != nil {
		ip = ip4
	}

	switch {
	case ip.IsUnspecified():
		return "未指定地址（0.0.0.0/::）", true
	case ip.IsLinkLocalUnicast():
		return "链路本地或云元数据地址", true
	case ip.IsLinkLocalMulticast():
		return "链路本地组播地址", true
	case ip.IsInterfaceLocalMulticast():
		return "接口本地组播地址", true
	case ip.IsMulticast():
		return "组播地址", true
	}
	for _, network := range blockedCIDRs {
		if network.Contains(ip) {
			return "保留网段 " + network.String(), true
		}
	}
	if ip.IsLoopback() {
		if allowPrivate {
			return "", false
		}
		return "环回地址", true
	}
	if ip.IsPrivate() {
		if allowPrivate {
			return "", false
		}
		return "私网地址", true
	}
	return "", false
}

// ssrfBlockedError 构造协议/主机不合规的 *Error。
func ssrfBlockedError(message string) *Error {
	return &Error{
		Code:       CodeSiteSSRFBlocked,
		Message:    message,
		StatusCode: 0,
		Retryable:  false,
	}
}
