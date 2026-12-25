package web_test

import (
	"os"
	"regexp"
	"strings"
	"testing"
)

// 防止局部变量遮蔽全局翻译函数 t()，否则切换语言/选择文件时前端会抛 TypeError。
func TestWebAppJSNoTranslatorShadowing(t *testing.T) {
	b, err := os.ReadFile("static/app.js")
	if err != nil {
		t.Fatal(err)
	}
	src := string(b)
	if re := regexp.MustCompile(`\b(?:const|let|var)\s+t\s*=`); re.MatchString(src) {
		t.Fatal("app.js 中存在遮蔽翻译函数 t() 的局部变量声明")
	}
	if !strings.Contains(src, "t('未选择仓库')") {
		t.Fatal("syncTargetLabel 应使用翻译函数 t('未选择仓库')")
	}
}

// 首页/登录页/历史页不加载 htmx，app.js 中直接调用 htmx.* 会在 popstate 时抛 ReferenceError。
func TestWebAppJSNoBareHtmxGlobal(t *testing.T) {
	b, err := os.ReadFile("static/app.js")
	if err != nil {
		t.Fatal(err)
	}
	src := string(b)
	if re := regexp.MustCompile(`(?:^|[^.\w])htmx\.(trigger|ajax|on|process)\b`); re.MatchString(src) {
		t.Fatal("app.js 中存在未防御的全局 htmx.* 调用，应改用 window.htmx?.")
	}
	if !strings.Contains(src, "if (!$('ctx-form')) return;") {
		t.Fatal("popstate 应仅在工作台上下文表单存在时还原状态")
	}
}

// 顶部「上传地址」提示条内容在自身框内居中，顶部栏保持 flex 两端对齐。
func TestWebUploadTargetChipInnerCentered(t *testing.T) {
	b, err := os.ReadFile("static/app.css")
	if err != nil {
		t.Fatal(err)
	}
	css := string(b)
	if !strings.Contains(css, ".upload-target-chip {\n  display: inline-flex; align-items: center; justify-content: center;") {
		t.Fatal("上传地址提示条内容未在框内居中")
	}
}

// 顶部工具栏按「导航 | 账户 | 工具」分组，语言按钮与图标按钮等高，头部两块等高齐平。
func TestWebTopbarGroupedLayout(t *testing.T) {
	cssB, err := os.ReadFile("static/app.css")
	if err != nil {
		t.Fatal(err)
	}
	css := string(cssB)
	for _, page := range []string{"templates/layout.html", "templates/home.html", "templates/history.html"} {
		htmlB, err := os.ReadFile(page)
		if err != nil {
			t.Fatal(err)
		}
		html := string(htmlB)
		for _, want := range []string{
			`class="topbar-group"`, `class="topbar-group topbar-account"`, `class="topbar-group topbar-tools"`,
			`class="topbar-divider"`, `id="theme-toggle"`, `data-modal-open="mcp-doc-modal"`,
			`{{template "frag_mcp_doc.html" .}}`,
		} {
			if !strings.Contains(html, want) {
				t.Fatalf("%s 顶部工具栏缺少分组节点 %q", page, want)
			}
		}
	}
	for _, want := range []string{
		".topbar-group { display: flex; align-items: center; gap: 6px; }",
		".topbar-divider { width: 1px; height: 22px;",
		".topbar .lang-btn, .topbar .btn-sm, .topbar .user-chip { height: 32px; }",
		".cdn-chip { gap: 8px; height: 42px; padding: 0 11px; }",
	} {
		if !strings.Contains(css, want) {
			t.Fatalf("顶部工具栏缺少分组样式 %q", want)
		}
	}
}

// 设置弹窗左侧 tabs 需容纳英文标签（如 Connection & Proxy）且不换行。
func TestWebSettingsTabsNoWrap(t *testing.T) {
	b, err := os.ReadFile("static/app.css")
	if err != nil {
		t.Fatal(err)
	}
	css := string(b)
	if !strings.Contains(css, ".settings-shell {\n  display: grid; grid-template-columns: 204px minmax(0, 1fr);") {
		t.Fatal("设置 tabs 左栏宽度不足")
	}
	if !strings.Contains(css, "white-space: nowrap; transition: .15s;") {
		t.Fatal("设置 tabs 标签应禁止换行")
	}
}

// 历史页顶部工具栏需与工作台保持相同入口（MCP 文档 + 管理员设置），避免切换时图标跳动。
func TestWebHistoryTopbarParity(t *testing.T) {
	histB, err := os.ReadFile("templates/history.html")
	if err != nil {
		t.Fatal(err)
	}
	hist := string(histB)
	for _, want := range []string{
		`data-modal-open="mcp-doc-modal"`, `{{template "frag_mcp_doc.html" .}}`,
		`href="/app/upload#settings"`, `aria-label="{{call $.Tr "设置"}}"`,
	} {
		if !strings.Contains(hist, want) {
			t.Fatalf("历史页顶部工具栏缺少入口 %q", want)
		}
	}
	jsB, err := os.ReadFile("static/app.js")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(jsB), `location.hash === '#settings'`) {
		t.Fatal("app.js 应支持 #settings 自动打开设置弹窗")
	}
}
