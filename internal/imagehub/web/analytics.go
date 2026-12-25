package web

import (
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"img-hub/internal/imagehub"
)

const (
	visitorCookieName = "img_hub_vid"
	attrCookieName    = "img_hub_attr"
	ctxVisitorID      = "imghub-visitor-id"
	ctxAttribution    = "imghub-attribution"
)

type attribution struct {
	Source   string
	Medium   string
	Campaign string
}

var visitorIDCharset = func() map[byte]bool {
	m := make(map[byte]bool, 128)
	for c := '0'; c <= '9'; c++ {
		m[byte(c)] = true
	}
	for c := 'a'; c <= 'f'; c++ {
		m[byte(c)] = true
	}
	return m
}()

func validVisitorID(s string) bool {
	if len(s) != 32 {
		return false
	}
	for i := 0; i < len(s); i++ {
		if !visitorIDCharset[s[i]] {
			return false
		}
	}
	return true
}

func newVisitorID() string {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return ""
	}
	return hex.EncodeToString(b)
}

func encodeAttribution(a attribution) string {
	raw := a.Source + "|" + a.Medium + "|" + a.Campaign
	return base64.RawURLEncoding.EncodeToString([]byte(raw))
}

func decodeAttribution(s string) (attribution, bool) {
	raw, err := base64.RawURLEncoding.DecodeString(s)
	if err != nil {
		return attribution{}, false
	}
	parts := strings.Split(string(raw), "|")
	if len(parts) != 3 {
		return attribution{}, false
	}
	return attribution{Source: parts[0], Medium: parts[1], Campaign: parts[2]}, true
}

// sanitizeDimension 与 imagehub.sanitizeTrackEvent 保持一致，避免 Cookie/参数污染维度。
func sanitizeDimension(s string, max int) string {
	s = strings.TrimSpace(s)
	var b strings.Builder
	for i := 0; i < len(s) && b.Len() < max; i++ {
		c := s[i]
		if (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') ||
			c == '.' || c == '_' || c == ':' || c == '/' || c == '-' {
			b.WriteByte(c)
		} else {
			b.WriteByte('-')
		}
	}
	out := strings.Trim(b.String(), "-")
	if out == "" {
		return ""
	}
	return out
}

func refererSource(raw, selfHost string) string {
	if raw == "" {
		return ""
	}
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return ""
	}
	host := strings.ToLower(u.Hostname())
	if host == "" || strings.EqualFold(u.Host, selfHost) || strings.HasSuffix(host, "."+strings.ToLower(selfHost)) {
		return ""
	}
	host = strings.TrimPrefix(host, "www.")
	return sanitizeDimension(host, 120)
}

func resolveVisitor(c *gin.Context) (string, attribution) {
	vid, err := c.Cookie(visitorCookieName)
	if err != nil || !validVisitorID(vid) {
		vid = newVisitorID()
		if vid != "" {
			c.SetSameSite(http.SameSiteLaxMode)
			c.SetCookie(visitorCookieName, vid, 180*24*3600, "/", "", false, true)
		}
	}
	var a attribution
	utm := strings.TrimSpace(c.Query("utm_source"))
	if utm != "" {
		a.Source = sanitizeDimension(utm, 120)
		a.Medium = sanitizeDimension(c.Query("utm_medium"), 60)
		if a.Medium == "" {
			a.Medium = "utm"
		}
		a.Campaign = sanitizeDimension(c.Query("utm_campaign"), 120)
		c.SetSameSite(http.SameSiteLaxMode)
		c.SetCookie(attrCookieName, encodeAttribution(a), 90*24*3600, "/", "", false, false)
		return vid, a
	}
	if raw, err := c.Cookie(attrCookieName); err == nil {
		if parsed, ok := decodeAttribution(raw); ok {
			return vid, parsed
		}
	}
	if src := refererSource(c.GetHeader("Referer"), c.Request.Host); src != "" {
		a = attribution{Source: src, Medium: "referral"}
	} else {
		a = attribution{Source: "direct"}
	}
	c.SetSameSite(http.SameSiteLaxMode)
	c.SetCookie(attrCookieName, encodeAttribution(a), 90*24*3600, "/", "", false, false)
	return vid, a
}

// trackEvent 记录一条匿名转化事件，所有归因维度取自 cookie 中的首访来源。
func (h *handler) trackEvent(c *gin.Context, name string) {
	vid, _ := c.Get(ctxVisitorID)
	attr, _ := c.Get(ctxAttribution)
	v, _ := vid.(string)
	a, _ := attr.(attribution)
	h.svc.Track(imagehub.TrackEvent{
		VisitorID: v,
		Name:      name,
		Path:      c.Request.URL.Path,
		Source:    a.Source,
		Medium:    a.Medium,
		Campaign:  a.Campaign,
		Lang:      detectLang(c),
	})
}

func shouldSkipAnalytics(p string) bool {
	switch {
	case p == "/healthz" || p == "/robots.txt" || p == "/sitemap.xml" || p == "/og.png" ||
		p == "/favicon.svg" || p == "/favicon.ico" || p == "/mcp" || p == "/app/event" ||
		p == "/app/lang":
		return true
	case strings.HasPrefix(p, "/static/"):
		return true
	}
	return false
}

// analyticsMiddleware 记录匿名访客与首访来源，并在页面响应完成后异步写入一次 page_view。
// 仅在 GET 页面请求上种下匿名 Cookie，不干扰登录/语言切换等响应；
// 不记录 IP、邮箱、文件名或请求参数，异常情况下也不阻塞主请求。
func (h *handler) analyticsMiddleware() gin.HandlerFunc {
	return func(c *gin.Context) {
		if c.Request.URL.Path == "/app/event" {
			vid, a := resolveVisitor(c)
			c.Set(ctxVisitorID, vid)
			c.Set(ctxAttribution, a)
			c.Next()
			return
		}
		if shouldSkipAnalytics(c.Request.URL.Path) || c.Request.Method != http.MethodGet {
			c.Next()
			return
		}
		vid, a := resolveVisitor(c)
		c.Set(ctxVisitorID, vid)
		c.Set(ctxAttribution, a)
		c.Next()
		if c.GetHeader("HX-Request") == "true" || c.Writer.Status() != http.StatusOK {
			return
		}
		if !strings.Contains(c.Writer.Header().Get("Content-Type"), "text/html") {
			return
		}
		h.trackEvent(c, "page_view")
	}
}

// trackClientEvent 接收前端交互埋点（CTA、MCP 文档打开与复制）。
func (h *handler) trackClientEvent(c *gin.Context) {
	_ = c.Request.ParseForm()
	name := strings.TrimSpace(c.PostForm("name"))
	if name == "" {
		var body struct {
			Name string `json:"name"`
		}
		if err := c.ShouldBindJSON(&body); err == nil {
			name = strings.TrimSpace(body.Name)
		}
	}
	if imagehub.IsClientEventName(name) {
		h.trackEvent(c, name)
	}
	c.Status(http.StatusNoContent)
}

// analyticsPage 提供管理员分析看板（仅账号模式开启且管理员可用）。
func (h *handler) analyticsPage(c *gin.Context) {
	if !h.requireUserMgmt(c) {
		return
	}
	days := queryInt(c, "days")
	if days < 1 || days > 90 {
		days = 30
	}
	sum, err := h.svc.AnalyticsSummary(days)
	if err != nil {
		h.render(c, http.StatusInternalServerError, "analytics.html", gin.H{"AnalyticsError": err.Error()})
		return
	}
	h.render(c, http.StatusOK, "analytics.html", gin.H{
		"Analytics": sum,
		"Days":      days,
		"Ranges": []gin.H{
			{"Days": 7, "Label": "近 7 天"},
			{"Days": 30, "Label": "近 30 天"},
			{"Days": 90, "Label": "近 90 天"},
		},
	})
}

// analyticsDaysAgo 用于时间范围标签展示。
func analyticsDaysAgo(days int) string {
	return time.Now().AddDate(0, 0, -days).Format("2006-01-02")
}
