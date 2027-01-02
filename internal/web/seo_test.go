package web

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/gin-gonic/gin"
)

type stubSEOResolver struct {
	gotPath string
	gotBase string
	result  *PageSEO
}

func (s *stubSEOResolver) Resolve(_ context.Context, reqPath string, reqBaseURL string) *PageSEO {
	s.gotPath = reqPath
	s.gotBase = reqBaseURL
	return s.result
}

func TestInjectPageSEO_EnrichesHeadAndNoscript(t *testing.T) {
	baseHTML := []byte(`<!doctype html>
<html lang="en">
<head>
  <meta charset="UTF-8" />
  <title></title>
</head>
<body>
  <div id="app"></div>
  <script type="module" src="/assets/app.js"></script>
</body>
</html>`)

	seo := &PageSEO{
		Lang:         "zh-CN",
		Title:        `美区苹果礼品卡指南 - AGISoftLab`,
		Description:  `实测避坑与正规直充 <safe>`,
		Keywords:     `美区苹果礼品卡,ChatGPT Plus 直充`,
		CanonicalURL: `https://shop.agisoftlab.com/blog/us-apple-gift-card-purchase-guide`,
		OGType:       "article",
		OGImage:      `https://shop.agisoftlab.com/uploads/common/2027/01/cover-us-apple-gift-card.webp`,
		SiteName:     "AGISoftLab",
		JSONLD: []string{
			`{"@context":"https://schema.org","@type":"BlogPosting","headline":"test</script>"}`,
		},
		NoscriptHTML: `<article><h1>美区苹果礼品卡指南</h1></article>`,
	}

	got := string(injectPageSEO(baseHTML, seo))

	mustContain := []string{
		`<html lang="zh-CN">`,
		`<title>美区苹果礼品卡指南 - AGISoftLab</title>`,
		`<meta name="description" content="实测避坑与正规直充 &lt;safe&gt;" />`,
		`<meta name="keywords" content="美区苹果礼品卡,ChatGPT Plus 直充" />`,
		`<link rel="canonical" href="https://shop.agisoftlab.com/blog/us-apple-gift-card-purchase-guide" />`,
		`<meta property="og:type" content="article" />`,
		`<meta property="og:image" content="https://shop.agisoftlab.com/uploads/common/2027/01/cover-us-apple-gift-card.webp" />`,
		`<script type="application/ld+json">{"@context":"https://schema.org","@type":"BlogPosting","headline":"test<\/script>"}</script>`,
		`<div id="app"></div>` + "\n" + `  <noscript><article><h1>美区苹果礼品卡指南</h1></article></noscript>`,
	}
	for _, snippet := range mustContain {
		if !strings.Contains(got, snippet) {
			t.Errorf("missing expected snippet %q\ngot:\n%s", snippet, got)
		}
	}
	if strings.Contains(got, `test</script>"}`) {
		t.Fatalf("unescaped closing script tag leaked into JSON-LD")
	}
}

func TestRegisterUser_WithSEOResolver(t *testing.T) {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	fsys := fstest.MapFS{
		"index.html": &fstest.MapFile{
			Data: []byte(`<!doctype html><html lang="zh-CN"><head><title></title></head><body><div id="app"></div></body></html>`),
		},
		"assets/app.js": &fstest.MapFile{Data: []byte("console.log(1)")},
	}
	resolver := &stubSEOResolver{
		result: &PageSEO{
			Title:        "Blog Post - AGISoftLab",
			Description:  "Summary text",
			CanonicalURL: "https://shop.agisoftlab.com/blog/demo",
			OGType:       "article",
			NoscriptHTML: "<article><h1>Blog Post</h1></article>",
		},
	}
	if err := RegisterUser(r, fsys, WithSEOResolver(resolver)); err != nil {
		t.Fatalf("RegisterUser: %v", err)
	}

	req := httptest.NewRequest(http.MethodGet, "/blog/demo", nil)
	req.Host = "shop.agisoftlab.com"
	req.Header.Set("X-Forwarded-Proto", "https")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", w.Code)
	}
	if resolver.gotPath != "/blog/demo" || resolver.gotBase != "https://shop.agisoftlab.com" {
		t.Fatalf("unexpected resolver args: path=%q base=%q", resolver.gotPath, resolver.gotBase)
	}
	body := w.Body.String()
	if !strings.Contains(body, "<title>Blog Post - AGISoftLab</title>") || !strings.Contains(body, "<noscript><article><h1>Blog Post</h1></article></noscript>") {
		t.Fatalf("expected SEO injection in response, got:\n%s", body)
	}
}
