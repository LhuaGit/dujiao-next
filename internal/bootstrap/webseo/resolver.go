package webseo

import (
	"context"
	"encoding/json"
	"fmt"
	"html"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/dujiao-next/internal/constants"
	"github.com/dujiao-next/internal/htmltext"
	productcontract "github.com/dujiao-next/internal/modules/catalog/product/contract"
	contentapp "github.com/dujiao-next/internal/modules/content/application"
	settingsapp "github.com/dujiao-next/internal/modules/settings/application"
	"github.com/dujiao-next/internal/shared/jsonmap"
	"github.com/dujiao-next/internal/web"
)

// Resolver 为前台公开页面提供服务端首屏 SEO / GEO 元数据、JSON-LD 与 <noscript> 语义正文。
type Resolver struct {
	settings *settingsapp.Service
	products productcontract.Repository
	posts    *contentapp.PostService
}

var _ web.PageSEOResolver = (*Resolver)(nil)

// New 创建前台首屏 SEO 解析适配器。
func New(settings *settingsapp.Service, products productcontract.Repository, posts *contentapp.PostService) *Resolver {
	return &Resolver{
		settings: settings,
		products: products,
		posts:    posts,
	}
}

type siteMeta struct {
	baseURL     string
	siteName    string
	seoTitle    string
	description string
	keywords    string
	logoURL     string
	currency    string
}

type faqEntry struct {
	Question string
	Answer   string
}

var (
	h2TagRegex        = regexp.MustCompile(`(?is)<h2[^>]*>(.*?)</h2>`)
	h3TagRegex        = regexp.MustCompile(`(?is)<h3[^>]*>(.*?)</h3>`)
	faqHeadingRegex   = regexp.MustCompile(`(?i)(faq|常见问题|常見問題|frequently\s+asked)`)
	leadingIndexRegex = regexp.MustCompile(`^\d+[.、)\s]+`)
)

// Resolve 根据请求路径返回服务端首屏 SEO 数据；非公开或私密路径返回 nil。
func (r *Resolver) Resolve(ctx context.Context, reqPath string, reqBaseURL string) *web.PageSEO {
	if r == nil {
		return nil
	}
	cleanPath := "/" + strings.Trim(strings.TrimSpace(reqPath), "/")
	if cleanPath == "/" {
		meta := r.loadSiteMeta(reqBaseURL)
		return r.resolveHome(ctx, meta)
	}

	switch {
	case cleanPath == "/blog":
		meta := r.loadSiteMeta(reqBaseURL)
		return r.resolveBlogList(ctx, meta)
	case strings.HasPrefix(cleanPath, "/blog/"):
		slug := strings.TrimPrefix(cleanPath, "/blog/")
		if slug == "" || strings.Contains(slug, "/") {
			return nil
		}
		decoded, err := url.PathUnescape(slug)
		if err == nil && decoded != "" {
			slug = decoded
		}
		meta := r.loadSiteMeta(reqBaseURL)
		return r.resolveBlogDetail(ctx, meta, slug)
	case cleanPath == "/products":
		meta := r.loadSiteMeta(reqBaseURL)
		return r.resolveProductList(meta)
	case strings.HasPrefix(cleanPath, "/products/"):
		slug := strings.TrimPrefix(cleanPath, "/products/")
		if slug == "" || strings.Contains(slug, "/") {
			return nil
		}
		decoded, err := url.PathUnescape(slug)
		if err == nil && decoded != "" {
			slug = decoded
		}
		meta := r.loadSiteMeta(reqBaseURL)
		return r.resolveProductDetail(ctx, meta, slug)
	default:
		return nil
	}
}

func (r *Resolver) loadSiteMeta(reqBaseURL string) siteMeta {
	meta := siteMeta{
		baseURL:  strings.TrimRight(strings.TrimSpace(reqBaseURL), "/"),
		currency: "CNY",
	}
	if r.settings == nil {
		return meta
	}

	if currency, err := r.settings.GetSiteCurrency("CNY"); err == nil && strings.TrimSpace(currency) != "" {
		meta.currency = strings.TrimSpace(currency)
	}
	if brand, err := r.settings.GetSiteBrand(); err == nil {
		meta.siteName = strings.TrimSpace(brand.SiteName)
		if brand.SiteURL != "" {
			meta.baseURL = strings.TrimRight(strings.TrimSpace(brand.SiteURL), "/")
		}
	}

	if cfg, err := r.settings.GetByKey(constants.SettingKeySiteConfig); err == nil && cfg != nil {
		if seoMap, ok := cfg["seo"].(map[string]interface{}); ok {
			meta.seoTitle = pickLocalizedAny(seoMap["title"])
			meta.description = pickLocalizedAny(seoMap["description"])
			meta.keywords = pickLocalizedAny(seoMap["keywords"])
			if ogImg := strings.TrimSpace(asString(seoMap["default_og_image"])); ogImg != "" {
				meta.logoURL = resolveAbsURL(ogImg, meta.baseURL)
			}
		}
		if brandMap, ok := cfg["brand"].(map[string]interface{}); ok {
			if meta.description == "" {
				meta.description = pickLocalizedAny(brandMap["site_description"])
			}
			if meta.logoURL == "" {
				rawLogo := strings.TrimSpace(asString(brandMap["site_logo"]))
				if rawLogo == "" {
					rawLogo = strings.TrimSpace(asString(brandMap["site_icon"]))
				}
				if rawLogo != "" {
					meta.logoURL = resolveAbsURL(rawLogo, meta.baseURL)
				}
			}
		}
	}
	return meta
}

func (r *Resolver) resolveHome(ctx context.Context, meta siteMeta) *web.PageSEO {
	displayName := meta.seoTitle
	if displayName == "" {
		displayName = meta.siteName
	}
	canonical := meta.baseURL + "/"
	if meta.baseURL == "" {
		canonical = "/"
	}

	orgName := meta.siteName
	if orgName == "" {
		orgName = displayName
	}

	jsonLD := make([]string, 0, 2)
	if meta.baseURL != "" && orgName != "" {
		org := map[string]interface{}{
			"@context": "https://schema.org",
			"@type":    "Organization",
			"name":     orgName,
			"url":      meta.baseURL,
		}
		if meta.logoURL != "" {
			org["logo"] = meta.logoURL
		}
		if meta.description != "" {
			org["description"] = meta.description
		}
		if raw := marshalJSONLD(org); raw != "" {
			jsonLD = append(jsonLD, raw)
		}

		site := map[string]interface{}{
			"@context": "https://schema.org",
			"@type":    "WebSite",
			"name":     orgName,
			"url":      meta.baseURL,
			"potentialAction": map[string]interface{}{
				"@type":       "SearchAction",
				"target":      meta.baseURL + "/products?search={search_term_string}",
				"query-input": "required name=search_term_string",
			},
		}
		if meta.description != "" {
			site["description"] = meta.description
		}
		if raw := marshalJSONLD(site); raw != "" {
			jsonLD = append(jsonLD, raw)
		}
	}

	var ns strings.Builder
	ns.WriteString("<main>")
	if displayName != "" {
		ns.WriteString("<h1>")
		ns.WriteString(html.EscapeString(displayName))
		ns.WriteString("</h1>")
	}
	if meta.description != "" {
		ns.WriteString("<p>")
		ns.WriteString(html.EscapeString(meta.description))
		ns.WriteString("</p>")
	}
	if r.products != nil {
		if rows, _, err := r.products.List(productcontract.ListFilter{Page: 1, PageSize: 20, OnlyActive: true}); err == nil && len(rows) > 0 {
			ns.WriteString(`<section><h2>商品与服务</h2><ul>`)
			for _, p := range rows {
				title := pickLocalizedJSON(p.TitleJSON)
				if title == "" {
					title = p.Slug
				}
				ns.WriteString(`<li><a href="/products/`)
				ns.WriteString(html.EscapeString(url.PathEscape(p.Slug)))
				ns.WriteString(`">`)
				ns.WriteString(html.EscapeString(title))
				ns.WriteString(`</a>`)
				if price := strings.TrimSpace(p.PriceAmount.String()); price != "" && price != "0" && price != "0.00" {
					ns.WriteString(" - ")
					ns.WriteString(html.EscapeString(price + " " + meta.currency))
				}
				ns.WriteString("</li>")
			}
			ns.WriteString("</ul></section>")
		}
	}
	if r.posts != nil {
		if rows, _, err := r.posts.ListPublic(ctx, contentapp.PublicPostQuery{Type: constants.PostTypeBlog, Page: 1, PageSize: 10}); err == nil && len(rows) > 0 {
			ns.WriteString(`<section><h2>教程与文章</h2><ul>`)
			for _, post := range rows {
				title := pickLocalizedJSON(post.TitleJSON)
				if title == "" {
					title = post.Slug
				}
				ns.WriteString(`<li><a href="/blog/`)
				ns.WriteString(html.EscapeString(url.PathEscape(post.Slug)))
				ns.WriteString(`">`)
				ns.WriteString(html.EscapeString(title))
				ns.WriteString(`</a></li>`)
			}
			ns.WriteString("</ul></section>")
		}
	}
	ns.WriteString("</main>")

	return &web.PageSEO{
		Lang:         "zh-CN",
		Title:        displayName,
		Description:  meta.description,
		Keywords:     meta.keywords,
		CanonicalURL: canonical,
		OGType:       "website",
		OGImage:      meta.logoURL,
		SiteName:     orgName,
		JSONLD:       jsonLD,
		NoscriptHTML: ns.String(),
	}
}

func (r *Resolver) resolveBlogList(ctx context.Context, meta siteMeta) *web.PageSEO {
	canonical := joinURL(meta.baseURL, "/blog")
	title := formatPageTitle("博客与教程", meta.siteName)

	jsonLD := make([]string, 0, 2)
	if meta.baseURL != "" {
		col := map[string]interface{}{
			"@context": "https://schema.org",
			"@type":    "CollectionPage",
			"name":     title,
			"url":      canonical,
		}
		if meta.description != "" {
			col["description"] = meta.description
		}
		if raw := marshalJSONLD(col); raw != "" {
			jsonLD = append(jsonLD, raw)
		}
		if raw := marshalJSONLD(buildBreadcrumbJSONLD([]breadcrumbNode{
			{Name: "首页", URL: meta.baseURL + "/"},
			{Name: "博客", URL: canonical},
		})); raw != "" {
			jsonLD = append(jsonLD, raw)
		}
	}

	var ns strings.Builder
	ns.WriteString("<main><h1>博客与使用教程</h1>")
	if r.posts != nil {
		if rows, _, err := r.posts.ListPublic(ctx, contentapp.PublicPostQuery{Type: constants.PostTypeBlog, Page: 1, PageSize: 50}); err == nil && len(rows) > 0 {
			ns.WriteString("<ul>")
			for _, post := range rows {
				pt := pickLocalizedJSON(post.TitleJSON)
				if pt == "" {
					pt = post.Slug
				}
				summary := pickLocalizedJSON(post.SummaryJSON)
				if summary == "" {
					summary = truncateRunes(htmltext.StripToPlainText(pickLocalizedJSON(post.ContentJSON)), 140)
				}
				ns.WriteString(`<li><a href="/blog/`)
				ns.WriteString(html.EscapeString(url.PathEscape(post.Slug)))
				ns.WriteString(`">`)
				ns.WriteString(html.EscapeString(pt))
				ns.WriteString(`</a>`)
				if summary != "" {
					ns.WriteString("<p>")
					ns.WriteString(html.EscapeString(summary))
					ns.WriteString("</p>")
				}
				ns.WriteString("</li>")
			}
			ns.WriteString("</ul>")
		}
	}
	ns.WriteString("</main>")

	return &web.PageSEO{
		Lang:         "zh-CN",
		Title:        title,
		Description:  meta.description,
		Keywords:     meta.keywords,
		CanonicalURL: canonical,
		OGType:       "website",
		OGImage:      meta.logoURL,
		SiteName:     meta.siteName,
		JSONLD:       jsonLD,
		NoscriptHTML: ns.String(),
	}
}

func (r *Resolver) resolveBlogDetail(ctx context.Context, meta siteMeta, slug string) *web.PageSEO {
	if r.posts == nil {
		return nil
	}
	post, err := r.posts.GetPublicBySlug(ctx, slug)
	if err != nil || post == nil {
		return nil
	}

	headline := pickLocalizedJSON(post.TitleJSON)
	if headline == "" {
		headline = post.Slug
	}
	rawContentHTML := pickLocalizedJSON(post.ContentJSON)
	plainBody := htmltext.StripToPlainText(rawContentHTML)
	summary := pickLocalizedJSON(post.SummaryJSON)
	description := summary
	if description == "" {
		description = truncateRunes(plainBody, 160)
	}
	if description == "" {
		description = meta.description
	}

	canonical := joinURL(meta.baseURL, "/blog/"+url.PathEscape(post.Slug))
	ogImage := resolveAbsURL(post.Thumbnail, meta.baseURL)
	if ogImage == "" {
		ogImage = meta.logoURL
	}

	relatedProducts, _ := r.posts.ListRelatedProducts(ctx, post.ID)

	pubTime := post.CreatedAt
	if post.PublishedAt != nil {
		pubTime = *post.PublishedAt
	}
	dateISO := pubTime.UTC().Format(time.RFC3339)

	orgName := meta.siteName
	if orgName == "" {
		orgName = "Website"
	}
	publisher := map[string]interface{}{
		"@type": "Organization",
		"name":  orgName,
	}
	if meta.baseURL != "" {
		publisher["url"] = meta.baseURL
	}
	if meta.logoURL != "" {
		publisher["logo"] = map[string]interface{}{
			"@type": "ImageObject",
			"url":   meta.logoURL,
		}
	}

	article := map[string]interface{}{
		"@context": "https://schema.org",
		"@type":    "BlogPosting",
		"headline": headline,
		"url":      canonical,
		"mainEntityOfPage": map[string]interface{}{
			"@type": "WebPage",
			"@id":   canonical,
		},
		"author": map[string]interface{}{
			"@type": "Organization",
			"name":  orgName,
		},
		"publisher":     publisher,
		"datePublished": dateISO,
		"dateModified":  dateISO,
		"inLanguage":    "zh-CN",
	}
	if meta.baseURL != "" {
		article["author"].(map[string]interface{})["url"] = meta.baseURL
	}
	if description != "" {
		article["description"] = description
	}
	if ogImage != "" {
		article["image"] = []string{ogImage}
	}
	if plainBody != "" {
		article["articleBody"] = truncateRunes(plainBody, 4000)
	}
	if len(relatedProducts) > 0 {
		mentions := make([]map[string]interface{}, 0, len(relatedProducts))
		for _, rp := range relatedProducts {
			if !rp.IsActive {
				continue
			}
			rpName := pickLocalizedJSON(rp.Title)
			if rpName == "" {
				rpName = rp.Slug
			}
			rpURL := joinURL(meta.baseURL, "/products/"+url.PathEscape(rp.Slug))
			node := map[string]interface{}{
				"@type": "Product",
				"name":  rpName,
				"url":   rpURL,
			}
			if len(rp.Images) > 0 {
				if img := resolveAbsURL(rp.Images[0], meta.baseURL); img != "" {
					node["image"] = img
				}
			}
			if price := strings.TrimSpace(rp.PriceAmount.String()); price != "" && price != "0" && price != "0.00" {
				node["offers"] = map[string]interface{}{
					"@type":         "Offer",
					"price":         price,
					"priceCurrency": meta.currency,
					"availability":  "https://schema.org/InStock",
					"url":           rpURL,
				}
			}
			mentions = append(mentions, node)
		}
		if len(mentions) > 0 {
			article["mentions"] = mentions
		}
	}

	jsonLD := make([]string, 0, 3)
	if raw := marshalJSONLD(article); raw != "" {
		jsonLD = append(jsonLD, raw)
	}
	if meta.baseURL != "" {
		listLabel := "博客"
		listPath := "/blog"
		if post.Type == constants.PostTypeNotice {
			listLabel = "公告"
			listPath = "/notice"
		}
		if raw := marshalJSONLD(buildBreadcrumbJSONLD([]breadcrumbNode{
			{Name: "首页", URL: meta.baseURL + "/"},
			{Name: listLabel, URL: meta.baseURL + listPath},
			{Name: headline, URL: canonical},
		})); raw != "" {
			jsonLD = append(jsonLD, raw)
		}
	}
	if faqs := extractFAQFromHTML(rawContentHTML); len(faqs) >= 2 {
		entities := make([]map[string]interface{}, 0, len(faqs))
		for _, item := range faqs {
			entities = append(entities, map[string]interface{}{
				"@type": "Question",
				"name":  item.Question,
				"acceptedAnswer": map[string]interface{}{
					"@type": "Answer",
					"text":  item.Answer,
				},
			})
		}
		if raw := marshalJSONLD(map[string]interface{}{
			"@context":   "https://schema.org",
			"@type":      "FAQPage",
			"mainEntity": entities,
		}); raw != "" {
			jsonLD = append(jsonLD, raw)
		}
	}

	var ns strings.Builder
	ns.WriteString("<article><h1>")
	ns.WriteString(html.EscapeString(headline))
	ns.WriteString("</h1>")
	if summary != "" {
		ns.WriteString("<p>")
		ns.WriteString(html.EscapeString(summary))
		ns.WriteString("</p>")
	}
	for _, para := range strings.Split(plainBody, "\n\n") {
		para = strings.TrimSpace(para)
		if para == "" {
			continue
		}
		ns.WriteString("<p>")
		ns.WriteString(html.EscapeString(para))
		ns.WriteString("</p>")
	}
	if len(relatedProducts) > 0 {
		ns.WriteString(`<section><h2>相关商品</h2><ul>`)
		for _, rp := range relatedProducts {
			if !rp.IsActive {
				continue
			}
			rpName := pickLocalizedJSON(rp.Title)
			if rpName == "" {
				rpName = rp.Slug
			}
			ns.WriteString(`<li><a href="/products/`)
			ns.WriteString(html.EscapeString(url.PathEscape(rp.Slug)))
			ns.WriteString(`">`)
			ns.WriteString(html.EscapeString(rpName))
			ns.WriteString(`</a>`)
			if price := strings.TrimSpace(rp.PriceAmount.String()); price != "" && price != "0" && price != "0.00" {
				ns.WriteString(" - ")
				ns.WriteString(html.EscapeString(price + " " + meta.currency))
			}
			ns.WriteString("</li>")
		}
		ns.WriteString("</ul></section>")
	}
	ns.WriteString(`<nav><a href="/blog">返回博客列表</a> | <a href="/products">查看全部商品</a></nav></article>`)

	return &web.PageSEO{
		Lang:         "zh-CN",
		Title:        formatPageTitle(headline, meta.siteName),
		Description:  description,
		Keywords:     meta.keywords,
		CanonicalURL: canonical,
		OGType:       "article",
		OGImage:      ogImage,
		SiteName:     meta.siteName,
		JSONLD:       jsonLD,
		NoscriptHTML: ns.String(),
	}
}

func (r *Resolver) resolveProductList(meta siteMeta) *web.PageSEO {
	canonical := joinURL(meta.baseURL, "/products")
	title := formatPageTitle("全部商品", meta.siteName)

	jsonLD := make([]string, 0, 2)
	if meta.baseURL != "" {
		if raw := marshalJSONLD(map[string]interface{}{
			"@context": "https://schema.org",
			"@type":    "CollectionPage",
			"name":     title,
			"url":      canonical,
		}); raw != "" {
			jsonLD = append(jsonLD, raw)
		}
		if raw := marshalJSONLD(buildBreadcrumbJSONLD([]breadcrumbNode{
			{Name: "首页", URL: meta.baseURL + "/"},
			{Name: "商品列表", URL: canonical},
		})); raw != "" {
			jsonLD = append(jsonLD, raw)
		}
	}

	var ns strings.Builder
	ns.WriteString("<main><h1>全部商品</h1>")
	if r.products != nil {
		if rows, _, err := r.products.List(productcontract.ListFilter{Page: 1, PageSize: 50, OnlyActive: true}); err == nil && len(rows) > 0 {
			ns.WriteString("<ul>")
			for _, p := range rows {
				pt := pickLocalizedJSON(p.TitleJSON)
				if pt == "" {
					pt = p.Slug
				}
				ns.WriteString(`<li><a href="/products/`)
				ns.WriteString(html.EscapeString(url.PathEscape(p.Slug)))
				ns.WriteString(`">`)
				ns.WriteString(html.EscapeString(pt))
				ns.WriteString(`</a>`)
				if price := strings.TrimSpace(p.PriceAmount.String()); price != "" && price != "0" && price != "0.00" {
					ns.WriteString(" - ")
					ns.WriteString(html.EscapeString(price + " " + meta.currency))
				}
				ns.WriteString("</li>")
			}
			ns.WriteString("</ul>")
		}
	}
	ns.WriteString("</main>")

	return &web.PageSEO{
		Lang:         "zh-CN",
		Title:        title,
		Description:  meta.description,
		Keywords:     meta.keywords,
		CanonicalURL: canonical,
		OGType:       "website",
		OGImage:      meta.logoURL,
		SiteName:     meta.siteName,
		JSONLD:       jsonLD,
		NoscriptHTML: ns.String(),
	}
}

func (r *Resolver) resolveProductDetail(ctx context.Context, meta siteMeta, slug string) *web.PageSEO {
	if r.products == nil {
		return nil
	}
	product, err := r.products.GetBySlug(slug, true)
	if err != nil || product == nil {
		return nil
	}

	name := pickLocalizedJSON(product.TitleJSON)
	if name == "" {
		name = product.Slug
	}
	seoDesc := pickNestedLocalized(product.SeoMetaJSON, "description")
	seoKeywords := pickNestedLocalized(product.SeoMetaJSON, "keywords")
	if seoKeywords == "" {
		seoKeywords = meta.keywords
	}
	descPlain := htmltext.StripToPlainText(pickLocalizedJSON(product.DescriptionJSON))
	contentPlain := htmltext.StripToPlainText(pickLocalizedJSON(product.ContentJSON))
	description := seoDesc
	if description == "" {
		description = truncateRunes(descPlain, 160)
	}
	if description == "" {
		description = truncateRunes(contentPlain, 160)
	}
	if description == "" {
		description = meta.description
	}

	canonical := joinURL(meta.baseURL, "/products/"+url.PathEscape(product.Slug))
	ogImage := ""
	productImages := make([]string, 0, len(product.Images))
	for _, img := range product.Images {
		if abs := resolveAbsURL(img, meta.baseURL); abs != "" {
			productImages = append(productImages, abs)
		}
	}
	if len(productImages) > 0 {
		ogImage = productImages[0]
	} else {
		ogImage = meta.logoURL
	}

	price := strings.TrimSpace(product.PriceAmount.String())
	offer := map[string]interface{}{
		"@type":         "Offer",
		"url":           canonical,
		"price":         price,
		"priceCurrency": meta.currency,
		"availability":  "https://schema.org/InStock",
	}
	if meta.siteName != "" {
		seller := map[string]interface{}{"@type": "Organization", "name": meta.siteName}
		if meta.baseURL != "" {
			seller["url"] = meta.baseURL
		}
		offer["seller"] = seller
	}

	productSchema := map[string]interface{}{
		"@context": "https://schema.org",
		"@type":    "Product",
		"name":     name,
		"url":      canonical,
		"offers":   offer,
	}
	if description != "" {
		productSchema["description"] = description
	}
	if len(productImages) > 0 {
		productSchema["image"] = productImages
	}
	if meta.siteName != "" {
		productSchema["brand"] = map[string]interface{}{"@type": "Brand", "name": meta.siteName}
	}
	if catName := pickLocalizedJSON(product.Category.NameJSON); catName != "" {
		productSchema["category"] = catName
	}

	jsonLD := make([]string, 0, 2)
	if raw := marshalJSONLD(productSchema); raw != "" {
		jsonLD = append(jsonLD, raw)
	}
	if meta.baseURL != "" {
		if raw := marshalJSONLD(buildBreadcrumbJSONLD([]breadcrumbNode{
			{Name: "首页", URL: meta.baseURL + "/"},
			{Name: "商品列表", URL: meta.baseURL + "/products"},
			{Name: name, URL: canonical},
		})); raw != "" {
			jsonLD = append(jsonLD, raw)
		}
	}

	var ns strings.Builder
	ns.WriteString("<main><h1>")
	ns.WriteString(html.EscapeString(name))
	ns.WriteString("</h1>")
	if price != "" && price != "0" && price != "0.00" {
		ns.WriteString("<p>")
		ns.WriteString(html.EscapeString(fmt.Sprintf("价格：%s %s", price, meta.currency)))
		ns.WriteString("</p>")
	}
	if description != "" {
		ns.WriteString("<p>")
		ns.WriteString(html.EscapeString(description))
		ns.WriteString("</p>")
	}
	if contentPlain != "" && contentPlain != description {
		ns.WriteString("<p>")
		ns.WriteString(html.EscapeString(truncateRunes(contentPlain, 1200)))
		ns.WriteString("</p>")
	}
	if r.posts != nil {
		if relatedPosts, err := r.posts.ListPostsForProduct(ctx, product.ID, 6); err == nil && len(relatedPosts) > 0 {
			ns.WriteString(`<section><h2>相关教程</h2><ul>`)
			for _, rp := range relatedPosts {
				pt := pickLocalizedJSON(rp.Title)
				if pt == "" {
					pt = rp.Slug
				}
				ns.WriteString(`<li><a href="/blog/`)
				ns.WriteString(html.EscapeString(url.PathEscape(rp.Slug)))
				ns.WriteString(`">`)
				ns.WriteString(html.EscapeString(pt))
				ns.WriteString(`</a></li>`)
			}
			ns.WriteString("</ul></section>")
		}
	}
	ns.WriteString(`<nav><a href="/products">查看全部商品</a> | <a href="/blog">使用教程</a></nav></main>`)

	return &web.PageSEO{
		Lang:         "zh-CN",
		Title:        formatPageTitle(name, meta.siteName),
		Description:  description,
		Keywords:     seoKeywords,
		CanonicalURL: canonical,
		OGType:       "product",
		OGImage:      ogImage,
		SiteName:     meta.siteName,
		JSONLD:       jsonLD,
		NoscriptHTML: ns.String(),
	}
}

type breadcrumbNode struct {
	Name string
	URL  string
}

func buildBreadcrumbJSONLD(items []breadcrumbNode) map[string]interface{} {
	list := make([]map[string]interface{}, 0, len(items))
	for i, item := range items {
		list = append(list, map[string]interface{}{
			"@type":    "ListItem",
			"position": i + 1,
			"name":     item.Name,
			"item":     item.URL,
		})
	}
	return map[string]interface{}{
		"@context":        "https://schema.org",
		"@type":           "BreadcrumbList",
		"itemListElement": list,
	}
}

func extractFAQFromHTML(rawHTML string) []faqEntry {
	if strings.TrimSpace(rawHTML) == "" {
		return nil
	}
	h2Idx := h2TagRegex.FindAllStringSubmatchIndex(rawHTML, -1)
	if len(h2Idx) == 0 {
		return nil
	}

	sectionHTML := ""
	for i, loc := range h2Idx {
		heading := htmltext.StripToPlainText(rawHTML[loc[2]:loc[3]])
		if !faqHeadingRegex.MatchString(heading) {
			continue
		}
		start := loc[1]
		end := len(rawHTML)
		if i+1 < len(h2Idx) {
			end = h2Idx[i+1][0]
		}
		sectionHTML = rawHTML[start:end]
		break
	}
	if sectionHTML == "" {
		return nil
	}

	h3Idx := h3TagRegex.FindAllStringSubmatchIndex(sectionHTML, -1)
	if len(h3Idx) == 0 {
		return nil
	}
	items := make([]faqEntry, 0, len(h3Idx))
	for i, loc := range h3Idx {
		q := strings.TrimSpace(leadingIndexRegex.ReplaceAllString(strings.TrimSpace(htmltext.StripToPlainText(sectionHTML[loc[2]:loc[3]])), ""))
		aStart := loc[1]
		aEnd := len(sectionHTML)
		if i+1 < len(h3Idx) {
			aEnd = h3Idx[i+1][0]
		}
		a := truncateRunes(htmltext.StripToPlainText(sectionHTML[aStart:aEnd]), 600)
		if q != "" && a != "" {
			items = append(items, faqEntry{Question: q, Answer: a})
		}
	}
	return items
}

func formatPageTitle(pageTitle, siteName string) string {
	pageTitle = strings.TrimSpace(pageTitle)
	siteName = strings.TrimSpace(siteName)
	if pageTitle != "" && siteName != "" && pageTitle != siteName {
		return pageTitle + " - " + siteName
	}
	if pageTitle != "" {
		return pageTitle
	}
	return siteName
}

func joinURL(baseURL, relPath string) string {
	baseURL = strings.TrimRight(strings.TrimSpace(baseURL), "/")
	if baseURL == "" {
		return relPath
	}
	return baseURL + relPath
}

func resolveAbsURL(raw, baseURL string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	lower := strings.ToLower(raw)
	if strings.HasPrefix(lower, "http://") || strings.HasPrefix(lower, "https://") {
		return raw
	}
	baseURL = strings.TrimRight(strings.TrimSpace(baseURL), "/")
	if baseURL != "" && strings.HasPrefix(raw, "/") {
		return baseURL + raw
	}
	return raw
}

func marshalJSONLD(v interface{}) string {
	data, err := json.Marshal(v)
	if err != nil {
		return ""
	}
	return string(data)
}

func pickLocalizedJSON(m jsonmap.JSON) string {
	if m == nil {
		return ""
	}
	for _, key := range []string{"zh-CN", "en-US", "zh-TW"} {
		if raw, ok := m[key]; ok {
			if s, ok := raw.(string); ok {
				if trimmed := strings.TrimSpace(s); trimmed != "" {
					return trimmed
				}
			}
		}
	}
	for _, raw := range m {
		if s, ok := raw.(string); ok {
			if trimmed := strings.TrimSpace(s); trimmed != "" {
				return trimmed
			}
		}
	}
	return ""
}

func pickLocalizedAny(raw interface{}) string {
	if raw == nil {
		return ""
	}
	if s, ok := raw.(string); ok {
		return strings.TrimSpace(s)
	}
	if m, ok := raw.(map[string]interface{}); ok {
		return pickLocalizedJSON(jsonmap.JSON(m))
	}
	if m, ok := raw.(jsonmap.JSON); ok {
		return pickLocalizedJSON(m)
	}
	return ""
}

func pickNestedLocalized(m jsonmap.JSON, key string) string {
	if m == nil {
		return ""
	}
	return pickLocalizedAny(m[key])
}

func asString(raw interface{}) string {
	if s, ok := raw.(string); ok {
		return s
	}
	return ""
}

func truncateRunes(s string, maxRunes int) string {
	s = strings.Join(strings.Fields(s), " ")
	runes := []rune(s)
	if len(runes) <= maxRunes {
		return s
	}
	return strings.TrimSpace(string(runes[:maxRunes])) + "…"
}
