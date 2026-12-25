package web

import (
	"html/template"
	"net/http"
	"regexp"
	"strings"

	"github.com/gin-gonic/gin"
)

const (
	legalEffectiveDate = "2026-12-25"
	legalContact       = "service@redtea.top"
)

type legalDoc struct {
	Key     string
	ZHTitle string
	ENTitle string
	Dir     string
}

var legalDocs = []legalDoc{
	{Key: "about", ZHTitle: "关于我们", ENTitle: "About Us", Dir: "docs/"},
	{Key: "terms", ZHTitle: "服务条款", ENTitle: "Terms of Service", Dir: "docs/legal/"},
	{Key: "privacy", ZHTitle: "隐私政策", ENTitle: "Privacy Policy", Dir: "docs/legal/"},
	{Key: "disclaimer", ZHTitle: "免责声明", ENTitle: "Disclaimer", Dir: "docs/legal/"},
}

func legalTitle(d legalDoc, lang string) string {
	if lang == "en" {
		return d.ENTitle
	}
	return d.ZHTitle
}

func legalDate(lang string) string {
	if lang == "en" {
		return "December 25, 2026"
	}
	return legalEffectiveDate
}

func legalDocByKey(key string) (legalDoc, bool) {
	for _, d := range legalDocs {
		if d.Key == key {
			return d, true
		}
	}
	return legalDoc{}, false
}

var (
	legalStrongRe = regexp.MustCompile(`\*\*([^*]+)\*\*`)
	legalCodeRe   = regexp.MustCompile("`([^`]+)`")
	legalLinkRe   = regexp.MustCompile(`\[([^\]]+)\]\((\/[a-z/-]+)\)`)
)

func legalInline(s string) string {
	s = template.HTMLEscapeString(s)
	s = legalStrongRe.ReplaceAllString(s, "<strong>$1</strong>")
	s = legalCodeRe.ReplaceAllString(s, "<code>$1</code>")
	s = legalLinkRe.ReplaceAllString(s, `<a href="$2">$1</a>`)
	return s
}

// renderLegalMarkdown 将嵌入的静态法律文档渲染为安全的 HTML（仅支持本项目的有限语法）。
func renderLegalMarkdown(src string) template.HTML {
	var out strings.Builder
	inList := false
	closeList := func() {
		if inList {
			out.WriteString("</ul>\n")
			inList = false
		}
	}
	for _, line := range strings.Split(strings.ReplaceAll(src, "\r\n", "\n"), "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			closeList()
			continue
		}
		switch {
		case strings.HasPrefix(line, "### "):
			closeList()
			out.WriteString("<h3>" + legalInline(line[4:]) + "</h3>\n")
		case strings.HasPrefix(line, "## "):
			closeList()
			out.WriteString("<h2>" + legalInline(line[3:]) + "</h2>\n")
		case strings.HasPrefix(line, "# "):
			// 页面头部已展示文档标题，跳过 Markdown 中的一级标题
			closeList()
		case strings.HasPrefix(line, "> "):
			closeList()
			out.WriteString("<blockquote>" + legalInline(line[2:]) + "</blockquote>\n")
		case strings.HasPrefix(line, "- "):
			if !inList {
				out.WriteString("<ul>\n")
				inList = true
			}
			out.WriteString("<li>" + legalInline(line[2:]) + "</li>\n")
		default:
			closeList()
			out.WriteString("<p>" + legalInline(line) + "</p>\n")
		}
	}
	closeList()
	return template.HTML(out.String())
}

// legalPage 提供免登录公开访问的中英文法律文档页面。
func (h *handler) legalPage(key string) gin.HandlerFunc {
	doc, ok := legalDocByKey(key)
	if !ok {
		panic("unknown legal document: " + key)
	}
	return func(c *gin.Context) {
		lang := detectLang(c)
		raw, err := assetsFS.ReadFile(doc.Dir + key + "." + lang + ".md")
		if err != nil {
			raw, err = assetsFS.ReadFile(doc.Dir + key + ".zh.md")
			if err != nil {
				c.Status(http.StatusNotFound)
				return
			}
		}
		nav := make([]gin.H, 0, len(legalDocs))
		for _, d := range legalDocs {
			nav = append(nav, gin.H{
				"Key":    d.Key,
				"Title":  legalTitle(d, lang),
				"Active": d.Key == key,
			})
		}
		h.render(c, http.StatusOK, "legal.html", gin.H{
			"LegalTitle":   legalTitle(doc, lang),
			"LegalBody":    renderLegalMarkdown(string(raw)),
			"LegalNav":     nav,
			"LegalDate":    legalDate(lang),
			"LegalContact": legalContact,
		})
	}
}
