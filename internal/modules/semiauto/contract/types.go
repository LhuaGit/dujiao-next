package contract

import (
	"time"

	"github.com/dujiao-next/internal/shared/jsonmap"
)

// UpsertChannelInput 更新半自动直充渠道配置参数。
type UpsertChannelInput struct {
	Name                string
	BaseURL             string
	Cookie              *string // nil 或空串且 ClearCookie=false 时保留已有加密 Cookie
	ClearCookie         bool
	UserAgent           string
	Status              string
	AutoDeliverOnVerify *bool
}

// ChannelTestResult 渠道 Cookie 连通性测试结果。
type ChannelTestResult struct {
	OK        bool      `json:"ok"`
	Account   string    `json:"account,omitempty"`
	MemberID  string    `json:"member_id,omitempty"`
	Message   string    `json:"message,omitempty"`
	CheckedAt time.Time `json:"checked_at"`
}

// BindOrderTaskInput 管理员为本地订单关联上游订单输入。
type BindOrderTaskInput struct {
	OrderID          uint
	OrderItemID      uint
	ExternalOrderRef string
	AdminID          uint
}

// OrderItemSnapshot 只读订单项快照（含买家已提交的 ChatGPT Session 凭证）。
type OrderItemSnapshot struct {
	ID                  uint
	ProductID           uint
	SKUID               uint
	Quantity            int
	FulfillmentType     string
	ChatGPTSessionRaw   string
	ChatGPTSessionEmail string
}

// OrderSnapshot 只读订单快照。
type OrderSnapshot struct {
	ID         uint
	ParentID   *uint
	OrderNo    string
	UserID     uint
	GuestEmail string
	Status     string
	Delivered  bool
	PaidAt     *time.Time
	Items      []OrderItemSnapshot
	Children   []OrderSnapshot
}

// FulfillmentWrite 自动回写本地订单交付记录的数据载荷。
type FulfillmentWrite struct {
	Type         string
	Payload      string
	DeliveryData jsonmap.JSON
	DeliveredAt  *time.Time
}
