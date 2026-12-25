// Package web 提供基于 Gin + html/template + htmx 的多账号图床管理界面。
// 账号、仓库与上传索引全部来自 SQLite，业务操作复用 imagehub.Service。
package web

import (
	"crypto/subtle"
	"embed"
	"encoding/base64"
	"fmt"
	"html/template"
	"io"
	"io/fs"
	"mime/multipart"
	"net/http"
	"net/url"
	"path"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"img-hub/internal/imagehub"
)

//go:embed i18n.json templates/*.html static/* docs/*.md docs/legal/*.md
var assetsFS embed.FS

const (
	authCookieName    = "img_hub_auth"
	sessionCookieName = "img_hub_session"
)

// Mount 把 Web 界面挂载到 Gin 引擎。
func Mount(r *gin.Engine, svc *imagehub.Service, cfg imagehub.Config) {
	r.SetHTMLTemplate(parseTemplates())

	staticFS, _ := fs.Sub(assetsFS, "static")
	fileServer := http.StripPrefix("/static/", http.FileServer(http.FS(staticFS)))
	r.GET("/static/*filepath", func(c *gin.Context) {
		// 前端脚本随版本迭代，使用 no-cache 避免刷新后仍命中旧 JS/CSS
		c.Header("Cache-Control", "no-cache")
		fileServer.ServeHTTP(c.Writer, c.Request)
	})

	// 品牌站点图标：/favicon.svg 直出，/favicon.ico 重定向以免浏览器默认请求 404
	favicon, _ := assetsFS.ReadFile("static/favicon.svg")
	faviconHandler := func(c *gin.Context) {
		c.Header("Content-Type", "image/svg+xml")
		c.Header("Cache-Control", "public, max-age=86400")
		c.String(http.StatusOK, string(favicon))
	}
	icoHandler := func(c *gin.Context) { c.Redirect(http.StatusFound, "/favicon.svg") }
	r.GET("/favicon.svg", faviconHandler)
	r.HEAD("/favicon.svg", faviconHandler)
	r.GET("/favicon.ico", icoHandler)
	r.HEAD("/favicon.ico", icoHandler)

	h := &handler{svc: svc, cfg: cfg}

	// 搜索引擎收录与社交分享卡片（免登录）
	r.GET("/robots.txt", h.robotsTxt)
	r.GET("/sitemap.xml", h.sitemapXML)
	r.GET("/og.png", h.ogImage)
	// 匿名访问统计与首访来源归因（不阻塞、不记录个人信息）
	r.Use(h.analyticsMiddleware())
	// 所有 Web 入口统一在 /app 下；其中登录、登出与语言切换公开，其余受保护
	r.Use(h.authMiddleware())
	r.POST("/app/event", h.trackClientEvent)
	r.GET("/", h.homePage)
	r.GET("/about", h.legalPage("about"))
	r.GET("/terms", h.legalPage("terms"))
	r.GET("/privacy", h.legalPage("privacy"))
	r.GET("/disclaimer", h.legalPage("disclaimer"))
	r.GET("/app/login", h.loginPage)
	r.POST("/app/login", h.loginSubmit)
	r.GET("/app/register", h.registerPage)
	r.POST("/app/register", h.registerSubmit)
	r.POST("/app/email/code", h.sendEmailCode)
	r.POST("/app/email/login", h.emailLoginSubmit)
	r.GET("/app/logout", h.logout)
	r.GET("/app/lang", h.switchLang)
	r.GET("/app/set-password", h.setPasswordPage)
	r.POST("/app/set-password", h.setPasswordSubmit)

	// 工作台
	r.GET("/app", func(c *gin.Context) { c.Redirect(http.StatusFound, "/app/upload") })
	r.GET("/app/upload", h.index)
	r.GET("/app/navigator", h.navigatorPanel)
	r.GET("/app/activity", h.activityPanel)
	r.GET("/app/history", h.historyPage)
	r.POST("/app/accounts", h.createAccount)
	r.POST("/app/accounts/update", h.updateAccount)
	r.POST("/app/accounts/delete", h.deleteAccount)
	r.POST("/app/repositories", h.createRepository)
	r.POST("/app/repositories/delete", h.deleteRepository)
	r.GET("/app/files", h.files)
	r.POST("/app/mkdir", h.mkdir)
	r.POST("/app/upload", h.upload)
	r.POST("/app/delete", h.delete)
	r.POST("/app/delete-dir", h.deleteDir)
	r.POST("/app/settings/cdn", h.setCDN)
	r.POST("/app/settings/proxy", h.setProxyEnabled)
	r.POST("/app/settings/account-mode", h.setAccountMode)
	r.POST("/app/settings/view", h.setViewMode)
	r.POST("/app/settings/transform", h.setTransform)
	r.POST("/app/settings/concurrency", h.setConcurrency)
	r.POST("/app/settings/client-transform", h.setClientTransform)
	r.POST("/app/settings/max-bytes", h.setMaxBytes)
	r.POST("/app/settings/mail", h.setMail)
	r.POST("/app/settings/mail/test", h.testMail)

	// 管理员分析看板（仅账号模式开启时可用）
	r.GET("/app/analytics", h.analyticsPage)

	// 管理员系统账号管理（仅账号模式开启时可用）
	r.GET("/app/users", h.usersPage)
	r.POST("/app/users", h.createUser)
	r.POST("/app/users/update", h.updateUser)
	r.POST("/app/users/password", h.updateUserPassword)
	r.POST("/app/users/delete", h.deleteUser)
}

func parseTemplates() *template.Template {
	funcs := template.FuncMap{
		"humanSize": humanSize,
		"shortHash": func(s string) string {
			if len(s) > 14 {
				return s[:14]
			}
			return s
		},
		"isImage": func(name string) bool {
			switch strings.ToLower(path.Ext(name)) {
			case ".png", ".jpg", ".jpeg", ".gif", ".webp", ".bmp", ".avif", ".ico":
				return true
			}
			return false
		},
		"isImageMime": func(m string) bool { return strings.HasPrefix(strings.ToLower(m), "image/") },
		"isVideoName": func(name string) bool { return imagehub.IsSupportedVideoExt(path.Ext(name)) },
		"joinPath": func(a, b string) string {
			return strings.Trim(a, "/") + "/" + strings.Trim(b, "/")
		},
		"baseName": path.Base,
		"repoOwner": func(full string) string {
			if i := strings.IndexByte(full, '/'); i > 0 {
				return full[:i]
			}
			return ""
		},
		"repoName": func(full string) string {
			if i := strings.IndexByte(full, '/'); i > 0 {
				return full[i+1:]
			}
			return full
		},
		"contains": strings.Contains,
		"eqStr":    func(a, b string) bool { return a == b },
		"add":      func(a, b int) int { return a + b },
		"sub":      func(a, b int) int { return a - b },
		"mul":      func(a, b int64) int64 { return a * b },
		"div":      func(a, b int64) int64 { if b == 0 { return 0 }; return a / b },
		"jsStr":    strconv.Quote,
		"lower":    strings.ToLower,
		"dict": func(values ...interface{}) (map[string]interface{}, error) {
			if len(values)%2 != 0 {
				return nil, fmt.Errorf("dict 需要偶数个参数")
			}
			m := make(map[string]interface{}, len(values)/2)
			for i := 0; i < len(values); i += 2 {
				key, ok := values[i].(string)
				if !ok {
					return nil, fmt.Errorf("dict 键必须是字符串")
				}
				m[key] = values[i+1]
			}
			return m, nil
		},
	}
	return template.Must(template.New("").Funcs(funcs).ParseFS(assetsFS, "templates/*.html"))
}

type handler struct {
	svc *imagehub.Service
	cfg imagehub.Config
}

// currentUser 解析当前登录的系统账号（兼容旧版 IMG_HUB_AUTH_TOKEN 令牌登录）。
func (h *handler) currentUser(c *gin.Context) (imagehub.User, bool) {
	if cookie, err := c.Cookie(sessionCookieName); err == nil {
		if id := imagehub.VerifySessionToken(cookie); id != 0 {
			if u, err := h.svc.UserByID(id); err == nil && !u.Disabled {
				return u, true
			}
		}
	}
	if h.cfg.AuthToken != "" {
		got := strings.TrimPrefix(c.GetHeader("Authorization"), "Bearer ")
		if subtle.ConstantTimeCompare([]byte(got), []byte(h.cfg.AuthToken)) == 1 {
			if u, err := h.svc.DefaultAdmin(); err == nil && !u.Disabled {
				return u, true
			}
		}
		if cookie, err := c.Cookie(authCookieName); err == nil &&
			subtle.ConstantTimeCompare([]byte(cookie), []byte(h.cfg.AuthToken)) == 1 {
			if u, err := h.svc.DefaultAdmin(); err == nil && !u.Disabled {
				return u, true
			}
		}
	}
	return imagehub.User{}, false
}

func (h *handler) setSession(c *gin.Context, userID uint) {
	const sessionTTL = 7 * 24 * time.Hour
	c.SetSameSite(http.SameSiteLaxMode)
	c.SetCookie(sessionCookieName, imagehub.SignSessionToken(userID, sessionTTL), int(sessionTTL.Seconds()), "/", "", false, true)
}

func (h *handler) clearSession(c *gin.Context) {
	c.SetCookie(sessionCookieName, "", -1, "/", "", false, true)
	c.SetCookie(authCookieName, "", -1, "/", "", false, true)
}

func (h *handler) authMiddleware() gin.HandlerFunc {
	return func(c *gin.Context) {
		p := c.Request.URL.Path
		if p == "/app/login" || p == "/app/register" || p == "/app/email/code" ||
			p == "/app/email/login" || p == "/app/logout" || p == "/app/lang" || p == "/app/event" {
			c.Next()
			return
		}
		// /app 下除登录/登出/语言切换外均受保护；首页、静态资源、MCP 与健康检查公开
		if strings.HasPrefix(p, "/app") {
			u, loggedIn := h.currentUser(c)
			needLogin := h.svc.AccountMode() || h.cfg.AuthToken != ""
			if needLogin && !loggedIn {
				if c.GetHeader("HX-Request") == "true" {
					c.Header("HX-Redirect", "/app/login")
					c.AbortWithStatus(http.StatusUnauthorized)
					return
				}
				c.Redirect(http.StatusFound, "/app/login")
				c.Abort()
				return
			}
			// 单用户模式未登录时以默认管理员的工作区运行，保证每个系统账号的数据严格隔离。
			if !loggedIn {
				if admin, err := h.svc.DefaultAdmin(); err == nil {
					u = admin
				}
			}
			c.Set("imghub-user", u)
			c.Set("imghub-logged-in", loggedIn)
			c.Request = c.Request.WithContext(imagehub.WithUserID(c.Request.Context(), u.ID))
			// 邮箱首次开通的账号必须先自行设置密码，才能进入工作台
			if loggedIn && u.MustSetPassword && p != "/app/set-password" {
				if c.GetHeader("HX-Request") == "true" {
					c.Header("HX-Redirect", "/app/set-password")
					c.AbortWithStatus(http.StatusUnauthorized)
					return
				}
				c.Redirect(http.StatusFound, "/app/set-password")
				c.Abort()
				return
			}
		}
		c.Next()
	}
}

func (h *handler) currentUserFromContext(c *gin.Context) (imagehub.User, bool) {
	u, _ := c.Get("imghub-user")
	loggedIn, _ := c.Get("imghub-logged-in")
	if user, ok := u.(imagehub.User); ok {
		b, _ := loggedIn.(bool)
		return user, b
	}
	return imagehub.User{}, false
}

// activeNav 返回统一顶栏当前高亮的导航项。
func activeNav(path string) string {
	switch {
	case strings.HasPrefix(path, "/app/history"):
		return "history"
	case strings.HasPrefix(path, "/app/users"):
		return "users"
	case strings.HasPrefix(path, "/app/analytics"):
		return "analytics"
	default:
		return "upload"
	}
}

// fillTopbarData 为 gin.H 页面补齐统一顶栏上下文，避免各页手写顶栏产生差异。
func (h *handler) fillTopbarData(c *gin.Context, d gin.H) {
	u, loggedIn := h.currentUserFromContext(c)
	if _, ok := d["AccountMode"]; !ok {
		d["AccountMode"] = h.svc.AccountMode()
	}
	if _, ok := d["CurrentUser"]; !ok {
		d["CurrentUser"] = imagehub.UserViewOf(u)
	}
	if _, ok := d["LoggedIn"]; !ok {
		d["LoggedIn"] = loggedIn
	}
	if _, ok := d["MCPURL"]; !ok {
		d["MCPURL"] = h.cfg.MCPServiceURL()
	}
	if _, ok := d["MCPToken"]; !ok {
		d["MCPToken"] = u.MCPToken
	}
	if _, ok := d["ActiveNav"]; !ok {
		d["ActiveNav"] = activeNav(c.Request.URL.Path)
	}
}

func (h *handler) homePage(c *gin.Context) {
	u, loggedIn := h.currentUser(c)
	h.render(c, http.StatusOK, "home.html", gin.H{
		"LoggedIn": loggedIn,
		"Username": u.Username,
		"MCPURL":   h.cfg.MCPServiceURL(),
		"MCPToken": u.MCPToken,
		"CDNBase":  h.svc.CDNBase(),
	})
}

func (h *handler) authViewData(c *gin.Context) gin.H {
	cfg := h.svc.MailConfig()
	return gin.H{
		"AccountMode":          h.svc.AccountMode(),
		"AuthToken":            h.cfg.AuthToken != "",
		"EmailAuthEnabled":     cfg.Enabled,
		"EmailRegisterEnabled": cfg.Enabled && cfg.RegisterEnabled,
		"MailConfigured":       cfg.HasAPIKey,
		"Error":                "",
		"Sent":                 "",
		"Tab":                  c.Query("tab"),
		"Email":                "",
		"Username":             "",
	}
}

func (h *handler) renderAuthPage(c *gin.Context, status int, name string, d gin.H) {
	tr := h.tr(c)
	if raw := strings.TrimSpace(c.Query("err")); raw != "" {
		d["Error"] = tr(raw)
	}
	if raw := strings.TrimSpace(c.Query("sent")); raw != "" {
		d["Sent"] = tr(raw)
	}
	if d["Tab"] == "" {
		d["Tab"] = "password"
	}
	h.render(c, status, name, d)
}

func authRedirect(c *gin.Context, target, tab, errMsg, sentMsg string) {
	q := url.Values{}
	if tab != "" {
		q.Set("tab", tab)
	}
	if errMsg != "" {
		q.Set("err", errMsg)
	}
	if sentMsg != "" {
		q.Set("sent", sentMsg)
	}
	if len(q) > 0 {
		target += "?" + q.Encode()
	}
	c.Redirect(http.StatusFound, target)
}

func (h *handler) loginPage(c *gin.Context) {
	h.renderAuthPage(c, http.StatusOK, "login.html", h.authViewData(c))
}

func (h *handler) loginSubmit(c *gin.Context) {
	tr := h.tr(c)
	username := strings.TrimSpace(c.PostForm("username"))
	password := c.PostForm("password")
	token := strings.TrimSpace(c.PostForm("token"))
	// 兼容旧版 IMG_HUB_AUTH_TOKEN 单令牌登录
	if username == "" && h.cfg.AuthToken != "" && token != "" {
		if subtle.ConstantTimeCompare([]byte(token), []byte(h.cfg.AuthToken)) == 1 {
			if admin, err := h.svc.DefaultAdmin(); err == nil {
				h.setSession(c, admin.ID)
				c.SetSameSite(http.SameSiteLaxMode)
				c.SetCookie(authCookieName, token, 86400*7, "/", "", false, true)
				h.trackEvent(c, "login_success")
				c.Redirect(http.StatusFound, "/app/upload")
				return
			}
		}
		d := h.authViewData(c)
		d["Error"] = tr("访问令牌不正确")
		h.renderAuthPage(c, http.StatusUnauthorized, "login.html", d)
		return
	}
	u, err := h.svc.AuthenticateUser(username, password)
	if err != nil {
		d := h.authViewData(c)
		d["Error"] = tr(err.Error())
		d["Username"] = username
		h.renderAuthPage(c, http.StatusUnauthorized, "login.html", d)
		return
	}
	h.setSession(c, u.ID)
	h.trackEvent(c, "login_success")
	c.Redirect(http.StatusFound, "/app/upload")
}

func (h *handler) registerPage(c *gin.Context) {
	if !h.svc.MailConfig().Enabled || !h.svc.EmailRegisterEnabled() {
		c.Redirect(http.StatusFound, "/app/login")
		return
	}
	h.renderAuthPage(c, http.StatusOK, "register.html", h.authViewData(c))
}

// sendEmailCode 处理注册/登录验证码发送，随后回跳到来源认证页展示结果。
func (h *handler) sendEmailCode(c *gin.Context) {
	tr := h.tr(c)
	email := strings.TrimSpace(c.PostForm("email"))
	purpose := strings.TrimSpace(c.PostForm("purpose"))
	target := "/app/login"
	tab := "email"
	if purpose == "register" {
		target = "/app/register"
	} else {
		purpose = "login"
	}
	jsonResp := func(ok bool, msg string) {
		c.Header("Content-Type", "application/json; charset=utf-8")
		status := http.StatusOK
		if !ok {
			status = http.StatusBadRequest
		}
		c.JSON(status, gin.H{"ok": ok, "message": msg})
	}
	respond := func(errMsg, sentMsg string) {
		if strings.Contains(c.GetHeader("Accept"), "application/json") {
			if errMsg != "" {
				jsonResp(false, errMsg)
			} else {
				jsonResp(true, sentMsg)
			}
			return
		}
		authRedirect(c, target, tab, errMsg, sentMsg)
	}
	if !h.svc.MailConfig().Enabled || (purpose == "register" && !h.svc.EmailRegisterEnabled()) {
		respond(tr("邮箱验证未开启"), "")
		return
	}
	if err := h.svc.SendEmailCode(c.Request.Context(), email, purpose, detectLang(c)); err != nil {
		respond(tr(err.Error()), "")
		return
	}
	h.trackEvent(c, "email_code_sent")
	respond("", tr("验证码已发送，请查收邮件"))
}

// afterEmailAuth 为邮箱验证码登录/注册建立会话，首次开通的账号先引导设置密码。
func (h *handler) afterEmailAuth(c *gin.Context, u imagehub.User) {
	h.setSession(c, u.ID)
	if u.MustSetPassword {
		c.Redirect(http.StatusFound, "/app/set-password")
		return
	}
	c.Redirect(http.StatusFound, "/app/upload")
}

func (h *handler) emailLoginSubmit(c *gin.Context) {
	tr := h.tr(c)
	email := strings.TrimSpace(c.PostForm("email"))
	code := strings.TrimSpace(c.PostForm("code"))
	u, err := h.svc.AuthenticateByEmailCode(c.Request.Context(), email, code)
	if err != nil {
		authRedirect(c, "/app/login", "email", tr(err.Error()), "")
		return
	}
	if u.MustSetPassword {
		h.trackEvent(c, "register_success")
	} else {
		h.trackEvent(c, "login_success")
	}
	h.afterEmailAuth(c, u)
}

func (h *handler) registerSubmit(c *gin.Context) {
	tr := h.tr(c)
	email := strings.TrimSpace(c.PostForm("email"))
	code := strings.TrimSpace(c.PostForm("code"))
	u, err := h.svc.RegisterWithEmail(c.Request.Context(), email, code)
	if err != nil {
		authRedirect(c, "/app/register", "", tr(err.Error()), "")
		return
	}
	h.trackEvent(c, "register_success")
	h.afterEmailAuth(c, u)
}

func (h *handler) setPasswordPage(c *gin.Context) {
	u, loggedIn := h.currentUserFromContext(c)
	if !loggedIn || !u.MustSetPassword {
		c.Redirect(http.StatusFound, "/app/upload")
		return
	}
	h.render(c, http.StatusOK, "set-password.html", gin.H{
		"Email":    u.Email,
		"Username": u.Username,
		"Error":    "",
	})
}

func (h *handler) setPasswordSubmit(c *gin.Context) {
	u, loggedIn := h.currentUserFromContext(c)
	if !loggedIn || !u.MustSetPassword {
		c.Redirect(http.StatusFound, "/app/upload")
		return
	}
	tr := h.tr(c)
	showError := func(msg string) {
		h.render(c, http.StatusBadRequest, "set-password.html", gin.H{
			"Email":    u.Email,
			"Username": u.Username,
			"Error":    tr(msg),
		})
	}
	password := c.PostForm("password")
	confirm := c.PostForm("confirm_password")
	if len(password) < 6 {
		showError("密码长度至少 6 位")
		return
	}
	if password != confirm {
		showError("两次输入的密码不一致")
		return
	}
	if err := h.svc.SetUserPassword(u.ID, password); err != nil {
		showError(err.Error())
		return
	}
	c.Redirect(http.StatusFound, "/app/upload")
}

func (h *handler) logout(c *gin.Context) {
	h.clearSession(c)
	c.Redirect(http.StatusFound, "/")
}

type webCtx struct {
	AccountID    uint
	RepositoryID uint
	Owner        string
	Repo         string
	Ref          string
	Path         string
	Proxy        string
	Page         int
	ViewMode     string // 视图模式：仅由系统账号设置决定，htmx 请求由 X-View-Mode 请求头传入，首帧直出避免闪烁
}

const filesPageSize = 20

func uintParam(c *gin.Context, key string) uint {
	s := strings.TrimSpace(c.Query(key))
	if s == "" {
		s = strings.TrimSpace(c.PostForm(key))
	}
	n, _ := strconv.ParseUint(s, 10, 64)
	return uint(n)
}

func (h *handler) readCtx(c *gin.Context) webCtx {
	get := func(key string) string {
		if s := strings.TrimSpace(c.Query(key)); s != "" {
			return s
		}
		return strings.TrimSpace(c.PostForm(key))
	}
	p, _ := strconv.Atoi(get("page"))
	if p < 1 {
		p = 1
	}
	// 优先级：htmx 请求头（即时切换） > 系统账号预览模式（后台持久化） > 默认缩略图；不进入地址栏，也不使用 cookie
	viewMode := "grid"
	if u, _ := h.currentUserFromContext(c); u.ID != 0 && (u.ViewMode == "list" || u.ViewMode == "grid") {
		viewMode = u.ViewMode
	}
	if v := strings.ToLower(strings.TrimSpace(c.GetHeader("X-View-Mode"))); v == "list" || v == "grid" {
		viewMode = v
	}
	// Web 层完全无状态：只从地址栏（或携带 #ctx-form 的 htmx 请求）读取 owner/repo，
	// 绝不读取数据库里的「当前激活仓库」，也不接受内部 ID 覆盖。
	return webCtx{
		Owner:    get("owner"),
		Repo:     get("repo"),
		Ref:      get("ref"),
		Path:     get("path"),
		Proxy:    get("proxy"),
		Page:     p,
		ViewMode: viewMode,
	}
}

type pageInfo struct {
	Page       int
	PageSize   int
	Total      int
	TotalPages int
}

func paginateFiles(files []imagehub.FileInfo, page int) ([]imagehub.FileInfo, pageInfo) {
	total := len(files)
	totalPages := (total + filesPageSize - 1) / filesPageSize
	if totalPages < 1 {
		totalPages = 1
	}
	if page < 1 {
		page = 1
	}
	if page > totalPages {
		page = totalPages
	}
	start := (page - 1) * filesPageSize
	end := start + filesPageSize
	if start > total {
		start = total
	}
	if end > total {
		end = total
	}
	return files[start:end], pageInfo{Page: page, PageSize: filesPageSize, Total: total, TotalPages: totalPages}
}

// filesViewData 组织文件面板渲染所需的统一数据（含分页元数据）。
func (h *handler) filesViewData(c *gin.Context, ctx webCtx, files []imagehub.FileInfo, err error, toast, toastKind, formErr, formTarget string) gin.H {
	reqCtx := c.Request.Context()
	var branches []imagehub.BranchInfo
	var berr error
	if ctx.RepositoryID != 0 {
		branches, berr = h.svc.ListBranches(reqCtx, imagehub.ListBranchesArgs{
			RepositoryID: ctx.RepositoryID, Proxy: ctx.Proxy,
		})
	}
	shown, pg := paginateFiles(files, ctx.Page)
	// 同名覆盖后分支 URL 仍可能被 CDN 缓存，优先使用本地资产索引记录的 commit 固定链接。
	freshURLs := h.svc.FreshCDNURLs(c.Request.Context(), ctx.RepositoryID, shown)
	for i := range shown {
		if u := freshURLs[shown[i].Path]; u != "" {
			shown[i].CDNURL = u
		}
	}
	data := gin.H{
		"Ctx":             ctx,
		"Files":           shown,
		"Error":           errText(err),
		"Branches":        branches,
		"BranchesError":   errText(berr),
		"Breadcrumbs":     buildBreadcrumbs(ctx.Path, h.tr(c)("根目录")),
		"Page":            pg.Page,
		"PageSize":        pg.PageSize,
		"Total":           pg.Total,
		"TotalPages":      pg.TotalPages,
		"Toast":           toast,
		"ToastKind":       toastKind,
		"FormError":       formErr,
		"FormErrorTarget": formTarget,
		"ViewMode":        ctx.ViewMode,
	}
	return data
}

// resolveView 仅按 URL 中的 owner/repo 定位仓库，不依赖任何默认激活仓库或内部 ID。
// 未指定或指向未登记仓库时返回空视图，页面展示「未选择仓库」而非偷偷回退到别的仓库。
func (h *handler) resolveView(c *gin.Context, ctx webCtx) (webCtx, imagehub.RepositoryView, error) {
	empty := webCtx{Proxy: ctx.Proxy, Page: 1, ViewMode: ctx.ViewMode}
	if ctx.Owner == "" || ctx.Repo == "" {
		return empty, imagehub.RepositoryView{}, nil
	}
	repos, err := h.svc.ListRepositories(c.Request.Context())
	if err != nil {
		return empty, imagehub.RepositoryView{}, err
	}
	for _, r := range repos {
		if strings.EqualFold(r.Owner, ctx.Owner) && strings.EqualFold(r.Name, ctx.Repo) {
			ctx.AccountID = r.AccountID
			ctx.RepositoryID = r.ID
			ctx.Owner = r.Owner
			ctx.Repo = r.Name
			if ctx.Ref == "" {
				ctx.Ref = h.svc.RefreshDefaultBranch(c.Request.Context(), r.ID, ctx.Proxy)
				if ctx.Ref == "" {
					ctx.Ref = r.Branch
				}
			}
			return ctx, r, nil
		}
	}
	return empty, imagehub.RepositoryView{}, nil
}

type cdnMirror struct {
	Name string
	URL  string
	Desc string
}

// cdnMirrors 是设置面板中可单选的 CDN 镜像；顺序即展示顺序。
var cdnMirrors = []cdnMirror{
	{Name: "jsdmirror.com", URL: "https://cdn.jsdmirror.com", Desc: "国内快"},
	{Name: "jsdmirror.cn", URL: "https://cdn.jsdmirror.cn", Desc: "国内快"},
	{Name: "Fastly", URL: "https://fastly.jsdelivr.net", Desc: "官方节点"},
	{Name: "Gcore", URL: "https://gcore.jsdelivr.net", Desc: "官方节点"},
	{Name: "TestingCF", URL: "https://testingcf.jsdelivr.net", Desc: "官方节点"},
	{Name: "jsDelivr 官方", URL: "https://cdn.jsdelivr.net", Desc: "官方节点"},
}

type indexData struct {
	Ctx                webCtx
	Config             imagehub.Config
	AccountMode        bool
	CurrentUser        imagehub.UserView
	LoggedIn           bool
	MCPToken           string
	MCPURL             string
	CDNBase            string
	CDNMirrors         []cdnMirror
	CDNCustom          bool
	ProxyEnabled       bool
	ProxyLabel         string
	Transform          imagehub.TransformConfig
	ConvertConcurrency int
	ClientTransform    bool
	MaxBytesMBValue    int64
	Mail               imagehub.MailConfig
	Accounts           []imagehub.AccountView
	Repos              []imagehub.RepositoryView
	Files              []imagehub.FileInfo
	FilesError         string
	Page               int
	PageSize           int
	Total              int
	TotalPages         int
	ViewMode           string
	Branches           []imagehub.BranchInfo
	BranchesError      string
	Breadcrumbs        []crumb
	MaxBytesMB         string
	AccountsErr        string
	ReposErr           string
	Lang               string
	Theme              string
	Tr                 translator
	I18NJSON           template.JS
	CurrentPath        string
	ActiveNav          string
}

type crumb struct {
	Name string
	Path string
}

func (h *handler) index(c *gin.Context) {
	ctx := h.readCtx(c)
	// 分支与视图模式均由仓库默认分支 / cookie / 系统账号设置决定，不进入地址栏；
	// 旧链接中残留的 ?ref= / ?view= 在首页直接忽略，前端首次同步时会自动清理地址栏。
	ctx.Ref = ""
	ctx, view, err := h.resolveView(c, ctx)
	if err != nil {
		h.render(c, http.StatusInternalServerError, "layout.html", gin.H{"AccountsErr": err.Error()})
		return
	}
	user, loggedIn := h.currentUserFromContext(c)
	cdnBase := h.svc.CDNBaseForContext(c.Request.Context())
	cdnCustom := true
	for _, m := range cdnMirrors {
		if m.URL == cdnBase {
			cdnCustom = false
			break
		}
	}
	data := indexData{
		Ctx:                ctx,
		Config:             h.cfg,
		AccountMode:        h.svc.AccountMode(),
		CurrentUser:        imagehub.UserViewOf(user),
		LoggedIn:           loggedIn,
		MCPToken:           user.MCPToken,
		MCPURL:             h.cfg.MCPServiceURL(),
		ViewMode:           ctx.ViewMode,
		CDNBase:            cdnBase,
		CDNMirrors:         cdnMirrors,
		CDNCustom:          cdnCustom,
		ProxyEnabled:       h.svc.ProxyEnabled(),
		ProxyLabel:         h.proxyLabel(c, ctx.Proxy),
		Transform:          h.svc.TransformConfigForContext(c.Request.Context()),
		ConvertConcurrency: h.svc.ConvertConcurrency(),
		ClientTransform:    h.svc.ClientTransform(),
		MaxBytesMB:         humanSize(h.svc.MaxBytes()),
		MaxBytesMBValue:    (h.svc.MaxBytes() + (1 << 20) - 1) >> 20,
		Mail:               h.svc.MailConfig(),
	}
	data.Accounts, err = h.svc.ListAccounts(c.Request.Context())
	data.AccountsErr = errText(err)
	data.Repos, err = h.svc.ListRepositories(c.Request.Context())
	data.ReposErr = errText(err)
	data.Breadcrumbs = buildBreadcrumbs(ctx.Path, h.tr(c)("根目录"))

	if view.ID != 0 {
		var files []imagehub.FileInfo
		files, ctx, err, _ = h.listFilesWithFallback(c, ctx)
		data.Ctx = ctx
		data.FilesError = errText(err)
		// 分页元数据需基于完整列表计算，即使请求页超出范围也要回退到合法页。
		var pg pageInfo
		data.Files, pg = paginateFiles(files, ctx.Page)
		data.Page, data.PageSize, data.Total, data.TotalPages = pg.Page, pg.PageSize, pg.Total, pg.TotalPages
		var berr error
		data.Branches, berr = h.svc.ListBranches(c.Request.Context(), imagehub.ListBranchesArgs{
			RepositoryID: view.ID, Proxy: ctx.Proxy,
		})
		data.BranchesError = errText(berr)
	}
	h.render(c, http.StatusOK, "layout.html", data)
}

func (h *handler) proxyLabel(c *gin.Context, override string) string {
	if !h.svc.ProxyEnabled() {
		return h.tr(c)("直连（代理已停用）")
	}
	if s := strings.TrimSpace(override); s != "" {
		return imagehub.ProxySummary(s)
	}
	return imagehub.ProxySummary(h.cfg.ProxyURL)
}

// ---------- 资源导航（账号 + 已登记仓库合并为树形） ----------

type navigatorData struct {
	Accounts        []imagehub.AccountView
	Repos           []imagehub.RepositoryView
	SelectedOwner   string // 完全来自 URL，决定左侧展开哪个分组、高亮哪个仓库
	SelectedRepo    string
	Error           string
	Saved           string
	Toast           string
	ToastKind       string
	FormError       string // 弹窗内错误：通过 OOB 注入对应弹窗的错误槽
	FormErrorTarget string // 目标错误槽 DOM id
	Tr              translator
}

func (h *handler) navigatorView(c *gin.Context) navigatorData {
	ctx := h.readCtx(c)
	accounts, aerr := h.svc.ListAccounts(c.Request.Context())
	repos, rerr := h.svc.ListRepositories(c.Request.Context())
	return navigatorData{
		Accounts:      accounts,
		Repos:         repos,
		SelectedOwner: ctx.Owner,
		SelectedRepo:  ctx.Repo,
		Error:         errText(firstErr(aerr, rerr)),
	}
}

func (h *handler) navigatorPanel(c *gin.Context) {
	h.render(c, http.StatusOK, "frag_navigator.html", h.navigatorView(c))
}

// closeModal 让 htmx 在响应成功后触发关闭对应弹窗的事件。
func closeModal(c *gin.Context, id string) {
	c.Header("HX-Trigger", `{"modal-close":"`+id+`"}`)
}

func (h *handler) createAccount(c *gin.Context) {
	tr := h.tr(c)
	data := h.navigatorView(c)
	res, err := h.svc.CreateAccount(c.Request.Context(), imagehub.CreateAccountArgs{
		Name:          c.PostForm("name"),
		Token:         c.PostForm("token"),
		APIBase:       c.PostForm("api_base"),
		Proxy:         c.PostForm("proxy"),
		ProxyUsername: c.PostForm("proxy_username"),
		ProxyPassword: c.PostForm("proxy_password"),
	})
	if err != nil {
		data.FormError = err.Error()
		data.FormErrorTarget = "account-form-error"
	} else {
		data = h.navigatorView(c)
		data.Toast = tr("已添加账号 %s", res.Name)
		data.ToastKind = "success"
		closeModal(c, "modal-account")
		c.Header("HX-Refresh", "true")
	}
	h.render(c, http.StatusOK, "frag_navigator.html", data)
}

func (h *handler) deleteAccount(c *gin.Context) {
	tr := h.tr(c)
	data := h.navigatorView(c)
	id := uintParam(c, "id")
	if err := h.svc.DeleteAccount(c.Request.Context(), id); err != nil {
		data.Toast = tr("删除失败：%s", err.Error())
		data.ToastKind = "error"
	} else {
		data = h.navigatorView(c)
		data.Toast = tr("账号已删除")
		data.ToastKind = "success"
		c.Header("HX-Refresh", "true")
	}
	h.render(c, http.StatusOK, "frag_navigator.html", data)
}

func (h *handler) updateAccount(c *gin.Context) {
	tr := h.tr(c)
	data := h.navigatorView(c)
	id := uintParam(c, "id")
	args := imagehub.UpdateAccountArgs{
		ID:      id,
		Name:    c.PostForm("name"),
		Token:   c.PostForm("token"),
		APIBase: c.PostForm("api_base"),
	}
	// 编辑弹窗不回显代理凭据：留空表示保留原代理，填写才覆盖。
	var acc imagehub.Account
	if err := h.svc.DB().First(&acc, id).Error; err == nil {
		args.Proxy, args.ProxyUsername, args.ProxyPassword = acc.Proxy, acc.ProxyUsername, acc.ProxyPassword
	}
	if proxy := strings.TrimSpace(c.PostForm("proxy")); proxy != "" {
		args.Proxy = proxy
	}
	res, err := h.svc.UpdateAccount(c.Request.Context(), args)
	if err != nil {
		data.FormError = err.Error()
		data.FormErrorTarget = "account-edit-form-error"
	} else {
		data = h.navigatorView(c)
		data.Toast = tr("已更新账号 %s", res.Name)
		data.ToastKind = "success"
		closeModal(c, "modal-account-edit")
		c.Header("HX-Refresh", "true")
	}
	h.render(c, http.StatusOK, "frag_navigator.html", data)
}

// ---------- 仓库登记 ----------

func (h *handler) createRepository(c *gin.Context) {
	tr := h.tr(c)
	data := h.navigatorView(c)
	// 兼容旧的单值 url 与新的多行 urls（每行一个仓库地址）。
	raw := c.PostForm("urls")
	if raw == "" {
		raw = c.PostForm("url")
	}
	lines := make([]string, 0, 4)
	for _, line := range strings.Split(raw, "\n") {
		if s := strings.TrimSpace(line); s != "" {
			lines = append(lines, s)
		}
	}
	if len(lines) == 0 {
		data.FormError = tr("请至少填写一个仓库地址（每行一个）")
		data.FormErrorTarget = "repo-form-error"
		h.render(c, http.StatusOK, "frag_navigator.html", data)
		return
	}

	// 归属账号交给 service 按仓库 Owner 自动匹配；Web 不写任何激活状态。
	// 登记成功后通过 select-repo 事件把地址栏指向第一条登记成功的仓库。
	var okNames, failMsgs []string
	firstRepo := ""
	for _, u := range lines {
		res, err := h.svc.CreateRepository(c.Request.Context(), imagehub.CreateRepositoryArgs{
			URL:         u,
			Owner:       c.PostForm("owner"),
			Name:        c.PostForm("name"),
			Branch:      c.PostForm("branch"),
			Description: c.PostForm("description"),
		})
		if err != nil {
			failMsgs = append(failMsgs, u+"："+err.Error())
		} else {
			full := res.FullName + "@" + res.Branch
			okNames = append(okNames, full)
			if firstRepo == "" {
				firstRepo = full
			}
		}
	}
	data = h.navigatorView(c)
	if len(okNames) > 0 {
		data.Toast = tr("已登记 %d 个仓库：%s", len(okNames), strings.Join(okNames, "、"))
		data.ToastKind = "success"
	}
	if len(failMsgs) > 0 {
		failText := tr("%d 个失败：%s", len(failMsgs), strings.Join(failMsgs, "；"))
		data.FormError = failText
		data.FormErrorTarget = "repo-form-error"
	}
	// 全部成功时关闭弹窗并让前端把第一个仓库写入地址栏；若有失败则保留弹窗让用户看到错误详情。
	if len(okNames) > 0 && len(failMsgs) == 0 {
		c.Header("HX-Trigger", fmt.Sprintf(`{"modal-close":"modal-repo","select-repo":%s}`, strconv.Quote(firstRepo)))
	}
	h.render(c, http.StatusOK, "frag_navigator.html", data)
}

func (h *handler) deleteRepository(c *gin.Context) {
	tr := h.tr(c)
	data := h.navigatorView(c)
	id := uintParam(c, "id")
	if err := h.svc.DeleteRepository(c.Request.Context(), id); err != nil {
		data.Toast = tr("移除失败：%s", err.Error())
		data.ToastKind = "error"
	} else {
		data = h.navigatorView(c)
		data.Toast = tr("已从本地移除仓库登记")
		data.ToastKind = "success"
		c.Header("HX-Refresh", "true")
	}
	h.render(c, http.StatusOK, "frag_navigator.html", data)
}

// ---------- 文件浏览 ----------

// listFilesWithFallback 在显式分支已失效（远端删除/改名）时自动回退到 GitHub 当前默认分支并纠正 ctx.Ref。
func (h *handler) listFilesWithFallback(c *gin.Context, ctx webCtx) ([]imagehub.FileInfo, webCtx, error, bool) {
	files, err := h.svc.ListFiles(c.Request.Context(), imagehub.ListFilesArgs{
		RepositoryID: ctx.RepositoryID, Path: ctx.Path, Ref: ctx.Ref, Proxy: ctx.Proxy,
	})
	if err == nil || ctx.Ref == "" {
		return files, ctx, err, false
	}
	msg := strings.ToLower(err.Error())
	if !strings.Contains(msg, "no commit found for the ref") && !strings.Contains(msg, "404") {
		return files, ctx, err, false
	}
	def := h.svc.RefreshDefaultBranch(c.Request.Context(), ctx.RepositoryID, ctx.Proxy)
	if def == "" || def == ctx.Ref {
		return files, ctx, err, false
	}
	ctx.Ref = def
	files, err = h.svc.ListFiles(c.Request.Context(), imagehub.ListFilesArgs{
		RepositoryID: ctx.RepositoryID, Path: ctx.Path, Ref: ctx.Ref, Proxy: ctx.Proxy,
	})
	return files, ctx, err, true
}

func (h *handler) files(c *gin.Context) {
	ctx := h.readCtx(c)
	ctx, _, _ = h.resolveView(c, ctx)
	if ctx.RepositoryID == 0 {
		h.render(c, http.StatusOK, "frag_files.html", h.filesViewData(c, ctx, nil, nil, "", "", "", ""))
		return
	}
	files, ctx, err, fixed := h.listFilesWithFallback(c, ctx)
	h.render(c, http.StatusOK, "frag_files.html", h.filesViewData(c, ctx, files, err, "", "", "", ""))
	if fixed {
		_, _ = c.Writer.WriteString(`<input type="hidden" name="ref" id="ctx-ref" value="` + template.HTMLEscapeString(ctx.Ref) + `" hx-swap-oob="outerHTML">`)
	}
}

// ---------- 新建目录 ----------

func (h *handler) mkdir(c *gin.Context) {
	tr := h.tr(c)
	ctx := h.readCtx(c)
	ctx, _, _ = h.resolveView(c, ctx)
	if ctx.RepositoryID == 0 {
		h.render(c, http.StatusOK, "frag_files.html", h.filesViewData(c, ctx, nil, nil, "", "", tr("请先从左侧选择一个仓库"), "mkdir-form-error"))
		return
	}
	name := strings.TrimSpace(c.PostForm("dir"))
	dirPath := strings.Trim(strings.Trim(ctx.Path, "/")+"/"+name, "/")
	res, err := h.svc.CreateDirectory(c.Request.Context(), imagehub.CreateDirectoryArgs{
		RepositoryID: ctx.RepositoryID, Path: dirPath, Ref: ctx.Ref, Proxy: ctx.Proxy,
	})
	toast, kind := tr("已创建目录 %s", name), "success"
	var formErr, formTarget string
	if err != nil {
		toast, kind = "", ""
		formErr, formTarget = tr("创建目录失败：%s", err.Error()), "mkdir-form-error"
	} else {
		closeModal(c, "modal-mkdir")
		if !res.Created {
			toast = tr("目录已存在：%s", name)
		}
	}
	files, listErr := h.svc.ListFiles(c.Request.Context(), imagehub.ListFilesArgs{
		RepositoryID: ctx.RepositoryID, Path: ctx.Path, Ref: ctx.Ref, Proxy: ctx.Proxy,
	})
	h.render(c, http.StatusOK, "frag_files.html", h.filesViewData(c, ctx, files, listErr, toast, kind, formErr, formTarget))
}

// ---------- CDN 镜像设置 ----------

func (h *handler) setCDN(c *gin.Context) {
	tr := h.tr(c)
	c.Header("Content-Type", "text/html; charset=utf-8")
	base := c.PostForm("cdn_base")
	if base == "__custom__" {
		base = c.PostForm("cdn_custom")
	}
	_, err := h.svc.SetCDNBase(c.Request.Context(), base)
	if err != nil {
		c.String(http.StatusOK, dismissibleAlertHTML(err.Error(), tr))
		return
	}
	closeModal(c, "settings-modal")
	c.Header("HX-Refresh", "true")
	c.String(http.StatusOK, "<div class=\"alert alert-success\">%s</div>", template.HTMLEscapeString(tr("已切换 CDN 镜像，页面即将刷新…")))
}

// ---------- 代理总开关 ----------

func (h *handler) setProxyEnabled(c *gin.Context) {
	tr := h.tr(c)
	if !h.requireAdmin(c) {
		return
	}
	enabled := c.PostForm("enabled")
	on := strings.EqualFold(enabled, "on") || strings.EqualFold(enabled, "true") || enabled == "1"
	if err := h.svc.SetProxyEnabled(c.Request.Context(), on); err != nil {
		c.Header("Content-Type", "text/html; charset=utf-8")
		c.String(http.StatusOK, dismissibleAlertHTML(err.Error(), tr))
		return
	}
	label := h.proxyLabel(c, h.readCtx(c).Proxy)
	c.Header("HX-Trigger", `{"proxy-changed":""}`)
	c.Header("Content-Type", "text/html; charset=utf-8")
	c.String(http.StatusOK,
		`<div class="alert alert-success">%s</div>`+
			`<span id="proxy-status-tag" class="tag" hx-swap-oob="innerHTML">%s</span>`,
		template.HTMLEscapeString(tr("已%s代理，新请求立即生效", tr(map[bool]string{true: "启用", false: "停用"}[on]))), template.HTMLEscapeString(label))
}

// setClientTransform 保存「开启前端格式处理」开关（仅管理员）。
func (h *handler) setClientTransform(c *gin.Context) {
	tr := h.tr(c)
	if !h.requireAdmin(c) {
		return
	}
	on := formBool(c, "enabled")
	if err := h.svc.SetClientTransform(on); err != nil {
		c.Header("Content-Type", "text/html; charset=utf-8")
		c.String(http.StatusOK, dismissibleAlertHTML(err.Error(), tr))
		return
	}
	c.Header("HX-Trigger", `{"client-transform-changed":""}`)
	c.Header("Content-Type", "text/html; charset=utf-8")
	c.String(http.StatusOK,
		`<div class="alert alert-success">%s</div>`+
			`<span id="client-transform-status-tag" class="tag" hx-swap-oob="innerHTML">%s</span>`,
		template.HTMLEscapeString(tr("已%s前端格式处理，Web 上传由浏览器完成转换与缩略图", tr(map[bool]string{true: "开启", false: "关闭"}[on]))),
		template.HTMLEscapeString(tr(map[bool]string{true: "已开启", false: "未开启"}[on])))
}

// ---------- 账号模式与预览模式 ----------

func formBool(c *gin.Context, key string) bool {
	v := strings.TrimSpace(c.PostForm(key))
	return strings.EqualFold(v, "on") || strings.EqualFold(v, "true") || v == "1"
}

func (h *handler) setAccountMode(c *gin.Context) {
	tr := h.tr(c)
	if !h.requireAdmin(c) {
		return
	}
	on := formBool(c, "enabled")
	if err := h.svc.SetAccountMode(c.Request.Context(), on); err != nil {
		c.Header("Content-Type", "text/html; charset=utf-8")
		c.String(http.StatusOK, dismissibleAlertHTML(err.Error(), tr))
		return
	}
	if on {
		// 开启多账号模式时保持当前管理员登录态，避免操作者被挡在登录页外
		if admin, err := h.svc.DefaultAdmin(); err == nil {
			h.setSession(c, admin.ID)
		}
	}
	c.Header("HX-Trigger", `{"account-mode-changed":""}`)
	c.Header("Content-Type", "text/html; charset=utf-8")
	c.String(http.StatusOK,
		`<div class="alert alert-success">%s</div>`+
			`<span id="account-mode-status-tag" class="tag" hx-swap-oob="innerHTML">%s</span>`,
		template.HTMLEscapeString(tr("已%s多账号模式，%s",
			tr(map[bool]string{true: "开启", false: "关闭"}[on]),
			tr(map[bool]string{true: "Web 界面访问需登录系统账号", false: "Web 界面使用默认管理员工作区，无需登录"}[on]))),
		template.HTMLEscapeString(tr(map[bool]string{true: "已开启", false: "未开启"}[on])))
}

func (h *handler) setViewMode(c *gin.Context) {
	mode := strings.TrimSpace(c.PostForm("view"))
	if uid := imagehub.UserIDFromContext(c.Request.Context()); uid != 0 && (mode == "list" || mode == "grid") {
		_ = h.svc.SetUserViewMode(uid, mode)
	}
	c.Status(http.StatusNoContent)
}

// setTransform 保存当前系统账号的格式转换与 WebP 缩略图配置（支持部分字段更新）。
func (h *handler) setTransform(c *gin.Context) {
	tr := h.tr(c)
	_ = c.Request.ParseForm()
	cfg := h.svc.TransformConfigForContext(c.Request.Context())
	has := func(key string) bool {
		_, ok := c.Request.PostForm[key]
		return ok
	}
	if has("convert_format") {
		cfg.ConvertFormat = c.PostForm("convert_format")
	}
	if has("thumb_enabled") {
		v := strings.ToLower(strings.TrimSpace(c.PostForm("thumb_enabled")))
		cfg.ThumbEnabled = v == "true" || v == "1" || v == "on"
	}
	if has("thumb_max_width") {
		n, err := strconv.Atoi(strings.TrimSpace(c.PostForm("thumb_max_width")))
		if err != nil {
			c.String(http.StatusBadRequest, tr("缩略图最大宽度必须是数字"))
			return
		}
		cfg.ThumbMaxWidth = n
	}
	if has("thumb_max_height") {
		n, err := strconv.Atoi(strings.TrimSpace(c.PostForm("thumb_max_height")))
		if err != nil {
			c.String(http.StatusBadRequest, tr("缩略图最大高度必须是数字"))
			return
		}
		cfg.ThumbMaxHeight = n
	}
	if has("thumb_fit") {
		cfg.ThumbFit = c.PostForm("thumb_fit")
	}
	if err := h.svc.SetTransformConfig(c.Request.Context(), cfg); err != nil {
		c.String(http.StatusBadRequest, err.Error())
		return
	}
	c.Status(http.StatusNoContent)
}

// setConcurrency 保存转换任务最大并发数（仅管理员）。
func (h *handler) setConcurrency(c *gin.Context) {
	tr := h.tr(c)
	if !h.requireAdmin(c) {
		return
	}
	n, err := strconv.Atoi(strings.TrimSpace(c.PostForm("concurrency")))
	if err != nil || n < 1 || n > 32 {
		c.Header("Content-Type", "text/html; charset=utf-8")
		c.String(http.StatusOK, `<div class="alert alert-error dismissible"><span>%s</span><button type="button" class="alert-close" data-alert-close aria-label="关闭">×</button></div>`, template.HTMLEscapeString(tr("并发数需为 1 ~ 32 的整数")))
		return
	}
	if err := h.svc.SetConvertConcurrency(n); err != nil {
		c.Header("Content-Type", "text/html; charset=utf-8")
		c.String(http.StatusOK, dismissibleAlertHTML(err.Error(), tr))
		return
	}
	c.Header("Content-Type", "text/html; charset=utf-8")
	c.String(http.StatusOK,
		`<div class="alert alert-success">%s</div>`+
			`<span id="concurrency-status-tag" class="tag" hx-swap-oob="innerHTML">%s</span>`,
		template.HTMLEscapeString(tr("已设置转换并发数为 %d", n)), template.HTMLEscapeString(tr("%d 并发", n)))
}

// setMaxBytes 保存服务级单文件上限（仅管理员，单位 MB）。
func (h *handler) setMaxBytes(c *gin.Context) {
	tr := h.tr(c)
	if !h.requireAdmin(c) {
		return
	}
	mb, err := strconv.ParseInt(strings.TrimSpace(c.PostForm("max_bytes_mb")), 10, 64)
	if err != nil || mb < 1 || mb > imagehub.GitHubContentsMaxBytes>>20 {
		c.Header("Content-Type", "text/html; charset=utf-8")
		c.String(http.StatusOK, dismissibleAlertHTML(tr("单文件上限需为 1 ~ 100 MB 的整数"), tr))
		return
	}
	if err := h.svc.SetMaxBytes(mb << 20); err != nil {
		c.Header("Content-Type", "text/html; charset=utf-8")
		c.String(http.StatusOK, dismissibleAlertHTML(err.Error(), tr))
		return
	}
	label := humanSize(mb << 20)
	c.Header("Content-Type", "text/html; charset=utf-8")
	c.String(http.StatusOK,
		`<div class="alert alert-success">%s</div>`+
			`<span id="max-bytes-status-tag" class="tag" hx-swap-oob="innerHTML">%s</span>`+
			`<div class="dropzone-sub" id="max-bytes-hint" hx-swap-oob="outerHTML">%s</div>`,
		template.HTMLEscapeString(tr("已设置单文件上限为 %s", label)),
		template.HTMLEscapeString(label),
		template.HTMLEscapeString(tr("单文件 ≤ %s", label)))
}

// setMail 保存邮箱注册/验证码登录开关与 oqumail 邮件服务配置（仅管理员）。
func (h *handler) setMail(c *gin.Context) {
	tr := h.tr(c)
	if !h.requireAdmin(c) {
		return
	}
	cfg := h.svc.MailConfig()
	cfg.Enabled = formBool(c, "email_auth_enabled")
	cfg.RegisterEnabled = formBool(c, "email_register_enabled")
	cfg.APIURL = strings.TrimSpace(c.PostForm("mail_api_url"))
	cfg.APIKey = strings.TrimSpace(c.PostForm("mail_api_key")) // 留空保持原值
	cfg.From = strings.TrimSpace(c.PostForm("mail_from"))
	cfg.FromName = strings.TrimSpace(c.PostForm("mail_from_name"))
	if err := h.svc.SetMailConfig(cfg); err != nil {
		c.Header("Content-Type", "text/html; charset=utf-8")
		c.String(http.StatusOK, dismissibleAlertHTML(tr(err.Error()), tr))
		return
	}
	status := tr("未开启")
	if cfg.Enabled {
		status = tr("已开启")
	}
	c.Header("Content-Type", "text/html; charset=utf-8")
	c.String(http.StatusOK,
		`<div class="alert alert-success">%s</div>`+
			`<span id="mail-status-tag" class="tag" hx-swap-oob="innerHTML">%s</span>`,
		template.HTMLEscapeString(tr("已保存邮箱与邮件配置")),
		template.HTMLEscapeString(status))
}

// testMail 用当前配置向指定邮箱发送测试邮件，方便管理员核对 API Key 与发送人。
func (h *handler) testMail(c *gin.Context) {
	tr := h.tr(c)
	if !h.requireAdmin(c) {
		return
	}
	if err := h.svc.SendTestMail(c.Request.Context(), c.PostForm("test_email"), detectLang(c)); err != nil {
		c.Header("Content-Type", "text/html; charset=utf-8")
		c.String(http.StatusOK, dismissibleAlertHTML(tr(err.Error()), tr))
		return
	}
	c.Header("Content-Type", "text/html; charset=utf-8")
	c.String(http.StatusOK, `<div class="alert alert-success">%s</div>`, template.HTMLEscapeString(tr("测试邮件已发送")))
}

// ---------- 管理员：系统账号管理 ----------

func (h *handler) requireAdmin(c *gin.Context) bool {
	u, _ := h.currentUserFromContext(c)
	if !u.IsAdmin || u.Disabled {
		c.String(http.StatusForbidden, h.tr(c)("仅管理员可执行此操作"))
		return false
	}
	return true
}

func (h *handler) usersViewData(c *gin.Context) gin.H {
	page, _ := strconv.Atoi(c.Query("page"))
	if page < 1 {
		page = 1
	}
	keyword := strings.TrimSpace(c.Query("q"))
	users, total, err := h.svc.ListUsers(page, 10, keyword)
	totalPages := (int(total) + 9) / 10
	if totalPages < 1 {
		totalPages = 1
	}
	if page > totalPages {
		page = totalPages
		users, total, err = h.svc.ListUsers(page, 10, keyword)
	}
	u, _ := h.currentUserFromContext(c)
	return gin.H{
		"Users":           users,
		"Total":           total,
		"Page":            page,
		"TotalPages":      totalPages,
		"Keyword":         keyword,
		"AccountMode":     h.svc.AccountMode(),
		"CurrentUser":     imagehub.UserViewOf(u),
		"Error":           errText(err),
		"Toast":           "",
		"ToastKind":       "",
		"FormError":       "",
		"FormErrorTarget": "",
	}
}

// requireUserMgmt 仅在开启多系统账号模式时开放系统账号管理入口。
func (h *handler) requireUserMgmt(c *gin.Context) bool {
	if !h.svc.AccountMode() {
		c.Status(http.StatusNotFound)
		return false
	}
	return h.requireAdmin(c)
}

func (h *handler) usersPage(c *gin.Context) {
	if !h.requireUserMgmt(c) {
		return
	}
	h.render(c, http.StatusOK, "users.html", h.usersViewData(c))
}

func (h *handler) createUser(c *gin.Context) {
	if !h.requireUserMgmt(c) {
		return
	}
	_, err := h.svc.CreateSystemUser(imagehub.CreateUserArgs{
		Username: c.PostForm("username"),
		Password: c.PostForm("password"),
		Email:    strings.TrimSpace(c.PostForm("email")),
		IsAdmin:  formBool(c, "is_admin"),
		ViewMode: c.PostForm("view_mode"),
		CDNBase:  c.PostForm("cdn_base"),
	})
	if err != nil {
		h.renderUserFormError(c, "user-add-form-error", err.Error())
		return
	}
	closeModal(c, "modal-user-add")
	c.Header("HX-Refresh", "true")
	c.Status(http.StatusNoContent)
}

func (h *handler) updateUser(c *gin.Context) {
	if !h.requireUserMgmt(c) {
		return
	}
	id := uintParam(c, "id")
	admin := formBool(c, "is_admin")
	disabled := formBool(c, "disabled")
	email := strings.TrimSpace(c.PostForm("email"))
	_, err := h.svc.UpdateSystemUser(imagehub.UpdateUserArgs{
		ID:       id,
		Username: c.PostForm("username"),
		Email:    &email,
		IsAdmin:  &admin,
		Disabled: &disabled,
		ViewMode: c.PostForm("view_mode"),
		CDNBase:  c.PostForm("cdn_base"),
	})
	if err != nil {
		h.renderUserFormError(c, "user-edit-form-error", err.Error())
		return
	}
	closeModal(c, "modal-user-edit")
	c.Header("HX-Refresh", "true")
	c.Status(http.StatusNoContent)
}

func (h *handler) updateUserPassword(c *gin.Context) {
	if !h.requireUserMgmt(c) {
		return
	}
	_, err := h.svc.UpdateSystemUser(imagehub.UpdateUserArgs{
		ID:       uintParam(c, "id"),
		Password: c.PostForm("password"),
	})
	if err != nil {
		h.renderUserFormError(c, "user-password-form-error", err.Error())
		return
	}
	closeModal(c, "modal-user-password")
	c.Header("HX-Refresh", "true")
	c.Status(http.StatusNoContent)
}

func dismissibleAlertHTML(message string, tr translator) string {
	return fmt.Sprintf(`<div class="alert alert-error dismissible"><span>%s</span><button type="button" class="alert-close" data-alert-close aria-label="%s">×</button></div>`,
		template.HTMLEscapeString(message), template.HTMLEscapeString(tr("关闭")))
}

func (h *handler) renderUserFormError(c *gin.Context, target, message string) {
	c.Header("Content-Type", "text/html; charset=utf-8")
	c.String(http.StatusOK,
		`<div id="%s" class="form-error-slot" hx-swap-oob="innerHTML">%s</div>`,
		template.HTMLEscapeString(target), dismissibleAlertHTML(message, h.tr(c)))
}

func (h *handler) deleteUser(c *gin.Context) {
	if !h.requireUserMgmt(c) {
		return
	}
	if err := h.svc.DeleteSystemUser(uintParam(c, "id")); err != nil {
		c.Header("Content-Type", "text/html; charset=utf-8")
		c.String(http.StatusOK, `<div id="toast" class="toast-slot" hx-swap-oob="innerHTML"><div class="toast toast-error">%s</div></div>`, template.HTMLEscapeString(h.tr(c)("删除失败：%s", err.Error())))
		return
	}
	c.Header("HX-Refresh", "true")
	c.Status(http.StatusNoContent)
}

// ---------- 上传与删除 ----------

type uploadEntry struct {
	Name   string
	Result imagehub.UploadResult
	Error  string
}

func (h *handler) upload(c *gin.Context) {
	tr := h.tr(c)
	ctx := h.readCtx(c)
	ctx, _, _ = h.resolveView(c, ctx)
	failUpload := func(detail string) {
		h.svc.RecordActivity(c.Request.Context(), imagehub.Activity{
			Kind: "upload", Path: ctx.Path, Repository: ctx.Owner + "/" + ctx.Repo,
			Status: "failed", Detail: detail,
		})
	}
	if ctx.RepositoryID == 0 {
		msg := tr("请先从左侧选择一个仓库")
		failUpload(msg)
		h.render(c, http.StatusOK, "frag_upload.html", h.uploadView(c, ctx, nil, fmt.Errorf("%s", msg), tr))
		return
	}
	form, err := c.MultipartForm()
	if err != nil {
		failUpload(err.Error())
		h.render(c, http.StatusOK, "frag_upload.html", h.uploadView(c, ctx, nil, fmt.Errorf("%s: %w", tr("解析上传表单失败"), err), tr))
		return
	}
	headers := form.File["files"]
	if len(headers) == 0 {
		headers = form.File["file"]
	}
	if len(headers) == 0 {
		msg := tr("请选择要上传的文件")
		failUpload(msg)
		h.render(c, http.StatusOK, "frag_upload.html", h.uploadView(c, ctx, nil, fmt.Errorf("%s", msg), tr))
		return
	}

	clientMode := h.svc.ClientTransform() && formBool(c, "client_transform")
	entries := make([]uploadEntry, 0, len(headers))
	for i, header := range headers {
		f, err := header.Open()
		if err != nil {
			entries = append(entries, uploadEntry{Name: header.Filename, Error: err.Error()})
			continue
		}
		maxBytes := h.svc.MaxBytes()
		data, err := io.ReadAll(io.LimitReader(f, maxBytes+1))
		f.Close()
		if err != nil {
			entries = append(entries, uploadEntry{Name: header.Filename, Error: err.Error()})
			continue
		}
		if int64(len(data)) > maxBytes {
			msg := tr("文件超过上限 %s", humanSize(maxBytes))
			entries = append(entries, uploadEntry{Name: header.Filename, Error: msg})
			h.svc.RecordActivity(c.Request.Context(), imagehub.Activity{
				Kind: "upload", Filename: header.Filename, Path: ctx.Path,
				Repository: ctx.Owner + "/" + ctx.Repo, Status: "failed", Detail: msg,
			})
			continue
		}
		args := imagehub.UploadImageArgs{
			ImageBase64:  base64.StdEncoding.EncodeToString(data),
			Filename:     header.Filename,
			Path:         ctx.Path,
			RepositoryID: ctx.RepositoryID,
			Branch:       ctx.Ref,
			Proxy:        ctx.Proxy,
		}
		var client *imagehub.ClientTransformUpload
		if clientMode {
			client = &imagehub.ClientTransformUpload{}
			if thumb, ok := readClientThumb(form, i, h.svc.MaxBytes()); ok {
				client.ThumbData = thumb
			}
		}
		var res imagehub.UploadResult
		if client != nil {
			res, err = h.svc.UploadImageWithClientTransform(c.Request.Context(), args, client)
		} else {
			res, err = h.svc.UploadImage(c.Request.Context(), args)
		}
		if err != nil {
			entries = append(entries, uploadEntry{Name: header.Filename, Error: err.Error()})
			continue
		}
		entries = append(entries, uploadEntry{Name: header.Filename, Result: res})
		h.trackEvent(c, "upload_success")
		if res.ThumbnailURL != "" || uploadConverted(header.Filename, res.Path) {
			h.trackEvent(c, "convert_success")
		}
	}

	h.render(c, http.StatusOK, "frag_upload.html", h.uploadView(c, ctx, entries, nil, tr))
}

// readClientThumb 读取浏览器生成的 WebP 缩略图，仅接受合法的 RIFF/WEBP 字节且不超过单文件上限。
func readClientThumb(form *multipart.Form, index int, maxBytes int64) ([]byte, bool) {
	headers := form.File["client_thumb_"+strconv.Itoa(index)]
	if len(headers) == 0 {
		return nil, false
	}
	f, err := headers[0].Open()
	if err != nil {
		return nil, false
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, maxBytes+1))
	if err != nil || int64(len(data)) > maxBytes || len(data) < 12 {
		return nil, false
	}
	if string(data[:4]) != "RIFF" || string(data[8:12]) != "WEBP" {
		return nil, false
	}
	return data, true
}

// uploadConverted 判断上传结果是否发生了格式转换（原始扩展名与目标扩展名不一致）。
func uploadConverted(filename, resultPath string) bool {
	a := strings.ToLower(path.Ext(filename))
	b := strings.ToLower(path.Ext(resultPath))
	return a != "" && b != "" && a != b
}

func (h *handler) uploadView(c *gin.Context, ctx webCtx, entries []uploadEntry, fatal error, tr translator) gin.H {
	var files []imagehub.FileInfo
	var listErr error
	if ctx.RepositoryID != 0 {
		files, listErr = h.svc.ListFiles(c.Request.Context(), imagehub.ListFilesArgs{
			RepositoryID: ctx.RepositoryID, Path: ctx.Path, Ref: ctx.Ref, Proxy: ctx.Proxy,
		})
	}
	var okCount, failCount int
	for _, e := range entries {
		if e.Error == "" {
			okCount++
		} else {
			failCount++
		}
	}
	toast := ""
	switch {
	case fatal != nil:
		toast = tr("上传失败：%s", fatal.Error())
	case okCount > 0 && failCount > 0:
		toast = tr("已上传 %d 个文件，%d 个失败", okCount, failCount)
	case okCount > 0:
		toast = tr("上传完成：%d 个文件已就绪", okCount)
	case failCount > 0:
		toast = tr("%d 个文件上传失败", failCount)
	}
	toastKind := "success"
	if fatal != nil || failCount > 0 {
		toastKind = "error"
	}
	data := h.filesViewData(c, ctx, files, listErr, toast, toastKind, "", "")
	data["FilesError"] = errText(listErr)
	data["Entries"] = entries
	data["Fatal"] = errText(fatal)
	return data
}

func (h *handler) delete(c *gin.Context) {
	tr := h.tr(c)
	ctx := h.readCtx(c)
	ctx, _, _ = h.resolveView(c, ctx)
	if ctx.RepositoryID == 0 {
		h.render(c, http.StatusOK, "frag_files.html", h.filesViewData(c, ctx, nil, nil, tr("请先从左侧选择一个仓库"), "error", "", ""))
		return
	}
	filePath := strings.TrimSpace(c.PostForm("target"))
	if filePath == "" {
		filePath = ctx.Path
	}
	_, err := h.svc.DeleteFile(c.Request.Context(), imagehub.DeleteFileArgs{
		Path: filePath, RepositoryID: ctx.RepositoryID, Ref: ctx.Ref, Proxy: ctx.Proxy,
	})
	files, listErr := h.svc.ListFiles(c.Request.Context(), imagehub.ListFilesArgs{
		RepositoryID: ctx.RepositoryID, Path: ctx.Path, Ref: ctx.Ref, Proxy: ctx.Proxy,
	})
	toast, kind := tr("已删除 %s", filePath), "success"
	if err != nil {
		toast, kind = tr("删除失败：%s", err.Error()), "error"
	}
	h.render(c, http.StatusOK, "frag_files.html", h.filesViewData(c, ctx, files, listErr, toast, kind, "", ""))
}

func (h *handler) deleteDir(c *gin.Context) {
	tr := h.tr(c)
	ctx := h.readCtx(c)
	ctx, _, _ = h.resolveView(c, ctx)
	if ctx.RepositoryID == 0 {
		h.render(c, http.StatusOK, "frag_files.html", h.filesViewData(c, ctx, nil, nil, tr("请先从左侧选择一个仓库"), "error", "", ""))
		return
	}
	dirPath := strings.Trim(strings.TrimSpace(c.PostForm("target")), "/")
	if dirPath == "" {
		dirPath = strings.Trim(ctx.Path, "/")
	}
	_, err := h.svc.DeleteDirectory(c.Request.Context(), imagehub.DeleteDirectoryArgs{
		Path: dirPath, RepositoryID: ctx.RepositoryID, Ref: ctx.Ref, Proxy: ctx.Proxy,
	})
	toast, kind := tr("已删除目录 %s（含全部子文件）", dirPath), "success"
	if err != nil {
		toast, kind = tr("删除目录失败：%s", err.Error()), "error"
	} else if ctx.Path == dirPath || strings.HasPrefix(ctx.Path, dirPath+"/") {
		// 当前正位于被删目录内时退到父目录，避免刷新出 404。
		ctx.Path = parentPath(dirPath)
		ctx.Page = 1
	}
	files, listErr := h.svc.ListFiles(c.Request.Context(), imagehub.ListFilesArgs{
		RepositoryID: ctx.RepositoryID, Path: ctx.Path, Ref: ctx.Ref, Proxy: ctx.Proxy,
	})
	h.render(c, http.StatusOK, "frag_files.html", h.filesViewData(c, ctx, files, listErr, toast, kind, "", ""))
}

// ---------- 用户上传与转换记录 ----------

const activityPageSize = 20

func (h *handler) activityPanel(c *gin.Context) {
	kind := strings.TrimSpace(c.Query("kind"))
	if kind != "convert" {
		kind = "upload"
	}
	page, _ := strconv.Atoi(c.Query("page"))
	if page < 1 {
		page = 1
	}
	items, total, err := h.svc.ListActivities(c.Request.Context(), kind, page, activityPageSize)
	totalPages := int((total + int64(activityPageSize) - 1) / int64(activityPageSize))
	if totalPages < 1 {
		totalPages = 1
	}
	if page > totalPages {
		page = totalPages
		items, total, err = h.svc.ListActivities(c.Request.Context(), kind, page, activityPageSize)
	}
	h.render(c, http.StatusOK, "frag_activity.html", gin.H{
		"Kind":       kind,
		"Activities": items,
		"Page":       page,
		"Total":      total,
		"TotalPages": totalPages,
		"Error":      errText(err),
	})
}

// historyPage 提供按系统账号隔离的完整上传与转换历史查看页。
func (h *handler) historyPage(c *gin.Context) {
	u, loggedIn := h.currentUserFromContext(c)
	f := imagehub.ActivityFilter{
		Kind:     c.Query("kind"),
		Status:   c.Query("status"),
		Keyword:  c.Query("q"),
		Page:     queryInt(c, "page"),
		PageSize: activityPageSize,
	}
	items, total, err := h.svc.ListActivitiesFiltered(c.Request.Context(), f)
	totalPages := int((total + int64(activityPageSize) - 1) / int64(activityPageSize))
	if totalPages < 1 {
		totalPages = 1
	}
	if f.Page > totalPages {
		f.Page = totalPages
		items, total, err = h.svc.ListActivitiesFiltered(c.Request.Context(), f)
	}
	h.render(c, http.StatusOK, "history.html", gin.H{
		"CurrentUser": u,
		"LoggedIn":    loggedIn,
		"AccountMode": h.svc.AccountMode(),
		"MCPURL":      h.cfg.MCPServiceURL(),
		"MCPToken":    u.MCPToken,
		"Kind":        f.Kind,
		"Status":      f.Status,
		"Keyword":     f.Keyword,
		"Activities":  items,
		"Page":        f.Page,
		"Total":       total,
		"TotalPages":  totalPages,
		"Error":       errText(err),
	})
}

func queryInt(c *gin.Context, name string) int {
	n, _ := strconv.Atoi(strings.TrimSpace(c.Query(name)))
	if n < 1 {
		return 1
	}
	return n
}

func parentPath(p string) string {
	p = strings.Trim(p, "/")
	if i := strings.LastIndex(p, "/"); i >= 0 {
		return p[:i]
	}
	return ""
}

func buildBreadcrumbs(p, rootName string) []crumb {
	p = strings.Trim(p, "/")
	out := []crumb{{Name: rootName, Path: ""}}
	if p == "" {
		return out
	}
	cur := ""
	for _, seg := range strings.Split(p, "/") {
		if seg == "" {
			continue
		}
		cur = strings.Trim(cur+"/"+seg, "/")
		out = append(out, crumb{Name: seg, Path: cur})
	}
	return out
}

func errText(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

func firstErr(errs ...error) error {
	for _, err := range errs {
		if err != nil {
			return err
		}
	}
	return nil
}

func humanSize(n int64) string {
	if n < 1024 {
		return strconv.FormatInt(n, 10) + " B"
	}
	units := []string{"KB", "MB", "GB"}
	v := float64(n)
	i := -1
	for v >= 1024 && i < len(units)-1 {
		v /= 1024
		i++
	}
	if v == float64(int64(v)) {
		return fmt.Sprintf("%.0f %s", v, units[i])
	}
	return fmt.Sprintf("%.1f %s", v, units[i])
}
