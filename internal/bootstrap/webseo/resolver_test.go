package webseo

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/dujiao-next/internal/constants"
	categorydomain "github.com/dujiao-next/internal/modules/catalog/category/domain"
	productdomain "github.com/dujiao-next/internal/modules/catalog/product/domain"
	productgormstore "github.com/dujiao-next/internal/modules/catalog/product/store/gormstore"
	contentapp "github.com/dujiao-next/internal/modules/content/application"
	contentdomain "github.com/dujiao-next/internal/modules/content/domain"
	contentgormstore "github.com/dujiao-next/internal/modules/content/infrastructure/gormstore"
	settingsapp "github.com/dujiao-next/internal/modules/settings/application"
	settingsstore "github.com/dujiao-next/internal/modules/settings/infrastructure/gormstore"
	"github.com/dujiao-next/internal/shared/jsonmap"
	"github.com/dujiao-next/internal/shared/jsonslice"
	"github.com/dujiao-next/internal/shared/money"

	"github.com/glebarez/sqlite"
	"github.com/shopspring/decimal"
	"gorm.io/gorm"
)

func setupTestResolver(t *testing.T) *Resolver {
	t.Helper()

	dsn := fmt.Sprintf("file:webseo_%d?mode=memory&cache=shared", time.Now().UnixNano())
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	if err := db.AutoMigrate(
		&settingsstore.SettingRecord{},
		&categorydomain.Category{},
		&productdomain.Product{},
		&productdomain.ProductSKU{},
		&contentdomain.Post{},
		&contentdomain.PostProduct{},
		&contentdomain.PostCategory{},
	); err != nil {
		t.Fatalf("migrate: %v", err)
	}

	settingStore := settingsstore.New(db)
	settingSvc := settingsapp.NewService(settingStore)
	if _, err := settingSvc.Update(constants.SettingKeySiteConfig, jsonmap.JSON{
		"currency": "CNY",
		"brand": map[string]interface{}{
			"site_name": "AGISoftLab",
			"site_url":  "https://shop.agisoftlab.com",
			"site_logo": "/uploads/logo.png",
			"site_description": map[string]interface{}{
				"zh-CN": "ChatGPT 官方正规本人账号直充，30 天质保",
			},
		},
		"seo": map[string]interface{}{
			"keywords": map[string]interface{}{
				"zh-CN": "ChatGPT Plus 直充,AGISoftLab",
			},
		},
	}); err != nil {
		t.Fatalf("seed settings: %v", err)
	}

	cat := categorydomain.Category{Slug: "ai", NameJSON: jsonmap.JSON{"zh-CN": "AI 会员"}, IsActive: true}
	if err := db.Create(&cat).Error; err != nil {
		t.Fatalf("create category: %v", err)
	}

	prod := productdomain.Product{
		CategoryID:      cat.ID,
		Slug:            "chatgpt-plus",
		TitleJSON:       jsonmap.JSON{"zh-CN": "ChatGPT Plus 月付直充"},
		DescriptionJSON: jsonmap.JSON{"zh-CN": "本人账号官方正规直充，30 天质保"},
		PriceAmount:     money.FromDecimal(decimal.NewFromInt(125)),
		Images:          jsonslice.Strings{"/uploads/plus.webp"},
		PurchaseType:    constants.ProductPurchaseMember,
		FulfillmentType: constants.FulfillmentTypeManual,
		IsActive:        true,
	}
	if err := db.Create(&prod).Error; err != nil {
		t.Fatalf("create product: %v", err)
	}

	now := time.Now().UTC()
	post := contentdomain.Post{
		Slug:        "us-apple-gift-card",
		Type:        constants.PostTypeBlog,
		TitleJSON:   jsonmap.JSON{"zh-CN": "美区苹果礼品卡购买失败怎么办？"},
		SummaryJSON: jsonmap.JSON{"zh-CN": "Chrome 无痕访客模式实测 20 分钟收码，附 AGISoftLab 正规直充方案。"},
		ContentJSON: jsonmap.JSON{"zh-CN": `
			<h2>一、实测步骤</h2>
			<p>打开 Chrome 无痕窗口访客结账。</p>
			<h2>六、常见问题解答（FAQ）</h2>
			<h3>1. 首单买多少美元？</h3><p>建议不超过 30 美元。</p>
			<h3>2. 不想折腾风控怎么办？</h3><p>可直接使用 AGISoftLab 正规直充。</p>
		`},
		Thumbnail:   "/uploads/cover.webp",
		IsPublished: true,
		PublishedAt: &now,
	}
	if err := db.Create(&post).Error; err != nil {
		t.Fatalf("create post: %v", err)
	}
	if err := db.Create(&contentdomain.PostProduct{PostID: post.ID, ProductID: prod.ID, Sort: 0}).Error; err != nil {
		t.Fatalf("link post product: %v", err)
	}

	postStore := contentgormstore.NewPostStore(db)
	postCatStore := contentgormstore.NewPostCategoryStore(db)
	postSvc := contentapp.NewPostService(postStore, postStore, postCatStore, contentapp.SystemClock{})
	prodRepo := productgormstore.NewProductStore(db)

	return New(settingSvc, prodRepo, postSvc)
}

func TestResolver_BlogDetailEmitsArticleBreadcrumbFAQAndRelatedProducts(t *testing.T) {
	resolver := setupTestResolver(t)
	seo := resolver.Resolve(context.Background(), "/blog/us-apple-gift-card", "http://localhost:8080")
	if seo == nil {
		t.Fatal("expected PageSEO, got nil")
	}
	if seo.Title != "美区苹果礼品卡购买失败怎么办？ - AGISoftLab" {
		t.Fatalf("title = %q", seo.Title)
	}
	if seo.CanonicalURL != "https://shop.agisoftlab.com/blog/us-apple-gift-card" {
		t.Fatalf("canonical = %q", seo.CanonicalURL)
	}
	if len(seo.JSONLD) != 3 {
		t.Fatalf("expected 3 JSON-LD blocks (BlogPosting, BreadcrumbList, FAQPage), got %d", len(seo.JSONLD))
	}

	types := make([]string, 0, len(seo.JSONLD))
	for _, raw := range seo.JSONLD {
		var obj map[string]interface{}
		if err := json.Unmarshal([]byte(raw), &obj); err != nil {
			t.Fatalf("invalid json-ld: %v", err)
		}
		types = append(types, fmt.Sprint(obj["@type"]))
	}
	if strings.Join(types, ",") != "BlogPosting,BreadcrumbList,FAQPage" {
		t.Fatalf("json-ld types = %v", types)
	}
	if !strings.Contains(seo.NoscriptHTML, `/products/chatgpt-plus`) || !strings.Contains(seo.NoscriptHTML, `125.00 CNY`) {
		t.Fatalf("expected related product link in noscript HTML, got: %s", seo.NoscriptHTML)
	}
}

func TestResolver_ProductDetailAndHomeAndPrivateRoutes(t *testing.T) {
	resolver := setupTestResolver(t)

	home := resolver.Resolve(context.Background(), "/", "http://localhost:8080")
	if home == nil || len(home.JSONLD) != 2 {
		t.Fatalf("expected Organization + WebSite JSON-LD on home, got %+v", home)
	}
	if !strings.Contains(home.NoscriptHTML, `/products/chatgpt-plus`) || !strings.Contains(home.NoscriptHTML, `/blog/us-apple-gift-card`) {
		t.Fatalf("home noscript missing product or blog links: %s", home.NoscriptHTML)
	}

	prod := resolver.Resolve(context.Background(), "/products/chatgpt-plus", "http://localhost:8080")
	if prod == nil || len(prod.JSONLD) != 2 || !strings.Contains(prod.JSONLD[0], `"@type":"Product"`) {
		t.Fatalf("expected Product + BreadcrumbList JSON-LD, got %+v", prod)
	}
	if !strings.Contains(prod.NoscriptHTML, `/blog/us-apple-gift-card`) {
		t.Fatalf("product noscript missing related blog guide link: %s", prod.NoscriptHTML)
	}

	if priv := resolver.Resolve(context.Background(), "/checkout", "http://localhost:8080"); priv != nil {
		t.Fatalf("expected private route /checkout to skip SSR SEO, got %+v", priv)
	}
}
