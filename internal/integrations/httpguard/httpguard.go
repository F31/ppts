// Package httpguard 提供出站模型/自定义 HTTP 请求的 SSRF 防护：
//   - 始终拒绝链路本地（含云元数据 169.254.169.254）、组播、未指定地址与知名元数据地址；
//   - 可选拒绝 RFC1918/ULA 私网或回环地址（自托管网关默认可放行，严格 SaaS 可收紧）；
//   - 自定义 DialContext 在连接前做 DNS 解析、校验全部解析结果并把连接钉到已验证 IP，
//     防止「校验时查一次 DNS、拨号时再查一次」的 DNS rebinding；
//   - CheckRedirect 禁止跨源重定向（防止自定义 X-API-Key 等不被 Go 默认剥离的凭据头外泄），
//     最多跟随 3 跳同源重定向。
package httpguard

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// Options 控制出站网络边界。AllowPrivate/AllowLoopback 默认由 DefaultOptions 给出。
type Options struct {
	AllowPrivate  bool
	AllowLoopback bool
}

// DefaultOptions 自托管友好的默认策略：允许 loopback 与内网 RFC1918 网关（如本机 CosyVoice、
// 局域网 ASR），但绝不放行云元数据/链路本地地址。
func DefaultOptions() Options {
	return Options{AllowPrivate: true, AllowLoopback: true}
}

// ValidateIP 校验单个 IP 是否允许出站访问。
func ValidateIP(ip net.IP, opts Options) error {
	if ip == nil {
		return errors.New("httpguard: nil IP")
	}
	if v4 := ip.To4(); v4 != nil {
		ip = v4
	}
	if ip.IsUnspecified() || ip.IsMulticast() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() {
		return fmt.Errorf("httpguard: blocked link-local/multicast/unspecified address %s", ip)
	}
	// 阿里云 ECS 元数据（100.100.100.200）与 AWS IPv6 元数据落在非标准 link-local 段。
	if s := ip.String(); s == "100.100.100.200" || s == "fd00:ec2::254" || strings.EqualFold(s, "fd00:ec2::254") {
		return fmt.Errorf("httpguard: blocked cloud metadata address %s", s)
	}
	if ip.IsLoopback() && !opts.AllowLoopback {
		return fmt.Errorf("httpguard: loopback address %s not allowed", ip)
	}
	if ip.IsPrivate() && !opts.AllowPrivate {
		return fmt.Errorf("httpguard: private address %s not allowed", ip)
	}
	return nil
}

// CheckDialAddress 解析并校验地址中的所有 IP；返回可安全拨号的已验证地址列表（IP:port）。
// 若解析结果中包含任何被禁地址（混合恶意 A 记录），整批拒绝，避免择路绕过。
func CheckDialAddress(ctx context.Context, addr string, opts Options) ([]string, error) {
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return nil, fmt.Errorf("httpguard: invalid address %q: %w", addr, err)
	}
	if strings.HasPrefix(host, "[") && strings.HasSuffix(host, "]") {
		host = strings.Trim(host, "[]")
	}
	if ip := net.ParseIP(host); ip != nil {
		if err := ValidateIP(ip, opts); err != nil {
			return nil, err
		}
		return []string{net.JoinHostPort(ip.String(), port)}, nil
	}
	r := &net.Resolver{}
	ips, err := r.LookupIPAddr(ctx, host)
	if err != nil {
		return nil, fmt.Errorf("httpguard: DNS lookup for %s failed: %w", host, err)
	}
	if len(ips) == 0 {
		return nil, fmt.Errorf("httpguard: DNS lookup for %s returned no addresses", host)
	}
	out := make([]string, 0, len(ips))
	seen := map[string]bool{}
	for _, ia := range ips {
		if err := ValidateIP(ia.IP, opts); err != nil {
			return nil, fmt.Errorf("httpguard: host %s resolved to disallowed address: %w", host, err)
		}
		p := net.JoinHostPort(ia.IP.String(), port)
		if !seen[p] {
			seen[p] = true
			out = append(out, p)
		}
	}
	return out, nil
}

// NewTransport 返回带出站校验的 Transport。
func NewTransport(opts Options) *http.Transport {
	tr := http.DefaultTransport.(*http.Transport).Clone()
	// 禁用环境代理绕过本地 IP 校验（若需企业代理，应显式代理到受控网关）。
	tr.Proxy = nil
	tr.TLSHandshakeTimeout = 10 * time.Second
	tr.DialContext = func(ctx context.Context, network, address string) (net.Conn, error) {
		addrs, err := CheckDialAddress(ctx, address, opts)
		if err != nil {
			return nil, err
		}
		d := &net.Dialer{Timeout: 10 * time.Second, KeepAlive: 30 * time.Second}
		var lastErr error
		for _, a := range addrs {
			conn, derr := d.DialContext(ctx, network, a)
			if derr == nil {
				return conn, nil
			}
			lastErr = derr
		}
		return nil, lastErr
	}
	return tr
}

func originOf(u *url.URL) string {
	scheme := strings.ToLower(u.Scheme)
	host := strings.ToLower(u.Hostname())
	port := u.Port()
	if (scheme == "http" && port == "80") || (scheme == "https" && port == "443") {
		port = ""
	}
	if port != "" {
		return scheme + "://" + host + ":" + port
	}
	return scheme + "://" + host
}

// NewClient 创建带 IP 出站校验与同源重定向约束的 http.Client。
func NewClient(opts Options, timeout time.Duration) *http.Client {
	return &http.Client{
		Transport: NewTransport(opts),
		Timeout:   timeout,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 3 {
				return errors.New("httpguard: too many redirects (max 3)")
			}
			if req.URL.Scheme != "http" && req.URL.Scheme != "https" {
				return errors.New("httpguard: redirect to non-http(s) scheme blocked")
			}
			if originOf(req.URL) != originOf(via[0].URL) {
				return fmt.Errorf("httpguard: cross-origin redirect blocked (%s -> %s)", originOf(via[0].URL), originOf(req.URL))
			}
			return nil
		},
	}
}

// ValidateURL 做配置期 URL 语法与字面 IP 校验（DNS 解析校验在运行时 DialContext 每次执行）。
func ValidateURL(raw string, opts Options) error {
	raw = strings.TrimSpace(raw)
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return fmt.Errorf("httpguard: URL must be a valid http(s) URL: %q", raw)
	}
	if u.User != nil {
		return errors.New("httpguard: URL must not embed userinfo credentials")
	}
	host := u.Hostname()
	if ip := net.ParseIP(host); ip != nil {
		if err := ValidateIP(ip, opts); err != nil {
			return err
		}
	}
	if strings.EqualFold(host, "metadata.google.internal") {
		return errors.New("httpguard: cloud metadata hostname blocked")
	}
	return nil
}
