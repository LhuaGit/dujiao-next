package semiautoapi

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"
)

// 半自动直充渠道类型常量（与商品 fulfillment_type 对齐，便于扩展其他 *-manual 半自动渠道）。
const (
	ChannelXXChunManual = "xxchun-manual"
)

// 凭证类型常量。
const (
	CredentialChatGPTSession = "chatgpt_session"
)

// State 为各半自动上游协议归一化后的统一履约状态。
type State string

const (
	StateAwaitingPayment      State = "awaiting_payment"
	StateWaitingService       State = "waiting_service"
	StateAwaitingCredential   State = "awaiting_credential"
	StateProcessing           State = "processing"
	StateVerificationRequired State = "verification_required"
	StateCompleted            State = "completed"
	StateReviewRequired       State = "review_required"
	StateFailed               State = "failed"
)

// 协议层归一化哨兵错误，供上层状态机决定暂停轮询、提示鉴权或重试。
var (
	ErrUnsupportedChannel  = errors.New("unsupported semiauto channel")
	ErrInvalidConfig       = errors.New("invalid semiauto adapter config")
	ErrInvalidOrderRef     = errors.New("invalid upstream order reference")
	ErrAuthExpired         = errors.New("semiauto upstream cookie expired or unauthenticated")
	ErrShieldBlocked       = errors.New("semiauto upstream anti-bot shield blocked request")
	ErrOrderNotFound       = errors.New("semiauto upstream order not found")
	ErrUpstreamUnavailable = errors.New("semiauto upstream request failed")
	ErrUpstreamRejected    = errors.New("semiauto upstream rejected action")
)

// ChannelSpec 描述一个内置半自动直充渠道的默认站点地址与凭证类型。
type ChannelSpec struct {
	ChannelType    string `json:"channel_type"`
	Label          string `json:"label"`
	DefaultBaseURL string `json:"default_base_url"`
	CredentialKind string `json:"credential_kind"`
	Implemented    bool   `json:"implemented"`
}

var builtinChannels = []ChannelSpec{
	{
		ChannelType:    ChannelXXChunManual,
		Label:          "XXChun (xxchunai.com)",
		DefaultBaseURL: "https://xxchunai.com",
		CredentialKind: CredentialChatGPTSession,
		Implemented:    true,
	},
}

// Channels 返回所有已注册半自动渠道规格的拷贝。
func Channels() []ChannelSpec {
	out := make([]ChannelSpec, len(builtinChannels))
	copy(out, builtinChannels)
	return out
}

// ChannelByType 按渠道类型查找规格。
func ChannelByType(raw string) (ChannelSpec, bool) {
	normalized := NormalizeChannelType(raw)
	for _, spec := range builtinChannels {
		if spec.ChannelType == normalized {
			return spec, true
		}
	}
	return ChannelSpec{}, false
}

// NormalizeChannelType 归一化半自动渠道类型标识。
func NormalizeChannelType(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "xxchun-manual", "xxchun", "xxchun_manual":
		return ChannelXXChunManual
	default:
		return ""
	}
}

// ParseExternalOrderRef 按渠道规则解析管理员粘贴的上游订单链接或纯订单号，返回规范化单号与可跳转链接。
func ParseExternalOrderRef(channelType, baseURL, raw string) (string, string, error) {
	normalized := NormalizeChannelType(channelType)
	switch normalized {
	case ChannelXXChunManual:
		spec, _ := ChannelByType(normalized)
		effectiveBase := strings.TrimSpace(baseURL)
		if effectiveBase == "" {
			effectiveBase = spec.DefaultBaseURL
		}
		return ParseXXChunOrderRef(effectiveBase, raw)
	default:
		return "", "", fmt.Errorf("%w: %s", ErrUnsupportedChannel, strings.TrimSpace(channelType))
	}
}

// Config 构造半自动渠道客户端所需的配置。
type Config struct {
	ChannelType string
	BaseURL     string
	Cookie      string
	UserAgent   string
	Timeout     time.Duration
	HTTPClient  *http.Client
}

// PingResult 上游登录态连通性检测结果。
type PingResult struct {
	Account       string `json:"account"`
	MemberID      string `json:"member_id,omitempty"`
	UpdatedCookie string `json:"-"`
}

// UpstreamStatus 归一化后的上游直充订单状态快照。
type UpstreamStatus struct {
	ExternalOrderID      string `json:"external_order_id"`
	RawState             string `json:"raw_state"`
	State                State  `json:"state"`
	Paid                 bool   `json:"paid"`
	ServiceAvailable     bool   `json:"service_available"`
	CanSubmitCredential  bool   `json:"can_submit_credential"`
	CanConfirmDelivery   bool   `json:"can_confirm_delivery"`
	FulfillmentConfirmed bool   `json:"fulfillment_confirmed"`
	AccountEmail         string `json:"account_email,omitempty"`
	Step                 string `json:"step,omitempty"`
	FailureText          string `json:"failure_text,omitempty"`
	NoticeCode           string `json:"notice_code,omitempty"`
	NoticeText           string `json:"notice_text,omitempty"`
	WaitedSeconds        int    `json:"waited_seconds,omitempty"`
	RetryAfterSeconds    int    `json:"retry_after_seconds,omitempty"`
	NextPollAt           string `json:"next_poll_at,omitempty"`
	UpdatedCookie        string `json:"-"`
}

// Adapter 统一的半自动直充渠道协议接口。
// 后续新增其他 *-manual 半自动渠道时只需实现该接口并在 NewAdapter 注册即可。
type Adapter interface {
	ChannelType() string
	Ping(ctx context.Context) (*PingResult, error)
	GetStatus(ctx context.Context, externalOrderID string) (*UpstreamStatus, error)
	SubmitCredential(ctx context.Context, externalOrderID string, credential string) (*UpstreamStatus, error)
	ConfirmDelivery(ctx context.Context, externalOrderID string) (*UpstreamStatus, error)
}

// NewAdapter 按渠道类型创建对应的半自动上游协议客户端。
func NewAdapter(cfg Config) (Adapter, error) {
	channelType := NormalizeChannelType(cfg.ChannelType)
	if channelType == "" {
		return nil, fmt.Errorf("%w: %s", ErrUnsupportedChannel, strings.TrimSpace(cfg.ChannelType))
	}
	spec, ok := ChannelByType(channelType)
	if !ok || !spec.Implemented {
		return nil, fmt.Errorf("%w: %s", ErrUnsupportedChannel, channelType)
	}
	baseURL := strings.TrimSpace(cfg.BaseURL)
	if baseURL == "" {
		baseURL = spec.DefaultBaseURL
	}
	cookie := NormalizeCookieHeader(cfg.Cookie)
	if baseURL == "" || cookie == "" {
		return nil, ErrInvalidConfig
	}
	cfg.ChannelType = channelType
	cfg.BaseURL = baseURL
	cfg.Cookie = cookie

	switch channelType {
	case ChannelXXChunManual:
		return NewXXChunAdapter(cfg), nil
	default:
		return nil, fmt.Errorf("%w: %s", ErrUnsupportedChannel, channelType)
	}
}
