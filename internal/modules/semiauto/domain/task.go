package domain

import "time"

// Task 本地订单项与半自动上游订单的关联及自动履约任务表。
type Task struct {
	ID                   uint       `gorm:"primarykey" json:"id"`
	OrderID              uint       `gorm:"not null;index;uniqueIndex:idx_semiauto_order_item" json:"order_id"`
	ParentOrderID        *uint      `gorm:"index" json:"parent_order_id,omitempty"`
	OrderNo              string     `gorm:"type:varchar(64);index" json:"order_no"`
	OrderItemID          uint       `gorm:"not null;uniqueIndex:idx_semiauto_order_item" json:"order_item_id"`
	ProductID            uint       `gorm:"not null;index" json:"product_id"`
	SKUID                uint       `gorm:"not null;index" json:"sku_id"`
	ChannelType          string     `gorm:"type:varchar(40);not null;index" json:"channel_type"`
	ExternalOrderID      string     `gorm:"type:varchar(160);not null;index" json:"external_order_id"`
	ExternalOrderURL     string     `gorm:"type:varchar(500)" json:"external_order_url"`
	Status               string     `gorm:"type:varchar(40);not null;index" json:"status"`
	UpstreamState        string     `gorm:"type:varchar(60)" json:"upstream_state"`
	UpstreamStep         string     `gorm:"type:varchar(60)" json:"upstream_step"`
	AccountEmail         string     `gorm:"type:varchar(160)" json:"account_email,omitempty"`
	SessionSubmitted     bool       `gorm:"not null;default:false" json:"session_submitted"`
	SubmittedSessionHash string     `gorm:"type:varchar(64)" json:"-"`
	SessionSubmittedAt   *time.Time `json:"session_submitted_at,omitempty"`
	CanConfirmUpstream   bool       `gorm:"not null;default:false" json:"can_confirm_upstream"`
	UpstreamConfirmed    bool       `gorm:"not null;default:false" json:"upstream_confirmed"`
	LastNotice           string     `gorm:"type:text" json:"last_notice,omitempty"`
	LastError            string     `gorm:"type:text" json:"last_error,omitempty"`
	PollCount            int        `gorm:"not null;default:0" json:"poll_count"`
	LastPolledAt         *time.Time `json:"last_polled_at,omitempty"`
	NextPollAt           *time.Time `gorm:"index" json:"next_poll_at,omitempty"`
	BoundByAdminID       uint       `json:"bound_by_admin_id,omitempty"`
	CompletedAt          *time.Time `json:"completed_at,omitempty"`
	CreatedAt            time.Time  `json:"created_at"`
	UpdatedAt            time.Time  `json:"updated_at"`
}

func (Task) TableName() string {
	return "semiauto_tasks"
}
