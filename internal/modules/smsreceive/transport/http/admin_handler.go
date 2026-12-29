package smsreceivehttp

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"time"

	smsreceiveapp "github.com/dujiao-next/internal/modules/smsreceive/application"
	smsreceivecontract "github.com/dujiao-next/internal/modules/smsreceive/contract"
	smsreceivedomain "github.com/dujiao-next/internal/modules/smsreceive/domain"
	"github.com/dujiao-next/internal/platform/http/ginutil"
	"github.com/dujiao-next/internal/platform/http/response"
	"github.com/dujiao-next/internal/smsapi"

	"github.com/gin-gonic/gin"
	"github.com/shopspring/decimal"
)

// AdminProviderPort 后台接码渠道管理端口。
type AdminProviderPort interface {
	Presets() []smsapi.PresetSpec
	Create(input smsreceiveapp.CreateProviderInput) (*smsreceivedomain.Provider, error)
	Update(id uint, input smsreceiveapp.UpdateProviderInput) (*smsreceivedomain.Provider, error)
	Delete(id uint) error
	GetByID(id uint) (*smsreceivedomain.Provider, error)
	List(filter smsreceivecontract.ProviderListFilter) ([]smsreceivedomain.Provider, int64, error)
	TestBalance(ctx context.Context, id uint) (*smsapi.BalanceResult, error)
	FetchCountryOffers(ctx context.Context, providerID uint, serviceCode string) ([]smsreceivecontract.CountryOfferView, error)
}

// AdminBindingPort 后台商品接码与国家/动态档位 SKU 同步端口。
type AdminBindingPort interface {
	GetByProductID(productID uint) (*smsreceivedomain.ProductBinding, error)
	UpsertProductBinding(input smsreceiveapp.UpsertBindingInput) (*smsreceivedomain.ProductBinding, error)
	SyncCountrySKUs(input smsreceiveapp.SyncCountriesInput) ([]smsreceivecontract.SyncedSKUResult, error)
	SyncDynamicTiers(ctx context.Context, productID uint) ([]smsreceivecontract.SyncedSKUResult, error)
}

// AdminSessionPort 后台接码会话监控与人工干预端口。
type AdminSessionPort interface {
	AdminListSessions(filter smsreceivecontract.SessionListFilter) ([]smsreceivedomain.Session, int64, error)
	AdminGetSession(sessionID uint) (*smsreceivedomain.Session, error)
	AdminPollSession(ctx context.Context, sessionID uint) (*smsreceivedomain.Session, error)
	AdminRetryAcquire(ctx context.Context, sessionID uint) (*smsreceivedomain.Session, error)
	AdminCancelSession(ctx context.Context, sessionID uint) (*smsreceivedomain.Session, error)
}

// AdminHandler 处理后台接码渠道、商品绑定与会话管理 HTTP。
type AdminHandler struct {
	providers AdminProviderPort
	bindings  AdminBindingPort
	sessions  AdminSessionPort
}

func NewAdminHandler(providers AdminProviderPort, bindings AdminBindingPort, sessions AdminSessionPort) *AdminHandler {
	if providers == nil || bindings == nil || sessions == nil {
		panic("smsreceive admin handler: nil dependency")
	}
	return &AdminHandler{
		providers: providers,
		bindings:  bindings,
		sessions:  sessions,
	}
}

type createProviderRequest struct {
	Name               string  `json:"name" binding:"required"`
	Preset             string  `json:"preset"`
	Protocol           string  `json:"protocol"`
	BaseURL            string  `json:"base_url"`
	APIKey             string  `json:"api_key" binding:"required"`
	Status             string  `json:"status"`
	ExchangeRate       float64 `json:"exchange_rate"`
	PriceMarkupPercent float64 `json:"price_markup_percent"`
	PriceRoundingMode  string  `json:"price_rounding_mode"`
}

type updateProviderRequest struct {
	Name               *string  `json:"name"`
	Preset             *string  `json:"preset"`
	Protocol           *string  `json:"protocol"`
	BaseURL            *string  `json:"base_url"`
	APIKey             *string  `json:"api_key"`
	Status             *string  `json:"status"`
	ExchangeRate       *float64 `json:"exchange_rate"`
	PriceMarkupPercent *float64 `json:"price_markup_percent"`
	PriceRoundingMode  *string  `json:"price_rounding_mode"`
}

// optionalDecimal 兼容 JSON 字符串、数字、空字符串与 null 的可选十进制字段解析器。
type optionalDecimal struct {
	Set   bool
	Value *decimal.Decimal
}

func (o *optionalDecimal) UnmarshalJSON(b []byte) error {
	o.Set = true
	trimmed := strings.TrimSpace(string(b))
	if trimmed == "" || trimmed == "null" || trimmed == `""` {
		o.Value = nil
		return nil
	}
	trimmed = strings.TrimSpace(strings.Trim(trimmed, `"`))
	if trimmed == "" {
		o.Value = nil
		return nil
	}
	parsed, err := decimal.NewFromString(trimmed)
	if err != nil {
		return err
	}
	o.Value = &parsed
	return nil
}

type upsertBindingRequest struct {
	ProviderID             uint            `json:"provider_id" binding:"required"`
	ServiceCode            string          `json:"service_code" binding:"required"`
	PricingMode            string          `json:"pricing_mode"`
	AutoSyncEnabled        *bool           `json:"auto_sync_enabled"`
	SyncIntervalMinutes    *int            `json:"sync_interval_minutes"`
	PriceMarkupPercent     optionalDecimal `json:"price_markup_percent"`
	MinSellPrice           optionalDecimal `json:"min_sell_price"`
	MinMarginPercent       optionalDecimal `json:"min_margin_percent"`
	MinSuccessRate         optionalDecimal `json:"min_success_rate"`
	MinStock               *int            `json:"min_stock"`
	CooldownSeconds        int             `json:"cooldown_seconds"`
	TimeoutSeconds         int             `json:"timeout_seconds"`
	MaxSwitches            int             `json:"max_switches"`
	SwitchCountryThreshold *int            `json:"switch_country_threshold"`
	MinPrice               string          `json:"min_price"`
	MaxPrice               string          `json:"max_price"`
}

type syncCountryReqItem struct {
	CountryCode   string `json:"country_code" binding:"required"`
	CountryName   string `json:"country_name"`
	CountryNameZH string `json:"country_name_zh"`
	UpstreamPrice string `json:"upstream_price"`
	UpstreamStock int    `json:"upstream_stock"`
	ProviderIDs   string `json:"provider_ids"`
	PriceOverride string `json:"price_override"`
	IsActive      *bool  `json:"is_active"`
}

type syncCountrySKUsRequest struct {
	Countries []syncCountryReqItem `json:"countries" binding:"required"`
}

func (h *AdminHandler) GetPresets(c *gin.Context) {
	response.Success(c, h.providers.Presets())
}

func (h *AdminHandler) ListProviders(c *gin.Context) {
	page, pageSize := ginutil.ParsePagination(c)
	list, total, err := h.providers.List(smsreceivecontract.ProviderListFilter{
		Page:     page,
		PageSize: pageSize,
		Status:   strings.TrimSpace(c.Query("status")),
		Protocol: strings.TrimSpace(c.Query("protocol")),
	})
	if err != nil {
		ginutil.RespondError(c, response.CodeInternal, "error.sms_provider_fetch_failed", err)
		return
	}
	response.SuccessWithPage(c, list, response.BuildPagination(page, pageSize, total))
}

func (h *AdminHandler) GetProvider(c *gin.Context) {
	id, err := ginutil.ParseParamUint(c, "id")
	if err != nil {
		ginutil.RespondError(c, response.CodeBadRequest, "error.bad_request", err)
		return
	}
	provider, err := h.providers.GetByID(id)
	if err != nil {
		respondSMSError(c, err, "error.sms_provider_fetch_failed")
		return
	}
	response.Success(c, provider)
}

func (h *AdminHandler) CreateProvider(c *gin.Context) {
	var req createProviderRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		ginutil.RespondError(c, response.CodeBadRequest, "error.bad_request", err)
		return
	}
	provider, err := h.providers.Create(smsreceiveapp.CreateProviderInput{
		Name:               req.Name,
		Preset:             req.Preset,
		Protocol:           req.Protocol,
		BaseURL:            req.BaseURL,
		APIKey:             req.APIKey,
		Status:             req.Status,
		ExchangeRate:       req.ExchangeRate,
		PriceMarkupPercent: req.PriceMarkupPercent,
		PriceRoundingMode:  req.PriceRoundingMode,
	})
	if err != nil {
		respondSMSError(c, err, "error.sms_provider_save_failed")
		return
	}
	response.Success(c, provider)
}

func (h *AdminHandler) UpdateProvider(c *gin.Context) {
	id, err := ginutil.ParseParamUint(c, "id")
	if err != nil {
		ginutil.RespondError(c, response.CodeBadRequest, "error.bad_request", err)
		return
	}
	var req updateProviderRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		ginutil.RespondError(c, response.CodeBadRequest, "error.bad_request", err)
		return
	}
	provider, err := h.providers.Update(id, smsreceiveapp.UpdateProviderInput{
		Name:               req.Name,
		Preset:             req.Preset,
		Protocol:           req.Protocol,
		BaseURL:            req.BaseURL,
		APIKey:             req.APIKey,
		Status:             req.Status,
		ExchangeRate:       req.ExchangeRate,
		PriceMarkupPercent: req.PriceMarkupPercent,
		PriceRoundingMode:  req.PriceRoundingMode,
	})
	if err != nil {
		respondSMSError(c, err, "error.sms_provider_save_failed")
		return
	}
	response.Success(c, provider)
}

func (h *AdminHandler) DeleteProvider(c *gin.Context) {
	id, err := ginutil.ParseParamUint(c, "id")
	if err != nil {
		ginutil.RespondError(c, response.CodeBadRequest, "error.bad_request", err)
		return
	}
	if err := h.providers.Delete(id); err != nil {
		respondSMSError(c, err, "error.sms_provider_delete_failed")
		return
	}
	response.Success(c, gin.H{"deleted": true})
}

func (h *AdminHandler) TestProvider(c *gin.Context) {
	id, err := ginutil.ParseParamUint(c, "id")
	if err != nil {
		ginutil.RespondError(c, response.CodeBadRequest, "error.bad_request", err)
		return
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), 20*time.Second)
	defer cancel()
	res, err := h.providers.TestBalance(ctx, id)
	if err != nil {
		respondSMSError(c, err, "error.sms_upstream_unavailable")
		return
	}
	response.Success(c, res)
}

func (h *AdminHandler) GetProviderCountries(c *gin.Context) {
	id, err := ginutil.ParseParamUint(c, "id")
	if err != nil {
		ginutil.RespondError(c, response.CodeBadRequest, "error.bad_request", err)
		return
	}
	serviceCode := strings.TrimSpace(c.Query("service_code"))
	ctx, cancel := context.WithTimeout(c.Request.Context(), 25*time.Second)
	defer cancel()
	offers, err := h.providers.FetchCountryOffers(ctx, id, serviceCode)
	if err != nil {
		respondSMSError(c, err, "error.sms_upstream_unavailable")
		return
	}
	response.Success(c, offers)
}

func (h *AdminHandler) GetProductBinding(c *gin.Context) {
	productID, err := ginutil.ParseParamUint(c, "product_id")
	if err != nil {
		ginutil.RespondError(c, response.CodeBadRequest, "error.bad_request", err)
		return
	}
	binding, err := h.bindings.GetByProductID(productID)
	if err != nil {
		respondSMSError(c, err, "error.sms_binding_fetch_failed")
		return
	}
	response.Success(c, binding)
}

func (h *AdminHandler) UpsertProductBinding(c *gin.Context) {
	productID, err := ginutil.ParseParamUint(c, "product_id")
	if err != nil {
		ginutil.RespondError(c, response.CodeBadRequest, "error.bad_request", err)
		return
	}
	var req upsertBindingRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		ginutil.RespondError(c, response.CodeBadRequest, "error.bad_request", err)
		return
	}
	binding, err := h.bindings.UpsertProductBinding(smsreceiveapp.UpsertBindingInput{
		ProductID:              productID,
		ProviderID:             req.ProviderID,
		ServiceCode:            req.ServiceCode,
		PricingMode:            req.PricingMode,
		AutoSyncEnabled:        req.AutoSyncEnabled,
		SyncIntervalMinutes:    req.SyncIntervalMinutes,
		PriceMarkupPercent:     req.PriceMarkupPercent.Value,
		MinSellPrice:           req.MinSellPrice.Value,
		MinMarginPercent:       req.MinMarginPercent.Value,
		MinSuccessRate:         req.MinSuccessRate.Value,
		MinStock:               req.MinStock,
		CooldownSeconds:        req.CooldownSeconds,
		TimeoutSeconds:         req.TimeoutSeconds,
		MaxSwitches:            req.MaxSwitches,
		SwitchCountryThreshold: req.SwitchCountryThreshold,
		MinPrice:               req.MinPrice,
		MaxPrice:               req.MaxPrice,
	})
	if err != nil {
		respondSMSError(c, err, "error.sms_binding_save_failed")
		return
	}
	response.Success(c, binding)
}

func (h *AdminHandler) SyncProductCountrySKUs(c *gin.Context) {
	productID, err := ginutil.ParseParamUint(c, "product_id")
	if err != nil {
		ginutil.RespondError(c, response.CodeBadRequest, "error.bad_request", err)
		return
	}
	var req syncCountrySKUsRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		ginutil.RespondError(c, response.CodeBadRequest, "error.bad_request", err)
		return
	}
	countries := make([]smsreceivecontract.SyncCountryInput, 0, len(req.Countries))
	for _, item := range req.Countries {
		upPrice, _ := decimal.NewFromString(strings.TrimSpace(item.UpstreamPrice))
		var override *decimal.Decimal
		if raw := strings.TrimSpace(item.PriceOverride); raw != "" {
			if parsed, parseErr := decimal.NewFromString(raw); parseErr == nil && parsed.GreaterThan(decimal.Zero) {
				override = &parsed
			}
		}
		countries = append(countries, smsreceivecontract.SyncCountryInput{
			CountryCode:   item.CountryCode,
			CountryName:   item.CountryName,
			CountryNameZH: item.CountryNameZH,
			UpstreamPrice: upPrice,
			UpstreamStock: item.UpstreamStock,
			ProviderIDs:   item.ProviderIDs,
			PriceOverride: override,
			IsActive:      item.IsActive,
		})
	}
	synced, err := h.bindings.SyncCountrySKUs(smsreceiveapp.SyncCountriesInput{
		ProductID: productID,
		Countries: countries,
	})
	if err != nil {
		respondSMSError(c, err, "error.sms_binding_save_failed")
		return
	}
	response.Success(c, synced)
}

func (h *AdminHandler) SyncProductDynamicTiers(c *gin.Context) {
	productID, err := ginutil.ParseParamUint(c, "product_id")
	if err != nil {
		ginutil.RespondError(c, response.CodeBadRequest, "error.bad_request", err)
		return
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), 30*time.Second)
	defer cancel()
	synced, err := h.bindings.SyncDynamicTiers(ctx, productID)
	if err != nil {
		respondSMSError(c, err, "error.sms_binding_save_failed")
		return
	}
	response.Success(c, synced)
}

func (h *AdminHandler) ListSessions(c *gin.Context) {
	page, pageSize := ginutil.ParsePagination(c)
	filter := smsreceivecontract.SessionListFilter{
		Page:     page,
		PageSize: pageSize,
		Status:   strings.TrimSpace(c.Query("status")),
		OrderNo:  strings.TrimSpace(c.Query("order_no")),
		Phone:    strings.TrimSpace(c.Query("phone")),
	}
	if pid := strings.TrimSpace(c.Query("provider_id")); pid != "" {
		if parsed, err := strconv.ParseUint(pid, 10, 64); err == nil {
			filter.ProviderID = uint(parsed)
		}
	}
	if nmr := strings.TrimSpace(c.Query("needs_manual_refund")); nmr != "" {
		if parsed, err := strconv.ParseBool(nmr); err == nil {
			filter.NeedsManualRefund = &parsed
		}
	}
	list, total, err := h.sessions.AdminListSessions(filter)
	if err != nil {
		ginutil.RespondError(c, response.CodeInternal, "error.sms_session_fetch_failed", err)
		return
	}
	response.SuccessWithPage(c, list, response.BuildPagination(page, pageSize, total))
}

func (h *AdminHandler) GetSession(c *gin.Context) {
	id, err := ginutil.ParseParamUint(c, "id")
	if err != nil {
		ginutil.RespondError(c, response.CodeBadRequest, "error.bad_request", err)
		return
	}
	sess, err := h.sessions.AdminGetSession(id)
	if err != nil {
		respondSMSError(c, err, "error.sms_session_fetch_failed")
		return
	}
	response.Success(c, sess)
}

func (h *AdminHandler) PollSession(c *gin.Context) {
	id, err := ginutil.ParseParamUint(c, "id")
	if err != nil {
		ginutil.RespondError(c, response.CodeBadRequest, "error.bad_request", err)
		return
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), 20*time.Second)
	defer cancel()
	sess, err := h.sessions.AdminPollSession(ctx, id)
	if err != nil {
		respondSMSError(c, err, "error.sms_upstream_unavailable")
		return
	}
	response.Success(c, sess)
}

func (h *AdminHandler) RetrySession(c *gin.Context) {
	id, err := ginutil.ParseParamUint(c, "id")
	if err != nil {
		ginutil.RespondError(c, response.CodeBadRequest, "error.bad_request", err)
		return
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), 25*time.Second)
	defer cancel()
	sess, err := h.sessions.AdminRetryAcquire(ctx, id)
	if err != nil {
		respondSMSError(c, err, "error.sms_upstream_unavailable")
		return
	}
	response.Success(c, sess)
}

func (h *AdminHandler) CancelSession(c *gin.Context) {
	id, err := ginutil.ParseParamUint(c, "id")
	if err != nil {
		ginutil.RespondError(c, response.CodeBadRequest, "error.bad_request", err)
		return
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), 20*time.Second)
	defer cancel()
	sess, err := h.sessions.AdminCancelSession(ctx, id)
	if err != nil {
		respondSMSError(c, err, "error.sms_cancel_refused")
		return
	}
	response.Success(c, sess)
}

func respondSMSError(c *gin.Context, err error, fallbackKey string) {
	switch {
	case errors.Is(err, smsreceivecontract.ErrProviderNotFound):
		ginutil.RespondError(c, response.CodeNotFound, "error.sms_provider_not_found", nil)
	case errors.Is(err, smsreceivecontract.ErrProviderInvalid):
		ginutil.RespondError(c, response.CodeBadRequest, "error.sms_provider_invalid", nil)
	case errors.Is(err, smsreceivecontract.ErrProviderDisabled):
		ginutil.RespondError(c, response.CodeBadRequest, "error.sms_provider_disabled", nil)
	case errors.Is(err, smsreceivecontract.ErrProviderInUse):
		ginutil.RespondError(c, response.CodeBadRequest, "error.sms_provider_in_use", nil)
	case errors.Is(err, smsreceivecontract.ErrProtocolUnsupported):
		ginutil.RespondError(c, response.CodeBadRequest, "error.sms_protocol_unsupported", nil)
	case errors.Is(err, smsreceivecontract.ErrProtocolNotImplemented):
		ginutil.RespondError(c, response.CodeBadRequest, "error.sms_protocol_not_implemented", nil)
	case errors.Is(err, smsreceivecontract.ErrBindingNotFound), errors.Is(err, smsreceivecontract.ErrSKUBindingNotFound):
		ginutil.RespondError(c, response.CodeNotFound, "error.sms_binding_not_found", nil)
	case errors.Is(err, smsreceivecontract.ErrBindingInvalid):
		ginutil.RespondError(c, response.CodeBadRequest, "error.sms_binding_invalid", nil)
	case errors.Is(err, smsreceivecontract.ErrProductNotFound):
		ginutil.RespondError(c, response.CodeNotFound, "error.product_not_found", nil)
	case errors.Is(err, smsreceivecontract.ErrSessionNotFound), errors.Is(err, smsreceivecontract.ErrOrderNotFound):
		ginutil.RespondError(c, response.CodeNotFound, "error.sms_session_not_found", nil)
	case errors.Is(err, smsreceivecontract.ErrSessionNotActive):
		ginutil.RespondError(c, response.CodeBadRequest, "error.sms_session_not_active", nil)
	case errors.Is(err, smsreceivecontract.ErrSessionSwitching):
		ginutil.RespondError(c, response.CodeBadRequest, "error.sms_session_switching", nil)
	case errors.Is(err, smsreceivecontract.ErrCooldownNotElapsed):
		ginutil.RespondError(c, response.CodeBadRequest, "error.sms_cooldown_not_elapsed", nil)
	case errors.Is(err, smsreceivecontract.ErrSwitchLimitExceeded):
		ginutil.RespondError(c, response.CodeBadRequest, "error.sms_switch_limit_exceeded", nil)
	case errors.Is(err, smsreceivecontract.ErrCodeAlreadyReceived):
		ginutil.RespondError(c, response.CodeBadRequest, "error.sms_code_already_received", nil)
	case errors.Is(err, smsreceivecontract.ErrEarlyCancelDenied):
		ginutil.RespondError(c, response.CodeBadRequest, "error.sms_early_cancel_denied", nil)
	case errors.Is(err, smsreceivecontract.ErrCancelRefused):
		ginutil.RespondError(c, response.CodeBadRequest, "error.sms_cancel_refused", nil)
	case errors.Is(err, smsreceivecontract.ErrNoNumbersAvailable):
		ginutil.RespondError(c, response.CodeBadRequest, "error.sms_no_numbers_available", nil)
	case errors.Is(err, smsreceivecontract.ErrUpstreamBalanceLow):
		ginutil.RespondError(c, response.CodeBadRequest, "error.sms_upstream_balance_low", nil)
	case errors.Is(err, smsreceivecontract.ErrUpstreamCredentials):
		ginutil.RespondError(c, response.CodeBadRequest, "error.sms_upstream_credentials", nil)
	default:
		ginutil.RespondError(c, response.CodeInternal, fallbackKey, err)
	}
}
