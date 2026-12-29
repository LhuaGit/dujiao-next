package smsreceiveintegration_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/dujiao-next/internal/constants"
	paymentdomain "github.com/dujiao-next/internal/modules/payment/domain"
	smsreceivecontract "github.com/dujiao-next/internal/modules/smsreceive/contract"
	smsreceivedomain "github.com/dujiao-next/internal/modules/smsreceive/domain"
	"github.com/dujiao-next/internal/platform/http/response"

	"github.com/stretchr/testify/require"
)

// TestIdempotency_EPayCallbackReplay_SequentialAndConcurrent
// 验证同一笔 EPay 支付回调在并发重放（6 协程同时回调）+ 顺序重放（2 次）下严格幂等：
// 仅创建 1 条接码会话，向上游 SMS 仅购买 1 个号码，无 SQLite 锁异常。
func TestIdempotency_EPayCallbackReplay_SequentialAndConcurrent(t *testing.T) {
	env := newE2EEnv(t)
	_, adminToken := env.SeedAdmin("idem_admin", true)
	_, userToken := env.SeedUser("idem_buyer@example.com", "0.00")
	fx := env.setupProviderProductAndSKUs(adminToken, constants.ProductPurchaseMember, 120, 900, 2)

	// 制造 40ms 上游取号耗时，放大并发窗口
	env.SMSMock.SetDelays(40*time.Millisecond, 0, 0)

	// 创建订单与支付单（先不发回调）
	_, ordEnv := env.DoJSON(http.MethodPost, "/api/v1/orders", map[string]interface{}{
		"items": []map[string]interface{}{{"product_id": fx.ProductID, "sku_id": fx.USSKUID, "quantity": 1}},
	}, bearerHeaders(userToken))
	require.Equal(t, response.CodeOK, ordEnv.StatusCode)
	var ord struct {
		OrderNo string `json:"order_no"`
	}
	require.NoError(t, json.Unmarshal(ordEnv.Data, &ord))

	_, payEnv := env.DoJSON(http.MethodPost, "/api/v1/payments", map[string]interface{}{
		"order_no": ord.OrderNo, "channel_id": env.ChannelID,
	}, bearerHeaders(userToken))
	require.Equal(t, response.CodeOK, payEnv.StatusCode)
	var payResp struct {
		PaymentID uint `json:"payment_id"`
	}
	require.NoError(t, json.Unmarshal(payEnv.Data, &payResp))
	var payModel paymentdomain.Payment
	require.NoError(t, env.DB.First(&payModel, payResp.PaymentID).Error)

	cbForm := env.EPayMock.BuildCallbackForm(payModel.GatewayOrderNo, payModel.ProviderRef, payModel.Amount.Decimal.StringFixed(2), "TRADE_SUCCESS")

	// 6 协程并发重放同一份有效签名回调
	const workers = 6
	startCh := make(chan struct{})
	var wg sync.WaitGroup
	var successCount atomic.Int32
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-startCh
			rec := env.DoForm(http.MethodPost, "/api/v1/payments/callback", cbForm, nil)
			if rec.Code == http.StatusOK && strings.TrimSpace(rec.Body.String()) == constants.EpayCallbackSuccess {
				successCount.Add(1)
			}
		}()
	}
	close(startCh)
	wg.Wait()
	require.GreaterOrEqual(t, successCount.Load(), int32(1))

	// 再顺序重放 2 次，每次都必须返回 success（网关幂等应答）
	for i := 0; i < 2; i++ {
		rec := env.DoForm(http.MethodPost, "/api/v1/payments/callback", cbForm, nil)
		require.Equal(t, constants.EpayCallbackSuccess, strings.TrimSpace(rec.Body.String()))
	}

	sess := env.WaitForSessionStatus(ord.OrderNo, 5*time.Second, constants.SMSSessionStatusWaitingCode)
	require.NotEmpty(t, sess.CurrentPhone)

	// 等待可能尚未退出的并发异步 goroutine 落稳
	time.Sleep(120 * time.Millisecond)

	var totalSessions int64
	require.NoError(t, env.DB.Model(&smsreceivedomain.Session{}).Where("order_no = ? OR order_no LIKE ?", ord.OrderNo, ord.OrderNo+"-%").Count(&totalSessions).Error)
	require.Equal(t, int64(1), totalSessions, "callback replay must produce exactly 1 sms session")
	require.Equal(t, 1, env.SMSMock.Stats().AcquireCount, "callback replay must acquire SMS number EXACTLY ONCE")
}

// TestConcurrency_ParallelGetOrderSessions_SingleAcquire
// 10 个并发请求同时对刚支付尚未建会话的订单调用 GET /orders/:order_no/sms-sessions（模拟高并发首屏拉起），
// 验证原子建会话 + CAS 抢占保证仅向接码上游购买 1 个号码。
func TestConcurrency_ParallelGetOrderSessions_SingleAcquire(t *testing.T) {
	env := newE2EEnv(t)
	_, adminToken := env.SeedAdmin("conc_get_admin", true)
	_, userToken := env.SeedUser("conc_get_buyer@example.com", "0.00")
	fx := env.setupProviderProductAndSKUs(adminToken, constants.ProductPurchaseMember, 120, 900, 2)

	// 先完成支付，再删掉自动创建的会话（并重置 mock 计数），以精准复现 10 并发冷启动抢占
	orderNo, _, _, _ := env.createOrderAndPayWithMockEPay(userToken, fx.ProductID, fx.USSKUID)
	sess := env.WaitForSessionStatus(orderNo, 5*time.Second, constants.SMSSessionStatusWaitingCode)
	require.NoError(t, env.DB.Unscoped().Where("session_id = ?", sess.ID).Delete(&smsreceivedomain.Attempt{}).Error)
	require.NoError(t, env.DB.Unscoped().Delete(&smsreceivedomain.Session{}, sess.ID).Error)

	beforeAcquires := env.SMSMock.Stats().AcquireCount
	env.SMSMock.SetDelays(50*time.Millisecond, 0, 0)

	const workers = 10
	startCh := make(chan struct{})
	var wg sync.WaitGroup
	var okCount atomic.Int32
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-startCh
			_, res := env.DoJSON(http.MethodGet, fmt.Sprintf("/api/v1/orders/%s/sms-sessions", orderNo), nil, bearerHeaders(userToken))
			if res.StatusCode == response.CodeOK {
				okCount.Add(1)
			}
		}()
	}
	close(startCh)
	wg.Wait()

	require.Equal(t, int32(workers), okCount.Load(), "all 10 concurrent GETs should succeed without 500/lock errors")
	require.Equal(t, beforeAcquires+1, env.SMSMock.Stats().AcquireCount, "10 concurrent cold-start GETs must buy EXACTLY 1 number")

	var sessCount int64
	require.NoError(t, env.DB.Model(&smsreceivedomain.Session{}).Where("order_no = ? OR order_no LIKE ?", orderNo, orderNo+"-%").Count(&sessCount).Error)
	require.Equal(t, int64(1), sessCount)
}

// TestConcurrency_ParallelSwitchNumber_AntiLossSingleWinner
// 8 协程并发点击换号（上游 cancel + acquire 各 40ms 延迟），验证 CAS 状态锁保证：
// 严格只有 1 个请求成功，仅取消 1 次、仅购入 1 个新号（杜绝并发连点双买亏本）。
func TestConcurrency_ParallelSwitchNumber_AntiLossSingleWinner(t *testing.T) {
	env := newE2EEnv(t)
	_, adminToken := env.SeedAdmin("conc_sw_admin", true)
	_, userToken := env.SeedUser("conc_sw_buyer@example.com", "0.00")
	fx := env.setupProviderProductAndSKUs(adminToken, constants.ProductPurchaseMember, 120, 900, 3)

	orderNo, _, _, _ := env.createOrderAndPayWithMockEPay(userToken, fx.ProductID, fx.USSKUID)
	sess := env.WaitForSessionStatus(orderNo, 5*time.Second, constants.SMSSessionStatusWaitingCode)

	// 放过冷却期
	past := time.Now().UTC().Add(-180 * time.Second)
	require.NoError(t, env.DB.Model(&smsreceivedomain.Session{}).Where("id = ?", sess.ID).Update("acquired_at", past).Error)

	// 放大上游网络耗时以充分暴露并发竞争
	env.SMSMock.SetDelays(40*time.Millisecond, 40*time.Millisecond, 10*time.Millisecond)

	const workers = 8
	startCh := make(chan struct{})
	var wg sync.WaitGroup
	var winners, rejected, unexpected atomic.Int32

	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-startCh
			_, res := env.DoJSON(http.MethodPost, fmt.Sprintf("/api/v1/orders/%s/sms-sessions/%d/switch", orderNo, sess.ID), nil, bearerHeaders(userToken))
			switch res.StatusCode {
			case response.CodeOK:
				winners.Add(1)
			case response.CodeBadRequest:
				rejected.Add(1)
			default:
				unexpected.Add(1)
			}
		}()
	}
	close(startCh)
	wg.Wait()

	require.Equal(t, int32(1), winners.Load(), "EXACTLY 1 concurrent switch may succeed")
	require.Equal(t, int32(workers-1), rejected.Load(), "all other concurrent switches must be cleanly rejected with 400")
	require.Equal(t, int32(0), unexpected.Load())

	stats := env.SMSMock.Stats()
	require.Equal(t, 1, stats.CancelCount, "old handle must be canceled EXACTLY ONCE")
	require.Equal(t, 2, stats.AcquireCount, "total acquires must be 1 initial + 1 switched = 2")

	var reloaded smsreceivedomain.Session
	require.NoError(t, env.DB.First(&reloaded, sess.ID).Error)
	require.Equal(t, constants.SMSSessionStatusWaitingCode, reloaded.Status)
	require.Equal(t, 1, reloaded.SwitchCount)
	require.Equal(t, "+15550000002", reloaded.CurrentPhone)
}

// TestConcurrency_SwitchVsCancel_MutuallyExclusive
// 并发同时发起「换号」与「取消」：两者共用 waiting_code -> switching 互斥锁，
// 严格仅一方胜出，绝不会出现既取消又购入新号、或卡死在 switching 的状态破坏。
func TestConcurrency_SwitchVsCancel_MutuallyExclusive(t *testing.T) {
	env := newE2EEnv(t)
	_, adminToken := env.SeedAdmin("conc_sc_admin", true)
	_, userToken := env.SeedUser("conc_sc_buyer@example.com", "0.00")
	fx := env.setupProviderProductAndSKUs(adminToken, constants.ProductPurchaseMember, 120, 900, 2)

	orderNo, _, _, _ := env.createOrderAndPayWithMockEPay(userToken, fx.ProductID, fx.USSKUID)
	sess := env.WaitForSessionStatus(orderNo, 5*time.Second, constants.SMSSessionStatusWaitingCode)

	past := time.Now().UTC().Add(-180 * time.Second)
	require.NoError(t, env.DB.Model(&smsreceivedomain.Session{}).Where("id = ?", sess.ID).Update("acquired_at", past).Error)
	env.SMSMock.SetDelays(40*time.Millisecond, 40*time.Millisecond, 10*time.Millisecond)

	startCh := make(chan struct{})
	var wg sync.WaitGroup
	var swCode, cancelCode int

	wg.Add(2)
	go func() {
		defer wg.Done()
		<-startCh
		_, res := env.DoJSON(http.MethodPost, fmt.Sprintf("/api/v1/orders/%s/sms-sessions/%d/switch", orderNo, sess.ID), nil, bearerHeaders(userToken))
		swCode = res.StatusCode
	}()
	go func() {
		defer wg.Done()
		<-startCh
		_, res := env.DoJSON(http.MethodPost, fmt.Sprintf("/api/v1/orders/%s/sms-sessions/%d/cancel", orderNo, sess.ID), nil, bearerHeaders(userToken))
		cancelCode = res.StatusCode
	}()
	close(startCh)
	wg.Wait()

	// 严格互斥：恰好一方成功，另一方返回 400
	switchWon := swCode == response.CodeOK
	cancelWon := cancelCode == response.CodeOK
	require.NotEqual(t, switchWon, cancelWon, "switch(%d) and cancel(%d) must be strictly mutually exclusive", swCode, cancelCode)

	var reloaded smsreceivedomain.Session
	require.NoError(t, env.DB.First(&reloaded, sess.ID).Error)
	stats := env.SMSMock.Stats()
	if switchWon {
		require.Equal(t, constants.SMSSessionStatusWaitingCode, reloaded.Status)
		require.Equal(t, 1, reloaded.SwitchCount)
		require.Equal(t, 2, stats.AcquireCount)
		require.Equal(t, 1, stats.CancelCount)
	} else {
		require.Equal(t, constants.SMSSessionStatusCanceled, reloaded.Status)
		require.True(t, reloaded.NeedsManualRefund)
		require.Equal(t, 1, stats.AcquireCount)
		require.Equal(t, 1, stats.CancelCount)
	}
}

// TestConcurrency_PollVsSwitch_CodeArrivedInvariant
// 慢轮询 Poll 与换号 Switch 同时并发，且上游此时刚好返回验证码：
// 验证收口状态机不互踩、不取消已来码号码、不购新号、验证码稳定交付。
func TestConcurrency_PollVsSwitch_CodeArrivedInvariant(t *testing.T) {
	env := newE2EEnv(t)
	_, adminToken := env.SeedAdmin("conc_ps_admin", true)
	_, userToken := env.SeedUser("conc_ps_buyer@example.com", "0.00")
	fx := env.setupProviderProductAndSKUs(adminToken, constants.ProductPurchaseMember, 60, 900, 2)

	orderNo, _, _, _ := env.createOrderAndPayWithMockEPay(userToken, fx.ProductID, fx.USSKUID)
	sess := env.WaitForSessionStatus(orderNo, 5*time.Second, constants.SMSSessionStatusWaitingCode)

	past := time.Now().UTC().Add(-120 * time.Second)
	require.NoError(t, env.DB.Model(&smsreceivedomain.Session{}).Where("id = ?", sess.ID).Update("acquired_at", past).Error)

	env.SMSMock.SetHandleStatus(sess.CurrentHandle, "STATUS_OK:778899")
	env.SMSMock.SetDelays(30*time.Millisecond, 30*time.Millisecond, 30*time.Millisecond)

	startCh := make(chan struct{})
	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		<-startCh
		_, _ = env.DoJSON(http.MethodPost, fmt.Sprintf("/api/v1/orders/%s/sms-sessions/%d/poll", orderNo, sess.ID), nil, bearerHeaders(userToken))
	}()
	go func() {
		defer wg.Done()
		<-startCh
		_, _ = env.DoJSON(http.MethodPost, fmt.Sprintf("/api/v1/orders/%s/sms-sessions/%d/switch", orderNo, sess.ID), nil, bearerHeaders(userToken))
	}()
	close(startCh)
	wg.Wait()

	var reloaded smsreceivedomain.Session
	require.NoError(t, env.DB.First(&reloaded, sess.ID).Error)
	require.Equal(t, constants.SMSSessionStatusCompleted, reloaded.Status)
	require.Equal(t, "778899", reloaded.Code)
	require.Equal(t, 1, env.SMSMock.Stats().AcquireCount, "must NOT buy extra number when code arrived during poll/switch race")
	require.Equal(t, 0, env.SMSMock.Stats().CancelCount, "must NOT cancel handle that already delivered a code")
}

// TestConcurrency_ParallelExpire_SingleUpstreamCancel
// 8 个并发请求同时触发已超时会话的过期收口，验证原子 CAS 抢占确保仅通知上游取消 1 次。
func TestConcurrency_ParallelExpire_SingleUpstreamCancel(t *testing.T) {
	env := newE2EEnv(t)
	_, adminToken := env.SeedAdmin("conc_exp_admin", true)
	_, userToken := env.SeedUser("conc_exp_buyer@example.com", "0.00")
	fx := env.setupProviderProductAndSKUs(adminToken, constants.ProductPurchaseMember, 60, 900, 2)

	orderNo, _, _, _ := env.createOrderAndPayWithMockEPay(userToken, fx.ProductID, fx.USSKUID)
	sess := env.WaitForSessionStatus(orderNo, 5*time.Second, constants.SMSSessionStatusWaitingCode)

	past := time.Now().UTC().Add(-30 * time.Second)
	require.NoError(t, env.DB.Model(&smsreceivedomain.Session{}).Where("id = ?", sess.ID).Update("expires_at", past).Error)
	env.SMSMock.SetDelays(0, 40*time.Millisecond, 0)

	const workers = 8
	startCh := make(chan struct{})
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			<-startCh
			if idx%2 == 0 {
				_, _ = env.DoJSON(http.MethodGet, fmt.Sprintf("/api/v1/orders/%s/sms-sessions", orderNo), nil, bearerHeaders(userToken))
			} else {
				_, _ = env.DoJSON(http.MethodPost, fmt.Sprintf("/api/v1/orders/%s/sms-sessions/%d/poll", orderNo, sess.ID), nil, bearerHeaders(userToken))
			}
		}(i)
	}
	close(startCh)
	wg.Wait()

	var reloaded smsreceivedomain.Session
	require.NoError(t, env.DB.First(&reloaded, sess.ID).Error)
	require.Equal(t, constants.SMSSessionStatusExpired, reloaded.Status)
	require.True(t, reloaded.NeedsManualRefund)
	require.Equal(t, 1, env.SMSMock.Stats().CancelCount, "concurrent expiry must invoke upstream Cancel EXACTLY ONCE")
}

// TestIdempotency_SKUSyncAndTerminalOperations
// 验证：
// 1. 国家 SKU 重复同步复用已有 local_sku_id、取消勾选国家自动下架、无重复 SKU；
// 2. 终态会话（completed / canceled）重复轮询/取消不会再次调用上游 API。
func TestIdempotency_SKUSyncAndTerminalOperations(t *testing.T) {
	env := newE2EEnv(t)
	_, adminToken := env.SeedAdmin("idem_sku_admin", true)
	_, userToken := env.SeedUser("idem_sku_buyer@example.com", "0.00")
	fx := env.setupProviderProductAndSKUs(adminToken, constants.ProductPurchaseMember, 60, 900, 2)

	// 1. 再次同步仅勾选 US（取消 ID 与 GB）-> US 复用原 local_sku_id，ID 变为 is_active=false
	active := true
	_, resyncEnv := env.DoJSON(http.MethodPost, fmt.Sprintf("/api/v1/admin/sms/products/%d/sync-skus", fx.ProductID), map[string]interface{}{
		"countries": []map[string]interface{}{
			{
				"country_code":    "187",
				"country_name":    "United States",
				"country_name_zh": "美国",
				"upstream_price":  "1.50",
				"upstream_stock":  60,
				"is_active":       &active,
			},
		},
	}, bearerHeaders(adminToken))
	require.Equal(t, response.CodeOK, resyncEnv.StatusCode)
	var resynced []smsreceivecontract.SyncedSKUResult
	require.NoError(t, json.Unmarshal(resyncEnv.Data, &resynced))
	require.Len(t, resynced, 1)
	require.Equal(t, fx.USSKUID, resynced[0].LocalSKUID, "re-syncing US must reuse existing local SKU ID")

	// 验证 ID SKU 已被自动下架（is_active=false）
	var idBinding smsreceivedomain.SKUBinding
	require.NoError(t, env.DB.Where("product_id = ? AND country_code = ?", fx.ProductID, "6").First(&idBinding).Error)
	require.False(t, idBinding.IsActive)

	// 2. 终态会话重复 Poll 与重复 Cancel 幂等（不额外请求上游）
	orderNo, _, _, _ := env.createOrderAndPayWithMockEPay(userToken, fx.ProductID, fx.USSKUID)
	sess := env.WaitForSessionStatus(orderNo, 5*time.Second, constants.SMSSessionStatusWaitingCode)
	env.SMSMock.SetHandleStatus(sess.CurrentHandle, "STATUS_OK:112233")

	_, pollDone := env.DoJSON(http.MethodPost, fmt.Sprintf("/api/v1/orders/%s/sms-sessions/%d/poll", orderNo, sess.ID), nil, bearerHeaders(userToken))
	require.Equal(t, response.CodeOK, pollDone.StatusCode)

	statsAfterComplete := env.SMSMock.Stats()
	// 再次轮询 completed 会话 -> 直接返回缓存结果，不再请求上游 getStatus
	_, pollAgain := env.DoJSON(http.MethodPost, fmt.Sprintf("/api/v1/orders/%s/sms-sessions/%d/poll", orderNo, sess.ID), nil, bearerHeaders(userToken))
	require.Equal(t, response.CodeOK, pollAgain.StatusCode)
	require.Equal(t, statsAfterComplete.StatusCount, env.SMSMock.Stats().StatusCount, "polling completed session must not hit upstream")

	// 对 completed 会话发起取消 -> 返回 400 且不请求上游 cancel
	_, cancelDone := env.DoJSON(http.MethodPost, fmt.Sprintf("/api/v1/orders/%s/sms-sessions/%d/cancel", orderNo, sess.ID), nil, bearerHeaders(userToken))
	require.Equal(t, response.CodeBadRequest, cancelDone.StatusCode)
	require.Equal(t, statsAfterComplete.CancelCount, env.SMSMock.Stats().CancelCount)
}
