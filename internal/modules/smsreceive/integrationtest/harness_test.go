package smsreceiveintegration_test

import (
	"bytes"
	"crypto/md5"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/dujiao-next/internal/app/container"
	"github.com/dujiao-next/internal/app/httpserver"
	"github.com/dujiao-next/internal/bootstrap/database/migrations"
	"github.com/dujiao-next/internal/config"
	"github.com/dujiao-next/internal/constants"
	"github.com/dujiao-next/internal/logger"
	categorydomain "github.com/dujiao-next/internal/modules/catalog/category/domain"
	productdomain "github.com/dujiao-next/internal/modules/catalog/product/domain"
	admindomain "github.com/dujiao-next/internal/modules/identity/admin/domain"
	userdomain "github.com/dujiao-next/internal/modules/identity/user/domain"
	orderapp "github.com/dujiao-next/internal/modules/order/application"
	paymentdomain "github.com/dujiao-next/internal/modules/payment/domain"
	smsreceivedomain "github.com/dujiao-next/internal/modules/smsreceive/domain"
	walletdomain "github.com/dujiao-next/internal/modules/wallet/domain"
	"github.com/dujiao-next/internal/platform/database/gormdb"
	"github.com/dujiao-next/internal/shared/jsonmap"
	"github.com/dujiao-next/internal/shared/money"

	"github.com/gin-gonic/gin"
	"github.com/shopspring/decimal"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
	"gorm.io/gorm"
)

// apiEnvelope 对应平台统一 HTTP JSON 响应格式。
type apiEnvelope struct {
	StatusCode int             `json:"status_code"`
	Msg        string          `json:"msg"`
	Data       json.RawMessage `json:"data"`
}

// mockSMSActivateServer 完整模拟 SMS-Activate handler_api.php 兼容协议。
// 支持动态配置余额、国家列表、V3 价格/库存、取号错误/延迟、各 handle 的短信状态与取消结果。
type mockSMSActivateServer struct {
	server *httptest.Server

	mu                sync.Mutex
	expectedAPIKey    string
	balance           string
	countries         map[string]map[string]interface{}
	pricesV3          map[string]map[string]map[string]map[string]interface{}
	acquireErr        string
	acquireDelay      time.Duration
	cancelDelay       time.Duration
	statusDelay       time.Duration
	defaultCancelResp string
	cancelByHandle    map[string]string
	statusByHandle    map[string]string
	completeResp      string

	nextSeq          int
	acquireCount     int
	acquiredHandles  []string
	cancelCount      int
	canceledHandles  []string
	completeCount    int
	completedHandles []string
	statusCount      int
	balanceCount     int
	lastAcquireQuery url.Values
}

func newMockSMSActivateServer(apiKey string) *mockSMSActivateServer {
	m := &mockSMSActivateServer{
		expectedAPIKey:    apiKey,
		balance:           "128.50",
		defaultCancelResp: "ACCESS_CANCEL",
		completeResp:      "ACCESS_ACTIVATION",
		cancelByHandle:    make(map[string]string),
		statusByHandle:    make(map[string]string),
		countries: map[string]map[string]interface{}{
			"187": {"id": 187, "eng": "United States", "chn": "美国", "prefix": "+1"},
			"6":   {"id": 6, "eng": "Indonesia", "chn": "印度尼西亚", "prefix": "+62"},
			"16":  {"id": 16, "eng": "United Kingdom", "chn": "英国", "prefix": "+44"},
		},
		pricesV3: map[string]map[string]map[string]map[string]interface{}{
			"187": {
				"dr": {
					"10": {"price": 1.20, "count": 50},
				},
			},
			"6": {
				"dr": {
					"20": {"price": 0.40, "count": 120},
				},
			},
			"16": {
				"dr": {
					"30": {"price": 0.80, "count": 0},
				},
			},
		},
	}
	m.server = httptest.NewServer(http.HandlerFunc(m.handle))
	return m
}

func (m *mockSMSActivateServer) URL() string {
	return m.server.URL + "/stubs/handler_api.php"
}

func (m *mockSMSActivateServer) Close() {
	m.server.Close()
}

func (m *mockSMSActivateServer) SetAcquireError(code string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.acquireErr = code
}

func (m *mockSMSActivateServer) SetDelays(acquire, cancel, status time.Duration) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.acquireDelay = acquire
	m.cancelDelay = cancel
	m.statusDelay = status
}

func (m *mockSMSActivateServer) SetHandleStatus(handle, statusResp string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.statusByHandle[handle] = statusResp
}

func (m *mockSMSActivateServer) SetHandleCancelResp(handle, cancelResp string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.cancelByHandle[handle] = cancelResp
}

func (m *mockSMSActivateServer) SetDefaultCancelResp(cancelResp string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.defaultCancelResp = cancelResp
}

type smsMockStats struct {
	AcquireCount     int
	AcquiredHandles  []string
	CancelCount      int
	CanceledHandles  []string
	CompleteCount    int
	CompletedHandles []string
	StatusCount      int
	BalanceCount     int
	LastAcquireQuery url.Values
}

func (m *mockSMSActivateServer) Stats() smsMockStats {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := smsMockStats{
		AcquireCount:     m.acquireCount,
		AcquiredHandles:  append([]string(nil), m.acquiredHandles...),
		CancelCount:      m.cancelCount,
		CanceledHandles:  append([]string(nil), m.canceledHandles...),
		CompleteCount:    m.completeCount,
		CompletedHandles: append([]string(nil), m.completedHandles...),
		StatusCount:      m.statusCount,
		BalanceCount:     m.balanceCount,
	}
	if m.lastAcquireQuery != nil {
		out.LastAcquireQuery = url.Values{}
		for k, v := range m.lastAcquireQuery {
			out.LastAcquireQuery[k] = append([]string(nil), v...)
		}
	}
	return out
}

func (m *mockSMSActivateServer) handle(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	m.mu.Lock()
	expectedKey := m.expectedAPIKey
	m.mu.Unlock()

	if q.Get("api_key") != expectedKey {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("BAD_KEY"))
		return
	}

	action := q.Get("action")
	switch action {
	case "getBalance":
		m.mu.Lock()
		m.balanceCount++
		bal := m.balance
		m.mu.Unlock()
		_, _ = w.Write([]byte("ACCESS_BALANCE:" + bal))

	case "getCountries":
		m.mu.Lock()
		payload := m.countries
		m.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(payload)

	case "getPricesV3", "getPrices":
		m.mu.Lock()
		payload := m.pricesV3
		m.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(payload)

	case "getNumberV2":
		m.mu.Lock()
		delay := m.acquireDelay
		m.mu.Unlock()
		if delay > 0 {
			time.Sleep(delay)
		}

		m.mu.Lock()
		m.lastAcquireQuery = q
		if m.acquireErr != "" {
			errCode := m.acquireErr
			m.mu.Unlock()
			_, _ = w.Write([]byte(errCode))
			return
		}
		m.nextSeq++
		seq := m.nextSeq
		handle := fmt.Sprintf("ACT-%04d", seq)
		country := q.Get("country")
		phone := fmt.Sprintf("1555000%04d", seq)
		cost := "1.20"
		if country == "6" {
			phone = fmt.Sprintf("62812000%04d", seq)
			cost = "0.40"
		}
		m.acquireCount++
		m.acquiredHandles = append(m.acquiredHandles, handle)
		m.statusByHandle[handle] = "STATUS_WAIT_CODE"
		m.mu.Unlock()

		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]interface{}{
			"activationId":   handle,
			"phoneNumber":    phone,
			"activationCost": cost,
			"countryCode":    country,
		})

	case "getStatus":
		m.mu.Lock()
		delay := m.statusDelay
		m.mu.Unlock()
		if delay > 0 {
			time.Sleep(delay)
		}

		handle := q.Get("id")
		m.mu.Lock()
		m.statusCount++
		resp, ok := m.statusByHandle[handle]
		if !ok {
			resp = "STATUS_WAIT_CODE"
		}
		m.mu.Unlock()
		_, _ = w.Write([]byte(resp))

	case "setStatus":
		handle := q.Get("id")
		status := q.Get("status")
		switch status {
		case "8":
			m.mu.Lock()
			delay := m.cancelDelay
			m.mu.Unlock()
			if delay > 0 {
				time.Sleep(delay)
			}
			m.mu.Lock()
			m.cancelCount++
			m.canceledHandles = append(m.canceledHandles, handle)
			resp := m.defaultCancelResp
			if custom, ok := m.cancelByHandle[handle]; ok {
				resp = custom
			}
			if resp == "ACCESS_CANCEL" {
				m.statusByHandle[handle] = "STATUS_CANCEL"
			}
			m.mu.Unlock()
			_, _ = w.Write([]byte(resp))
		case "6":
			m.mu.Lock()
			m.completeCount++
			m.completedHandles = append(m.completedHandles, handle)
			resp := m.completeResp
			m.mu.Unlock()
			_, _ = w.Write([]byte(resp))
		default:
			_, _ = w.Write([]byte("ACCESS_READY"))
		}

	default:
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte("BAD_ACTION"))
	}
}

// mockEPayServer 完整模拟 EPay v1 网关（mapi.php 验签下单 + 生成真实 MD5 签名回调）。
type mockEPayServer struct {
	server      *httptest.Server
	merchantID  string
	merchantKey string

	mu            sync.Mutex
	seq           int
	createCount   int
	invalidSigns  int
	createdOrders map[string]mockEPayRecord
}

type mockEPayRecord struct {
	OutTradeNo string
	TradeNo    string
	Money      string
	NotifyURL  string
	PayType    string
}

func newMockEPayServer(merchantID, merchantKey string) *mockEPayServer {
	m := &mockEPayServer{
		merchantID:    merchantID,
		merchantKey:   merchantKey,
		createdOrders: make(map[string]mockEPayRecord),
	}
	m.server = httptest.NewServer(http.HandlerFunc(m.handle))
	return m
}

func (m *mockEPayServer) URL() string {
	return m.server.URL
}

func (m *mockEPayServer) Close() {
	m.server.Close()
}

func (m *mockEPayServer) handle(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "/mapi.php" {
		http.NotFound(w, r)
		return
	}
	if err := r.ParseForm(); err != nil {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	params := make(map[string]string, len(r.PostForm))
	for k, vals := range r.PostForm {
		if len(vals) > 0 {
			params[k] = vals[0]
		}
	}
	expectedSign := m.SignParams(params)
	if !strings.EqualFold(params["sign"], expectedSign) || params["pid"] != m.merchantID {
		m.mu.Lock()
		m.invalidSigns++
		m.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]interface{}{"code": -1, "msg": "sign error"})
		return
	}

	m.mu.Lock()
	m.seq++
	m.createCount++
	tradeNo := fmt.Sprintf("EPAY-TRADE-%04d", m.seq)
	outTradeNo := params["out_trade_no"]
	m.createdOrders[outTradeNo] = mockEPayRecord{
		OutTradeNo: outTradeNo,
		TradeNo:    tradeNo,
		Money:      params["money"],
		NotifyURL:  params["notify_url"],
		PayType:    params["type"],
	}
	m.mu.Unlock()

	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]interface{}{
		"code":     1,
		"msg":      "success",
		"trade_no": tradeNo,
		"payurl":   fmt.Sprintf("%s/pay/%s", m.server.URL, tradeNo),
		"qrcode":   fmt.Sprintf("%s/qr/%s", m.server.URL, tradeNo),
	})
}

func (m *mockEPayServer) SignParams(params map[string]string) string {
	var keys []string
	for k, v := range params {
		if v == "" || k == "sign" || k == "sign_type" {
			continue
		}
		keys = append(keys, k)
	}
	sort.Strings(keys)
	pairs := make([]string, 0, len(keys))
	for _, k := range keys {
		pairs = append(pairs, fmt.Sprintf("%s=%s", k, params[k]))
	}
	sum := md5.Sum([]byte(strings.Join(pairs, "&") + m.merchantKey))
	return strings.ToLower(hex.EncodeToString(sum[:]))
}

func (m *mockEPayServer) BuildCallbackForm(outTradeNo, tradeNo, amount, tradeStatus string) url.Values {
	params := map[string]string{
		"pid":          m.merchantID,
		"trade_no":     tradeNo,
		"out_trade_no": outTradeNo,
		"type":         constants.PaymentChannelTypeAlipay,
		"name":         "SMS Order",
		"money":        amount,
		"trade_status": tradeStatus,
	}
	sign := m.SignParams(params)
	form := url.Values{}
	for k, v := range params {
		form.Set(k, v)
	}
	form.Set("sign", sign)
	form.Set("sign_type", "MD5")
	return form
}

func (m *mockEPayServer) CreateCount() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.createCount
}

func (m *mockEPayServer) GetRecord(outTradeNo string) (mockEPayRecord, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	rec, ok := m.createdOrders[outTradeNo]
	return rec, ok
}

// e2eEnv 装配完整生产级 Gin + Container + SQLite(WAL+读写分离) + Mock EPay + Mock SMS-Activate。
type e2eEnv struct {
	T          *testing.T
	Engine     *gin.Engine
	Container  *container.Container
	DB         *gorm.DB
	SMSMock    *mockSMSActivateServer
	EPayMock   *mockEPayServer
	SMSAPIKey  string
	ChannelID  uint
	CategoryID uint
}

// fakeOrderQueue 满足 ordercontract.Queue，使无外部 Redis 的纯内存端到端测试能完整走通真实 OrderService 下单链路。
type fakeOrderQueue struct {
	mu             sync.Mutex
	timeoutOrders  []uint
	statusEmailLog []string
}

func (q *fakeOrderQueue) Enabled() bool { return true }

func (q *fakeOrderQueue) EnqueueTimeoutCancel(orderID uint, _ time.Duration) error {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.timeoutOrders = append(q.timeoutOrders, orderID)
	return nil
}

func (q *fakeOrderQueue) EnqueueStatusEmail(orderID uint, status string) error {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.statusEmailLog = append(q.statusEmailLog, fmt.Sprintf("%d:%s", orderID, status))
	return nil
}

func newE2EEnv(t *testing.T) *e2eEnv {
	t.Helper()
	gin.SetMode(gin.TestMode)

	origDB, origLog := gormdb.DB, logger.L
	logger.L = zap.NewNop()

	// 使用真实文件 SQLite，完整走生产 WAL + 读写分离池（MaxOpenConns=1 写池 + query_only 读池），
	// 可直接暴露事务内误用全局 DB 导致的死锁或读写隔离缺陷；临时测试库关闭 fsync 加速建表与 Casbin 策略初始化。
	dbPath := filepath.Join(t.TempDir(), "sms_e2e.db")
	require.NoError(t, gormdb.InitDB("sqlite", dbPath, gormdb.DBPoolConfig{
		MaxOpenConns: 1,
		MaxIdleConns: 1,
	}, "release"))
	gormdb.DB.Exec("PRAGMA synchronous=OFF")
	require.NoError(t, migrations.AutoMigrate())

	cfg := &config.Config{}
	cfg.App.SecretKey = "e2e-app-secret-key-32bytes-length!"
	cfg.JWT.SecretKey = "e2e-admin-jwt-secret-key-32bytes!!"
	cfg.JWT.ExpireHours = 24
	cfg.UserJWT.SecretKey = "e2e-user-jwt-secret-key-32bytes!!!"
	cfg.UserJWT.ExpireHours = 24
	cfg.Web.AdminPath = "/admin"
	cfg.Order.PaymentExpireMinutes = 15

	c, err := container.NewContainer(cfg)
	require.NoError(t, err)

	// 用进程内队列替身装配真实 OrderService（其余全部业务依赖与容器保持 100% 一致）
	orderQueue := &fakeOrderQueue{}
	c.OrderService = orderapp.NewOrderService(orderapp.OrderServiceOptions{
		OrderStore:              c.OrderStore,
		UserStore:               c.UserStore,
		ProductStore:            c.ProductRepo,
		ProductSKUStore:         c.ProductSKURepo,
		CouponStore:             c.CouponRepo,
		CouponUsageStore:        c.CouponUsageRepo,
		PromotionRepo:           c.PromotionRepo,
		Queue:                   orderQueue,
		SettingService:          c.SettingService,
		DefaultEmailConfig:      c.Config.Email,
		WalletService:           c.WalletService,
		AffiliateService:        c.AffiliateService,
		MemberLevelService:      c.MemberLevelService,
		ResellerPricingResolver: c.ResellerPricingResolver,
		ResellerAccounting:      c.ResellerAccountingLedger,
		RiskControlService:      c.OrderRiskControlService,
		ExpireMinutes:           c.Config.Order.PaymentExpireMinutes,
	})
	c.OrderService.SetProductMappingService(c.ProductMappingService)
	c.OrderService.SetSMSOrderValidator(c.SMSBindingService)

	engine := httpserver.SetupRouter(cfg, c)

	smsAPIKey := "MOCK_SMS_SECRET_KEY_8848"
	smsMock := newMockSMSActivateServer(smsAPIKey)
	epayMock := newMockEPayServer("1001", "mock_epay_secret_key_2026")

	now := time.Now().UTC().Truncate(time.Second)

	// 预置一个启用的 EPay v1 支付渠道指向 Mock EPay
	channel := &paymentdomain.PaymentChannel{
		Name:            "Mock EPay Alipay",
		ProviderType:    constants.PaymentProviderEpay,
		ChannelType:     constants.PaymentChannelTypeAlipay,
		InteractionMode: constants.PaymentInteractionQR,
		FeeRate:         money.FromDecimal(decimal.Zero),
		ConfigJSON: jsonmap.JSON{
			"gateway_url":  epayMock.URL(),
			"epay_version": "v1",
			"merchant_id":  epayMock.merchantID,
			"merchant_key": epayMock.merchantKey,
			"sign_type":    "MD5",
			"notify_url":   "http://localhost/api/v1/payments/callback",
			"return_url":   "http://localhost/pay/return",
			"api_path":     "/mapi.php",
		},
		IsActive:  true,
		SortOrder: 1,
		CreatedAt: now,
		UpdatedAt: now,
	}
	require.NoError(t, gormdb.DB.Create(channel).Error)

	// 预置一个默认分类
	cat := &categorydomain.Category{
		Slug:      "sms-verification",
		NameJSON:  jsonmap.JSON{"zh-CN": "自动接码", "en-US": "SMS Receive"},
		SortOrder: 1,
		IsActive:  true,
		CreatedAt: now,
	}
	require.NoError(t, gormdb.DB.Create(cat).Error)

	env := &e2eEnv{
		T:          t,
		Engine:     engine,
		Container:  c,
		DB:         gormdb.DB,
		SMSMock:    smsMock,
		EPayMock:   epayMock,
		SMSAPIKey:  smsAPIKey,
		ChannelID:  channel.ID,
		CategoryID: cat.ID,
	}

	t.Cleanup(func() {
		smsMock.Close()
		epayMock.Close()
		if sqlDB, dbErr := gormdb.DB.DB(); dbErr == nil {
			_ = sqlDB.Close()
		}
		gormdb.DB, logger.L = origDB, origLog
	})

	return env
}

func (e *e2eEnv) SeedAdmin(username string, isSuper bool, roles ...string) (*admindomain.Admin, string) {
	e.T.Helper()
	admin := &admindomain.Admin{
		Username:     username,
		PasswordHash: "bcrypt-placeholder",
		IsSuper:      isSuper,
		CreatedAt:    time.Now().UTC(),
	}
	require.NoError(e.T, e.DB.Create(admin).Error)
	if !isSuper && len(roles) > 0 {
		require.NoError(e.T, e.Container.AuthzService.SetAdminRoles(admin.ID, roles))
	}
	token, _, err := e.Container.AuthService.GenerateJWT(admin)
	require.NoError(e.T, err)
	return admin, token
}

func (e *e2eEnv) SeedUser(email string, walletBalance string) (*userdomain.User, string) {
	e.T.Helper()
	now := time.Now().UTC()
	user := &userdomain.User{
		Email:        strings.ToLower(strings.TrimSpace(email)),
		PasswordHash: "bcrypt-placeholder",
		DisplayName:  strings.Split(email, "@")[0],
		Status:       constants.UserStatusActive,
		CreatedAt:    now,
		UpdatedAt:    now,
	}
	require.NoError(e.T, e.DB.Create(user).Error)

	bal, err := decimal.NewFromString(walletBalance)
	require.NoError(e.T, err)
	account := &walletdomain.Account{
		UserID:    user.ID,
		Balance:   money.FromDecimal(bal),
		CreatedAt: now,
		UpdatedAt: now,
	}
	require.NoError(e.T, e.DB.Create(account).Error)

	token, _, err := e.Container.UserAuthService.GenerateUserJWT(user, 24)
	require.NoError(e.T, err)
	return user, token
}

func (e *e2eEnv) SeedSMSProduct(slug, purchaseType string, isActive bool) *productdomain.Product {
	e.T.Helper()
	now := time.Now().UTC()
	prod := &productdomain.Product{
		CategoryID:      e.CategoryID,
		Slug:            slug,
		TitleJSON:       jsonmap.JSON{"zh-CN": "OpenAI 自动接码", "en-US": "OpenAI SMS Receive"},
		DescriptionJSON: jsonmap.JSON{"zh-CN": "支持按国家选号与自动接码", "en-US": "Automated SMS receiving"},
		PriceAmount:     money.FromDecimal(decimal.NewFromInt(10)),
		PurchaseType:    purchaseType,
		FulfillmentType: constants.FulfillmentTypeSMS,
		IsActive:        isActive,
		CreatedAt:       now,
		UpdatedAt:       now,
	}
	require.NoError(e.T, e.DB.Create(prod).Error)
	return prod
}

func (e *e2eEnv) WalletBalance(userID uint) decimal.Decimal {
	e.T.Helper()
	var acc walletdomain.Account
	require.NoError(e.T, e.DB.Where("user_id = ?", userID).First(&acc).Error)
	return acc.Balance.Decimal
}

func bearerHeaders(token string) map[string]string {
	return map[string]string{
		"Authorization": "Bearer " + token,
	}
}

func guestHeaders(email, password string) map[string]string {
	raw := email + "\n" + password
	return map[string]string{
		"Authorization": "Guest " + base64.RawURLEncoding.EncodeToString([]byte(raw)),
	}
}

func (e *e2eEnv) DoJSON(method, path string, body interface{}, headers map[string]string) (*httptest.ResponseRecorder, apiEnvelope) {
	e.T.Helper()
	var reader *bytes.Reader
	if body != nil {
		b, err := json.Marshal(body)
		require.NoError(e.T, err)
		reader = bytes.NewReader(b)
	} else {
		reader = bytes.NewReader(nil)
	}
	req := httptest.NewRequest(method, path, reader)
	req.Header.Set("Content-Type", "application/json")
	req.RemoteAddr = "198.51.100.10:12345"
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	rec := httptest.NewRecorder()
	e.Engine.ServeHTTP(rec, req)

	var env apiEnvelope
	if len(rec.Body.Bytes()) > 0 && strings.HasPrefix(strings.TrimSpace(rec.Body.String()), "{") {
		_ = json.Unmarshal(rec.Body.Bytes(), &env)
	}
	return rec, env
}

func (e *e2eEnv) DoForm(method, path string, form url.Values, headers map[string]string) *httptest.ResponseRecorder {
	e.T.Helper()
	req := httptest.NewRequest(method, path, strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.RemoteAddr = "198.51.100.20:12345"
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	rec := httptest.NewRecorder()
	e.Engine.ServeHTTP(rec, req)
	return rec
}

// WaitForSessionStatus 等待异步 EnsureForOrder 完成并落到期望状态集合之一（兼容父单号与子单号 DJ...-01）。
func (e *e2eEnv) WaitForSessionStatus(orderNo string, timeout time.Duration, targetStatuses ...string) *smsreceivedomain.Session {
	e.T.Helper()
	wanted := make(map[string]struct{}, len(targetStatuses))
	for _, s := range targetStatuses {
		wanted[s] = struct{}{}
	}
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		var sess smsreceivedomain.Session
		err := e.DB.Where("order_no = ? OR order_no LIKE ?", orderNo, orderNo+"-%").Order("id DESC").First(&sess).Error
		if err == nil {
			if len(wanted) == 0 {
				return &sess
			}
			if _, ok := wanted[sess.Status]; ok {
				return &sess
			}
		}
		time.Sleep(15 * time.Millisecond)
	}
	var last smsreceivedomain.Session
	_ = e.DB.Where("order_no = ? OR order_no LIKE ?", orderNo, orderNo+"-%").Order("id DESC").First(&last).Error
	e.T.Fatalf("timed out waiting for sms session on order %s to reach %v (last status=%q, id=%d, err=%q)",
		orderNo, targetStatuses, last.Status, last.ID, last.LastError)
	return nil
}

// setupProviderProductAndSKUs 通用夹具：走真实后台 HTTP API 创建渠道、绑定商品并同步美国/印尼/英国（零库存）SKU。
type smsFixture struct {
	ProviderID uint
	ProductID  uint
	USSKUID    uint
	IDSKUID    uint
	GBSKUID    uint
}

func (e *e2eEnv) setupProviderProductAndSKUs(adminToken string, purchaseType string, cooldownSec, timeoutSec, maxSwitches int) smsFixture {
	e.T.Helper()

	// 1. POST /api/v1/admin/sms/providers
	_, env := e.DoJSON(http.MethodPost, "/api/v1/admin/sms/providers", map[string]interface{}{
		"name":                 "Mock SMS-Activate",
		"preset":               "custom",
		"protocol":             "sms_activate",
		"base_url":             e.SMSMock.URL(),
		"api_key":              e.SMSAPIKey,
		"status":               "active",
		"exchange_rate":        7.2,
		"price_markup_percent": 25.0,
		"price_rounding_mode":  "ceil_01",
	}, bearerHeaders(adminToken))
	require.Equal(e.T, 0, env.StatusCode, "create provider failed: %s", env.Msg)
	var prov struct {
		ID uint `json:"id"`
	}
	require.NoError(e.T, json.Unmarshal(env.Data, &prov))
	require.NotZero(e.T, prov.ID)

	// 2. 创建接码商品
	prod := e.SeedSMSProduct(fmt.Sprintf("openai-sms-%d", time.Now().UnixNano()), purchaseType, true)

	// 3. PUT /api/v1/admin/sms/products/:product_id/binding
	_, env = e.DoJSON(http.MethodPut, fmt.Sprintf("/api/v1/admin/sms/products/%d/binding", prod.ID), map[string]interface{}{
		"provider_id":      prov.ID,
		"service_code":     "dr",
		"cooldown_seconds": cooldownSec,
		"timeout_seconds":  timeoutSec,
		"max_switches":     maxSwitches,
		"max_price":        "2.00",
	}, bearerHeaders(adminToken))
	require.Equal(e.T, 0, env.StatusCode, "upsert binding failed: %s", env.Msg)

	// 4. POST /api/v1/admin/sms/products/:product_id/sync-skus
	activeTrue := true
	_, env = e.DoJSON(http.MethodPost, fmt.Sprintf("/api/v1/admin/sms/products/%d/sync-skus", prod.ID), map[string]interface{}{
		"countries": []map[string]interface{}{
			{
				"country_code":    "187",
				"country_name":    "United States",
				"country_name_zh": "美国",
				"upstream_price":  "1.20",
				"upstream_stock":  50,
				"provider_ids":    "10",
				"is_active":       &activeTrue,
			},
			{
				"country_code":    "6",
				"country_name":    "Indonesia",
				"country_name_zh": "印度尼西亚",
				"upstream_price":  "0.40",
				"upstream_stock":  120,
				"provider_ids":    "20",
				"is_active":       &activeTrue,
			},
			{
				"country_code":    "16",
				"country_name":    "United Kingdom",
				"country_name_zh": "英国",
				"upstream_price":  "0.80",
				"upstream_stock":  0,
				"provider_ids":    "30",
				"is_active":       &activeTrue,
			},
		},
	}, bearerHeaders(adminToken))
	require.Equal(e.T, 0, env.StatusCode, "sync skus failed: %s", env.Msg)

	var synced []struct {
		LocalSKUID  uint   `json:"LocalSKUID"`
		CountryCode string `json:"CountryCode"`
	}
	require.NoError(e.T, json.Unmarshal(env.Data, &synced))
	require.Len(e.T, synced, 3)

	fx := smsFixture{
		ProviderID: prov.ID,
		ProductID:  prod.ID,
	}
	for _, s := range synced {
		switch s.CountryCode {
		case "187":
			fx.USSKUID = s.LocalSKUID
		case "6":
			fx.IDSKUID = s.LocalSKUID
		case "16":
			fx.GBSKUID = s.LocalSKUID
		}
	}
	require.NotZero(e.T, fx.USSKUID)
	require.NotZero(e.T, fx.IDSKUID)
	require.NotZero(e.T, fx.GBSKUID)
	return fx
}

// createOrderAndPayWithMockEPay 走完整 HTTP 下单 -> 发起 Mock EPay 支付 -> 真实 MD5 签名回调完成支付。
func (e *e2eEnv) createOrderAndPayWithMockEPay(
	userToken string,
	productID, skuID uint,
) (orderNo string, paymentGatewayOrderNo string, tradeNo string, amount string) {
	e.T.Helper()

	// 1. 创建会员订单
	_, env := e.DoJSON(http.MethodPost, "/api/v1/orders", map[string]interface{}{
		"items": []map[string]interface{}{
			{
				"product_id": productID,
				"sku_id":     skuID,
				"quantity":   1,
			},
		},
	}, bearerHeaders(userToken))
	require.Equal(e.T, 0, env.StatusCode, "create order failed: %s", env.Msg)
	var ord struct {
		OrderNo     string `json:"order_no"`
		TotalAmount string `json:"total_amount"`
	}
	require.NoError(e.T, json.Unmarshal(env.Data, &ord))
	require.NotEmpty(e.T, ord.OrderNo)

	// 2. 创建支付单（真实请求 Mock EPay /mapi.php）
	_, env = e.DoJSON(http.MethodPost, "/api/v1/payments", map[string]interface{}{
		"order_no":   ord.OrderNo,
		"channel_id": e.ChannelID,
	}, bearerHeaders(userToken))
	require.Equal(e.T, 0, env.StatusCode, "create payment failed: %s", env.Msg)
	var payResp struct {
		PaymentID uint   `json:"payment_id"`
		PayURL    string `json:"pay_url"`
	}
	require.NoError(e.T, json.Unmarshal(env.Data, &payResp))
	require.NotZero(e.T, payResp.PaymentID)

	var payModel paymentdomain.Payment
	require.NoError(e.T, e.DB.First(&payModel, payResp.PaymentID).Error)
	require.NotEmpty(e.T, payModel.GatewayOrderNo)
	require.NotEmpty(e.T, payModel.ProviderRef)

	// 3. 发送真实 MD5 签名 EPay 回调
	form := e.EPayMock.BuildCallbackForm(
		payModel.GatewayOrderNo,
		payModel.ProviderRef,
		payModel.Amount.Decimal.StringFixed(2),
		"TRADE_SUCCESS",
	)
	rec := e.DoForm(http.MethodPost, "/api/v1/payments/callback", form, nil)
	require.Equal(e.T, http.StatusOK, rec.Code)
	require.Equal(e.T, constants.EpayCallbackSuccess, strings.TrimSpace(rec.Body.String()))

	return ord.OrderNo, payModel.GatewayOrderNo, payModel.ProviderRef, payModel.Amount.Decimal.StringFixed(2)
}
