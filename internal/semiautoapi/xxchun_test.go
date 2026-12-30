package semiautoapi

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestParseXXChunOrderRef(t *testing.T) {
	cases := []struct {
		name      string
		raw       string
		wantID    string
		wantURL   string
		expectErr bool
	}{
		{
			name:    "full url with query param",
			raw:     "https://xxchunai.com/orders?order=ORD_20261230-abc.1",
			wantID:  "ORD_20261230-abc.1",
			wantURL: "https://xxchunai.com/orders?order=ORD_20261230-abc.1",
		},
		{
			name:    "schemeless url",
			raw:     "xxchunai.com/orders?order=gpt-order-8899",
			wantID:  "gpt-order-8899",
			wantURL: "https://xxchunai.com/orders?order=gpt-order-8899",
		},
		{
			name:    "bare order id",
			raw:     "  ORD-998877  ",
			wantID:  "ORD-998877",
			wantURL: "https://xxchunai.com/orders?order=ORD-998877",
		},
		{
			name:      "empty input",
			raw:       "   ",
			expectErr: true,
		},
		{
			name:      "url without order query",
			raw:       "https://xxchunai.com/orders",
			expectErr: true,
		},
		{
			name:      "invalid characters",
			raw:       "ord/<script>",
			expectErr: true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			gotID, gotURL, err := ParseExternalOrderRef(ChannelXXChunManual, "https://xxchunai.com", tc.raw)
			if tc.expectErr {
				if !errors.Is(err, ErrInvalidOrderRef) {
					t.Fatalf("expected ErrInvalidOrderRef, got %v (id=%q)", err, gotID)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if gotID != tc.wantID {
				t.Fatalf("orderID = %q, want %q", gotID, tc.wantID)
			}
			if gotURL != tc.wantURL {
				t.Fatalf("orderURL = %q, want %q", gotURL, tc.wantURL)
			}
		})
	}
}

func TestXXChunAdapter_PingAndSetCookieRotation(t *testing.T) {
	mode := "ok"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Page") != "2" {
			t.Errorf("expected X-Page=2, got %q", r.Header.Get("X-Page"))
		}
		switch mode {
		case "ok":
			if r.Header.Get("Cookie") != "sid=initial; theme=dark" {
				t.Errorf("unexpected cookie header: %q", r.Header.Get("Cookie"))
			}
			http.SetCookie(w, &http.Cookie{Name: "sid", Value: "rotated_v2", Path: "/"})
			_, _ = w.Write([]byte(`{"data":{"member":{"id":"m_101","email":"agent@example.com"}}}`))
		case "null_member_200":
			_, _ = w.Write([]byte(`{"data":{"member":null}}`))
		case "401":
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"error":{"code":"UNAUTHORIZED","message":"login expired"}}`))
		case "shield_403":
			w.WriteHeader(http.StatusForbidden)
			_, _ = w.Write([]byte(`{"error":{"code":"SHIELD_REQUIRED","message":"shield verification required"}}`))
		}
	}))
	defer srv.Close()

	adapter, err := NewAdapter(Config{
		ChannelType: ChannelXXChunManual,
		BaseURL:     srv.URL,
		Cookie:      "Cookie: sid=initial; theme=dark\n",
	})
	if err != nil {
		t.Fatalf("NewAdapter failed: %v", err)
	}

	res, err := adapter.Ping(context.Background())
	if err != nil {
		t.Fatalf("Ping ok failed: %v", err)
	}
	if res.Account != "agent@example.com" || res.MemberID != "m_101" {
		t.Fatalf("unexpected PingResult: %+v", res)
	}
	if res.UpdatedCookie != "sid=rotated_v2; theme=dark" {
		t.Fatalf("expected rotated cookie, got %q", res.UpdatedCookie)
	}

	mode = "null_member_200"
	if _, err := adapter.Ping(context.Background()); !errors.Is(err, ErrAuthExpired) {
		t.Fatalf("expected ErrAuthExpired on 200 null member, got %v", err)
	}

	mode = "401"
	if _, err := adapter.Ping(context.Background()); !errors.Is(err, ErrAuthExpired) {
		t.Fatalf("expected ErrAuthExpired on 401, got %v", err)
	}

	mode = "shield_403"
	if _, err := adapter.Ping(context.Background()); !errors.Is(err, ErrShieldBlocked) {
		t.Fatalf("expected ErrShieldBlocked on 403 SHIELD_REQUIRED, got %v", err)
	}
}

func TestXXChunAdapter_GetSubmitAndConfirmFlow(t *testing.T) {
	var submittedBody map[string]interface{}
	var confirmedBody map[string]interface{}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Page") != "2" {
			t.Errorf("missing X-Page: 2 on %s %s", r.Method, r.URL.Path)
		}
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/member/orders/ORD-55/gpt/recharge":
			_, _ = w.Write([]byte(`{"data":{"orderId":"ORD-55","state":"awaiting_session","paid":true,"serviceAvailable":true,"canSubmitSession":true}}`))
		case r.Method == http.MethodPost && r.URL.Path == "/api/member/orders/ORD-55/gpt/recharge/session":
			_ = json.NewDecoder(r.Body).Decode(&submittedBody)
			_, _ = w.Write([]byte(`{"data":{"orderId":"ORD-55","state":"processing","paid":true,"step":"charge","retryAfterSeconds":10,"accountEmail":"buyer@example.com"}}`))
		case r.Method == http.MethodPost && r.URL.Path == "/api/member/orders/ORD-55/gpt/recharge/confirm":
			_ = json.NewDecoder(r.Body).Decode(&confirmedBody)
			_, _ = w.Write([]byte(`{"data":{"orderId":"ORD-55","state":"completed","paid":true,"fulfillmentConfirmed":true}}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	adapter, err := NewAdapter(Config{
		ChannelType: ChannelXXChunManual,
		BaseURL:     srv.URL,
		Cookie:      "sid=abc123",
	})
	if err != nil {
		t.Fatalf("NewAdapter failed: %v", err)
	}

	st, err := adapter.GetStatus(context.Background(), "ORD-55")
	if err != nil {
		t.Fatalf("GetStatus failed: %v", err)
	}
	if st.State != StateAwaitingCredential || !st.CanSubmitCredential || !st.Paid {
		t.Fatalf("unexpected GetStatus result: %+v", st)
	}

	st2, err := adapter.SubmitCredential(context.Background(), "ORD-55", `{"accessToken":"tok"}`)
	if err != nil {
		t.Fatalf("SubmitCredential failed: %v", err)
	}
	if submittedBody["session"] != `{"accessToken":"tok"}` || submittedBody["consent"] != true {
		t.Fatalf("unexpected submit payload: %+v", submittedBody)
	}
	if st2.State != StateProcessing || st2.Step != "charge" || st2.RetryAfterSeconds != 10 {
		t.Fatalf("unexpected SubmitCredential status: %+v", st2)
	}

	st3, err := adapter.ConfirmDelivery(context.Background(), "ORD-55")
	if err != nil {
		t.Fatalf("ConfirmDelivery failed: %v", err)
	}
	if confirmedBody["confirmed"] != true || st3.State != StateCompleted || !st3.FulfillmentConfirmed {
		t.Fatalf("unexpected ConfirmDelivery status: %+v", st3)
	}
}
