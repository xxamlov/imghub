package web

import (
	"encoding/json"
	"fmt"
	"html/template"
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"

	"img-hub/internal/imagehub"
)

const siteLastMod = "2026-12-25"

// siteOrigin 返回对外访问 origin：优先显式配置的基础地址，其次反向代理头，最后当前请求 Host。
func siteOrigin(c *gin.Context, cfg imagehub.Config) string {
	base := strings.TrimRight(strings.TrimSpace(cfg.MCPBaseURL), "/")
	if strings.HasPrefix(base, "https://") || strings.HasPrefix(base, "http://") {
		return base
	}
	proto := strings.ToLower(strings.TrimSpace(c.GetHeader("X-Forwarded-Proto")))
	if proto == "" {
		proto = c.Request.URL.Scheme
	}
	host := strings.TrimSpace(c.GetHeader("X-Forwarded-Host"))
	if host == "" {
		host = c.Request.Host
	}
	if host == "" {
		return "http://127.0.0.1:8080"
	}
	if proto != "https" && proto != "http" {
		if strings.HasPrefix(host, "127.0.0.1") || strings.HasPrefix(host, "localhost") {
			proto = "http"
		} else {
			proto = "https"
		}
	}
	return proto + "://" + host
}

func (h *handler) robotsTxt(c *gin.Context) {
	origin := siteOrigin(c, h.cfg)
	body := fmt.Sprintf(`User-agent: *
Allow: /
Allow: /about
Allow: /terms
Allow: /privacy
Allow: /disclaimer
Allow: /app/login
Allow: /app/register
Disallow: /app/
Disallow: /mcp

Sitemap: %s/sitemap.xml
`, origin)
	c.Data(http.StatusOK, "text/plain; charset=utf-8", []byte(body))
}

func (h *handler) sitemapXML(c *gin.Context) {
	origin := siteOrigin(c, h.cfg)
	type entry struct {
		Loc      string
		Priority string
	}
	pages := []entry{
		{origin + "/", "1.0"},
		{origin + "/about", "0.6"},
		{origin + "/app/login", "0.6"},
		{origin + "/terms", "0.3"},
		{origin + "/privacy", "0.3"},
		{origin + "/disclaimer", "0.3"},
	}
	var b strings.Builder
	b.WriteString(`<?xml version="1.0" encoding="UTF-8"?>` + "\n")
	b.WriteString(`<urlset xmlns="http://www.sitemaps.org/schemas/sitemap/0.9">` + "\n")
	for _, p := range pages {
		fmt.Fprintf(&b, "  <url><loc>%s</loc><lastmod>%s</lastmod><changefreq>weekly</changefreq><priority>%s</priority></url>\n",
			p.Loc, siteLastMod, p.Priority)
	}
	b.WriteString("</urlset>\n")
	c.Data(http.StatusOK, "application/xml; charset=utf-8", []byte(b.String()))
}

func (h *handler) ogImage(c *gin.Context) {
	raw, err := assetsFS.ReadFile("static/og.png")
	if err != nil {
		c.Status(http.StatusNotFound)
		return
	}
	c.Header("Content-Type", "image/png")
	c.Header("Cache-Control", "public, max-age=86400")
	c.Data(http.StatusOK, "image/png", raw)
}

// seoData 为公开页面注入 canonical、Open Graph、Twitter Card 与 JSON-LD 所需的默认值。
// 仅公开页面输出这些元信息，避免登录后的工作台内容被搜索引擎收录。
func (h *handler) seoData(c *gin.Context, title, desc string) map[string]interface{} {
	origin := siteOrigin(c, h.cfg)
	path := c.Request.URL.Path
	if path != "/" && strings.HasSuffix(path, "/") {
		path = strings.TrimRight(path, "/")
	}
	canonical := origin + path
	ogTitle := title
	if !strings.Contains(ogTitle, "redtea.top") {
		ogTitle += " · imghub.redtea.top"
	}
	ld, _ := json.Marshal(map[string]interface{}{
		"@context":    "https://schema.org",
		"@type":       "WebSite",
		"name":        ogTitle,
		"url":         origin,
		"description": desc,
		"inLanguage":  func() string {
			if detectLang(c) == "en" {
				return "en"
			}
			return "zh-CN"
		}(),
	})
	return map[string]interface{}{
		"CanonicalURL": canonical,
		"OGTitle":      ogTitle,
		"OGDesc":       desc,
		"OGImage":      origin + "/og.png",
		"SiteOrigin":   origin,
		"JSONLD":       template.JS(ld),
	}
}
