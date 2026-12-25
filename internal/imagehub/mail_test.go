package imagehub

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func newMailTestService(t *testing.T) *Service {
	t.Helper()
	cfg := Config{DBPath: t.TempDir() + "/mail.db", MaxBytes: JSDelivrMaxFileBytes, HTTPTimeout: 5e9}
	svc, err := NewService(cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = svc.Close() })
	return svc
}

func TestMailConfigDefaultsAndValidation(t *testing.T) {
	svc := newMailTestService(t)
	if svc.EmailAuthEnabled() {
		t.Fatal("邮箱验证默认应关闭")
	}
	cfg := svc.MailConfig()
	if cfg.APIURL != DefaultMailAPIURL || cfg.FromName != DefaultMailFromName || cfg.HasAPIKey {
		t.Fatalf("默认邮件配置异常: %+v", cfg)
	}
	if err := svc.SetMailConfig(MailConfig{APIURL: "ftp://bad"}); err == nil {
		t.Fatal("非法 API 地址应被拒绝")
	}
	if err := svc.SetMailConfig(MailConfig{From: "not-an-email"}); err == nil {
		t.Fatal("非法发送人邮箱应被拒绝")
	}
	if err := svc.SetMailConfig(MailConfig{Enabled: true, APIKey: "secret-key"}); err != nil {
		t.Fatal(err)
	}
	// API Key 留空表示保持原值
	if err := svc.SetMailConfig(MailConfig{Enabled: true, RegisterEnabled: false, From: "a@b.com"}); err != nil {
		t.Fatal(err)
	}
	cfg = svc.MailConfig()
	if !cfg.Enabled || cfg.RegisterEnabled || cfg.APIKey != "secret-key" || cfg.From != "a@b.com" {
		t.Fatalf("保存后的邮件配置异常: %+v", cfg)
	}
	// 未配置 API Key 时发送验证码应直接报错
	_ = svc.SetMailConfig(MailConfig{Enabled: true})
	if err := svc.SendEmailCode(context.Background(), "user@example.com", "register", "zh"); err == nil {
		t.Fatal("缺少 API Key 时不应允许发送验证码")
	}
}

// 验证码与测试邮件按语言输出不同的主题与 HTML 正文，无需管理员配置主题。
func TestMailTemplatesBilingual(t *testing.T) {
	zh := verificationMailCopy("zh", "register", "123456", "红茶图床工具箱")
	if !strings.Contains(zh.Subject, "红茶图床工具箱") || !strings.Contains(zh.Subject, "123456") {
		t.Fatalf("中文验证码主题异常: %s", zh.Subject)
	}
	zhHTML := renderMailHTML(zh)
	zhText := renderMailText(zh)
	for _, want := range []string{"欢迎加入红茶图床工具箱", "123456", "5 分钟内有效", "mailto", MailSiteURL} {
		if want == "mailto" {
			continue
		}
		if !strings.Contains(zhHTML, want) || !strings.Contains(zhText, want) {
			t.Fatalf("中文验证码邮件缺少 %q", want)
		}
	}
	en := verificationMailCopy("en", "login", "654321", "Red Tea Image Hub")
	if !strings.Contains(en.Subject, "Red Tea Image Hub") || !strings.Contains(en.Subject, "654321") {
		t.Fatalf("英文验证码主题异常: %s", en.Subject)
	}
	enHTML := renderMailHTML(en)
	enText := renderMailText(en)
	for _, want := range []string{"Confirm your sign-in", "654321", "expires in 5 minutes", MailSiteURL} {
		if !strings.Contains(enHTML, want) || !strings.Contains(enText, want) {
			t.Fatalf("英文验证码邮件缺少 %q", want)
		}
	}
	if strings.Contains(enHTML, "红茶") || strings.Contains(enText, "验证码") {
		t.Fatal("英文邮件残留中文")
	}
	testZH := testMailCopy("zh", "")
	if !strings.Contains(testZH.Subject, "邮件服务测试") || strings.Contains(renderMailHTML(testZH), "ONE-TIME") {
		t.Fatalf("中文测试邮件异常: %+v", testZH)
	}
	testEN := testMailCopy("en", "")
	if !strings.Contains(testEN.Subject, "Email delivery test") || strings.Contains(renderMailHTML(testEN), "一次性验证码") {
		t.Fatalf("英文测试邮件异常: %+v", testEN)
	}
}

// 代理不可用时，邮件请求应自动回退直连，避免 GitHub 代理影响邮件测试。
func TestMailSendFallsBackToDirectWhenProxyUnavailable(t *testing.T) {
	var gotAuth string
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		w.WriteHeader(http.StatusOK)
	}))
	defer api.Close()
	cfg := Config{DBPath: t.TempDir() + "/mail-proxy.db", MaxBytes: JSDelivrMaxFileBytes, HTTPTimeout: 5e9, ProxyURL: "http://127.0.0.1:1"}
	svc, err := NewService(cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = svc.Close() })
	if err := svc.SetProxyEnabled(context.Background(), true); err != nil {
		t.Fatal(err)
	}
	if err := svc.SetMailConfig(MailConfig{Enabled: true, APIURL: api.URL, APIKey: "secret"}); err != nil {
		t.Fatal(err)
	}
	if err := svc.SendTestMail(context.Background(), "user@example.com", "zh"); err != nil {
		t.Fatalf("代理不可用时直连应成功: %v", err)
	}
	if gotAuth != "Bearer secret" {
		t.Fatalf("邮件请求未携带 Bearer 认证: %q", gotAuth)
	}
}
