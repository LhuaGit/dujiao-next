package domain

import (
	"time"

	"github.com/dujiao-next/internal/shared/money"
	"github.com/shopspring/decimal"
)

// ProductBinding 将本地商品绑定到接码渠道与具体服务码（支持手动国家 SKU 或通用动态两档位）。
type ProductBinding struct {
	ID                     uint             `gorm:"primarykey" json:"id"`
	ProductID              uint             `gorm:"uniqueIndex;not null" json:"product_id"`
	ProviderID             uint             `gorm:"index;not null" json:"provider_id"`
	ServiceCode            string           `gorm:"type:varchar(64);not null" json:"service_code"`
	PricingMode            string           `gorm:"type:varchar(32);not null;default:'manual'" json:"pricing_mode"`
	AutoSyncEnabled        bool             `gorm:"not null;default:false" json:"auto_sync_enabled"`
	SyncIntervalMinutes    int              `gorm:"not null;default:30" json:"sync_interval_minutes"`
	PriceMarkupPercent     *decimal.Decimal `gorm:"type:decimal(10,4)" json:"price_markup_percent,omitempty"` // 商品级加价百分比覆盖；为空时继承渠道加价百分比
	MinSellPrice           money.Amount     `gorm:"type:decimal(20,2);not null;default:0" json:"min_sell_price"`
	MinMarginPercent       decimal.Decimal  `gorm:"type:decimal(6,2);not null;default:0" json:"min_margin_percent"`
	MinSuccessRate         decimal.Decimal  `gorm:"type:decimal(6,2);not null;default:20" json:"min_success_rate"`
	MinStock               int              `gorm:"not null;default:500" json:"min_stock"`
	CooldownSeconds        int              `gorm:"not null;default:120" json:"cooldown_seconds"`       // 保守换号冷却时间（秒）
	TimeoutSeconds         int              `gorm:"not null;default:900" json:"timeout_seconds"`        // 单号最长等待时间（秒）
	MaxSwitches            int              `gorm:"not null;default:6" json:"max_switches"`             // 最大换号次数
	SwitchCountryThreshold int              `gorm:"not null;default:2" json:"switch_country_threshold"` // 同国家连续失败达到该次数后自动切换备用国家（0 表示不自动切国）
	MinPrice               string           `gorm:"type:varchar(32);not null;default:''" json:"min_price"`
	MaxPrice               string           `gorm:"type:varchar(32);not null;default:''" json:"max_price"`
	LastSyncedAt           *time.Time       `json:"last_synced_at,omitempty"`
	CreatedAt              time.Time        `gorm:"index" json:"created_at"`
	UpdatedAt              time.Time        `gorm:"index" json:"updated_at"`
	DeletedAt              *time.Time       `gorm:"index" json:"-"`

	Provider    *Provider    `gorm:"foreignKey:ProviderID" json:"provider,omitempty"`
	SKUBindings []SKUBinding `gorm:"foreignKey:ProductBindingID" json:"sku_bindings,omitempty"`
}

// TableName 指定商品接码绑定表名。
func (ProductBinding) TableName() string {
	return "sms_product_bindings"
}

// SKUBinding 将商品的单个 SKU 映射到接码渠道的一个国家或动态档位。
type SKUBinding struct {
	ID                  uint            `gorm:"primarykey" json:"id"`
	ProductBindingID    uint            `gorm:"index;not null" json:"product_binding_id"`
	ProductID           uint            `gorm:"index;not null" json:"product_id"`
	LocalSKUID          uint            `gorm:"column:local_sku_id;uniqueIndex;not null" json:"local_sku_id"`
	TierKey             string          `gorm:"type:varchar(32);not null;default:'';index" json:"tier_key"`
	CountryCode         string          `gorm:"type:varchar(32);not null;index" json:"country_code"`
	CountryName         string          `gorm:"type:varchar(120);not null;default:''" json:"country_name"`
	CountryNameZH       string          `gorm:"column:country_name_zh;type:varchar(120);not null;default:''" json:"country_name_zh"`
	UpstreamPrice       money.Amount    `gorm:"type:decimal(20,4);not null;default:0" json:"upstream_price"`
	UpstreamStock       int             `gorm:"not null;default:0" json:"upstream_stock"`
	DeliverabilityRate  decimal.Decimal `gorm:"type:decimal(6,2);not null;default:0" json:"deliverability_rate"`
	MaxUpstreamPrice    decimal.Decimal `gorm:"type:decimal(20,4);not null;default:0" json:"max_upstream_price"`
	BackupCountriesJSON string          `gorm:"column:backup_countries_json;type:text;not null;default:''" json:"backup_countries_json,omitempty"`
	ProviderIDs         string          `gorm:"column:provider_ids;type:varchar(255);not null;default:''" json:"provider_ids"`
	IsActive            bool            `gorm:"not null;default:true" json:"is_active"`
	LastSyncedAt        *time.Time      `json:"last_synced_at,omitempty"`
	CreatedAt           time.Time       `gorm:"index" json:"created_at"`
	UpdatedAt           time.Time       `gorm:"index" json:"updated_at"`
	DeletedAt           *time.Time      `gorm:"index" json:"-"`
}

// TableName 指定 SKU 国家映射表名。
func (SKUBinding) TableName() string {
	return "sms_sku_bindings"
}
