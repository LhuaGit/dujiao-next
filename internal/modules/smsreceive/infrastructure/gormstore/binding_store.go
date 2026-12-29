package gormstore

import (
	"errors"
	"time"

	smsreceivecontract "github.com/dujiao-next/internal/modules/smsreceive/contract"
	smsreceivedomain "github.com/dujiao-next/internal/modules/smsreceive/domain"

	"gorm.io/gorm"
)

type BindingStore struct {
	db *gorm.DB
}

var _ smsreceivecontract.BindingStore = (*BindingStore)(nil)

func NewBindingStore(db *gorm.DB) *BindingStore {
	return &BindingStore{db: db}
}

func (s *BindingStore) GetProductBinding(productID uint) (*smsreceivedomain.ProductBinding, error) {
	var binding smsreceivedomain.ProductBinding
	err := s.db.Preload("Provider", "deleted_at IS NULL").
		Preload("SKUBindings", func(db *gorm.DB) *gorm.DB {
			return db.Where("deleted_at IS NULL").Order("id ASC")
		}).
		Where("product_id = ? AND deleted_at IS NULL", productID).
		First(&binding).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, nil
		}
		return nil, err
	}
	return &binding, nil
}

func (s *BindingStore) ListAutoSyncProductBindings() ([]smsreceivedomain.ProductBinding, error) {
	var list []smsreceivedomain.ProductBinding
	err := s.db.Preload("Provider", "deleted_at IS NULL").
		Where("deleted_at IS NULL AND auto_sync_enabled = ? AND pricing_mode = ?", true, "dynamic_tiers").
		Order("id ASC").
		Find(&list).Error
	return list, err
}

func (s *BindingStore) UpsertProductBinding(binding *smsreceivedomain.ProductBinding) error {
	now := time.Now()
	return s.db.Transaction(func(tx *gorm.DB) error {
		var existing smsreceivedomain.ProductBinding
		err := tx.Where("product_id = ?", binding.ProductID).First(&existing).Error
		if err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				binding.CreatedAt = now
				binding.UpdatedAt = now
				return tx.Create(binding).Error
			}
			return err
		}
		binding.ID = existing.ID
		binding.CreatedAt = existing.CreatedAt
		binding.UpdatedAt = now
		binding.DeletedAt = nil
		return tx.Model(&smsreceivedomain.ProductBinding{}).
			Where("id = ?", existing.ID).
			Updates(map[string]interface{}{
				"provider_id":              binding.ProviderID,
				"service_code":             binding.ServiceCode,
				"pricing_mode":             binding.PricingMode,
				"auto_sync_enabled":        binding.AutoSyncEnabled,
				"sync_interval_minutes":    binding.SyncIntervalMinutes,
				"price_markup_percent":     binding.PriceMarkupPercent,
				"min_sell_price":           binding.MinSellPrice,
				"min_margin_percent":       binding.MinMarginPercent,
				"min_success_rate":         binding.MinSuccessRate,
				"min_stock":                binding.MinStock,
				"cooldown_seconds":         binding.CooldownSeconds,
				"timeout_seconds":          binding.TimeoutSeconds,
				"max_switches":             binding.MaxSwitches,
				"switch_country_threshold": binding.SwitchCountryThreshold,
				"min_price":                binding.MinPrice,
				"max_price":                binding.MaxPrice,
				"deleted_at":               nil,
				"updated_at":               now,
			}).Error
	})
}

func (s *BindingStore) UpdateProductBindingLastSynced(id uint, syncedAt time.Time) error {
	return s.db.Model(&smsreceivedomain.ProductBinding{}).
		Where("id = ? AND deleted_at IS NULL", id).
		Updates(map[string]interface{}{
			"last_synced_at": &syncedAt,
			"updated_at":     syncedAt,
		}).Error
}

func (s *BindingStore) CountProductBindingsByProvider(providerID uint) (int64, error) {
	var count int64
	err := s.db.Model(&smsreceivedomain.ProductBinding{}).
		Where("provider_id = ? AND deleted_at IS NULL", providerID).
		Count(&count).Error
	return count, err
}

func (s *BindingStore) ListSKUBindingsByProduct(productID uint) ([]smsreceivedomain.SKUBinding, error) {
	var list []smsreceivedomain.SKUBinding
	err := s.db.Where("product_id = ? AND deleted_at IS NULL", productID).
		Order("id ASC").
		Find(&list).Error
	return list, err
}

func (s *BindingStore) GetSKUBindingByLocalSKU(localSKUID uint) (*smsreceivedomain.SKUBinding, error) {
	var binding smsreceivedomain.SKUBinding
	err := s.db.Where("local_sku_id = ? AND deleted_at IS NULL", localSKUID).First(&binding).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, nil
		}
		return nil, err
	}
	return &binding, nil
}

func (s *BindingStore) UpsertSKUBindings(bindings []smsreceivedomain.SKUBinding) error {
	if len(bindings) == 0 {
		return nil
	}
	now := time.Now()
	return s.db.Transaction(func(tx *gorm.DB) error {
		for i := range bindings {
			item := &bindings[i]
			var existing smsreceivedomain.SKUBinding
			err := tx.Where("local_sku_id = ?", item.LocalSKUID).First(&existing).Error
			if err != nil {
				if errors.Is(err, gorm.ErrRecordNotFound) {
					item.CreatedAt = now
					item.UpdatedAt = now
					if err := tx.Create(item).Error; err != nil {
						return err
					}
					continue
				}
				return err
			}
			item.ID = existing.ID
			item.CreatedAt = existing.CreatedAt
			item.UpdatedAt = now
			if err := tx.Model(&smsreceivedomain.SKUBinding{}).
				Where("id = ?", existing.ID).
				Updates(map[string]interface{}{
					"product_binding_id":    item.ProductBindingID,
					"product_id":            item.ProductID,
					"tier_key":              item.TierKey,
					"country_code":          item.CountryCode,
					"country_name":          item.CountryName,
					"country_name_zh":       item.CountryNameZH,
					"upstream_price":        item.UpstreamPrice,
					"upstream_stock":        item.UpstreamStock,
					"deliverability_rate":   item.DeliverabilityRate,
					"max_upstream_price":    item.MaxUpstreamPrice,
					"backup_countries_json": item.BackupCountriesJSON,
					"provider_ids":          item.ProviderIDs,
					"is_active":             item.IsActive,
					"last_synced_at":        item.LastSyncedAt,
					"deleted_at":            nil,
					"updated_at":            now,
				}).Error; err != nil {
				return err
			}
		}
		return nil
	})
}

func (s *BindingStore) DeactivateMissingSKUBindings(productBindingID uint, keepLocalSKUIDs []uint) error {
	now := time.Now()
	query := s.db.Model(&smsreceivedomain.SKUBinding{}).
		Where("product_binding_id = ? AND deleted_at IS NULL", productBindingID)
	if len(keepLocalSKUIDs) > 0 {
		query = query.Where("local_sku_id NOT IN ?", keepLocalSKUIDs)
	}
	return query.Updates(map[string]interface{}{
		"is_active":  false,
		"updated_at": now,
	}).Error
}
