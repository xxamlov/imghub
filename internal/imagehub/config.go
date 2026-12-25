package imagehub

import (
	"fmt"
	"net"
	"os"
	"strconv"
	"strings"
	"time"
)

const (
	// GitHubContentsMaxBytes 是 GitHub Contents API 单文件上限（100 MB）。
	// 超过该值 GitHub 直接拒绝，且 Git Blob 硬上限同样是 100 MB。
	GitHubContentsMaxBytes = 100 << 20

	// GitHubObjectGetMaxBytes 是 Contents API GET 返回内嵌 content 的上限（1 MB）。
	// 超过 1 MB 必须改用 object/raw media type，或直接走 Git Data API。
	GitHubObjectGetMaxBytes = 1 << 20

	// JSDelivrMaxFileBytes 是 jsDelivr 对 GitHub 单文件的默认上限（20 MB）。
	JSDelivrMaxFileBytes = 20 << 20

	// JSDelivrMaxRepoBytes 是 jsDelivr 对 GitHub 仓库总大小的默认上限（150 MB）。
	JSDelivrMaxRepoBytes = 150 << 20
)

// Config 只包含服务级运行参数。
// GitHub 账号、Token、仓库、分支、目录、账号代理全部持久化在 SQLite 中，由 Web / MCP 管理。
type Config struct {
	DBPath string // 默认 data/img-hub.db，支持 IMG_HUB_DB

	// 图床行为（服务级默认）
	MaxBytes         int64  // 单图上限，默认 20 MB（对齐 jsDelivr）
	GitDataThreshold int64  // 超过该值走 Git Data API，默认 1 MB
	JSDelivrBase     string // 默认 https://cdn.jsdelivr.net
	CommitterName    string // 默认 imghub.redtea.top
	CommitterEmail   string // 默认 noreply@imghub.redtea.top

	// 全局代理（可选兜底；账号级代理优先，工具参数可再按次覆盖）
	ProxyURL      string
	ProxyUsername string
	ProxyPassword string

	// HTTP 服务
	Addr           string        // 默认 :8080
	MCPPath        string        // 默认 /mcp
	MCPBaseURL     string        // MCP 服务对外地址前缀，默认按 Addr 推导 http://127.0.0.1:8080
	AuthToken      string        // 可选：保护 Web 与 MCP 的访问令牌
	AllowedOrigins []string      // 可选：MCP Origin 白名单
	HTTPTimeout    time.Duration // 默认 60s
}

// LoadConfig 读取服务级环境变量并校验。
func LoadConfig() (Config, error) {
	_, _ = LoadDotEnv()
	port := strings.TrimSpace(os.Getenv("IMG_HUB_PORT"))
	if port == "" {
		// 兼容旧变量 IMG_HUB_ADDR（支持 8080 或 :8080）
		port = strings.TrimPrefix(strings.TrimSpace(os.Getenv("IMG_HUB_ADDR")), ":")
	}
	if port == "" {
		port = "8080"
	}
	if n, err := strconv.Atoi(port); err != nil || n <= 0 || n > 65535 {
		return Config{}, fmt.Errorf("IMG_HUB_PORT 必须是 1 ~ 65535 的端口号: %q", port)
	}
	cfg := Config{
		DBPath:           envOrDefault("IMG_HUB_DB", "data/img-hub.db"),
		MaxBytes:         JSDelivrMaxFileBytes,
		GitDataThreshold: GitHubObjectGetMaxBytes,
		JSDelivrBase:     envOrDefault("IMG_HUB_CDN_BASE", "https://cdn.jsdelivr.net"),
		CommitterName:    envOrDefault("IMG_HUB_COMMITTER_NAME", "imghub.redtea.top"),
		CommitterEmail:   envOrDefault("IMG_HUB_COMMITTER_EMAIL", "noreply@imghub.redtea.top"),
		Addr:             ":" + port,
		MCPPath:          envOrDefault("IMG_HUB_MCP_PATH", "/mcp"),
		MCPBaseURL:       strings.TrimSpace(envOrDefault("IMG_HUB_MCP_BASE_URL", os.Getenv("IMG_HUB_MCP_URL_PREFIX"))),
		AuthToken:        os.Getenv("IMG_HUB_AUTH_TOKEN"),
		ProxyURL:         os.Getenv("IMG_HUB_PROXY"),
		ProxyUsername:    os.Getenv("IMG_HUB_PROXY_USERNAME"),
		ProxyPassword:    os.Getenv("IMG_HUB_PROXY_PASSWORD"),
		HTTPTimeout:      60 * time.Second,
	}

	if v := os.Getenv("IMG_HUB_MAX_BYTES"); v != "" {
		n, err := strconv.ParseInt(v, 10, 64)
		if err != nil || n <= 0 {
			return cfg, fmt.Errorf("IMG_HUB_MAX_BYTES 必须是正整数: %q", v)
		}
		cfg.MaxBytes = n
	}
	if v := os.Getenv("IMG_HUB_GIT_DATA_THRESHOLD"); v != "" {
		n, err := strconv.ParseInt(v, 10, 64)
		if err != nil || n <= 0 {
			return cfg, fmt.Errorf("IMG_HUB_GIT_DATA_THRESHOLD 必须是正整数: %q", v)
		}
		cfg.GitDataThreshold = n
	}
	if v := os.Getenv("IMG_HUB_ALLOWED_ORIGINS"); v != "" {
		for _, origin := range strings.Split(v, ",") {
			if origin = strings.TrimSpace(origin); origin != "" {
				cfg.AllowedOrigins = append(cfg.AllowedOrigins, origin)
			}
		}
	}

	return cfg, cfg.Validate()
}

// Validate 校验服务级参数边界。
func (c *Config) Validate() error {
	if c.DBPath == "" {
		c.DBPath = "data/img-hub.db"
	}
	if c.MaxBytes <= 0 || c.MaxBytes > GitHubContentsMaxBytes {
		return fmt.Errorf("IMG_HUB_MAX_BYTES 需在 1 ~ %d 之间（GitHub 硬上限 100 MB）", GitHubContentsMaxBytes)
	}
	if c.GitDataThreshold <= 0 {
		c.GitDataThreshold = GitHubObjectGetMaxBytes
	}
	if c.JSDelivrBase == "" {
		c.JSDelivrBase = "https://cdn.jsdelivr.net"
	}
	if c.CommitterName == "" {
		c.CommitterName = "imghub.redtea.top"
	}
	if c.CommitterEmail == "" {
		c.CommitterEmail = "noreply@imghub.redtea.top"
	}
	if c.HTTPTimeout <= 0 {
		c.HTTPTimeout = 60 * time.Second
	}
	c.Addr = strings.TrimSpace(c.Addr)
	if c.Addr == "" {
		c.Addr = ":8080"
	} else if port, err := strconv.Atoi(c.Addr); err == nil && port > 0 && port <= 65535 {
		// 兼容直接构造 Config 时只写端口号，如 Addr: "8081"
		c.Addr = ":" + c.Addr
	}
	if c.MCPPath == "" {
		c.MCPPath = "/mcp"
	}
	if !strings.HasPrefix(c.MCPPath, "/") {
		c.MCPPath = "/" + c.MCPPath
	}
	c.MCPBaseURL = strings.TrimRight(strings.TrimSpace(c.MCPBaseURL), "/")
	if c.MCPBaseURL == "" {
		c.MCPBaseURL = defaultMCPBaseURL(c.Addr)
	}
	if c.ProxyURL != "" {
		if _, err := ParseProxy(c.ProxyURL, c.ProxyUsername, c.ProxyPassword); err != nil {
			return fmt.Errorf("IMG_HUB_PROXY 配置错误: %w", err)
		}
	}
	return nil
}

// MCPServiceURL 返回对外展示与客户端配置使用的完整 MCP 服务地址。
func (c Config) MCPServiceURL() string {
	base := strings.TrimRight(strings.TrimSpace(c.MCPBaseURL), "/")
	path := c.MCPPath
	if path == "" {
		path = "/mcp"
	}
	if !strings.HasPrefix(path, "/") {
		path = "/" + path
	}
	return base + path
}

// defaultMCPBaseURL 根据监听地址推导本机可访问的服务前缀。
func defaultMCPBaseURL(addr string) string {
	addr = strings.TrimSpace(addr)
	if addr == "" {
		return "http://127.0.0.1:8080"
	}
	if strings.HasPrefix(addr, "http://") || strings.HasPrefix(addr, "https://") {
		return strings.TrimRight(addr, "/")
	}
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return "http://" + strings.TrimRight(addr, "/")
	}
	if host == "" || host == "0.0.0.0" || host == "::" {
		host = "127.0.0.1"
	} else if strings.Contains(host, ":") {
		host = "[" + host + "]"
	}
	return "http://" + net.JoinHostPort(host, port)
}

func envOrDefault(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}
