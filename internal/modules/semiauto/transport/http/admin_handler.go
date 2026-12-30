package http

import (
	"context"
	"errors"
	"time"

	semiautocontract "github.com/dujiao-next/internal/modules/semiauto/contract"
	semiautodomain "github.com/dujiao-next/internal/modules/semiauto/domain"
	"github.com/dujiao-next/internal/platform/http/ginutil"
	"github.com/dujiao-next/internal/platform/http/response"

	"github.com/gin-gonic/gin"
)

// AdminService 后台管理半自动直充渠道与订单关联任务的最小用例接口。
type AdminService interface {
	ListChannels() ([]semiautodomain.Channel, error)
	UpsertChannel(channelType string, input semiautocontract.UpsertChannelInput) (*semiautodomain.Channel, error)
	TestChannel(ctx context.Context, channelType string) (*semiautocontract.ChannelTestResult, error)
	GetOrderTasks(orderID uint) ([]semiautodomain.Task, error)
	BindOrderTask(ctx context.Context, input semiautocontract.BindOrderTaskInput) (*semiautodomain.Task, error)
	SyncTask(ctx context.Context, taskID uint) (*semiautodomain.Task, error)
	ConfirmUpstreamDelivery(ctx context.Context, taskID uint) (*semiautodomain.Task, error)
}

// AdminHandler 处理管理后台半自动直充渠道配置与订单绑定同步请求。
type AdminHandler struct {
	svc AdminService
}

func NewAdminHandler(svc AdminService) *AdminHandler {
	return &AdminHandler{svc: svc}
}

// ListChannels GET /admin/semiauto/channels
func (h *AdminHandler) ListChannels(c *gin.Context) {
	items, err := h.svc.ListChannels()
	if err != nil {
		ginutil.RespondError(c, response.CodeInternal, "error.semiauto_channel_fetch_failed", err)
		return
	}
	response.Success(c, gin.H{"items": items})
}

type upsertChannelRequest struct {
	Name                string  `json:"name"`
	BaseURL             string  `json:"base_url"`
	Cookie              *string `json:"cookie"`
	ClearCookie         bool    `json:"clear_cookie"`
	UserAgent           string  `json:"user_agent"`
	Status              string  `json:"status"`
	AutoDeliverOnVerify *bool   `json:"auto_deliver_on_verify"`
}

// UpsertChannel PUT /admin/semiauto/channels/:channel_type
func (h *AdminHandler) UpsertChannel(c *gin.Context) {
	channelType := c.Param("channel_type")
	var req upsertChannelRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		ginutil.RespondBindError(c, err)
		return
	}
	updated, err := h.svc.UpsertChannel(channelType, semiautocontract.UpsertChannelInput{
		Name:                req.Name,
		BaseURL:             req.BaseURL,
		Cookie:              req.Cookie,
		ClearCookie:         req.ClearCookie,
		UserAgent:           req.UserAgent,
		Status:              req.Status,
		AutoDeliverOnVerify: req.AutoDeliverOnVerify,
	})
	if err != nil {
		respondAdminSemiAutoError(c, err, "error.semiauto_channel_save_failed")
		return
	}
	response.Success(c, updated)
}

// TestChannel POST /admin/semiauto/channels/:channel_type/test
func (h *AdminHandler) TestChannel(c *gin.Context) {
	channelType := c.Param("channel_type")
	ctx, cancel := context.WithTimeout(c.Request.Context(), 25*time.Second)
	defer cancel()

	res, err := h.svc.TestChannel(ctx, channelType)
	if err != nil {
		respondAdminSemiAutoError(c, err, "error.semiauto_upstream_unavailable")
		return
	}
	response.Success(c, res)
}

// GetOrderTasks GET /admin/semiauto/orders/:order_id/tasks
func (h *AdminHandler) GetOrderTasks(c *gin.Context) {
	orderID, err := ginutil.ParseParamUint(c, "order_id")
	if err != nil || orderID == 0 {
		ginutil.RespondError(c, response.CodeBadRequest, "error.bad_request", err)
		return
	}
	items, err := h.svc.GetOrderTasks(orderID)
	if err != nil {
		respondAdminSemiAutoError(c, err, "error.semiauto_task_fetch_failed")
		return
	}
	response.Success(c, gin.H{"items": items})
}

type bindOrderTaskRequest struct {
	OrderItemID      uint   `json:"order_item_id"`
	ExternalOrderRef string `json:"external_order_ref" binding:"required"`
}

// BindOrderTask POST /admin/semiauto/orders/:order_id/bind
func (h *AdminHandler) BindOrderTask(c *gin.Context) {
	orderID, err := ginutil.ParseParamUint(c, "order_id")
	if err != nil || orderID == 0 {
		ginutil.RespondError(c, response.CodeBadRequest, "error.bad_request", err)
		return
	}
	var req bindOrderTaskRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		ginutil.RespondBindError(c, err)
		return
	}
	adminID, _ := ginutil.GetAdminID(c)
	ctx, cancel := context.WithTimeout(c.Request.Context(), 30*time.Second)
	defer cancel()

	task, err := h.svc.BindOrderTask(ctx, semiautocontract.BindOrderTaskInput{
		OrderID:          orderID,
		OrderItemID:      req.OrderItemID,
		ExternalOrderRef: req.ExternalOrderRef,
		AdminID:          adminID,
	})
	if err != nil {
		respondAdminSemiAutoError(c, err, "error.semiauto_task_bind_failed")
		return
	}
	response.Success(c, task)
}

// SyncTask POST /admin/semiauto/tasks/:id/sync
func (h *AdminHandler) SyncTask(c *gin.Context) {
	taskID, err := ginutil.ParseParamUint(c, "id")
	if err != nil || taskID == 0 {
		ginutil.RespondError(c, response.CodeBadRequest, "error.bad_request", err)
		return
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), 30*time.Second)
	defer cancel()

	task, err := h.svc.SyncTask(ctx, taskID)
	if err != nil {
		respondAdminSemiAutoError(c, err, "error.semiauto_upstream_unavailable")
		return
	}
	response.Success(c, task)
}

// ConfirmUpstreamDelivery POST /admin/semiauto/tasks/:id/confirm-upstream
func (h *AdminHandler) ConfirmUpstreamDelivery(c *gin.Context) {
	taskID, err := ginutil.ParseParamUint(c, "id")
	if err != nil || taskID == 0 {
		ginutil.RespondError(c, response.CodeBadRequest, "error.bad_request", err)
		return
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), 30*time.Second)
	defer cancel()

	task, err := h.svc.ConfirmUpstreamDelivery(ctx, taskID)
	if err != nil {
		respondAdminSemiAutoError(c, err, "error.semiauto_upstream_unavailable")
		return
	}
	response.Success(c, task)
}

func respondAdminSemiAutoError(c *gin.Context, err error, fallbackKey string) {
	switch {
	case errors.Is(err, semiautocontract.ErrChannelNotFound):
		ginutil.RespondError(c, response.CodeNotFound, "error.semiauto_channel_not_found", nil)
	case errors.Is(err, semiautocontract.ErrChannelInvalid):
		ginutil.RespondError(c, response.CodeBadRequest, "error.semiauto_channel_invalid", nil)
	case errors.Is(err, semiautocontract.ErrChannelDisabled):
		ginutil.RespondError(c, response.CodeBadRequest, "error.semiauto_channel_disabled", nil)
	case errors.Is(err, semiautocontract.ErrChannelCookieMissing):
		ginutil.RespondError(c, response.CodeBadRequest, "error.semiauto_channel_cookie_missing", nil)
	case errors.Is(err, semiautocontract.ErrTaskNotFound):
		ginutil.RespondError(c, response.CodeNotFound, "error.semiauto_task_not_found", nil)
	case errors.Is(err, semiautocontract.ErrOrderNotFound):
		ginutil.RespondError(c, response.CodeNotFound, "error.order_not_found", nil)
	case errors.Is(err, semiautocontract.ErrOrderItemNotEligible):
		ginutil.RespondError(c, response.CodeBadRequest, "error.semiauto_order_item_not_eligible", nil)
	case errors.Is(err, semiautocontract.ErrOrderStatusInvalid):
		ginutil.RespondError(c, response.CodeBadRequest, "error.order_status_invalid", nil)
	case errors.Is(err, semiautocontract.ErrExternalOrderRefInvalid):
		ginutil.RespondError(c, response.CodeBadRequest, "error.semiauto_external_order_invalid", nil)
	case errors.Is(err, semiautocontract.ErrAuthExpired):
		ginutil.RespondError(c, response.CodeBadRequest, "error.semiauto_upstream_auth_expired", nil)
	case errors.Is(err, semiautocontract.ErrShieldBlocked):
		ginutil.RespondError(c, response.CodeBadRequest, "error.semiauto_upstream_shield_blocked", nil)
	case errors.Is(err, semiautocontract.ErrUpstreamOrderNotFound):
		ginutil.RespondError(c, response.CodeBadRequest, "error.semiauto_upstream_order_not_found", nil)
	case errors.Is(err, semiautocontract.ErrUpstreamRejected):
		ginutil.RespondError(c, response.CodeBadRequest, "error.semiauto_upstream_rejected", nil)
	case errors.Is(err, semiautocontract.ErrUpstreamUnavailable):
		ginutil.RespondError(c, response.CodeBadRequest, "error.semiauto_upstream_unavailable", nil)
	default:
		ginutil.RespondError(c, response.CodeInternal, fallbackKey, err)
	}
}
