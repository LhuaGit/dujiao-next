package contract

import (
	"time"

	"github.com/dujiao-next/internal/shared/jsonmap"
	"github.com/dujiao-next/internal/shared/money"
	"github.com/shopspring/decimal"
)

// ProviderListFilter 接码渠道列表筛选。
type ProviderListFilter struct {
	Page     int
	PageSize int
	Status   string
	Protocol string
}

// SessionListFilter 接码会话列表筛选。
type SessionListFilter struct {
	Page              int
	PageSize          int
	Status            string
	OrderNo           string
	Phone             string
	ProviderID        uint
	NeedsManualRefund *bool
}

// CountryOfferView 聚合上游国家列表与对应服务的价格/库存/成功率视图。
type CountryOfferView struct {
	CountryCode        string  `json:"country_code"`
	CountryName        string  `json:"country_name"`
	NameZH             string  `json:"name_zh"`
	Prefix             string  `json:"prefix,omitempty"`
	MinPrice           string  `json:"min_price"`
	TotalCount         int     `json:"total_count"`
	LocalPrice         string  `json:"local_price"`
	LocalCost          string  `json:"local_cost"`
	DeliverabilityRate float64 `json:"deliverability_rate,omitempty"`
	ValueScore         float64 `json:"value_score,omitempty"`
	ProviderIDs        string  `json:"provider_ids,omitempty"`
}

// SyncCountryInput 管理员勾选待同步到商品 SKU 的国家条目。
type SyncCountryInput struct {
	CountryCode   string           `json:"country_code"`
	CountryName   string           `json:"country_name"`
	CountryNameZH string           `json:"country_name_zh"`
	UpstreamPrice decimal.Decimal  `json:"upstream_price"`
	UpstreamStock int              `json:"upstream_stock"`
	ProviderIDs   string           `json:"provider_ids"`
	PriceOverride *decimal.Decimal `json:"price_override,omitempty"`
	IsActive      *bool            `json:"is_active,omitempty"`
}

// SyncedSKUResult 同步国家或动态档位到商品 SKU 后的回执。
type SyncedSKUResult struct {
	LocalSKUID         uint
	SKUCode            string
	TierKey            string
	CountryCode        string
	CountryName        string
	CountryNameZH      string
	LocalPrice         money.Amount
	LocalCost          money.Amount
	UpstreamPrice      money.Amount
	UpstreamStock      int
	DeliverabilityRate decimal.Decimal
	MaxUpstreamPrice   decimal.Decimal
	ProviderIDs        string
	IsActive           bool
}

// OrderSnapshot 接码服务消费的订单最小快照。
type OrderSnapshot struct {
	ID         uint
	ParentID   *uint
	OrderNo    string
	UserID     uint
	GuestEmail string
	Status     string
	PaidAt     *time.Time
	Items      []OrderItemSnapshot
	Children   []OrderSnapshot
}

// OrderItemSnapshot 订单项最小快照。
type OrderItemSnapshot struct {
	ID              uint
	ProductID       uint
	SKUID           uint
	Quantity        int
	FulfillmentType string
}

// FulfillmentWrite 写入或更新订单交付记录所需字段。
type FulfillmentWrite struct {
	Status       string
	Payload      string
	DeliveryData jsonmap.JSON
	DeliveredAt  *time.Time
}

// CatalogSKUUpsert 同步单个国家 SKU 时向商品目录仓储提交的结构。
type CatalogSKUUpsert struct {
	ExistingSKUID   uint
	SKUCode         string
	SpecValuesJSON  jsonmap.JSON
	PriceAmount     money.Amount
	CostPriceAmount money.Amount
	StockTotal      int
	IsActive        bool
	SortOrder       int
}

// SessionView 面向前台买家（会员/游客）的脱敏接码会话视图（不含上游成本与内部 handle）。
type SessionView struct {
	ID                     uint       `json:"id"`
	OrderNo                string     `json:"order_no"`
	ServiceCode            string     `json:"service_code"`
	CountryCode            string     `json:"country_code"`
	CountryName            string     `json:"country_name"`
	CountryNameZH          string     `json:"country_name_zh"`
	Status                 string     `json:"status"`
	PhoneNumber            string     `json:"phone_number"`
	Code                   string     `json:"code"`
	RawText                string     `json:"raw_text"`
	SwitchCount            int        `json:"switch_count"`
	MaxSwitches            int        `json:"max_switches"`
	RemainingSwitches      int        `json:"remaining_switches"`
	CooldownSeconds        int        `json:"cooldown_seconds"`
	SwitchAvailableAt      *time.Time `json:"switch_available_at,omitempty"`
	CooldownRemainingSec   int        `json:"cooldown_remaining_seconds"`
	CanSwitch              bool       `json:"can_switch"`
	CanCancel              bool       `json:"can_cancel"`
	NeedsManualRefund      bool       `json:"needs_manual_refund"`
	LastError              string     `json:"last_error,omitempty"`
	AcquiredAt             *time.Time `json:"acquired_at,omitempty"`
	ExpiresAt              *time.Time `json:"expires_at,omitempty"`
	RemainingExpireSeconds int        `json:"remaining_expire_seconds"`
	CompletedAt            *time.Time `json:"completed_at,omitempty"`
}
