package imagehub

import (
	"fmt"
	"html"
	"strings"
)

const (
	MailBrandZH = "红茶图床工具箱"
	MailBrandEN = "Red Tea Image Hub"
	MailSiteURL = "https://imghub.redtea.top"
)

type mailCopy struct {
	Subject   string
	Title     string
	Lead      string
	CodeLabel string
	Code      string
	Expiry    string
	Notice    string
	Signature string
	AutoNote  string
	LangAttr  string
	BrandName string
}

func mailLang(lang string) string {
	if strings.EqualFold(strings.TrimSpace(lang), "en") {
		return "en"
	}
	return "zh"
}

func verificationMailCopy(lang, purpose, code, signer string) mailCopy {
	brand := MailBrandZH
	if mailLang(lang) == "en" {
		brand = MailBrandEN
	}
	if signer == "" {
		signer = brand
	}
	c := mailCopy{
		Code:      code,
		Signature: signer,
		LangAttr:  "zh-CN",
		BrandName: brand,
	}
	if mailLang(lang) == "en" {
		c.LangAttr = "en"
		c.Subject = fmt.Sprintf("[%s] Your verification code is %s", MailBrandEN, code)
		c.CodeLabel = "ONE-TIME VERIFICATION CODE"
		c.Expiry = fmt.Sprintf("This code expires in %d minutes and is valid for this request only.", int(EmailCodeTTL.Minutes()))
		c.Notice = "Never share this code with anyone. If you did not request it, simply ignore this email — your account remains secure."
		c.Signature = "— " + signer
		c.AutoNote = "This is an automated message. Please do not reply."
		if purpose == "register" {
			c.Title = "Welcome aboard"
			c.Lead = "Thank you for choosing Red Tea Image Hub. Enter the code below to confirm your email address and create your account."
		} else {
			c.Title = "Confirm your sign-in"
			c.Lead = "A sign-in to Red Tea Image Hub was requested. Enter the code below to verify your identity."
		}
		return c
	}
	c.Subject = fmt.Sprintf("【%s】邮箱验证码 %s", MailBrandZH, code)
	c.CodeLabel = "一次性验证码"
	c.Expiry = fmt.Sprintf("验证码 %d 分钟内有效，仅可用于本次操作。", int(EmailCodeTTL.Minutes()))
	c.Notice = "请妥善保管验证码，勿转发或告知他人。若非本人操作，请忽略此邮件，您的账号仍然安全。"
	c.Signature = "—— " + signer
	c.AutoNote = "此邮件由系统自动发送，请勿直接回复。"
	if purpose == "register" {
		c.Title = "欢迎加入红茶图床工具箱"
		c.Lead = "感谢您选择红茶图床工具箱。请使用下方验证码完成邮箱验证并创建账号。"
	} else {
		c.Title = "登录身份验证"
		c.Lead = "您正在登录红茶图床工具箱，请在登录页输入下方验证码以完成身份验证。"
	}
	return c
}

func testMailCopy(lang, signer string) mailCopy {
	brand := MailBrandZH
	if mailLang(lang) == "en" {
		brand = MailBrandEN
	}
	if signer == "" {
		signer = brand
	}
	c := mailCopy{
		Signature: signer,
		LangAttr:  "zh-CN",
		BrandName: brand,
	}
	if mailLang(lang) == "en" {
		c.LangAttr = "en"
		c.Subject = fmt.Sprintf("[%s] Email delivery test", MailBrandEN)
		c.Title = "Your mail service is ready"
		c.Lead = "This is a test message from Red Tea Image Hub. Your email delivery settings are working and ready for account registration and verification-code sign-in."
		c.Signature = "— " + signer
		c.AutoNote = "This is an automated message. Please do not reply."
		return c
	}
	c.Subject = fmt.Sprintf("【%s】邮件服务测试", MailBrandZH)
	c.Title = "邮件服务已就绪"
	c.Lead = "这是一封来自红茶图床工具箱的测试邮件，说明邮件发送通道配置正常，可用于账号注册与验证码登录。"
	c.Signature = "—— " + signer
	c.AutoNote = "此邮件由系统自动发送，请勿直接回复。"
	return c
}

// renderMailHTML 生成兼容主流邮件客户端的内联样式 HTML 正文。
func renderMailHTML(c mailCopy) string {
	esc := html.EscapeString
	return fmt.Sprintf(`<!doctype html>
<html lang="%s">
<head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1"><title>%s</title></head>
<body style="margin:0;padding:0;background-color:#f3f4fb;color:#1e2433;font-family:-apple-system,BlinkMacSystemFont,'Segoe UI','PingFang SC','Hiragino Sans GB','Microsoft YaHei',sans-serif;">
  <table role="presentation" width="100%%" cellspacing="0" cellpadding="0" style="background-color:#f3f4fb;padding:32px 12px;">
    <tr><td align="center">
      <table role="presentation" width="100%%" cellspacing="0" cellpadding="0" style="max-width:560px;background-color:#ffffff;border:1px solid #e6e8f5;border-radius:18px;overflow:hidden;">
        <tr><td style="height:5px;background-color:#4f46e5;background-image:linear-gradient(90deg,#6366f1,#22d3ee);font-size:0;line-height:0;">&nbsp;</td></tr>
        <tr><td style="padding:28px 36px 0;">
          <table role="presentation" cellspacing="0" cellpadding="0">
            <tr>
              <td width="36" height="36" align="center" valign="middle" style="width:36px;height:36px;background-color:#4f46e5;background-image:linear-gradient(135deg,#6366f1,#22d3ee);border-radius:10px;color:#ffffff;font-size:13px;font-weight:700;letter-spacing:.02em;">RT</td>
              <td style="padding-left:12px;font-size:15px;font-weight:700;color:#171c2e;">%s</td>
            </tr>
          </table>
        </td></tr>
        <tr><td style="padding:26px 36px 0;">
          <h1 style="margin:0 0 12px;font-size:22px;line-height:1.4;font-weight:700;color:#171c2e;">%s</h1>
          <p style="margin:0;font-size:14px;line-height:1.8;color:#5b6278;">%s</p>
        </td></tr>
        %s
        %s
        <tr><td style="padding:26px 36px 0;"><div style="border-top:1px solid #eef0f8;height:1px;font-size:0;line-height:0;">&nbsp;</div></td></tr>
        <tr><td style="padding:18px 36px 28px;font-size:12px;line-height:1.85;color:#8a90a6;">
          <div style="color:#5b6278;font-weight:600;">%s</div>
          <div><a href="%s" style="color:#4f46e5;text-decoration:none;">imghub.redtea.top</a> &nbsp;·&nbsp; %s</div>
        </td></tr>
      </table>
    </td></tr>
  </table>
</body>
</html>`,
		esc(c.LangAttr), esc(c.Subject), esc(c.BrandName), esc(c.Title), esc(c.Lead),
		c.CodeBlock(), c.DetailsBlock(), esc(c.Signature), MailSiteURL, esc(c.AutoNote))
}

// CodeBlock 为验证码邮件渲染醒目的等宽数字卡片；测试邮件返回空字符串。
func (c mailCopy) CodeBlock() string {
	if c.Code == "" {
		return ""
	}
	esc := html.EscapeString
	return fmt.Sprintf(`<tr><td style="padding:24px 36px 6px;">
          <table role="presentation" width="100%%" cellspacing="0" cellpadding="0" style="background-color:#f6f7ff;border:1px solid #e1e4ff;border-radius:14px;">
            <tr><td align="center" style="padding:20px 16px 10px;font-size:11px;font-weight:600;letter-spacing:.12em;color:#7a81a0;">%s</td></tr>
            <tr><td align="center" style="padding:0 16px 22px;font-family:'SFMono-Regular',Consolas,'Liberation Mono',monospace;font-size:36px;line-height:1.3;font-weight:700;letter-spacing:8px;color:#4f46e5;">%s</td></tr>
          </table>
        </td></tr>`, esc(c.CodeLabel), esc(c.Code))
}

// DetailsBlock 仅验证码邮件显示有效期与安全提示。
func (c mailCopy) DetailsBlock() string {
	if c.Code == "" {
		return ""
	}
	esc := html.EscapeString
	return fmt.Sprintf(`<tr><td style="padding:14px 36px 0;">
          <p style="margin:0 0 6px;font-size:13px;line-height:1.75;color:#454b61;">%s</p>
          <p style="margin:0;font-size:12px;line-height:1.75;color:#8a90a6;">%s</p>
        </td></tr>`, esc(c.Expiry), esc(c.Notice))
}

// renderMailText 生成纯文本备用正文，兼容不支持 HTML 的邮件客户端。
func renderMailText(c mailCopy) string {
	if c.Signature == "" {
		c.Signature = "—— " + c.BrandName
	}
	var b strings.Builder
	b.WriteString(c.Title)
	b.WriteString("\n\n")
	b.WriteString(c.Lead)
	if c.Code != "" {
		b.WriteString("\n\n")
		b.WriteString(c.CodeLabel)
		b.WriteString(": ")
		b.WriteString(c.Code)
		b.WriteString("\n\n")
		b.WriteString(c.Expiry)
		b.WriteString("\n")
		b.WriteString(c.Notice)
	}
	b.WriteString("\n\n")
	b.WriteString(c.Signature)
	b.WriteString("\n")
	b.WriteString(MailSiteURL)
	b.WriteString(" · ")
	b.WriteString(c.AutoNote)
	return b.String()
}
