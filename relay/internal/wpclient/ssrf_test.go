package wpclient

import (
	"context"
	"errors"
	"net"
	"strings"
	"testing"
)

// stubResolver 是可控的 DNS 桩，便于测试 SSRF 判定而不依赖真实网络。
type stubResolver struct {
	ips   map[string][]net.IP
	err   error
	calls int
}

func (r *stubResolver) LookupIP(_ context.Context, network, host string) ([]net.IP, error) {
	r.calls++
	if r.err != nil {
		return nil, r.err
	}
	if ips, ok := r.ips[strings.ToLower(host)]; ok {
		return ips, nil
	}
	return nil, &net.DNSError{Err: "no such host", Name: host, IsNotFound: true}
}

// resolverFor 构造固定返回单个 IP 的桩。
func resolverFor(host, ip string) *stubResolver {
	return &stubResolver{ips: map[string][]net.IP{strings.ToLower(host): {net.ParseIP(ip)}}}
}

func TestValidateSiteURLNormalizes(t *testing.T) {
	cases := []struct {
		name         string
		raw          string
		resolver     Resolver
		allowPrivate bool
		wantURL      string
	}{
		{
			name:     "无末尾斜杠的根路径",
			raw:      "https://example.com",
			resolver: resolverFor("example.com", "93.184.216.34"),
			wantURL:  "https://example.com/",
		},
		{
			name:     "单个末尾斜杠",
			raw:      "https://example.com/",
			resolver: resolverFor("example.com", "93.184.216.34"),
			wantURL:  "https://example.com/",
		},
		{
			name:     "多个末尾斜杠",
			raw:      "https://example.com///",
			resolver: resolverFor("example.com", "93.184.216.34"),
			wantURL:  "https://example.com/",
		},
		{
			name:     "子目录站点保留 path",
			raw:      "https://example.com/blog/",
			resolver: resolverFor("example.com", "93.184.216.34"),
			wantURL:  "https://example.com/blog",
		},
		{
			name:     "多级子目录与重复末尾斜杠",
			raw:      "https://example.com/wp/sub///",
			resolver: resolverFor("example.com", "93.184.216.34"),
			wantURL:  "https://example.com/wp/sub",
		},
		{
			name:     "主机名统一小写",
			raw:      "https://Example.COM/Blog/",
			resolver: resolverFor("example.com", "93.184.216.34"),
			wantURL:  "https://example.com/Blog",
		},
		{
			name:     "自定义端口保留",
			raw:      "https://example.com:8443/x/",
			resolver: resolverFor("example.com", "93.184.216.34"),
			wantURL:  "https://example.com:8443/x",
		},
		{
			name:     "首尾空白被裁剪",
			raw:      "  https://example.com/blog/  ",
			resolver: resolverFor("example.com", "93.184.216.34"),
			wantURL:  "https://example.com/blog",
		},
		{
			name:     "IPv4 字面量使用默认解析器",
			raw:      "https://93.184.216.34/blog",
			resolver: nil,
			wantURL:  "https://93.184.216.34/blog",
		},
		{
			name:     "IPv6 字面量补方括号",
			raw:      "https://[2606:4700:4700::1111]/blog",
			resolver: nil,
			wantURL:  "https://[2606:4700:4700::1111]/blog",
		},
		{
			name:     "IPv6 字面量带端口",
			raw:      "https://[2606:4700:4700::1111]:8443/",
			resolver: nil,
			wantURL:  "https://[2606:4700:4700::1111]:8443/",
		},
		{
			name:         "allowPrivate 放行环回",
			raw:          "https://127.0.0.1/",
			resolver:     nil,
			allowPrivate: true,
			wantURL:      "https://127.0.0.1/",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := ValidateSiteURL(tc.raw, tc.allowPrivate, tc.resolver)
			if err != nil {
				t.Fatalf("ValidateSiteURL(%q) error = %v", tc.raw, err)
			}
			if got == nil {
				t.Fatal("ValidateSiteURL() = nil, want *url.URL")
			}
			if got.String() != tc.wantURL {
				t.Fatalf("ValidateSiteURL(%q) = %q, want %q", tc.raw, got.String(), tc.wantURL)
			}
			if got.Scheme != "https" {
				t.Fatalf("Scheme = %q, want https", got.Scheme)
			}
			if got.Host == "" {
				t.Fatal("Host 为空")
			}
			// 不允许残留 userinfo、查询串或 fragment。
			if got.User != nil || got.RawQuery != "" || got.Fragment != "" {
				t.Fatalf("规范化结果残留 userinfo/query/fragment: %q", got.String())
			}
		})
	}
}

func TestValidateSiteURLRejects(t *testing.T) {
	resolver := resolverFor("example.com", "93.184.216.34")

	cases := []struct {
		name string
		raw  string
	}{
		{name: "空字符串", raw: ""},
		{name: "纯空白", raw: "   \n\t "},
		{name: "缺少 scheme", raw: "example.com"},
		{name: "相对路径", raw: "/relative/path"},
		{name: "http 协议", raw: "http://example.com"},
		{name: "ftp 协议", raw: "ftp://example.com/pub"},
		{name: "file 协议", raw: "file:///etc/passwd"},
		{name: "opaque URL", raw: "https:example.com"},
		{name: "只有 scheme", raw: "https:"},
		{name: "缺少主机名", raw: "https:///path"},
		{name: "userinfo 含密码", raw: "https://user:pass@example.com"},
		{name: "userinfo 只有用户名", raw: "https://user@example.com"},
		{name: "userinfo 为空", raw: "https://@example.com"},
		{name: "带查询串", raw: "https://example.com/?a=1"},
		{name: "只有查询串分隔符", raw: "https://example.com?"},
		{name: "带 fragment", raw: "https://example.com/#frag"},
		{name: "只有 fragment 分隔符", raw: "https://example.com/#"},
		{name: "端口为 0", raw: "https://example.com:0"},
		{name: "端口超出 65535", raw: "https://example.com:65536"},
		{name: "端口超级大", raw: "https://example.com:99999"},
		{name: "端口不是数字", raw: "https://example.com:abc"},
		{name: "双冒号端口", raw: "https://example.com:80:90"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := ValidateSiteURL(tc.raw, false, resolver)
			if err == nil {
				t.Fatalf("ValidateSiteURL(%q) = %v, want error", tc.raw, got)
			}
			if got != nil {
				t.Fatalf("ValidateSiteURL(%q) 返回了非 nil URL: %v", tc.raw, got)
			}
			if code := CodeOf(err); code != CodeSiteSSRFBlocked {
				t.Fatalf("CodeOf(%v) = %q, want %q", err, code, CodeSiteSSRFBlocked)
			}
			if IsRetryable(err) {
				t.Fatal("协议/主机不合规的错误不应标记为可重试")
			}
			if strings.Contains(err.Error(), "pass") {
				t.Fatalf("错误信息疑似泄漏凭据: %v", err)
			}
		})
	}
}

func TestValidateSiteURLIPPolicy(t *testing.T) {
	cases := []struct {
		name         string
		ip           string
		allowPrivate bool
		wantBlocked  bool
	}{
		// 公网地址：始终放行。
		{name: "IPv4 公网", ip: "93.184.216.34"},
		{name: "IPv4 公网 1.1.1.1", ip: "1.1.1.1"},
		{name: "IPv6 公网", ip: "2606:4700:4700::1111"},

		// 私网/环回：默认拒绝。
		{name: "私网 10/8", ip: "10.0.0.5", wantBlocked: true},
		{name: "私网 172.16/12", ip: "172.16.3.4", wantBlocked: true},
		{name: "私网 192.168/16", ip: "192.168.1.10", wantBlocked: true},
		{name: "环回 127.0.0.1", ip: "127.0.0.1", wantBlocked: true},
		{name: "环回 127.10.20.30", ip: "127.10.20.30", wantBlocked: true},
		{name: "IPv6 环回", ip: "::1", wantBlocked: true},
		{name: "IPv6 ULA fc00::/7", ip: "fc00::1", wantBlocked: true},
		{name: "IPv6 ULA fd12::/7", ip: "fd12:3456:789a::1", wantBlocked: true},
		{name: "IPv4-mapped 私网", ip: "::ffff:192.168.0.1", wantBlocked: true},

		// 链路本地、CGNAT、保留网段、组播、未指定：拒绝。
		{name: "链路本地 169.254.1.1", ip: "169.254.1.1", wantBlocked: true},
		{name: "云元数据 169.254.169.254", ip: "169.254.169.254", wantBlocked: true},
		{name: "IPv6 链路本地 fe80::1", ip: "fe80::1", wantBlocked: true},
		{name: "CGNAT 100.64.0.1", ip: "100.64.0.1", wantBlocked: true},
		{name: "CGNAT 100.127.255.254", ip: "100.127.255.254", wantBlocked: true},
		{name: "IETF 192.0.0.8", ip: "192.0.0.8", wantBlocked: true},
		{name: "基准测试 198.18.0.1", ip: "198.18.0.1", wantBlocked: true},
		{name: "基准测试 198.19.255.255", ip: "198.19.255.255", wantBlocked: true},
		{name: "组播 224.0.0.1", ip: "224.0.0.1", wantBlocked: true},
		{name: "组播 239.255.255.250", ip: "239.255.255.250", wantBlocked: true},
		{name: "IPv6 链路本地组播", ip: "ff02::1", wantBlocked: true},
		{name: "IPv6 接口本地组播", ip: "ff01::1", wantBlocked: true},
		{name: "未指定 0.0.0.0", ip: "0.0.0.0", wantBlocked: true},
		{name: "未指定 ::", ip: "::", wantBlocked: true},

		// allowPrivate=true：放行私网与环回，但仍拒绝元数据/保留/未指定。
		{name: "allowPrivate 放行 10/8", ip: "10.0.0.5", allowPrivate: true},
		{name: "allowPrivate 放行 172.16/12", ip: "172.16.3.4", allowPrivate: true},
		{name: "allowPrivate 放行 192.168/16", ip: "192.168.1.10", allowPrivate: true},
		{name: "allowPrivate 放行 127.0.0.1", ip: "127.0.0.1", allowPrivate: true},
		{name: "allowPrivate 放行 ::1", ip: "::1", allowPrivate: true},
		{name: "allowPrivate 放行 ULA", ip: "fc00::1", allowPrivate: true},
		{name: "allowPrivate 仍拒绝云元数据", ip: "169.254.169.254", allowPrivate: true, wantBlocked: true},
		{name: "allowPrivate 仍拒绝链路本地", ip: "169.254.1.1", allowPrivate: true, wantBlocked: true},
		{name: "allowPrivate 仍拒绝 0.0.0.0", ip: "0.0.0.0", allowPrivate: true, wantBlocked: true},
		{name: "allowPrivate 仍拒绝 CGNAT", ip: "100.64.0.1", allowPrivate: true, wantBlocked: true},
		{name: "allowPrivate 仍拒绝 IETF 保留", ip: "192.0.0.8", allowPrivate: true, wantBlocked: true},
		{name: "allowPrivate 仍拒绝基准测试网段", ip: "198.18.0.1", allowPrivate: true, wantBlocked: true},
		{name: "allowPrivate 仍拒绝组播", ip: "224.0.0.1", allowPrivate: true, wantBlocked: true},
		{name: "allowPrivate 仍拒绝 IPv6 链路本地", ip: "fe80::1", allowPrivate: true, wantBlocked: true},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			resolver := resolverFor("site.example.com", tc.ip)
			got, err := ValidateSiteURL("https://site.example.com/", tc.allowPrivate, resolver)
			if tc.wantBlocked {
				if err == nil {
					t.Fatalf("ValidateSiteURL(IP=%s, allowPrivate=%v) = %v, want blocked", tc.ip, tc.allowPrivate, got)
				}
				if code := CodeOf(err); code != CodeSiteSSRFBlocked {
					t.Fatalf("CodeOf = %q, want %q (err=%v)", code, CodeSiteSSRFBlocked, err)
				}
				if IsRetryable(err) {
					t.Fatal("SSRF 拦截不应标记为可重试")
				}
				return
			}
			if err != nil {
				t.Fatalf("ValidateSiteURL(IP=%s, allowPrivate=%v) error = %v", tc.ip, tc.allowPrivate, err)
			}
			if got.String() != "https://site.example.com/" {
				t.Fatalf("ValidateSiteURL() = %q, want %q", got.String(), "https://site.example.com/")
			}
		})
	}
}

func TestValidateSiteURLBlocksIfAnyIPIsBlocked(t *testing.T) {
	cases := []struct {
		name string
		ips  []string
	}{
		{name: "公网加私网", ips: []string{"1.1.1.1", "10.0.0.1"}},
		{name: "私网在前公网在后", ips: []string{"10.0.0.1", "1.1.1.1"}},
		{name: "公网加云元数据", ips: []string{"93.184.216.34", "169.254.169.254"}},
		{name: "公网加环回", ips: []string{"93.184.216.34", "::1"}},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ips := make([]net.IP, 0, len(tc.ips))
			for _, raw := range tc.ips {
				ips = append(ips, net.ParseIP(raw))
			}
			resolver := &stubResolver{ips: map[string][]net.IP{"multi.example.com": ips}}

			got, err := ValidateSiteURL("https://multi.example.com/", false, resolver)
			if err == nil {
				t.Fatalf("ValidateSiteURL() = %v, want blocked", got)
			}
			if code := CodeOf(err); code != CodeSiteSSRFBlocked {
				t.Fatalf("CodeOf = %q, want %q", code, CodeSiteSSRFBlocked)
			}
			if resolver.calls != 1 {
				t.Fatalf("resolver 调用次数 = %d, want 1", resolver.calls)
			}
		})
	}
}

func TestValidateSiteURLResolverFailure(t *testing.T) {
	sentinel := errors.New("dns 服务器不可用")
	resolver := &stubResolver{err: sentinel}

	got, err := ValidateSiteURL("https://down.example.com/", false, resolver)
	if err == nil {
		t.Fatalf("ValidateSiteURL() = %v, want error", got)
	}
	if code := CodeOf(err); code != CodeSiteUnreachable {
		t.Fatalf("CodeOf = %q, want %q", code, CodeSiteUnreachable)
	}
	if !IsRetryable(err) {
		t.Fatal("DNS 解析失败应标记为可重试")
	}
	if !errors.Is(err, sentinel) {
		t.Fatalf("errors.Is(err, sentinel) = false, err = %v", err)
	}
}

func TestValidateSiteURLEmptyResolution(t *testing.T) {
	resolver := &stubResolver{ips: map[string][]net.IP{"empty.example.com": {}}}

	got, err := ValidateSiteURL("https://empty.example.com/", false, resolver)
	if err == nil {
		t.Fatalf("ValidateSiteURL() = %v, want error", got)
	}
	if code := CodeOf(err); code != CodeSiteUnreachable {
		t.Fatalf("CodeOf = %q, want %q", code, CodeSiteUnreachable)
	}
}

func TestValidateSiteURLLiteralSkipsResolver(t *testing.T) {
	resolver := &stubResolver{err: errors.New("不应被调用")}

	got, err := ValidateSiteURL("https://93.184.216.34/blog", false, resolver)
	if err != nil {
		t.Fatalf("ValidateSiteURL() error = %v", err)
	}
	if got.String() != "https://93.184.216.34/blog" {
		t.Fatalf("ValidateSiteURL() = %q, want %q", got.String(), "https://93.184.216.34/blog")
	}
	if resolver.calls != 0 {
		t.Fatalf("IP 字面量不应触发 DNS 解析，resolver 调用次数 = %d", resolver.calls)
	}
}

func TestValidateSiteURLNilResolverUsesDefault(t *testing.T) {
	// 私网字面量不需要 DNS；用 nil resolver 验证默认解析器分支不会 panic。
	got, err := ValidateSiteURL("https://10.0.0.1/", false, nil)
	if err == nil {
		t.Fatalf("ValidateSiteURL(私网字面量) = %v, want blocked", got)
	}
	if code := CodeOf(err); code != CodeSiteSSRFBlocked {
		t.Fatalf("CodeOf = %q, want %q", code, CodeSiteSSRFBlocked)
	}

	if _, err := ValidateSiteURL("https://127.0.0.1/", true, nil); err != nil {
		t.Fatalf("ValidateSiteURL(allowPrivate=true) error = %v", err)
	}
}
