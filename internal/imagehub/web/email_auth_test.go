package web_test

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"testing"

	"github.com/gin-gonic/gin"

	"img-hub/internal/imagehub"
)

type mockMailServer struct {
	mu      sync.Mutex
	payload map[string]interface{}
	auth    string
	code    string
	calls   int
}

func (m *mockMailServer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)
	var payload map[string]interface{}
	_ = json.Unmarshal(body, &payload)
	m.mu.Lock()
	m.payload = payload
	m.auth = r.Header.Get("Authorization")
	m.calls++
	if subject, _ := payload["subject"].(string); subject != "" {
		if found := regexp.MustCompile(`\d{6}`).FindString(subject); found != "" {
			m.code = found
		}
	}
	m.mu.Unlock()
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte(`{"ok":true}`))
}

func (m *mockMailServer) snapshot() (map[string]interface{}, string, string, int) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.payload, m.auth, m.code, m.calls
}

func setupMail(t *testing.T) (*gin.Engine, *imagehub.Service, *mockMailServer, *http.Cookie) {
	t.Helper()
	mail := &mockMailServer{}
	api := httptest.NewServer(mail)
	t.Cleanup(api.Close)
	r, _, svc := setupWithService(t, "")
	admin := loginAs(t, r, "admin", imagehub.DefaultAdminPassword)
	form := url.Values{
		"email_auth_enabled":     {"on"},
		"email_register_enabled": {"on"},
		"mail_api_url":           {api.URL},
		"mail_api_key":           {"test-api-key"},
		"mail_from":              {"sender@example.com"},
		"mail_from_name":         {"imghub.redtea.top"},
	}
	w := doWithCookie(r, http.MethodPost, "/app/settings/mail", form.Encode(), "application/x-www-form-urlencoded", admin)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "已保存邮箱与邮件配置") {
		t.Fatalf("保存邮件配置失败: %d %s", w.Code, w.Body.String())
	}
	return r, svc, mail, admin
}

// favicon.svg 直出并被所有页面引用，favicon.ico 重定向避免 404。
func TestWebFavicon(t *testing.T) {
	r, _ := setup(t, "")
	w := do(r, http.MethodGet, "/favicon.svg", nil, "")
	if w.Code != http.StatusOK || !strings.Contains(w.Header().Get("Content-Type"), "image/svg+xml") ||
		!strings.Contains(w.Body.String(), "<svg") {
		t.Fatalf("/favicon.svg 异常: %d %s", w.Code, w.Header().Get("Content-Type"))
	}
	if wh := do(r, http.MethodHead, "/favicon.svg", nil, ""); wh.Code != http.StatusOK {
		t.Fatalf("HEAD /favicon.svg = %d", wh.Code)
	}
	w = do(r, http.MethodGet, "/favicon.ico", nil, "")
	if w.Code != http.StatusFound || w.Header().Get("Location") != "/favicon.svg" {
		t.Fatalf("/favicon.ico 应重定向到 /favicon.svg: %d %s", w.Code, w.Header().Get("Location"))
	}
	admin := loginAs(t, r, "admin", imagehub.DefaultAdminPassword)
	doWithCookie(r, http.MethodPost, "/app/settings/account-mode", "enabled=on", "application/x-www-form-urlencoded", admin)
	for _, p := range []string{"/", "/app/login", "/app/upload", "/app/history", "/app/users"} {
		w := doWithCookie(r, http.MethodGet, p, "", "", admin)
		if !strings.Contains(w.Body.String(), `<link rel="icon" type="image/svg+xml" href="/favicon.svg">`) {
			t.Fatalf("%s 未引用 favicon.svg", p)
		}
	}
}

// 邮箱注册与验证码登录全流程（含 oqumail 请求格式、限流、验证码一次性消费与开关控制）。
func TestWebEmailRegisterAndCodeLogin(t *testing.T) {
	r, svc, mail, admin := setupMail(t)

	// 开启后登录页出现邮箱验证入口与注册链接
	login := do(r, http.MethodGet, "/app/login", nil, "").Body.String()
	for _, want := range []string{`data-auth-tab="email"`, `data-send-code="login"`, `href="/app/register"`} {
		if !strings.Contains(login, want) {
			t.Fatalf("登录页缺少 %q", want)
		}
	}
	if w := do(r, http.MethodGet, "/app/register", nil, ""); w.Code != http.StatusOK {
		t.Fatalf("注册页 = %d", w.Code)
	}

	// 发送注册验证码，核对 oqumail 请求体与 Bearer 认证
	send := url.Values{"purpose": {"register"}, "email": {"alice@example.com"}}
	req := httptest.NewRequest(http.MethodPost, "/app/email/code", strings.NewReader(send.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"ok":true`) {
		t.Fatalf("发送验证码失败: %d %s", w.Code, w.Body.String())
	}
	payload, auth, code, calls := mail.snapshot()
	if calls != 1 || auth != "Bearer test-api-key" || code == "" {
		t.Fatalf("邮件请求异常: calls=%d auth=%q code=%q", calls, auth, code)
	}
	if payload["from"] != "sender@example.com" || !strings.Contains(fmt.Sprint(payload["subject"]), code) ||
		!strings.Contains(fmt.Sprint(payload["subject"]), "红茶图床工具箱") {
		t.Fatalf("邮件 payload 异常: %+v", payload)
	}
	if htmlBody, _ := payload["html"].(string); !strings.Contains(htmlBody, "欢迎加入红茶图床工具箱") || !strings.Contains(htmlBody, code) {
		t.Fatalf("中文验证码邮件正文异常: %s", htmlBody)
	}
	to, _ := payload["to"].([]interface{})
	if len(to) != 1 || to[0] != "alice@example.com" || payload["html"] == "" || payload["text"] == "" {
		t.Fatalf("收件人或正文缺失: %+v", payload)
	}
	// 60 秒内重复发送被限流
	req = httptest.NewRequest(http.MethodPost, "/app/email/code", strings.NewReader(send.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	w = httptest.NewRecorder()
	r.ServeHTTP(w, req)
	if w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "过于频繁") {
		t.Fatalf("限流未生效: %d %s", w.Code, w.Body.String())
	}

	// 注册只需邮箱与验证码，成功后引导设置密码
	reg := url.Values{"email": {"alice@example.com"}, "code": {code}}
	w = do(r, http.MethodPost, "/app/register", strings.NewReader(reg.Encode()), "application/x-www-form-urlencoded")
	if w.Code != http.StatusFound || w.Header().Get("Location") != "/app/set-password" {
		t.Fatalf("注册应引导设置密码: %d %s", w.Code, w.Header().Get("Location"))
	}
	var aliceCookie *http.Cookie
	for _, c := range w.Result().Cookies() {
		if c.Name == "img_hub_session" {
			aliceCookie = c
		}
	}
	if aliceCookie == nil {
		t.Fatal("注册未下发会话 Cookie")
	}
	if hw := doWithCookie(r, http.MethodGet, "/app/set-password", "", "", aliceCookie); hw.Code != http.StatusOK ||
		!strings.Contains(hw.Body.String(), "alice@example.com") {
		t.Fatalf("设置密码页异常: %d", hw.Code)
	}
	if hw := doWithCookie(r, http.MethodGet, "/app/upload", "", "", aliceCookie); hw.Code != http.StatusFound ||
		hw.Header().Get("Location") != "/app/set-password" {
		t.Fatalf("未设密码访问工作台应被拦截: %d %s", hw.Code, hw.Header().Get("Location"))
	}
	if u, err := svc.UserByEmail("alice@example.com"); err != nil || u.Username != "alice@example.com" ||
		u.IsAdmin || !u.MustSetPassword {
		t.Fatalf("注册用户未正确写入: %+v %v", u, err)
	}

	// 两次密码不一致时拒绝
	bad := url.Values{"password": {"secret123"}, "confirm_password": {"secret456"}}
	w = doWithCookie(r, http.MethodPost, "/app/set-password", bad.Encode(), "application/x-www-form-urlencoded", aliceCookie)
	if w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "两次输入的密码不一致") {
		t.Fatalf("密码不一致应被拒绝: %d %s", w.Code, w.Body.String())
	}
	// 设置密码后解除拦截，可用邮箱与密码登录
	good := url.Values{"password": {"secret123"}, "confirm_password": {"secret123"}}
	w = doWithCookie(r, http.MethodPost, "/app/set-password", good.Encode(), "application/x-www-form-urlencoded", aliceCookie)
	if w.Code != http.StatusFound || w.Header().Get("Location") != "/app/upload" {
		t.Fatalf("设置密码失败: %d %s", w.Code, w.Header().Get("Location"))
	}
	if hw := doWithCookie(r, http.MethodGet, "/app/upload", "", "", aliceCookie); hw.Code != http.StatusOK {
		t.Fatalf("设置密码后访问工作台失败: %d", hw.Code)
	}
	if hw := doWithCookie(r, http.MethodGet, "/app/set-password", "", "", aliceCookie); hw.Code != http.StatusFound ||
		hw.Header().Get("Location") != "/app/upload" {
		t.Fatalf("已设密码访问设置密码页应回工作台: %d", hw.Code)
	}
	if _, err := svc.AuthenticateUser("alice@example.com", "secret123"); err != nil {
		t.Fatalf("设置密码后邮箱密码登录失败: %v", err)
	}

	// 验证码一次性消费：重放应被拒绝
	w = do(r, http.MethodPost, "/app/register", strings.NewReader(reg.Encode()), "application/x-www-form-urlencoded")
	if w.Code != http.StatusFound || !strings.Contains(w.Header().Get("Location"), "err=") {
		t.Fatalf("重放验证码应失败: %d %s", w.Code, w.Header().Get("Location"))
	}

	// 邮箱验证码登录
	send.Set("purpose", "login")
	req = httptest.NewRequest(http.MethodPost, "/app/email/code", strings.NewReader(send.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	w = httptest.NewRecorder()
	r.ServeHTTP(w, req)
	_, _, loginCode, _ := mail.snapshot()
	if loginCode == "" || loginCode == code {
		t.Fatalf("未生成新的登录验证码: %q", loginCode)
	}
	loginForm := url.Values{"email": {"alice@example.com"}, "code": {loginCode}}
	w = do(r, http.MethodPost, "/app/email/login", strings.NewReader(loginForm.Encode()), "application/x-www-form-urlencoded")
	if w.Code != http.StatusFound || w.Header().Get("Location") != "/app/upload" {
		t.Fatalf("邮箱验证码登录失败: %d %s", w.Code, w.Header().Get("Location"))
	}

	// 关闭新用户注册后，注册页跳转登录页，登录页无注册入口
	form := url.Values{
		"email_auth_enabled":     {"on"},
		"email_register_enabled": {"off"},
		"mail_api_key":           {"test-api-key"},
	}
	doWithCookie(r, http.MethodPost, "/app/settings/mail", form.Encode(), "application/x-www-form-urlencoded", admin)
	if w := do(r, http.MethodGet, "/app/register", nil, ""); w.Code != http.StatusFound || w.Header().Get("Location") != "/app/login" {
		t.Fatalf("关闭注册后 /app/register 应跳登录页: %d", w.Code)
	}
	if strings.Contains(do(r, http.MethodGet, "/app/login", nil, "").Body.String(), `href="/app/register"`) {
		t.Fatal("关闭注册后登录页仍显示注册入口")
	}

	// 关闭邮箱总开关后登录页回到纯密码登录
	form.Set("email_auth_enabled", "off")
	doWithCookie(r, http.MethodPost, "/app/settings/mail", form.Encode(), "application/x-www-form-urlencoded", admin)
	if strings.Contains(do(r, http.MethodGet, "/app/login", nil, "").Body.String(), `data-auth-tab="email"`) {
		t.Fatal("关闭邮箱开关后仍显示邮箱验证码登录")
	}
}

// 英文模式下登录与注册页不残留中文文案（语言切换按钮除外）。
func TestWebEmailAuthEnglish(t *testing.T) {
	r, _, _, _ := setupMail(t)
	langBtn := regexp.MustCompile(`(?s)<a\s+class="lang-btn[^>]*>.*?</a>`)
	i18nScript := regexp.MustCompile(`(?s)<script>window\.__IMG_HUB_I18N__.*?</script>`)
	for _, p := range []string{"/app/login?lang=en", "/app/register?lang=en"} {
		w := do(r, http.MethodGet, p, nil, "")
		body := i18nScript.ReplaceAllString(w.Body.String(), "")
		body = langBtn.ReplaceAllString(body, "")
		if han.MatchString(body) {
			for _, line := range strings.Split(body, "\n") {
				if han.MatchString(line) {
					t.Fatalf("%s 英文模式残留中文: %s", p, strings.TrimSpace(line))
				}
			}
		}
	}
}

// 英文请求下验证码邮件主题与正文切换为英文；管理员测试邮件接口中文/英文均可用。
func TestWebMailLocalizedAndTestEndpoint(t *testing.T) {
	r, _, mail, admin := setupMail(t)

	send := url.Values{"purpose": {"login"}, "email": {"bob@example.com"}}
	req := httptest.NewRequest(http.MethodPost, "/app/email/code?lang=en", strings.NewReader(send.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"ok":true`) {
		t.Fatalf("英文验证码发送失败: %d %s", w.Code, w.Body.String())
	}
	payload, _, code, calls := mail.snapshot()
	if calls != 1 || code == "" {
		t.Fatalf("邮件请求异常: calls=%d code=%q", calls, code)
	}
	subject := fmt.Sprint(payload["subject"])
	htmlBody := fmt.Sprint(payload["html"])
	if !strings.Contains(subject, "Red Tea Image Hub") || !strings.Contains(subject, code) ||
		!strings.Contains(htmlBody, "Confirm your sign-in") || han.MatchString(htmlBody) {
		t.Fatalf("英文验证码邮件异常: subject=%q html=%s", subject, htmlBody)
	}

	for _, tc := range []struct {
		path, subjectWant, htmlWant, unwanted string
	}{
		{"/app/settings/mail/test", "邮件服务测试", "邮件服务已就绪", "Your mail service is ready"},
		{"/app/settings/mail/test?lang=en", "Email delivery test", "Your mail service is ready", "邮件服务"},
	} {
		form := url.Values{"test_email": {"ops@example.com"}}
		w = doWithCookie(r, http.MethodPost, tc.path, form.Encode(), "application/x-www-form-urlencoded", admin)
		if w.Code != http.StatusOK || (!strings.Contains(w.Body.String(), "测试邮件已发送") && !strings.Contains(w.Body.String(), "Test email sent")) {
			t.Fatalf("%s 测试邮件失败: %d %s", tc.path, w.Code, w.Body.String())
		}
		payload, _, _, _ := mail.snapshot()
		if !strings.Contains(fmt.Sprint(payload["subject"]), tc.subjectWant) ||
			!strings.Contains(fmt.Sprint(payload["html"]), tc.htmlWant) ||
			strings.Contains(fmt.Sprint(payload["html"]), tc.unwanted) {
			t.Fatalf("%s 测试邮件内容异常: %+v", tc.path, payload)
		}
	}

	// 邮件主题不再由管理员配置
	page := doWithCookie(r, http.MethodGet, "/app/upload", "", "", admin).Body.String()
	if strings.Contains(page, `name="mail_subject"`) || strings.Contains(page, `id="mail-subject"`) {
		t.Fatal("设置弹窗仍包含验证码邮件主题输入框")
	}
}

// 密码登录同时接受系统账号名与已绑定邮箱。
func TestWebPasswordLoginByEmail(t *testing.T) {
	r, svc, _, _ := setupMail(t)
	_, err := svc.CreateSystemUser(imagehub.CreateUserArgs{Username: "bob", Password: "secret123", Email: "Bob@Example.com"})
	if err != nil {
		t.Fatal(err)
	}
	w := do(r, http.MethodPost, "/app/login", strings.NewReader("username=BOB%40example.com&password=secret123"), "application/x-www-form-urlencoded")
	if w.Code != http.StatusFound || w.Header().Get("Location") != "/app/upload" {
		t.Fatalf("邮箱密码登录失败: %d %s", w.Code, w.Header().Get("Location"))
	}
}

// 邮箱验证码登录在新邮箱首次使用时自动建号，只需发送一封邮件。
func TestWebEmailCodeLoginAutoRegisters(t *testing.T) {
	r, svc, mail, admin := setupMail(t)

	sendCode := func(email, lang string) string {
		form := url.Values{"purpose": {"login"}, "email": {email}}
		req := httptest.NewRequest(http.MethodPost, "/app/email/code"+lang, strings.NewReader(form.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		req.Header.Set("Accept", "application/json")
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"ok":true`) {
			t.Fatalf("发送验证码失败: %d %s", w.Code, w.Body.String())
		}
		_, _, code, _ := mail.snapshot()
		return code
	}

	code := sendCode("newbie@example.com", "")
	form := url.Values{"email": {"newbie@example.com"}, "code": {code}}
	w := do(r, http.MethodPost, "/app/email/login", strings.NewReader(form.Encode()), "application/x-www-form-urlencoded")
	if w.Code != http.StatusFound || w.Header().Get("Location") != "/app/set-password" {
		t.Fatalf("新邮箱验证码登录应自动注册并引导设置密码: %d %s", w.Code, w.Header().Get("Location"))
	}
	u, err := svc.UserByEmail("newbie@example.com")
	if err != nil || u.Username != "newbie@example.com" || u.IsAdmin || !strings.HasPrefix(u.MCPToken, "imghub_") || !u.MustSetPassword {
		t.Fatalf("自动注册用户异常: %+v %v", u, err)
	}
	if _, err := svc.AuthenticateUser("newbie@example.com", ""); err == nil {
		t.Fatal("自动注册账号不应允许空密码登录")
	}
	_, _, _, calls := mail.snapshot()
	if calls != 1 {
		t.Fatalf("应只发送一封验证码邮件，实际 %d 封", calls)
	}

	// 同名前缀不同域使用完整邮箱作为账号名，彼此独立不串号
	code = sendCode("newbie@other.com", "")
	form.Set("email", "newbie@other.com")
	form.Set("code", code)
	w = do(r, http.MethodPost, "/app/email/login", strings.NewReader(form.Encode()), "application/x-www-form-urlencoded")
	if w.Code != http.StatusFound || w.Header().Get("Location") != "/app/set-password" {
		t.Fatalf("同名前缀不同域自动注册失败: %d %s", w.Code, w.Header().Get("Location"))
	}
	u2, err := svc.UserByEmail("newbie@other.com")
	if err != nil || u2.Username != "newbie@other.com" || u2.MCPToken == u.MCPToken || !u2.MustSetPassword {
		t.Fatalf("同名前缀不同域账号未隔离: %+v %v", u2, err)
	}

	// 关闭邮箱注册后，未注册邮箱不能通过验证码登录自动建号
	off := url.Values{
		"email_auth_enabled": {"on"}, "email_register_enabled": {"off"},
		"mail_api_url": {svc.MailConfig().APIURL}, "mail_api_key": {"test-api-key"},
	}
	doWithCookie(r, http.MethodPost, "/app/settings/mail", off.Encode(), "application/x-www-form-urlencoded", admin)
	code = sendCode("blocked@example.com", "")
	form.Set("email", "blocked@example.com")
	form.Set("code", code)
	w = do(r, http.MethodPost, "/app/email/login", strings.NewReader(form.Encode()), "application/x-www-form-urlencoded")
	if w.Code != http.StatusFound || !strings.Contains(w.Header().Get("Location"), "err=") {
		t.Fatalf("关闭注册后仍自动建号: %d %s", w.Code, w.Header().Get("Location"))
	}
	if _, err := svc.UserByEmail("blocked@example.com"); err == nil {
		t.Fatal("关闭邮箱注册后不应创建新账号")
	}
}

// 邮箱注册只需邮箱与验证码，首次开通强制设置密码，形成完整闭环。
func TestWebEmailRegistrationPasswordSetupClosure(t *testing.T) {
	r, svc, mail, admin := setupMail(t)
	doWithCookie(r, http.MethodPost, "/app/settings/account-mode", "enabled=on", "application/x-www-form-urlencoded", admin)
	page := do(r, http.MethodGet, "/app/register", nil, "").Body.String()
	if strings.Contains(page, `name="username"`) || strings.Contains(page, `name="password"`) {
		t.Fatal("注册页仍要求填写系统账号名或密码")
	}
	if !strings.Contains(page, `name="email"`) || !strings.Contains(page, `data-send-code="register"`) {
		t.Fatal("注册页缺少邮箱或验证码发送入口")
	}
	if w := do(r, http.MethodGet, "/app/set-password", nil, ""); w.Code != http.StatusFound ||
		w.Header().Get("Location") != "/app/login" {
		t.Fatalf("未登录访问设置密码页应跳登录: %d %s", w.Code, w.Header().Get("Location"))
	}

	send := url.Values{"purpose": {"register"}, "email": {"closure@example.com"}}
	req := httptest.NewRequest(http.MethodPost, "/app/email/code", strings.NewReader(send.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("发送验证码失败: %d %s", w.Code, w.Body.String())
	}
	_, _, code, _ := mail.snapshot()
	reg := url.Values{"email": {"closure@example.com"}, "code": {code}}
	w = do(r, http.MethodPost, "/app/register", strings.NewReader(reg.Encode()), "application/x-www-form-urlencoded")
	if w.Code != http.StatusFound || w.Header().Get("Location") != "/app/set-password" {
		t.Fatalf("注册后应跳设置密码页: %d %s", w.Code, w.Header().Get("Location"))
	}
	var cookie *http.Cookie
	for _, c := range w.Result().Cookies() {
		if c.Name == "img_hub_session" {
			cookie = c
		}
	}
	if cookie == nil {
		t.Fatal("注册未下发会话 Cookie")
	}

	// htmx 请求同样被引导到设置密码页
	req = httptest.NewRequest(http.MethodGet, "/app/upload", nil)
	req.AddCookie(cookie)
	req.Header.Set("HX-Request", "true")
	w = httptest.NewRecorder()
	r.ServeHTTP(w, req)
	if w.Code != http.StatusUnauthorized || w.Header().Get("HX-Redirect") != "/app/set-password" {
		t.Fatalf("htmx 请求未拦截: %d %s", w.Code, w.Header().Get("HX-Redirect"))
	}

	// 英文设置密码页不残留中文
	langBtn := regexp.MustCompile(`(?s)<a\s+class="lang-btn[^>]*>.*?</a>`)
	i18nScript := regexp.MustCompile(`(?s)<script>window\.__IMG_HUB_I18N__.*?</script>`)
	en := doWithCookie(r, http.MethodGet, "/app/set-password?lang=en", "", "", cookie).Body.String()
	en = i18nScript.ReplaceAllString(en, "")
	en = langBtn.ReplaceAllString(en, "")
	if han.MatchString(en) {
		t.Fatalf("英文设置密码页残留中文: %s", en)
	}

	// 密码过短被拒
	short := url.Values{"password": {"123"}, "confirm_password": {"123"}}
	w = doWithCookie(r, http.MethodPost, "/app/set-password", short.Encode(), "application/x-www-form-urlencoded", cookie)
	if w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "密码长度至少 6 位") {
		t.Fatalf("短密码应被拒绝: %d %s", w.Code, w.Body.String())
	}

	good := url.Values{"password": {"strongpass"}, "confirm_password": {"strongpass"}}
	w = doWithCookie(r, http.MethodPost, "/app/set-password", good.Encode(), "application/x-www-form-urlencoded", cookie)
	if w.Code != http.StatusFound || w.Header().Get("Location") != "/app/upload" {
		t.Fatalf("保存密码失败: %d %s", w.Code, w.Header().Get("Location"))
	}
	if w := doWithCookie(r, http.MethodGet, "/app/upload", "", "", cookie); w.Code != http.StatusOK {
		t.Fatalf("设置密码后无法进入工作台: %d", w.Code)
	}
	if _, err := svc.AuthenticateUser("closure@example.com", "strongpass"); err != nil {
		t.Fatalf("设置密码后邮箱密码登录失败: %v", err)
	}
	// 管理员改密后依然无需再次设置密码
	u, err := svc.UserByEmail("closure@example.com")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.UpdateSystemUser(imagehub.UpdateUserArgs{ID: u.ID, Password: "adminreset123"}); err != nil {
		t.Fatal(err)
	}
	if u2, err := svc.UserByEmail("closure@example.com"); err != nil || u2.MustSetPassword {
		t.Fatalf("管理员改密后应清除待设密码标记: %+v %v", u2, err)
	}
}
