package web

import (
	"encoding/json"
	"fmt"
	"html/template"
	"net/http"
	"net/url"
	"strings"

	"github.com/gin-gonic/gin"
)

const (
	langCookieName  = "img_hub_lang"
	themeCookieName = "img_hub_theme"
)

// detectTheme 读取主题 cookie，供服务端首帧直出，避免明暗主题闪一下。
func detectTheme(c *gin.Context) string {
	if cookie, err := c.Cookie(themeCookieName); err == nil && cookie == "light" {
		return "light"
	}
	return "dark"
}

// i18nData 是内嵌的中英文词典。中文作为键直接原样输出，英文由词典提供译文。
var i18nData = loadI18N()

func loadI18N() map[string]map[string]string {
	data, err := assetsFS.ReadFile("i18n.json")
	if err != nil {
		return map[string]map[string]string{"en": {}}
	}
	var parsed map[string]map[string]string
	if err := json.Unmarshal(data, &parsed); err != nil {
		return map[string]map[string]string{"en": {}}
	}
	return parsed
}

type translator func(key string, args ...interface{}) string

func (h *handler) tr(c *gin.Context) translator { return newTranslator(detectLang(c)) }

// newTranslator 根据当前语言返回模板与后端提示使用的翻译函数。
func newTranslator(lang string) translator {
	dict := i18nData[lang]
	return func(key string, args ...interface{}) string {
		s := key
		if dict != nil {
			if v, ok := dict[key]; ok {
				s = v
			}
		}
		if len(args) > 0 {
			return fmt.Sprintf(s, args...)
		}
		return s
	}
}

// detectLang 优先级：URL 参数 lang > 语言 cookie > Accept-Language（默认中文）。
func detectLang(c *gin.Context) string {
	if q := strings.ToLower(strings.TrimSpace(c.Query("lang"))); q == "en" || q == "zh" {
		return q
	}
	if cookie, err := c.Cookie(langCookieName); err == nil {
		if v := strings.ToLower(strings.TrimSpace(cookie)); v == "en" || v == "zh" {
			return v
		}
	}
	if accept := strings.ToLower(strings.TrimSpace(c.GetHeader("Accept-Language"))); strings.HasPrefix(accept, "en") {
		return "en"
	}
	return "zh"
}

// i18nClientScript 把词典暴露给前端脚本，保持服务端模板与客户端提示文案一致。
func i18nClientScript(lang string) string {
	payload, _ := json.Marshal(struct {
		Lang string            `json:"lang"`
		En   map[string]string `json:"en"`
	}{Lang: lang, En: i18nData["en"]})
	return string(payload)
}

// render 为所有页面注入当前语言、翻译函数与前端词典，并统一输出 HTML。
func (h *handler) render(c *gin.Context, status int, name string, data interface{}) {
	lang := detectLang(c)
	tr := newTranslator(lang)
	switch d := data.(type) {
	case gin.H:
		if d == nil {
			d = gin.H{}
		}
		d["Lang"] = lang
		d["Theme"] = detectTheme(c)
		d["Tr"] = tr
		d["I18NJSON"] = template.JS(i18nClientScript(lang))
		d["CurrentPath"] = c.Request.URL.RequestURI()
		h.fillTopbarData(c, d)
		data = d
	case indexData:
		d.Lang, d.Tr = lang, tr
		d.Theme = detectTheme(c)
		d.I18NJSON = template.JS(i18nClientScript(lang))
		d.CurrentPath = c.Request.URL.RequestURI()
		d.ActiveNav = activeNav(c.Request.URL.Path)
		data = d
	case navigatorData:
		d.Tr = tr
		data = d
	}
	if isPublicSEOPage(c.Request.URL.Path) {
		if d, ok := data.(gin.H); ok {
			title := ""
			if t, ok := d["LegalTitle"].(string); ok && t != "" {
				title = t
			}
			if title == "" {
				title = tr("红茶图床工具箱")
			}
			desc := tr("把 GitHub 仓库当作免费、可靠的对象存储。支持图片、视频、压缩包等任意格式，按系统账号隔离仓库与 CDN 配置，并可自动转换格式、生成 WebP 缩略图。")
			for k, v := range h.seoData(c, title, desc) {
				d[k] = v
			}
			d["SEOEnabled"] = true
		}
	}
	c.HTML(status, name, data)
}

func isPublicSEOPage(p string) bool {
	switch p {
	case "/", "/about", "/terms", "/privacy", "/disclaimer", "/app/login", "/app/register":
		return true
	}
	return false
}

// switchLang 供首页、登录页与工作台切换语言，持久化到 cookie 并回到当前页面。
func (h *handler) switchLang(c *gin.Context) {
	lang := strings.ToLower(strings.TrimSpace(c.Query("lang")))
	if lang != "en" && lang != "zh" {
		lang = "zh"
	}
	c.SetSameSite(http.SameSiteLaxMode)
	c.SetCookie(langCookieName, lang, 365*24*3600, "/", "", false, false)
	target := strings.TrimSpace(c.Query("next"))
	if !strings.HasPrefix(target, "/") || strings.HasPrefix(target, "//") {
		target = "/"
	}
	// 回跳地址中移除 lang 参数，避免它覆盖刚刚写入的语言 cookie
	if u, err := url.Parse(target); err == nil && u.Host == "" {
		q := u.Query()
		q.Del("lang")
		u.RawQuery = q.Encode()
		target = u.String()
	}
	c.Redirect(http.StatusFound, target)
}
