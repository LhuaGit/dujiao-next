package gormstore

import (
	"errors"
	"strings"
	"time"

	"github.com/dujiao-next/internal/constants"
	smsreceivecontract "github.com/dujiao-next/internal/modules/smsreceive/contract"
	"github.com/dujiao-next/internal/shared/jsonmap"
	"github.com/dujiao-next/internal/shared/money"

	"github.com/shopspring/decimal"
	"gorm.io/gorm"
)

// CatalogSync 负责把勾选的国家批量同步为商品 SKU（模式 A）。
type CatalogSync struct {
	db *gorm.DB
}

var _ smsreceivecontract.CatalogSyncPort = (*CatalogSync)(nil)

type smsCatalogProductRecord struct {
	ID                  uint         `gorm:"primarykey"`
	FulfillmentType     string       `gorm:"column:fulfillment_type"`
	PriceAmount         money.Amount `gorm:"column:price_amount"`
	CostPriceAmount     money.Amount `gorm:"column:cost_price_amount"`
	ManualStockTotal    int          `gorm:"column:manual_stock_total"`
	MaxPurchaseQuantity int          `gorm:"column:max_purchase_quantity"`
	UpdatedAt           time.Time    `gorm:"column:updated_at"`
	DeletedAt           *time.Time   `gorm:"column:deleted_at"`
}

func (smsCatalogProductRecord) TableName() string { return "products" }

type smsCatalogSKURecord struct {
	ID                uint         `gorm:"primarykey"`
	ProductID         uint         `gorm:"column:product_id"`
	SKUCode           string       `gorm:"column:sku_code"`
	SpecValuesJSON    jsonmap.JSON `gorm:"column:spec_values_json;type:json"`
	PriceAmount       money.Amount `gorm:"column:price_amount"`
	CostPriceAmount   money.Amount `gorm:"column:cost_price_amount"`
	ManualStockTotal  int          `gorm:"column:manual_stock_total"`
	ManualStockLocked int          `gorm:"column:manual_stock_locked"`
	ManualStockSold   int          `gorm:"column:manual_stock_sold"`
	IsActive          bool         `gorm:"column:is_active"`
	SortOrder         int          `gorm:"column:sort_order"`
	CreatedAt         time.Time    `gorm:"column:created_at"`
	UpdatedAt         time.Time    `gorm:"column:updated_at"`
	DeletedAt         *time.Time   `gorm:"column:deleted_at"`
}

func (smsCatalogSKURecord) TableName() string { return "product_skus" }

func NewCatalogSync(db *gorm.DB) *CatalogSync {
	return &CatalogSync{db: db}
}

func (c *CatalogSync) EnsureProductExists(productID uint) (string, bool, error) {
	var product smsCatalogProductRecord
	err := c.db.Select("id", "fulfillment_type").
		Where("id = ? AND deleted_at IS NULL", productID).
		First(&product).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return "", false, nil
		}
		return "", false, err
	}
	return strings.TrimSpace(product.FulfillmentType), true, nil
}

func (c *CatalogSync) UpsertProductSKUsForSMS(productID uint, upserts []smsreceivecontract.CatalogSKUUpsert) (map[string]uint, error) {
	now := time.Now()
	skuIDByCode := make(map[string]uint, len(upserts))

	err := c.db.Transaction(func(tx *gorm.DB) error {
		keepIDs := make([]uint, 0, len(upserts))
		for _, item := range upserts {
			code := strings.ToUpper(strings.TrimSpace(item.SKUCode))
			if code == "" {
				continue
			}
			var existing smsCatalogSKURecord
			var findErr error
			if item.ExistingSKUID > 0 {
				findErr = tx.Where("id = ? AND product_id = ?", item.ExistingSKUID, productID).First(&existing).Error
			} else {
				findErr = tx.Where("product_id = ? AND sku_code = ?", productID, code).First(&existing).Error
			}

			if findErr != nil && !errors.Is(findErr, gorm.ErrRecordNotFound) {
				return findErr
			}
			if errors.Is(findErr, gorm.ErrRecordNotFound) {
				rec := smsCatalogSKURecord{
					ProductID:        productID,
					SKUCode:          code,
					SpecValuesJSON:   item.SpecValuesJSON,
					PriceAmount:      item.PriceAmount,
					CostPriceAmount:  item.CostPriceAmount,
					ManualStockTotal: item.StockTotal,
					IsActive:         item.IsActive,
					SortOrder:        item.SortOrder,
					CreatedAt:        now,
					UpdatedAt:        now,
				}
				if err := tx.Create(&rec).Error; err != nil {
					return err
				}
				skuIDByCode[code] = rec.ID
				keepIDs = append(keepIDs, rec.ID)
			} else {
				if err := tx.Model(&smsCatalogSKURecord{}).
					Where("id = ?", existing.ID).
					Updates(map[string]interface{}{
						"sku_code":           code,
						"spec_values_json":   item.SpecValuesJSON,
						"price_amount":       item.PriceAmount,
						"cost_price_amount":  item.CostPriceAmount,
						"manual_stock_total": item.StockTotal,
						"is_active":          item.IsActive,
						"sort_order":         item.SortOrder,
						"deleted_at":         nil,
						"updated_at":         now,
					}).Error; err != nil {
					return err
				}
				skuIDByCode[code] = existing.ID
				keepIDs = append(keepIDs, existing.ID)
			}
		}

		// 未在本次勾选中的旧 SKU（包括默认 DEFAULT SKU）标记停用，避免下单落到未映射国家的 SKU。
		deactivateQuery := tx.Model(&smsCatalogSKURecord{}).
			Where("product_id = ? AND deleted_at IS NULL", productID)
		if len(keepIDs) > 0 {
			deactivateQuery = deactivateQuery.Where("id NOT IN ?", keepIDs)
		}
		if err := deactivateQuery.Updates(map[string]interface{}{
			"is_active":  false,
			"updated_at": now,
		}).Error; err != nil {
			return err
		}

		// 汇总有效 SKU 的最低售价、最低成本价与总库存，并锁定商品为 sms 交付、单次限购 1。
		var activeSKUs []smsCatalogSKURecord
		if err := tx.Where("product_id = ? AND deleted_at IS NULL AND is_active = ?", productID, true).
			Find(&activeSKUs).Error; err != nil {
			return err
		}
		minPrice := decimal.Zero
		minCost := decimal.Zero
		totalStock := 0
		hasUnlimited := false
		for i, sku := range activeSKUs {
			if i == 0 || sku.PriceAmount.Decimal.LessThan(minPrice) {
				minPrice = sku.PriceAmount.Decimal
			}
			if i == 0 || sku.CostPriceAmount.Decimal.LessThan(minCost) {
				minCost = sku.CostPriceAmount.Decimal
			}
			if sku.ManualStockTotal == constants.ManualStockUnlimited {
				hasUnlimited = true
			} else if sku.ManualStockTotal > 0 {
				totalStock += sku.ManualStockTotal
			}
		}
		if hasUnlimited {
			totalStock = constants.ManualStockUnlimited
		}
		productUpdates := map[string]interface{}{
			"fulfillment_type":      constants.FulfillmentTypeSMS,
			"max_purchase_quantity": 1,
			"manual_stock_total":    totalStock,
			"updated_at":            now,
		}
		if minPrice.GreaterThan(decimal.Zero) {
			productUpdates["price_amount"] = money.FromDecimal(minPrice.Round(2))
		}
		if !minCost.IsNegative() {
			productUpdates["cost_price_amount"] = money.FromDecimal(minCost.Round(2))
		}
		return tx.Model(&smsCatalogProductRecord{}).
			Where("id = ? AND deleted_at IS NULL", productID).
			Updates(productUpdates).Error
	})
	if err != nil {
		return nil, err
	}
	return skuIDByCode, nil
}
