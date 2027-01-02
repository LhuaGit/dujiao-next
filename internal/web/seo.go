package web

import (
	"bytes"
	"context"
	"html"
	"regexp"
	"strings"
)

// PageSEO 描述服务端为前台公开路由注入的元数据、结构化数据与无 JS 语义正文。
// 面向搜索引擎首轮抓取、AI 爬虫（GPTBot/OAI-SearchBot/PerplexityBot/ClaudeBot）以及社交分享卡片。
type PageSEO struct {
	Lang         string
	Title        string
	Description  string
	Keywords     string
	CanonicalURL string
	OGType       string
	OGImage      string
	SiteName     string
	JSONLD       []string
	NoscriptHTML string
}

// PageSEOResolver 根据请求路径与基准 URL 解析当前页面的首屏 SEO 信息。
// 返回 nil 表示当前路径无需额外注入（如个人中心、结账页等私密路由）。
type PageSEOResolver interface {
	Resolve(ctx context.Context, reqPath string, reqBaseURL string) *PageSEO
}

// UserOption 配置前台 SPA 挂载选项。
type UserOption func(*userHandlerConfig)

type userHandlerConfig struct {
	seoResolver PageSEOResolver
}

// WithSEOResolver 为前台 SPA 挂载服务端首屏 SEO/GEO 注入解析器。
func WithSEOResolver(resolver PageSEOResolver) UserOption {
	return func(cfg *userHandlerConfig) {
		cfg.seoResolver = resolver
	}
}

var (
	htmlLangPattern = regexp.MustCompile(`(?i)<html\b[^>]*\blang="[^"]*"`)
	titleTagPattern = regexp.MustCompile(`(?is)<title>.*?</title>`)
)

// injectPageSEO 将 PageSEO 注入到前端 index.html 中：
// - 替换 <html lang> 与 <title>
// - 在 </head> 前插入 meta / canonical / OG / Twitter / application/ld+json
// - 在 <div id="app"></div> 后插入 <noscript> 语义内容（普通浏览器零视觉闪烁，非 JS 爬虫可直接索引）
func injectPageSEO(indexHTML []byte, seo *PageSEO) []byte {
	if seo == nil || len(indexHTML) == 0 {
		return indexHTML
	}

	out := string(indexHTML)

	if lang := strings.TrimSpace(seo.Lang); lang != "" {
		safeLang := html.EscapeString(lang)
		if htmlLangPattern.MatchString(out) {
			out = htmlLangPattern.ReplaceAllString(out, `<html lang="`+safeLang+`"`)
		}
	}

	if title := strings.TrimSpace(seo.Title); title != "" {
		replacement := "<title>" + html.EscapeString(title) + "</title>"
		if titleTagPattern.MatchString(out) {
			out = titleTagPattern.ReplaceAllString(out, replacement)
		}
	}

	var headBuf strings.Builder
	writeMetaName := func(name, content string) {
		content = strings.TrimSpace(content)
		if content == "" {
			return
		}
		headBuf.WriteString(`  <meta name="`)
		headBuf.WriteString(html.EscapeString(name))
		headBuf.WriteString(`" content="`)
		headBuf.WriteString(html.EscapeString(content))
		headBuf.WriteString("\" />\n")
	}
	writeMetaProp := func(prop, content string) {
		content = strings.TrimSpace(content)
		if content == "" {
			return
		}
		headBuf.WriteString(`  <meta property="`)
		headBuf.WriteString(html.EscapeString(prop))
		headBuf.WriteString(`" content="`)
		headBuf.WriteString(html.EscapeString(content))
		headBuf.WriteString("\" />\n")
	}

	writeMetaName("description", seo.Description)
	writeMetaName("keywords", seo.Keywords)
	if canonical := strings.TrimSpace(seo.CanonicalURL); canonical != "" {
		headBuf.WriteString(`  <link rel="canonical" href="`)
		headBuf.WriteString(html.EscapeString(canonical))
		headBuf.WriteString("\" />\n")
	}

	ogType := strings.TrimSpace(seo.OGType)
	if ogType == "" {
		ogType = "website"
	}
	writeMetaProp("og:type", ogType)
	writeMetaProp("og:title", seo.Title)
	writeMetaProp("og:description", seo.Description)
	writeMetaProp("og:url", seo.CanonicalURL)
	writeMetaProp("og:image", seo.OGImage)
	writeMetaProp("og:site_name", seo.SiteName)

	writeMetaName("twitter:card", "summary_large_image")
	writeMetaName("twitter:title", seo.Title)
	writeMetaName("twitter:description", seo.Description)
	writeMetaName("twitter:image", seo.OGImage)

	for _, rawLD := range seo.JSONLD {
		trimmed := strings.TrimSpace(rawLD)
		if trimmed == "" {
			continue
		}
		// 防御性转义 </ 防止脚本闭合注入
		safeLD := strings.ReplaceAll(trimmed, "</", `<\/`)
		headBuf.WriteString(`  <script type="application/ld+json">`)
		headBuf.WriteString(safeLD)
		headBuf.WriteString("</script>\n")
	}

	if headInsert := headBuf.String(); headInsert != "" {
		if idx := strings.Index(strings.ToLower(out), "</head>"); idx >= 0 {
			out = out[:idx] + headInsert + out[idx:]
		}
	}

	if noscript := strings.TrimSpace(seo.NoscriptHTML); noscript != "" {
		block := "\n  <noscript>" + noscript + "</noscript>"
		if idx := strings.Index(out, `<div id="app"></div>`); idx >= 0 {
			insertAt := idx + len(`<div id="app"></div>`)
			out = out[:insertAt] + block + out[insertAt:]
		} else if idx := strings.Index(strings.ToLower(out), "</body>"); idx >= 0 {
			out = out[:idx] + block + "\n" + out[idx:]
		}
	}

	return bytes.Clone([]byte(out))
}
