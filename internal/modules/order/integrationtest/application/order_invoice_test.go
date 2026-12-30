package application_test

import (
	"errors"
	"fmt"
	"testing"
	"time"

	categorydomain "github.com/dujiao-next/internal/modules/catalog/category/domain"
	productdomain "github.com/dujiao-next/internal/modules/catalog/product/domain"
	productgormstore "github.com/dujiao-next/internal/modules/catalog/product/store/gormstore"
	coupondomain "github.com/dujiao-next/internal/modules/coupon/domain"
	coupongormstore "github.com/dujiao-next/internal/modules/coupon/infrastructure/gormstore"
	fulfillmentdomain "github.com/dujiao-next/internal/modules/fulfillment/domain"
	. "github.com/dujiao-next/internal/modules/order/application"
	orderdomain "github.com/dujiao-next/internal/modules/order/domain"
	ordergormstore "github.com/dujiao-next/internal/modules/order/infrastructure/gormstore"
	resellercontract "github.com/dujiao-next/internal/modules/reseller/contract"

	"github.com/dujiao-next/internal/constants"
	"github.com/dujiao-next/internal/shared/jsonmap"
	"github.com/dujiao-next/internal/shared/money"

	"github.com/glebarez/sqlite"
	"github.com/shopspring/decimal"
	"gorm.io/gorm"
)

func setupOrderInvoiceTestEnv(t *testing.T) (*gorm.DB, *OrderService, *ordergormstore.Store, uint, uint) {
	t.Helper()
	dsn := fmt.Sprintf("file:order_invoice_test_%d?mode=memory&cache=shared", time.Now().UnixNano())
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{})
	if err != nil {
		t.Fatalf("open sqlite failed: %v", err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatalf("get sql db failed: %v", err)
	}
	sqlDB.SetMaxOpenConns(1)

	if err := db.AutoMigrate(
		&categorydomain.Category{},
		&productdomain.Product{},
		&productdomain.ProductSKU{},
		&orderdomain.Order{},
		&orderdomain.OrderItem{},
		&orderdomain.OrderInvoiceRequest{},
		&fulfillmentdomain.Fulfillment{},
		&coupondomain.Coupon{},
		&coupondomain.CouponUsage{},
	); err != nil {
		t.Fatalf("auto migrate failed: %v", err)
	}

	cat := &categorydomain.Category{
		Slug:     "software-services",
		NameJSON: jsonmap.JSON{"zh-CN": "软件服务"},
	}
	if err := db.Create(cat).Error; err != nil {
		t.Fatalf("create category failed: %v", err)
	}

	invoiceProd := &productdomain.Product{
		CategoryID:       cat.ID,
		Slug:             "invoice-enabled-product",
		TitleJSON:        jsonmap.JSON{"zh-CN": "支持开票商品"},
		FulfillmentType:  constants.FulfillmentTypeAuto,
		PriceAmount:      money.FromDecimal(decimal.NewFromInt(200)),
		InvoiceSupported: true,
		InvoiceFeeRate:   money.FromDecimal(decimal.RequireFromString("6.00")),
		IsActive:         true,
	}
	noInvoiceProd := &productdomain.Product{
		CategoryID:       cat.ID,
		Slug:             "invoice-disabled-product",
		TitleJSON:        jsonmap.JSON{"zh-CN": "不支持开票商品"},
		FulfillmentType:  constants.FulfillmentTypeAuto,
		PriceAmount:      money.FromDecimal(decimal.NewFromInt(100)),
		InvoiceSupported: false,
		InvoiceFeeRate:   money.FromDecimal(decimal.Zero),
		IsActive:         true,
	}
	if err := db.Create([]*productdomain.Product{invoiceProd, noInvoiceProd}).Error; err != nil {
		t.Fatalf("create products failed: %v", err)
	}

	orderStore := ordergormstore.New(db, "test-invoice-guest-secret-with-32-bytes")
	svc := NewOrderService(OrderServiceOptions{
		OrderStore:       orderStore,
		ProductStore:     productgormstore.NewProductStore(db),
		ProductSKUStore:  productgormstore.NewSKUStore(db),
		CouponStore:      coupongormstore.New(db),
		CouponUsageStore: coupongormstore.NewUsageStore(db),
	})
	return db, svc, orderStore, invoiceProd.ID, noInvoiceProd.ID
}

func TestOrderInvoiceRequest_UserLifecycleAndValidation(t *testing.T) {
	db, svc, _, invoiceProdID, noInvoiceProdID := setupOrderInvoiceTestEnv(t)
	now := time.Now().UTC()
	paidAt := now.Add(-5 * time.Minute)
	tenant := resellercontract.TenantContext{}

	// 1. 未支付订单不可申请开票
	unpaidOrder := &orderdomain.Order{
		OrderNo:     "INV-UNPAID-001",
		UserID:      101,
		Status:      constants.OrderStatusPendingPayment,
		Currency:    "CNY",
		TotalAmount: money.FromDecimal(decimal.NewFromInt(200)),
		CreatedAt:   now,
		UpdatedAt:   now,
	}
	if err := db.Create(unpaidOrder).Error; err != nil {
		t.Fatalf("create unpaid order failed: %v", err)
	}
	if err := db.Create(&orderdomain.OrderItem{
		OrderID:          unpaidOrder.ID,
		ProductID:        invoiceProdID,
		TitleJSON:        jsonmap.JSON{"zh-CN": "支持开票商品"},
		Quantity:         1,
		UnitPrice:        money.FromDecimal(decimal.NewFromInt(200)),
		TotalPrice:       money.FromDecimal(decimal.NewFromInt(200)),
		FulfillmentType:  constants.FulfillmentTypeAuto,
		InvoiceSupported: true,
		InvoiceFeeRate:   money.FromDecimal(decimal.RequireFromString("6.00")),
	}).Error; err != nil {
		t.Fatalf("create unpaid order item failed: %v", err)
	}
	if _, _, err := svc.SubmitInvoiceRequestForUser(tenant, unpaidOrder.OrderNo, 101, SubmitOrderInvoiceInput{
		InvoiceType: constants.InvoiceTypeEnterprise,
		Title:       "上海测试科技有限公司",
		TaxNo:       "91310000MA1K3XYZ88",
	}); !errors.Is(err, ErrOrderInvoiceOrderUnpaid) {
		t.Fatalf("expected ErrOrderInvoiceOrderUnpaid, got %v", err)
	}

	// 2. 不支持开票的已支付订单不可申请开票
	ineligibleOrder := &orderdomain.Order{
		OrderNo:     "INV-NO-001",
		UserID:      101,
		Status:      constants.OrderStatusCompleted,
		Currency:    "CNY",
		TotalAmount: money.FromDecimal(decimal.NewFromInt(100)),
		PaidAt:      &paidAt,
		CreatedAt:   now,
		UpdatedAt:   now,
	}
	if err := db.Create(ineligibleOrder).Error; err != nil {
		t.Fatalf("create ineligible order failed: %v", err)
	}
	if err := db.Create(&orderdomain.OrderItem{
		OrderID:          ineligibleOrder.ID,
		ProductID:        noInvoiceProdID,
		TitleJSON:        jsonmap.JSON{"zh-CN": "不支持开票商品"},
		Quantity:         1,
		UnitPrice:        money.FromDecimal(decimal.NewFromInt(100)),
		TotalPrice:       money.FromDecimal(decimal.NewFromInt(100)),
		FulfillmentType:  constants.FulfillmentTypeAuto,
		InvoiceSupported: false,
	}).Error; err != nil {
		t.Fatalf("create ineligible order item failed: %v", err)
	}
	if _, _, err := svc.SubmitInvoiceRequestForUser(tenant, ineligibleOrder.OrderNo, 101, SubmitOrderInvoiceInput{
		InvoiceType: constants.InvoiceTypePersonal,
		Title:       "张三",
	}); !errors.Is(err, ErrOrderInvoiceNotEligible) {
		t.Fatalf("expected ErrOrderInvoiceNotEligible, got %v", err)
	}

	// 3. 已支付且支持开票的订单
	paidOrder := &orderdomain.Order{
		OrderNo:     "INV-PAID-001",
		UserID:      101,
		Status:      constants.OrderStatusPaid,
		Currency:    "CNY",
		TotalAmount: money.FromDecimal(decimal.NewFromInt(200)),
		PaidAt:      &paidAt,
		CreatedAt:   now,
		UpdatedAt:   now,
	}
	if err := db.Create(paidOrder).Error; err != nil {
		t.Fatalf("create paid order failed: %v", err)
	}
	if err := db.Create(&orderdomain.OrderItem{
		OrderID:          paidOrder.ID,
		ProductID:        invoiceProdID,
		TitleJSON:        jsonmap.JSON{"zh-CN": "支持开票商品"},
		Quantity:         1,
		UnitPrice:        money.FromDecimal(decimal.NewFromInt(200)),
		TotalPrice:       money.FromDecimal(decimal.NewFromInt(200)),
		FulfillmentType:  constants.FulfillmentTypeAuto,
		InvoiceSupported: true,
		InvoiceFeeRate:   money.FromDecimal(decimal.RequireFromString("6.00")),
	}).Error; err != nil {
		t.Fatalf("create paid order item failed: %v", err)
	}

	// 3a. 水平越权：其他用户不能提交
	if _, _, err := svc.SubmitInvoiceRequestForUser(tenant, paidOrder.OrderNo, 999, SubmitOrderInvoiceInput{
		InvoiceType: constants.InvoiceTypeEnterprise,
		Title:       "越权公司",
		TaxNo:       "91310000MA1K3XYZ88",
	}); !errors.Is(err, ErrOrderNotFound) {
		t.Fatalf("expected ErrOrderNotFound for wrong user, got %v", err)
	}

	// 3b. 企业发票缺少税号被拒绝
	if _, _, err := svc.SubmitInvoiceRequestForUser(tenant, paidOrder.OrderNo, 101, SubmitOrderInvoiceInput{
		InvoiceType: constants.InvoiceTypeEnterprise,
		Title:       "上海测试科技有限公司",
		TaxNo:       "",
	}); !errors.Is(err, ErrOrderInvoiceTaxNoRequired) {
		t.Fatalf("expected ErrOrderInvoiceTaxNoRequired, got %v", err)
	}

	// 3c. 正常提交企业开票申请并校验税费金额计算（200 * 6% = 12.00）
	_, created, err := svc.SubmitInvoiceRequestForUser(tenant, paidOrder.OrderNo, 101, SubmitOrderInvoiceInput{
		InvoiceType: constants.InvoiceTypeEnterprise,
		Title:       "上海测试科技有限公司",
		TaxNo:       "91310000ma1k3xyz88",
		Email:       "finance@example.com",
		Remark:      "请开具数电普票",
	})
	if err != nil {
		t.Fatalf("submit enterprise invoice failed: %v", err)
	}
	if created.Status != constants.InvoiceStatusPending {
		t.Fatalf("expected status pending, got %s", created.Status)
	}
	if created.TaxNo != "91310000MA1K3XYZ88" {
		t.Fatalf("expected uppercased tax_no, got %s", created.TaxNo)
	}
	if !created.FeeRate.Decimal.Equal(decimal.RequireFromString("6.00")) {
		t.Fatalf("expected fee_rate 6.00, got %s", created.FeeRate.String())
	}
	if !created.FeeAmount.Decimal.Equal(decimal.RequireFromString("12.00")) {
		t.Fatalf("expected fee_amount 12.00, got %s", created.FeeAmount.String())
	}

	// 3d. 管理员驳回后，买家可修改重新提交
	rejected, err := svc.UpdateInvoiceRequestForAdmin(paidOrder.ID, 1, AdminUpdateOrderInvoiceInput{
		Status:    constants.InvoiceStatusRejected,
		AdminNote: "税号有误请核对",
	})
	if err != nil {
		t.Fatalf("admin reject invoice failed: %v", err)
	}
	if rejected.Status != constants.InvoiceStatusRejected || rejected.AdminNote != "税号有误请核对" {
		t.Fatalf("unexpected rejected invoice: %+v", rejected)
	}

	_, resubmitted, err := svc.SubmitInvoiceRequestForUser(tenant, paidOrder.OrderNo, 101, SubmitOrderInvoiceInput{
		InvoiceType: constants.InvoiceTypeEnterprise,
		Title:       "上海测试科技有限公司（更正）",
		TaxNo:       "91310000MA1K999999",
		Email:       "finance@example.com",
	})
	if err != nil {
		t.Fatalf("resubmit invoice failed: %v", err)
	}
	if resubmitted.Status != constants.InvoiceStatusPending || resubmitted.AdminNote != "" {
		t.Fatalf("expected reset pending status and cleared admin note, got %+v", resubmitted)
	}

	// 3e. 管理员标记已开票后锁定，不允许买家再修改
	issued, err := svc.UpdateInvoiceRequestForAdmin(paidOrder.ID, 1, AdminUpdateOrderInvoiceInput{
		Status:     constants.InvoiceStatusIssued,
		InvoiceNo:  "26312000000123456789",
		InvoiceURL: "https://example.com/invoice.pdf",
		AdminNote:  "已发至邮箱",
	})
	if err != nil {
		t.Fatalf("admin issue invoice failed: %v", err)
	}
	if issued.Status != constants.InvoiceStatusIssued || issued.InvoiceNo != "26312000000123456789" {
		t.Fatalf("unexpected issued invoice: %+v", issued)
	}

	if _, _, err := svc.SubmitInvoiceRequestForUser(tenant, paidOrder.OrderNo, 101, SubmitOrderInvoiceInput{
		InvoiceType: constants.InvoiceTypePersonal,
		Title:       "尝试篡改抬头",
	}); !errors.Is(err, ErrOrderInvoiceLocked) {
		t.Fatalf("expected ErrOrderInvoiceLocked after issued, got %v", err)
	}
}

func TestOrderInvoiceRequest_GuestOrderAndLegacyFallback(t *testing.T) {
	_, svc, orderStore, invoiceProdID, _ := setupOrderInvoiceTestEnv(t)
	now := time.Now().UTC()
	paidAt := now.Add(-1 * time.Minute)
	tenant := resellercontract.TenantContext{}

	guestOrder := &orderdomain.Order{
		OrderNo:       "INV-GUEST-001",
		UserID:        0,
		GuestEmail:    "guest@example.com",
		GuestPassword: "secret-password",
		Status:        constants.OrderStatusCompleted,
		Currency:      "CNY",
		TotalAmount:   money.FromDecimal(decimal.NewFromInt(300)),
		PaidAt:        &paidAt,
		CreatedAt:     now,
		UpdatedAt:     now,
	}
	// 模拟存量订单：OrderItem 快照中 InvoiceSupported 为 false，通过商品配置回查生效
	if err := orderStore.Create(guestOrder, []orderdomain.OrderItem{{
		ProductID:        invoiceProdID,
		TitleJSON:        jsonmap.JSON{"zh-CN": "支持开票商品"},
		Quantity:         1,
		UnitPrice:        money.FromDecimal(decimal.NewFromInt(300)),
		TotalPrice:       money.FromDecimal(decimal.NewFromInt(300)),
		FulfillmentType:  constants.FulfillmentTypeAuto,
		InvoiceSupported: false,
	}}); err != nil {
		t.Fatalf("create guest order failed: %v", err)
	}

	// 错误密码应拒绝
	if _, _, err := svc.SubmitInvoiceRequestForGuest(tenant, guestOrder.OrderNo, "guest@example.com", "wrong-pass", SubmitOrderInvoiceInput{
		InvoiceType: constants.InvoiceTypePersonal,
		Title:       "李四",
	}); !errors.Is(err, ErrGuestOrderNotFound) {
		t.Fatalf("expected ErrGuestOrderNotFound for wrong password, got %v", err)
	}

	// 正确凭据可申请个人发票（无需税号，自动带入 guest_email）
	_, req, err := svc.SubmitInvoiceRequestForGuest(tenant, guestOrder.OrderNo, "guest@example.com", "secret-password", SubmitOrderInvoiceInput{
		InvoiceType: constants.InvoiceTypePersonal,
		Title:       "李四",
	})
	if err != nil {
		t.Fatalf("submit guest personal invoice failed: %v", err)
	}
	if req.Email != "guest@example.com" {
		t.Fatalf("expected fallback guest email, got %q", req.Email)
	}
	if !req.FeeAmount.Decimal.Equal(decimal.RequireFromString("18.00")) {
		t.Fatalf("expected fallback product fee_rate 6%% -> 18.00, got %s", req.FeeAmount.String())
	}
}
