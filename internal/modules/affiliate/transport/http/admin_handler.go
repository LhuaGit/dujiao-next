package affiliatehttp

import (
	"encoding/json"
	"errors"
	"strings"

	affiliatedomain "github.com/dujiao-next/internal/modules/affiliate/domain"

	"github.com/dujiao-next/internal/constants"
	affiliateapp "github.com/dujiao-next/internal/modules/affiliate/application"
	"github.com/dujiao-next/internal/platform/http/ginutil"
	"github.com/dujiao-next/internal/platform/http/response"
	"github.com/dujiao-next/internal/shared/money"

	"github.com/gin-gonic/gin"
)

// AdminService 是后台推广返利管理端口。
type AdminService interface {
	ListAdminUsers(filter affiliateapp.AdminProfileListFilter) ([]affiliateapp.AdminUserItem, int64, error)
	ListAdminCommissions(filter affiliateapp.AdminCommissionListFilter) ([]affiliatedomain.Commission, int64, error)
	ListAdminWithdraws(filter affiliateapp.AdminWithdrawListFilter) ([]affiliatedomain.WithdrawRequest, int64, error)
	UpdateAffiliateProfileStatus(profileID uint, status string) (*affiliatedomain.Profile, error)
	BatchUpdateAffiliateProfileStatus(profileIDs []uint, status string) (int64, error)
	UpdateAffiliateProfileCommissionRate(profileID uint, rate *money.Amount) (*affiliatedomain.Profile, error)
	BatchUpdateAffiliateProfileCommissionRate(profileIDs []uint, rate *money.Amount) (int64, error)
	SetUserAffiliateCommissionRate(userID uint, rate *money.Amount) (*affiliatedomain.Profile, error)
	ReviewWithdraw(adminID, withdrawID uint, action, reason string) (*affiliatedomain.WithdrawRequest, error)
}

type profileStatusRequest struct {
	Status string `json:"status" binding:"required"`
}

type batchProfileStatusRequest struct {
	ProfileIDs []uint `json:"profile_ids" binding:"required"`
	Status     string `json:"status" binding:"required"`
}

type profileCommissionRateRequest struct {
	CommissionRatePercent json.RawMessage `json:"commission_rate_percent"`
}

type batchProfileCommissionRateRequest struct {
	ProfileIDs            []uint          `json:"profile_ids" binding:"required"`
	CommissionRatePercent json.RawMessage `json:"commission_rate_percent"`
}

type upsertUserCommissionRateRequest struct {
	UserID                uint            `json:"user_id" binding:"required"`
	CommissionRatePercent json.RawMessage `json:"commission_rate_percent"`
}

type reviewWithdrawRequest struct {
	Reason string `json:"reason"`
}

// AdminHandler 处理后台推广返利管理请求。
type AdminHandler struct {
	svc AdminService
}

func NewAdminHandler(svc AdminService) *AdminHandler {
	if svc == nil {
		panic("affiliate admin handler: service is nil")
	}
	return &AdminHandler{svc: svc}
}

// ListAffiliateUsers 管理端推广用户列表
func (h *AdminHandler) ListAffiliateUsers(c *gin.Context) {
	page, pageSize := ginutil.ParsePagination(c)
	userID, _ := ginutil.ParseQueryUint(c.Query("user_id"), false)
	hasCustomRate, err := ginutil.ParseQueryBoolPtr(c, "has_custom_rate")
	if err != nil {
		ginutil.RespondError(c, response.CodeBadRequest, "error.bad_request", nil)
		return
	}

	rows, total, err := h.svc.ListAdminUsers(affiliateapp.AdminProfileListFilter{
		Page:          page,
		PageSize:      pageSize,
		UserID:        userID,
		Status:        strings.TrimSpace(c.Query("status")),
		Code:          strings.TrimSpace(c.Query("code")),
		Keyword:       strings.TrimSpace(c.Query("keyword")),
		HasCustomRate: hasCustomRate,
	})
	if err != nil {
		ginutil.RespondError(c, response.CodeInternal, "error.user_fetch_failed", err)
		return
	}
	response.SuccessWithPage(c, rows, response.BuildPagination(page, pageSize, total))
}

// ListAffiliateCommissions 管理端佣金列表
func (h *AdminHandler) ListAffiliateCommissions(c *gin.Context) {
	page, pageSize := ginutil.ParsePagination(c)
	profileID, _ := ginutil.ParseQueryUint(c.Query("affiliate_profile_id"), false)

	rows, total, err := h.svc.ListAdminCommissions(affiliateapp.AdminCommissionListFilter{
		Page:               page,
		PageSize:           pageSize,
		AffiliateProfileID: profileID,
		OrderNo:            strings.TrimSpace(c.Query("order_no")),
		Status:             strings.TrimSpace(c.Query("status")),
		Keyword:            strings.TrimSpace(c.Query("keyword")),
	})
	if err != nil {
		ginutil.RespondError(c, response.CodeInternal, "error.user_fetch_failed", err)
		return
	}
	response.SuccessWithPage(c, rows, response.BuildPagination(page, pageSize, total))
}

// ListAffiliateWithdraws 管理端提现审核列表
func (h *AdminHandler) ListAffiliateWithdraws(c *gin.Context) {
	page, pageSize := ginutil.ParsePagination(c)
	profileID, _ := ginutil.ParseQueryUint(c.Query("affiliate_profile_id"), false)

	rows, total, err := h.svc.ListAdminWithdraws(affiliateapp.AdminWithdrawListFilter{
		Page:               page,
		PageSize:           pageSize,
		AffiliateProfileID: profileID,
		Status:             strings.TrimSpace(c.Query("status")),
		Keyword:            strings.TrimSpace(c.Query("keyword")),
	})
	if err != nil {
		ginutil.RespondError(c, response.CodeInternal, "error.user_fetch_failed", err)
		return
	}
	response.SuccessWithPage(c, rows, response.BuildPagination(page, pageSize, total))
}

// UpdateAffiliateUserStatus 管理端更新返利用户状态
func (h *AdminHandler) UpdateAffiliateUserStatus(c *gin.Context) {
	id, err := ginutil.ParseParamUint(c, "id")
	if err != nil {
		ginutil.RespondError(c, response.CodeBadRequest, "error.bad_request", nil)
		return
	}

	var req profileStatusRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		ginutil.RespondBindError(c, err)
		return
	}

	row, err := h.svc.UpdateAffiliateProfileStatus(id, strings.TrimSpace(req.Status))
	if err != nil {
		switch {
		case errors.Is(err, affiliateapp.ErrNotFound):
			ginutil.RespondError(c, response.CodeNotFound, "error.bad_request", nil)
		case errors.Is(err, affiliateapp.ErrProfileStatusInvalid):
			ginutil.RespondError(c, response.CodeBadRequest, "error.bad_request", nil)
		default:
			ginutil.RespondError(c, response.CodeInternal, "error.save_failed", err)
		}
		return
	}
	response.Success(c, row)
}

// BatchUpdateAffiliateUserStatus 管理端批量更新返利用户状态
func (h *AdminHandler) BatchUpdateAffiliateUserStatus(c *gin.Context) {
	var req batchProfileStatusRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		ginutil.RespondBindError(c, err)
		return
	}
	if len(req.ProfileIDs) == 0 {
		ginutil.RespondError(c, response.CodeBadRequest, "error.bad_request", nil)
		return
	}
	updated, err := h.svc.BatchUpdateAffiliateProfileStatus(req.ProfileIDs, strings.TrimSpace(req.Status))
	if err != nil {
		switch {
		case errors.Is(err, affiliateapp.ErrProfileStatusInvalid):
			ginutil.RespondError(c, response.CodeBadRequest, "error.bad_request", nil)
		default:
			ginutil.RespondError(c, response.CodeInternal, "error.save_failed", err)
		}
		return
	}
	response.Success(c, gin.H{"updated": updated})
}

// UpdateAffiliateUserCommissionRate 管理端更新单个返利用户的独立返佣比例（传 null 恢复默认规则）
func (h *AdminHandler) UpdateAffiliateUserCommissionRate(c *gin.Context) {
	id, err := ginutil.ParseParamUint(c, "id")
	if err != nil {
		ginutil.RespondError(c, response.CodeBadRequest, "error.bad_request", nil)
		return
	}

	var req profileCommissionRateRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		ginutil.RespondBindError(c, err)
		return
	}
	rate, provided, err := parseCommissionRateField(req.CommissionRatePercent)
	if !provided {
		ginutil.RespondError(c, response.CodeBadRequest, "error.bad_request", nil)
		return
	}
	if err != nil {
		ginutil.RespondError(c, response.CodeBadRequest, "error.affiliate_commission_rate_invalid", nil)
		return
	}

	row, err := h.svc.UpdateAffiliateProfileCommissionRate(id, rate)
	if err != nil {
		switch {
		case errors.Is(err, affiliateapp.ErrNotFound):
			ginutil.RespondError(c, response.CodeNotFound, "error.bad_request", nil)
		case errors.Is(err, affiliateapp.ErrCommissionRateInvalid):
			ginutil.RespondError(c, response.CodeBadRequest, "error.affiliate_commission_rate_invalid", nil)
		default:
			ginutil.RespondError(c, response.CodeInternal, "error.save_failed", err)
		}
		return
	}
	response.Success(c, row)
}

// BatchUpdateAffiliateUserCommissionRate 管理端批量更新返利用户的独立返佣比例（传 null 批量恢复默认规则）
func (h *AdminHandler) BatchUpdateAffiliateUserCommissionRate(c *gin.Context) {
	var req batchProfileCommissionRateRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		ginutil.RespondBindError(c, err)
		return
	}
	if len(req.ProfileIDs) == 0 {
		ginutil.RespondError(c, response.CodeBadRequest, "error.bad_request", nil)
		return
	}
	rate, provided, err := parseCommissionRateField(req.CommissionRatePercent)
	if !provided {
		ginutil.RespondError(c, response.CodeBadRequest, "error.bad_request", nil)
		return
	}
	if err != nil {
		ginutil.RespondError(c, response.CodeBadRequest, "error.affiliate_commission_rate_invalid", nil)
		return
	}

	updated, err := h.svc.BatchUpdateAffiliateProfileCommissionRate(req.ProfileIDs, rate)
	if err != nil {
		switch {
		case errors.Is(err, affiliateapp.ErrCommissionRateInvalid):
			ginutil.RespondError(c, response.CodeBadRequest, "error.affiliate_commission_rate_invalid", nil)
		default:
			ginutil.RespondError(c, response.CodeInternal, "error.save_failed", err)
		}
		return
	}
	response.Success(c, gin.H{"updated": updated})
}

// UpsertAffiliateUserCommissionRate 管理端按用户 ID 设置独立返佣比例（未开通推广返利时自动开通）
func (h *AdminHandler) UpsertAffiliateUserCommissionRate(c *gin.Context) {
	var req upsertUserCommissionRateRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		ginutil.RespondBindError(c, err)
		return
	}
	if req.UserID == 0 {
		ginutil.RespondError(c, response.CodeBadRequest, "error.bad_request", nil)
		return
	}
	rate, provided, err := parseCommissionRateField(req.CommissionRatePercent)
	if !provided {
		ginutil.RespondError(c, response.CodeBadRequest, "error.bad_request", nil)
		return
	}
	if err != nil {
		ginutil.RespondError(c, response.CodeBadRequest, "error.affiliate_commission_rate_invalid", nil)
		return
	}

	row, err := h.svc.SetUserAffiliateCommissionRate(req.UserID, rate)
	if err != nil {
		switch {
		case errors.Is(err, affiliateapp.ErrNotFound):
			ginutil.RespondError(c, response.CodeNotFound, "error.user_not_found", nil)
		case errors.Is(err, affiliateapp.ErrUserDisabled):
			ginutil.RespondError(c, response.CodeBadRequest, "error.user_disabled", nil)
		case errors.Is(err, affiliateapp.ErrCommissionRateInvalid):
			ginutil.RespondError(c, response.CodeBadRequest, "error.affiliate_commission_rate_invalid", nil)
		default:
			ginutil.RespondError(c, response.CodeInternal, "error.save_failed", err)
		}
		return
	}
	response.Success(c, row)
}

func parseCommissionRateField(raw json.RawMessage) (rate *money.Amount, provided bool, err error) {
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" {
		return nil, false, nil
	}
	if trimmed == "null" {
		return nil, true, nil
	}
	var amount money.Amount
	if err := json.Unmarshal(raw, &amount); err != nil {
		return nil, true, err
	}
	return &amount, true, nil
}

// RejectAffiliateWithdraw 拒绝提现申请
func (h *AdminHandler) RejectAffiliateWithdraw(c *gin.Context) {
	adminID, ok := ginutil.GetAdminID(c)
	if !ok {
		return
	}
	id, err := ginutil.ParseParamUint(c, "id")
	if err != nil {
		ginutil.RespondError(c, response.CodeBadRequest, "error.bad_request", nil)
		return
	}

	var req reviewWithdrawRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		ginutil.RespondBindError(c, err)
		return
	}
	row, err := h.svc.ReviewWithdraw(adminID, id, constants.AffiliateWithdrawActionReject, req.Reason)
	if err != nil {
		switch {
		case errors.Is(err, affiliateapp.ErrNotFound):
			ginutil.RespondError(c, response.CodeNotFound, "error.bad_request", nil)
		case errors.Is(err, affiliateapp.ErrWithdrawStatusInvalid):
			ginutil.RespondError(c, response.CodeBadRequest, "error.bad_request", nil)
		default:
			ginutil.RespondError(c, response.CodeInternal, "error.save_failed", err)
		}
		return
	}
	response.Success(c, row)
}

// PayAffiliateWithdraw 标记提现已支付
func (h *AdminHandler) PayAffiliateWithdraw(c *gin.Context) {
	adminID, ok := ginutil.GetAdminID(c)
	if !ok {
		return
	}
	id, err := ginutil.ParseParamUint(c, "id")
	if err != nil {
		ginutil.RespondError(c, response.CodeBadRequest, "error.bad_request", nil)
		return
	}
	row, err := h.svc.ReviewWithdraw(adminID, id, constants.AffiliateWithdrawActionPay, "")
	if err != nil {
		switch {
		case errors.Is(err, affiliateapp.ErrNotFound):
			ginutil.RespondError(c, response.CodeNotFound, "error.bad_request", nil)
		case errors.Is(err, affiliateapp.ErrWithdrawStatusInvalid):
			ginutil.RespondError(c, response.CodeBadRequest, "error.bad_request", nil)
		default:
			ginutil.RespondError(c, response.CodeInternal, "error.save_failed", err)
		}
		return
	}
	response.Success(c, row)
}
