package smsapi

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"
)

// 协议常量：预留 nexsms，便于后续零侵入扩展。
const (
	ProtocolSMSActivate = "sms_activate"
	ProtocolNexSMS      = "nexsms"
)

// 常见接码平台预设（用于默认 Endpoint 与协议推导）。
const (
	PresetSMSBower = "smsbower"
	PresetHeroSMS  = "herosms"
	PresetGrizzly  = "grizzly"
	PresetNexSMS   = "nexsms"
	PresetCustom   = "custom"
)

// 激活状态枚举（各协议适配器归一化后的统一状态）。
type StatusState string

const (
	StatusWaitCode  StatusState = "WAIT_CODE"
	StatusOK        StatusState = "OK"
	StatusWaitRetry StatusState = "WAIT_RETRY"
	StatusCanceled  StatusState = "CANCEL"
)

// 协议层归一化哨兵错误，供上层应用按错误类型做重试/风控决策。
var (
	ErrUnsupportedProtocol    = errors.New("unsupported sms protocol")
	ErrProtocolNotImplemented = errors.New("sms protocol not implemented yet")
	ErrInvalidConfig          = errors.New("invalid sms adapter config")
	ErrInvalidCredentials     = errors.New("invalid sms provider credentials")
	ErrInsufficientBalance    = errors.New("insufficient sms provider balance")
	ErrNoNumbers              = errors.New("no sms numbers available")
	ErrEarlyCancelDenied      = errors.New("early cancel denied by sms provider")
	ErrCancelRefused          = errors.New("cancel refused by sms provider")
	ErrActivationNotFound     = errors.New("sms activation not found")
)

// PresetSpec 描述一个内置接码平台的默认协议与公开网关地址。
type PresetSpec struct {
	Key             string
	Label           string
	Protocol        string
	DefaultEndpoint string
	Implemented     bool
}

var builtinPresets = []PresetSpec{
	{
		Key:             PresetSMSBower,
		Label:           "SMSBower",
		Protocol:        ProtocolSMSActivate,
		DefaultEndpoint: "https://smsbower.page/stubs/handler_api.php",
		Implemented:     true,
	},
	{
		Key:             PresetHeroSMS,
		Label:           "HeroSMS",
		Protocol:        ProtocolSMSActivate,
		DefaultEndpoint: "https://hero-sms.com/stubs/handler_api.php",
		Implemented:     true,
	},
	{
		Key:             PresetGrizzly,
		Label:           "Grizzly SMS",
		Protocol:        ProtocolSMSActivate,
		DefaultEndpoint: "https://api.grizzlysms.com/stubs/handler_api.php",
		Implemented:     true,
	},
	{
		Key:             PresetNexSMS,
		Label:           "NexSMS",
		Protocol:        ProtocolNexSMS,
		DefaultEndpoint: "https://api.nexsms.net",
		Implemented:     false,
	},
	{
		Key:             PresetCustom,
		Label:           "Custom (SMS-Activate)",
		Protocol:        ProtocolSMSActivate,
		DefaultEndpoint: "",
		Implemented:     true,
	},
}

// Presets 返回所有预设规格的拷贝。
func Presets() []PresetSpec {
	out := make([]PresetSpec, len(builtinPresets))
	copy(out, builtinPresets)
	return out
}

// PresetByKey 根据预设键名查找规格。
func PresetByKey(key string) (PresetSpec, bool) {
	normalized := strings.ToLower(strings.TrimSpace(key))
	for _, item := range builtinPresets {
		if item.Key == normalized {
			return item, true
		}
	}
	return PresetSpec{}, false
}

// NormalizeProtocol 归一化协议名称。
func NormalizeProtocol(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "", "sms_activate", "sms-activate", "smsactivate":
		return ProtocolSMSActivate
	case "nexsms", "nex_sms", "nex-sms":
		return ProtocolNexSMS
	default:
		return ""
	}
}

// IsFatalError 判断错误是否为不可重试的致命错误（鉴权失败、余额不足、协议未实现等）。
func IsFatalError(err error) bool {
	return errors.Is(err, ErrInvalidCredentials) ||
		errors.Is(err, ErrInsufficientBalance) ||
		errors.Is(err, ErrUnsupportedProtocol) ||
		errors.Is(err, ErrProtocolNotImplemented) ||
		errors.Is(err, ErrInvalidConfig)
}

// Config 构造接码协议适配器所需的最小配置。
type Config struct {
	Protocol   string
	BaseURL    string
	APIKey     string
	Timeout    time.Duration
	HTTPClient *http.Client
}

// BalanceResult 余额查询结果。
type BalanceResult struct {
	Balance  string `json:"balance"`
	Currency string `json:"currency,omitempty"`
	Raw      string `json:"raw,omitempty"`
}

// Country 上游国家信息。
type Country struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	NameZH string `json:"name_zh,omitempty"`
	Prefix string `json:"prefix,omitempty"`
}

// PriceOffer 某个国家+服务的单条报价与库存档位。
type PriceOffer struct {
	CountryID   string `json:"country_id"`
	ServiceCode string `json:"service_code"`
	ProviderID  string `json:"provider_id,omitempty"`
	Price       string `json:"price"`
	Count       int    `json:"count"`
}

// AcquireRequest 取号请求参数。
type AcquireRequest struct {
	ServiceCode string
	CountryID   string
	MinPrice    string
	MaxPrice    string
	ProviderIDs string
}

// Activation 一次已购号码的激活句柄。
// Handle 对 sms-activate 为 activationId，对未来的 nexsms 为纯数字手机号。
type Activation struct {
	Handle      string
	Phone       string
	ServiceCode string
	CountryID   string
	Price       string
}

// StatusResult 查询验证码响应。
type StatusResult struct {
	State   StatusState
	Code    string
	RawText string
}

// DeliverabilityStat 表示某国家在指定服务与统计窗口下的接码成功率（0~100 百分比）。
type DeliverabilityStat struct {
	CountryID   string  `json:"country_id"`
	SuccessRate float64 `json:"success_rate"`
}

// DeliverabilityQuerier 为可选扩展能力接口：查询上游按国家的接码成功率统计（如 HeroSMS v1 REST）。
// 未实现该能力的上游协议无需改动，上层动态选品引擎会自动回落到价格与库存维度。
type DeliverabilityQuerier interface {
	GetDeliverability(ctx context.Context, serviceCode string, intervalHours int, successCount string) ([]DeliverabilityStat, error)
}

// Adapter 统一的接码上游协议抽象接口。
// sms-activate 与未来接入的 nexsms 均实现此接口，上层业务与协议细节完全解耦。
type Adapter interface {
	Protocol() string
	GetBalance(ctx context.Context) (*BalanceResult, error)
	GetCountries(ctx context.Context) ([]Country, error)
	GetPrices(ctx context.Context, serviceCode string, countryID string) ([]PriceOffer, error)
	AcquireNumber(ctx context.Context, req AcquireRequest) (*Activation, error)
	GetStatus(ctx context.Context, handle string) (*StatusResult, error)
	Complete(ctx context.Context, handle string) error
	Cancel(ctx context.Context, handle string) error
	RequestAdditional(ctx context.Context, handle string) error
}

// NewAdapter 按协议工厂创建对应的接码适配器。
func NewAdapter(cfg Config) (Adapter, error) {
	protocol := NormalizeProtocol(cfg.Protocol)
	if protocol == "" {
		return nil, fmt.Errorf("%w: %s", ErrUnsupportedProtocol, strings.TrimSpace(cfg.Protocol))
	}
	baseURL := strings.TrimSpace(cfg.BaseURL)
	apiKey := strings.TrimSpace(cfg.APIKey)
	if baseURL == "" || apiKey == "" {
		return nil, ErrInvalidConfig
	}
	switch protocol {
	case ProtocolSMSActivate:
		return NewSMSActivateAdapter(cfg), nil
	case ProtocolNexSMS:
		return nil, fmt.Errorf("%w: %s", ErrProtocolNotImplemented, protocol)
	default:
		return nil, fmt.Errorf("%w: %s", ErrUnsupportedProtocol, protocol)
	}
}
