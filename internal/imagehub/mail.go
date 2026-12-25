package imagehub

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"golang.org/x/crypto/bcrypt"
	"gorm.io/gorm"
)

const (
	DefaultMailAPIURL   = "https://api.oqumail.com/api/v1/emails"
	DefaultMailFromName = "imghub.redtea.top"

	EmailCodeTTL         = 5 * time.Minute
	EmailCodeResendGap   = 60 * time.Second
	EmailCodeMaxAttempts = 5
)

var emailPattern = regexp.MustCompile(`^[^\s@]+@[^\s@]+\.[^\s@]+$`)

// MailConfig 是管理员在后台维护的邮箱登录与邮件发送配置。
type MailConfig struct {
	Enabled         bool
	RegisterEnabled bool
	APIURL          string
	APIKey          string
	HasAPIKey       bool
	From            string
	FromName        string
}

// EmailAuthEnabled 返回是否启用邮箱注册与验证码登录（默认关闭）。
func (s *Service) EmailAuthEnabled() bool {
	v := strings.TrimSpace(getSetting(s.db, SettingEmailAuthEnabled))
	return strings.EqualFold(v, "true") || v == "1"
}

// EmailRegisterEnabled 返回是否允许通过邮箱验证码注册新账号（默认开启，但受总开关约束）。
func (s *Service) EmailRegisterEnabled() bool {
	v := strings.TrimSpace(getSetting(s.db, SettingEmailRegisterEnabled))
	if v == "" {
		return true
	}
	return strings.EqualFold(v, "true") || v == "1"
}

// MailConfig 读取邮件服务配置。
func (s *Service) MailConfig() MailConfig {
	apiURL := strings.TrimSpace(getSetting(s.db, SettingMailAPIURL))
	if apiURL == "" {
		apiURL = DefaultMailAPIURL
	}
	fromName := strings.TrimSpace(getSetting(s.db, SettingMailFromName))
	if fromName == "" {
		fromName = DefaultMailFromName
	}
	key := strings.TrimSpace(getSetting(s.db, SettingMailAPIKey))
	return MailConfig{
		Enabled:         s.EmailAuthEnabled(),
		RegisterEnabled: s.EmailRegisterEnabled(),
		APIURL:          apiURL,
		APIKey:          key,
		HasAPIKey:       key != "",
		From:            strings.TrimSpace(getSetting(s.db, SettingMailFrom)),
		FromName:        fromName,
	}
}

// SetMailConfig 持久化邮件服务配置；APIKey 为空表示保持原值不变。
func (s *Service) SetMailConfig(cfg MailConfig) error {
	apiURL := strings.TrimSpace(cfg.APIURL)
	if apiURL == "" {
		apiURL = DefaultMailAPIURL
	}
	u, err := url.Parse(apiURL)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return fmt.Errorf("邮件 API 地址必须是合法的 http/https URL")
	}
	if cfg.From != "" && !emailPattern.MatchString(strings.TrimSpace(cfg.From)) {
		return fmt.Errorf("发送人邮箱格式不正确")
	}
	fromName := strings.TrimSpace(cfg.FromName)
	if fromName == "" {
		fromName = DefaultMailFromName
	}
	entries := map[string]string{
		SettingEmailAuthEnabled:     strconv.FormatBool(cfg.Enabled),
		SettingEmailRegisterEnabled: strconv.FormatBool(cfg.RegisterEnabled),
		SettingMailAPIURL:           apiURL,
		SettingMailFrom:             strings.TrimSpace(cfg.From),
		SettingMailFromName:         fromName,
	}
	if key := strings.TrimSpace(cfg.APIKey); key != "" {
		entries[SettingMailAPIKey] = key
	}
	return s.db.Transaction(func(tx *gorm.DB) error {
		for k, v := range entries {
			if err := setSetting(tx, k, v); err != nil {
				return err
			}
		}
		return nil
	})
}

// mailClient 按全局代理开关构造邮件 API 的 HTTP 客户端；第二个返回值表示是否使用了代理。
func (s *Service) mailClient() (*http.Client, bool) {
	if s.cfg.ProxyURL != "" && s.ProxyEnabled() {
		if proxy, err := ParseProxy(s.cfg.ProxyURL, s.cfg.ProxyUsername, s.cfg.ProxyPassword); err == nil && proxy != nil {
			return &http.Client{Transport: proxyTransport(&http.Transport{}, proxy), Timeout: 15 * time.Second}, true
		}
	}
	return &http.Client{Transport: &http.Transport{Proxy: nil}, Timeout: 15 * time.Second}, false
}

// sendMail 调用 oqumail 兼容的邮件发送接口；代理不可用时自动回退直连。
func (s *Service) sendMail(ctx context.Context, cfg MailConfig, to, subject, htmlBody, textBody string) error {
	if cfg.APIKey == "" {
		return fmt.Errorf("邮件服务 API Key 未配置，请先在设置中填写")
	}
	payload := map[string]interface{}{
		"to":      []string{to},
		"subject": subject,
		"html":    htmlBody,
		"text":    textBody,
	}
	if cfg.From != "" {
		payload["from"] = cfg.From
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	post := func(client *http.Client) (*http.Response, error) {
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, cfg.APIURL, bytes.NewReader(body))
		if err != nil {
			return nil, fmt.Errorf("邮件 API 地址无效: %w", err)
		}
		req.Header.Set("Authorization", "Bearer "+cfg.APIKey)
		req.Header.Set("Content-Type", "application/json")
		return client.Do(req)
	}
	client, viaProxy := s.mailClient()
	resp, err := post(client)
	if err != nil && viaProxy {
		// GitHub 代理仅用于加速仓库访问；代理关闭或未启动时直接连接邮件服务
		resp, err = post(&http.Client{Transport: &http.Transport{Proxy: nil}, Timeout: 15 * time.Second})
	}
	if err != nil {
		return fmt.Errorf("邮件服务请求失败: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		detail, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return fmt.Errorf("邮件服务返回 %d: %s", resp.StatusCode, strings.TrimSpace(string(detail)))
	}
	return nil
}

func normalizeEmail(raw string) (string, error) {
	email := strings.ToLower(strings.TrimSpace(raw))
	if !emailPattern.MatchString(email) || len(email) > 255 {
		return "", fmt.Errorf("邮箱格式不正确")
	}
	return email, nil
}

func emailCodeHash(email, purpose, code string) string {
	sum := sha256.Sum256([]byte(email + "|" + purpose + "|" + code + "|" + MachineCode()))
	return hex.EncodeToString(sum[:])
}

func randomSixDigits() (string, error) {
	var b [4]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	n := int(uint32(b[0])<<24|uint32(b[1])<<16|uint32(b[2])<<8|uint32(b[3])) % 1000000
	return fmt.Sprintf("%06d", n), nil
}

// SendEmailCode 生成并发送邮箱验证码；同一邮箱 60 秒内不可重复发送。
// lang 决定邮件主题与正文语言（zh / en），与站点界面语言保持一致。
func (s *Service) SendEmailCode(ctx context.Context, rawEmail, purpose, lang string) error {
	if !s.EmailAuthEnabled() {
		return fmt.Errorf("邮箱注册与验证码登录未开启")
	}
	if purpose != "register" && purpose != "login" {
		return fmt.Errorf("验证码用途无效")
	}
	email, err := normalizeEmail(rawEmail)
	if err != nil {
		return err
	}
	cfg := s.MailConfig()
	if !cfg.HasAPIKey {
		return fmt.Errorf("邮件服务 API Key 未配置，请先在设置中填写")
	}
	var recent EmailCode
	if err := s.db.Where("email = ? AND purpose = ?", email, purpose).Order("id desc").First(&recent).Error; err == nil {
		if time.Since(recent.CreatedAt) < EmailCodeResendGap {
			return fmt.Errorf("验证码发送过于频繁，请稍后再试")
		}
	}
	code, err := randomSixDigits()
	if err != nil {
		return err
	}
	rec := EmailCode{
		Email:     email,
		CodeHash:  emailCodeHash(email, purpose, code),
		Purpose:   purpose,
		ExpiresAt: time.Now().Add(EmailCodeTTL),
	}
	if err := s.db.Create(&rec).Error; err != nil {
		return err
	}
	copy := verificationMailCopy(lang, purpose, code, cfg.FromName)
	if err := s.sendMail(ctx, cfg, email, copy.Subject, renderMailHTML(copy), renderMailText(copy)); err != nil {
		_ = s.db.Delete(&rec).Error
		return err
	}
	return nil
}

// verifyEmailCodeTx 在事务内校验并消费验证码，防止并发重放。
func verifyEmailCodeTx(tx *gorm.DB, email, purpose, code string) error {
	var rec EmailCode
	if err := tx.Where("email = ? AND purpose = ? AND used_at IS NULL", email, purpose).Order("id desc").First(&rec).Error; err != nil {
		return fmt.Errorf("请先获取验证码")
	}
	if rec.Attempts >= EmailCodeMaxAttempts || time.Now().After(rec.ExpiresAt) {
		return fmt.Errorf("验证码已过期，请重新获取")
	}
	if rec.CodeHash != emailCodeHash(email, purpose, strings.TrimSpace(code)) {
		_ = tx.Model(&EmailCode{}).Where("id = ?", rec.ID).UpdateColumn("attempts", rec.Attempts+1).Error
		return fmt.Errorf("验证码不正确")
	}
	now := time.Now()
	return tx.Model(&EmailCode{}).Where("id = ? AND used_at IS NULL", rec.ID).Update("used_at", &now).Error
}

// RegisterWithEmail 校验邮箱验证码并创建普通系统账号。
// 注册只需邮箱与验证码：系统账号名直接使用完整邮箱，密码留待首次登录后设置。
func (s *Service) RegisterWithEmail(ctx context.Context, rawEmail, code string) (User, error) {
	if !s.EmailAuthEnabled() || !s.EmailRegisterEnabled() {
		return User{}, fmt.Errorf("邮箱注册未开启")
	}
	email, err := normalizeEmail(rawEmail)
	if err != nil {
		return User{}, err
	}
	var created User
	err = s.db.Transaction(func(tx *gorm.DB) error {
		if err := verifyEmailCodeTx(tx, email, "register", code); err != nil {
			return err
		}
		var count int64
		if err := tx.Model(&User{}).Where("lower(email) = ?", email).Count(&count).Error; err != nil {
			return err
		}
		if count > 0 {
			return fmt.Errorf("该邮箱已注册，请直接登录")
		}
		name, err := ensureUsernameForEmail(tx, email)
		if err != nil {
			return err
		}
		hash, err := randomPasswordHash()
		if err != nil {
			return err
		}
		created = User{
			Username:        name,
			Email:           email,
			PasswordHash:    hash,
			MCPToken:        mcpTokenForUser(name),
			ViewMode:        "grid",
			MustSetPassword: true,
		}
		return tx.Create(&created).Error
	})
	return created, err
}

// ensureUsernameForEmail 直接使用完整邮箱作为系统账号名，避免不同域同名前缀串号；
// 若该账号名已被其他邮箱占用则拒绝，防止误绑到别人的账号。
func ensureUsernameForEmail(tx *gorm.DB, email string) (string, error) {
	var conflict User
	err := tx.Where("username = ? AND lower(email) <> ?", email, email).First(&conflict).Error
	if err == nil {
		return "", fmt.Errorf("系统账号 %q 已存在", email)
	}
	if !errors.Is(err, gorm.ErrRecordNotFound) {
		return "", err
	}
	return email, nil
}

// randomPasswordHash 为自动创建的账号写入不可猜测的随机密码哈希，避免空密码登录。
func randomPasswordHash() (string, error) {
	var b [32]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(hex.EncodeToString(b[:])), bcrypt.DefaultCost)
	return string(hash), err
}

// AuthenticateByEmailCode 校验邮箱验证码并登录；邮箱尚未注册时在允许注册的前提下自动创建账号，
// 这样新用户只需发送一封验证码邮件即可完成登录与开通。
func (s *Service) AuthenticateByEmailCode(ctx context.Context, rawEmail, code string) (User, error) {
	if !s.EmailAuthEnabled() {
		return User{}, fmt.Errorf("邮箱验证码登录未开启")
	}
	email, err := normalizeEmail(rawEmail)
	if err != nil {
		return User{}, err
	}
	var u User
	err = s.db.Transaction(func(tx *gorm.DB) error {
		if err := verifyEmailCodeTx(tx, email, "login", code); err != nil {
			return err
		}
		err := tx.Where("lower(email) = ?", email).First(&u).Error
		if err == nil {
			if u.Disabled {
				return fmt.Errorf("该账号已禁用")
			}
			return nil
		}
		if !errors.Is(err, gorm.ErrRecordNotFound) {
			return err
		}
		if !s.EmailRegisterEnabled() {
			return fmt.Errorf("邮箱注册未开启")
		}
		name, err := ensureUsernameForEmail(tx, email)
		if err != nil {
			return err
		}
		hash, err := randomPasswordHash()
		if err != nil {
			return err
		}
		u = User{
			Username:        name,
			Email:           email,
			PasswordHash:    hash,
			MCPToken:        mcpTokenForUser(name),
			ViewMode:        "grid",
			MustSetPassword: true,
		}
		return tx.Create(&u).Error
	})
	return u, err
}

// SendTestMail 发送一封测试邮件，用于管理员验证邮件服务配置。
func (s *Service) SendTestMail(ctx context.Context, rawEmail, lang string) error {
	email, err := normalizeEmail(rawEmail)
	if err != nil {
		return err
	}
	cfg := s.MailConfig()
	copy := testMailCopy(lang, cfg.FromName)
	return s.sendMail(ctx, cfg, email, copy.Subject, renderMailHTML(copy), renderMailText(copy))
}
