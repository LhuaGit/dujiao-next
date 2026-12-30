package integrationtest

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/dujiao-next/internal/config"
	"github.com/dujiao-next/internal/constants"
	categorydomain "github.com/dujiao-next/internal/modules/catalog/category/domain"
	productdomain "github.com/dujiao-next/internal/modules/catalog/product/domain"
	productgormstore "github.com/dujiao-next/internal/modules/catalog/product/store/gormstore"
	fulfillmentdomain "github.com/dujiao-next/internal/modules/fulfillment/domain"
	userdomain "github.com/dujiao-next/internal/modules/identity/user/domain"
	orderapp "github.com/dujiao-next/internal/modules/order/application"
	orderdomain "github.com/dujiao-next/internal/modules/order/domain"
	ordergormstore "github.com/dujiao-next/internal/modules/order/infrastructure/gormstore"
	orderpresenter "github.com/dujiao-next/internal/modules/order/transport/presenter"
	resellercontract "github.com/dujiao-next/internal/modules/reseller/contract"
	semiautoapp "github.com/dujiao-next/internal/modules/semiauto/application"
	semiautocontract "github.com/dujiao-next/internal/modules/semiauto/contract"
	semiautodomain "github.com/dujiao-next/internal/modules/semiauto/domain"
	semiautoclientfactory "github.com/dujiao-next/internal/modules/semiauto/infrastructure/clientfactory"
	semiautogormstore "github.com/dujiao-next/internal/modules/semiauto/infrastructure/gormstore"
	semiautoorderreader "github.com/dujiao-next/internal/modules/semiauto/infrastructure/orderreader"
	"github.com/dujiao-next/internal/semiautoapi"
	"github.com/dujiao-next/internal/shared/jsonmap"
	"github.com/dujiao-next/internal/shared/money"

	"github.com/glebarez/sqlite"
	"github.com/shopspring/decimal"
	"gorm.io/gorm"
)

type recordedPoll struct {
	taskID uint
	delay  time.Duration
}

type mockPollQueue struct {
	mu           sync.Mutex
	polls        []recordedPoll
	runImmediate func(taskID uint)
}

func (q *mockPollQueue) EnqueuePoll(taskID uint, delay time.Duration) error {
	q.mu.Lock()
	q.polls = append(q.polls, recordedPoll{taskID: taskID, delay: delay})
	fn := q.runImmediate
	q.mu.Unlock()
	if delay == 0 && fn != nil {
		fn(taskID)
	}
	return nil
}

type mockUpstreamOrder struct {
	state              string
	paid               bool
	canSubmitSession   bool
	canConfirmDelivery bool
	confirmed          bool
	step               string
	failureText        string
	noticeText         string
	submittedSessions  []string
}

type mockXXChunServer struct {
	mu          sync.Mutex
	validCookie string
	orders      map[string]*mockUpstreamOrder
	server      *httptest.Server
}

func newMockXXChunServer(validCookie string) *mockXXChunServer {
	m := &mockXXChunServer{
		validCookie: validCookie,
		orders:      make(map[string]*mockUpstreamOrder),
	}
	m.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Page") != "2" {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"error":{"code":"MISSING_X_PAGE","message":"X-Page: 2 required"}}`))
			return
		}
		m.mu.Lock()
		defer m.mu.Unlock()

		if r.Header.Get("Cookie") != m.validCookie {
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"error":{"code":"UNAUTHORIZED","message":"invalid cookie"}}`))
			return
		}

		if r.Method == http.MethodGet && r.URL.Path == "/api/member/auth/me" {
			_, _ = w.Write([]byte(`{"data":{"member":{"id":"mem_99","email":"operator@agisoftlab.com"}}}`))
			return
		}

		// /api/member/orders/{id}/gpt/recharge...
		const prefix = "/api/member/orders/"
		if !strings.HasPrefix(r.URL.Path, prefix) {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		rest := strings.TrimPrefix(r.URL.Path, prefix)
		parts := strings.SplitN(rest, "/", 2)
		if len(parts) != 2 {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		orderID := parts[0]
		action := parts[1]
		ord, exists := m.orders[orderID]
		if !exists {
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"error":{"code":"NOT_FOUND","message":"order not found"}}`))
			return
		}

		switch {
		case r.Method == http.MethodGet && action == "gpt/recharge":
			writeOrderJSON(w, orderID, ord)
		case r.Method == http.MethodPost && action == "gpt/recharge/session":
			var body struct {
				Session string `json:"session"`
				Consent bool   `json:"consent"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			if !body.Consent || strings.TrimSpace(body.Session) == "" {
				w.WriteHeader(http.StatusBadRequest)
				_, _ = w.Write([]byte(`{"error":{"code":"BAD_REQUEST","message":"consent and session required"}}`))
				return
			}
			ord.submittedSessions = append(ord.submittedSessions, body.Session)
			ord.state = "processing"
			ord.canSubmitSession = false
			ord.step = "charge"
			ord.noticeText = ""
			ord.failureText = ""
			writeOrderJSON(w, orderID, ord)
		case r.Method == http.MethodPost && action == "gpt/recharge/confirm":
			ord.state = "completed"
			ord.confirmed = true
			ord.canConfirmDelivery = false
			writeOrderJSON(w, orderID, ord)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	return m
}

func writeOrderJSON(w http.ResponseWriter, orderID string, ord *mockUpstreamOrder) {
	resp := map[string]interface{}{
		"data": map[string]interface{}{
			"orderId":              orderID,
			"state":                ord.state,
			"paid":                 ord.paid,
			"serviceAvailable":     ord.paid,
			"canSubmitSession":     ord.canSubmitSession,
			"canConfirmDelivery":   ord.canConfirmDelivery,
			"fulfillmentConfirmed": ord.confirmed,
			"accountEmail":         "buyer@chatgpt.example",
			"step":                 ord.step,
			"failureText":          ord.failureText,
			"noticeText":           ord.noticeText,
			"retryAfterSeconds":    8,
		},
	}
	_ = json.NewEncoder(w).Encode(resp)
}

func buildTestChatGPTSessionJSON(email, tokenTag string) string {
	header := base64.RawURLEncoding.EncodeToString([]byte(`{"alg":"RS256","typ":"JWT"}`))
	exp := time.Now().Add(48 * time.Hour).Unix()
	claims := fmt.Sprintf(`{"exp":%d,"email":%q,"https://api.openai.com/auth":{"chatgpt_plan_type":"free","chatgpt_account_id":"acct_%s"}}`, exp, email, tokenTag)
	payload := base64.RawURLEncoding.EncodeToString([]byte(claims))
	jwt := header + "." + payload + ".sig_" + tokenTag
	return fmt.Sprintf(`{"user":{"id":"usr_%s","email":%q},"expires":%q,"accessToken":%q}`,
		tokenTag, email, time.Now().Add(48*time.Hour).UTC().Format(time.RFC3339), jwt)
}

type semiAutoHarness struct {
	db          *gorm.DB
	orderStore  *ordergormstore.Store
	orderSvc    *orderapp.OrderService
	semiAutoSvc *semiautoapp.Service
	pollQueue   *mockPollQueue
	upstream    *mockXXChunServer
	buyer       *userdomain.User
	product     *productdomain.Product
	sku         *productdomain.ProductSKU
}

func setupSemiAutoHarness(t *testing.T) *semiAutoHarness {
	t.Helper()
	dsn := fmt.Sprintf("file:semiauto_e2e_%d?mode=memory&cache=shared", time.Now().UnixNano())
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatalf("sql db: %v", err)
	}
	sqlDB.SetMaxOpenConns(1)

	if err := db.AutoMigrate(
		&userdomain.User{},
		&categorydomain.Category{},
		&productdomain.Product{},
		&productdomain.ProductSKU{},
		&orderdomain.Order{},
		&orderdomain.OrderItem{},
		&orderdomain.OrderRefundRecord{},
		&fulfillmentdomain.Fulfillment{},
		&semiautodomain.Channel{},
		&semiautodomain.Task{},
	); err != nil {
		t.Fatalf("auto migrate: %v", err)
	}

	secret := "0123456789abcdef0123456789abcdef-semiauto-test"
	orderStore := ordergormstore.New(db, secret)
	productStore := productgormstore.NewProductStore(db)
	skuStore := productgormstore.NewSKUStore(db)

	cat := &categorydomain.Category{
		Slug:     "misc-services", // 故意不叫 chatgpt-series，验证 xxchun-manual 无需绑定类目名即可提交 Session！
		NameJSON: jsonmap.JSON{"zh-CN": "综合充值"},
		IsActive: true,
	}
	if err := db.Create(cat).Error; err != nil {
		t.Fatalf("create category: %v", err)
	}
	product := &productdomain.Product{
		CategoryID:       cat.ID,
		Slug:             "gpt-pro-10x-semi",
		TitleJSON:        jsonmap.JSON{"zh-CN": "ChatGPT Pro 会员直充"},
		PriceAmount:      money.FromDecimal(decimal.NewFromInt(199)),
		PurchaseType:     constants.ProductPurchaseGuest,
		FulfillmentType:  constants.FulfillmentTypeXXChunManual,
		ManualStockTotal: constants.ManualStockUnlimited,
		IsActive:         true,
	}
	if err := db.Create(product).Error; err != nil {
		t.Fatalf("create product: %v", err)
	}
	sku := &productdomain.ProductSKU{
		ProductID:        product.ID,
		SKUCode:          "DEFAULT",
		PriceAmount:      money.FromDecimal(decimal.NewFromInt(199)),
		ManualStockTotal: constants.ManualStockUnlimited,
		IsActive:         true,
	}
	if err := db.Create(sku).Error; err != nil {
		t.Fatalf("create sku: %v", err)
	}
	buyer := &userdomain.User{
		Email:        "buyer@agisoftlab.test",
		PasswordHash: "hash",
		Status:       constants.UserStatusActive,
	}
	if err := db.Create(buyer).Error; err != nil {
		t.Fatalf("create buyer: %v", err)
	}

	upstream := newMockXXChunServer("sid=valid_cookie_v1")
	t.Cleanup(upstream.server.Close)

	pq := &mockPollQueue{}
	semiSvc := semiautoapp.NewService(semiautoapp.Options{
		Channels:  semiautogormstore.NewChannelStore(db),
		Tasks:     semiautogormstore.NewTaskStore(db),
		Orders:    semiautoorderreader.New(orderStore),
		Lifecycle: semiautogormstore.NewOrderLifecycle(db, nil, nil, config.EmailConfig{}, nil, nil),
		Clients:   semiautoclientfactory.New(secret),
		Queue:     pq,
	})
	pq.runImmediate = func(taskID uint) {
		_, _ = semiSvc.SyncTask(context.Background(), taskID)
	}

	orderSvc := orderapp.NewOrderService(orderapp.OrderServiceOptions{
		OrderStore:      orderStore,
		ProductStore:    productStore,
		ProductSKUStore: skuStore,
		ExpireMinutes:   15,
	})
	orderSvc.SetSemiAutoNotifier(semiSvc.OnBuyerCredentialUpdated)

	cookie := "sid=valid_cookie_v1"
	autoDeliver := true
	if _, err := semiSvc.UpsertChannel(semiautoapi.ChannelXXChunManual, semiautocontract.UpsertChannelInput{
		BaseURL:             upstream.server.URL,
		Cookie:              &cookie,
		Status:              constants.SemiAutoChannelStatusActive,
		AutoDeliverOnVerify: &autoDeliver,
	}); err != nil {
		t.Fatalf("configure channel: %v", err)
	}

	return &semiAutoHarness{
		db:          db,
		orderStore:  orderStore,
		orderSvc:    orderSvc,
		semiAutoSvc: semiSvc,
		pollQueue:   pq,
		upstream:    upstream,
		buyer:       buyer,
		product:     product,
		sku:         sku,
	}
}

func (h *semiAutoHarness) createPaidParentChildOrder(t *testing.T, orderNo string) (*orderdomain.Order, *orderdomain.Order) {
	t.Helper()
	now := time.Now().UTC()
	parent := &orderdomain.Order{
		OrderNo:        orderNo,
		UserID:         h.buyer.ID,
		Status:         constants.OrderStatusFulfilling,
		Currency:       "CNY",
		OriginalAmount: h.sku.PriceAmount,
		TotalAmount:    h.sku.PriceAmount,
		PaidAt:         &now,
		CreatedAt:      now,
		UpdatedAt:      now,
	}
	if err := h.orderStore.Create(parent, nil); err != nil {
		t.Fatalf("create parent order: %v", err)
	}
	child := &orderdomain.Order{
		OrderNo:        orderNo + "-01",
		ParentID:       &parent.ID,
		UserID:         h.buyer.ID,
		Status:         constants.OrderStatusFulfilling,
		Currency:       "CNY",
		OriginalAmount: h.sku.PriceAmount,
		TotalAmount:    h.sku.PriceAmount,
		PaidAt:         &now,
		CreatedAt:      now,
		UpdatedAt:      now,
	}
	items := []orderdomain.OrderItem{
		{
			ProductID:          h.product.ID,
			SKUID:              h.sku.ID,
			TitleJSON:          h.product.TitleJSON,
			Quantity:           1,
			OriginalUnitPrice:  h.sku.PriceAmount,
			UnitPrice:          h.sku.PriceAmount,
			OriginalTotalPrice: h.sku.PriceAmount,
			TotalPrice:         h.sku.PriceAmount,
			FulfillmentType:    constants.FulfillmentTypeXXChunManual,
			CreatedAt:          now,
			UpdatedAt:          now,
		},
	}
	if err := h.orderStore.Create(child, items); err != nil {
		t.Fatalf("create child order: %v", err)
	}
	reloadedParent, _ := h.orderStore.GetByID(parent.ID)
	reloadedChild, _ := h.orderStore.GetByID(child.ID)
	return reloadedParent, reloadedChild
}

func TestSemiAutoE2E_BuyerSubmitsFirst_ThenAdminBindsUnpaidUpstream_AutoDeliversAndMasksStorefront(t *testing.T) {
	h := setupSemiAutoHarness(t)
	ctx := context.Background()

	testRes, err := h.semiAutoSvc.TestChannel(ctx, semiautoapi.ChannelXXChunManual)
	if err != nil || !testRes.OK || testRes.Account != "operator@agisoftlab.com" {
		t.Fatalf("TestChannel failed: res=%+v err=%v", testRes, err)
	}

	parent, child := h.createPaidParentChildOrder(t, "DJ-SEMI-1001")

	// 1. 买家在订单详情提交 ChatGPT Session
	sessionJSON := buildTestChatGPTSessionJSON("vipbuyer@example.com", "v1")
	updatedOrder, err := h.orderSvc.SubmitChatGPTSessionForUser(resellercontract.TenantContext{}, parent.OrderNo, h.buyer.ID, "", -1, sessionJSON)
	if err != nil {
		t.Fatalf("SubmitChatGPTSessionForUser failed: %v", err)
	}

	// 验证前台买家响应：xxchun-manual 必须被白标展示为 auto（自动交付），且 chatgpt_session_eligible=true, status=queued
	orderapp.FillOrderItemsFromChildren(updatedOrder)
	eligible := h.orderSvc.ResolveChatGPTSessionEligibleProductIDs(updatedOrder)
	buyerDetail := orderpresenter.NewOrderDetail(updatedOrder)
	orderpresenter.EnrichOrderDetailWithChatGPTSession(updatedOrder, &buyerDetail, eligible)
	rawBuyerJSON, _ := json.Marshal(buyerDetail)
	if strings.Contains(string(rawBuyerJSON), "xxchun") {
		t.Fatalf("storefront buyer JSON leaked xxchun channel identifier: %s", string(rawBuyerJSON))
	}
	if len(buyerDetail.Items) != 1 || buyerDetail.Items[0].FulfillmentType != constants.FulfillmentTypeAuto {
		t.Fatalf("expected masked auto fulfillment_type, got %+v", buyerDetail.Items)
	}
	if !buyerDetail.Items[0].ChatGPTSessionEligible || buyerDetail.Items[0].ChatGPTSessionStatus != "queued" {
		t.Fatalf("expected eligible=true status=queued, got %+v", buyerDetail.Items[0])
	}

	// 2. 管理员在 xxchunai 刚下单 USDT 尚未确认（awaiting_payment），直接粘贴完整订单链接关联到父订单
	h.upstream.mu.Lock()
	h.upstream.orders["UP_ORDER_1001"] = &mockUpstreamOrder{
		state: "awaiting_payment",
		paid:  false,
	}
	h.upstream.mu.Unlock()

	boundTask, err := h.semiAutoSvc.BindOrderTask(ctx, semiautocontract.BindOrderTaskInput{
		OrderID:          parent.ID,
		ExternalOrderRef: "https://xxchunai.com/orders?order=UP_ORDER_1001",
		AdminID:          1,
	})
	if err != nil {
		t.Fatalf("BindOrderTask failed: %v", err)
	}
	if boundTask.OrderID != child.ID || boundTask.ExternalOrderID != "UP_ORDER_1001" {
		t.Fatalf("unexpected bound task target: %+v", boundTask)
	}
	if boundTask.Status != constants.SemiAutoTaskStatusAwaitingUpstreamPayment || boundTask.SessionSubmitted {
		t.Fatalf("expected awaiting_upstream_payment without session submission yet, got %+v", boundTask)
	}

	// 3. 上游 USDT 到账进入 awaiting_session -> 下一轮轮询自动提交买家 Session！
	h.upstream.mu.Lock()
	h.upstream.orders["UP_ORDER_1001"].paid = true
	h.upstream.orders["UP_ORDER_1001"].state = "awaiting_session"
	h.upstream.orders["UP_ORDER_1001"].canSubmitSession = true
	h.upstream.mu.Unlock()

	afterSubmitTask, err := h.semiAutoSvc.SyncTask(ctx, boundTask.ID)
	if err != nil {
		t.Fatalf("SyncTask (auto submit) failed: %v", err)
	}
	if !afterSubmitTask.SessionSubmitted || afterSubmitTask.Status != constants.SemiAutoTaskStatusProcessing || afterSubmitTask.UpstreamStep != "charge" {
		t.Fatalf("expected session_submitted=true status=processing step=charge, got %+v", afterSubmitTask)
	}
	h.upstream.mu.Lock()
	subCount := len(h.upstream.orders["UP_ORDER_1001"].submittedSessions)
	h.upstream.mu.Unlock()
	if subCount != 1 {
		t.Fatalf("expected 1 upstream session submission, got %d", subCount)
	}

	// 4. 上游充值完成进入 verification_required -> 本地自动发货完结（父子订单均为 delivered，但保留上游未自动点 confirm）
	h.upstream.mu.Lock()
	h.upstream.orders["UP_ORDER_1001"].state = "verification_required"
	h.upstream.orders["UP_ORDER_1001"].canConfirmDelivery = true
	h.upstream.mu.Unlock()

	completedTask, err := h.semiAutoSvc.SyncTask(ctx, boundTask.ID)
	if err != nil {
		t.Fatalf("SyncTask (auto deliver) failed: %v", err)
	}
	if completedTask.Status != constants.SemiAutoTaskStatusCompleted || completedTask.UpstreamConfirmed {
		t.Fatalf("expected completed task without auto-confirming upstream, got %+v", completedTask)
	}

	finalParent, _ := h.orderStore.GetByID(parent.ID)
	finalChild, _ := h.orderStore.GetByID(child.ID)
	if finalChild.Status != constants.OrderStatusDelivered || finalParent.Status != constants.OrderStatusDelivered {
		t.Fatalf("expected both child (%s) and parent (%s) delivered", finalChild.Status, finalParent.Status)
	}
	if finalChild.Fulfillment == nil || strings.Contains(strings.ToLower(finalChild.Fulfillment.Payload), "xxchun") || strings.Contains(finalChild.Fulfillment.Payload, "UP_ORDER_1001") {
		t.Fatalf("fulfillment payload missing or leaked upstream info: %+v", finalChild.Fulfillment)
	}

	// 验证交付后前台买家 JSON 依然 100% 白标（Fulfillment.Type 也被展示为 auto，绝不出现 xxchun）
	orderapp.FillOrderItemsFromChildren(finalParent)
	finalBuyerDetail := orderpresenter.NewOrderDetail(finalParent)
	orderpresenter.EnrichOrderDetailWithChatGPTSession(finalParent, &finalBuyerDetail, eligible)
	finalBuyerBytes, _ := json.Marshal(finalBuyerDetail)
	if strings.Contains(string(finalBuyerBytes), "xxchun") || strings.Contains(string(finalBuyerBytes), "UP_ORDER_1001") {
		t.Fatalf("delivered buyer JSON leaked upstream details: %s", string(finalBuyerBytes))
	}
	if len(finalBuyerDetail.Children) != 1 || finalBuyerDetail.Children[0].Fulfillment == nil || finalBuyerDetail.Children[0].Fulfillment.Type != constants.FulfillmentTypeAuto {
		t.Fatalf("expected child fulfillment type masked to auto, got %+v", finalBuyerDetail.Children)
	}
}

func TestSemiAutoE2E_AdminBindsFirst_BuyerSubmitsLater_AndCookieRecoveryAndBounceProtection(t *testing.T) {
	h := setupSemiAutoHarness(t)
	ctx := context.Background()

	parent, _ := h.createPaidParentChildOrder(t, "DJ-SEMI-2002")

	h.upstream.mu.Lock()
	h.upstream.orders["UP_ORDER_2002"] = &mockUpstreamOrder{
		state:            "awaiting_session",
		paid:             true,
		canSubmitSession: true,
	}
	h.upstream.mu.Unlock()

	// 1. 管理员先绑定上游单，此时买家还未提交 Session -> 任务进入 waiting_credential 且不向上游发请求提交
	task, err := h.semiAutoSvc.BindOrderTask(ctx, semiautocontract.BindOrderTaskInput{
		OrderID:          parent.ID,
		ExternalOrderRef: "UP_ORDER_2002",
		AdminID:          1,
	})
	if err != nil {
		t.Fatalf("BindOrderTask failed: %v", err)
	}
	if task.Status != constants.SemiAutoTaskStatusWaitingCredential || task.SessionSubmitted {
		t.Fatalf("expected waiting_credential, got %+v", task)
	}

	// 2. 模拟上游 Cookie 突然失效，随后买家提交 Session -> 自动唤醒同步，捕获 401 进入 paused_auth
	h.upstream.mu.Lock()
	h.upstream.validCookie = "sid=new_rotated_cookie"
	h.upstream.mu.Unlock()

	sessionV1 := buildTestChatGPTSessionJSON("second@example.com", "first")
	if _, err := h.orderSvc.SubmitChatGPTSessionForUser(resellercontract.TenantContext{}, parent.OrderNo, h.buyer.ID, "", -1, sessionV1); err != nil {
		t.Fatalf("SubmitChatGPTSessionForUser v1 failed: %v", err)
	}

	pausedTask, _ := h.semiAutoSvc.GetOrderTasks(parent.ID)
	if len(pausedTask) != 1 || pausedTask[0].Status != constants.SemiAutoTaskStatusPausedAuth {
		t.Fatalf("expected paused_auth on expired cookie, got %+v", pausedTask)
	}

	// 3. 管理员更新有效 Cookie 并点击立即同步 -> 自动提交 SessionV1
	freshCookie := "sid=new_rotated_cookie"
	if _, err := h.semiAutoSvc.UpsertChannel(semiautoapi.ChannelXXChunManual, semiautocontract.UpsertChannelInput{
		Cookie: &freshCookie,
	}); err != nil {
		t.Fatalf("UpsertChannel cookie failed: %v", err)
	}
	resumedTask, err := h.semiAutoSvc.SyncTask(ctx, task.ID)
	if err != nil {
		t.Fatalf("SyncTask after cookie update failed: %v", err)
	}
	if !resumedTask.SessionSubmitted || resumedTask.Status != constants.SemiAutoTaskStatusProcessing {
		t.Fatalf("expected session submitted & processing, got %+v", resumedTask)
	}

	// 4. 模拟上游检测该 Session 失效退回 awaiting_session 并带 noticeText -> 防死循环保护应标记 failed 且不再重复提交同一 hash！
	h.upstream.mu.Lock()
	h.upstream.orders["UP_ORDER_2002"].state = "awaiting_session"
	h.upstream.orders["UP_ORDER_2002"].canSubmitSession = true
	h.upstream.orders["UP_ORDER_2002"].noticeText = "登录凭证已失效，请重新获取 Session"
	h.upstream.mu.Unlock()

	bouncedTask, err := h.semiAutoSvc.SyncTask(ctx, task.ID)
	if err != nil {
		t.Fatalf("SyncTask on bounce failed: %v", err)
	}
	if bouncedTask.Status != constants.SemiAutoTaskStatusFailed {
		t.Fatalf("expected failed status on duplicate hash bounce, got %+v", bouncedTask)
	}
	h.upstream.mu.Lock()
	if got := len(h.upstream.orders["UP_ORDER_2002"].submittedSessions); got != 1 {
		h.upstream.mu.Unlock()
		t.Fatalf("expected no duplicate submission of rejected session, got %d submissions", got)
	}
	h.upstream.mu.Unlock()

	// 5. 买家重新提交全新的 SessionV2 -> 自动唤醒并提交新 Session，随后管理员点击「确认上游已到账」完结！
	sessionV2 := buildTestChatGPTSessionJSON("second@example.com", "second_fresh")
	if _, err := h.orderSvc.SubmitChatGPTSessionForUser(resellercontract.TenantContext{}, parent.OrderNo, h.buyer.ID, "", -1, sessionV2); err != nil {
		t.Fatalf("SubmitChatGPTSessionForUser v2 failed: %v", err)
	}
	h.upstream.mu.Lock()
	subCountAfterV2 := len(h.upstream.orders["UP_ORDER_2002"].submittedSessions)
	h.upstream.orders["UP_ORDER_2002"].state = "verification_required"
	h.upstream.orders["UP_ORDER_2002"].canConfirmDelivery = true
	h.upstream.mu.Unlock()
	if subCountAfterV2 != 2 {
		t.Fatalf("expected fresh session v2 to be auto-submitted (count=2), got %d", subCountAfterV2)
	}

	confirmedTask, err := h.semiAutoSvc.ConfirmUpstreamDelivery(ctx, task.ID)
	if err != nil {
		t.Fatalf("ConfirmUpstreamDelivery failed: %v", err)
	}
	if confirmedTask.Status != constants.SemiAutoTaskStatusCompleted || !confirmedTask.UpstreamConfirmed {
		t.Fatalf("expected completed & upstream_confirmed=true, got %+v", confirmedTask)
	}
}
