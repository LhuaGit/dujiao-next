package smsreceiveintegration_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/dujiao-next/internal/constants"
	orderdomain "github.com/dujiao-next/internal/modules/order/domain"
	paymentdomain "github.com/dujiao-next/internal/modules/payment/domain"
	smsreceivedomain "github.com/dujiao-next/internal/modules/smsreceive/domain"
	"github.com/dujiao-next/internal/platform/http/response"

	"github.com/stretchr/testify/require"
)

// TestSecurity_VerticalPrivilegeEscalation_AdminRBAC
// 验证后台接码接口的垂直越权防护：
// - 未认证 / 伪造 Token / 前台用户 JWT 访问后台接口 -> 401
// - readonly_auditor / operations / finance 访问接码渠道与会话 -> 403
// - support 仅允许只读会话列表与详情，禁止写操作（poll/retry/cancel）和渠道/绑定配置 -> 403
// - integration 角色具备接码全量管理与运维权限 -> 200 (status_code=0)
func TestSecurity_VerticalPrivilegeEscalation_AdminRBAC(t *testing.T) {
	env := newE2EEnv(t)
	_, superToken := env.SeedAdmin("sec_super", true)
	_, integrationToken := env.SeedAdmin("sec_integration", false, "integration")
	_, supportToken := env.SeedAdmin("sec_support", false, "support")
	_, operationsToken := env.SeedAdmin("sec_operations", false, "operations")
	_, financeToken := env.SeedAdmin("sec_finance", false, "finance")
	_, auditorToken := env.SeedAdmin("sec_auditor", false, "readonly_auditor")
	_, userToken := env.SeedUser("sec_regular_user@example.com", "0.00")

	fx := env.setupProviderProductAndSKUs(superToken, constants.ProductPurchaseMember, 60, 900, 2)
	orderNo, _, _, _ := env.createOrderAndPayWithMockEPay(userToken, fx.ProductID, fx.USSKUID)
	sess := env.WaitForSessionStatus(orderNo, 5*time.Second, constants.SMSSessionStatusWaitingCode)

	// 1. 未认证 / 无效 Token / 普通前台用户 Token 访问后台接码接口 -> 401
	unauthCases := []struct {
		name    string
		headers map[string]string
	}{
		{"no_token", nil},
		{"malformed_token", bearerHeaders("not-a-valid-jwt")},
		{"storefront_user_jwt", bearerHeaders(userToken)},
	}
	for _, tc := range unauthCases {
		t.Run("unauthenticated_"+tc.name, func(t *testing.T) {
			_, e1 := env.DoJSON(http.MethodGet, "/api/v1/admin/sms/providers", nil, tc.headers)
			require.Equal(t, response.CodeUnauthorized, e1.StatusCode)
			_, e2 := env.DoJSON(http.MethodGet, "/api/v1/admin/sms/sessions", nil, tc.headers)
			require.Equal(t, response.CodeUnauthorized, e2.StatusCode)
			_, e3 := env.DoJSON(http.MethodPost, fmt.Sprintf("/api/v1/admin/sms/sessions/%d/cancel", sess.ID), nil, tc.headers)
			require.Equal(t, response.CodeUnauthorized, e3.StatusCode)
		})
	}

	// 2. 非授权内置角色（readonly_auditor / operations / finance）禁止访问任何接码接口 -> 403
	deniedRoles := map[string]string{
		"readonly_auditor": auditorToken,
		"operations":       operationsToken,
		"finance":          financeToken,
	}
	for roleName, tok := range deniedRoles {
		t.Run("forbidden_role_"+roleName, func(t *testing.T) {
			endpoints := [][2]string{
				{http.MethodGet, "/api/v1/admin/sms/presets"},
				{http.MethodGet, "/api/v1/admin/sms/providers"},
				{http.MethodGet, fmt.Sprintf("/api/v1/admin/sms/providers/%d", fx.ProviderID)},
				{http.MethodPost, "/api/v1/admin/sms/providers"},
				{http.MethodPost, fmt.Sprintf("/api/v1/admin/sms/providers/%d/test", fx.ProviderID)},
				{http.MethodGet, fmt.Sprintf("/api/v1/admin/sms/products/%d/binding", fx.ProductID)},
				{http.MethodPut, fmt.Sprintf("/api/v1/admin/sms/products/%d/binding", fx.ProductID)},
				{http.MethodPost, fmt.Sprintf("/api/v1/admin/sms/products/%d/sync-skus", fx.ProductID)},
				{http.MethodPost, fmt.Sprintf("/api/v1/admin/sms/products/%d/sync-tiers", fx.ProductID)},
				{http.MethodGet, "/api/v1/admin/sms/sessions"},
				{http.MethodGet, fmt.Sprintf("/api/v1/admin/sms/sessions/%d", sess.ID)},
				{http.MethodPost, fmt.Sprintf("/api/v1/admin/sms/sessions/%d/poll", sess.ID)},
				{http.MethodPost, fmt.Sprintf("/api/v1/admin/sms/sessions/%d/retry", sess.ID)},
				{http.MethodPost, fmt.Sprintf("/api/v1/admin/sms/sessions/%d/cancel", sess.ID)},
			}
			for _, ep := range endpoints {
				_, res := env.DoJSON(ep[0], ep[1], map[string]interface{}{}, bearerHeaders(tok))
				require.Equal(t, response.CodeForbidden, res.StatusCode, "role %s must be forbidden on %s %s", roleName, ep[0], ep[1])
			}
		})
	}

	// 3. support 角色：仅可读会话列表与详情，禁止写操作与渠道管理
	t.Run("support_readonly_sessions_only", func(t *testing.T) {
		_, listRes := env.DoJSON(http.MethodGet, "/api/v1/admin/sms/sessions", nil, bearerHeaders(supportToken))
		require.Equal(t, response.CodeOK, listRes.StatusCode)
		_, detailRes := env.DoJSON(http.MethodGet, fmt.Sprintf("/api/v1/admin/sms/sessions/%d", sess.ID), nil, bearerHeaders(supportToken))
		require.Equal(t, response.CodeOK, detailRes.StatusCode)

		forbiddenForSupport := [][2]string{
			{http.MethodGet, "/api/v1/admin/sms/providers"},
			{http.MethodPost, "/api/v1/admin/sms/providers"},
			{http.MethodPut, fmt.Sprintf("/api/v1/admin/sms/products/%d/binding", fx.ProductID)},
			{http.MethodPost, fmt.Sprintf("/api/v1/admin/sms/products/%d/sync-skus", fx.ProductID)},
			{http.MethodPost, fmt.Sprintf("/api/v1/admin/sms/products/%d/sync-tiers", fx.ProductID)},
			{http.MethodPost, fmt.Sprintf("/api/v1/admin/sms/sessions/%d/poll", sess.ID)},
			{http.MethodPost, fmt.Sprintf("/api/v1/admin/sms/sessions/%d/retry", sess.ID)},
			{http.MethodPost, fmt.Sprintf("/api/v1/admin/sms/sessions/%d/cancel", sess.ID)},
		}
		for _, ep := range forbiddenForSupport {
			_, res := env.DoJSON(ep[0], ep[1], map[string]interface{}{}, bearerHeaders(supportToken))
			require.Equal(t, response.CodeForbidden, res.StatusCode, "support must be forbidden on %s %s", ep[0], ep[1])
		}
	})

	// 4. integration 角色：允许管理渠道与会话运维
	t.Run("integration_role_authorized", func(t *testing.T) {
		_, provList := env.DoJSON(http.MethodGet, "/api/v1/admin/sms/providers", nil, bearerHeaders(integrationToken))
		require.Equal(t, response.CodeOK, provList.StatusCode)
		_, sessList := env.DoJSON(http.MethodGet, "/api/v1/admin/sms/sessions", nil, bearerHeaders(integrationToken))
		require.Equal(t, response.CodeOK, sessList.StatusCode)
		_, pollRes := env.DoJSON(http.MethodPost, fmt.Sprintf("/api/v1/admin/sms/sessions/%d/poll", sess.ID), nil, bearerHeaders(integrationToken))
		require.Equal(t, response.CodeOK, pollRes.StatusCode)
	})
}

// TestSecurity_HorizontalPrivilegeEscalation_IDOR
// 验证前台水平越权（IDOR）、跨单 session_id 注入、游客与会员交叉访问、已退款订单防继续操作。
func TestSecurity_HorizontalPrivilegeEscalation_IDOR(t *testing.T) {
	env := newE2EEnv(t)
	_, adminToken := env.SeedAdmin("idor_admin", true)
	userA, tokenA := env.SeedUser("alice_idor@example.com", "0.00")
	_, tokenB := env.SeedUser("bob_idor@example.com", "0.00")

	memberFx := env.setupProviderProductAndSKUs(adminToken, constants.ProductPurchaseMember, 60, 900, 2)
	guestFx := env.setupProviderProductAndSKUs(adminToken, constants.ProductPurchaseGuest, 60, 900, 2)

	// User A 购买 2 个订单：OrderA1 (SessA1), OrderA2 (SessA2)
	orderA1, _, _, _ := env.createOrderAndPayWithMockEPay(tokenA, memberFx.ProductID, memberFx.USSKUID)
	sessA1 := env.WaitForSessionStatus(orderA1, 5*time.Second, constants.SMSSessionStatusWaitingCode)
	orderA2, _, _, _ := env.createOrderAndPayWithMockEPay(tokenA, memberFx.ProductID, memberFx.USSKUID)
	sessA2 := env.WaitForSessionStatus(orderA2, 5*time.Second, constants.SMSSessionStatusWaitingCode)

	// 放过冷却期，确保如果存在越权漏洞，switch/cancel 会真的触发上游动作
	past := time.Now().UTC().Add(-120 * time.Second)
	require.NoError(t, env.DB.Model(&smsreceivedomain.Session{}).Where("id IN ?", []uint{sessA1.ID, sessA2.ID}).Update("acquired_at", past).Error)

	// 创建游客订单 GuestA
	guestEmail := "guest_a@example.com"
	guestPass := "GuestSecret99!"
	_, gOrdEnv := env.DoJSON(http.MethodPost, "/api/v1/guest/orders", map[string]interface{}{
		"email":          guestEmail,
		"order_password": guestPass,
		"items":          []map[string]interface{}{{"product_id": guestFx.ProductID, "sku_id": guestFx.IDSKUID, "quantity": 1}},
	}, nil)
	require.Equal(t, response.CodeOK, gOrdEnv.StatusCode)
	var gOrd struct {
		OrderNo string `json:"order_no"`
	}
	require.NoError(t, json.Unmarshal(gOrdEnv.Data, &gOrd))
	_, gPayEnv := env.DoJSON(http.MethodPost, "/api/v1/guest/payments", map[string]interface{}{
		"order_no": gOrd.OrderNo, "channel_id": env.ChannelID,
	}, guestHeaders(guestEmail, guestPass))
	require.Equal(t, response.CodeOK, gPayEnv.StatusCode)
	var gPayResp struct {
		PaymentID uint `json:"payment_id"`
	}
	require.NoError(t, json.Unmarshal(gPayEnv.Data, &gPayResp))
	var gPayModel paymentdomain.Payment
	require.NoError(t, env.DB.First(&gPayModel, gPayResp.PaymentID).Error)
	cbRec := env.DoForm(http.MethodPost, "/api/v1/payments/callback",
		env.EPayMock.BuildCallbackForm(gPayModel.GatewayOrderNo, gPayModel.ProviderRef, gPayModel.Amount.Decimal.StringFixed(2), "TRADE_SUCCESS"), nil)
	require.Equal(t, constants.EpayCallbackSuccess, cbRec.Body.String())
	sessGuest := env.WaitForSessionStatus(gOrd.OrderNo, 5*time.Second, constants.SMSSessionStatusWaitingCode)
	require.NoError(t, env.DB.Model(&smsreceivedomain.Session{}).Where("id = ?", sessGuest.ID).Update("acquired_at", past).Error)

	statsBefore := env.SMSMock.Stats()

	// 1. User B 水平越权访问 User A 的订单和接码会话
	t.Run("userB_cannot_access_or_mutate_userA_session", func(t *testing.T) {
		rec, res := env.DoJSON(http.MethodGet, fmt.Sprintf("/api/v1/orders/%s/sms-sessions", orderA1), nil, bearerHeaders(tokenB))
		require.Equal(t, response.CodeNotFound, res.StatusCode)
		require.NotContains(t, rec.Body.String(), sessA1.CurrentPhone)

		for _, action := range []string{"poll", "switch", "cancel"} {
			recAct, resAct := env.DoJSON(http.MethodPost, fmt.Sprintf("/api/v1/orders/%s/sms-sessions/%d/%s", orderA1, sessA1.ID, action), nil, bearerHeaders(tokenB))
			require.Equal(t, response.CodeNotFound, resAct.StatusCode, "userB %s on userA session must 404", action)
			require.NotContains(t, recAct.Body.String(), sessA1.CurrentPhone)
		}
	})

	// 2. 同用户跨订单 session_id 注入（OrderA1 路径 + SessA2 ID）
	t.Run("same_user_cross_order_session_id_injection", func(t *testing.T) {
		for _, action := range []string{"poll", "switch", "cancel"} {
			_, res := env.DoJSON(http.MethodPost, fmt.Sprintf("/api/v1/orders/%s/sms-sessions/%d/%s", orderA1, sessA2.ID, action), nil, bearerHeaders(tokenA))
			require.Equal(t, response.CodeNotFound, res.StatusCode, "cross-order session_id injection (%s) must 404", action)
		}
	})

	// 3. 游客凭证伪造 / 跨单 / 与会员订单交叉越权
	t.Run("guest_and_member_cross_boundary_isolation", func(t *testing.T) {
		// 缺凭证 / 畸形凭证 -> 400
		_, noHdr := env.DoJSON(http.MethodGet, fmt.Sprintf("/api/v1/guest/orders/%s/sms-sessions", gOrd.OrderNo), nil, nil)
		require.Equal(t, response.CodeBadRequest, noHdr.StatusCode)
		_, badHdr := env.DoJSON(http.MethodGet, fmt.Sprintf("/api/v1/guest/orders/%s/sms-sessions", gOrd.OrderNo), nil, map[string]string{"Authorization": "Guest !!!invalid!!!"})
		require.Equal(t, response.CodeBadRequest, badHdr.StatusCode)

		// 错密码 / 另一游客 -> 404
		_, wrongPass := env.DoJSON(http.MethodGet, fmt.Sprintf("/api/v1/guest/orders/%s/sms-sessions", gOrd.OrderNo), nil, guestHeaders(guestEmail, "WrongPass123!"))
		require.Equal(t, response.CodeNotFound, wrongPass.StatusCode)
		_, otherGuest := env.DoJSON(http.MethodPost, fmt.Sprintf("/api/v1/guest/orders/%s/sms-sessions/%d/cancel", gOrd.OrderNo, sessGuest.ID), nil, guestHeaders("evil@example.com", guestPass))
		require.Equal(t, response.CodeNotFound, otherGuest.StatusCode)

		// 游客接口试图用会员邮箱探查会员订单 -> 404
		_, guestProbeMember := env.DoJSON(http.MethodGet, fmt.Sprintf("/api/v1/guest/orders/%s/sms-sessions", orderA1), nil, guestHeaders(userA.Email, "anypassword"))
		require.Equal(t, response.CodeNotFound, guestProbeMember.StatusCode)

		// 会员接口试图越权访问游客订单 -> 404
		_, memberProbeGuest := env.DoJSON(http.MethodGet, fmt.Sprintf("/api/v1/orders/%s/sms-sessions", gOrd.OrderNo), nil, bearerHeaders(tokenB))
		require.Equal(t, response.CodeNotFound, memberProbeGuest.StatusCode)
	})

	// 上述所有越权尝试均不得产生任何上游 SMS 调用！
	statsAfter := env.SMSMock.Stats()
	require.Equal(t, statsBefore.AcquireCount, statsAfter.AcquireCount)
	require.Equal(t, statsBefore.CancelCount, statsAfter.CancelCount)
	require.Equal(t, statsBefore.StatusCount, statsAfter.StatusCount)

	// 4. 已退款订单禁止买家继续查码/换号/取消
	t.Run("refunded_order_blocks_sms_mutations", func(t *testing.T) {
		require.NoError(t, env.DB.Model(&orderdomain.Order{}).
			Where("order_no = ? OR parent_id IN (SELECT id FROM orders WHERE order_no = ?)", orderA1, orderA1).
			Update("status", constants.OrderStatusRefunded).Error)

		for _, action := range []string{"poll", "switch", "cancel"} {
			_, res := env.DoJSON(http.MethodPost, fmt.Sprintf("/api/v1/orders/%s/sms-sessions/%d/%s", orderA1, sessA1.ID, action), nil, bearerHeaders(tokenA))
			require.Equal(t, response.CodeBadRequest, res.StatusCode, "refunded order must block %s", action)
		}
	})
}

// TestSecurity_SecretRedaction_BuyerDataMinimization_And_URLValidation
// 验证 API Key 全链路脱敏、买家视图数据最小化（不泄露上游 URL/成本/handle/内部错误）、以及恶意 URL 校验。
func TestSecurity_SecretRedaction_BuyerDataMinimization_And_URLValidation(t *testing.T) {
	env := newE2EEnv(t)
	_, adminToken := env.SeedAdmin("sec_redact_admin", true)
	_, userToken := env.SeedUser("sec_redact_user@example.com", "0.00")

	// 1. 恶意 BaseURL 协议 / 空 Host 拦截（防 SSRF 非 HTTP 协议注入）
	badURLs := []string{
		"file:///etc/passwd",
		"ftp://evil.example/api",
		"javascript:alert(1)",
		"http://",
		"not-a-url",
	}
	for _, badURL := range badURLs {
		_, res := env.DoJSON(http.MethodPost, "/api/v1/admin/sms/providers", map[string]interface{}{
			"name":     "Bad URL Provider",
			"preset":   "custom",
			"protocol": "sms_activate",
			"base_url": badURL,
			"api_key":  "some_key",
		}, bearerHeaders(adminToken))
		require.Equal(t, response.CodeBadRequest, res.StatusCode, "bad base_url %q must be rejected", badURL)
	}

	// 2. 启动一个立即关闭的本地 HTTP server，强制触发 net/url.Error（含完整 ?api_key=... URL），验证全链路零泄露！
	deadSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	deadURL := deadSrv.URL + "/stubs/handler_api.php"
	deadSrv.Close()

	secretAPIKey := "SUPER_SECRET_SMS_API_KEY_99887766"
	recCreate, createEnv := env.DoJSON(http.MethodPost, "/api/v1/admin/sms/providers", map[string]interface{}{
		"name":                 "Dead Upstream Provider",
		"preset":               "custom",
		"protocol":             "sms_activate",
		"base_url":             deadURL,
		"api_key":              secretAPIKey,
		"status":               "active",
		"exchange_rate":        7.0,
		"price_markup_percent": 10.0,
	}, bearerHeaders(adminToken))
	require.Equal(t, response.CodeOK, createEnv.StatusCode)
	require.NotContains(t, recCreate.Body.String(), secretAPIKey, "create response must never echo api_key")
	require.NotContains(t, recCreate.Body.String(), `"api_key"`)

	var deadProv struct {
		ID uint `json:"id"`
	}
	require.NoError(t, json.Unmarshal(createEnv.Data, &deadProv))

	// GET 列表与详情均不得泄露 api_key
	recList, _ := env.DoJSON(http.MethodGet, "/api/v1/admin/sms/providers", nil, bearerHeaders(adminToken))
	require.NotContains(t, recList.Body.String(), secretAPIKey)
	require.NotContains(t, recList.Body.String(), `"api_key"`)
	recGet, _ := env.DoJSON(http.MethodGet, fmt.Sprintf("/api/v1/admin/sms/providers/%d", deadProv.ID), nil, bearerHeaders(adminToken))
	require.NotContains(t, recGet.Body.String(), secretAPIKey)
	require.NotContains(t, recGet.Body.String(), `"api_key"`)

	// 更新为恶意 URL 也必须被拦截
	_, badUpdate := env.DoJSON(http.MethodPut, fmt.Sprintf("/api/v1/admin/sms/providers/%d", deadProv.ID), map[string]interface{}{
		"base_url": "file:///etc/shadow",
	}, bearerHeaders(adminToken))
	require.Equal(t, response.CodeBadRequest, badUpdate.StatusCode)

	// 绑定商品并下单支付，触发向已关闭 server 取号（产生 *url.Error）
	prod := env.SeedSMSProduct("dead-upstream-sms", constants.ProductPurchaseMember, true)
	_, bEnv := env.DoJSON(http.MethodPut, fmt.Sprintf("/api/v1/admin/sms/products/%d/binding", prod.ID), map[string]interface{}{
		"provider_id":      deadProv.ID,
		"service_code":     "dr",
		"cooldown_seconds": 120,
		"timeout_seconds":  900,
		"max_switches":     2,
	}, bearerHeaders(adminToken))
	require.Equal(t, response.CodeOK, bEnv.StatusCode)

	active := true
	_, syncEnv := env.DoJSON(http.MethodPost, fmt.Sprintf("/api/v1/admin/sms/products/%d/sync-skus", prod.ID), map[string]interface{}{
		"countries": []map[string]interface{}{
			{"country_code": "187", "country_name": "United States", "country_name_zh": "美国", "upstream_price": "1.00", "upstream_stock": 10, "is_active": &active},
		},
	}, bearerHeaders(adminToken))
	require.Equal(t, response.CodeOK, syncEnv.StatusCode)
	var synced []struct {
		LocalSKUID uint `json:"LocalSKUID"`
	}
	require.NoError(t, json.Unmarshal(syncEnv.Data, &synced))
	require.Len(t, synced, 1)

	orderNo, _, _, _ := env.createOrderAndPayWithMockEPay(userToken, prod.ID, synced[0].LocalSKUID)
	sess := env.WaitForSessionStatus(orderNo, 5*time.Second, constants.SMSSessionStatusFailed)

	// 验证 DB last_error 与管理员详情接口都不包含明文 API Key！
	require.NotEmpty(t, sess.LastError)
	require.NotContains(t, sess.LastError, secretAPIKey, "DB last_error must NEVER contain api_key")
	require.NotContains(t, sess.LastError, "api_key=", "DB last_error must strip query string with api_key")

	recAdminSess, _ := env.DoJSON(http.MethodGet, fmt.Sprintf("/api/v1/admin/sms/sessions/%d", sess.ID), nil, bearerHeaders(adminToken))
	require.NotContains(t, recAdminSess.Body.String(), secretAPIKey)

	// 验证前台买家视图严格脱敏：不含 api_key、不含上游 IP/URL/dial 错误、不含 upstream_cost / current_handle / provider_id
	recBuyerSess, buyerEnv := env.DoJSON(http.MethodGet, fmt.Sprintf("/api/v1/orders/%s/sms-sessions", orderNo), nil, bearerHeaders(userToken))
	require.Equal(t, response.CodeOK, buyerEnv.StatusCode)
	buyerBody := recBuyerSess.Body.String()
	require.NotContains(t, buyerBody, secretAPIKey)
	require.NotContains(t, buyerBody, "127.0.0.1")
	require.NotContains(t, buyerBody, "http://")
	require.NotContains(t, buyerBody, "connection refused")
	require.NotContains(t, buyerBody, "upstream_cost")
	require.NotContains(t, buyerBody, "current_handle")
	require.NotContains(t, buyerBody, "provider_id")
	require.Contains(t, buyerBody, "upstream_temporarily_unavailable")

	// 3. 预留协议 nexsms 创建可保存，但连通性测试返回明确未实现错误而非 500 崩溃
	_, nexCreate := env.DoJSON(http.MethodPost, "/api/v1/admin/sms/providers", map[string]interface{}{
		"name":     "NexSMS Future",
		"preset":   "nexsms",
		"protocol": "nexsms",
		"base_url": "https://api.nexsms.example/v1",
		"api_key":  "nex_placeholder",
	}, bearerHeaders(adminToken))
	require.Equal(t, response.CodeOK, nexCreate.StatusCode)
	var nexProv struct {
		ID uint `json:"id"`
	}
	require.NoError(t, json.Unmarshal(nexCreate.Data, &nexProv))
	_, nexTest := env.DoJSON(http.MethodPost, fmt.Sprintf("/api/v1/admin/sms/providers/%d/test", nexProv.ID), nil, bearerHeaders(adminToken))
	require.Equal(t, response.CodeBadRequest, nexTest.StatusCode)

	// 4. 前台会员接码高频防刷（60 次/60s 按用户+IP 限流，超出返回 HTTP 429 与 Retry-After）
	var hit429 bool
	var retryAfter string
	for i := 0; i < 65; i++ {
		recRL, envRL := env.DoJSON(http.MethodGet, fmt.Sprintf("/api/v1/orders/%s/sms-sessions", orderNo), nil, bearerHeaders(userToken))
		if recRL.Code == http.StatusTooManyRequests {
			require.Equal(t, response.CodeTooManyRequests, envRL.StatusCode)
			retryAfter = recRL.Header().Get("Retry-After")
			hit429 = true
			break
		}
	}
	require.True(t, hit429, "user SMS endpoint must enforce HTTP 429 after 60 req/60s")
	require.NotEmpty(t, retryAfter)
}
