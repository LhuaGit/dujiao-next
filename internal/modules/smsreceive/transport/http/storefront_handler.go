package smsreceivehttp

import (
	"context"
	"strings"
	"time"

	reseller "github.com/dujiao-next/internal/modules/reseller/contract"
	smsreceivecontract "github.com/dujiao-next/internal/modules/smsreceive/contract"
	"github.com/dujiao-next/internal/platform/http/ginutil"
	"github.com/dujiao-next/internal/platform/http/response"

	"github.com/gin-gonic/gin"
)

// StorefrontSessionPort 前台（会员/游客）接码操作端口。
type StorefrontSessionPort interface {
	GetOrderSessionsForUser(ctx context.Context, tenant reseller.TenantContext, orderNo string, userID uint) ([]smsreceivecontract.SessionView, error)
	GetOrderSessionsForGuest(ctx context.Context, tenant reseller.TenantContext, orderNo, email, password string) ([]smsreceivecontract.SessionView, error)
	PollSessionForUser(ctx context.Context, tenant reseller.TenantContext, orderNo string, userID uint, sessionID uint) (*smsreceivecontract.SessionView, error)
	PollSessionForGuest(ctx context.Context, tenant reseller.TenantContext, orderNo, email, password string, sessionID uint) (*smsreceivecontract.SessionView, error)
	SwitchNumberForUser(ctx context.Context, tenant reseller.TenantContext, orderNo string, userID uint, sessionID uint) (*smsreceivecontract.SessionView, error)
	SwitchNumberForGuest(ctx context.Context, tenant reseller.TenantContext, orderNo, email, password string, sessionID uint) (*smsreceivecontract.SessionView, error)
	CancelSessionForUser(ctx context.Context, tenant reseller.TenantContext, orderNo string, userID uint, sessionID uint) (*smsreceivecontract.SessionView, error)
	CancelSessionForGuest(ctx context.Context, tenant reseller.TenantContext, orderNo, email, password string, sessionID uint) (*smsreceivecontract.SessionView, error)
}

// StorefrontHandler 处理会员与游客订单页的自动接码交互请求。
type StorefrontHandler struct {
	sessions StorefrontSessionPort
}

func NewStorefrontHandler(sessions StorefrontSessionPort) *StorefrontHandler {
	if sessions == nil {
		panic("smsreceive storefront handler: sessions is nil")
	}
	return &StorefrontHandler{sessions: sessions}
}

func tenantFromRequest(c *gin.Context) reseller.TenantContext {
	return reseller.TenantOrMain(c.Request.Context())
}

// ListUserOrderSessions 会员查询订单下的接码会话列表。
func (h *StorefrontHandler) ListUserOrderSessions(c *gin.Context) {
	uid, ok := ginutil.GetUserID(c)
	if !ok {
		return
	}
	orderNo := strings.TrimSpace(c.Param("order_no"))
	if orderNo == "" {
		ginutil.RespondError(c, response.CodeBadRequest, "error.bad_request", nil)
		return
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), 25*time.Second)
	defer cancel()
	views, err := h.sessions.GetOrderSessionsForUser(ctx, tenantFromRequest(c), orderNo, uid)
	if err != nil {
		respondSMSError(c, err, "error.sms_session_fetch_failed")
		return
	}
	response.Success(c, views)
}

// PollUserSession 会员轮询验证码。
func (h *StorefrontHandler) PollUserSession(c *gin.Context) {
	uid, ok := ginutil.GetUserID(c)
	if !ok {
		return
	}
	orderNo := strings.TrimSpace(c.Param("order_no"))
	sessionID, err := ginutil.ParseParamUint(c, "session_id")
	if orderNo == "" || err != nil {
		ginutil.RespondError(c, response.CodeBadRequest, "error.bad_request", err)
		return
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), 20*time.Second)
	defer cancel()
	view, err := h.sessions.PollSessionForUser(ctx, tenantFromRequest(c), orderNo, uid, sessionID)
	if err != nil {
		respondSMSError(c, err, "error.sms_upstream_unavailable")
		return
	}
	response.Success(c, view)
}

// SwitchUserSession 会员换号（保守策略）。
func (h *StorefrontHandler) SwitchUserSession(c *gin.Context) {
	uid, ok := ginutil.GetUserID(c)
	if !ok {
		return
	}
	orderNo := strings.TrimSpace(c.Param("order_no"))
	sessionID, err := ginutil.ParseParamUint(c, "session_id")
	if orderNo == "" || err != nil {
		ginutil.RespondError(c, response.CodeBadRequest, "error.bad_request", err)
		return
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), 30*time.Second)
	defer cancel()
	view, err := h.sessions.SwitchNumberForUser(ctx, tenantFromRequest(c), orderNo, uid, sessionID)
	if err != nil {
		respondSMSError(c, err, "error.sms_upstream_unavailable")
		return
	}
	response.Success(c, view)
}

// CancelUserSession 会员取消接码（仅标记失效，由人工处理退款）。
func (h *StorefrontHandler) CancelUserSession(c *gin.Context) {
	uid, ok := ginutil.GetUserID(c)
	if !ok {
		return
	}
	orderNo := strings.TrimSpace(c.Param("order_no"))
	sessionID, err := ginutil.ParseParamUint(c, "session_id")
	if orderNo == "" || err != nil {
		ginutil.RespondError(c, response.CodeBadRequest, "error.bad_request", err)
		return
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), 20*time.Second)
	defer cancel()
	view, err := h.sessions.CancelSessionForUser(ctx, tenantFromRequest(c), orderNo, uid, sessionID)
	if err != nil {
		respondSMSError(c, err, "error.sms_cancel_refused")
		return
	}
	response.Success(c, view)
}

func requireGuestCredentials(c *gin.Context) (string, string, bool) {
	email, password, ok := ginutil.GetGuestCredentials(c)
	if !ok || email == "" {
		ginutil.RespondError(c, response.CodeBadRequest, "error.guest_email_required", nil)
		return "", "", false
	}
	if password == "" {
		ginutil.RespondError(c, response.CodeBadRequest, "error.guest_password_required", nil)
		return "", "", false
	}
	return email, password, true
}

// ListGuestOrderSessions 游客查询订单下的接码会话列表。
func (h *StorefrontHandler) ListGuestOrderSessions(c *gin.Context) {
	email, password, ok := requireGuestCredentials(c)
	if !ok {
		return
	}
	orderNo := strings.TrimSpace(c.Param("order_no"))
	if orderNo == "" {
		ginutil.RespondError(c, response.CodeBadRequest, "error.bad_request", nil)
		return
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), 25*time.Second)
	defer cancel()
	views, err := h.sessions.GetOrderSessionsForGuest(ctx, tenantFromRequest(c), orderNo, email, password)
	if err != nil {
		respondSMSError(c, err, "error.sms_session_fetch_failed")
		return
	}
	response.Success(c, views)
}

// PollGuestSession 游客轮询验证码。
func (h *StorefrontHandler) PollGuestSession(c *gin.Context) {
	email, password, ok := requireGuestCredentials(c)
	if !ok {
		return
	}
	orderNo := strings.TrimSpace(c.Param("order_no"))
	sessionID, err := ginutil.ParseParamUint(c, "session_id")
	if orderNo == "" || err != nil {
		ginutil.RespondError(c, response.CodeBadRequest, "error.bad_request", err)
		return
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), 20*time.Second)
	defer cancel()
	view, err := h.sessions.PollSessionForGuest(ctx, tenantFromRequest(c), orderNo, email, password, sessionID)
	if err != nil {
		respondSMSError(c, err, "error.sms_upstream_unavailable")
		return
	}
	response.Success(c, view)
}

// SwitchGuestSession 游客换号（保守策略）。
func (h *StorefrontHandler) SwitchGuestSession(c *gin.Context) {
	email, password, ok := requireGuestCredentials(c)
	if !ok {
		return
	}
	orderNo := strings.TrimSpace(c.Param("order_no"))
	sessionID, err := ginutil.ParseParamUint(c, "session_id")
	if orderNo == "" || err != nil {
		ginutil.RespondError(c, response.CodeBadRequest, "error.bad_request", err)
		return
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), 30*time.Second)
	defer cancel()
	view, err := h.sessions.SwitchNumberForGuest(ctx, tenantFromRequest(c), orderNo, email, password, sessionID)
	if err != nil {
		respondSMSError(c, err, "error.sms_upstream_unavailable")
		return
	}
	response.Success(c, view)
}

// CancelGuestSession 游客取消接码（仅标记失效，由人工处理退款）。
func (h *StorefrontHandler) CancelGuestSession(c *gin.Context) {
	email, password, ok := requireGuestCredentials(c)
	if !ok {
		return
	}
	orderNo := strings.TrimSpace(c.Param("order_no"))
	sessionID, err := ginutil.ParseParamUint(c, "session_id")
	if orderNo == "" || err != nil {
		ginutil.RespondError(c, response.CodeBadRequest, "error.bad_request", err)
		return
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), 20*time.Second)
	defer cancel()
	view, err := h.sessions.CancelSessionForGuest(ctx, tenantFromRequest(c), orderNo, email, password, sessionID)
	if err != nil {
		respondSMSError(c, err, "error.sms_cancel_refused")
		return
	}
	response.Success(c, view)
}
