package smsapi

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestNewAdapterFactory(t *testing.T) {
	adapter, err := NewAdapter(Config{
		Protocol: ProtocolSMSActivate,
		BaseURL:  "https://example.test/stubs/handler_api.php",
		APIKey:   "test-key",
	})
	if err != nil {
		t.Fatalf("expected sms_activate adapter, got err: %v", err)
	}
	if adapter.Protocol() != ProtocolSMSActivate {
		t.Fatalf("unexpected protocol: %s", adapter.Protocol())
	}

	_, err = NewAdapter(Config{
		Protocol: ProtocolNexSMS,
		BaseURL:  "https://api.nexsms.net",
		APIKey:   "test-key",
	})
	if !errors.Is(err, ErrProtocolNotImplemented) {
		t.Fatalf("expected ErrProtocolNotImplemented for nexsms, got: %v", err)
	}

	_, err = NewAdapter(Config{
		Protocol: "unknown",
		BaseURL:  "https://example.test",
		APIKey:   "test-key",
	})
	if !errors.Is(err, ErrUnsupportedProtocol) {
		t.Fatalf("expected ErrUnsupportedProtocol, got: %v", err)
	}
}

func TestSMSActivateAdapterLifecycle(t *testing.T) {
	cancelReply := "EARLY_CANCEL_DENIED"
	statusReply := "STATUS_WAIT_CODE"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		if q.Get("api_key") != "secret-key" {
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte("BAD_KEY"))
			return
		}
		switch q.Get("action") {
		case "getBalance":
			_, _ = w.Write([]byte("ACCESS_BALANCE:42.50"))
		case "getCountries":
			_, _ = w.Write([]byte(`{"0":{"eng":"Russia"},"38":{"eng":"Ghana","chn":"加纳"},"187":{"eng":"USA","chn":"美国"}}`))
		case "getPricesV3":
			_, _ = w.Write([]byte(`{"38":{"dr":{"10":{"price":"0.08","count":15},"11":{"price":"0.12","count":5}}},"187":{"dr":{"20":{"price":"0.50","count":0}}}}`))
		case "getNumberV2":
			if q.Get("country") == "999" {
				_, _ = w.Write([]byte("NO_NUMBERS"))
				return
			}
			_, _ = w.Write([]byte(`{"activationId":"act-1001","phoneNumber":"233551234567","activationCost":"0.08"}`))
		case "getStatus":
			_, _ = w.Write([]byte(statusReply))
		case "setStatus":
			switch q.Get("status") {
			case "8":
				_, _ = w.Write([]byte(cancelReply))
			case "6":
				_, _ = w.Write([]byte("ACCESS_ACTIVATION"))
			case "3":
				_, _ = w.Write([]byte("ACCESS_RETRY_GET"))
			}
		default:
			w.WriteHeader(http.StatusBadRequest)
		}
	}))
	defer server.Close()

	adapter, err := NewAdapter(Config{
		Protocol:   ProtocolSMSActivate,
		BaseURL:    server.URL,
		APIKey:     "secret-key",
		HTTPClient: server.Client(),
	})
	if err != nil {
		t.Fatalf("new adapter: %v", err)
	}
	ctx := context.Background()

	bal, err := adapter.GetBalance(ctx)
	if err != nil || bal.Balance != "42.50" {
		t.Fatalf("get balance failed: %#v, err=%v", bal, err)
	}

	countries, err := adapter.GetCountries(ctx)
	if err != nil {
		t.Fatalf("get countries: %v", err)
	}
	if len(countries) != 2 || countries[0].ID != "38" || countries[0].NameZH != "加纳" {
		t.Fatalf("unexpected countries: %#v", countries)
	}

	offers, err := adapter.GetPrices(ctx, "dr", "")
	if err != nil {
		t.Fatalf("get prices: %v", err)
	}
	if len(offers) != 3 || offers[0].Price != "0.08" || offers[0].Count != 15 {
		t.Fatalf("unexpected offers: %#v", offers)
	}

	_, err = adapter.AcquireNumber(ctx, AcquireRequest{ServiceCode: "dr", CountryID: "999"})
	if !errors.Is(err, ErrNoNumbers) {
		t.Fatalf("expected ErrNoNumbers, got: %v", err)
	}

	act, err := adapter.AcquireNumber(ctx, AcquireRequest{ServiceCode: "dr", CountryID: "38", MaxPrice: "0.10"})
	if err != nil {
		t.Fatalf("acquire number: %v", err)
	}
	if act.Handle != "act-1001" || act.Phone != "+233551234567" || act.Price != "0.08" {
		t.Fatalf("unexpected activation: %#v", act)
	}

	st, err := adapter.GetStatus(ctx, act.Handle)
	if err != nil || st.State != StatusWaitCode {
		t.Fatalf("expected WAIT_CODE, got %#v err=%v", st, err)
	}

	if err := adapter.Cancel(ctx, act.Handle); !errors.Is(err, ErrEarlyCancelDenied) {
		t.Fatalf("expected ErrEarlyCancelDenied, got %v", err)
	}

	cancelReply = "ACCESS_CANCEL"
	if err := adapter.Cancel(ctx, act.Handle); err != nil {
		t.Fatalf("expected cancel success, got %v", err)
	}

	statusReply = "STATUS_OK:Your verification code is 654321 for OpenAI."
	st, err = adapter.GetStatus(ctx, act.Handle)
	if err != nil || st.State != StatusOK || st.Code != "654321" {
		t.Fatalf("expected OK 654321, got %#v err=%v", st, err)
	}

	if err := adapter.Complete(ctx, act.Handle); err != nil {
		t.Fatalf("complete failed: %v", err)
	}
	if err := adapter.RequestAdditional(ctx, act.Handle); err != nil {
		t.Fatalf("request additional failed: %v", err)
	}
}

func TestNormalizePhoneAndExtractSMSCode(t *testing.T) {
	if got := NormalizePhone("0014155551234"); got != "+14155551234" {
		t.Fatalf("NormalizePhone failed: %s", got)
	}
	if got := DigitsOnly("+233-55-1234567"); got != "233551234567" {
		t.Fatalf("DigitsOnly failed: %s", got)
	}
	if got := ExtractSMSCode("Copyright 2026 Service. Your OTP: 839201"); got != "839201" {
		t.Fatalf("ExtractSMSCode keyword failed: %s", got)
	}
	if got := ExtractSMSCode("In 2026 use 482910 to sign in"); got != "482910" {
		t.Fatalf("ExtractSMSCode year skip failed: %s", got)
	}
}

func TestSMSActivateAdapterHeroSMSErrorMapping(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		switch q.Get("action") {
		case "getStatus":
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"title":"NOT_FOUND"}`))
		case "setStatus":
			w.WriteHeader(http.StatusConflict)
			_, _ = w.Write([]byte(`{"title":"OTP_RECEIVED"}`))
		default:
			w.WriteHeader(http.StatusBadRequest)
		}
	}))
	defer server.Close()

	adapter, err := NewAdapter(Config{
		Protocol:   ProtocolSMSActivate,
		BaseURL:    server.URL,
		APIKey:     "secret-key",
		HTTPClient: server.Client(),
	})
	if err != nil {
		t.Fatalf("new adapter: %v", err)
	}
	ctx := context.Background()

	if _, err := adapter.GetStatus(ctx, "missing-id"); !errors.Is(err, ErrActivationNotFound) {
		t.Fatalf("expected ErrActivationNotFound for Hero-SMS NOT_FOUND, got %v", err)
	}
	if err := adapter.Cancel(ctx, "received-id"); !errors.Is(err, ErrCancelRefused) {
		t.Fatalf("expected ErrCancelRefused for Hero-SMS OTP_RECEIVED, got %v", err)
	}
}

func TestSMSActivateAdapterGetDeliverability(t *testing.T) {
	t.Run("herosms_v1_success", func(t *testing.T) {
		var seenAuth, seenPath, seenInterval, seenBucket string
		var seenServices []string
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			seenAuth = r.Header.Get("Authorization")
			seenPath = r.URL.Path
			seenInterval = r.URL.Query().Get("interval")
			seenBucket = r.URL.Query().Get("successCount")
			seenServices = r.URL.Query()["services[]"]
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"data":{"dr":[{"country":65,"successRate":45.56},{"country":52,"successRate":54.25}]}}`))
		}))
		defer server.Close()

		adapter := NewSMSActivateAdapter(Config{
			Protocol:   ProtocolSMSActivate,
			BaseURL:    server.URL + "/stubs/handler_api.php",
			APIKey:     "hero-secret",
			HTTPClient: server.Client(),
		})
		stats, err := adapter.GetDeliverability(context.Background(), "dr", 24, "")
		if err != nil {
			t.Fatalf("GetDeliverability error: %v", err)
		}
		if seenAuth != "ApiKey hero-secret" {
			t.Fatalf("unexpected Authorization header: %q", seenAuth)
		}
		if seenPath != "/api/v1/stats/deliverability" {
			t.Fatalf("unexpected path: %q", seenPath)
		}
		if seenInterval != "24" || seenBucket != "medium" || len(seenServices) != 1 || seenServices[0] != "dr" {
			t.Fatalf("unexpected query params: interval=%q bucket=%q services=%v", seenInterval, seenBucket, seenServices)
		}
		if len(stats) != 2 || stats[0].CountryID != "52" || stats[0].SuccessRate != 54.25 || stats[1].CountryID != "65" {
			t.Fatalf("unexpected sorted stats: %+v", stats)
		}
	})

	t.Run("low_volume_fallback_to_low_bucket", func(t *testing.T) {
		calls := 0
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			calls++
			w.Header().Set("Content-Type", "application/json")
			if r.URL.Query().Get("successCount") == "medium" {
				_, _ = w.Write([]byte(`{"data":{"niche":[]}}`))
				return
			}
			_, _ = w.Write([]byte(`{"data":{"niche":[{"country":12,"successRate":38.5}]}}`))
		}))
		defer server.Close()

		adapter := NewSMSActivateAdapter(Config{
			Protocol:   ProtocolSMSActivate,
			BaseURL:    server.URL + "/stubs/handler_api.php",
			APIKey:     "hero-secret",
			HTTPClient: server.Client(),
		})
		stats, err := adapter.GetDeliverability(context.Background(), "niche", 24, "")
		if err != nil {
			t.Fatalf("GetDeliverability error: %v", err)
		}
		if calls != 2 || len(stats) != 1 || stats[0].CountryID != "12" {
			t.Fatalf("expected 2 calls with low fallback, got calls=%d stats=%+v", calls, stats)
		}
	})

	t.Run("unsupported_404_returns_nil_without_error", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte("Not Found"))
		}))
		defer server.Close()

		adapter := NewSMSActivateAdapter(Config{
			Protocol:   ProtocolSMSActivate,
			BaseURL:    server.URL + "/stubs/handler_api.php",
			APIKey:     "other-secret",
			HTTPClient: server.Client(),
		})
		stats, err := adapter.GetDeliverability(context.Background(), "dr", 24, "medium")
		if err != nil || stats != nil {
			t.Fatalf("expected (nil, nil) on 404, got (%+v, %v)", stats, err)
		}
	})
}
