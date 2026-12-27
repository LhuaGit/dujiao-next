package stripe

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"testing"
	"time"

	"github.com/dujiao-next/internal/constants"
)

func TestParseAndValidateConfig(t *testing.T) {
	cfg, err := ParseConfig(map[string]interface{}{
		"secret_key":           " sk_test_123 ",
		"webhook_secret":       " whsec_123 ",
		"success_url":          "https://example.com/payment?stripe_return=1",
		"cancel_url":           "https://example.com/payment?stripe_cancel=1",
		"payment_method_types": []interface{}{"card"},
	})
	if err != nil {
		t.Fatalf("parse config failed: %v", err)
	}
	if cfg.SecretKey != "sk_test_123" {
		t.Fatalf("unexpected secret key: %s", cfg.SecretKey)
	}
	if cfg.APIBaseURL != defaultAPIBaseURL {
		t.Fatalf("unexpected default api base url: %s", cfg.APIBaseURL)
	}
	if err := ValidateConfig(cfg); err != nil {
		t.Fatalf("validate config failed: %v", err)
	}
}

func TestCreatePaymentWeChatPayClientOption(t *testing.T) {
	tests := []struct {
		name               string
		paymentMethodTypes []interface{}
		expectClientOption bool
	}{
		{name: "WeChatPayWithCard", paymentMethodTypes: []interface{}{"card", "wechat_pay"}, expectClientOption: true},
		{name: "CardOnly", paymentMethodTypes: []interface{}{"card"}, expectClientOption: false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var form url.Values
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				body, _ := io.ReadAll(r.Body)
				form, _ = url.ParseQuery(string(body))
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(`{"id":"cs_test_123","url":"https://checkout.stripe.com/c/pay/cs_test_123","status":"open"}`))
			}))
			defer server.Close()

			cfg, err := ParseConfig(map[string]interface{}{
				"secret_key":           "sk_test_123",
				"webhook_secret":       "whsec_123",
				"success_url":          "https://example.com/payment?stripe_return=1",
				"cancel_url":           "https://example.com/payment?stripe_cancel=1",
				"api_base_url":         server.URL,
				"payment_method_types": tc.paymentMethodTypes,
			})
			if err != nil {
				t.Fatalf("parse config failed: %v", err)
			}

			result, err := CreatePayment(context.Background(), cfg, CreateInput{
				OrderNo:  "ORDER-1001",
				Amount:   "12.88",
				Currency: "CNY",
			})
			if err != nil {
				t.Fatalf("create payment failed: %v", err)
			}
			if result.SessionID != "cs_test_123" {
				t.Fatalf("unexpected session id: %s", result.SessionID)
			}
			clientOption := form.Get("payment_method_options[wechat_pay][client]")
			if tc.expectClientOption && clientOption != "web" {
				t.Fatalf("expected wechat_pay client option web, got %q, form: %v", clientOption, form)
			}
			if !tc.expectClientOption && clientOption != "" {
				t.Fatalf("unexpected wechat_pay client option: %q", clientOption)
			}
		})
	}
}

func TestCreatePaymentCustomerEmail(t *testing.T) {
	tests := []struct {
		name          string
		email         string
		expectSet     bool
		expectedValue string
	}{
		{name: "WithEmail", email: " user@example.com ", expectSet: true, expectedValue: "user@example.com"},
		{name: "EmptyEmail", email: "", expectSet: false},
		{name: "WhitespaceEmail", email: "   ", expectSet: false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var form url.Values
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				body, _ := io.ReadAll(r.Body)
				form, _ = url.ParseQuery(string(body))
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(`{"id":"cs_test_123","url":"https://checkout.stripe.com/c/pay/cs_test_123","status":"open"}`))
			}))
			defer server.Close()

			cfg, err := ParseConfig(map[string]interface{}{
				"secret_key":           "sk_test_123",
				"webhook_secret":       "whsec_123",
				"success_url":          "https://example.com/payment?stripe_return=1",
				"cancel_url":           "https://example.com/payment?stripe_cancel=1",
				"api_base_url":         server.URL,
				"payment_method_types": []interface{}{"card"},
			})
			if err != nil {
				t.Fatalf("parse config failed: %v", err)
			}

			_, err = CreatePayment(context.Background(), cfg, CreateInput{
				OrderNo:  "ORDER-1002",
				Amount:   "9.90",
				Currency: "CNY",
				Email:    tc.email,
			})
			if err != nil {
				t.Fatalf("create payment failed: %v", err)
			}
			got := form.Get("customer_email")
			if tc.expectSet && got != tc.expectedValue {
				t.Fatalf("expected customer_email %q, got %q", tc.expectedValue, got)
			}
			if !tc.expectSet && got != "" {
				t.Fatalf("expected no customer_email, got %q", got)
			}
		})
	}
}

func TestVerifyAndParseWebhookCheckoutCompleted(t *testing.T) {
	now := time.Unix(1760000000, 0)
	cfg := &Config{
		WebhookSecret:           "whsec_test_abc",
		WebhookToleranceSeconds: 300,
	}
	payload := map[string]interface{}{
		"id":   "evt_test_1",
		"type": "checkout.session.completed",
		"data": map[string]interface{}{
			"object": map[string]interface{}{
				"object":         "checkout.session",
				"id":             "cs_test_123",
				"payment_status": "paid",
				"currency":       "usd",
				"amount_total":   1288,
				"created":        now.Unix(),
				"metadata": map[string]interface{}{
					"order_no": "ORDER-1001",
				},
			},
		},
	}
	body, _ := json.Marshal(payload)
	sig := computeSignature(cfg.WebhookSecret, now.Unix(), body)
	headers := map[string]string{
		"Stripe-Signature": "t=1760000000,v1=" + sig,
	}

	result, err := VerifyAndParseWebhook(cfg, headers, body, now)
	if err != nil {
		t.Fatalf("verify and parse webhook failed: %v", err)
	}
	if result.EventType != "checkout.session.completed" {
		t.Fatalf("unexpected event type: %s", result.EventType)
	}
	if result.ProviderRef != "cs_test_123" {
		t.Fatalf("unexpected provider ref: %s", result.ProviderRef)
	}
	if result.Status != "success" {
		t.Fatalf("unexpected status: %s", result.Status)
	}
	if result.Amount != "12.88" {
		t.Fatalf("unexpected amount: %s", result.Amount)
	}
}

func TestVerifyAndParseWebhookInvalidSignature(t *testing.T) {
	now := time.Unix(1760000000, 0)
	cfg := &Config{
		WebhookSecret:           "whsec_test_abc",
		WebhookToleranceSeconds: 300,
	}
	payload := map[string]interface{}{
		"id":   "evt_test_1",
		"type": "checkout.session.completed",
		"data": map[string]interface{}{
			"object": map[string]interface{}{
				"object": "checkout.session",
				"id":     "cs_test_123",
			},
		},
	}
	body, _ := json.Marshal(payload)
	headers := map[string]string{
		"Stripe-Signature": "t=1760000000,v1=invalid-signature",
	}

	_, err := VerifyAndParseWebhook(cfg, headers, body, now)
	if err == nil {
		t.Fatalf("expected verify error")
	}
}

// TestValidateConfigEmptyPaymentMethodTypes 验证空 payment_method_types（使用 Dashboard 动态支付方式）可以通过校验。
func TestValidateConfigEmptyPaymentMethodTypes(t *testing.T) {
	cfg, err := ParseConfig(map[string]interface{}{
		"secret_key":     "sk_test_123",
		"webhook_secret": "whsec_123",
		"success_url":    "https://example.com/payment?stripe_return=1",
		"cancel_url":     "https://example.com/payment?stripe_cancel=1",
		// 不传 payment_method_types，对应用户在界面留空的场景
	})
	if err != nil {
		t.Fatalf("parse config failed: %v", err)
	}
	if err := ValidateConfig(cfg); err != nil {
		t.Fatalf("empty payment_method_types should be valid (dynamic payment methods): %v", err)
	}
	if len(cfg.PaymentMethodTypes) != 0 {
		t.Fatalf("expected empty PaymentMethodTypes after Normalize, got %v", cfg.PaymentMethodTypes)
	}
}

// TestCreatePaymentNilPaymentMethodTypes 验证 payment_method_types 为空时，CreatePayment 不向 Stripe 发送该参数。
func TestCreatePaymentNilPaymentMethodTypes(t *testing.T) {
	var form url.Values
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		form, _ = url.ParseQuery(string(body))
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":"cs_test_456","url":"https://checkout.stripe.com/c/pay/cs_test_456","status":"open"}`))
	}))
	defer server.Close()

	cfg, err := ParseConfig(map[string]interface{}{
		"secret_key":     "sk_test_123",
		"webhook_secret": "whsec_123",
		"success_url":    "https://example.com/payment?stripe_return=1",
		"cancel_url":     "https://example.com/payment?stripe_cancel=1",
		"api_base_url":   server.URL,
		// 不传 payment_method_types
	})
	if err != nil {
		t.Fatalf("parse config failed: %v", err)
	}

	result, err := CreatePayment(context.Background(), cfg, CreateInput{
		OrderNo:  "ORDER-2001",
		Amount:   "9.90",
		Currency: "USD",
	})
	if err != nil {
		t.Fatalf("create payment failed: %v", err)
	}
	if result.SessionID != "cs_test_456" {
		t.Fatalf("unexpected session id: %s", result.SessionID)
	}
	// 新版 API 不允许携带 payment_method_types，验证请求中确实未发送。
	if _, present := form["payment_method_types[]"]; present {
		t.Fatalf("payment_method_types[] must not be sent when using dynamic payment methods, got: %v", form["payment_method_types[]"])
	}
}

func TestMapPaymentIntentStatus(t *testing.T) {
	tests := []struct {
		name   string
		input  string
		expect string
	}{
		{name: "Succeeded", input: stripePIStatusSucceeded, expect: constants.PaymentStatusSuccess},
		{name: "Processing", input: stripePIStatusProcessing, expect: constants.PaymentStatusPending},
		{name: "Canceled", input: stripePIStatusCanceled, expect: constants.PaymentStatusFailed},
		{name: "RequiresPaymentMethod", input: stripePIStatusReqPayMeth, expect: constants.PaymentStatusFailed},
		{name: "UnknownDefaultsPending", input: "unknown", expect: constants.PaymentStatusPending},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := mapPaymentIntentStatus(tc.input); got != tc.expect {
				t.Fatalf("unexpected status: got %s, want %s", got, tc.expect)
			}
		})
	}
}

func TestMapEventTypeStatus(t *testing.T) {
	tests := []struct {
		name      string
		eventType string
		expect    string
		ok        bool
	}{
		{name: "CheckoutCompleted", eventType: stripeEventCheckoutSessionCompleted, expect: constants.PaymentStatusSuccess, ok: true},
		{name: "CheckoutExpired", eventType: stripeEventCheckoutSessionExpired, expect: constants.PaymentStatusExpired, ok: true},
		{name: "CheckoutAsyncFailed", eventType: stripeEventCheckoutSessionAsyncPaymentFailed, expect: constants.PaymentStatusFailed, ok: true},
		{name: "PIProcessing", eventType: stripeEventPaymentIntentProcessing, expect: constants.PaymentStatusPending, ok: true},
		{name: "Unknown", eventType: "unknown.event", expect: "", ok: false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := mapEventTypeStatus(tc.eventType)
			if ok != tc.ok {
				t.Fatalf("unexpected ok: got %v, want %v", ok, tc.ok)
			}
			if got != tc.expect {
				t.Fatalf("unexpected status: got %s, want %s", got, tc.expect)
			}
		})
	}
}

func TestMapCheckoutSessionStatus(t *testing.T) {
	tests := []struct {
		name          string
		paymentStatus string
		sessionStatus string
		expect        string
	}{
		{name: "PaidWins", paymentStatus: stripePaymentStatusPaid, sessionStatus: stripeSessionComplete, expect: constants.PaymentStatusSuccess},
		{name: "SessionExpired", paymentStatus: "", sessionStatus: stripeSessionExpired, expect: constants.PaymentStatusExpired},
		{name: "NoPaymentRequiredComplete", paymentStatus: stripePaymentNoRequired, sessionStatus: stripeSessionComplete, expect: constants.PaymentStatusSuccess},
		{name: "UnknownDefaultsPending", paymentStatus: "unpaid", sessionStatus: "open", expect: constants.PaymentStatusPending},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := mapCheckoutSessionStatus(tc.paymentStatus, tc.sessionStatus); got != tc.expect {
				t.Fatalf("unexpected status: got %s, want %s", got, tc.expect)
			}
		})
	}
}

func TestStripeDynamicFilter(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Idempotency-Key") != "dujiao-checkout-DJP100" || r.Header.Get("Stripe-Version") != stripeAPIVersion {
			t.Error("missing checkout request headers")
		}
		if err := r.ParseForm(); err != nil {
			t.Error(err)
		}
		if !slices.Equal(r.Form["allowed_payment_method_types[]"], []string{"alipay", "card", "wechat_pay"}) || r.Form.Has("payment_method_types[]") {
			t.Error("wrong dynamic payment method filter")
		}
		if r.Form.Get("line_items[0][price_data][unit_amount]") != "1099" || r.Form.Get("line_items[0][price_data][currency]") != "usd" || r.Form.Get("metadata[order_no]") != "DJP100" {
			t.Error("incorrect order details")
		}
		if r.Form.Get("adaptive_pricing[enabled]") != "false" {
			t.Error("missing fixed currency option")
		}
		if r.Form.Get("payment_method_configuration") != "pmc_demo" {
			t.Error("missing payment method configuration")
		}
		io.WriteString(w, `{"id":"cs_test_demo","url":"https://checkout.stripe.com/test"}`)
	}))
	defer server.Close()
	cfg := &Config{SecretKey: "sk_test_demo", WebhookSecret: "whsec_demo", APIBaseURL: server.URL, SuccessURL: "https://example.com/pay", CancelURL: "https://example.com/pay", FixedCurrency: true, PaymentMethodConfiguration: " pmc_demo ", PaymentMethodTypes: []string{" Alipay ", "card", "alipay", "wechat_pay"}}
	cfg.Normalize()
	if _, err := CreatePayment(context.Background(), cfg, CreateInput{OrderNo: "DJP100", Amount: "10.99", Currency: "USD"}); err != nil {
		t.Fatal(err)
	}
	cfg.PaymentMethodConfiguration = "bad"
	if ValidateConfig(cfg) == nil {
		t.Fatal("malformed pmc accepted")
	}
	cfg.PaymentMethodConfiguration = ""
	cfg.PaymentMethodTypes = []string{"not a code"}
	if ValidateConfig(cfg) == nil {
		t.Fatal("malformed method accepted")
	}
	if _, err := toMinorAmount("1.001", "USD"); err == nil {
		t.Fatal("unexpected rounding")
	}
}

func TestStripeWebhookModeAndEventType(t *testing.T) {
	now := time.Unix(1760000000, 0)
	cfg := &Config{WebhookSecret: "whsec_demo", SecretKey: "sk_live_demo", WebhookToleranceSeconds: 300}
	parse := func(body string) (*WebhookResult, error) {
		signature := computeSignature(cfg.WebhookSecret, now.Unix(), []byte(body))
		return VerifyAndParseWebhook(cfg, map[string]string{"Stripe-Signature": "t=1760000000,v1=" + signature}, []byte(body), now)
	}
	if _, err := parse(`{"livemode":false,"type":"checkout.session.completed","data":{"object":{"object":"checkout.session","id":"cs_test_other","payment_status":"paid"}}}`); !errors.Is(err, ErrSignatureInvalid) {
		t.Fatalf("sandbox event accepted on live channel: %v", err)
	}
	if result, err := parse(`{"livemode":true,"type":"payment_intent.created","data":{"object":{"object":"payment_intent","id":"pi_demo","status":"requires_payment_method"}}}`); err != nil || result.Status != "" {
		t.Fatalf("unexpected event changed payment: %v", err)
	}
}
