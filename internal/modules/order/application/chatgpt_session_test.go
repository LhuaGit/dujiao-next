package application

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"testing"
	"time"

	categorydomain "github.com/dujiao-next/internal/modules/catalog/category/domain"
	productdomain "github.com/dujiao-next/internal/modules/catalog/product/domain"
	"github.com/dujiao-next/internal/shared/jsonmap"
)

func buildTestJWT(t *testing.T, claims map[string]interface{}) string {
	t.Helper()
	headerJSON, err := json.Marshal(map[string]string{"alg": "RS256", "typ": "JWT"})
	if err != nil {
		t.Fatal(err)
	}
	payloadJSON, err := json.Marshal(claims)
	if err != nil {
		t.Fatal(err)
	}
	return base64.RawURLEncoding.EncodeToString(headerJSON) + "." +
		base64.RawURLEncoding.EncodeToString(payloadJSON) + ".signature"
}

func TestParseChatGPTSessionJSON_ValidFreeAndPlus(t *testing.T) {
	now := time.Date(2026, 12, 30, 4, 0, 0, 0, time.UTC)

	freeToken := buildTestJWT(t, map[string]interface{}{
		"https://api.openai.com/auth": map[string]interface{}{
			"chatgpt_plan_type":  "free",
			"chatgpt_account_id": "acct-free-1",
			"chatgpt_user_id":    "user-free-1",
		},
		"https://api.openai.com/profile": map[string]interface{}{
			"email": "free@example.com",
		},
		"exp": now.Add(24 * time.Hour).Unix(),
	})
	freeRaw, _ := json.Marshal(map[string]interface{}{
		"user":        map[string]interface{}{"id": "user-free-1", "email": "free@example.com"},
		"expires":     now.Add(48 * time.Hour).Format(time.RFC3339),
		"accessToken": freeToken,
	})

	parsed, err := ParseChatGPTSessionJSON(string(freeRaw), now)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if parsed.Email != "free@example.com" {
		t.Fatalf("email mismatch: got %q", parsed.Email)
	}
	if parsed.PlanType != "free" {
		t.Fatalf("plan mismatch: got %q", parsed.PlanType)
	}
	if parsed.AccountID != "acct-free-1" {
		t.Fatalf("account id mismatch: got %q", parsed.AccountID)
	}

	plusToken := buildTestJWT(t, map[string]interface{}{
		"https://api.openai.com/auth": map[string]interface{}{
			"chatgpt_plan_type":                 "plus",
			"chatgpt_subscription_active_until": "2027-01-30T00:00:00Z",
		},
		"exp": now.Add(24 * time.Hour).Unix(),
	})
	plusRaw, _ := json.Marshal(map[string]interface{}{
		"user":        map[string]interface{}{"email": "plus@example.com"},
		"account":     map[string]interface{}{"id": "acct-plus-1", "planType": "plus"},
		"accessToken": plusToken,
	})
	parsedPlus, err := ParseChatGPTSessionJSON("\uFEFF  "+string(plusRaw)+"  ", now)
	if err != nil {
		t.Fatalf("unexpected error for plus: %v", err)
	}
	if parsedPlus.PlanType != "plus" || parsedPlus.SubscriptionUntil != "2027-01-30T00:00:00Z" {
		t.Fatalf("unexpected plus parse result: %+v", parsedPlus)
	}
}

func TestParseChatGPTSessionJSON_RejectsEmptyInvalidAndExpired(t *testing.T) {
	now := time.Date(2026, 12, 30, 4, 0, 0, 0, time.UTC)

	if _, err := ParseChatGPTSessionJSON("{}", now); !errors.Is(err, ErrChatGPTSessionInvalid) {
		t.Fatalf("expected ErrChatGPTSessionInvalid for empty object, got %v", err)
	}
	if _, err := ParseChatGPTSessionJSON("not json", now); !errors.Is(err, ErrChatGPTSessionInvalid) {
		t.Fatalf("expected ErrChatGPTSessionInvalid for invalid json, got %v", err)
	}

	expiredToken := buildTestJWT(t, map[string]interface{}{
		"https://api.openai.com/auth": map[string]interface{}{"chatgpt_plan_type": "free"},
		"exp":                         now.Add(-time.Hour).Unix(),
	})
	expiredRaw, _ := json.Marshal(map[string]interface{}{
		"user":        map[string]interface{}{"email": "old@example.com"},
		"expires":     now.Add(24 * time.Hour).Format(time.RFC3339),
		"accessToken": expiredToken,
	})
	if _, err := ParseChatGPTSessionJSON(string(expiredRaw), now); !errors.Is(err, ErrChatGPTSessionExpired) {
		t.Fatalf("expected ErrChatGPTSessionExpired, got %v", err)
	}
}

func TestIsChatGPTSeriesProduct(t *testing.T) {
	gptProd := &productdomain.Product{
		Category: categorydomain.Category{
			Slug:     "chatgpt-series",
			NameJSON: jsonmap.JSON{"zh-CN": "ChatGPT 系列"},
		},
	}
	if !IsChatGPTSeriesProduct(gptProd) {
		t.Fatal("expected chatgpt-series product to match")
	}

	otherProd := &productdomain.Product{
		Category: categorydomain.Category{
			Slug:     "streaming",
			NameJSON: jsonmap.JSON{"zh-CN": "流媒体会员"},
		},
	}
	if IsChatGPTSeriesProduct(otherProd) {
		t.Fatal("expected non-ChatGPT product not to match")
	}
}
