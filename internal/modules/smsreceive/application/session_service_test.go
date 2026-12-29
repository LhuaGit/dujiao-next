package application

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/dujiao-next/internal/constants"
	reseller "github.com/dujiao-next/internal/modules/reseller/contract"
	smsreceivecontract "github.com/dujiao-next/internal/modules/smsreceive/contract"
	smsreceivedomain "github.com/dujiao-next/internal/modules/smsreceive/domain"
	smsreceivegormstore "github.com/dujiao-next/internal/modules/smsreceive/infrastructure/gormstore"
	"github.com/dujiao-next/internal/smsapi"

	"github.com/glebarez/sqlite"
	"github.com/shopspring/decimal"
	"gorm.io/gorm"
)

type stubSMSAdapter struct {
	acquireCalls  int
	cancelCalls   int
	completeCalls int
	acquireFn     func(req smsapi.AcquireRequest) (*smsapi.Activation, error)
	statusFn      func(handle string) (*smsapi.StatusResult, error)
	cancelFn      func(handle string) error
}

func (s *stubSMSAdapter) Protocol() string { return smsapi.ProtocolSMSActivate }
func (s *stubSMSAdapter) GetBalance(context.Context) (*smsapi.BalanceResult, error) {
	return &smsapi.BalanceResult{Balance: "100.00"}, nil
}
func (s *stubSMSAdapter) GetCountries(context.Context) ([]smsapi.Country, error) {
	return []smsapi.Country{{ID: "38", Name: "Ghana", NameZH: "加纳"}}, nil
}
func (s *stubSMSAdapter) GetPrices(context.Context, string, string) ([]smsapi.PriceOffer, error) {
	return []smsapi.PriceOffer{{CountryID: "38", ServiceCode: "dr", Price: "0.10", Count: 12}}, nil
}
func (s *stubSMSAdapter) AcquireNumber(_ context.Context, req smsapi.AcquireRequest) (*smsapi.Activation, error) {
	s.acquireCalls++
	return s.acquireFn(req)
}
func (s *stubSMSAdapter) GetStatus(_ context.Context, handle string) (*smsapi.StatusResult, error) {
	return s.statusFn(handle)
}
func (s *stubSMSAdapter) Complete(_ context.Context, _ string) error {
	s.completeCalls++
	return nil
}
func (s *stubSMSAdapter) Cancel(_ context.Context, handle string) error {
	s.cancelCalls++
	return s.cancelFn(handle)
}
func (s *stubSMSAdapter) RequestAdditional(context.Context, string) error { return nil }

type stubClientOpener struct {
	adapter smsapi.Adapter
}

func (o *stubClientOpener) Open(*smsreceivedomain.Provider) (smsapi.Adapter, error) {
	return o.adapter, nil
}
func (o *stubClientOpener) EncryptSecret(s string) (string, error) { return "enc:" + s, nil }

type stubOrderReader struct {
	order *smsreceivecontract.OrderSnapshot
}

func (r *stubOrderReader) GetByID(uint) (*smsreceivecontract.OrderSnapshot, error) {
	return r.order, nil
}
func (r *stubOrderReader) GetByUserOrderNo(reseller.TenantContext, string, uint) (*smsreceivecontract.OrderSnapshot, error) {
	return r.order, nil
}
func (r *stubOrderReader) GetByGuestOrderNo(reseller.TenantContext, string, string, string) (*smsreceivecontract.OrderSnapshot, error) {
	return r.order, nil
}

type stubOrderLifecycle struct {
	deliveredCount int
	lastPayload    string
}

func (l *stubOrderLifecycle) UpsertPendingFulfillment(uint, smsreceivecontract.FulfillmentWrite, time.Time) error {
	return nil
}
func (l *stubOrderLifecycle) DeliverSMSOrder(_ uint, data smsreceivecontract.FulfillmentWrite, _ time.Time) (bool, error) {
	l.deliveredCount++
	l.lastPayload = data.Payload
	return true, nil
}
func (l *stubOrderLifecycle) SyncParentStatus(uint, time.Time) (string, error) {
	return constants.OrderStatusDelivered, nil
}
func (l *stubOrderLifecycle) EnqueueStatusEmail(uint, string) error { return nil }

func openSMSTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	if err := db.AutoMigrate(
		&smsreceivedomain.Provider{},
		&smsreceivedomain.ProductBinding{},
		&smsreceivedomain.SKUBinding{},
		&smsreceivedomain.Session{},
		&smsreceivedomain.Attempt{},
	); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	return db
}

func TestConservativeSwitchPolicy(t *testing.T) {
	db := openSMSTestDB(t)
	providerStore := smsreceivegormstore.NewProviderStore(db)
	bindingStore := smsreceivegormstore.NewBindingStore(db)
	sessionStore := smsreceivegormstore.NewSessionStore(db)

	provider := &smsreceivedomain.Provider{
		Name:               "SMSBower",
		Preset:             smsapi.PresetSMSBower,
		Protocol:           smsapi.ProtocolSMSActivate,
		BaseURL:            "https://smsbower.page/stubs/handler_api.php",
		APIKey:             "enc:key",
		Status:             constants.SMSProviderStatusActive,
		ExchangeRate:       decimal.NewFromInt(7),
		PriceMarkupPercent: decimal.NewFromInt(50),
	}
	if err := providerStore.Create(provider); err != nil {
		t.Fatalf("create provider: %v", err)
	}
	binding := &smsreceivedomain.ProductBinding{
		ProductID:       10,
		ProviderID:      provider.ID,
		ServiceCode:     "dr",
		CooldownSeconds: 120,
		TimeoutSeconds:  900,
		MaxSwitches:     2,
	}
	if err := bindingStore.UpsertProductBinding(binding); err != nil {
		t.Fatalf("create binding: %v", err)
	}
	if err := bindingStore.UpsertSKUBindings([]smsreceivedomain.SKUBinding{{
		ProductBindingID: binding.ID,
		ProductID:        10,
		LocalSKUID:       101,
		CountryCode:      "38",
		CountryName:      "Ghana",
		CountryNameZH:    "加纳",
		IsActive:         true,
	}}); err != nil {
		t.Fatalf("create sku binding: %v", err)
	}

	now := time.Date(2026, 12, 29, 10, 0, 0, 0, time.UTC)
	cancelErr := smsapi.ErrEarlyCancelDenied
	statusState := smsapi.StatusWaitCode
	statusCode := ""
	adapter := &stubSMSAdapter{
		acquireFn: func(req smsapi.AcquireRequest) (*smsapi.Activation, error) {
			if req.CountryID != "38" || req.ServiceCode != "dr" {
				t.Fatalf("unexpected acquire req: %#v", req)
			}
			return &smsapi.Activation{
				Handle:      "act-" + string(rune('0'+1)),
				Phone:       "+233551234567",
				ServiceCode: "dr",
				CountryID:   "38",
				Price:       "0.08",
			}, nil
		},
		statusFn: func(string) (*smsapi.StatusResult, error) {
			return &smsapi.StatusResult{State: statusState, Code: statusCode, RawText: statusCode}, nil
		},
		cancelFn: func(string) error {
			return cancelErr
		},
	}

	orderSnap := &smsreceivecontract.OrderSnapshot{
		ID:      500,
		OrderNo: "DJ202612290001",
		UserID:  7,
		Status:  constants.OrderStatusFulfilling,
		Items: []smsreceivecontract.OrderItemSnapshot{{
			ID:              1,
			ProductID:       10,
			SKUID:           101,
			Quantity:        1,
			FulfillmentType: constants.FulfillmentTypeSMS,
		}},
	}
	lifecycle := &stubOrderLifecycle{}
	svc := NewSessionService(providerStore, bindingStore, sessionStore, &stubOrderReader{order: orderSnap}, lifecycle, &stubClientOpener{adapter: adapter})
	svc.nowFn = func() time.Time { return now }

	if err := svc.EnsureForOrder(orderSnap.ID); err != nil {
		t.Fatalf("EnsureForOrder: %v", err)
	}
	if adapter.acquireCalls != 1 {
		t.Fatalf("expected 1 initial acquire, got %d", adapter.acquireCalls)
	}

	sess, err := sessionStore.GetByOrderID(orderSnap.ID)
	if err != nil || sess == nil || sess.Status != constants.SMSSessionStatusWaitingCode {
		t.Fatalf("unexpected initial session: %#v err=%v", sess, err)
	}

	// 1. 冷却期内（仅过 30 秒）禁止换号，不调用上游 Cancel / Acquire
	now = now.Add(30 * time.Second)
	_, err = svc.SwitchNumberForUser(context.Background(), reseller.TenantContext{}, orderSnap.OrderNo, 7, sess.ID)
	if !errors.Is(err, smsreceivecontract.ErrCooldownNotElapsed) {
		t.Fatalf("expected ErrCooldownNotElapsed, got %v", err)
	}
	if adapter.cancelCalls != 0 || adapter.acquireCalls != 1 {
		t.Fatalf("cooldown violation triggered upstream call: cancel=%d acquire=%d", adapter.cancelCalls, adapter.acquireCalls)
	}

	// 2. 过冷却期后，若上游仍返回 EARLY_CANCEL_DENIED，绝不能购买新号，并恢复 waiting_code
	now = now.Add(100 * time.Second) // 共 130 秒
	_, err = svc.SwitchNumberForUser(context.Background(), reseller.TenantContext{}, orderSnap.OrderNo, 7, sess.ID)
	if !errors.Is(err, smsreceivecontract.ErrEarlyCancelDenied) {
		t.Fatalf("expected ErrEarlyCancelDenied, got %v", err)
	}
	if adapter.cancelCalls != 1 || adapter.acquireCalls != 1 {
		t.Fatalf("early cancel denied must NOT buy new number: cancel=%d acquire=%d", adapter.cancelCalls, adapter.acquireCalls)
	}
	reloaded, _ := sessionStore.GetByID(sess.ID)
	if reloaded.Status != constants.SMSSessionStatusWaitingCode {
		t.Fatalf("expected session restored to waiting_code, got %s", reloaded.Status)
	}

	// 3. 上游允许取消后，成功换号并记录新号码 + switch_count=1
	cancelErr = nil
	adapter.acquireFn = func(smsapi.AcquireRequest) (*smsapi.Activation, error) {
		return &smsapi.Activation{
			Handle:      "act-2",
			Phone:       "+233559999999",
			ServiceCode: "dr",
			CountryID:   "38",
			Price:       "0.09",
		}, nil
	}
	view, err := svc.SwitchNumberForUser(context.Background(), reseller.TenantContext{}, orderSnap.OrderNo, 7, sess.ID)
	if err != nil {
		t.Fatalf("expected switch success, got %v", err)
	}
	if view.PhoneNumber != "+233559999999" || view.SwitchCount != 1 || view.RemainingSwitches != 1 {
		t.Fatalf("unexpected view after switch: %#v", view)
	}
	if adapter.cancelCalls != 2 || adapter.acquireCalls != 2 {
		t.Fatalf("expected cancel=2 acquire=2, got cancel=%d acquire=%d", adapter.cancelCalls, adapter.acquireCalls)
	}

	// 4. 换号前若刚好出码，直接交付验证码并完成订单，不调用 Cancel
	now = now.Add(130 * time.Second)
	statusState = smsapi.StatusOK
	statusCode = "778899"
	view, err = svc.SwitchNumberForUser(context.Background(), reseller.TenantContext{}, orderSnap.OrderNo, 7, sess.ID)
	if err != nil {
		t.Fatalf("expected code delivery on pre-switch check, got %v", err)
	}
	if view.Status != constants.SMSSessionStatusCompleted || view.Code != "778899" {
		t.Fatalf("expected completed with code 778899, got %#v", view)
	}
	if adapter.cancelCalls != 2 || lifecycle.deliveredCount != 1 {
		t.Fatalf("expected no extra cancel and 1 delivery, got cancel=%d delivered=%d", adapter.cancelCalls, lifecycle.deliveredCount)
	}
}

func TestCancelMarksManualRefundOnly(t *testing.T) {
	db := openSMSTestDB(t)
	providerStore := smsreceivegormstore.NewProviderStore(db)
	bindingStore := smsreceivegormstore.NewBindingStore(db)
	sessionStore := smsreceivegormstore.NewSessionStore(db)

	provider := &smsreceivedomain.Provider{
		Name: "HeroSMS", Preset: smsapi.PresetHeroSMS, Protocol: smsapi.ProtocolSMSActivate,
		BaseURL: "https://hero-sms.com/stubs/handler_api.php", APIKey: "enc:key",
		Status: constants.SMSProviderStatusActive, ExchangeRate: decimal.NewFromInt(1),
	}
	_ = providerStore.Create(provider)
	binding := &smsreceivedomain.ProductBinding{ProductID: 20, ProviderID: provider.ID, ServiceCode: "tg", CooldownSeconds: 120, TimeoutSeconds: 900, MaxSwitches: 2}
	_ = bindingStore.UpsertProductBinding(binding)
	_ = bindingStore.UpsertSKUBindings([]smsreceivedomain.SKUBinding{{ProductBindingID: binding.ID, ProductID: 20, LocalSKUID: 201, CountryCode: "187", CountryName: "USA", CountryNameZH: "美国", IsActive: true}})

	now := time.Date(2026, 12, 29, 12, 0, 0, 0, time.UTC)
	adapter := &stubSMSAdapter{
		acquireFn: func(smsapi.AcquireRequest) (*smsapi.Activation, error) {
			return &smsapi.Activation{Handle: "h1", Phone: "+14150001111", ServiceCode: "tg", CountryID: "187", Price: "0.25"}, nil
		},
		statusFn: func(string) (*smsapi.StatusResult, error) {
			return &smsapi.StatusResult{State: smsapi.StatusWaitCode}, nil
		},
		cancelFn: func(string) error { return nil },
	}
	orderSnap := &smsreceivecontract.OrderSnapshot{
		ID: 600, OrderNo: "DJ202612290002", UserID: 8, Status: constants.OrderStatusFulfilling,
		Items: []smsreceivecontract.OrderItemSnapshot{{ID: 1, ProductID: 20, SKUID: 201, Quantity: 1, FulfillmentType: constants.FulfillmentTypeSMS}},
	}
	svc := NewSessionService(providerStore, bindingStore, sessionStore, &stubOrderReader{order: orderSnap}, &stubOrderLifecycle{}, &stubClientOpener{adapter: adapter})
	svc.nowFn = func() time.Time { return now }

	if err := svc.EnsureForOrder(orderSnap.ID); err != nil {
		t.Fatalf("EnsureForOrder: %v", err)
	}
	sess, _ := sessionStore.GetByOrderID(orderSnap.ID)

	now = now.Add(130 * time.Second)
	view, err := svc.CancelSessionForUser(context.Background(), reseller.TenantContext{}, orderSnap.OrderNo, 8, sess.ID)
	if err != nil {
		t.Fatalf("CancelSessionForUser: %v", err)
	}
	if view.Status != constants.SMSSessionStatusCanceled || !view.NeedsManualRefund {
		t.Fatalf("expected canceled + NeedsManualRefund=true, got %#v", view)
	}
}
