package web_test

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"img-hub/internal/imagehub"
)

// visibleBodyHTML 去掉内嵌 i18n 词典（键为中文）后再检查英文页面文案。
func visibleBodyHTML(s string) string {
	if i := strings.Index(s, "window.__IMG_HUB_I18N__"); i >= 0 {
		if end := strings.Index(s[i:], "</script>"); end >= 0 {
			s = s[:i] + s[i+end+len("</script>"):]
		}
	}
	return s
}

func TestWebSEOAndShareMeta(t *testing.T) {
	r, _ := setup(t, "")
	for _, path := range []string{"/", "/about", "/terms", "/privacy", "/disclaimer", "/app/login"} {
		w := do(r, http.MethodGet, path, nil, "")
		if w.Code != http.StatusOK {
			t.Fatalf("%s = %d", path, w.Code)
		}
		body := w.Body.String()
		for _, want := range []string{
			`<link rel="canonical" href="`,
			`<meta property="og:title"`,
			`<meta property="og:image" content="`,
			`<meta name="twitter:card" content="summary_large_image">`,
			`<script type="application/ld+json">`,
		} {
			if !strings.Contains(body, want) {
				t.Fatalf("%s 缺少 SEO 元信息 %q", path, want)
			}
		}
	}
	en := do(r, http.MethodGet, "/about?lang=en", nil, "").Body.String()
	if !strings.Contains(en, `"inLanguage":"en"`) || strings.Contains(visibleBodyHTML(en), "红茶") {
		t.Fatalf("英文页 JSON-LD 含中文或语言标记错误")
	}

	robots := do(r, http.MethodGet, "/robots.txt", nil, "")
	if robots.Code != http.StatusOK || !strings.Contains(robots.Body.String(), "Disallow: /app/") ||
		!strings.Contains(robots.Body.String(), "Sitemap:") {
		t.Fatalf("robots.txt 异常: %d %s", robots.Code, robots.Body.String())
	}
	sitemap := do(r, http.MethodGet, "/sitemap.xml", nil, "")
	if sitemap.Code != http.StatusOK || !strings.Contains(sitemap.Body.String(), "<urlset") ||
		!strings.Contains(sitemap.Body.String(), "/about") {
		t.Fatalf("sitemap.xml 异常: %d %s", sitemap.Code, sitemap.Body.String())
	}
	og := do(r, http.MethodGet, "/og.png", nil, "")
	if og.Code != http.StatusOK || og.Header().Get("Content-Type") != "image/png" ||
		!strings.HasPrefix(og.Body.String(), "\x89PNG") {
		t.Fatalf("og.png 异常: %d %s", og.Code, og.Header().Get("Content-Type"))
	}
}

func TestWebAttributionAndClientEvents(t *testing.T) {
	r, fake, svc := setupWithService(t, "")
	_ = fake

	// 首访带 UTM 参数，归因应写入匿名 cookie
	first := do(r, http.MethodGet, "/?utm_source=reddit&utm_medium=social&utm_campaign=launch", nil, "")
	if first.Code != http.StatusOK {
		t.Fatalf("首页 = %d", first.Code)
	}
	cookies := first.Result().Cookies()
	var vid, attr *http.Cookie
	for i := range cookies {
		switch cookies[i].Name {
		case "img_hub_vid":
			vid = cookies[i]
		case "img_hub_attr":
			attr = cookies[i]
		}
	}
	if vid == nil || len(vid.Value) != 32 || attr == nil {
		t.Fatalf("匿名访客或归因 cookie 未设置: %+v", cookies)
	}

	// 后续访问沿用首访来源
	req := httptest.NewRequest(http.MethodGet, "/app/login", nil)
	req.AddCookie(vid)
	req.AddCookie(attr)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("登录页 = %d", w.Code)
	}

	// 前端交互埋点：白名单事件生效，非法事件丢弃
	form := url.Values{"name": {"cta_upload"}}
	ev := httptest.NewRequest(http.MethodPost, "/app/event", strings.NewReader(form.Encode()))
	ev.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	ev.AddCookie(vid)
	ev.AddCookie(attr)
	evrec := httptest.NewRecorder()
	r.ServeHTTP(evrec, ev)
	if evrec.Code != http.StatusNoContent {
		t.Fatalf("埋点接口 = %d", evrec.Code)
	}
	bad := url.Values{"name": {"page_view"}}
	ev2 := httptest.NewRequest(http.MethodPost, "/app/event", strings.NewReader(bad.Encode()))
	ev2.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	r.ServeHTTP(httptest.NewRecorder(), ev2)

	svc.FlushAnalytics()
	sum, err := svc.AnalyticsSummary(30)
	if err != nil {
		t.Fatal(err)
	}
	if sum.PageViews < 2 || sum.Visitors != 1 {
		t.Fatalf("page_view 统计异常: pv=%d uv=%d", sum.PageViews, sum.Visitors)
	}
	if len(sum.Sources) != 1 || sum.Sources[0].Key != "reddit" || sum.Sources[0].SharePct != 100 {
		t.Fatalf("UTM 归因异常: %+v", sum.Sources)
	}
	if len(sum.Funnel) < 2 || sum.Funnel[1].Name != "cta_upload" || sum.Funnel[1].Visitors != 1 {
		t.Fatalf("前端事件未进入漏斗: %+v", sum.Funnel)
	}
}

func TestWebAnalyticsDashboardPermissionsAndI18N(t *testing.T) {
	r, _, svc := setupWithService(t, "")
	if err := svc.SetAccountMode(nil, true); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.CreateSystemUser(imagehub.CreateUserArgs{
		Username: "member@example.com", Email: "member@example.com", Password: "secret123", IsAdmin: false,
	}); err != nil {
		t.Fatal(err)
	}

	if w := do(r, http.MethodGet, "/app/analytics", nil, ""); w.Code != http.StatusFound {
		t.Fatalf("未登录访问分析页应跳转登录，实际 %d", w.Code)
	}
	admin := loginAs(t, r, "admin", imagehub.DefaultAdminPassword)
	w := doWithCookie(r, http.MethodGet, "/app/analytics", "", "", admin)
	if w.Code != http.StatusOK {
		t.Fatalf("管理员访问分析页 = %d: %s", w.Code, w.Body.String()[:200])
	}
	body := w.Body.String()
	for _, want := range []string{"站点分析", "页面浏览", "独立访客", "转化漏斗", "近 30 天", "仅记录匿名访客标识"} {
		if !strings.Contains(body, want) {
			t.Fatalf("中文分析页缺少 %q", want)
		}
	}
	en := doWithCookie(r, http.MethodGet, "/app/analytics?lang=en", "", "", admin).Body.String()
	for _, want := range []string{"Analytics", "Page views", "Unique visitors", "Conversion funnel", "Last 30 days"} {
		if !strings.Contains(en, want) {
			t.Fatalf("英文分析页缺少 %q", want)
		}
	}
	if strings.Contains(visibleBodyHTML(en), "转化漏斗") {
		t.Fatal("英文分析页残留中文")
	}

	member := loginAs(t, r, "member@example.com", "secret123")
	if w := doWithCookie(r, http.MethodGet, "/app/analytics", "", "", member); w.Code != http.StatusForbidden {
		t.Fatalf("普通用户访问分析页应 403，实际 %d", w.Code)
	}
}

// TestWebClientEventAnonymousInAccountMode 验证开启账号模式后，未登录访客仍可上报匿名交互事件
func TestWebClientEventAnonymousInAccountMode(t *testing.T) {
	r, _, svc := setupWithService(t, "")
	if err := svc.SetAccountMode(nil, true); err != nil {
		t.Fatal(err)
	}
	first := do(r, http.MethodGet, "/", nil, "")
	var vid, attr *http.Cookie
	for _, c := range first.Result().Cookies() {
		switch c.Name {
		case "img_hub_vid":
			vid = c
		case "img_hub_attr":
			attr = c
		}
	}
	if vid == nil || attr == nil {
		t.Fatal("匿名 Cookie 未设置")
	}
	form := url.Values{"name": {"mcp_doc_open"}}
	req := httptest.NewRequest(http.MethodPost, "/app/event", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.AddCookie(vid)
	req.AddCookie(attr)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	if w.Code != http.StatusNoContent {
		t.Fatalf("未登录匿名埋点应 204，实际 %d", w.Code)
	}
	svc.FlushAnalytics()
	sum, err := svc.AnalyticsSummary(30)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, s := range sum.Funnel {
		if s.Name == "cta_upload" {
			found = true
		}
	}
	if !found {
		t.Fatal("漏斗结构异常")
	}
}
