package catalogreader

import (
	"strings"

	"github.com/dujiao-next/internal/htmltext"
	categorycontract "github.com/dujiao-next/internal/modules/catalog/category/contract"
	productcontract "github.com/dujiao-next/internal/modules/catalog/product/contract"
	"github.com/dujiao-next/internal/modules/sitemap/contract"
	"github.com/dujiao-next/internal/shared/jsonmap"
)

// Reader 将 Catalog 的仓储契约收窄为 Sitemap 投影。
type Reader struct {
	products   productcontract.Repository
	categories categorycontract.Repository
}

var _ contract.CatalogReader = (*Reader)(nil)

// New 创建 Catalog 读取适配器。
func New(products productcontract.Repository, categories categorycontract.Repository) *Reader {
	if products == nil || categories == nil {
		panic("sitemap catalog reader: required repository is nil")
	}
	return &Reader{products: products, categories: categories}
}

// ListActiveCategories 返回可索引分类投影。
func (r *Reader) ListActiveCategories() ([]contract.Category, error) {
	rows, err := r.categories.ListActive()
	if err != nil {
		return nil, err
	}
	result := make([]contract.Category, 0, len(rows))
	for _, row := range rows {
		result = append(result, contract.Category{Slug: row.Slug, CreatedAt: row.CreatedAt})
	}
	return result, nil
}

// ListActiveProducts 返回可索引商品投影。
func (r *Reader) ListActiveProducts(limit int) ([]contract.Product, error) {
	rows, _, err := r.products.List(productcontract.ListFilter{
		Page:       1,
		PageSize:   limit,
		OnlyActive: true,
	})
	if err != nil {
		return nil, err
	}
	result := make([]contract.Product, 0, len(rows))
	for _, row := range rows {
		desc := pickLocalized(row.DescriptionJSON)
		if desc == "" {
			desc = pickNestedLocalized(row.SeoMetaJSON, "description")
		}
		desc = truncatePlain(htmltext.StripToPlainText(desc), 160)
		result = append(result, contract.Product{
			Slug:        row.Slug,
			Title:       pickLocalized(row.TitleJSON),
			Description: desc,
			PriceAmount: row.PriceAmount.String(),
			UpdatedAt:   row.UpdatedAt,
		})
	}
	return result, nil
}

func pickLocalized(m jsonmap.JSON) string {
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

func pickNestedLocalized(m jsonmap.JSON, field string) string {
	if m == nil {
		return ""
	}
	raw, ok := m[field]
	if !ok || raw == nil {
		return ""
	}
	if s, ok := raw.(string); ok {
		return strings.TrimSpace(s)
	}
	if sub, ok := raw.(map[string]interface{}); ok {
		return pickLocalized(jsonmap.JSON(sub))
	}
	return ""
}

func truncatePlain(s string, maxRunes int) string {
	s = strings.Join(strings.Fields(s), " ")
	runes := []rune(s)
	if len(runes) <= maxRunes {
		return s
	}
	return strings.TrimSpace(string(runes[:maxRunes])) + "…"
}
