package imagehub

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestDocsAndLicense 验证中英文 README 互链及 LICENSE 的版权与公开部署授权条款
func TestDocsAndLicense(t *testing.T) {
	root := filepath.Join("..", "..")
	read := func(name string) string {
		t.Helper()
		b, err := os.ReadFile(filepath.Join(root, name))
		if err != nil {
			t.Fatalf("读取 %s 失败: %v", name, err)
		}
		return string(b)
	}
	zh := read("README.md")
	en := read("README.en.md")
	license := read("LICENSE")

	if !strings.Contains(zh, "[English](README.en.md)") || !strings.HasPrefix(strings.TrimSpace(zh), "# 红茶图床工具箱") {
		t.Fatal("中文 README 缺少英文跳转或品牌标题")
	}
	if !strings.Contains(en, "[简体中文](README.md)") || !strings.HasPrefix(strings.TrimSpace(en), "# Red Tea Image Hub Toolbox") {
		t.Fatal("英文 README 缺少中文跳转或品牌标题")
	}
	for _, keyword := range []string{"快速开始", "功能介绍", "MCP 接入", "配置说明", "许可与授权"} {
		if !strings.Contains(zh, keyword) {
			t.Fatalf("中文 README 缺少章节: %s", keyword)
		}
	}
	for _, keyword := range []string{"Quick Start", "Features", "MCP Integration", "Configuration", "License"} {
		if !strings.Contains(en, keyword) {
			t.Fatalf("英文 README 缺少章节: %s", keyword)
		}
	}
	for _, keyword := range []string{"MIT License", "Copyright (c) 2026 service@redtea.top", "redtea.top", "publicly accessible service", "公开部署"} {
		if !strings.Contains(license, keyword) {
			t.Fatalf("LICENSE 缺少条款: %s", keyword)
		}
	}
	if !strings.Contains(zh, "[LICENSE](LICENSE)") || !strings.Contains(en, "[LICENSE](LICENSE)") {
		t.Fatal("README 应链接到 LICENSE")
	}
}
