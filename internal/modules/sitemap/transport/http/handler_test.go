package sitemaphttp

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
)

type fakeGenerator struct {
	xml    string
	robots string
	llms   string
	err    error
	base   string
	name   string
	desc   string
	curr   string
}

func (f *fakeGenerator) Generate(_ context.Context, baseURL string) (string, error) {
	f.base = baseURL
	return f.xml, f.err
}

func (f *fakeGenerator) GenerateRobots(baseURL string) string {
	f.base = baseURL
	return f.robots
}

func (f *fakeGenerator) GenerateLLMsTxt(_ context.Context, baseURL, siteName, siteDescription, currency string) (string, error) {
	f.base = baseURL
	f.name = siteName
	f.desc = siteDescription
	f.curr = currency
	return f.llms, f.err
}

type fakeBrand struct {
	url  string
	name string
	desc string
	curr string
	err  error
}

func (f fakeBrand) GetSiteURL() (string, error) {
	return f.url, f.err
}

func (f fakeBrand) GetSiteLLMsMeta() (string, string, string) {
	return f.name, f.desc, f.curr
}

func TestGetSitemapUsesConfiguredSiteURL(t *testing.T) {
	gin.SetMode(gin.TestMode)
	gen := &fakeGenerator{xml: "<urlset/>"}
	handler := NewHandler(gen, fakeBrand{url: "https://shop.example/"})

	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodGet, "/sitemap.xml", nil)
	c.Request.Host = "ignored.example"

	handler.GetSitemap(c)

	if w.Code != http.StatusOK {
		t.Fatalf("status want 200 got %d", w.Code)
	}
	if gen.base != "https://shop.example" {
		t.Fatalf("base URL want https://shop.example got %q", gen.base)
	}
	if !strings.Contains(w.Header().Get("Content-Type"), "application/xml") {
		t.Fatalf("unexpected content type %q", w.Header().Get("Content-Type"))
	}
}

func TestGetSitemapFallsBackToRequestHost(t *testing.T) {
	gin.SetMode(gin.TestMode)
	gen := &fakeGenerator{xml: "<urlset/>"}
	handler := NewHandler(gen, fakeBrand{url: ""})

	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	req := httptest.NewRequest(http.MethodGet, "/sitemap.xml", nil)
	req.Host = "store.example"
	req.Header.Set("X-Forwarded-Proto", "https")
	c.Request = req

	handler.GetSitemap(c)

	if gen.base != "https://store.example" {
		t.Fatalf("base URL want https://store.example got %q", gen.base)
	}
}

func TestGetSitemapUnavailableWithoutGenerator(t *testing.T) {
	gin.SetMode(gin.TestMode)
	handler := NewHandler(nil, nil)

	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodGet, "/sitemap.xml", nil)

	handler.GetSitemap(c)

	if w.Code != http.StatusServiceUnavailable {
		t.Fatalf("status want 503 got %d", w.Code)
	}
}

func TestGetRobotsFallsBackWhenGeneratorMissing(t *testing.T) {
	gin.SetMode(gin.TestMode)
	handler := NewHandler(nil, nil)

	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodGet, "/robots.txt", nil)

	handler.GetRobots(c)

	if w.Code != http.StatusOK {
		t.Fatalf("status want 200 got %d", w.Code)
	}
	if !strings.Contains(w.Body.String(), "User-agent: *") {
		t.Fatalf("unexpected robots body %q", w.Body.String())
	}
}

func TestGetLLMsTxtReturnsMarkdown(t *testing.T) {
	gin.SetMode(gin.TestMode)
	gen := &fakeGenerator{llms: "# AGISoftLab\n"}
	handler := NewHandler(gen, fakeBrand{
		url:  "https://shop.agisoftlab.com/",
		name: "AGISoftLab",
		desc: "Direct AI top-ups",
		curr: "CNY",
	})

	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodGet, "/llms.txt", nil)

	handler.GetLLMsTxt(c)

	if w.Code != http.StatusOK {
		t.Fatalf("status want 200 got %d", w.Code)
	}
	if !strings.Contains(w.Header().Get("Content-Type"), "text/markdown") {
		t.Fatalf("unexpected content type %q", w.Header().Get("Content-Type"))
	}
	if gen.base != "https://shop.agisoftlab.com" || gen.name != "AGISoftLab" || gen.curr != "CNY" {
		t.Fatalf("unexpected llms args: base=%q name=%q curr=%q", gen.base, gen.name, gen.curr)
	}
}
