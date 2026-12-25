package web_test

import (
	"bytes"
	"context"
	"encoding/base64"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"img-hub/internal/imagehub"
)

func loginAs(t *testing.T, r *gin.Engine, username, password string) *http.Cookie {
	t.Helper()
	form := url.Values{"username": {username}, "password": {password}}
	w := do(r, http.MethodPost, "/app/login", strings.NewReader(form.Encode()), "application/x-www-form-urlencoded")
	if w.Code != http.StatusFound {
		t.Fatalf("登录 %s 失败: %d %s", username, w.Code, w.Body.String())
	}
	for _, c := range w.Result().Cookies() {
		if c.Name == "img_hub_session" {
			return c
		}
	}
	t.Fatal("登录未下发会话 Cookie")
	return nil
}

func doWithCookie(r *gin.Engine, method, target string, body string, contentType string, cookies ...*http.Cookie) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, target, strings.NewReader(body))
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	for _, cookie := range cookies {
		if cookie != nil {
			req.AddCookie(cookie)
		}
	}
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	return w
}

func TestWebUploadAddressCDNSelectAndMCPDoc(t *testing.T) {
	r, _ := setup(t, "")
	w := do(r, http.MethodGet, "/app/upload"+repoCtx+"&path=blog/2026", nil, "")
	html := w.Body.String()
	for _, want := range []string{
		`id="upload-target-label">acme/pics/blog/2026`,
		`id="cdn-select"`, `id="cdn-menu"`, `id="cdn-current-url"`, `data-cdn-url=`,
		`data-modal-open="mcp-doc-modal"`, `id="mcp-doc-modal"`, `id="mcp-token"`,
		`id="account-mode-switch"`, `id="account-mode-status-tag"`,
		`上传目录跟随当前浏览路径`,
	} {
		if !strings.Contains(html, want) {
			t.Fatalf("首页缺少 %q", want)
		}
	}
	if strings.Contains(html, `id="target-label"`) || strings.Contains(html, `id="upload-path-label"`) {
		t.Fatal("旧的目标/上传目录标签仍存在")
	}
}

func TestWebAccountModeAndUserIsolation(t *testing.T) {
	r, fake := setup(t, "")
	adminCookie := loginAs(t, r, "admin", imagehub.DefaultAdminPassword)

	// 开启多账号模式
	form := url.Values{"enabled": {"on"}}
	w := doWithCookie(r, http.MethodPost, "/app/settings/account-mode", form.Encode(), "application/x-www-form-urlencoded", adminCookie)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "已开启多账号模式") {
		t.Fatalf("开启账号模式失败: %d %s", w.Code, w.Body.String())
	}
	// 未登录访问首页应跳转登录页
	w = do(r, http.MethodGet, "/app/upload", nil, "")
	if w.Code != http.StatusFound || w.Header().Get("Location") != "/app/login" {
		t.Fatalf("多账号模式未登录应跳转登录: %d %s", w.Code, w.Header().Get("Location"))
	}
	loginPage := do(r, http.MethodGet, "/app/login", nil, "").Body.String()
	if !strings.Contains(loginPage, `name="username"`) || !strings.Contains(loginPage, `name="password"`) {
		t.Fatal("登录页缺少用户名/密码表单")
	}

	// 管理员创建第二个系统账号
	newForm := url.Values{"username": {"alice"}, "password": {"alice-pwd"}, "view_mode": {"list"}, "cdn_base": {"https://cdn.jsdmirror.com"}}
	w = doWithCookie(r, http.MethodPost, "/app/users", newForm.Encode(), "application/x-www-form-urlencoded", adminCookie)
	if w.Header().Get("HX-Refresh") != "true" {
		t.Fatalf("创建系统账号失败: %d %s", w.Code, w.Body.String())
	}

	// 管理员账号管理页面（分页）包含 admin 与 alice
	w = doWithCookie(r, http.MethodGet, "/app/users", "", "", adminCookie)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "alice") || !strings.Contains(w.Body.String(), "admin") {
		t.Fatalf("账号管理页异常: %d %s", w.Code, w.Body.String())
	}

	// alice 登录：看不到管理员的 GitHub 账号/仓库，默认使用自己的列表视图与 CDN 镜像
	aliceCookie := loginAs(t, r, "alice", "alice-pwd")
	aliceHome := doWithCookie(r, http.MethodGet, "/app/upload"+repoCtx, "", "", aliceCookie).Body.String()
	if strings.Contains(aliceHome, "acme/pics") || strings.Contains(aliceHome, "existing.png") {
		t.Fatal("系统账号之间 GitHub 仓库未隔离")
	}
	if !strings.Contains(aliceHome, `data-view="list"`) || !strings.Contains(aliceHome, "https://cdn.jsdmirror.com") {
		t.Fatal("系统账号预览模式/CDN 设置未生效")
	}
	// alice 可独立添加同名或不同 GitHub 账号与仓库
	accForm := url.Values{"name": {"alice-gh"}, "token": {"alice-token"}, "api_base": {fake.URL}}
	w = doWithCookie(r, http.MethodPost, "/app/accounts", accForm.Encode(), "application/x-www-form-urlencoded", aliceCookie)
	if w.Header().Get("HX-Refresh") != "true" || !strings.Contains(w.Body.String(), "alice-gh") {
		t.Fatalf("alice 添加 GitHub 账号失败: %d %s", w.Code, w.Body.String())
	}
	// 管理员看不到 alice 的 GitHub 账号
	adminHome := doWithCookie(r, http.MethodGet, "/app/upload"+repoCtx, "", "", adminCookie).Body.String()
	if strings.Contains(adminHome, `data-account="alice-gh"`) {
		t.Fatal("管理员界面泄露了其他系统账号的 GitHub 账号")
	}

	// 非管理员不能访问账号管理页面
	w = doWithCookie(r, http.MethodGet, "/app/users", "", "", aliceCookie)
	if w.Code != http.StatusForbidden {
		t.Fatalf("普通用户访问账号管理页应 403，实际 %d", w.Code)
	}

	// 修改密码后旧密码失效
	pwdForm := url.Values{"id": {"2"}, "password": {"alice-new-pwd"}}
	w = doWithCookie(r, http.MethodPost, "/app/users/password", pwdForm.Encode(), "application/x-www-form-urlencoded", adminCookie)
	if w.Header().Get("HX-Refresh") != "true" {
		t.Fatalf("修改密码失败: %d %s", w.Code, w.Body.String())
	}
	bad := do(r, http.MethodPost, "/app/login", strings.NewReader(url.Values{"username": {"alice"}, "password": {"alice-pwd"}}.Encode()), "application/x-www-form-urlencoded")
	if bad.Code != http.StatusUnauthorized {
		t.Fatalf("旧密码应失效，实际 %d", bad.Code)
	}
	loginAs(t, r, "alice", "alice-new-pwd")
}

func TestWebLoginSessionLastsSevenDays(t *testing.T) {
	r, _ := setup(t, "")
	cookie := loginAs(t, r, "admin", imagehub.DefaultAdminPassword)
	if cookie.MaxAge < 6*24*3600 {
		t.Fatalf("会话 Cookie 有效期过短: %d 秒", cookie.MaxAge)
	}
	payload := strings.SplitN(cookie.Value, ".", 2)[0]
	raw, err := base64.RawURLEncoding.DecodeString(payload)
	if err != nil {
		t.Fatal(err)
	}
	fields := strings.Split(string(raw), "|")
	if len(fields) != 3 {
		t.Fatalf("会话令牌格式异常: %q", string(raw))
	}
	exp, err := strconv.ParseInt(fields[1], 10, 64)
	if err != nil {
		t.Fatal(err)
	}
	if ttl := exp - time.Now().Unix(); ttl < 6*24*3600 {
		t.Fatalf("会话签名实际有效期不足 6 天: %d 秒", ttl)
	}
	// 原缺陷为把秒数作为 time.Duration 传入，导致会话不到 1 秒即过期
	time.Sleep(1100 * time.Millisecond)
	w := doWithCookie(r, http.MethodGet, "/app/upload", "", "", cookie)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `id="upload-form"`) {
		t.Fatalf("登录 1 秒后会话失效: %d", w.Code)
	}
}

func TestWebSettingsOmitsCDNMirrorTab(t *testing.T) {
	r, _ := setup(t, "")
	body := do(r, http.MethodGet, "/app/upload", nil, "").Body.String()
	for _, unwanted := range []string{`data-settings-tab="cdn"`, `data-settings-pane="cdn"`, `id="cdn-mirrors"`} {
		if strings.Contains(body, unwanted) {
			t.Fatalf("设置弹窗不应再包含 %q", unwanted)
		}
	}
	for _, want := range []string{
		`data-settings-tab="proxy"`, `data-settings-pane="proxy"`,
		`data-settings-tab="convert"`, `data-settings-pane="convert"`,
		`data-settings-tab="runtime"`, `id="cdn-select"`,
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("页面缺少 %q", want)
		}
	}
	proxyTab := strings.Index(body, `data-settings-tab="proxy"`)
	convertTab := strings.Index(body, `data-settings-tab="convert"`)
	runtimeTab := strings.Index(body, `data-settings-tab="runtime"`)
	if proxyTab < 0 || convertTab < 0 || runtimeTab < 0 || !(proxyTab < convertTab && convertTab < runtimeTab) {
		t.Fatalf("转换任务 tab 应位于连接与代理、运行参数之间: proxy=%d convert=%d runtime=%d", proxyTab, convertTab, runtimeTab)
	}
	convertPane := strings.Index(body, `data-settings-pane="convert"`)
	concurrencyInput := strings.Index(body, `id="convert-concurrency-input"`)
	proxyInput := strings.Index(body, `id="proxy-input"`)
	if convertPane < 0 || concurrencyInput < 0 || proxyInput < 0 || !(proxyInput < convertPane && convertPane < concurrencyInput) {
		t.Fatalf("并发数输入框应属于独立的转换任务 pane: proxyInput=%d pane=%d input=%d", proxyInput, convertPane, concurrencyInput)
	}
}

func TestWebMCPDocEntryInTopbar(t *testing.T) {
	r, _ := setup(t, "")
	cookie := loginAs(t, r, "admin", imagehub.DefaultAdminPassword)
	body := doWithCookie(r, http.MethodGet, "/app/upload", "", "", cookie).Body.String()
	logoutIdx := strings.Index(body, `href="/app/logout"`)
	mcpIdx := strings.Index(body, `data-modal-open="mcp-doc-modal"`)
	if logoutIdx < 0 || mcpIdx < 0 || mcpIdx < logoutIdx {
		t.Fatal("MCP 文档入口应位于顶栏退出登录之后")
	}
	settingsStart := strings.Index(body, `id="settings-modal"`)
	settingsEnd := strings.Index(body, `id="modal-account"`)
	if settingsStart < 0 || settingsEnd < 0 ||
		strings.Contains(body[settingsStart:settingsEnd], `data-modal-open="mcp-doc-modal"`) {
		t.Fatal("MCP 文档入口不应放在设置弹窗内")
	}
	// 自绘双环协议枢纽图标：粗描边、中心实心节点，且与文档弹窗保持一致
	mcpSvg := `viewBox="0 0 24 24" width="18" height="18" fill="none" stroke="currentColor" stroke-width="2.3"`
	if !strings.Contains(body, mcpSvg) || !strings.Contains(body, `<circle cx="12" cy="12" r="2.1" fill="currentColor"`) {
		t.Fatal("MCP 图标应使用自绘的醒目双环协议枢纽 SVG")
	}
	if !strings.Contains(body, `class="btn btn-sm mcp-doc-btn"`) || !strings.Contains(body, `<span>MCP</span>`) {
		t.Fatal("MCP 文档入口应同时展示图标与 MCP 文字")
	}
	for _, page := range []string{"/", "/app/history"} {
		html := doWithCookie(r, http.MethodGet, page, "", "", cookie).Body.String()
		if !strings.Contains(html, `class="btn btn-sm mcp-doc-btn"`) || !strings.Contains(html, `<span>MCP</span>`) {
			t.Fatalf("%s 顶栏 MCP 按钮缺少 MCP 文字", page)
		}
	}
	css, err := os.ReadFile("static/app.css")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(css), `.mcp-doc-btn {`) {
		t.Fatal("MCP 入口按钮应带强调色样式")
	}
}

// 顶栏与登录页不使用 brand-mark 徽章，直接展示 36x36 的裸 SVG logo
func TestWebBrandLogoWithoutBadge(t *testing.T) {
	r, _ := setup(t, "")
	body := do(r, http.MethodGet, "/app/upload"+repoCtx, nil, "").Body.String()
	login := do(r, http.MethodGet, "/app/login", nil, "").Body.String()
	admin := loginAs(t, r, "admin", imagehub.DefaultAdminPassword)
	doWithCookie(r, http.MethodPost, "/app/settings/account-mode", "enabled=on", "application/x-www-form-urlencoded", admin)
	users := doWithCookie(r, http.MethodGet, "/app/users", "", "", admin).Body.String()
	css, err := os.ReadFile("static/app.css")
	if err != nil {
		t.Fatal(err)
	}
	for name, page := range map[string]string{"index": body, "login": login, "users": users} {
		if strings.Contains(page, "brand-mark") || strings.Contains(page, "login-mark") {
			t.Fatalf("%s 不应保留 brand-mark 徽章", name)
		}
		if !strings.Contains(page, `class="brand-logo`) || !strings.Contains(page, `width="36" height="36"`) {
			t.Fatalf("%s 应使用 36x36 的 SVG logo", name)
		}
	}
	if strings.Contains(string(css), ".brand-mark") || strings.Contains(string(css), ".login-mark") {
		t.Fatal("app.css 不应保留 brand-mark / login-mark 样式")
	}
	if !strings.Contains(string(css), ".brand-logo { width: 36px; height: 36px;") {
		t.Fatal("app.css 应定义 36x36 的 brand-logo")
	}
	if !strings.Contains(body, `<span class="brand-title">imghub.redtea.top</span>`) ||
		!strings.Contains(body, `<span class="brand-sub">红茶图床工具箱</span>`) {
		t.Fatal("顶栏标题与副标题未更新")
	}
	if strings.Contains(body, "多 GitHub 账号 · SQLite 持久化") {
		t.Fatal("旧副标题文案应已移除")
	}
	if !strings.Contains(string(css), ".page-head { display: flex; align-items: center; justify-content: space-between;") {
		t.Fatal("page-head 应为 flex 两端对齐")
	}
	if !strings.Contains(string(css), ".brand-title { font-size: 14px;") ||
		!strings.Contains(string(css), "margin-bottom: 3px;") {
		t.Fatal("brand-title 应缩小并与副标题留出间距")
	}
}

// 上传结果固定高度分页、拖拽文件数与自定义 CDN 下拉
func TestWebUploadResultsPagerAndCustomCDN(t *testing.T) {
	r, _ := setup(t, "")
	body := do(r, http.MethodGet, "/app/upload"+repoCtx, nil, "").Body.String()
	for _, unwanted := range []string{
		`cdn-quick-custom`, `cdn-quick-apply`, `value="__custom__"`,
	} {
		if strings.Contains(body, unwanted) {
			t.Fatalf("自定义 CDN 下拉不应保留 %q", unwanted)
		}
	}
	if strings.Count(body, `class="cdn-menu-url mono"`) != 6 {
		t.Fatal("CDN 下拉每个条目应显示 URL 地址")
	}

	js, err := os.ReadFile("static/app.js")
	if err != nil {
		t.Fatal(err)
	}
	css, err := os.ReadFile("static/app.css")
	if err != nil {
		t.Fatal(err)
	}
	tpl, err := os.ReadFile("templates/frag_upload.html")
	if err != nil {
		t.Fatal(err)
	}
	goSrc, err := os.ReadFile("web.go")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"const uploadPageSize = 20;",
		"renderUploadResultsPager",
		"data-upload-page",
		"t('共 %d 个文件', files.length)",
		"files.slice(0, 3)",
	} {
		if !strings.Contains(string(js), want) {
			t.Fatalf("app.js 缺少 %q", want)
		}
	}
	for _, want := range []string{`id="results-scroll"`, `id="results-pager"`} {
		if !strings.Contains(string(tpl), want) {
			t.Fatalf("frag_upload.html 缺少 %q", want)
		}
	}
	if !strings.Contains(string(css), "height: 400px;") || !strings.Contains(string(css), ".results-scroll {") {
		t.Fatal("上传结果区应固定高度并内部滚动")
	}
	if !strings.Contains(string(goSrc), "const filesPageSize = 20") {
		t.Fatal("文件列表分页应为每页 20 个")
	}
}

// 首页无上下文状态时地址栏不应残留空问号
func TestWebSyncUrlOmitsEmptyQuery(t *testing.T) {
	js, err := os.ReadFile("static/app.js")
	if err != nil {
		t.Fatal(err)
	}
	src := string(js)
	if !strings.Contains(src, "location.pathname + (qs ? '?' + qs : '')") {
		t.Fatal("syncUrl 应在无参数时去掉问号")
	}
	if strings.Contains(src, "location.pathname + '?' + params.toString()") {
		t.Fatal("syncUrl 不应无条件拼接问号")
	}
}

// 非管理员不得看到设置入口，也不能修改全局设置
func TestWebNonAdminCannotChangeGlobalSettings(t *testing.T) {
	r, _ := setup(t, "")
	admin := loginAs(t, r, "admin", imagehub.DefaultAdminPassword)
	doWithCookie(r, http.MethodPost, "/app/settings/account-mode", "enabled=on", "application/x-www-form-urlencoded", admin)
	form := url.Values{"username": {"plain"}, "password": {"plain-pass-123"}}
	if w := doWithCookie(r, http.MethodPost, "/app/users", form.Encode(), "application/x-www-form-urlencoded", admin); w.Code != http.StatusNoContent {
		t.Fatalf("创建普通账号失败: %d", w.Code)
	}
	plain := loginAs(t, r, "plain", "plain-pass-123")
	body := doWithCookie(r, http.MethodGet, "/app/upload", "", "", plain).Body.String()
	if strings.Contains(body, `data-modal-open="settings-modal"`) {
		t.Fatal("非管理员不应看到设置按钮")
	}
	for _, path := range []string{"/app/settings/proxy", "/app/settings/account-mode"} {
		w := doWithCookie(r, http.MethodPost, path, "enabled=on", "application/x-www-form-urlencoded", plain)
		if w.Code != http.StatusForbidden {
			t.Fatalf("非管理员不应能修改全局设置 %s: %d", path, w.Code)
		}
	}
}

// 首页文案精简、卡片按钮 hover 显示、导航整行背景与 MCP 文档工具数量
func TestWebUICleanupAndHoverStyles(t *testing.T) {
	r, _ := setup(t, "")
	body := do(r, http.MethodGet, "/app/upload"+repoCtx, nil, "").Body.String()
	if strings.Contains(body, "保留原始文件名 · 同名同内容零写入去重") {
		t.Fatal("首页标题副文案应已移除")
	}
	if !strings.Contains(body, "可用工具（8 个）") || !strings.Contains(body, "upload_image · get_image_url · list_assets · list_files · create_directory · delete_file · get_repo · list_repositories") {
		t.Fatal("MCP 文档工具清单应同步为 8 个核心工具")
	}
	css, err := os.ReadFile("static/app.css")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		".file-card:hover .file-actions .mini-btn",
		".nav-leaf-row:hover { background: var(--panel-3); }",
		".nav-leaf-row.active { background: var(--accent-soft); }",
	} {
		if !strings.Contains(string(css), want) {
			t.Fatalf("app.css 缺少 %q", want)
		}
	}
	if strings.Contains(string(css), ".file-card:hover { border-color: var(--accent); transform:") {
		t.Fatal("文件卡片 hover 不应产生位移，否则底部操作按钮会反复进出 hover 区域导致闪烁")
	}
}

// htmx 2.x 会把 HX-Trigger 的字符串值封装为 {value: "..."}，前端须兼容该 detail 格式
func TestWebHXTriggerDetailCompat(t *testing.T) {
	js, err := os.ReadFile("static/app.js")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"e.detail?.id || e.detail?.value",
		"e.detail?.repo || e.detail?.value",
	} {
		if !strings.Contains(string(js), want) {
			t.Fatalf("app.js 缺少 HX-Trigger detail 兼容处理 %q", want)
		}
	}
}

// 上传地址在页头 CDN 前；格式转换/缩略图/填充模式在上传栏左侧，支持任意格式上传与上传结果隐藏
func TestWebConfigZoneAndResultsControls(t *testing.T) {
	r, _ := setup(t, "")
	body := do(r, http.MethodGet, "/app/upload"+repoCtx, nil, "").Body.String()
	addrIdx := strings.Index(body, `id="upload-target-label"`)
	cdnIdx := strings.Index(body, `id="cdn-picker"`)
	formIdx := strings.Index(body, `id="upload-form"`)
	barIdx := strings.Index(body, `class="upload-bar"`)
	cfgIdx := strings.Index(body, `id="config-zone"`)
	resultsIdx := strings.Index(body, `id="upload-results"`)
	if addrIdx < 0 || cdnIdx < 0 || addrIdx > cdnIdx {
		t.Fatalf("上传地址应位于 CDN 镜像之前: addr=%d cdn=%d", addrIdx, cdnIdx)
	}
	if strings.Contains(body, "<h1>文件上传</h1>") {
		t.Fatal("页面标题「文件上传」文案应去掉")
	}
	if strings.Index(body, `class="upload-target-chip"`) > strings.Index(body, `class="page-head-controls"`) {
		t.Fatal("上传地址块应挪到页头左侧、与 CDN 镜像同排")
	}
	if formIdx < 0 || barIdx < 0 || cfgIdx < 0 || resultsIdx < 0 || cfgIdx < barIdx || cfgIdx > resultsIdx {
		t.Fatalf("格式转换/缩略图配置应位于上传栏而非页头: bar=%d cfg=%d results=%d", barIdx, cfgIdx, resultsIdx)
	}
	for _, want := range []string{
		">上传地址<", `id="convert-select"`, `data-convert-format=""`,
		`id="thumb-select"`, `data-thumb-preset="128"`, `data-thumb-preset="256"`,
		`data-thumb-preset="320"`, `data-thumb-preset="480"`, `data-thumb-preset="640"`,
		`data-thumb-preset="1080"`, `id="thumb-size"`,
		`id="fit-select"`, `data-thumb-fit="cover"`, `class="fit-diagram"`,
		`id="results-restore"`, "单文件 ≤",
		"转换任务", `id="convert-concurrency-input"`, `hx-post="/app/settings/concurrency"`,
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("首页缺少 %q", want)
		}
	}
	if !strings.Contains(body, `id="fit-picker" hidden`) {
		t.Fatal("未生成缩略图时填充模式下拉应默认隐藏")
	}
	js, err := os.ReadFile("static/app.js")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"data-results-close", "results-hidden", "saveTransform", "syncFitVisibility",
		"#convert-menu [data-convert-format]", "#thumb-menu [data-thumb-preset]", "transformDataKeys",
	} {
		if !strings.Contains(string(js), want) {
			t.Fatalf("app.js 缺少上传结果隐藏/转换配置逻辑 %q", want)
		}
	}
	zoneTag := body[cfgIdx:strings.Index(body[cfgIdx:], ">")+cfgIdx]
	if strings.Contains(zoneTag, `data-convert-format=`) || !strings.Contains(zoneTag, `data-cfg-convert-format=`) {
		t.Fatalf("配置容器状态属性应与选项属性隔离，避免 closest 误命中: %s", zoneTag)
	}
	if strings.Contains(body, `accept="image/`) {
		t.Fatal("文件上传不应再限制 accept 为图片类型")
	}
	if strings.Contains(body, "配置区域") {
		t.Fatal("配置区域文案应已改回上传地址")
	}
	if strings.Contains(body, `data-thumb-preset="48"`) || strings.Contains(body, `data-thumb-fit="fill"`) || strings.Contains(body, "拉伸填满") {
		t.Fatal("缩略图预设应去掉 48p，填充模式应去掉拉伸填满")
	}
	if bodyCount := strings.Count(body, `class="fit-diagram"`); bodyCount != 2 {
		t.Fatalf("填充模式示意图应剩 2 个（等比缩放/等比裁剪），实际 %d", bodyCount)
	}
	uploadTpl, err := os.ReadFile("templates/frag_upload.html")
	if err != nil {
		t.Fatal(err)
	}
	filesTpl, err := os.ReadFile("templates/frag_files.html")
	if err != nil {
		t.Fatal(err)
	}
	for name, tpl := range map[string]string{"frag_upload.html": string(uploadTpl), "frag_files.html": string(filesTpl)} {
		if !strings.Contains(tpl, `target="_blank"`) || !strings.Contains(tpl, "打开") {
			t.Fatalf("%s 缺少新窗口打开按钮", name)
		}
	}
}

// 账号级转换配置持久化，上传时生效并生成 WebP 缩略图；转换并发需要管理员权限
func TestWebTransformSettingsAndThumbnailUpload(t *testing.T) {
	r, fake := setup(t, "")
	form := url.Values{
		"convert_format": {"webp"}, "thumb_enabled": {"true"},
		"thumb_max_width": {"64"}, "thumb_max_height": {"48"}, "thumb_fit": {"cover"},
	}
	w := do(r, http.MethodPost, "/app/settings/transform", strings.NewReader(form.Encode()), "application/x-www-form-urlencoded")
	if w.Code != http.StatusNoContent {
		t.Fatalf("保存转换配置 = %d: %s", w.Code, w.Body.String())
	}

	img := image.NewRGBA(image.Rect(0, 0, 120, 80))
	for y := 0; y < 80; y++ {
		for x := 0; x < 120; x++ {
			img.Set(x, y, color.RGBA{R: 120, G: uint8(x * 2), B: uint8(y * 3), A: 255})
		}
	}
	var pngBuf bytes.Buffer
	if err := png.Encode(&pngBuf, img); err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	fw, err := mw.CreateFormFile("files", "photo.png")
	if err != nil {
		t.Fatal(err)
	}
	fw.Write(pngBuf.Bytes())
	mw.WriteField("owner", "acme")
	mw.WriteField("repo", "pics")
	mw.Close()
	w = do(r, http.MethodPost, "/app/upload", &buf, mw.FormDataContentType())
	body := w.Body.String()
	if w.Code != http.StatusOK || !strings.Contains(body, "photo.webp") || !strings.Contains(body, "photo_thumb.webp") {
		t.Fatalf("转换或缩略图上传异常: %d %s", w.Code, body[:min(len(body), 900)])
	}
	fake.mu.Lock()
	_, hasMain := fake.files["photo.webp"]
	_, hasThumb := fake.files["photo_thumb.webp"]
	fake.mu.Unlock()
	if !hasMain || !hasThumb {
		t.Fatalf("mock GitHub 未收到转换后主文件/缩略图: main=%v thumb=%v", hasMain, hasThumb)
	}

	// 管理员并发设置
	conc := url.Values{"concurrency": {"6"}}
	w = do(r, http.MethodPost, "/app/settings/concurrency", strings.NewReader(conc.Encode()), "application/x-www-form-urlencoded")
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "6 并发") {
		t.Fatalf("转换并发设置失败: %d %s", w.Code, w.Body.String())
	}
}

// 同名覆盖上传：主文件与 WebP 缩略图都应替换，且对外链接指向新 commit 固定版本，避免 CDN 旧缓存
func TestWebOverwriteSameFilenameRefreshesThumbnail(t *testing.T) {
	r, fake, svc := setupWithService(t, "")
	form := url.Values{
		"convert_format": {"webp"}, "thumb_enabled": {"true"},
		"thumb_max_width": {"64"}, "thumb_max_height": {"48"}, "thumb_fit": {"cover"},
	}
	w := do(r, http.MethodPost, "/app/settings/transform", strings.NewReader(form.Encode()), "application/x-www-form-urlencoded")
	if w.Code != http.StatusNoContent {
		t.Fatalf("保存转换配置 = %d: %s", w.Code, w.Body.String())
	}

	uploadPNG := func(red uint8) *httptest.ResponseRecorder {
		img := image.NewRGBA(image.Rect(0, 0, 120, 80))
		for y := 0; y < 80; y++ {
			for x := 0; x < 120; x++ {
				img.Set(x, y, color.RGBA{R: red, G: uint8(x * 2), B: uint8(y * 3), A: 255})
			}
		}
		var pngBuf bytes.Buffer
		if err := png.Encode(&pngBuf, img); err != nil {
			t.Fatal(err)
		}
		var buf bytes.Buffer
		mw := multipart.NewWriter(&buf)
		fw, err := mw.CreateFormFile("files", "111.png")
		if err != nil {
			t.Fatal(err)
		}
		fw.Write(pngBuf.Bytes())
		mw.WriteField("owner", "acme")
		mw.WriteField("repo", "pics")
		mw.Close()
		return do(r, http.MethodPost, "/app/upload", &buf, mw.FormDataContentType())
	}

	first := uploadPNG(10)
	if first.Code != http.StatusOK || strings.Contains(first.Body.String(), "result-error") {
		t.Fatalf("首次上传失败: %d %s", first.Code, first.Body.String()[:min(len(first.Body.String()), 600)])
	}
	fake.mu.Lock()
	firstMain := append([]byte(nil), fake.files["111.webp"]...)
	firstThumb := append([]byte(nil), fake.files["111_thumb.webp"]...)
	fake.mu.Unlock()

	second := uploadPNG(220)
	if second.Code != http.StatusOK || strings.Contains(second.Body.String(), "result-error") {
		t.Fatalf("同名覆盖上传失败: %d %s", second.Code, second.Body.String()[:min(len(second.Body.String()), 600)])
	}
	fake.mu.Lock()
	secondMain := append([]byte(nil), fake.files["111.webp"]...)
	secondThumb := append([]byte(nil), fake.files["111_thumb.webp"]...)
	commits := fake.commits
	fake.mu.Unlock()
	if bytes.Equal(firstMain, secondMain) || bytes.Equal(firstThumb, secondThumb) {
		t.Fatal("同名覆盖后 GitHub 主文件或缩略图内容未变化")
	}

	// 分支 URL 可能被 jsDelivr 缓存，上传结果必须返回新 commit 固定链接
	pinnedThumb := fmt.Sprintf("https://cdn.jsdelivr.net/gh/acme/pics@commit-%d/111_thumb.webp", commits)
	if !strings.Contains(second.Body.String(), pinnedThumb) {
		t.Fatalf("第二次上传结果未返回新缩略图 commit 链接 %s", pinnedThumb)
	}
	// 文件列表也应展示 commit 固定链接
	w = do(r, http.MethodGet, "/app/files"+repoCtx, nil, "")
	if !strings.Contains(w.Body.String(), pinnedThumb) {
		t.Fatal("文件列表仍指向可能过期的分支 URL")
	}

	// 资产索引随同名覆盖更新（唯一索引场景）
	ctx := imagehub.WithUserID(context.Background(), 1)
	assets, err := svc.ListAssets(ctx, imagehub.ListAssetsArgs{})
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, a := range assets {
		if a.Path == "111_thumb.webp" {
			found = true
			if a.CommitSHA != fmt.Sprintf("commit-%d", commits) || a.Size != int64(len(secondThumb)) {
				t.Fatalf("缩略图资产索引未更新: commit=%s size=%d 期望 commit-%d/%d",
					a.CommitSHA, a.Size, commits, len(secondThumb))
			}
		}
	}
	if !found {
		t.Fatal("资产索引缺少 111_thumb.webp")
	}
}

// 新首页 / 免登录；只有 /app 前缀需要登录，旧 /ui/* 页面与接口不再暴露
func TestWebAppRouteNamespaceAndPublicHome(t *testing.T) {
	r, _ := setup(t, "")
	// 开启账号模式确保登录门禁生效
	adminCookie := loginAs(t, r, "admin", imagehub.DefaultAdminPassword)
	form := url.Values{"enabled": {"on"}}
	doWithCookie(r, http.MethodPost, "/app/settings/account-mode", form.Encode(), "application/x-www-form-urlencoded", adminCookie)

	// 免登录新首页
	w := do(r, http.MethodGet, "/", nil, "")
	home := w.Body.String()
	if w.Code != http.StatusOK || !strings.Contains(home, "上传文件，即刻拿到") || !strings.Contains(home, "id=\"mcp\"") {
		t.Fatalf("新首页应免登录可访问: %d", w.Code)
	}
	if strings.Contains(home, `id="upload-form"`) || strings.Contains(home, `name="username"`) {
		t.Fatal("新首页不应是旧工作台或登录页")
	}
	if strings.Count(home, "<div") != strings.Count(home, "</div>") {
		t.Fatal("新首页 DOM div 标签不平衡")
	}

	// 登录成功后跳转到 /app/upload
	loginForm := url.Values{"username": {"admin"}, "password": {imagehub.DefaultAdminPassword}}
	w = do(r, http.MethodPost, "/app/login", strings.NewReader(loginForm.Encode()), "application/x-www-form-urlencoded")
	if w.Code != http.StatusFound || w.Header().Get("Location") != "/app/upload" {
		t.Fatalf("登录应跳转 /app/upload: %d %s", w.Code, w.Header().Get("Location"))
	}

	// 所有 /app 页面与接口未登录时必须跳转登录
	for _, path := range []string{"/app/upload", "/app/users" + "?page=1", "/app/files", "/app/navigator", "/app/settings/view"} {
		w = do(r, http.MethodGet, path, nil, "")
		if w.Code != http.StatusFound || w.Header().Get("Location") != "/app/login" {
			t.Fatalf("%s 未登录应跳转登录: %d %s", path, w.Code, w.Header().Get("Location"))
		}
	}
	// 旧 /ui/* 受保护路由已迁移，不应再存在
	for _, path := range []string{"/ui/users", "/ui/files", "/ui/navigator", "/ui/settings/cdn"} {
		if w := do(r, http.MethodGet, path, nil, ""); w.Code != http.StatusNotFound {
			t.Fatalf("旧路由 %s 应返回 404，实际 %d", path, w.Code)
		}
	}

	// 登录后 /app/upload 与 /app/users 正常
	w = doWithCookie(r, http.MethodGet, "/app/upload", "", "", adminCookie)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `id="upload-form"`) {
		t.Fatalf("/app/upload 异常: %d", w.Code)
	}
	w = doWithCookie(r, http.MethodGet, "/app/users", "", "", adminCookie)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "系统账号管理") {
		t.Fatalf("/app/users 异常: %d", w.Code)
	}
	// /app 路径下的 htmx 请求使用最新端点
	if !strings.Contains(w.Body.String(), `hx-post="/app/users/delete"`) {
		t.Fatal("账号管理页仍指向旧端点")
	}
}

// 系统账号列表默认按 ID 倒序，支持按账号名、绑定邮箱与 MCP Token 关键字搜索。
func TestWebUsersSearchAndDescOrder(t *testing.T) {
	r, _, svc := setupWithService(t, "")
	admin := loginAs(t, r, "admin", imagehub.DefaultAdminPassword)
	doWithCookie(r, http.MethodPost, "/app/settings/account-mode", "enabled=on", "application/x-www-form-urlencoded", admin)

	for _, args := range []imagehub.CreateUserArgs{
		{Username: "alice@example.com", Email: "alice@example.com", Password: "secret123"},
		{Username: "bob@example.com", Email: "bob@example.com", Password: "secret123"},
		{Username: "carol", Email: "carol@corp.cn", Password: "secret123"},
	} {
		if _, err := svc.CreateSystemUser(args); err != nil {
			t.Fatal(err)
		}
	}
	page := doWithCookie(r, http.MethodGet, "/app/users", "", "", admin).Body.String()
	if !strings.Contains(page, `name="q"`) || !strings.Contains(page, `搜索账号名称 / 邮箱 / MCP Token`) {
		t.Fatal("账号管理页缺少关键字搜索框")
	}
	pos := func(s, sub string) int {
		i := strings.Index(s, sub)
		if i < 0 {
			t.Fatalf("账号列表缺少 %q", sub)
		}
		return i
	}
	if !(pos(page, `data-edit-username="carol"`) < pos(page, `data-edit-username="bob@example.com"`) &&
		pos(page, `data-edit-username="bob@example.com"`) < pos(page, `data-edit-username="alice@example.com"`)) {
		t.Fatal("系统账号列表未按 ID 倒序")
	}

	// 按绑定邮箱关键字搜索
	body := doWithCookie(r, http.MethodGet, "/app/users?q="+url.QueryEscape("corp.cn"), "", "", admin).Body.String()
	if !strings.Contains(body, `data-edit-username="carol"`) || strings.Contains(body, `data-edit-username="bob@example.com"`) {
		t.Fatal("按邮箱关键字搜索结果异常")
	}
	// 按账号名关键字搜索
	body = doWithCookie(r, http.MethodGet, "/app/users?q=bob%40example.com", "", "", admin).Body.String()
	if !strings.Contains(body, `data-edit-username="bob@example.com"`) || strings.Contains(body, `data-edit-username="carol"`) {
		t.Fatal("按账号名关键字搜索结果异常")
	}
	// 按 MCP Token 关键字搜索
	bob, err := svc.UserByEmail("bob@example.com")
	if err != nil {
		t.Fatal(err)
	}
	body = doWithCookie(r, http.MethodGet, "/app/users?q="+url.QueryEscape(bob.MCPToken[7:20]), "", "", admin).Body.String()
	if !strings.Contains(body, `data-edit-username="bob@example.com"`) || strings.Contains(body, `data-edit-username="carol"`) {
		t.Fatal("按 MCP Token 关键字搜索结果异常")
	}
	// 无匹配结果时提示且不出现账号行
	body = doWithCookie(r, http.MethodGet, "/app/users?q=not-exist-anywhere", "", "", admin).Body.String()
	if !strings.Contains(body, "未找到匹配的账号") || strings.Contains(body, `data-edit-username="carol"`) {
		t.Fatal("无匹配搜索结果异常")
	}
	// 英文搜索页无中文残留（剔除内嵌词典脚本）
	en := doWithCookie(r, http.MethodGet, "/app/users?q=carol&lang=en", "", "", admin).Body.String()
	if i := strings.Index(en, "<script>window.__IMG_HUB_I18N__"); i >= 0 {
		if j := strings.Index(en[i:], "</script>"); j >= 0 {
			en = en[:i] + en[i+j+len("</script>"):]
		}
	}
	if !strings.Contains(en, "Search username / email / MCP Token") || strings.Contains(en, "搜索账号名称") {
		t.Fatal("英文账号搜索页文案异常")
	}
}
