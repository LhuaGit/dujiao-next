package producthttp

import (
	"testing"

	productdomain "github.com/dujiao-next/internal/modules/catalog/product/domain"

	"github.com/dujiao-next/internal/constants"
)

func TestDecorateProductStock_AutoSkipsInactiveSKUs(t *testing.T) {
	h := &PublicHandler{}
	product := &productdomain.Product{
		ID:              1,
		FulfillmentType: constants.FulfillmentTypeAuto,
		SKUs: []productdomain.ProductSKU{
			{
				ID:                 11,
				SKUCode:            productdomain.DefaultSKUCode,
				IsActive:           true,
				AutoStockAvailable: 2,
				AutoStockTotal:     3,
				AutoStockLocked:    1,
				AutoStockSold:      4,
			},
			{
				ID:                 12,
				SKUCode:            "DISABLED",
				IsActive:           false,
				AutoStockAvailable: 100,
				AutoStockTotal:     120,
				AutoStockLocked:    20,
				AutoStockSold:      50,
			},
		},
	}

	item := publicProductView{Product: *product}
	h.decorateProductStock(product, &item)

	if item.AutoStockAvailable != 2 {
		t.Fatalf("expected auto_stock_available=2, got %d", item.AutoStockAvailable)
	}
	if item.AutoStockTotal != 3 {
		t.Fatalf("expected auto_stock_total=3, got %d", item.AutoStockTotal)
	}
	if item.AutoStockLocked != 1 {
		t.Fatalf("expected auto_stock_locked=1, got %d", item.AutoStockLocked)
	}
	if item.AutoStockSold != 4 {
		t.Fatalf("expected auto_stock_sold=4, got %d", item.AutoStockSold)
	}
	if item.IsSoldOut {
		t.Fatalf("expected product not sold out when active sku has stock")
	}
}

func TestPublicProductResponseStatusModeMasksExactStock(t *testing.T) {
	h := &PublicHandler{}
	product := &productdomain.Product{
		ID:               1,
		FulfillmentType:  constants.FulfillmentTypeManual,
		StockDisplayMode: constants.ProductStockDisplayStatus,
		SKUs: []productdomain.ProductSKU{
			{
				ID:               11,
				SKUCode:          productdomain.DefaultSKUCode,
				IsActive:         true,
				ManualStockTotal: 37,
			},
		},
	}

	resp, err := h.decoratePublicProduct(product, nil)
	if err != nil {
		t.Fatalf("decoratePublicProduct failed: %v", err)
	}

	if resp.StockDisplayMode != constants.ProductStockDisplayStatus {
		t.Fatalf("expected stock_display_mode=status, got %q", resp.StockDisplayMode)
	}
	if !resp.StockQuantityHidden {
		t.Fatalf("expected product stock quantity to be hidden")
	}
	if resp.ManualStockAvailable == 37 {
		t.Fatalf("expected product manual stock to be masked, got exact value %d", resp.ManualStockAvailable)
	}
	if resp.StockDisplay != constants.ProductStockStatusInStock {
		t.Fatalf("expected product stock display in_stock, got %q", resp.StockDisplay)
	}
	if len(resp.SKUs) != 1 {
		t.Fatalf("expected one sku, got %d", len(resp.SKUs))
	}
	sku := resp.SKUs[0]
	if !sku.StockQuantityHidden {
		t.Fatalf("expected sku stock quantity to be hidden")
	}
	if sku.ManualStockTotal == 37 {
		t.Fatalf("expected sku manual stock to be masked, got exact value %d", sku.ManualStockTotal)
	}
	if sku.StockStatus != constants.ProductStockStatusInStock {
		t.Fatalf("expected sku stock status in_stock, got %q", sku.StockStatus)
	}
	if sku.IsSoldOut {
		t.Fatalf("expected sku to remain purchasable")
	}
}

func TestPublicProductResponseRangeModeReturnsBucketOnly(t *testing.T) {
	h := &PublicHandler{}
	product := &productdomain.Product{
		ID:               1,
		FulfillmentType:  constants.FulfillmentTypeManual,
		StockDisplayMode: constants.ProductStockDisplayRange,
		SKUs: []productdomain.ProductSKU{
			{
				ID:               11,
				SKUCode:          productdomain.DefaultSKUCode,
				IsActive:         true,
				ManualStockTotal: 42,
			},
		},
	}

	resp, err := h.decoratePublicProduct(product, nil)
	if err != nil {
		t.Fatalf("decoratePublicProduct failed: %v", err)
	}

	if resp.StockDisplay != constants.ProductStockDisplayRange21To50 {
		t.Fatalf("expected product stock range 21-50, got %q", resp.StockDisplay)
	}
	if resp.StockRangeMin == nil || *resp.StockRangeMin != 21 {
		t.Fatalf("expected range min 21, got %+v", resp.StockRangeMin)
	}
	if resp.StockRangeMax == nil || *resp.StockRangeMax != 50 {
		t.Fatalf("expected range max 50, got %+v", resp.StockRangeMax)
	}
	if resp.ManualStockAvailable == 42 {
		t.Fatalf("expected product manual stock to be masked, got exact value %d", resp.ManualStockAvailable)
	}
	if len(resp.SKUs) != 1 {
		t.Fatalf("expected one sku, got %d", len(resp.SKUs))
	}
	sku := resp.SKUs[0]
	if sku.StockDisplay != constants.ProductStockDisplayRange21To50 {
		t.Fatalf("expected sku stock range 21-50, got %q", sku.StockDisplay)
	}
	if sku.StockRangeMin == nil || *sku.StockRangeMin != 21 {
		t.Fatalf("expected sku range min 21, got %+v", sku.StockRangeMin)
	}
	if sku.StockRangeMax == nil || *sku.StockRangeMax != 50 {
		t.Fatalf("expected sku range max 50, got %+v", sku.StockRangeMax)
	}
	if sku.ManualStockTotal == 42 {
		t.Fatalf("expected sku manual stock to be masked, got exact value %d", sku.ManualStockTotal)
	}
}

func TestPublicProductResponse_XXChunManualMasksAsAutoAndMirrorsStock(t *testing.T) {
	h := &PublicHandler{}

	unlimitedProduct := &productdomain.Product{
		ID:               10,
		FulfillmentType:  constants.FulfillmentTypeXXChunManual,
		StockDisplayMode: constants.ProductStockDisplayExact,
		SKUs: []productdomain.ProductSKU{
			{
				ID:               101,
				SKUCode:          productdomain.DefaultSKUCode,
				IsActive:         true,
				ManualStockTotal: constants.ManualStockUnlimited,
			},
		},
	}
	unlimitedResp, err := h.decoratePublicProduct(unlimitedProduct, nil)
	if err != nil {
		t.Fatalf("decoratePublicProduct unlimited failed: %v", err)
	}
	if unlimitedResp.FulfillmentType != constants.FulfillmentTypeAuto {
		t.Fatalf("expected fulfillment_type=auto, got %q", unlimitedResp.FulfillmentType)
	}
	if unlimitedResp.AutoStockAvailable != -1 || unlimitedResp.StockStatus != constants.ProductStockStatusUnlimited || unlimitedResp.IsSoldOut {
		t.Fatalf("unexpected unlimited product stock: auto=%d status=%q soldOut=%v", unlimitedResp.AutoStockAvailable, unlimitedResp.StockStatus, unlimitedResp.IsSoldOut)
	}
	if len(unlimitedResp.SKUs) != 1 || unlimitedResp.SKUs[0].AutoStockAvailable != -1 || unlimitedResp.SKUs[0].IsSoldOut {
		t.Fatalf("unexpected unlimited sku stock: %+v", unlimitedResp.SKUs)
	}

	finiteProduct := &productdomain.Product{
		ID:               11,
		FulfillmentType:  constants.FulfillmentTypeXXChunManual,
		StockDisplayMode: constants.ProductStockDisplayExact,
		SKUs: []productdomain.ProductSKU{
			{
				ID:               102,
				SKUCode:          productdomain.DefaultSKUCode,
				IsActive:         true,
				ManualStockTotal: 15,
			},
		},
	}
	finiteResp, err := h.decoratePublicProduct(finiteProduct, nil)
	if err != nil {
		t.Fatalf("decoratePublicProduct finite failed: %v", err)
	}
	if finiteResp.FulfillmentType != constants.FulfillmentTypeAuto || finiteResp.AutoStockAvailable != 15 || finiteResp.IsSoldOut {
		t.Fatalf("unexpected finite product stock: ft=%q auto=%d soldOut=%v", finiteResp.FulfillmentType, finiteResp.AutoStockAvailable, finiteResp.IsSoldOut)
	}
	if len(finiteResp.SKUs) != 1 || finiteResp.SKUs[0].AutoStockAvailable != 15 || finiteResp.SKUs[0].IsSoldOut {
		t.Fatalf("unexpected finite sku stock: %+v", finiteResp.SKUs)
	}
}
