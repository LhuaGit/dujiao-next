package application_test

import (
	"encoding/base64"
	"encoding/json"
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

func buildChatGPTTestSessionJSON(t *testing.T, email, plan string, exp time.Time) string {
	t.Helper()
	headerJSON, err := json.Marshal(map[string]string{"alg": "RS256", "typ": "JWT"})
	if err != nil {
		t.Fatal(err)
	}
	payloadJSON, err := json.Marshal(map[string]interface{}{
		"https://api.openai.com/auth": map[string]interface{}{
			"chatgpt_plan_type":  plan,
			"chatgpt_account_id": "acct-" + plan,
			"chatgpt_user_id":    "user-" + plan,
		},
		"https://api.openai.com/profile": map[string]interface{}{
			"email": email,
		},
		"exp": exp.Unix(),
	})
	if err != nil {
		t.Fatal(err)
	}
	token := base64.RawURLEncoding.EncodeToString(headerJSON) + "." +
		base64.RawURLEncoding.EncodeToString(payloadJSON) + ".sig"
	raw, err := json.Marshal(map[string]interface{}{
		"user":        map[string]interface{}{"id": "user-" + plan, "email": email},
		"expires":     exp.Add(time.Hour).Format(time.RFC3339),
		"accessToken": token,
	})
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

func setupChatGPTSessionTestEnv(t *testing.T) (*gorm.DB, *OrderService, uint, uint) {
	t.Helper()
	dsn := fmt.Sprintf("file:order_service_chatgpt_session_%d?mode=memory&cache=shared", time.Now().UnixNano())
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{})
	if err != nil {
		t.Fatalf("open sqlite failed: %v", err)
	}
	// 强制单写连接，确保任何事务内误触全局 DB 的 bug 立刻暴露。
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
		&fulfillmentdomain.Fulfillment{},
		&coupondomain.Coupon{},
		&coupondomain.CouponUsage{},
	); err != nil {
		t.Fatalf("auto migrate failed: %v", err)
	}

	gptCat := &categorydomain.Category{
		Slug:     "chatgpt-series",
		NameJSON: jsonmap.JSON{"zh-CN": "ChatGPT 系列", "en-US": "ChatGPT Series"},
	}
	otherCat := &categorydomain.Category{
		Slug:     "other-tools",
		NameJSON: jsonmap.JSON{"zh-CN": "其他工具", "en-US": "Other Tools"},
	}
	if err := db.Create([]*categorydomain.Category{gptCat, otherCat}).Error; err != nil {
		t.Fatalf("create categories failed: %v", err)
	}

	gptProd := &productdomain.Product{
		CategoryID:      gptCat.ID,
		Slug:            "chatgpt-plus-manual",
		TitleJSON:       jsonmap.JSON{"zh-CN": "ChatGPT Plus 人工直充"},
		FulfillmentType: constants.FulfillmentTypeManual,
		PriceAmount:     money.FromDecimal(decimal.NewFromInt(120)),
		IsActive:        true,
	}
	otherProd := &productdomain.Product{
		CategoryID:      otherCat.ID,
		Slug:            "generic-manual",
		TitleJSON:       jsonmap.JSON{"zh-CN": "普通人工商品"},
		FulfillmentType: constants.FulfillmentTypeManual,
		PriceAmount:     money.FromDecimal(decimal.NewFromInt(50)),
		IsActive:        true,
	}
	if err := db.Create([]*productdomain.Product{gptProd, otherProd}).Error; err != nil {
		t.Fatalf("create products failed: %v", err)
	}

	svc := NewOrderService(OrderServiceOptions{
		OrderStore:       ordergormstore.New(db, "test-guest-credential-secret-with-32-bytes"),
		ProductStore:     productgormstore.NewProductStore(db),
		ProductSKUStore:  productgormstore.NewSKUStore(db),
		CouponStore:      coupongormstore.New(db),
		CouponUsageStore: coupongormstore.NewUsageStore(db),
	})
	return db, svc, gptProd.ID, otherProd.ID
}

func TestSubmitChatGPTSessionForUser_QueuesParentAndChildAndLocksAfterDelivery(t *testing.T) {
	db, svc, gptProdID, otherProdID := setupChatGPTSessionTestEnv(t)
	now := time.Now().UTC()
	paidAt := now.Add(-2 * time.Minute)
	tenant := resellercontract.TenantContext{}

	parent := &orderdomain.Order{
		OrderNo:          "GPT-PARENT-001",
		UserID:           42,
		Status:           constants.OrderStatusPaid,
		Currency:         "CNY",
		OriginalAmount:   money.FromDecimal(decimal.NewFromInt(120)),
		DiscountAmount:   money.FromDecimal(decimal.Zero),
		TotalAmount:      money.FromDecimal(decimal.NewFromInt(120)),
		WalletPaidAmount: money.FromDecimal(decimal.Zero),
		OnlinePaidAmount: money.FromDecimal(decimal.NewFromInt(120)),
		RefundedAmount:   money.FromDecimal(decimal.Zero),
		PaidAt:           &paidAt,
		CreatedAt:        now,
		UpdatedAt:        now,
	}
	if err := db.Create(parent).Error; err != nil {
		t.Fatalf("create parent failed: %v", err)
	}

	child := &orderdomain.Order{
		OrderNo:          "GPT-CHILD-001",
		ParentID:         &parent.ID,
		UserID:           42,
		Status:           constants.OrderStatusPaid,
		Currency:         "CNY",
		OriginalAmount:   money.FromDecimal(decimal.NewFromInt(120)),
		DiscountAmount:   money.FromDecimal(decimal.Zero),
		TotalAmount:      money.FromDecimal(decimal.NewFromInt(120)),
		WalletPaidAmount: money.FromDecimal(decimal.Zero),
		OnlinePaidAmount: money.FromDecimal(decimal.NewFromInt(120)),
		RefundedAmount:   money.FromDecimal(decimal.Zero),
		PaidAt:           &paidAt,
		CreatedAt:        now,
		UpdatedAt:        now,
	}
	if err := db.Create(child).Error; err != nil {
		t.Fatalf("create child failed: %v", err)
	}

	childItem := &orderdomain.OrderItem{
		OrderID:         child.ID,
		ProductID:       gptProdID,
		TitleJSON:       jsonmap.JSON{"zh-CN": "ChatGPT Plus 人工直充"},
		Quantity:        1,
		FulfillmentType: constants.FulfillmentTypeManual,
		UnitPrice:       money.FromDecimal(decimal.NewFromInt(120)),
		TotalPrice:      money.FromDecimal(decimal.NewFromInt(120)),
		CreatedAt:       now,
		UpdatedAt:       now,
	}
	if err := db.Create(childItem).Error; err != nil {
		t.Fatalf("create child item failed: %v", err)
	}

	session1 := buildChatGPTTestSessionJSON(t, "buyer@example.com", "free", now.Add(24*time.Hour))

	// 1) 非订单本人不能提交（防越权）
	if _, err := svc.SubmitChatGPTSessionForUser(tenant, parent.OrderNo, 999, child.OrderNo, 0, session1); !errors.Is(err, ErrOrderNotFound) {
		t.Fatalf("expected ErrOrderNotFound for wrong user, got %v", err)
	}

	// 2) 本人提交后，子单与父单均进入 fulfilling（排队中）并保存原始 Session
	updated, err := svc.SubmitChatGPTSessionForUser(tenant, parent.OrderNo, 42, child.OrderNo, 0, session1)
	if err != nil {
		t.Fatalf("submit chatgpt session failed: %v", err)
	}
	if updated.Status != constants.OrderStatusFulfilling {
		t.Fatalf("expected parent status fulfilling, got %q", updated.Status)
	}
	if len(updated.Children) != 1 || updated.Children[0].Status != constants.OrderStatusFulfilling {
		t.Fatalf("expected child status fulfilling, got %+v", updated.Children)
	}
	savedSub := updated.Children[0].Items[0].ManualFormSubmissionJSON
	if savedSub[ChatGPTSessionKeyEmail] != "buyer@example.com" || savedSub[ChatGPTSessionKeyPlanType] != "free" {
		t.Fatalf("unexpected saved metadata: %+v", savedSub)
	}
	if savedSub[ChatGPTSessionKeyRaw] != session1 {
		t.Fatalf("expected raw session JSON persisted in DB")
	}

	// 3) 发货前允许重新提交覆盖（例如换号）
	session2 := buildChatGPTTestSessionJSON(t, "buyer-new@example.com", "go", now.Add(48*time.Hour))
	resubmitted, err := svc.SubmitChatGPTSessionForUser(tenant, parent.OrderNo, 42, child.OrderNo, 0, session2)
	if err != nil {
		t.Fatalf("resubmit chatgpt session failed: %v", err)
	}
	if resubmitted.Children[0].Items[0].ManualFormSubmissionJSON[ChatGPTSessionKeyEmail] != "buyer-new@example.com" {
		t.Fatalf("expected overwritten email, got %+v", resubmitted.Children[0].Items[0].ManualFormSubmissionJSON)
	}

	// 4) 已交付后禁止再修改
	if err := db.Create(&fulfillmentdomain.Fulfillment{
		OrderID:     child.ID,
		Type:        constants.FulfillmentTypeManual,
		Status:      constants.FulfillmentStatusDelivered,
		DeliveredAt: &now,
		CreatedAt:   now,
		UpdatedAt:   now,
	}).Error; err != nil {
		t.Fatalf("create delivered fulfillment failed: %v", err)
	}
	if _, err := svc.SubmitChatGPTSessionForUser(tenant, parent.OrderNo, 42, child.OrderNo, 0, session1); !errors.Is(err, ErrChatGPTSessionOrderLocked) {
		t.Fatalf("expected ErrChatGPTSessionOrderLocked after delivery, got %v", err)
	}

	// 5) 非 ChatGPT 系列商品必须拒绝
	otherOrder := &orderdomain.Order{
		OrderNo:   "OTHER-ORDER-001",
		UserID:    42,
		Status:    constants.OrderStatusPaid,
		Currency:  "CNY",
		PaidAt:    &paidAt,
		CreatedAt: now,
		UpdatedAt: now,
	}
	if err := db.Create(otherOrder).Error; err != nil {
		t.Fatalf("create other order failed: %v", err)
	}
	if err := db.Create(&orderdomain.OrderItem{
		OrderID:         otherOrder.ID,
		ProductID:       otherProdID,
		TitleJSON:       jsonmap.JSON{"zh-CN": "普通人工商品"},
		Quantity:        1,
		FulfillmentType: constants.FulfillmentTypeManual,
		CreatedAt:       now,
		UpdatedAt:       now,
	}).Error; err != nil {
		t.Fatalf("create other item failed: %v", err)
	}
	if _, err := svc.SubmitChatGPTSessionForUser(tenant, otherOrder.OrderNo, 42, "", 0, session1); !errors.Is(err, ErrChatGPTSessionNotEligible) {
		t.Fatalf("expected ErrChatGPTSessionNotEligible for non-ChatGPT product, got %v", err)
	}
}

func TestSubmitChatGPTSessionForGuest_AuthAndPendingPaymentGuard(t *testing.T) {
	db, svc, gptProdID, _ := setupChatGPTSessionTestEnv(t)
	now := time.Now().UTC()
	paidAt := now.Add(-time.Minute)
	tenant := resellercontract.TenantContext{}

	orderStore := ordergormstore.New(db, "test-guest-credential-secret-with-32-bytes")
	guestOrder := &orderdomain.Order{
		OrderNo:       "GPT-GUEST-001",
		GuestEmail:    "guest@example.com",
		GuestPassword: "secret-password-123",
		Status:        constants.OrderStatusPendingPayment,
		Currency:      "CNY",
		CreatedAt:     now,
		UpdatedAt:     now,
	}
	guestItems := []orderdomain.OrderItem{
		{
			ProductID:       gptProdID,
			TitleJSON:       jsonmap.JSON{"zh-CN": "ChatGPT Plus 人工直充"},
			Quantity:        1,
			FulfillmentType: constants.FulfillmentTypeManual,
			CreatedAt:       now,
			UpdatedAt:       now,
		},
	}
	if err := orderStore.Create(guestOrder, guestItems); err != nil {
		t.Fatalf("create guest order failed: %v", err)
	}

	sessionRaw := buildChatGPTTestSessionJSON(t, "guest-gpt@example.com", "free", now.Add(24*time.Hour))

	// 1) 错误密码被拒
	if _, err := svc.SubmitChatGPTSessionForGuest(tenant, guestOrder.OrderNo, "guest@example.com", "wrong-pass", "", 0, sessionRaw); !errors.Is(err, ErrGuestOrderNotFound) {
		t.Fatalf("expected ErrGuestOrderNotFound for wrong password, got %v", err)
	}

	// 2) 未支付订单被拒
	if _, err := svc.SubmitChatGPTSessionForGuest(tenant, guestOrder.OrderNo, "guest@example.com", "secret-password-123", "", 0, sessionRaw); !errors.Is(err, ErrChatGPTSessionOrderLocked) {
		t.Fatalf("expected ErrChatGPTSessionOrderLocked for unpaid guest order, got %v", err)
	}

	// 3) 标记支付后提交成功并进入 fulfilling
	if err := db.Model(guestOrder).Updates(map[string]interface{}{
		"status":  constants.OrderStatusPaid,
		"paid_at": &paidAt,
	}).Error; err != nil {
		t.Fatalf("mark guest order paid failed: %v", err)
	}
	updated, err := svc.SubmitChatGPTSessionForGuest(tenant, guestOrder.OrderNo, "guest@example.com", "secret-password-123", "", 0, sessionRaw)
	if err != nil {
		t.Fatalf("submit guest chatgpt session failed: %v", err)
	}
	if updated.Status != constants.OrderStatusFulfilling {
		t.Fatalf("expected guest order fulfilling, got %q", updated.Status)
	}
	if updated.Items[0].ManualFormSubmissionJSON[ChatGPTSessionKeyEmail] != "guest-gpt@example.com" {
		t.Fatalf("expected guest session email saved, got %+v", updated.Items[0].ManualFormSubmissionJSON)
	}
}
