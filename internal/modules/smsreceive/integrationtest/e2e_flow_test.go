package smsreceiveintegration_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/dujiao-next/internal/constants"
	fulfillmentdomain "github.com/dujiao-next/internal/modules/fulfillment/domain"
	orderdomain "github.com/dujiao-next/internal/modules/order/domain"
	paymentdomain "github.com/dujiao-next/internal/modules/payment/domain"
	smsreceivecontract "github.com/dujiao-next/internal/modules/smsreceive/contract"
	smsreceivedomain "github.com/dujiao-next/internal/modules/smsreceive/domain"
	"github.com/dujiao-next/internal/platform/http/response"

	"github.com/shopspring/decimal"
	"github.com/stretchr/testify/require"
)

// TestE2E_UserOrder_MockEPay_AutoAcquire_ConservativeSwitch_ReceiveCode_Deliver
// 覆盖完整会员端到端主链路：
// 渠道创建 -> 余额测试 -> 国家价格拉取与换算 -> 商品绑定与 SKU 同步 -> 下单前置拦截 ->
// Mock EPay 创单 -> 篡改签名回调拦截 -> 真实 MD5 回调触发异步取号 -> 冷却拦截 -> 2s 轮询节流 ->
// 保守换号（EARLY_CANCEL_DENIED 护盘 -> 正常先取消后购新 -> 换号前查码直达交付）-> 订单自动 delivered。
func TestE2E_UserOrder_MockEPay_AutoAcquire_ConservativeSwitch_ReceiveCode_Deliver(t *testing.T) {
	env := newE2EEnv(t)
	_, adminToken := env.SeedAdmin("integration_op", false, "integration")
	_, userToken := env.SeedUser("buyer_e2e@example.com", "100.00")

	// 1. 创建接码渠道、绑定商品并同步国家 SKU
	fx := env.setupProviderProductAndSKUs(adminToken, constants.ProductPurchaseMember, 120, 900, 2)

	// 1a. 测试渠道余额连通性
	_, testEnv := env.DoJSON(http.MethodPost, fmt.Sprintf("/api/v1/admin/sms/providers/%d/test", fx.ProviderID), nil, bearerHeaders(adminToken))
	require.Equal(t, response.CodeOK, testEnv.StatusCode, "test provider failed: %s", testEnv.Msg)
	var balResp struct {
		Balance string `json:"balance"`
	}
	require.NoError(t, json.Unmarshal(testEnv.Data, &balResp))
	require.Equal(t, "128.50", balResp.Balance)

	// 1b. 拉取实时国家与价格换算（汇率 7.2，加价 25%，ceil_01）
	_, countriesEnv := env.DoJSON(http.MethodGet, fmt.Sprintf("/api/v1/admin/sms/providers/%d/countries?service_code=dr", fx.ProviderID), nil, bearerHeaders(adminToken))
	require.Equal(t, response.CodeOK, countriesEnv.StatusCode, "get countries failed: %s", countriesEnv.Msg)
	var offers []smsreceivecontract.CountryOfferView
	require.NoError(t, json.Unmarshal(countriesEnv.Data, &offers))
	require.GreaterOrEqual(t, len(offers), 2)
	offerByCode := make(map[string]smsreceivecontract.CountryOfferView)
	for _, o := range offers {
		offerByCode[o.CountryCode] = o
	}
	// US: 1.20 * 7.2 = 8.64 成本; * 1.25 = 10.80 售价
	require.Equal(t, "10.80", offerByCode["187"].LocalPrice)
	require.Equal(t, 50, offerByCode["187"].TotalCount)
	// ID: 0.40 * 7.2 = 2.88 成本; * 1.25 = 3.60 售价
	require.Equal(t, "3.60", offerByCode["6"].LocalPrice)

	// 2. 下单前置风控与数量/库存校验
	// 2a. 接码商品禁止单次购买 > 1
	_, qtyErrEnv := env.DoJSON(http.MethodPost, "/api/v1/orders", map[string]interface{}{
		"items": []map[string]interface{}{
			{"product_id": fx.ProductID, "sku_id": fx.USSKUID, "quantity": 2},
		},
	}, bearerHeaders(userToken))
	require.Equal(t, response.CodeBadRequest, qtyErrEnv.StatusCode)

	// 2b. 零库存国家（UK）禁止下单
	_, stockErrEnv := env.DoJSON(http.MethodPost, "/api/v1/orders", map[string]interface{}{
		"items": []map[string]interface{}{
			{"product_id": fx.ProductID, "sku_id": fx.GBSKUID, "quantity": 1},
		},
	}, bearerHeaders(userToken))
	require.Equal(t, response.CodeBadRequest, stockErrEnv.StatusCode)

	// 2c. 正常创建 US 接码订单
	_, ordEnv := env.DoJSON(http.MethodPost, "/api/v1/orders", map[string]interface{}{
		"items": []map[string]interface{}{
			{"product_id": fx.ProductID, "sku_id": fx.USSKUID, "quantity": 1},
		},
	}, bearerHeaders(userToken))
	require.Equal(t, response.CodeOK, ordEnv.StatusCode, "create order failed: %s", ordEnv.Msg)
	var createdOrd struct {
		OrderNo     string `json:"order_no"`
		Status      string `json:"status"`
		TotalAmount string `json:"total_amount"`
	}
	require.NoError(t, json.Unmarshal(ordEnv.Data, &createdOrd))
	require.Equal(t, constants.OrderStatusPendingPayment, createdOrd.Status)
	require.Equal(t, "10.80", createdOrd.TotalAmount)

	// 3. 发起 Mock EPay 支付
	_, payEnv := env.DoJSON(http.MethodPost, "/api/v1/payments", map[string]interface{}{
		"order_no":   createdOrd.OrderNo,
		"channel_id": env.ChannelID,
	}, bearerHeaders(userToken))
	require.Equal(t, response.CodeOK, payEnv.StatusCode, "create payment failed: %s", payEnv.Msg)
	require.Equal(t, 1, env.EPayMock.CreateCount())

	var payResp struct {
		PaymentID uint   `json:"payment_id"`
		PayURL    string `json:"pay_url"`
	}
	require.NoError(t, json.Unmarshal(payEnv.Data, &payResp))
	require.NotZero(t, payResp.PaymentID)
	require.Contains(t, payResp.PayURL, env.EPayMock.URL())

	var payModel paymentdomain.Payment
	require.NoError(t, env.DB.First(&payModel, payResp.PaymentID).Error)

	// 3a. 支付安全防篡改：伪造签名、跨商户 pid、篡改金额均必须拒绝（"fail"）且 0 取号
	badSignForm := env.EPayMock.BuildCallbackForm(payModel.GatewayOrderNo, payModel.ProviderRef, "10.80", "TRADE_SUCCESS")
	badSignForm.Set("sign", "00000000000000000000000000000000")
	rec := env.DoForm(http.MethodPost, "/api/v1/payments/callback", badSignForm, nil)
	require.Equal(t, constants.EpayCallbackFail, strings.TrimSpace(rec.Body.String()))

	badAmountForm := env.EPayMock.BuildCallbackForm(payModel.GatewayOrderNo, payModel.ProviderRef, "0.01", "TRADE_SUCCESS")
	rec = env.DoForm(http.MethodPost, "/api/v1/payments/callback", badAmountForm, nil)
	require.Equal(t, constants.EpayCallbackFail, strings.TrimSpace(rec.Body.String()))

	badPIDForm := env.EPayMock.BuildCallbackForm(payModel.GatewayOrderNo, payModel.ProviderRef, "10.80", "TRADE_SUCCESS")
	badPIDForm.Set("pid", "9999")
	rec = env.DoForm(http.MethodPost, "/api/v1/payments/callback", badPIDForm, nil)
	require.Equal(t, constants.EpayCallbackFail, strings.TrimSpace(rec.Body.String()))
	require.Equal(t, 0, env.SMSMock.Stats().AcquireCount, "tampered payment callback must never acquire SMS number")

	// 3b. 真实 MD5 签名回调 -> 支付成功 -> 异步触发自动取号
	validForm := env.EPayMock.BuildCallbackForm(payModel.GatewayOrderNo, payModel.ProviderRef, "10.80", "TRADE_SUCCESS")
	rec = env.DoForm(http.MethodPost, "/api/v1/payments/callback", validForm, nil)
	require.Equal(t, http.StatusOK, rec.Code)
	require.Equal(t, constants.EpayCallbackSuccess, strings.TrimSpace(rec.Body.String()))

	// 等待异步 EnsureForOrder 完成取号
	sess := env.WaitForSessionStatus(createdOrd.OrderNo, 5*time.Second, constants.SMSSessionStatusWaitingCode)
	require.Equal(t, "ACT-0001", sess.CurrentHandle)
	require.Equal(t, "+15550000001", sess.CurrentPhone)
	require.Equal(t, 1, env.SMSMock.Stats().AcquireCount)
	// 验证 maxPrice / providerIds 均透传给上游
	require.Equal(t, "2.00", env.SMSMock.Stats().LastAcquireQuery.Get("maxPrice"))
	require.Equal(t, "10", env.SMSMock.Stats().LastAcquireQuery.Get("providerIds"))

	// 4. 会员查看接码会话列表
	_, listEnv := env.DoJSON(http.MethodGet, fmt.Sprintf("/api/v1/orders/%s/sms-sessions", createdOrd.OrderNo), nil, bearerHeaders(userToken))
	require.Equal(t, response.CodeOK, listEnv.StatusCode)
	var views []smsreceivecontract.SessionView
	require.NoError(t, json.Unmarshal(listEnv.Data, &views))
	require.Len(t, views, 1)
	require.Equal(t, "+15550000001", views[0].PhoneNumber)
	require.Equal(t, constants.SMSSessionStatusWaitingCode, views[0].Status)
	require.False(t, views[0].CanSwitch, "cooldown just started, switch must be disabled")
	require.Greater(t, views[0].CooldownRemainingSec, 0)
	require.Equal(t, 2, views[0].RemainingSwitches)

	// 4a. 2 秒轮询节流：连续两次 poll 只向上游发一次 getStatus
	beforePollCount := env.SMSMock.Stats().StatusCount
	_, poll1 := env.DoJSON(http.MethodPost, fmt.Sprintf("/api/v1/orders/%s/sms-sessions/%d/poll", createdOrd.OrderNo, sess.ID), nil, bearerHeaders(userToken))
	require.Equal(t, response.CodeOK, poll1.StatusCode)
	_, poll2 := env.DoJSON(http.MethodPost, fmt.Sprintf("/api/v1/orders/%s/sms-sessions/%d/poll", createdOrd.OrderNo, sess.ID), nil, bearerHeaders(userToken))
	require.Equal(t, response.CodeOK, poll2.StatusCode)
	require.Equal(t, beforePollCount+1, env.SMSMock.Stats().StatusCount, "second poll within 2s must be throttled")

	// 5. 保守换号全分支测试
	// 5a. 冷却期内换号被拒绝，0 新增买号
	_, coolEnv := env.DoJSON(http.MethodPost, fmt.Sprintf("/api/v1/orders/%s/sms-sessions/%d/switch", createdOrd.OrderNo, sess.ID), nil, bearerHeaders(userToken))
	require.Equal(t, response.CodeBadRequest, coolEnv.StatusCode)
	require.Equal(t, 1, env.SMSMock.Stats().AcquireCount)

	// 快进 acquired_at 超过 120s 冷却期
	pastCooldown := time.Now().UTC().Add(-180 * time.Second)
	require.NoError(t, env.DB.Model(&smsreceivedomain.Session{}).Where("id = ?", sess.ID).Update("acquired_at", pastCooldown).Error)

	// 5b. 模拟上游拒绝取消（EARLY_CANCEL_DENIED）：必须保留旧号、禁止购新号（不亏本！）
	env.SMSMock.SetHandleCancelResp("ACT-0001", "EARLY_CANCEL_DENIED")
	_, denyEnv := env.DoJSON(http.MethodPost, fmt.Sprintf("/api/v1/orders/%s/sms-sessions/%d/switch", createdOrd.OrderNo, sess.ID), nil, bearerHeaders(userToken))
	require.Equal(t, response.CodeBadRequest, denyEnv.StatusCode)
	require.Equal(t, 1, env.SMSMock.Stats().AcquireCount, "EARLY_CANCEL_DENIED must never buy a second number")
	var reloaded smsreceivedomain.Session
	require.NoError(t, env.DB.First(&reloaded, sess.ID).Error)
	require.Equal(t, constants.SMSSessionStatusWaitingCode, reloaded.Status)
	require.Equal(t, "ACT-0001", reloaded.CurrentHandle)
	require.Equal(t, 0, reloaded.SwitchCount)

	// 5c. 上游允许取消（ACCESS_CANCEL）：先取消旧号，再购入新号 #2
	env.SMSMock.SetHandleCancelResp("ACT-0001", "ACCESS_CANCEL")
	_, swEnv := env.DoJSON(http.MethodPost, fmt.Sprintf("/api/v1/orders/%s/sms-sessions/%d/switch", createdOrd.OrderNo, sess.ID), nil, bearerHeaders(userToken))
	require.Equal(t, response.CodeOK, swEnv.StatusCode, "switch failed: %s", swEnv.Msg)
	var swView smsreceivecontract.SessionView
	require.NoError(t, json.Unmarshal(swEnv.Data, &swView))
	require.Equal(t, constants.SMSSessionStatusWaitingCode, swView.Status)
	require.Equal(t, "+15550000002", swView.PhoneNumber)
	require.Equal(t, 1, swView.SwitchCount)
	require.Equal(t, 1, swView.RemainingSwitches)
	require.Equal(t, 2, env.SMSMock.Stats().AcquireCount)
	require.Equal(t, []string{"ACT-0001", "ACT-0001"}, env.SMSMock.Stats().CanceledHandles)

	var attempts []smsreceivedomain.Attempt
	require.NoError(t, env.DB.Where("session_id = ?", sess.ID).Order("sequence ASC").Find(&attempts).Error)
	require.Len(t, attempts, 2)
	require.Equal(t, constants.SMSAttemptStatusCanceled, attempts[0].Status)
	require.Equal(t, constants.SMSAttemptStatusActive, attempts[1].Status)

	// 5d. 换号前查码保护：快进新号冷却期后，模拟号码 #2 已经收到短信验证码 -> 换号应直接交付而不取消、不购 #3！
	require.NoError(t, env.DB.Model(&smsreceivedomain.Session{}).Where("id = ?", sess.ID).Update("acquired_at", pastCooldown).Error)
	env.SMSMock.SetHandleStatus("ACT-0002", "STATUS_OK:Your OpenAI verification code is 849201")
	cancelBefore := env.SMSMock.Stats().CancelCount

	_, swDeliverEnv := env.DoJSON(http.MethodPost, fmt.Sprintf("/api/v1/orders/%s/sms-sessions/%d/switch", createdOrd.OrderNo, sess.ID), nil, bearerHeaders(userToken))
	require.Equal(t, response.CodeOK, swDeliverEnv.StatusCode, "switch-deliver failed: %s", swDeliverEnv.Msg)
	var finalView smsreceivecontract.SessionView
	require.NoError(t, json.Unmarshal(swDeliverEnv.Data, &finalView))
	require.Equal(t, constants.SMSSessionStatusCompleted, finalView.Status)
	require.Equal(t, "849201", finalView.Code)
	require.Equal(t, "+15550000002", finalView.PhoneNumber)
	require.Equal(t, 2, env.SMSMock.Stats().AcquireCount, "must NOT buy phone #3 when code already arrived")
	require.Equal(t, cancelBefore, env.SMSMock.Stats().CancelCount, "must NOT cancel phone #2 when code already arrived")
	require.Equal(t, []string{"ACT-0002"}, env.SMSMock.Stats().CompletedHandles)

	// 6. 验证父订单与交付记录已自动流转到 delivered 并持久化手机号 + 验证码
	var parentOrder orderdomain.Order
	require.NoError(t, env.DB.Preload("Children").Where("order_no = ?", createdOrd.OrderNo).First(&parentOrder).Error)
	require.Equal(t, constants.OrderStatusDelivered, parentOrder.Status)

	targetOrderID := parentOrder.ID
	if len(parentOrder.Children) > 0 {
		require.Equal(t, constants.OrderStatusDelivered, parentOrder.Children[0].Status)
		targetOrderID = parentOrder.Children[0].ID
	}
	var ful fulfillmentdomain.Fulfillment
	require.NoError(t, env.DB.Where("order_id = ?", targetOrderID).First(&ful).Error)
	require.Equal(t, constants.FulfillmentStatusDelivered, ful.Status)
	require.Contains(t, ful.Payload, "+15550000002")
	require.Contains(t, ful.Payload, "849201")
}

// TestE2E_GuestOrder_MockEPay_FullFlow_And_EmailNormalization
// 覆盖游客完整全链路：游客下单 -> 游客发起 Mock EPay 支付 -> MD5 签名回调 ->
// 大写/空格邮箱凭证查询接码会话 -> 手动 Poll 收到验证码 -> 订单自动交付。
func TestE2E_GuestOrder_MockEPay_FullFlow_And_EmailNormalization(t *testing.T) {
	env := newE2EEnv(t)
	_, adminToken := env.SeedAdmin("super_admin_guest", true)
	fx := env.setupProviderProductAndSKUs(adminToken, constants.ProductPurchaseGuest, 120, 900, 2)

	guestEmail := "guest.buyer@example.com"
	guestPassword := "GuestPass123!"

	// 1. 游客下单（印尼 SKU）
	_, ordEnv := env.DoJSON(http.MethodPost, "/api/v1/guest/orders", map[string]interface{}{
		"email":          guestEmail,
		"order_password": guestPassword,
		"items": []map[string]interface{}{
			{"product_id": fx.ProductID, "sku_id": fx.IDSKUID, "quantity": 1},
		},
	}, nil)
	require.Equal(t, response.CodeOK, ordEnv.StatusCode, "guest order create failed: %s", ordEnv.Msg)
	var ord struct {
		OrderNo string `json:"order_no"`
	}
	require.NoError(t, json.Unmarshal(ordEnv.Data, &ord))
	require.NotEmpty(t, ord.OrderNo)

	// 2. 游客发起 Mock EPay 支付
	_, payEnv := env.DoJSON(http.MethodPost, "/api/v1/guest/payments", map[string]interface{}{
		"order_no":   ord.OrderNo,
		"channel_id": env.ChannelID,
	}, guestHeaders(guestEmail, guestPassword))
	require.Equal(t, response.CodeOK, payEnv.StatusCode, "guest payment create failed: %s", payEnv.Msg)
	var payResp struct {
		PaymentID uint `json:"payment_id"`
	}
	require.NoError(t, json.Unmarshal(payEnv.Data, &payResp))

	var payModel paymentdomain.Payment
	require.NoError(t, env.DB.First(&payModel, payResp.PaymentID).Error)

	// 3. 发送签名回调完成支付
	cbForm := env.EPayMock.BuildCallbackForm(payModel.GatewayOrderNo, payModel.ProviderRef, payModel.Amount.Decimal.StringFixed(2), "TRADE_SUCCESS")
	rec := env.DoForm(http.MethodPost, "/api/v1/payments/callback", cbForm, nil)
	require.Equal(t, constants.EpayCallbackSuccess, strings.TrimSpace(rec.Body.String()))

	sess := env.WaitForSessionStatus(ord.OrderNo, 5*time.Second, constants.SMSSessionStatusWaitingCode)
	require.Equal(t, "+628120000001", sess.CurrentPhone)

	// 4. 使用大小写混排与前后空格邮箱查询（验证邮箱归一化修复）
	noisyHeaders := guestHeaders("  Guest.Buyer@EXAMPLE.com  ", " "+guestPassword+" ")
	_, listEnv := env.DoJSON(http.MethodGet, fmt.Sprintf("/api/v1/guest/orders/%s/sms-sessions", ord.OrderNo), nil, noisyHeaders)
	require.Equal(t, response.CodeOK, listEnv.StatusCode, "guest list with normalized email failed: %s", listEnv.Msg)
	var views []smsreceivecontract.SessionView
	require.NoError(t, json.Unmarshal(listEnv.Data, &views))
	require.Len(t, views, 1)
	require.Equal(t, "+628120000001", views[0].PhoneNumber)

	// 5. 模拟短信到达，游客手动 Poll 收码并触发交付
	env.SMSMock.SetHandleStatus(sess.CurrentHandle, "STATUS_OK:556677")
	_, pollEnv := env.DoJSON(http.MethodPost, fmt.Sprintf("/api/v1/guest/orders/%s/sms-sessions/%d/poll", ord.OrderNo, sess.ID), nil, noisyHeaders)
	require.Equal(t, response.CodeOK, pollEnv.StatusCode, "guest poll failed: %s", pollEnv.Msg)
	var view smsreceivecontract.SessionView
	require.NoError(t, json.Unmarshal(pollEnv.Data, &view))
	require.Equal(t, constants.SMSSessionStatusCompleted, view.Status)
	require.Equal(t, "556677", view.Code)
	require.Equal(t, 1, env.SMSMock.Stats().CompleteCount)

	var parentOrder orderdomain.Order
	require.NoError(t, env.DB.Where("order_no = ?", ord.OrderNo).First(&parentOrder).Error)
	require.Equal(t, constants.OrderStatusDelivered, parentOrder.Status)
}

// TestE2E_Cancel_Expire_FailedRetry_SwitchLimit_And_ProviderDeleteGuard
// 覆盖全部异常与边界业务路径：取消不自动退款、超时过期标记、初始取号失败与后台人工重试、换号次数上限、渠道删除保护。
func TestE2E_Cancel_Expire_FailedRetry_SwitchLimit_And_ProviderDeleteGuard(t *testing.T) {
	t.Run("Cancel_MarksManualRefundOnly_NoAutoWalletRefund", func(t *testing.T) {
		env := newE2EEnv(t)
		_, adminToken := env.SeedAdmin("admin_cancel", true)
		user, userToken := env.SeedUser("cancel_user@example.com", "50.00")
		fx := env.setupProviderProductAndSKUs(adminToken, constants.ProductPurchaseMember, 120, 900, 2)

		orderNo, _, _, _ := env.createOrderAndPayWithMockEPay(userToken, fx.ProductID, fx.USSKUID)
		sess := env.WaitForSessionStatus(orderNo, 5*time.Second, constants.SMSSessionStatusWaitingCode)

		// 冷却期内取消必须拒绝
		_, earlyCancel := env.DoJSON(http.MethodPost, fmt.Sprintf("/api/v1/orders/%s/sms-sessions/%d/cancel", orderNo, sess.ID), nil, bearerHeaders(userToken))
		require.Equal(t, response.CodeBadRequest, earlyCancel.StatusCode)

		// 快进过冷却期后取消
		pastCooldown := time.Now().UTC().Add(-180 * time.Second)
		require.NoError(t, env.DB.Model(&smsreceivedomain.Session{}).Where("id = ?", sess.ID).Update("acquired_at", pastCooldown).Error)

		_, cancelEnv := env.DoJSON(http.MethodPost, fmt.Sprintf("/api/v1/orders/%s/sms-sessions/%d/cancel", orderNo, sess.ID), nil, bearerHeaders(userToken))
		require.Equal(t, response.CodeOK, cancelEnv.StatusCode, "cancel failed: %s", cancelEnv.Msg)
		var view smsreceivecontract.SessionView
		require.NoError(t, json.Unmarshal(cancelEnv.Data, &view))
		require.Equal(t, constants.SMSSessionStatusCanceled, view.Status)
		require.True(t, view.NeedsManualRefund)
		require.Equal(t, 1, env.SMSMock.Stats().CancelCount)

		// 核心资金不变量：取消绝不自动退回钱包，余额仍精确为 50.00
		require.True(t, env.WalletBalance(user.ID).Equal(decimal.RequireFromString("50.00")))
	})

	t.Run("Expire_MarksManualRefundOnly_CancelsUpstreamOnce", func(t *testing.T) {
		env := newE2EEnv(t)
		_, adminToken := env.SeedAdmin("admin_expire", true)
		user, userToken := env.SeedUser("expire_user@example.com", "30.00")
		fx := env.setupProviderProductAndSKUs(adminToken, constants.ProductPurchaseMember, 120, 900, 2)

		orderNo, _, _, _ := env.createOrderAndPayWithMockEPay(userToken, fx.ProductID, fx.USSKUID)
		sess := env.WaitForSessionStatus(orderNo, 5*time.Second, constants.SMSSessionStatusWaitingCode)

		// 将过期时间回拨到过去
		past := time.Now().UTC().Add(-10 * time.Second)
		require.NoError(t, env.DB.Model(&smsreceivedomain.Session{}).Where("id = ?", sess.ID).Update("expires_at", past).Error)

		_, listEnv := env.DoJSON(http.MethodGet, fmt.Sprintf("/api/v1/orders/%s/sms-sessions", orderNo), nil, bearerHeaders(userToken))
		require.Equal(t, response.CodeOK, listEnv.StatusCode)
		var views []smsreceivecontract.SessionView
		require.NoError(t, json.Unmarshal(listEnv.Data, &views))
		require.Len(t, views, 1)
		require.Equal(t, constants.SMSSessionStatusExpired, views[0].Status)
		require.True(t, views[0].NeedsManualRefund)
		require.Equal(t, 1, env.SMSMock.Stats().CancelCount)
		require.True(t, env.WalletBalance(user.ID).Equal(decimal.RequireFromString("30.00")))
	})

	t.Run("InitialAcquireFailed_AdminFilterAndManualRetrySucceeds", func(t *testing.T) {
		env := newE2EEnv(t)
		_, adminToken := env.SeedAdmin("admin_retry", false, "integration")
		_, userToken := env.SeedUser("retry_user@example.com", "0.00")
		fx := env.setupProviderProductAndSKUs(adminToken, constants.ProductPurchaseMember, 120, 900, 2)

		// 模拟上游无号
		env.SMSMock.SetAcquireError("NO_NUMBERS")
		orderNo, _, _, _ := env.createOrderAndPayWithMockEPay(userToken, fx.ProductID, fx.USSKUID)
		sess := env.WaitForSessionStatus(orderNo, 5*time.Second, constants.SMSSessionStatusFailed)
		require.True(t, sess.NeedsManualRefund)

		// 买家刷新会话列表不应自动疯狂重试 failed 会话
		_, buyerList := env.DoJSON(http.MethodGet, fmt.Sprintf("/api/v1/orders/%s/sms-sessions", orderNo), nil, bearerHeaders(userToken))
		require.Equal(t, response.CodeOK, buyerList.StatusCode)
		var buyerViews []smsreceivecontract.SessionView
		require.NoError(t, json.Unmarshal(buyerList.Data, &buyerViews))
		require.Len(t, buyerViews, 1)
		require.Equal(t, constants.SMSSessionStatusFailed, buyerViews[0].Status)
		require.Equal(t, 0, env.SMSMock.Stats().AcquireCount)

		// 后台按 needs_manual_refund=true 可筛选出异常单
		_, adminList := env.DoJSON(http.MethodGet, "/api/v1/admin/sms/sessions?needs_manual_refund=true", nil, bearerHeaders(adminToken))
		require.Equal(t, response.CodeOK, adminList.StatusCode)
		var adminSessions []smsreceivedomain.Session
		require.NoError(t, json.Unmarshal(adminList.Data, &adminSessions))
		require.Len(t, adminSessions, 1)
		require.Equal(t, sess.ID, adminSessions[0].ID)

		// 上游补货后，后台人工点击重试取号 -> 恢复 waiting_code 并清除人工退款标记
		env.SMSMock.SetAcquireError("")
		_, retryEnv := env.DoJSON(http.MethodPost, fmt.Sprintf("/api/v1/admin/sms/sessions/%d/retry", sess.ID), nil, bearerHeaders(adminToken))
		require.Equal(t, response.CodeOK, retryEnv.StatusCode, "admin retry failed: %s", retryEnv.Msg)
		var retried smsreceivedomain.Session
		require.NoError(t, json.Unmarshal(retryEnv.Data, &retried))
		require.Equal(t, constants.SMSSessionStatusWaitingCode, retried.Status)
		require.False(t, retried.NeedsManualRefund)
		require.Equal(t, "+15550000001", retried.CurrentPhone)
		require.Equal(t, 1, env.SMSMock.Stats().AcquireCount)
	})

	t.Run("SwitchLimitExceeded_And_ProviderDeleteProtection", func(t *testing.T) {
		env := newE2EEnv(t)
		_, adminToken := env.SeedAdmin("admin_limit", false, "integration")
		_, userToken := env.SeedUser("limit_user@example.com", "0.00")
		// max_switches = 1
		fx := env.setupProviderProductAndSKUs(adminToken, constants.ProductPurchaseMember, 60, 900, 1)

		// 已绑定商品的渠道禁止删除
		_, delEnv := env.DoJSON(http.MethodDelete, fmt.Sprintf("/api/v1/admin/sms/providers/%d", fx.ProviderID), nil, bearerHeaders(adminToken))
		require.Equal(t, response.CodeBadRequest, delEnv.StatusCode)

		orderNo, _, _, _ := env.createOrderAndPayWithMockEPay(userToken, fx.ProductID, fx.USSKUID)
		sess := env.WaitForSessionStatus(orderNo, 5*time.Second, constants.SMSSessionStatusWaitingCode)

		past := time.Now().UTC().Add(-120 * time.Second)
		require.NoError(t, env.DB.Model(&smsreceivedomain.Session{}).Where("id = ?", sess.ID).Update("acquired_at", past).Error)

		// 第 1 次换号成功
		_, sw1 := env.DoJSON(http.MethodPost, fmt.Sprintf("/api/v1/orders/%s/sms-sessions/%d/switch", orderNo, sess.ID), nil, bearerHeaders(userToken))
		require.Equal(t, response.CodeOK, sw1.StatusCode)

		// 再次过冷却后第 2 次换号被上限拦截
		require.NoError(t, env.DB.Model(&smsreceivedomain.Session{}).Where("id = ?", sess.ID).Update("acquired_at", past).Error)
		_, sw2 := env.DoJSON(http.MethodPost, fmt.Sprintf("/api/v1/orders/%s/sms-sessions/%d/switch", orderNo, sess.ID), nil, bearerHeaders(userToken))
		require.Equal(t, response.CodeBadRequest, sw2.StatusCode)
		require.Equal(t, 2, env.SMSMock.Stats().AcquireCount)
	})
}
