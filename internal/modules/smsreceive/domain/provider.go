package domain

import (
	"time"

	"github.com/shopspring/decimal"
)

// Provider 表示一个自动接码上游渠道配置。
type Provider struct {
	ID                 uint            `gorm:"primarykey" json:"id"`
	Name               string          `gorm:"type:varchar(100);not null" json:"name"`
	Preset             string          `gorm:"type:varchar(32);not null;default:'custom'" json:"preset"`
	Protocol           string          `gorm:"type:varchar(32);not null;default:'sms_activate'" json:"protocol"`
	BaseURL            string          `gorm:"column:base_url;type:varchar(500);not null" json:"base_url"`
	APIKey             string          `gorm:"column:api_key;type:varchar(512);not null" json:"-"` // AES-256 加密存储
	Status             string          `gorm:"type:varchar(20);not null;default:'active';index" json:"status"`
	ExchangeRate       decimal.Decimal `gorm:"type:decimal(16,6);not null;default:1" json:"exchange_rate"`
	PriceMarkupPercent decimal.Decimal `gorm:"type:decimal(10,4);not null;default:0" json:"price_markup_percent"`
	PriceRoundingMode  string          `gorm:"type:varchar(20);not null;default:'none'" json:"price_rounding_mode"`
	LastBalance        string          `gorm:"type:varchar(64);not null;default:''" json:"last_balance"`
	LastCheckedAt      *time.Time      `json:"last_checked_at,omitempty"`
	LastCheckOK        bool            `gorm:"column:last_check_ok;not null;default:false" json:"last_check_ok"`
	CreatedAt          time.Time       `gorm:"index" json:"created_at"`
	UpdatedAt          time.Time       `gorm:"index" json:"updated_at"`
	DeletedAt          *time.Time      `gorm:"index" json:"-"`
}

// TableName 指定接码渠道表名。
func (Provider) TableName() string {
	return "sms_providers"
}
