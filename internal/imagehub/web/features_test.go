package web_test

import (
	"bytes"
	"context"
	"image"
	"image/color"
	"image/png"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"testing"

	"img-hub/internal/imagehub"
)

// 登录与登出全部收敛到 /app 命名空间，旧 /ui/login、/ui/logout 不再暴露
func TestWebLoginOnlyUnderApp(t *testing.T) {
	r, _ := setup(t, "secret")
	for _, p := range []string{"/ui/login", "/ui/logout"} {
		if w := do(r, http.MethodGet, p, nil, ""); w.Code != http.StatusNotFound {
			t.Fatalf("旧路由 %s 应返回 404，实际 %d", p, w.Code)
		}
	}
	w := do(r, http.MethodGet, "/app/login", nil, "")
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `action="/app/login"`) {
		t.Fatalf("GET /app/login 异常: %d", w.Code)
	}
	req := httptest.NewRequest(http.MethodGet, "/app/upload", nil)
	req.Header.Set("HX-Request", "true")
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized || rec.Header().Get("HX-Redirect") != "/app/login" {
		t.Fatalf("HX 未登录应重定向到 /app/login: %d %q", rec.Code, rec.Header().Get("HX-Redirect"))
	}
	w = do(r, http.MethodPost, "/app/login", strings.NewReader("token=secret"), "application/x-www-form-urlencoded")
	if w.Code != http.StatusFound || w.Header().Get("Location") != "/app/upload" {
		t.Fatalf("令牌登录异常: %d %s", w.Code, w.Header().Get("Location"))
	}
	cookie := w.Result().Cookies()[0]
	w = doWithCookie(r, http.MethodGet, "/app/logout", "", "", cookie)
	if w.Code != http.StatusFound || w.Header().Get("Location") != "/" {
		t.Fatalf("登出应回到首页 /: %d %s", w.Code, w.Header().Get("Location"))
	}
}

// 首页文案、品牌链接首页与中英文切换
func TestWebHomeCopyBrandAndI18N(t *testing.T) {
	r, _, svc := setupWithService(t, "")
	admin := loginAs(t, r, "admin", imagehub.DefaultAdminPassword)
	doWithCookie(r, http.MethodPost, "/app/settings/account-mode", "enabled=on", "application/x-www-form-urlencoded", admin)

	zh := do(r, http.MethodGet, "/", nil, "").Body.String()
	if strings.Count(zh, `>去上传</a>`) != 2 {
		t.Fatalf("首页两个入口均应显示「去上传」: %s", zh[:min(len(zh), 800)])
	}
	for _, gone := range []string{">登录使用<", ">登录并开始上传<", "Web 工作台仅在", "href=\"/app/login\""} {
		if strings.Contains(zh, gone) {
			t.Fatalf("首页仍包含不该出现的文案或链接 %q", gone)
		}
	}
	for _, want := range []string{
		`<a class="brand" href="/"`, `<html lang="zh"`, `/app/lang?lang=en`,
	} {
		if !strings.Contains(zh, want) {
			t.Fatalf("首页缺少 %q", want)
		}
	}

	en := do(r, http.MethodGet, "/?lang=en", nil, "").Body.String()
	for _, want := range []string{
		`<html lang="en"`, ">Go to Upload</a>", "Powered by GitHub",
		"Upload files and get", "shareable global links", "/app/lang?lang=zh",
	} {
		if !strings.Contains(en, want) {
			t.Fatalf("英文首页缺少 %q", want)
		}
	}
	enVisible := strings.Join(strings.Split(en, "<script>")[1:], "")
	for _, block := range strings.Split(enVisible, "</script>") {
		enVisible = strings.ReplaceAll(enVisible, "<script>"+block+"</script>", "")
	}
	if strings.Contains(en, ">登录并开始上传<") || strings.Contains(en, "Web 工作台仅在") {
		t.Fatal("英文首页仍含中文文案")
	}

	// 语言切换 cookie 与跳转
	w := do(r, http.MethodGet, "/app/lang?lang=en&next="+url.QueryEscape("/app/upload"+repoCtx), nil, "")
	if w.Code != http.StatusFound || w.Header().Get("Location") != "/app/upload"+repoCtx {
		t.Fatalf("语言切换跳转异常: %d %s", w.Code, w.Header().Get("Location"))
	}
	langCookie := w.Result().Cookies()[0]
	if langCookie.Name != "img_hub_lang" || langCookie.Value != "en" {
		t.Fatalf("语言 cookie 未设置: %+v", langCookie)
	}
	appEn := doWithCookie(r, http.MethodGet, "/app/upload"+repoCtx, "", "", admin, langCookie).Body.String()
	for _, want := range []string{
		`<html lang="en"`, ">Resources</h3>", ">Upload target<", ">CDN mirror<",
		"Upload files\n              </button>", "Toggle light/dark theme", "MCP Integration",
	} {
		if !strings.Contains(appEn, want) {
			t.Fatalf("英文工作台缺少 %q", want)
		}
	}
	appVisible := appEn
	for {
		start := strings.Index(appVisible, "<script>")
		if start < 0 {
			break
		}
		end := strings.Index(appVisible[start:], "</script>")
		if end < 0 {
			break
		}
		appVisible = appVisible[:start] + appVisible[start+end+len("</script>"):]
	}
	if strings.Contains(appVisible, "资源导航") || strings.Contains(appVisible, "上传地址") {
		t.Fatal("英文工作台仍渲染中文标签")
	}
	if !strings.Contains(appEn, "<h4>Conversion jobs</h4>") || strings.Contains(appEn, "<h4>转换任务</h4>") {
		t.Fatal("英文设置弹窗「转换任务」标题未翻译")
	}
	visibleNoLangBtn := regexp.MustCompile(`(?s)<a\s+class="lang-btn[^>]*>.*?</a>`).ReplaceAllString(appVisible, "")
	if han.MatchString(visibleNoLangBtn) {
		for _, line := range strings.Split(visibleNoLangBtn, "\n") {
			if han.MatchString(line) {
				t.Fatalf("英文工作台仍渲染未翻译的中文: %s", strings.TrimSpace(line))
			}
		}
	}
	if strings.Contains(appVisible, ">不生成<") || !strings.Contains(appEn, `id="thumb-label">Disabled<`) {
		t.Fatal("英文工作台缩略图下拉值仍显示中文「不生成」")
	}
	// 登录页与账号管理页同样支持英文
	loginEn := do(r, http.MethodGet, "/app/login?lang=en", nil, "").Body.String()
	if !strings.Contains(loginEn, ">Sign in</button>") || !strings.Contains(loginEn, `action="/app/login"`) {
		t.Fatal("英文登录页异常")
	}
	usersEn := doWithCookie(r, http.MethodGet, "/app/users?lang=en", "", "", admin).Body.String()
	if !strings.Contains(usersEn, ">System users</h2>") || !strings.Contains(usersEn, "New user</button>") {
		t.Fatal("英文账号管理页异常")
	}
	// 切回中文时应清理回跳地址中的 lang 参数，避免覆盖语言 cookie
	w = do(r, http.MethodGet, "/app/lang?lang=zh&next="+url.QueryEscape("/?lang=en"), nil, "")
	if w.Code != http.StatusFound || w.Header().Get("Location") != "/" {
		t.Fatalf("切回中文的回跳地址应去掉 lang 参数: %d %q", w.Code, w.Header().Get("Location"))
	}
	_ = svc
}

// 未开启账号模式时隐藏系统账号管理入口并禁用相关页面，开启后恢复
func TestWebUserManagementOnlyInAccountMode(t *testing.T) {
	r, _ := setup(t, "")
	admin := loginAs(t, r, "admin", imagehub.DefaultAdminPassword)
	before := doWithCookie(r, http.MethodGet, "/app/upload", "", "", admin).Body.String()
	if strings.Contains(before, `href="/app/users"`) {
		t.Fatal("未开启账号模式时不应展示账号管理按钮")
	}
	if w := doWithCookie(r, http.MethodGet, "/app/users", "", "", admin); w.Code != http.StatusNotFound {
		t.Fatalf("未开启账号模式访问 /app/users 应 404，实际 %d", w.Code)
	}
	if w := doWithCookie(r, http.MethodPost, "/app/users", "username=x&password=123456", "application/x-www-form-urlencoded", admin); w.Code != http.StatusNotFound {
		t.Fatalf("未开启账号模式创建系统账号应 404，实际 %d", w.Code)
	}
	doWithCookie(r, http.MethodPost, "/app/settings/account-mode", "enabled=on", "application/x-www-form-urlencoded", admin)
	after := doWithCookie(r, http.MethodGet, "/app/upload", "", "", admin).Body.String()
	if !strings.Contains(after, `href="/app/users"`) {
		t.Fatal("开启账号模式后应展示账号管理按钮")
	}
	if w := doWithCookie(r, http.MethodGet, "/app/users", "", "", admin); w.Code != http.StatusOK {
		t.Fatalf("开启账号模式后 /app/users 应 200，实际 %d", w.Code)
	}
}

// 上传 / 转换记录按系统账号隔离，分页展示并支持中英文
func TestWebActivityRecords(t *testing.T) {
	r, fake, svc := setupWithService(t, "")
	admin := loginAs(t, r, "admin", imagehub.DefaultAdminPassword)
	doWithCookie(r, http.MethodPost, "/app/settings/account-mode", "enabled=on", "application/x-www-form-urlencoded", admin)
	form := url.Values{
		"convert_format": {"webp"}, "thumb_enabled": {"true"},
		"thumb_max_width": {"64"}, "thumb_max_height": {"64"}, "thumb_fit": {"contain"},
	}
	if w := doWithCookie(r, http.MethodPost, "/app/settings/transform", form.Encode(), "application/x-www-form-urlencoded", admin); w.Code != http.StatusNoContent {
		t.Fatalf("保存转换配置失败: %d", w.Code)
	}

	img := image.NewRGBA(image.Rect(0, 0, 120, 80))
	for y := 0; y < 80; y++ {
		for x := 0; x < 120; x++ {
			img.Set(x, y, color.RGBA{R: 200, G: uint8(x * 2), B: uint8(y * 3), A: 255})
		}
	}
	var pngBuf bytes.Buffer
	if err := png.Encode(&pngBuf, img); err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	fw, _ := mw.CreateFormFile("files", "activity.png")
	fw.Write(pngBuf.Bytes())
	mw.WriteField("owner", "acme")
	mw.WriteField("repo", "pics")
	mw.Close()
	req := httptest.NewRequest(http.MethodPost, "/app/upload", &buf)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	req.AddCookie(admin)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "activity.webp") {
		t.Fatalf("上传失败: %d %s", w.Code, w.Body.String()[:min(len(w.Body.String()), 500)])
	}
	fake.mu.Lock()
	_, hasMain := fake.files["activity.webp"]
	_, hasThumb := fake.files["activity_thumb.webp"]
	fake.mu.Unlock()
	if !hasMain || !hasThumb {
		t.Fatal("转换主文件与缩略图未写入")
	}

	var uploads, converts []imagehub.Activity
	if err := svc.DB().Where("kind = ?", "upload").Find(&uploads).Error; err != nil {
		t.Fatal(err)
	}
	if err := svc.DB().Where("kind = ?", "convert").Order("id asc").Find(&converts).Error; err != nil {
		t.Fatal(err)
	}
	if len(uploads) != 1 || uploads[0].Status != "success" || uploads[0].Filename != "activity.png" || uploads[0].URL == "" {
		t.Fatalf("上传记录异常: %+v", uploads)
	}
	if len(converts) != 2 {
		t.Fatalf("应记录格式转换与缩略图两条转换记录，实际 %d: %+v", len(converts), converts)
	}
	if converts[0].ConvertFormat != "WEBP" || converts[0].ThumbEnabled {
		t.Fatalf("格式转换记录异常: %+v", converts[0])
	}
	if !converts[1].ThumbEnabled || converts[1].ThumbSize != 64 || converts[1].ThumbFit != "contain" {
		t.Fatalf("缩略图转换记录异常: %+v", converts[1])
	}

	up := doWithCookie(r, http.MethodGet, "/app/activity?kind=upload", "", "", admin).Body.String()
	for _, want := range []string{`data-activity-kind="upload"`, `data-activity-kind="convert"`, "activity.png", "acme/pics"} {
		if !strings.Contains(up, want) {
			t.Fatalf("上传记录弹窗缺少 %q", want)
		}
	}
	conv := doWithCookie(r, http.MethodGet, "/app/activity?kind=convert", "", "", admin).Body.String()
	for _, want := range []string{"WebP 缩略图", "64p", "等比缩放", "PNG → WEBP"} {
		if !strings.Contains(conv, want) {
			t.Fatalf("转换记录弹窗缺少 %q", want)
		}
	}
	convEn := doWithCookie(r, http.MethodGet, "/app/activity?kind=convert&lang=en", "", "", admin).Body.String()
	for _, want := range []string{"Upload history", "Conversion history", "WebP thumbnail", "Contain"} {
		if !strings.Contains(convEn, want) {
			t.Fatalf("英文转换记录缺少 %q", want)
		}
	}

	// 其他系统账号看不到 admin 的记录
	create := url.Values{"username": {"alice"}, "password": {"alice-pass-123"}}
	if w := doWithCookie(r, http.MethodPost, "/app/users", create.Encode(), "application/x-www-form-urlencoded", admin); w.Code != http.StatusNoContent {
		t.Fatalf("创建 alice 失败: %d", w.Code)
	}
	alice := loginAs(t, r, "alice", "alice-pass-123")
	other := doWithCookie(r, http.MethodGet, "/app/activity?kind=upload", "", "", alice).Body.String()
	if strings.Contains(other, "activity.png") || !strings.Contains(other, "暂无上传记录") {
		t.Fatal("系统账号之间的上传/转换记录未隔离")
	}

	// 失败上传也会落入上传记录
	bad := doWithCookie(r, http.MethodPost, "/app/upload", "", "", admin)
	if !strings.Contains(bad.Body.String(), "请先从左侧选择一个仓库") {
		t.Fatalf("无仓库上传应被拒绝: %s", bad.Body.String()[:min(len(bad.Body.String()), 400)])
	}
	var failed int64
	_ = svc.DB().Model(&imagehub.Activity{}).Where("kind = ? AND status = ?", "upload", "failed").Count(&failed)
	if failed < 1 {
		t.Fatal("失败上传未写入记录")
	}
}

// 单文件上限默认 20 MB（对齐 jsDelivr），管理员可在后台运行参数中实时调整
func TestWebMaxBytesAdminSetting(t *testing.T) {
	r, _, svc := setupWithService(t, "")
	admin := loginAs(t, r, "admin", imagehub.DefaultAdminPassword)
	if got := svc.MaxBytes(); got != 20<<20 {
		t.Fatalf("默认单文件上限 = %d，期望 20 MB", got)
	}
	page := doWithCookie(r, http.MethodGet, "/app/upload"+repoCtx, "", "", admin).Body.String()
	if !strings.Contains(page, "单文件 ≤ 20 MB") || !strings.Contains(page, `id="max-bytes-input"`) {
		t.Fatal("运行参数缺少单文件上限配置入口")
	}

	form := url.Values{"max_bytes_mb": {"50"}}
	w := doWithCookie(r, http.MethodPost, "/app/settings/max-bytes", form.Encode(), "application/x-www-form-urlencoded", admin)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "已设置单文件上限为 50 MB") ||
		!strings.Contains(w.Body.String(), `id="max-bytes-hint"`) {
		t.Fatalf("保存单文件上限失败: %d %s", w.Code, w.Body.String())
	}
	if got := svc.MaxBytes(); got != 50<<20 {
		t.Fatalf("后台设置后上限 = %d，期望 50 MB", got)
	}
	page = doWithCookie(r, http.MethodGet, "/app/upload"+repoCtx, "", "", admin).Body.String()
	if !strings.Contains(page, "单文件 ≤ 50 MB") || !strings.Contains(page, `value="50"`) {
		t.Fatal("页面未同步新的单文件上限")
	}

	invalid := url.Values{"max_bytes_mb": {"101"}}
	w = doWithCookie(r, http.MethodPost, "/app/settings/max-bytes", invalid.Encode(), "application/x-www-form-urlencoded", admin)
	if !strings.Contains(w.Body.String(), "1 ~ 100 MB") || svc.MaxBytes() != 50<<20 {
		t.Fatalf("超范围上限应被拒绝: %s", w.Body.String())
	}
}

// 主题 cookie 由服务端首帧直出，首页不放历史记录入口。
func TestWebThemeCookieAndHomeNav(t *testing.T) {
	r, _, _ := setupWithService(t, "")
	admin := loginAs(t, r, "admin", imagehub.DefaultAdminPassword)
	theme := &http.Cookie{Name: "img_hub_theme", Value: "light"}

	for _, target := range []string{"/", "/app/login", "/app/upload", "/app/history"} {
		body := doWithCookie(r, http.MethodGet, target, "", "", admin, theme).Body.String()
		if !strings.Contains(body, `data-theme="light"`) {
			t.Fatalf("%s 未按 cookie 首帧直出浅色主题", target)
		}
	}
	home := doWithCookie(r, http.MethodGet, "/", "", "", admin, theme).Body.String()
	if strings.Contains(home, `href="/app/history"`) {
		t.Fatal("首页顶部栏不应出现历史记录入口")
	}
}


// 左侧导航新增入口醒目、无账号时禁用「+ 仓库」；添加账号弹窗展示 WebP 指南；MCP 复制按钮与标题两端对齐。
func TestWebNavActionsGuideAndMcpCopyLayout(t *testing.T) {
	r, _, svc := setupWithSeed(t, "", false)
	admin := loginAs(t, r, "admin", imagehub.DefaultAdminPassword)

	nav := doWithCookie(r, http.MethodGet, "/app/navigator", "", "", admin).Body.String()
	compact := strings.Join(strings.Fields(nav), " ")
	if !strings.Contains(compact, `class="btn btn-primary btn-sm nav-add-btn"`) {
		t.Fatal("「+ 账号」未使用醒目主按钮样式")
	}
	headStart := strings.Index(nav, `class="nav-head-actions"`)
	headEnd := strings.Index(nav, `class="nav-tree"`)
	if headStart < 0 || headEnd <= headStart || strings.Contains(nav[headStart:headEnd], "<svg") {
		t.Fatal("导航新增按钮不应同时显示图标加号与文字加号")
	}
	if !strings.Contains(compact, `nav-add-repo" data-modal-open="modal-repo" disabled`) {
		t.Fatalf("无账号时「+ 仓库」应禁用: %s", compact[:min(len(compact), 900)])
	}
	if !strings.Contains(nav, `data-modal-open="modal-account"`) || !strings.Contains(nav, "暂无账号") {
		t.Fatal("空状态缺少添加账号入口")
	}

	if _, err := svc.CreateAccount(imagehub.WithUserID(context.Background(), 1), imagehub.CreateAccountArgs{
		Name: "work", Token: "test-token",
	}); err != nil {
		t.Fatal(err)
	}
	nav = doWithCookie(r, http.MethodGet, "/app/navigator", "", "", admin).Body.String()
	compact = strings.Join(strings.Fields(nav), " ")
	if strings.Contains(compact, `nav-add-repo" disabled`) {
		t.Fatal("有账号后「+ 仓库」仍被禁用")
	}

	page := doWithCookie(r, http.MethodGet, "/app/upload", "", "", admin).Body.String()
	accountStart := strings.Index(page, `id="modal-account"`)
	repoStart := strings.Index(page, `id="modal-repo"`)
	if accountStart < 0 || repoStart <= accountStart {
		t.Fatal("未找到添加账号弹窗")
	}
	accountModal := page[accountStart:repoStart]
	if !strings.Contains(accountModal, `src="/static/guide.webp"`) || !strings.Contains(accountModal, `data-modal-open="guide-zoom"`) {
		t.Fatal("添加账号弹窗缺少 WebP 指南预览与放大入口")
	}
	if !strings.Contains(page, `id="guide-zoom"`) {
		t.Fatal("缺少指南放大弹窗")
	}
	mcpStart := strings.Index(page, `mcp-config-head`)
	if mcpStart < 0 || mcpStart > strings.Index(page, `id="mcp-config-example"`) {
		t.Fatal("MCP 复制按钮未与配置标题同行")
	}

	img := do(r, http.MethodGet, "/static/guide.webp", nil, "")
	if img.Code != http.StatusOK || img.Header().Get("Content-Type") != "image/webp" {
		t.Fatalf("guide.webp 静态资源异常: %d %s", img.Code, img.Header().Get("Content-Type"))
	}
	if old := do(r, http.MethodGet, "/static/guide.jpg", nil, ""); old.Code != http.StatusNotFound {
		t.Fatalf("旧 guide.jpg 不应继续提供: %d", old.Code)
	}
}
