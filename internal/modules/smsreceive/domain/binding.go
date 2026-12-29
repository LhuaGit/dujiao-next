package domain

import (
	"time"

	"github.com/dujiao-next/internal/shared/money"
)

// ProductBinding 将本地商品绑定到接码渠道与具体服务码（模式 A：SKU 映射国家）。
type ProductBinding struct {
	ID              uint       `gorm:"primarykey" json:"id"`
	ProductID       uint       `gorm:"uniqueIndex;not null" json:"product_id"`
	ProviderID      uint       `gorm:"index;not null" json:"provider_id"`
	ServiceCode     string     `gorm:"type:varchar(64);not null" json:"service_code"`
	CooldownSeconds int        `gorm:"not null;default:120" json:"cooldown_seconds"` // 保守换号冷却时间（秒）
	TimeoutSeconds  int        `gorm:"not null;default:900" json:"timeout_seconds"`  // 单号最长等待时间（秒）
	MaxSwitches     int        `gorm:"not null;default:3" json:"max_switches"`       // 最大换号次数
	MinPrice        string     `gorm:"type:varchar(32);not null;default:''" json:"min_price"`
	MaxPrice        string     `gorm:"type:varchar(32);not null;default:''" json:"max_price"`
	CreatedAt       time.Time  `gorm:"index" json:"created_at"`
	UpdatedAt       time.Time  `gorm:"index" json:"updated_at"`
	DeletedAt       *time.Time `gorm:"index" json:"-"`

	Provider    *Provider    `gorm:"foreignKey:ProviderID" json:"provider,omitempty"`
	SKUBindings []SKUBinding `gorm:"foreignKey:ProductBindingID" json:"sku_bindings,omitempty"`
}

// TableName 指定商品接码绑定表名。
func (ProductBinding) TableName() string {
	return "sms_product_bindings"
}

// SKUBinding 将商品的单个 SKU 映射到接码渠道的一个国家（模式 A）。
type SKUBinding struct {
	ID               uint         `gorm:"primarykey" json:"id"`
	ProductBindingID uint         `gorm:"index;not null" json:"product_binding_id"`
	ProductID        uint         `gorm:"index;not null" json:"product_id"`
	LocalSKUID       uint         `gorm:"column:local_sku_id;uniqueIndex;not null" json:"local_sku_id"`
	CountryCode      string       `gorm:"type:varchar(32);not null;index" json:"country_code"`
	CountryName      string       `gorm:"type:varchar(120);not null;default:''" json:"country_name"`
	CountryNameZH    string       `gorm:"column:country_name_zh;type:varchar(120);not null;default:''" json:"country_name_zh"`
	UpstreamPrice    money.Amount `gorm:"type:decimal(20,4);not null;default:0" json:"upstream_price"`
	UpstreamStock    int          `gorm:"not null;default:0" json:"upstream_stock"`
	ProviderIDs      string       `gorm:"column:provider_ids;type:varchar(255);not null;default:''" json:"provider_ids"`
	IsActive         bool         `gorm:"not null;default:true" json:"is_active"`
	LastSyncedAt     *time.Time   `json:"last_synced_at,omitempty"`
	CreatedAt        time.Time    `gorm:"index" json:"created_at"`
	UpdatedAt        time.Time    `gorm:"index" json:"updated_at"`
	DeletedAt        *time.Time   `gorm:"index" json:"-"`
}

// TableName 指定 SKU 国家映射表名。
func (SKUBinding) TableName() string {
	return "sms_sku_bindings"
}
