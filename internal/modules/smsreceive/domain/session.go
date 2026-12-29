package domain

import (
	"time"

	"github.com/dujiao-next/internal/shared/money"
)

// Session 表示一笔订单项对应的自动接码会话。
type Session struct {
	ID                uint         `gorm:"primarykey" json:"id"`
	OrderID           uint         `gorm:"uniqueIndex;not null" json:"order_id"`
	OrderNo           string       `gorm:"type:varchar(64);index;not null" json:"order_no"`
	ProductID         uint         `gorm:"index;not null" json:"product_id"`
	SKUID             uint         `gorm:"column:sku_id;index;not null" json:"sku_id"`
	ProviderID        uint         `gorm:"index;not null" json:"provider_id"`
	ServiceCode       string       `gorm:"type:varchar(64);not null" json:"service_code"`
	CountryCode       string       `gorm:"type:varchar(32);not null" json:"country_code"`
	CountryName       string       `gorm:"type:varchar(120);not null;default:''" json:"country_name"`
	CountryNameZH     string       `gorm:"column:country_name_zh;type:varchar(120);not null;default:''" json:"country_name_zh"`
	Status            string       `gorm:"type:varchar(24);not null;default:'pending';index" json:"status"`
	CurrentHandle     string       `gorm:"type:varchar(128);not null;default:''" json:"current_handle,omitempty"`
	CurrentPhone      string       `gorm:"type:varchar(40);not null;default:'';index" json:"current_phone"`
	Code              string       `gorm:"type:varchar(64);not null;default:''" json:"code"`
	RawText           string       `gorm:"type:text" json:"raw_text"`
	UpstreamCost      money.Amount `gorm:"type:decimal(20,4);not null;default:0" json:"upstream_cost"`
	SwitchCount       int          `gorm:"not null;default:0" json:"switch_count"`
	MaxSwitches       int          `gorm:"not null;default:3" json:"max_switches"`
	CooldownSeconds   int          `gorm:"not null;default:120" json:"cooldown_seconds"`
	TimeoutSeconds    int          `gorm:"not null;default:900" json:"timeout_seconds"`
	NeedsManualRefund bool         `gorm:"not null;default:false;index" json:"needs_manual_refund"`
	LastError         string       `gorm:"type:text" json:"last_error,omitempty"`
	AcquiredAt        *time.Time   `json:"acquired_at,omitempty"`
	LastPolledAt      *time.Time   `json:"last_polled_at,omitempty"`
	ExpiresAt         *time.Time   `gorm:"index" json:"expires_at,omitempty"`
	CompletedAt       *time.Time   `json:"completed_at,omitempty"`
	CreatedAt         time.Time    `gorm:"index" json:"created_at"`
	UpdatedAt         time.Time    `gorm:"index" json:"updated_at"`
	DeletedAt         *time.Time   `gorm:"index" json:"-"`

	Provider *Provider `gorm:"foreignKey:ProviderID" json:"provider,omitempty"`
	Attempts []Attempt `gorm:"foreignKey:SessionID" json:"attempts,omitempty"`
}

// TableName 指定接码会话表名。
func (Session) TableName() string {
	return "sms_sessions"
}

// Attempt 记录单次取号或换号的上游激活轨迹，便于后台审计与成本核对。
type Attempt struct {
	ID            uint         `gorm:"primarykey" json:"id"`
	SessionID     uint         `gorm:"index;not null" json:"session_id"`
	Sequence      int          `gorm:"not null;default:1" json:"sequence"`
	RemoteHandle  string       `gorm:"type:varchar(128);not null;default:''" json:"remote_handle"`
	PhoneNumber   string       `gorm:"type:varchar(40);not null;default:''" json:"phone_number"`
	CountryCode   string       `gorm:"type:varchar(32);not null;default:''" json:"country_code"`
	UpstreamPrice money.Amount `gorm:"type:decimal(20,4);not null;default:0" json:"upstream_price"`
	Status        string       `gorm:"type:varchar(24);not null;default:'active'" json:"status"`
	Code          string       `gorm:"type:varchar(64);not null;default:''" json:"code"`
	RawText       string       `gorm:"type:text" json:"raw_text"`
	ErrorMessage  string       `gorm:"type:text" json:"error_message,omitempty"`
	AcquiredAt    time.Time    `json:"acquired_at"`
	ClosedAt      *time.Time   `json:"closed_at,omitempty"`
	CreatedAt     time.Time    `gorm:"index" json:"created_at"`
	UpdatedAt     time.Time    `gorm:"index" json:"updated_at"`
}

// TableName 指定接码取号流水表名。
func (Attempt) TableName() string {
	return "sms_session_attempts"
}
