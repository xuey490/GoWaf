package llm

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"time"
)

// ValidateBaseURL 校验服务商 Base URL：只允许 http(s)；默认拒绝回环、私网、
// 链路本地、组播与未指定地址（含 localhost 文本主机名），防止把模型网关当
// SSRF 跳板探测内网。allowPrivate 放行本地引擎（Ollama/vLLM 自建）。
// 参数 raw：原始 URL 文本；参数 allowPrivate：是否放行内网地址。
// 返回 (string, error)：规整后的 URL；校验失败时返回错误。
func ValidateBaseURL(raw string, allowPrivate bool) (string, error) {
	s := strings.TrimSpace(raw)
	u, err := url.Parse(s)
	if err != nil {
		return "", fmt.Errorf("Base URL 解析失败: %w", err)
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return "", fmt.Errorf("Base URL 仅支持 http(s)），当前为 %q", u.Scheme)
	}
	host := u.Hostname()
	if host == "" {
		return "", fmt.Errorf("Base URL 缺少主机名")
	}
	if !allowPrivate {
		if strings.EqualFold(host, "localhost") || strings.HasSuffix(host, ".localhost") {
			return "", fmt.Errorf("Base URL 指向本机地址；本地引擎请在表单勾选『允许内网地址』")
		}
		if addr, err := netip.ParseAddr(host); err == nil && isPrivateAddr(addr) {
			return "", fmt.Errorf("Base URL 指向内网地址 %s；本地引擎请在表单勾选『允许内网地址』", host)
		}
	}
	return strings.TrimRight(s, "/"), nil
}

// isPrivateAddr 判断地址是否属于禁止外发的保留网段。
func isPrivateAddr(a netip.Addr) bool {
	if !a.IsValid() {
		return true
	}
	return a.IsLoopback() || a.IsPrivate() || a.IsLinkLocalUnicast() ||
		a.IsLinkLocalMulticast() || a.IsMulticast() || a.IsUnspecified()
}

// isPrivateIP 报告 IP 字面量是否为保留网段（解析失败视为保留）。
func isPrivateIP(s string) bool {
	a, err := netip.ParseAddr(s)
	if err != nil {
		return true
	}
	return isPrivateAddr(a)
}

// BuildHTTPClient 构建带出站守卫的 HTTP 客户端：固定代理（或回落环境变量）、
// 拨号后二次校验解析出的 IP、不跟随重定向（防止借 302 绕过校验）。
// 参数 proxyURL：http(s):// 或 socks5://，空串走环境默认；
// 参数 allowPrivate：放行内网地址（本地引擎）；参数 timeout：整体超时。
// 返回 (*http.Client, error)：代理串非法时返回错误。
func BuildHTTPClient(proxyURL string, allowPrivate bool, timeout time.Duration) (*http.Client, error) {
	tr := http.DefaultTransport.(*http.Transport).Clone()
	switch {
	case strings.TrimSpace(proxyURL) == "":
		tr.Proxy = http.ProxyFromEnvironment
	default:
	u, err := url.Parse(strings.TrimSpace(proxyURL))
		if err != nil {
			return nil, fmt.Errorf("出站代理解析失败: %w", err)
		}
		if u.Scheme != "http" && u.Scheme != "https" && u.Scheme != "socks5" && u.Scheme != "socks5h" {
			return nil, fmt.Errorf("出站代理仅支持 http(s)/socks5，当前为 %q", u.Scheme)
		}
		tr.Proxy = http.ProxyURL(u)
	}
	dialer := &net.Dialer{Timeout: 10 * time.Second}
	tr.DialContext = func(ctx context.Context, network, addr string) (net.Conn, error) {
		c, err := dialer.DialContext(ctx, network, addr)
		if err != nil {
			return nil, err
		}
		if ta, ok := c.RemoteAddr().(*net.TCPAddr); ok {
			a, ok2 := netip.AddrFromSlice(ta.IP)
			if ok2 && !allowPrivate && isPrivateAddr(a.Unmap()) {
				_ = c.Close()
				return nil, fmt.Errorf("目标解析到内网地址 %s，已拦截", ta.IP)
			}
		}
		return c, nil
	}
	return &http.Client{
		Transport: tr,
		Timeout:    timeout,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}, nil
}
