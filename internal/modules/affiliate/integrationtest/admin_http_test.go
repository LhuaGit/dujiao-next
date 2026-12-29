package integrationtest

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/dujiao-next/internal/constants"
	affiliatedomain "github.com/dujiao-next/internal/modules/affiliate/domain"
	affiliatetransport "github.com/dujiao-next/internal/modules/affiliate/transport/http"
	"github.com/dujiao-next/internal/platform/http/response"

	"github.com/gin-gonic/gin"
)

type adminAffiliateResponse struct {
	StatusCode int             `json:"status_code"`
	Msg        string          `json:"msg"`
	Data       json.RawMessage `json:"data"`
}

func setupAdminAffiliateHTTPTest(t *testing.T) (*httptest.Server, func(method, path string, body any) adminAffiliateResponse, *affiliatedomain.Profile, uint, uint) {
	t.Helper()

	svc, db, _ := setupAffiliateServiceTest(t)
	if err := db.AutoMigrate(&affiliatedomain.Commission{}, &affiliatedomain.WithdrawRequest{}); err != nil {
		t.Fatalf("auto migrate: %v", err)
	}

	existingUser := createAffiliateTestUser(t, db, "agent-http-1@example.com")
	existingProfile := createAffiliateTestProfile(t, db, existingUser.ID, "AGENTH01", constants.AffiliateProfileStatusActive)
	unopenedUser := createAffiliateTestUser(t, db, "agent-http-2@example.com")
	disabledUser := createAffiliateTestUser(t, db, "agent-http-disabled@example.com")
	if err := db.Model(&disabledUser).Update("status", constants.UserStatusDisabled).Error; err != nil {
		t.Fatalf("disable user: %v", err)
	}

	gin.SetMode(gin.TestMode)
	router := gin.New()
	handler := affiliatetransport.NewAdminHandler(svc)
	affiliatetransport.RegisterAdminRoutes(router.Group("/api/v1/admin"), handler)

	server := httptest.NewServer(router)
	t.Cleanup(server.Close)

	doReq := func(method, path string, body any) adminAffiliateResponse {
		t.Helper()
		var reader *bytes.Reader
		if body != nil {
			raw, err := json.Marshal(body)
			if err != nil {
				t.Fatalf("marshal body: %v", err)
			}
			reader = bytes.NewReader(raw)
		} else {
			reader = bytes.NewReader(nil)
		}
		req, err := http.NewRequest(method, server.URL+path, reader)
		if err != nil {
			t.Fatalf("new request: %v", err)
		}
		if body != nil {
			req.Header.Set("Content-Type", "application/json")
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatalf("do request %s %s: %v", method, path, err)
		}
		defer resp.Body.Close()

		var payload adminAffiliateResponse
		if err := json.NewDecoder(resp.Body).Decode(&payload); err != nil {
			t.Fatalf("decode response %s %s: %v", method, path, err)
		}
		return payload
	}

	return server, doReq, &existingProfile, unopenedUser.ID, disabledUser.ID
}

func TestAdminAffiliateCommissionRateEndpoints(t *testing.T) {
	_, doReq, existingProfile, unopenedUserID, disabledUserID := setupAdminAffiliateHTTPTest(t)

	// 1. 单条设置独立比例
	res := doReq(http.MethodPatch, fmt.Sprintf("/api/v1/admin/affiliates/users/%d/commission-rate", existingProfile.ID), map[string]any{
		"commission_rate_percent": 25.5,
	})
	if res.StatusCode != response.CodeOK {
		t.Fatalf("patch rate status=%d msg=%s", res.StatusCode, res.Msg)
	}
	var updated affiliatedomain.Profile
	if err := json.Unmarshal(res.Data, &updated); err != nil {
		t.Fatalf("unmarshal profile: %v", err)
	}
	if updated.CommissionRatePercent == nil || updated.CommissionRatePercent.String() != "25.50" {
		t.Fatalf("expected 25.50, got %+v", updated.CommissionRatePercent)
	}

	// 2. 缺少字段与越界比例应拒绝
	if bad := doReq(http.MethodPatch, fmt.Sprintf("/api/v1/admin/affiliates/users/%d/commission-rate", existingProfile.ID), map[string]any{}); bad.StatusCode != response.CodeBadRequest {
		t.Fatalf("missing field status=%d, want 400", bad.StatusCode)
	}
	if bad := doReq(http.MethodPatch, fmt.Sprintf("/api/v1/admin/affiliates/users/%d/commission-rate", existingProfile.ID), map[string]any{"commission_rate_percent": 120}); bad.StatusCode != response.CodeBadRequest {
		t.Fatalf("over 100 status=%d, want 400", bad.StatusCode)
	}

	// 3. 按用户 ID 新增独立比例（自动开通推广返利）
	res = doReq(http.MethodPost, "/api/v1/admin/affiliates/users/commission-rate", map[string]any{
		"user_id":                 unopenedUserID,
		"commission_rate_percent": "30",
	})
	if res.StatusCode != response.CodeOK {
		t.Fatalf("upsert rate status=%d msg=%s", res.StatusCode, res.Msg)
	}
	var autoOpened affiliatedomain.Profile
	if err := json.Unmarshal(res.Data, &autoOpened); err != nil {
		t.Fatalf("unmarshal auto-opened profile: %v", err)
	}
	if autoOpened.UserID != unopenedUserID || autoOpened.AffiliateCode == "" || autoOpened.CommissionRatePercent == nil || autoOpened.CommissionRatePercent.String() != "30.00" {
		t.Fatalf("unexpected auto-opened profile: %+v", autoOpened)
	}

	// 禁用用户或不存在用户校验
	if bad := doReq(http.MethodPost, "/api/v1/admin/affiliates/users/commission-rate", map[string]any{
		"user_id":                 disabledUserID,
		"commission_rate_percent": 20,
	}); bad.StatusCode != response.CodeBadRequest {
		t.Fatalf("disabled user status=%d, want 400", bad.StatusCode)
	}
	if missing := doReq(http.MethodPost, "/api/v1/admin/affiliates/users/commission-rate", map[string]any{
		"user_id":                 999999,
		"commission_rate_percent": 20,
	}); missing.StatusCode != response.CodeNotFound {
		t.Fatalf("missing user status=%d, want 404", missing.StatusCode)
	}

	// 4. 显式 null 清除单条比例，并校验 has_custom_rate 筛选
	res = doReq(http.MethodPatch, fmt.Sprintf("/api/v1/admin/affiliates/users/%d/commission-rate", existingProfile.ID), map[string]any{
		"commission_rate_percent": nil,
	})
	if res.StatusCode != response.CodeOK {
		t.Fatalf("clear rate status=%d msg=%s", res.StatusCode, res.Msg)
	}
	var cleared affiliatedomain.Profile
	if err := json.Unmarshal(res.Data, &cleared); err != nil {
		t.Fatalf("unmarshal cleared profile: %v", err)
	}
	if cleared.CommissionRatePercent != nil {
		t.Fatalf("expected nil rate after clear, got %+v", cleared.CommissionRatePercent)
	}

	customList := doReq(http.MethodGet, "/api/v1/admin/affiliates/users?has_custom_rate=true", nil)
	if customList.StatusCode != response.CodeOK {
		t.Fatalf("list has_custom_rate=true status=%d", customList.StatusCode)
	}
	var customItems []struct {
		Profile affiliatedomain.Profile `json:"profile"`
	}
	if err := json.Unmarshal(customList.Data, &customItems); err != nil {
		t.Fatalf("unmarshal custom list: %v", err)
	}
	if len(customItems) != 1 || customItems[0].Profile.ID != autoOpened.ID {
		t.Fatalf("expected only autoOpened profile in custom list, got %+v", customItems)
	}

	// 5. 批量设置比例 & 批量恢复默认
	batchRes := doReq(http.MethodPatch, "/api/v1/admin/affiliates/users/batch-commission-rate", map[string]any{
		"profile_ids":             []uint{existingProfile.ID, autoOpened.ID},
		"commission_rate_percent": 15,
	})
	if batchRes.StatusCode != response.CodeOK {
		t.Fatalf("batch set status=%d msg=%s", batchRes.StatusCode, batchRes.Msg)
	}
	var batchData struct {
		Updated int64 `json:"updated"`
	}
	if err := json.Unmarshal(batchRes.Data, &batchData); err != nil || batchData.Updated != 2 {
		t.Fatalf("batch set updated=%d err=%v, want 2", batchData.Updated, err)
	}

	resetRes := doReq(http.MethodPatch, "/api/v1/admin/affiliates/users/batch-commission-rate", map[string]any{
		"profile_ids":             []uint{existingProfile.ID, autoOpened.ID},
		"commission_rate_percent": nil,
	})
	if resetRes.StatusCode != response.CodeOK {
		t.Fatalf("batch reset status=%d msg=%s", resetRes.StatusCode, resetRes.Msg)
	}

	afterReset := doReq(http.MethodGet, "/api/v1/admin/affiliates/users?has_custom_rate=true", nil)
	if err := json.Unmarshal(afterReset.Data, &customItems); err != nil {
		t.Fatalf("unmarshal custom list after reset: %v", err)
	}
	if len(customItems) != 0 {
		t.Fatalf("expected 0 custom items after batch reset, got %d", len(customItems))
	}
}
