package imagehub

import (
	"fmt"
	"net/http"
	"net/url"
	"os"
	"strings"
)

// ParseProxy 校验并规范化代理地址，支持 http/https/socks5/socks5h。
//
// 凭据优先级：显式 username/password 参数 > URL 内嵌 userinfo。
// socks5h 与 socks5 等价：均把目标主机名交给代理侧解析（远程 DNS），
// 适用于本机 DNS 可用但 GitHub IP 不可达的环境。
func ParseProxy(raw, username, password string) (*url.URL, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil, nil
	}
	u, err := url.Parse(raw)
	if err != nil {
		return nil, fmt.Errorf("代理地址解析失败: %w", err)
	}
	switch u.Scheme {
	case "http", "https", "socks5", "socks5h":
	default:
		return nil, fmt.Errorf("不支持的代理协议 %q（仅支持 http / https / socks5 / socks5h）", u.Scheme)
	}
	if u.Host == "" {
		return nil, fmt.Errorf("代理地址缺少主机: %q", raw)
	}
	if u.Scheme == "socks5h" {
		u.Scheme = "socks5"
	}
	if username != "" {
		u.User = url.UserPassword(username, password)
	}
	return u, nil
}

// proxyTransport 基于基础传输层克隆一份并绑定固定代理。
// 基础传输层的 CONNECT/DialContext/超时等设置保持不变。
func proxyTransport(base *http.Transport, proxy *url.URL) *http.Transport {
	tr := base.Clone()
	tr.Proxy = http.ProxyURL(proxy)
	return tr
}

// clientForProxy 按代理地址返回复用的 HTTP 客户端。
// proxyOverride 为空时返回默认客户端（使用全局 IMG_HUB_PROXY 或标准代理环境变量）。
func (g *GitHubClient) clientForProxy(proxyOverride string) (*http.Client, error) {
	if g.cfg.ProxyEnabled != nil && !g.cfg.ProxyEnabled() {
		return g.directClient, nil
	}
	if strings.TrimSpace(proxyOverride) == "" {
		return g.client, nil
	}
	u, err := ParseProxy(proxyOverride, g.cfg.ProxyUsername, g.cfg.ProxyPassword)
	if err != nil {
		return nil, err
	}
	key := u.String()
	if cached, ok := g.proxyClients.Load(key); ok {
		return cached.(*http.Client), nil
	}
	base, _ := g.client.Transport.(*http.Transport)
	client := &http.Client{
		Transport: proxyTransport(base, u),
		Timeout:   g.cfg.HTTPTimeout,
	}
	actual, _ := g.proxyClients.LoadOrStore(key, client)
	return actual.(*http.Client), nil
}

// activeProxy 返回本次请求实际生效的代理地址，仅用于脱敏后的错误提示。
func activeProxy(override, global string) string {
	if s := strings.TrimSpace(override); s != "" {
		return s
	}
	if s := strings.TrimSpace(global); s != "" {
		return s
	}
	for _, key := range []string{"HTTPS_PROXY", "https_proxy", "HTTP_PROXY", "http_proxy"} {
		if s := strings.TrimSpace(os.Getenv(key)); s != "" {
			return s
		}
	}
	return ""
}

// ProxySummary 返回不含凭据的代理描述，仅用于日志/提示，避免泄露密码。
func ProxySummary(raw string) string {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Host == "" {
		return ""
	}
	scheme := u.Scheme
	if scheme == "socks5h" {
		scheme = "socks5"
	}
	return scheme + "://" + u.Host
}
