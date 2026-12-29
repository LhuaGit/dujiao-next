package smsapi

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"
)

const defaultSMSActivateTimeout = 15 * time.Second

// SMSActivateAdapter 实现 SMS-Activate handler_api.php 兼容协议（SMSBower / HeroSMS / Grizzly 等）。
type SMSActivateAdapter struct {
	baseURL    string
	apiKey     string
	httpClient *http.Client
}

var (
	_ Adapter               = (*SMSActivateAdapter)(nil)
	_ DeliverabilityQuerier = (*SMSActivateAdapter)(nil)
)

// NewSMSActivateAdapter 构造 SMS-Activate 兼容协议客户端。
func NewSMSActivateAdapter(cfg Config) *SMSActivateAdapter {
	timeout := cfg.Timeout
	if timeout <= 0 {
		timeout = defaultSMSActivateTimeout
	}
	client := cfg.HTTPClient
	if client == nil {
		client = &http.Client{Timeout: timeout}
	}
	return &SMSActivateAdapter{
		baseURL:    strings.TrimRight(strings.TrimSpace(cfg.BaseURL), "/"),
		apiKey:     strings.TrimSpace(cfg.APIKey),
		httpClient: client,
	}
}

func (a *SMSActivateAdapter) Protocol() string {
	return ProtocolSMSActivate
}

func (a *SMSActivateAdapter) doAction(ctx context.Context, action string, params map[string]string) (string, error) {
	parsed, err := url.Parse(a.baseURL)
	if err != nil {
		return "", fmt.Errorf("parse sms endpoint: %w", err)
	}
	query := parsed.Query()
	query.Set("api_key", a.apiKey)
	query.Set("action", action)
	for k, v := range params {
		if strings.TrimSpace(v) != "" {
			query.Set(k, v)
		}
	}
	parsed.RawQuery = query.Encode()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, parsed.String(), nil)
	if err != nil {
		return "", fmt.Errorf("build sms request: %w", err)
	}
	req.Header.Set("Accept", "application/json, text/plain, */*")

	resp, err := a.httpClient.Do(req)
	if err != nil {
		return "", fmt.Errorf("sms request %s failed: %s", action, a.redactError(err))
	}
	defer resp.Body.Close()

	bodyBytes, err := io.ReadAll(io.LimitReader(resp.Body, 4*1024*1024))
	if err != nil {
		return "", fmt.Errorf("read sms response %s failed: %s", action, a.redactError(err))
	}
	body := strings.TrimSpace(string(bodyBytes))

	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
		return "", fmt.Errorf("%w: http %d %s", ErrInvalidCredentials, resp.StatusCode, a.redactText(truncateBody(body)))
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		if mapped := classifySMSActivateToken(body); mapped != nil {
			return "", mapped
		}
		return "", fmt.Errorf("sms provider http %d: %s", resp.StatusCode, a.redactText(truncateBody(body)))
	}
	return body, nil
}

// redactError 剥离 net/url.Error 中的完整 URL（含 api_key 查询参数），避免凭据泄漏到日志或前端。
func (a *SMSActivateAdapter) redactError(err error) string {
	if err == nil {
		return ""
	}
	if urlErr, ok := err.(*url.Error); ok && urlErr.Err != nil {
		return a.redactText(urlErr.Err.Error())
	}
	return a.redactText(err.Error())
}

func (a *SMSActivateAdapter) redactText(raw string) string {
	cleaned := raw
	if a.apiKey != "" {
		cleaned = strings.ReplaceAll(cleaned, a.apiKey, "[REDACTED]")
		cleaned = strings.ReplaceAll(cleaned, url.QueryEscape(a.apiKey), "[REDACTED]")
	}
	return cleaned
}

func (a *SMSActivateAdapter) GetBalance(ctx context.Context) (*BalanceResult, error) {
	body, err := a.doAction(ctx, "getBalance", nil)
	if err != nil {
		return nil, err
	}
	for _, line := range strings.Split(body, "\n") {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "ACCESS_BALANCE:") {
			amount := strings.TrimSpace(strings.TrimPrefix(trimmed, "ACCESS_BALANCE:"))
			return &BalanceResult{
				Balance: amount,
				Raw:     body,
			}, nil
		}
	}
	if mapped := classifySMSActivateToken(body); mapped != nil {
		return nil, mapped
	}
	return nil, fmt.Errorf("unexpected getBalance response: %s", truncateBody(body))
}

func (a *SMSActivateAdapter) GetCountries(ctx context.Context) ([]Country, error) {
	body, err := a.doAction(ctx, "getCountries", nil)
	if err != nil {
		return nil, err
	}
	if mapped := classifySMSActivateToken(body); mapped != nil {
		return nil, mapped
	}

	var countries []Country
	if strings.HasPrefix(body, "{") {
		var rawMap map[string]map[string]interface{}
		if err := json.Unmarshal([]byte(body), &rawMap); err != nil {
			return nil, fmt.Errorf("decode getCountries map: %w", err)
		}
		for key, item := range rawMap {
			id := firstNonEmptyString(
				stringifyValue(item["id"]),
				stringifyValue(item["activate_org_code"]),
				stringifyValue(item["country_id"]),
				strings.TrimSpace(key),
			)
			if id == "" || id == "0" {
				continue
			}
			name := firstNonEmptyString(
				stringifyValue(item["eng"]),
				stringifyValue(item["title"]),
				stringifyValue(item["name"]),
				stringifyValue(item["rus"]),
				id,
			)
			nameZH := firstNonEmptyString(
				stringifyValue(item["chn"]),
				stringifyValue(item["zh"]),
			)
			countries = append(countries, Country{
				ID:     id,
				Name:   name,
				NameZH: nameZH,
				Prefix: stringifyValue(item["prefix"]),
			})
		}
	} else if strings.HasPrefix(body, "[") {
		var rawList []map[string]interface{}
		if err := json.Unmarshal([]byte(body), &rawList); err != nil {
			return nil, fmt.Errorf("decode getCountries list: %w", err)
		}
		for idx, item := range rawList {
			id := firstNonEmptyString(
				stringifyValue(item["id"]),
				stringifyValue(item["activate_org_code"]),
				stringifyValue(item["country_id"]),
				strconv.Itoa(idx),
			)
			if id == "" || id == "0" {
				continue
			}
			name := firstNonEmptyString(
				stringifyValue(item["eng"]),
				stringifyValue(item["title"]),
				stringifyValue(item["name"]),
				stringifyValue(item["rus"]),
				id,
			)
			countries = append(countries, Country{
				ID:     id,
				Name:   name,
				NameZH: firstNonEmptyString(stringifyValue(item["chn"]), stringifyValue(item["zh"])),
				Prefix: stringifyValue(item["prefix"]),
			})
		}
	} else {
		return nil, fmt.Errorf("unexpected getCountries response: %s", truncateBody(body))
	}

	sort.Slice(countries, func(i, j int) bool {
		li, ei := strconv.Atoi(countries[i].ID)
		lj, ej := strconv.Atoi(countries[j].ID)
		if ei == nil && ej == nil && li != lj {
			return li < lj
		}
		return countries[i].ID < countries[j].ID
	})
	return countries, nil
}

func (a *SMSActivateAdapter) GetPrices(ctx context.Context, serviceCode string, countryID string) ([]PriceOffer, error) {
	serviceCode = strings.TrimSpace(serviceCode)
	countryID = strings.TrimSpace(countryID)
	params := map[string]string{}
	if serviceCode != "" {
		params["service"] = serviceCode
	}
	if countryID != "" {
		params["country"] = countryID
	}

	var lastErr error
	for _, action := range []string{"getPricesV3", "getPrices"} {
		body, err := a.doAction(ctx, action, params)
		if err != nil {
			if IsFatalError(err) {
				return nil, err
			}
			lastErr = err
			continue
		}
		if mapped := classifySMSActivateToken(body); mapped != nil {
			if IsFatalError(mapped) {
				return nil, mapped
			}
			lastErr = mapped
			continue
		}
		offers, parseErr := parseSMSActivatePrices(body, serviceCode)
		if parseErr != nil {
			lastErr = parseErr
			continue
		}
		if len(offers) > 0 || action == "getPrices" {
			return offers, nil
		}
	}
	if lastErr != nil {
		return nil, lastErr
	}
	return []PriceOffer{}, nil
}

func (a *SMSActivateAdapter) AcquireNumber(ctx context.Context, req AcquireRequest) (*Activation, error) {
	serviceCode := strings.TrimSpace(req.ServiceCode)
	countryID := strings.TrimSpace(req.CountryID)
	if serviceCode == "" || countryID == "" {
		return nil, ErrInvalidConfig
	}
	params := map[string]string{
		"service": serviceCode,
		"country": countryID,
	}
	if v := strings.TrimSpace(req.MaxPrice); v != "" {
		params["maxPrice"] = v
	}
	if v := strings.TrimSpace(req.MinPrice); v != "" {
		params["minPrice"] = v
	}
	if v := strings.TrimSpace(req.ProviderIDs); v != "" {
		params["providerIds"] = v
	}

	body, err := a.doAction(ctx, "getNumberV2", params)
	if err != nil {
		return nil, err
	}
	if strings.HasPrefix(body, "{") {
		return parseGetNumberV2JSON(body, serviceCode, countryID)
	}
	if strings.HasPrefix(body, "ACCESS_NUMBER:") {
		parts := strings.SplitN(body, ":", 3)
		if len(parts) != 3 || strings.TrimSpace(parts[1]) == "" || strings.TrimSpace(parts[2]) == "" {
			return nil, fmt.Errorf("malformed ACCESS_NUMBER response: %s", truncateBody(body))
		}
		return &Activation{
			Handle:      strings.TrimSpace(parts[1]),
			Phone:       NormalizePhone(parts[2]),
			ServiceCode: serviceCode,
			CountryID:   countryID,
		}, nil
	}
	if mapped := classifySMSActivateToken(body); mapped != nil {
		return nil, mapped
	}
	return nil, fmt.Errorf("getNumberV2 failed: %s", truncateBody(body))
}

func (a *SMSActivateAdapter) GetStatus(ctx context.Context, handle string) (*StatusResult, error) {
	handle = strings.TrimSpace(handle)
	if handle == "" {
		return nil, ErrActivationNotFound
	}
	body, err := a.doAction(ctx, "getStatus", map[string]string{"id": handle})
	if err != nil {
		return nil, err
	}
	if strings.HasPrefix(body, "STATUS_OK:") {
		raw := strings.Trim(strings.TrimSpace(strings.TrimPrefix(body, "STATUS_OK:")), "'\"")
		code := ExtractSMSCode(raw)
		if code == "" {
			code = raw
		}
		return &StatusResult{
			State:   StatusOK,
			Code:    code,
			RawText: raw,
		}, nil
	}
	if body == "STATUS_WAIT_CODE" {
		return &StatusResult{State: StatusWaitCode}, nil
	}
	if strings.HasPrefix(body, "STATUS_WAIT_RETRY:") {
		raw := strings.Trim(strings.TrimSpace(strings.TrimPrefix(body, "STATUS_WAIT_RETRY:")), "'\"")
		code := ExtractSMSCode(raw)
		if code == "" {
			code = raw
		}
		return &StatusResult{
			State:   StatusWaitRetry,
			Code:    code,
			RawText: raw,
		}, nil
	}
	if body == "STATUS_CANCEL" {
		return &StatusResult{State: StatusCanceled}, nil
	}
	if mapped := classifySMSActivateToken(body); mapped != nil {
		return nil, mapped
	}
	return nil, fmt.Errorf("unexpected getStatus response: %s", truncateBody(body))
}

func (a *SMSActivateAdapter) setStatus(ctx context.Context, handle string, status string) (string, error) {
	handle = strings.TrimSpace(handle)
	if handle == "" {
		return "", ErrActivationNotFound
	}
	return a.doAction(ctx, "setStatus", map[string]string{
		"id":     handle,
		"status": status,
	})
}

func (a *SMSActivateAdapter) Complete(ctx context.Context, handle string) error {
	body, err := a.setStatus(ctx, handle, "6")
	if err != nil {
		return err
	}
	if body == "ACCESS_ACTIVATION" || body == "ACCESS_READY" {
		return nil
	}
	if mapped := classifySMSActivateToken(body); mapped != nil {
		return mapped
	}
	return fmt.Errorf("complete activation failed: %s", truncateBody(body))
}

func (a *SMSActivateAdapter) Cancel(ctx context.Context, handle string) error {
	body, err := a.setStatus(ctx, handle, "8")
	if err != nil {
		return err
	}
	if body == "ACCESS_CANCEL" {
		return nil
	}
	if mapped := classifySMSActivateToken(body); mapped != nil {
		return mapped
	}
	return fmt.Errorf("%w: %s", ErrCancelRefused, truncateBody(body))
}

func (a *SMSActivateAdapter) RequestAdditional(ctx context.Context, handle string) error {
	body, err := a.setStatus(ctx, handle, "3")
	if err != nil {
		return err
	}
	if body == "ACCESS_RETRY_GET" || body == "ACCESS_READY" {
		return nil
	}
	if mapped := classifySMSActivateToken(body); mapped != nil {
		return mapped
	}
	return fmt.Errorf("request additional code failed: %s", truncateBody(body))
}

// GetDeliverability 查询上游按国家的接码成功率统计（兼容 HeroSMS REST v1 /api/v1/stats/deliverability）。
// 若上游不支持该 REST 端点（返回 404/405/501 或非 JSON 页面），返回 nil, nil 由上层平滑降级。
func (a *SMSActivateAdapter) GetDeliverability(ctx context.Context, serviceCode string, intervalHours int, successCount string) ([]DeliverabilityStat, error) {
	serviceCode = strings.TrimSpace(serviceCode)
	if serviceCode == "" {
		return nil, nil
	}
	if intervalHours != 12 && intervalHours != 24 {
		intervalHours = 24
	}
	explicitBucket := strings.ToLower(strings.TrimSpace(successCount))
	bucket := explicitBucket
	switch bucket {
	case "very_high", "high", "medium", "low":
	default:
		bucket = "medium"
	}

	stats, supported, err := a.fetchDeliverabilityOnce(ctx, serviceCode, intervalHours, bucket)
	if err != nil || !supported {
		return nil, err
	}
	// 默认中等样本档位无结果时，针对冷门服务自动放宽到 low 样本档位再试一次。
	if len(stats) == 0 && explicitBucket == "" && bucket != "low" {
		stats, _, err = a.fetchDeliverabilityOnce(ctx, serviceCode, intervalHours, "low")
		if err != nil {
			return nil, err
		}
	}
	return stats, nil
}

func (a *SMSActivateAdapter) fetchDeliverabilityOnce(ctx context.Context, serviceCode string, intervalHours int, successCount string) ([]DeliverabilityStat, bool, error) {
	parsed, err := url.Parse(a.baseURL)
	if err != nil || strings.TrimSpace(parsed.Scheme) == "" || strings.TrimSpace(parsed.Host) == "" {
		return nil, false, nil
	}
	endpoint := &url.URL{
		Scheme: parsed.Scheme,
		Host:   parsed.Host,
		Path:   "/api/v1/stats/deliverability",
	}
	q := url.Values{}
	q.Add("services[]", serviceCode)
	q.Set("interval", strconv.Itoa(intervalHours))
	q.Set("successCount", successCount)
	endpoint.RawQuery = q.Encode()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint.String(), nil)
	if err != nil {
		return nil, false, fmt.Errorf("build deliverability request: %w", err)
	}
	req.Header.Set("Accept", "application/json")
	if a.apiKey != "" {
		req.Header.Set("Authorization", "ApiKey "+a.apiKey)
	}

	resp, err := a.httpClient.Do(req)
	if err != nil {
		return nil, false, fmt.Errorf("deliverability request failed: %s", a.redactError(err))
	}
	defer resp.Body.Close()

	bodyBytes, err := io.ReadAll(io.LimitReader(resp.Body, 4*1024*1024))
	if err != nil {
		return nil, false, fmt.Errorf("read deliverability response failed: %s", a.redactError(err))
	}
	body := strings.TrimSpace(string(bodyBytes))

	// 非 HeroSMS 的普通 SMS-Activate 站点通常不提供 /api/v1/stats/deliverability，直接视为不支持并平滑降级。
	if resp.StatusCode == http.StatusNotFound ||
		resp.StatusCode == http.StatusMethodNotAllowed ||
		resp.StatusCode == http.StatusNotImplemented {
		return nil, false, nil
	}
	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
		return nil, false, fmt.Errorf("%w: http %d %s", ErrInvalidCredentials, resp.StatusCode, a.redactText(truncateBody(body)))
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, false, fmt.Errorf("deliverability http %d: %s", resp.StatusCode, a.redactText(truncateBody(body)))
	}
	if !strings.HasPrefix(body, "{") {
		return nil, false, nil
	}

	var payload struct {
		Data map[string][]map[string]interface{} `json:"data"`
	}
	if err := json.Unmarshal([]byte(body), &payload); err != nil {
		return nil, false, fmt.Errorf("decode deliverability json: %w", err)
	}
	if len(payload.Data) == 0 {
		return []DeliverabilityStat{}, true, nil
	}

	rows, exists := payload.Data[serviceCode]
	if !exists {
		for k, v := range payload.Data {
			if strings.EqualFold(strings.TrimSpace(k), serviceCode) {
				rows = v
				break
			}
		}
	}

	stats := make([]DeliverabilityStat, 0, len(rows))
	for _, row := range rows {
		countryID := firstNonEmptyString(
			stringifyValue(row["country"]),
			stringifyValue(row["country_id"]),
			stringifyValue(row["countryId"]),
		)
		if countryID == "" || countryID == "0" {
			continue
		}
		rate, ok := extractFloatField(row, "successRate", "success_rate", "rate")
		if !ok || rate < 0 {
			continue
		}
		if rate > 100 {
			rate = 100
		}
		stats = append(stats, DeliverabilityStat{
			CountryID:   countryID,
			SuccessRate: rate,
		})
	}
	sort.Slice(stats, func(i, j int) bool {
		if stats[i].SuccessRate != stats[j].SuccessRate {
			return stats[i].SuccessRate > stats[j].SuccessRate
		}
		return stats[i].CountryID < stats[j].CountryID
	})
	return stats, true, nil
}

func extractFloatField(m map[string]interface{}, keys ...string) (float64, bool) {
	for _, k := range keys {
		raw, exists := m[k]
		if !exists || raw == nil {
			continue
		}
		switch v := raw.(type) {
		case float64:
			return v, true
		case int:
			return float64(v), true
		case int64:
			return float64(v), true
		case string:
			if parsed, err := strconv.ParseFloat(strings.TrimSpace(v), 64); err == nil {
				return parsed, true
			}
		}
	}
	return 0, false
}

func parseGetNumberV2JSON(body, serviceCode, countryID string) (*Activation, error) {
	var data map[string]interface{}
	if err := json.Unmarshal([]byte(body), &data); err != nil {
		return nil, fmt.Errorf("decode getNumberV2 response: %w", err)
	}
	handle := firstNonEmptyString(
		stringifyValue(data["activationId"]),
		stringifyValue(data["activation_id"]),
		stringifyValue(data["id"]),
	)
	phone := NormalizePhone(firstNonEmptyString(
		stringifyValue(data["phoneNumber"]),
		stringifyValue(data["phone"]),
		stringifyValue(data["number"]),
	))
	price := firstNonEmptyString(
		stringifyValue(data["activationCost"]),
		stringifyValue(data["price"]),
		stringifyValue(data["cost"]),
	)
	if handle == "" || phone == "" {
		errText := firstNonEmptyString(
			stringifyValue(data["error"]),
			stringifyValue(data["message"]),
			truncateBody(body),
		)
		if mapped := classifySMSActivateToken(errText); mapped != nil {
			return nil, mapped
		}
		return nil, fmt.Errorf("getNumberV2 error: %s", errText)
	}
	return &Activation{
		Handle:      handle,
		Phone:       phone,
		ServiceCode: serviceCode,
		CountryID:   countryID,
		Price:       price,
	}, nil
}

// parseSMSActivatePrices 同时兼容以下三种常见的 SMS-Activate 价格结构：
// 1. V3 三层结构：{countryId: {serviceCode: {providerId: {price/cost, count}}}}
// 2. V1/V2 两层结构：{countryId: {serviceCode: {cost/price, count}}}
// 3. 单服务扁平结构：{countryId: {cost/price, count}}
func parseSMSActivatePrices(body string, requestedService string) ([]PriceOffer, error) {
	if !strings.HasPrefix(body, "{") {
		return nil, fmt.Errorf("unexpected prices response: %s", truncateBody(body))
	}
	var root map[string]interface{}
	if err := json.Unmarshal([]byte(body), &root); err != nil {
		return nil, fmt.Errorf("decode prices json: %w", err)
	}
	var offers []PriceOffer
	for countryID, countryVal := range root {
		countryMap, ok := countryVal.(map[string]interface{})
		if !ok {
			continue
		}
		// 情况 3：直接包含 cost/price
		if price, hasPrice := extractPriceField(countryMap); hasPrice {
			offers = append(offers, PriceOffer{
				CountryID:   strings.TrimSpace(countryID),
				ServiceCode: requestedService,
				Price:       price,
				Count:       extractCountField(countryMap),
			})
			continue
		}
		for svcKey, svcVal := range countryMap {
			svcMap, ok := svcVal.(map[string]interface{})
			if !ok {
				continue
			}
			// 情况 2：{countryId: {serviceCode: {cost, count}}}
			if price, hasPrice := extractPriceField(svcMap); hasPrice {
				offers = append(offers, PriceOffer{
					CountryID:   strings.TrimSpace(countryID),
					ServiceCode: strings.TrimSpace(svcKey),
					Price:       price,
					Count:       extractCountField(svcMap),
				})
				continue
			}
			// 情况 1：{countryId: {serviceCode: {providerId: {price, count}}}}
			for providerKey, offerVal := range svcMap {
				offerMap, ok := offerVal.(map[string]interface{})
				if !ok {
					continue
				}
				price, hasPrice := extractPriceField(offerMap)
				if !hasPrice {
					continue
				}
				providerID := firstNonEmptyString(stringifyValue(offerMap["provider_id"]), strings.TrimSpace(providerKey))
				offers = append(offers, PriceOffer{
					CountryID:   strings.TrimSpace(countryID),
					ServiceCode: strings.TrimSpace(svcKey),
					ProviderID:  providerID,
					Price:       price,
					Count:       extractCountField(offerMap),
				})
			}
		}
	}

	sort.Slice(offers, func(i, j int) bool {
		pi, _ := strconv.ParseFloat(offers[i].Price, 64)
		pj, _ := strconv.ParseFloat(offers[j].Price, 64)
		if pi != pj {
			return pi < pj
		}
		if offers[i].CountryID != offers[j].CountryID {
			return offers[i].CountryID < offers[j].CountryID
		}
		return offers[i].ProviderID < offers[j].ProviderID
	})
	return offers, nil
}

func extractPriceField(m map[string]interface{}) (string, bool) {
	for _, k := range []string{"price", "cost"} {
		if raw, exists := m[k]; exists && raw != nil {
			val := strings.TrimSpace(stringifyValue(raw))
			if val != "" {
				return val, true
			}
		}
	}
	return "", false
}

func extractCountField(m map[string]interface{}) int {
	for _, k := range []string{"count", "qty", "quantity"} {
		if raw, exists := m[k]; exists && raw != nil {
			switch v := raw.(type) {
			case float64:
				return int(v)
			case string:
				if parsed, err := strconv.Atoi(strings.TrimSpace(v)); err == nil {
					return parsed
				}
			}
		}
	}
	return 0
}

func classifySMSActivateToken(body string) error {
	upper := strings.ToUpper(strings.TrimSpace(body))
	switch {
	case upper == "":
		return nil
	case strings.Contains(upper, "BAD_KEY"), strings.Contains(upper, "NO_KEY"), strings.Contains(upper, "WRONG_API_KEY"):
		return fmt.Errorf("%w: %s", ErrInvalidCredentials, truncateBody(body))
	case strings.Contains(upper, "NO_BALANCE"):
		return fmt.Errorf("%w: %s", ErrInsufficientBalance, truncateBody(body))
	case strings.Contains(upper, "NO_NUMBERS"):
		return fmt.Errorf("%w: %s", ErrNoNumbers, truncateBody(body))
	case strings.Contains(upper, "EARLY_CANCEL_DENIED"):
		return fmt.Errorf("%w: %s", ErrEarlyCancelDenied, truncateBody(body))
	case strings.Contains(upper, "OTP_RECEIVED"), strings.Contains(upper, "ALREADY_RECEIVED"), strings.Contains(upper, "CANCEL_DENIED"):
		return fmt.Errorf("%w: %s", ErrCancelRefused, truncateBody(body))
	case strings.Contains(upper, "NO_ACTIVATION"), strings.Contains(upper, "NOT_FOUND"):
		return fmt.Errorf("%w: %s", ErrActivationNotFound, truncateBody(body))
	case strings.HasPrefix(upper, "ERROR"), strings.HasPrefix(upper, "BAD_"):
		return fmt.Errorf("sms provider error: %s", truncateBody(body))
	default:
		return nil
	}
}

func stringifyValue(raw interface{}) string {
	switch v := raw.(type) {
	case nil:
		return ""
	case string:
		return strings.TrimSpace(v)
	case float64:
		if v == float64(int64(v)) {
			return strconv.FormatInt(int64(v), 10)
		}
		return strconv.FormatFloat(v, 'f', -1, 64)
	case int:
		return strconv.Itoa(v)
	case int64:
		return strconv.FormatInt(v, 10)
	case bool:
		return strconv.FormatBool(v)
	default:
		return strings.TrimSpace(fmt.Sprintf("%v", v))
	}
}

func firstNonEmptyString(values ...string) string {
	for _, value := range values {
		if trimmed := strings.TrimSpace(value); trimmed != "" {
			return trimmed
		}
	}
	return ""
}

func truncateBody(body string) string {
	trimmed := strings.TrimSpace(body)
	if len(trimmed) > 200 {
		return trimmed[:200] + "..."
	}
	return trimmed
}
