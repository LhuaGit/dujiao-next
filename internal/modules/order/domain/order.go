package domain

import (
	"time"

	"github.com/dujiao-next/internal/constants"
	fulfillmentdomain "github.com/dujiao-next/internal/modules/fulfillment/domain"
	"github.com/dujiao-next/internal/shared/money"
)

// Order 订单表
type Order struct {
	ID                      uint         `gorm:"primarykey" json:"id"`                                                             // 主键
	OrderNo                 string       `gorm:"uniqueIndex;not null" json:"order_no"`                                             // 订单编号
	ParentID                *uint        `gorm:"index;index:idx_orders_risk_pending,priority:4" json:"parent_id,omitempty"`        // 父订单ID
	UserID                  uint         `gorm:"index;not null;index:idx_orders_risk_pending,priority:2" json:"user_id,omitempty"` // 用户ID（游客订单为 0）
	GuestEmail              string       `gorm:"index" json:"guest_email,omitempty"`                                               // 游客邮箱
	GuestPassword           string       `gorm:"type:varchar(200)" json:"-"`                                                       // 游客订单密码
	GuestLocale             string       `gorm:"type:varchar(20)" json:"guest_locale,omitempty"`                                   // 游客语言
	Status                  string       `gorm:"index;not null;index:idx_orders_risk_pending,priority:3" json:"status"`            // 订单状态
	Currency                string       `gorm:"not null" json:"currency"`                                                         // 币种
	OriginalAmount          money.Amount `gorm:"type:decimal(20,2);not null;default:0" json:"original_amount"`                     // 原始金额
	DiscountAmount          money.Amount `gorm:"type:decimal(20,2);not null;default:0" json:"discount_amount"`                     // 优惠金额
	MemberDiscountAmount    money.Amount `gorm:"type:decimal(20,2);not null;default:0" json:"member_discount_amount"`              // 会员优惠金额
	PromotionDiscountAmount money.Amount `gorm:"type:decimal(20,2);not null;default:0" json:"promotion_discount_amount"`           // 活动价优惠金额
	WholesaleDiscountAmount money.Amount `gorm:"type:decimal(20,2);not null;default:0" json:"wholesale_discount_amount"`           // 批发价优惠金额
	TotalAmount             money.Amount `gorm:"type:decimal(20,2);not null;default:0" json:"total_amount"`                        // 实付金额
	WalletPaidAmount        money.Amount `gorm:"type:decimal(20,2);not null;default:0" json:"wallet_paid_amount"`                  // 钱包支付金额
	OnlinePaidAmount        money.Amount `gorm:"type:decimal(20,2);not null;default:0" json:"online_paid_amount"`                  // 在线支付金额
	RefundedAmount          money.Amount `gorm:"type:decimal(20,2);not null;default:0" json:"refunded_amount"`                     // 已退款金额（退回钱包）
	MemberLevelID           *uint        `gorm:"index" json:"member_level_id,omitempty"`                                           // 下单时等级快照
	CouponID                *uint        `gorm:"index" json:"coupon_id,omitempty"`                                                 // 优惠券ID
	PromotionID             *uint        `gorm:"index" json:"promotion_id,omitempty"`                                              // 活动价ID（单品订单）
	AffiliateProfileID      *uint        `gorm:"index" json:"affiliate_profile_id,omitempty"`                                      // 推广返利关联用户ID快照
	AffiliateCode           string       `gorm:"type:varchar(32);index" json:"affiliate_code,omitempty"`                           // 推广返利联盟ID快照
	ResellerID              *uint        `gorm:"index" json:"reseller_id,omitempty"`                                               // 分销商ID，主站订单为 NULL
	ResellerDomain          string       `gorm:"type:varchar(255);index" json:"reseller_domain,omitempty"`                         // 下单分销域名快照
	ResellerProfitAmount    money.Amount `gorm:"type:decimal(20,2);not null;default:0" json:"reseller_profit_amount"`              // 分销差价快照
	ClientIP                string       `gorm:"type:varchar(64)" json:"client_ip,omitempty"`                                      // 下单客户端IP
	RiskIP                  string       `gorm:"type:varchar(80);index;index:idx_orders_risk_pending,priority:1" json:"-"`         // 规范化风控IP（IPv6按/64）
	ExpiresAt               *time.Time   `gorm:"index" json:"expires_at"`                                                          // 过期时间
	PaidAt                  *time.Time   `gorm:"index" json:"paid_at"`                                                             // 支付时间
	CanceledAt              *time.Time   `gorm:"index" json:"canceled_at"`                                                         // 取消时间
	CreatedAt               time.Time    `gorm:"index" json:"created_at"`                                                          // 创建时间
	UpdatedAt               time.Time    `gorm:"index" json:"updated_at"`                                                          // 更新时间
	DeletedAt               *time.Time   `gorm:"index;index:idx_orders_risk_pending,priority:5" json:"-"`                          // 软删除时间

	Items []OrderItem `gorm:"foreignKey:OrderID" json:"items,omitempty"` // 订单项
	// 关联
	Fulfillment *fulfillmentdomain.Fulfillment `gorm:"foreignKey:OrderID" json:"fulfillment,omitempty"` // 交付记录
	Children    []Order                        `gorm:"foreignKey:ParentID" json:"children,omitempty"`   // 子订单
}

// TableName 指定表名
func (Order) TableName() string {
	return "orders"
}

// StripCostPrice 清除订单项中的成本价信息，避免前台用户看到成本价。
func (o *Order) StripCostPrice() {
	for i := range o.Items {
		o.Items[i].CostPrice = money.Amount{}
	}
	for i := range o.Children {
		o.Children[i].StripCostPrice()
	}
}

// MaskUpstreamFulfillmentType 将订单及子订单中的内部上游交付类型脱敏（upstream → manual，半自动直充 → auto），
// 避免前台用户感知到上游对接渠道的存在。
func (o *Order) MaskUpstreamFulfillmentType() {
	for i := range o.Items {
		o.Items[i].FulfillmentType = constants.MaskPublicFulfillmentType(o.Items[i].FulfillmentType)
	}
	if o.Fulfillment != nil {
		o.Fulfillment.Type = constants.MaskPublicFulfillmentType(o.Fulfillment.Type)
	}
	for i := range o.Children {
		o.Children[i].MaskUpstreamFulfillmentType()
	}
}

// TruncateFulfillmentPayload 截断订单及子订单中超长的交付内容，防止前端渲染崩溃。
func (o *Order) TruncateFulfillmentPayload() {
	if o.Fulfillment != nil {
		o.Fulfillment.TruncatePayload(fulfillmentdomain.PayloadMaxPreviewLines)
	}
	for i := range o.Children {
		o.Children[i].TruncateFulfillmentPayload()
	}
}

// OrderInvoiceRequest 订单开票申请表
type OrderInvoiceRequest struct {
	ID          uint         `gorm:"primarykey" json:"id"`                                               // 主键
	OrderID     uint         `gorm:"not null;uniqueIndex" json:"order_id"`                               // 关联订单ID（每笔订单一条申请）
	OrderNo     string       `gorm:"type:varchar(64);not null;index" json:"order_no"`                    // 关联订单号
	UserID      uint         `gorm:"not null;default:0;index" json:"user_id,omitempty"`                  // 用户ID（游客为0）
	InvoiceType string       `gorm:"type:varchar(20);not null;default:'enterprise'" json:"invoice_type"` // 发票类型（enterprise/personal）
	Title       string       `gorm:"type:varchar(200);not null" json:"title"`                            // 发票抬头
	TaxNo       string       `gorm:"type:varchar(64)" json:"tax_no"`                                     // 纳税人识别号/税号（企业必填）
	Email       string       `gorm:"type:varchar(160)" json:"email"`                                     // 接收邮箱
	Remark      string       `gorm:"type:varchar(500)" json:"remark"`                                    // 买家备注
	FeeRate     money.Amount `gorm:"type:decimal(6,2);not null;default:0" json:"fee_rate"`               // 开票费率（%）
	OrderAmount money.Amount `gorm:"type:decimal(20,2);not null;default:0" json:"order_amount"`          // 开票基准金额
	FeeAmount   money.Amount `gorm:"type:decimal(20,2);not null;default:0" json:"fee_amount"`            // 开票税费金额
	Currency    string       `gorm:"type:varchar(16);not null;default:'CNY'" json:"currency"`            // 币种
	Status      string       `gorm:"type:varchar(20);not null;default:'pending';index" json:"status"`    // 状态（pending/issued/rejected）
	InvoiceNo   string       `gorm:"type:varchar(128)" json:"invoice_no"`                                // 发票号码
	InvoiceURL  string       `gorm:"type:varchar(500)" json:"invoice_url"`                               // 电子发票下载链接
	AdminNote   string       `gorm:"type:varchar(500)" json:"admin_note"`                                // 管理员处理/驳回备注
	ProcessedBy uint         `gorm:"not null;default:0" json:"processed_by,omitempty"`                   // 处理管理员ID
	ProcessedAt *time.Time   `json:"processed_at,omitempty"`                                             // 处理时间
	CreatedAt   time.Time    `gorm:"index" json:"created_at"`                                            // 创建时间
	UpdatedAt   time.Time    `json:"updated_at"`                                                         // 更新时间
}

// TableName 指定表名
func (OrderInvoiceRequest) TableName() string {
	return "order_invoice_requests"
}
