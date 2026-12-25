package imagehub

import (
	"testing"
)

func TestMCPBaseURLConfig(t *testing.T) {
	cases := []struct {
		name   string
		base   string
		path   string
		addr   string
		expect string
	}{
		{"默认按监听地址推导", "", "/mcp", ":8080", "http://127.0.0.1:8080/mcp"},
		{"0.0.0.0 推导为本机", "", "/mcp", "0.0.0.0:9000", "http://127.0.0.1:9000/mcp"},
		{"自定义公网前缀", "https://imghub.redtea.top/", "/mcp", ":8080", "https://imghub.redtea.top/mcp"},
		{"带路径前缀与自定义端点", "https://imghub.redtea.top/bridge/", "/api/mcp", ":8080", "https://imghub.redtea.top/bridge/api/mcp"},
		{"前缀未带协议", "imghub.redtea.top", "/mcp", ":8080", "imghub.redtea.top/mcp"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c := Config{MCPBaseURL: tc.base, MCPPath: tc.path, Addr: tc.addr, MaxBytes: JSDelivrMaxFileBytes}
			if err := c.Validate(); err != nil {
				t.Fatalf("Validate 失败: %v", err)
			}
			if got := c.MCPServiceURL(); got != tc.expect {
				t.Fatalf("MCPServiceURL = %q, 期望 %q", got, tc.expect)
			}
		})
	}
}

func TestLoadConfigReadsMCPBaseURLEnv(t *testing.T) {
	t.Setenv("IMG_HUB_MCP_BASE_URL", "https://imghub.redtea.top/")
	t.Setenv("IMG_HUB_MCP_PATH", "/mcp")
	cfg, err := LoadConfig()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.MCPBaseURL != "https://imghub.redtea.top" {
		t.Fatalf("MCPBaseURL = %q", cfg.MCPBaseURL)
	}
	if got := cfg.MCPServiceURL(); got != "https://imghub.redtea.top/mcp" {
		t.Fatalf("MCPServiceURL = %q", got)
	}
}

func TestLoadConfigPort(t *testing.T) {
	t.Setenv("IMG_HUB_PORT", "8081")
	t.Setenv("IMG_HUB_MCP_BASE_URL", "")
	cfg, err := LoadConfig()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Addr != ":8081" {
		t.Fatalf("Addr = %q，期望 :8081", cfg.Addr)
	}
	if got := cfg.MCPServiceURL(); got != "http://127.0.0.1:8081/mcp" {
		t.Fatalf("MCPServiceURL = %q", got)
	}

	// 兼容旧的 IMG_HUB_ADDR（带或不带冒号）
	t.Setenv("IMG_HUB_PORT", "")
	t.Setenv("IMG_HUB_ADDR", ":8082")
	cfg, err = LoadConfig()
	if err != nil || cfg.Addr != ":8082" {
		t.Fatalf("旧 IMG_HUB_ADDR 兼容失败: %q, %v", cfg.Addr, err)
	}

	t.Setenv("IMG_HUB_ADDR", "8083")
	cfg, err = LoadConfig()
	if err != nil || cfg.Addr != ":8083" {
		t.Fatalf("旧 IMG_HUB_ADDR 纯端口兼容失败: %q, %v", cfg.Addr, err)
	}

	t.Setenv("IMG_HUB_ADDR", "")
	t.Setenv("IMG_HUB_PORT", "not-a-port")
	if _, err := LoadConfig(); err == nil {
		t.Fatal("非法端口应报错")
	}
}

func TestDefaultCommitterIdentity(t *testing.T) {
	cfg, err := LoadConfig()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.CommitterName != "imghub.redtea.top" {
		t.Fatalf("CommitterName = %q，期望 imghub.redtea.top", cfg.CommitterName)
	}
	if cfg.CommitterEmail != "noreply@imghub.redtea.top" {
		t.Fatalf("CommitterEmail = %q", cfg.CommitterEmail)
	}
	gh := NewGitHubClient(AccountConfig{CommitterName: "", CommitterEmail: "", Token: "x"})
	if gh.cfg.CommitterName != "imghub.redtea.top" {
		t.Fatalf("GitHubClient 默认提交者 = %q", gh.cfg.CommitterName)
	}
}
