package semiautoapi

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
)

const (
	defaultXXChunTimeout   = 25 * time.Second
	defaultXXChunUserAgent = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/135.0.0.0 Safari/537.36"
	maxResponseBytes       = 1 << 20 // 1 MiB
)

var xxchunOrderIDPattern = regexp.MustCompile(`^[A-Za-z0-9._:-]{1,128}$`)

// NormalizeCookieHeader 清理管理员从浏览器复制的 Cookie 字符串（自动剥离 "Cookie:" 前缀与换行符）。
func NormalizeCookieHeader(raw string) string {
	cleaned := strings.TrimSpace(raw)
	cleaned = strings.ReplaceAll(cleaned, "\r", "")
	cleaned = strings.ReplaceAll(cleaned, "\n", " ")
	if len(cleaned) >= 7 && strings.EqualFold(cleaned[:7], "cookie:") {
		cleaned = strings.TrimSpace(cleaned[7:])
	}
	return strings.TrimSpace(cleaned)
}

// ParseXXChunOrderRef 解析 xxchunai 订单链接（如 https://xxchunai.com/orders?order=xxx）或纯订单号。
func ParseXXChunOrderRef(baseURL, raw string) (string, string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", "", ErrInvalidOrderRef
	}
	cleanBase := strings.TrimRight(strings.TrimSpace(baseURL), "/")
	if cleanBase == "" {
		cleanBase = "https://xxchunai.com"
	}

	candidate := trimmed
	if strings.Contains(trimmed, "://") || strings.Contains(trimmed, "?") || strings.Contains(trimmed, "/") {
		parseTarget := trimmed
		if !strings.Contains(parseTarget, "://") && !strings.HasPrefix(parseTarget, "/") {
			parseTarget = "https://" + parseTarget
		}
		parsed, err := url.Parse(parseTarget)
		if err != nil {
			return "", "", ErrInvalidOrderRef
		}
		if qOrder := strings.TrimSpace(parsed.Query().Get("order")); qOrder != "" {
			candidate = qOrder
		} else if qOrderID := strings.TrimSpace(parsed.Query().Get("orderId")); qOrderID != "" {
			candidate = qOrderID
		} else {
			segments := strings.Split(strings.Trim(parsed.Path, "/"), "/")
			if len(segments) > 0 {
				last := strings.TrimSpace(segments[len(segments)-1])
				if last != "" && !strings.EqualFold(last, "orders") {
					candidate = last
				} else {
					return "", "", ErrInvalidOrderRef
				}
			}
		}
	}

	if !xxchunOrderIDPattern.MatchString(candidate) {
		return "", "", ErrInvalidOrderRef
	}
	orderURL := cleanBase + "/orders?order=" + url.QueryEscape(candidate)
	return candidate, orderURL, nil
}

// XXChunAdapter 实现 xxchunai.com 会员订单 Session 提交与激活状态查询协议。
type XXChunAdapter struct {
	baseURL    string
	baseOrigin string
	cookie     string
	userAgent  string
	httpClient *http.Client
}

var _ Adapter = (*XXChunAdapter)(nil)

// NewXXChunAdapter 创建 xxchunai 协议客户端。
func NewXXChunAdapter(cfg Config) *XXChunAdapter {
	baseURL := strings.TrimRight(strings.TrimSpace(cfg.BaseURL), "/")
	if baseURL == "" {
		baseURL = "https://xxchunai.com"
	}
	baseOrigin := baseURL
	if parsed, err := url.Parse(baseURL); err == nil && parsed.Scheme != "" && parsed.Host != "" {
		baseOrigin = parsed.Scheme + "://" + parsed.Host
	}
	timeout := cfg.Timeout
	if timeout <= 0 {
		timeout = defaultXXChunTimeout
	}
	client := cfg.HTTPClient
	if client == nil {
		client = &http.Client{Timeout: timeout}
	}
	ua := strings.TrimSpace(cfg.UserAgent)
	if ua == "" {
		ua = defaultXXChunUserAgent
	}
	return &XXChunAdapter{
		baseURL:    baseURL,
		baseOrigin: baseOrigin,
		cookie:     NormalizeCookieHeader(cfg.Cookie),
		userAgent:  ua,
		httpClient: client,
	}
}

func (a *XXChunAdapter) ChannelType() string {
	return ChannelXXChunManual
}

// Ping 调用 GET /api/member/auth/me 校验会员登录 Cookie 是否有效。
func (a *XXChunAdapter) Ping(ctx context.Context) (*PingResult, error) {
	rawBody, updatedCookie, err := a.doJSON(ctx, http.MethodGet, "/api/member/auth/me", nil, "")
	if err != nil {
		return nil, err
	}

	var root map[string]interface{}
	if err := json.Unmarshal(rawBody, &root); err != nil || root == nil {
		return nil, fmt.Errorf("%w: invalid auth response", ErrUpstreamUnavailable)
	}

	if authFlag, ok := root["authenticated"].(bool); ok && !authFlag {
		return nil, ErrAuthExpired
	}

	scope := root
	if dataObj, ok := root["data"].(map[string]interface{}); ok {
		scope = dataObj
		if authFlag, ok := scope["authenticated"].(bool); ok && !authFlag {
			return nil, ErrAuthExpired
		}
	} else if dataVal, exists := root["data"]; exists && dataVal == nil {
		return nil, ErrAuthExpired
	}

	memberScope := scope
	if memberVal, exists := scope["member"]; exists {
		if memberVal == nil {
			return nil, ErrAuthExpired
		}
		if memberObj, ok := memberVal.(map[string]interface{}); ok {
			memberScope = memberObj
		}
	} else if userVal, exists := scope["user"]; exists {
		if userVal == nil {
			return nil, ErrAuthExpired
		}
		if userObj, ok := userVal.(map[string]interface{}); ok {
			memberScope = userObj
		}
	}

	memberID := firstString(
		memberScope["id"],
		memberScope["memberId"],
		memberScope["member_id"],
		memberScope["userId"],
		scope["memberId"],
	)
	account := firstString(
		memberScope["email"],
		memberScope["username"],
		memberScope["account"],
		memberScope["phone"],
		memberScope["nickname"],
		memberScope["name"],
		memberID,
	)
	if account == "" && memberID == "" {
		return nil, ErrAuthExpired
	}

	return &PingResult{
		Account:       account,
		MemberID:      memberID,
		UpdatedCookie: updatedCookie,
	}, nil
}

// GetStatus 调用 GET /api/member/orders/:orderId/gpt/recharge 查询直充激活进度。
func (a *XXChunAdapter) GetStatus(ctx context.Context, externalOrderID string) (*UpstreamStatus, error) {
	orderID, _, err := ParseXXChunOrderRef(a.baseURL, externalOrderID)
	if err != nil {
		return nil, err
	}
	endpoint := "/api/member/orders/" + url.PathEscape(orderID) + "/gpt/recharge"
	referer := a.baseURL + "/orders?order=" + url.QueryEscape(orderID)

	rawBody, updatedCookie, err := a.doJSON(ctx, http.MethodGet, endpoint, nil, referer)
	if err != nil {
		return nil, err
	}
	status, err := parseXXChunRechargeStatus(orderID, rawBody)
	if err != nil {
		return nil, err
	}
	status.UpdatedCookie = updatedCookie
	return status, nil
}

// SubmitCredential 调用 POST /api/member/orders/:orderId/gpt/recharge/session 提交买家 ChatGPT Session 并立即发起直充。
func (a *XXChunAdapter) SubmitCredential(ctx context.Context, externalOrderID string, credential string) (*UpstreamStatus, error) {
	orderID, _, err := ParseXXChunOrderRef(a.baseURL, externalOrderID)
	if err != nil {
		return nil, err
	}
	trimmedCred := strings.TrimSpace(credential)
	if trimmedCred == "" {
		return nil, ErrInvalidConfig
	}

	endpoint := "/api/member/orders/" + url.PathEscape(orderID) + "/gpt/recharge/session"
	referer := a.baseURL + "/orders?order=" + url.QueryEscape(orderID)
	payload := map[string]interface{}{
		"session": trimmedCred,
		"consent": true,
	}

	rawBody, updatedCookie, err := a.doJSON(ctx, http.MethodPost, endpoint, payload, referer)
	if err != nil {
		return nil, err
	}
	status, parseErr := parseXXChunRechargeStatus(orderID, rawBody)
	if parseErr != nil {
		// 若提交返回 200 但未内联完整状态，回查一次状态快照。
		polled, pollErr := a.GetStatus(ctx, orderID)
		if pollErr != nil {
			return &UpstreamStatus{
				ExternalOrderID: orderID,
				RawState:        string(StateProcessing),
				State:           StateProcessing,
				UpdatedCookie:   updatedCookie,
			}, nil
		}
		if updatedCookie != "" && polled.UpdatedCookie == "" {
			polled.UpdatedCookie = updatedCookie
		}
		return polled, nil
	}
	status.UpdatedCookie = updatedCookie
	return status, nil
}

// ConfirmDelivery 调用 POST /api/member/orders/:orderId/gpt/recharge/confirm 向上游确认会员已到账。
func (a *XXChunAdapter) ConfirmDelivery(ctx context.Context, externalOrderID string) (*UpstreamStatus, error) {
	orderID, _, err := ParseXXChunOrderRef(a.baseURL, externalOrderID)
	if err != nil {
		return nil, err
	}
	endpoint := "/api/member/orders/" + url.PathEscape(orderID) + "/gpt/recharge/confirm"
	referer := a.baseURL + "/orders?order=" + url.QueryEscape(orderID)
	payload := map[string]interface{}{
		"confirmed": true,
	}

	rawBody, updatedCookie, err := a.doJSON(ctx, http.MethodPost, endpoint, payload, referer)
	if err != nil {
		return nil, err
	}
	status, parseErr := parseXXChunRechargeStatus(orderID, rawBody)
	if parseErr != nil {
		return &UpstreamStatus{
			ExternalOrderID:      orderID,
			RawState:             string(StateCompleted),
			State:                StateCompleted,
			FulfillmentConfirmed: true,
			UpdatedCookie:        updatedCookie,
		}, nil
	}
	status.UpdatedCookie = updatedCookie
	return status, nil
}

func (a *XXChunAdapter) doJSON(
	ctx context.Context,
	method string,
	path string,
	payload interface{},
	referer string,
) ([]byte, string, error) {
	var bodyReader io.Reader
	if payload != nil {
		encoded, err := json.Marshal(payload)
		if err != nil {
			return nil, "", err
		}
		bodyReader = bytes.NewReader(encoded)
	}

	reqURL := a.baseURL + path
	req, err := http.NewRequestWithContext(ctx, method, reqURL, bodyReader)
	if err != nil {
		return nil, "", err
	}

	req.Header.Set("Accept", "application/json")
	req.Header.Set("Cookie", a.cookie)
	req.Header.Set("X-Page", "2")
	req.Header.Set("User-Agent", a.userAgent)
	if referer == "" {
		referer = a.baseURL + "/orders"
	}
	req.Header.Set("Referer", referer)
	if payload != nil {
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Origin", a.baseOrigin)
	}

	resp, err := a.httpClient.Do(req)
	if err != nil {
		return nil, "", fmt.Errorf("%w: %v", ErrUpstreamUnavailable, err)
	}
	defer resp.Body.Close()

	updatedCookie := mergeRotatedCookies(a.cookie, resp.Cookies())
	if updatedCookie != "" {
		a.cookie = updatedCookie
	}

	rawBody, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes))
	if err != nil {
		return nil, updatedCookie, fmt.Errorf("%w: %v", ErrUpstreamUnavailable, err)
	}

	if resp.StatusCode >= 200 && resp.StatusCode < 300 {
		return rawBody, updatedCookie, nil
	}

	errCode, errMsg := extractXXChunError(rawBody)
	switch resp.StatusCode {
	case http.StatusUnauthorized:
		if errMsg != "" {
			return nil, updatedCookie, fmt.Errorf("%w: %s", ErrAuthExpired, errMsg)
		}
		return nil, updatedCookie, ErrAuthExpired
	case http.StatusForbidden:
		upperCode := strings.ToUpper(errCode)
		lowerMsg := strings.ToLower(errMsg)
		// 严格遵守安全边界：遇到反爬或风控质询绝不绕过或计算 PoW，直接归类为受阻暂停。
		if upperCode == "SHIELD_REQUIRED" || strings.Contains(upperCode, "SHIELD") || strings.Contains(upperCode, "CAPTCHA") || strings.Contains(lowerMsg, "shield") {
			if errMsg == "" {
				errMsg = "SHIELD_REQUIRED"
			}
			return nil, updatedCookie, fmt.Errorf("%w: %s", ErrShieldBlocked, errMsg)
		}
		if strings.Contains(upperCode, "AUTH") || strings.Contains(upperCode, "LOGIN") || strings.Contains(lowerMsg, "login") {
			return nil, updatedCookie, fmt.Errorf("%w: %s", ErrAuthExpired, errMsg)
		}
		if errMsg == "" {
			errMsg = fmt.Sprintf("HTTP %d", resp.StatusCode)
		}
		return nil, updatedCookie, fmt.Errorf("%w: %s", ErrUpstreamRejected, errMsg)
	case http.StatusNotFound:
		if errMsg != "" {
			return nil, updatedCookie, fmt.Errorf("%w: %s", ErrOrderNotFound, errMsg)
		}
		return nil, updatedCookie, ErrOrderNotFound
	default:
		if resp.StatusCode >= 500 {
			if errMsg == "" {
				errMsg = fmt.Sprintf("HTTP %d", resp.StatusCode)
			}
			return nil, updatedCookie, fmt.Errorf("%w: %s", ErrUpstreamUnavailable, errMsg)
		}
		if errMsg == "" {
			errMsg = fmt.Sprintf("HTTP %d", resp.StatusCode)
		}
		return nil, updatedCookie, fmt.Errorf("%w: %s", ErrUpstreamRejected, errMsg)
	}
}

type xxchunRechargeEnvelope struct {
	Data *xxchunRechargeData `json:"data"`
}

type xxchunRechargeData struct {
	OrderID              string                 `json:"orderId"`
	State                string                 `json:"state"`
	Paid                 bool                   `json:"paid"`
	ServiceAvailable     bool                   `json:"serviceAvailable"`
	CanSubmitSession     bool                   `json:"canSubmitSession"`
	CanConfirmDelivery   bool                   `json:"canConfirmDelivery"`
	FulfillmentConfirmed bool                   `json:"fulfillmentConfirmed"`
	AccountEmail         string                 `json:"accountEmail"`
	Step                 string                 `json:"step"`
	Steps                map[string]interface{} `json:"steps"`
	FailureText          string                 `json:"failureText"`
	NoticeCode           string                 `json:"noticeCode"`
	NoticeText           string                 `json:"noticeText"`
	WaitedSeconds        int                    `json:"waitedSeconds"`
	RetryAfterSeconds    int                    `json:"retryAfterSeconds"`
	NextPollAt           string                 `json:"nextPollAt"`
}

func parseXXChunRechargeStatus(fallbackOrderID string, rawBody []byte) (*UpstreamStatus, error) {
	var env xxchunRechargeEnvelope
	if err := json.Unmarshal(rawBody, &env); err != nil {
		return nil, fmt.Errorf("%w: invalid json response", ErrUpstreamUnavailable)
	}
	data := env.Data
	if data == nil {
		var direct xxchunRechargeData
		if err := json.Unmarshal(rawBody, &direct); err != nil || (direct.State == "" && direct.OrderID == "") {
			return nil, fmt.Errorf("%w: empty status payload", ErrUpstreamUnavailable)
		}
		data = &direct
	}

	orderID := strings.TrimSpace(data.OrderID)
	if orderID == "" {
		orderID = fallbackOrderID
	}
	rawState := strings.ToLower(strings.TrimSpace(data.State))
	normalizedState := mapXXChunState(rawState, data)

	step := strings.TrimSpace(data.Step)
	if step == "" && len(data.Steps) > 0 {
		if current := firstString(data.Steps["current"], data.Steps["active"]); current != "" {
			step = current
		}
	}

	return &UpstreamStatus{
		ExternalOrderID:      orderID,
		RawState:             rawState,
		State:                normalizedState,
		Paid:                 data.Paid,
		ServiceAvailable:     data.ServiceAvailable,
		CanSubmitCredential:  data.CanSubmitSession,
		CanConfirmDelivery:   data.CanConfirmDelivery,
		FulfillmentConfirmed: data.FulfillmentConfirmed,
		AccountEmail:         strings.TrimSpace(data.AccountEmail),
		Step:                 step,
		FailureText:          strings.TrimSpace(data.FailureText),
		NoticeCode:           strings.TrimSpace(data.NoticeCode),
		NoticeText:           strings.TrimSpace(data.NoticeText),
		WaitedSeconds:        data.WaitedSeconds,
		RetryAfterSeconds:    data.RetryAfterSeconds,
		NextPollAt:           strings.TrimSpace(data.NextPollAt),
	}, nil
}

func mapXXChunState(rawState string, data *xxchunRechargeData) State {
	switch rawState {
	case "awaiting_payment", "unpaid", "pending_payment":
		return StateAwaitingPayment
	case "waiting_service", "queued_service", "allocating":
		return StateWaitingService
	case "awaiting_session":
		return StateAwaitingCredential
	case "processing", "recharging", "running", "in_progress":
		return StateProcessing
	case "verification_required":
		return StateVerificationRequired
	case "completed", "fulfilled", "delivered", "succeeded", "success":
		return StateCompleted
	case "review_required", "paused", "manual_review":
		return StateReviewRequired
	case "failed", "canceled", "cancelled", "refunded", "expired":
		return StateFailed
	default:
		if data != nil {
			if data.FulfillmentConfirmed {
				return StateCompleted
			}
			if data.CanConfirmDelivery {
				return StateVerificationRequired
			}
			if data.CanSubmitSession {
				return StateAwaitingCredential
			}
			if !data.Paid {
				return StateAwaitingPayment
			}
		}
		return StateProcessing
	}
}

func extractXXChunError(rawBody []byte) (string, string) {
	if len(rawBody) == 0 {
		return "", ""
	}
	var root map[string]interface{}
	if err := json.Unmarshal(rawBody, &root); err != nil || root == nil {
		text := strings.TrimSpace(string(rawBody))
		if len(text) > 200 {
			text = text[:200]
		}
		return "", text
	}
	if errObj, ok := root["error"].(map[string]interface{}); ok {
		code := firstString(errObj["code"])
		msg := firstString(errObj["message"], errObj["detail"], root["message"])
		return code, msg
	}
	code := firstString(root["code"], root["error"])
	msg := firstString(root["message"], root["detail"], root["msg"])
	return code, msg
}

type cookiePair struct {
	name  string
	value string
}

// mergeRotatedCookies 将响应下发的 Set-Cookie 合并进当前 Cookie 请求头；若无变更返回空字符串。
func mergeRotatedCookies(existingHeader string, setCookies []*http.Cookie) string {
	if len(setCookies) == 0 {
		return ""
	}
	pairs := make([]cookiePair, 0, 8)
	indexByName := make(map[string]int, 8)

	for _, part := range strings.Split(existingHeader, ";") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		eq := strings.IndexByte(part, '=')
		if eq <= 0 {
			continue
		}
		name := strings.TrimSpace(part[:eq])
		val := strings.TrimSpace(part[eq+1:])
		if name == "" {
			continue
		}
		if idx, exists := indexByName[name]; exists {
			pairs[idx].value = val
		} else {
			indexByName[name] = len(pairs)
			pairs = append(pairs, cookiePair{name: name, value: val})
		}
	}

	now := time.Now()
	changed := false
	for _, sc := range setCookies {
		if sc == nil || strings.TrimSpace(sc.Name) == "" {
			continue
		}
		name := strings.TrimSpace(sc.Name)
		expired := sc.MaxAge < 0 || sc.Value == "" || (!sc.Expires.IsZero() && sc.Expires.Before(now.Add(-time.Minute)))
		if expired {
			if idx, exists := indexByName[name]; exists && pairs[idx].value != "" {
				pairs[idx].value = ""
				changed = true
			}
			continue
		}
		if idx, exists := indexByName[name]; exists {
			if pairs[idx].value != sc.Value {
				pairs[idx].value = sc.Value
				changed = true
			}
		} else {
			indexByName[name] = len(pairs)
			pairs = append(pairs, cookiePair{name: name, value: sc.Value})
			changed = true
		}
	}
	if !changed {
		return ""
	}

	rendered := make([]string, 0, len(pairs))
	for _, p := range pairs {
		if p.name == "" || p.value == "" {
			continue
		}
		rendered = append(rendered, p.name+"="+p.value)
	}
	if len(rendered) == 0 {
		return ""
	}
	joined := strings.Join(rendered, "; ")
	if joined == existingHeader {
		return ""
	}
	return joined
}

func firstString(values ...interface{}) string {
	for _, raw := range values {
		switch v := raw.(type) {
		case nil:
			continue
		case string:
			if s := strings.TrimSpace(v); s != "" {
				return s
			}
		case float64:
			return strconv.FormatFloat(v, 'f', -1, 64)
		case int:
			return strconv.Itoa(v)
		case int64:
			return strconv.FormatInt(v, 10)
		}
	}
	return ""
}
