package web_test

import (
	"net/http"
	"os"
	"strings"
	"testing"
	"unicode"

	"img-hub/internal/imagehub"
)

func hasHan(s string) bool {
	for _, r := range s {
		if unicode.Is(unicode.Han, r) {
			return true
		}
	}
	return false
}

// TestWebLegalPages 验证关于我们与法律三件套免登录可访问、中英文切换、版权信息与全站入口
func TestWebLegalPages(t *testing.T) {
	r, _ := setup(t, "")
	docs := []struct {
		path    string
		zhTitle string
		enTitle string
	}{
		{"/about", "关于我们", "About Us"},
		{"/terms", "服务条款", "Terms of Service"},
		{"/privacy", "隐私政策", "Privacy Policy"},
		{"/disclaimer", "免责声明", "Disclaimer"},
	}
	for _, d := range docs {
		zh := do(r, http.MethodGet, d.path+"?lang=zh", nil, "")
		if zh.Code != http.StatusOK {
			t.Fatalf("%s 中文页应免登录返回 200，实际 %d", d.path, zh.Code)
		}
		body := zh.Body.String()
		for _, want := range []string{d.zhTitle, "2026-12-25", "service@redtea.top", "© 2026 redtea.top · 红茶图床工具箱", `href="/about"`, `href="/terms"`, `href="/privacy"`, `href="/disclaimer"`} {
			if !strings.Contains(body, want) {
				t.Fatalf("%s 中文页缺少 %q", d.path, want)
			}
		}
		cStart := strings.Index(body, `<div class="legal-content">`)
		cEnd := strings.Index(body, `<footer class="legal-foot">`)
		if cStart < 0 || cEnd <= cStart || strings.Contains(body[cStart:cEnd], "**") || strings.Contains(body[cStart:cEnd], "<h1>") {
			t.Fatalf("%s 中文页残留 Markdown 标记或重复标题", d.path)
		}

		en := do(r, http.MethodGet, d.path+"?lang=en", nil, "")
		if en.Code != http.StatusOK {
			t.Fatalf("%s 英文页应免登录返回 200，实际 %d", d.path, en.Code)
		}
		enBody := en.Body.String()
		if !strings.Contains(enBody, d.enTitle) || !strings.Contains(enBody, "December 25, 2026") || !strings.Contains(enBody, "service@redtea.top") || !strings.Contains(enBody, "© 2026 redtea.top · Red Tea Image Toolbox") {
			t.Fatalf("%s 英文页内容不完整", d.path)
		}
		// 正文区不应夹带中文（语言切换按钮本身含「中文」字样，仅检查正文容器）
		start := strings.Index(enBody, `<div class="legal-content">`)
		end := strings.Index(enBody, `<footer class="legal-foot">`)
		if start < 0 || end <= start || hasHan(enBody[start:end]) {
			t.Fatalf("%s 英文正文含中文或缺少正文容器", d.path)
		}
	}

	// 首页与登录页应提供关于我们、三件套入口与版权信息
	for _, page := range []string{"/", "/app/login"} {
		w := do(r, http.MethodGet, page, nil, "")
		body := w.Body.String()
		for _, want := range []string{`href="/about"`, `href="/terms"`, `href="/privacy"`, `href="/disclaimer"`, "© 2026 redtea.top · 红茶图床工具箱"} {
			if !strings.Contains(body, want) {
				t.Fatalf("%s 缺少站点信息入口或版权信息 %s", page, want)
			}
		}
	}
	// 注册页与设置密码页模板同样应包含版权与站点信息片段
	for _, tpl := range []string{"templates/register.html", "templates/set-password.html"} {
		raw, err := os.ReadFile(tpl)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(raw), `{{template "frag_copyright.html" .}}`) || !strings.Contains(string(raw), `{{template "frag_legal_links.html" .}}`) {
			t.Fatalf("%s 缺少版权或站点信息片段", tpl)
		}
	}

	admin := loginAs(t, r, "admin", imagehub.DefaultAdminPassword)
	workbench := doWithCookie(r, http.MethodGet, "/app/upload", "", "", admin).Body.String()
	for _, want := range []string{`href="/about"`, `href="/terms"`, `href="/privacy"`, `href="/disclaimer"`, "© 2026 redtea.top · 红茶图床工具箱"} {
		if !strings.Contains(workbench, want) {
			t.Fatalf("工作台侧栏缺少站点信息入口或版权信息 %s", want)
		}
	}
}
