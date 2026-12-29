package application

import (
	"context"
	"errors"
	"net/url"
	"sort"
	"strings"
	"time"

	"github.com/dujiao-next/internal/constants"
	smsreceivecontract "github.com/dujiao-next/internal/modules/smsreceive/contract"
	smsreceivedomain "github.com/dujiao-next/internal/modules/smsreceive/domain"
	"github.com/dujiao-next/internal/smsapi"

	"github.com/shopspring/decimal"
)

func validateProviderBaseURL(raw string) (string, error) {
	trimmed := strings.TrimRight(strings.TrimSpace(raw), "/")
	if trimmed == "" {
		return "", smsreceivecontract.ErrProviderInvalid
	}
	parsed, err := url.Parse(trimmed)
	if err != nil {
		return "", smsreceivecontract.ErrProviderInvalid
	}
	scheme := strings.ToLower(strings.TrimSpace(parsed.Scheme))
	if (scheme != "http" && scheme != "https") || strings.TrimSpace(parsed.Host) == "" {
		return "", smsreceivecontract.ErrProviderInvalid
	}
	return trimmed, nil
}

// CreateProviderInput 创建接码渠道入参。
type CreateProviderInput struct {
	Name               string
	Preset             string
	Protocol           string
	BaseURL            string
	APIKey             string
	Status             string
	ExchangeRate       float64
	PriceMarkupPercent float64
	PriceRoundingMode  string
}

// UpdateProviderInput 更新接码渠道入参。
type UpdateProviderInput struct {
	Name               *string
	Preset             *string
	Protocol           *string
	BaseURL            *string
	APIKey             *string
	Status             *string
	ExchangeRate       *float64
	PriceMarkupPercent *float64
	PriceRoundingMode  *string
}

// ProviderService 管理接码上游渠道配置、连通性测试与国家/报价查询。
type ProviderService struct {
	providers smsreceivecontract.ProviderStore
	bindings  smsreceivecontract.BindingStore
	clients   smsreceivecontract.ClientOpener
}

func NewProviderService(
	providers smsreceivecontract.ProviderStore,
	bindings smsreceivecontract.BindingStore,
	clients smsreceivecontract.ClientOpener,
) *ProviderService {
	return &ProviderService{
		providers: providers,
		bindings:  bindings,
		clients:   clients,
	}
}

func (s *ProviderService) Presets() []smsapi.PresetSpec {
	return smsapi.Presets()
}

func (s *ProviderService) Create(input CreateProviderInput) (*smsreceivedomain.Provider, error) {
	name := strings.TrimSpace(input.Name)
	apiKey := strings.TrimSpace(input.APIKey)
	if name == "" || apiKey == "" {
		return nil, smsreceivecontract.ErrProviderInvalid
	}

	preset := strings.ToLower(strings.TrimSpace(input.Preset))
	if preset == "" {
		preset = smsapi.PresetCustom
	}
	baseURL := strings.TrimRight(strings.TrimSpace(input.BaseURL), "/")
	protocol := smsapi.NormalizeProtocol(input.Protocol)
	if spec, ok := smsapi.PresetByKey(preset); ok {
		if strings.TrimSpace(input.Protocol) == "" {
			protocol = spec.Protocol
		}
		if baseURL == "" {
			baseURL = spec.DefaultEndpoint
		}
	}
	if protocol == "" {
		return nil, smsreceivecontract.ErrProtocolUnsupported
	}
	validatedURL, err := validateProviderBaseURL(baseURL)
	if err != nil {
		return nil, err
	}
	baseURL = validatedURL

	status := normalizeProviderStatus(input.Status)
	encryptedKey, err := s.clients.EncryptSecret(apiKey)
	if err != nil {
		return nil, err
	}

	exchangeRate := decimal.NewFromFloat(input.ExchangeRate)
	if exchangeRate.LessThanOrEqual(decimal.Zero) {
		exchangeRate = decimal.NewFromInt(1)
	}
	markup := decimal.NewFromFloat(input.PriceMarkupPercent)
	if markup.IsNegative() {
		markup = decimal.Zero
	}

	provider := &smsreceivedomain.Provider{
		Name:               name,
		Preset:             preset,
		Protocol:           protocol,
		BaseURL:            baseURL,
		APIKey:             encryptedKey,
		Status:             status,
		ExchangeRate:       exchangeRate,
		PriceMarkupPercent: markup,
		PriceRoundingMode:  normalizeRoundingMode(input.PriceRoundingMode),
	}
	if err := s.providers.Create(provider); err != nil {
		return nil, err
	}
	return provider, nil
}

func (s *ProviderService) Update(id uint, input UpdateProviderInput) (*smsreceivedomain.Provider, error) {
	provider, err := s.providers.GetByID(id)
	if err != nil {
		return nil, err
	}
	if provider == nil {
		return nil, smsreceivecontract.ErrProviderNotFound
	}
	if input.Name != nil {
		name := strings.TrimSpace(*input.Name)
		if name == "" {
			return nil, smsreceivecontract.ErrProviderInvalid
		}
		provider.Name = name
	}
	if input.Preset != nil {
		preset := strings.ToLower(strings.TrimSpace(*input.Preset))
		if preset == "" {
			preset = smsapi.PresetCustom
		}
		provider.Preset = preset
	}
	if input.Protocol != nil {
		protocol := smsapi.NormalizeProtocol(*input.Protocol)
		if protocol == "" {
			return nil, smsreceivecontract.ErrProtocolUnsupported
		}
		provider.Protocol = protocol
	}
	if input.BaseURL != nil {
		validatedURL, urlErr := validateProviderBaseURL(*input.BaseURL)
		if urlErr != nil {
			return nil, urlErr
		}
		provider.BaseURL = validatedURL
	}
	if input.APIKey != nil {
		if raw := strings.TrimSpace(*input.APIKey); raw != "" {
			encryptedKey, encErr := s.clients.EncryptSecret(raw)
			if encErr != nil {
				return nil, encErr
			}
			provider.APIKey = encryptedKey
		}
	}
	if input.Status != nil {
		provider.Status = normalizeProviderStatus(*input.Status)
	}
	if input.ExchangeRate != nil {
		rate := decimal.NewFromFloat(*input.ExchangeRate)
		if rate.LessThanOrEqual(decimal.Zero) {
			rate = decimal.NewFromInt(1)
		}
		provider.ExchangeRate = rate
	}
	if input.PriceMarkupPercent != nil {
		markup := decimal.NewFromFloat(*input.PriceMarkupPercent)
		if markup.IsNegative() {
			markup = decimal.Zero
		}
		provider.PriceMarkupPercent = markup
	}
	if input.PriceRoundingMode != nil {
		provider.PriceRoundingMode = normalizeRoundingMode(*input.PriceRoundingMode)
	}
	if err := s.providers.Update(provider); err != nil {
		return nil, err
	}
	return provider, nil
}

func (s *ProviderService) Delete(id uint) error {
	provider, err := s.providers.GetByID(id)
	if err != nil {
		return err
	}
	if provider == nil {
		return smsreceivecontract.ErrProviderNotFound
	}
	if s.bindings != nil {
		count, err := s.bindings.CountProductBindingsByProvider(id)
		if err != nil {
			return err
		}
		if count > 0 {
			return smsreceivecontract.ErrProviderInUse
		}
	}
	return s.providers.Delete(id)
}

func (s *ProviderService) GetByID(id uint) (*smsreceivedomain.Provider, error) {
	provider, err := s.providers.GetByID(id)
	if err != nil {
		return nil, err
	}
	if provider == nil {
		return nil, smsreceivecontract.ErrProviderNotFound
	}
	return provider, nil
}

func (s *ProviderService) List(filter smsreceivecontract.ProviderListFilter) ([]smsreceivedomain.Provider, int64, error) {
	return s.providers.List(filter)
}

// TestBalance 测试渠道连通性并刷新最近一次余额。
func (s *ProviderService) TestBalance(ctx context.Context, id uint) (*smsapi.BalanceResult, error) {
	provider, err := s.GetByID(id)
	if err != nil {
		return nil, err
	}
	adapter, err := s.openAdapter(provider)
	if err != nil {
		return nil, err
	}
	now := time.Now()
	result, err := adapter.GetBalance(ctx)
	if err != nil {
		_ = s.providers.UpdateCheckResult(provider.ID, provider.LastBalance, false, now)
		return nil, mapUpstreamError(err)
	}
	_ = s.providers.UpdateCheckResult(provider.ID, result.Balance, true, now)
	return result, nil
}

// FetchCountryOffers 拉取渠道支持的国家列表；若传入 serviceCode，则附带该服务的实时最低报价与库存汇总。
func (s *ProviderService) FetchCountryOffers(ctx context.Context, providerID uint, serviceCode string) ([]smsreceivecontract.CountryOfferView, error) {
	provider, err := s.GetByID(providerID)
	if err != nil {
		return nil, err
	}
	adapter, err := s.openAdapter(provider)
	if err != nil {
		return nil, err
	}

	countries, err := adapter.GetCountries(ctx)
	if err != nil {
		return nil, mapUpstreamError(err)
	}
	countryMap := make(map[string]smsapi.Country, len(countries))
	for _, c := range countries {
		countryMap[c.ID] = c
	}

	serviceCode = strings.TrimSpace(serviceCode)
	if serviceCode == "" {
		out := make([]smsreceivecontract.CountryOfferView, 0, len(countries))
		for _, c := range countries {
			out = append(out, smsreceivecontract.CountryOfferView{
				CountryCode: c.ID,
				CountryName: c.Name,
				NameZH:      c.NameZH,
				Prefix:      c.Prefix,
			})
		}
		return out, nil
	}

	candidates, err := fetchServiceTierCandidatesWithCountries(ctx, adapter, serviceCode, countryMap)
	if err != nil {
		return nil, mapUpstreamError(err)
	}

	out := make([]smsreceivecontract.CountryOfferView, 0, len(candidates))
	for _, cand := range candidates {
		cInfo := countryMap[cand.CountryCode]
		name := cand.CountryName
		if name == "" {
			name = cand.CountryCode
		}
		localCost := calculateLocalCost(cand.UpstreamPrice, provider.ExchangeRate)
		localPrice := calculateLocalSellPrice(cand.UpstreamPrice, provider.ExchangeRate, provider.PriceMarkupPercent, provider.PriceRoundingMode)
		priceF, _ := cand.UpstreamPrice.Float64()
		score := 0.0
		if cand.HasDeliverability && cand.DeliverabilityRate > 0 {
			score = ComputeValueScore(cand.DeliverabilityRate, priceF, cand.UpstreamStock, defaultDynamicMinStock)
		}
		out = append(out, smsreceivecontract.CountryOfferView{
			CountryCode:        cand.CountryCode,
			CountryName:        name,
			NameZH:             cand.CountryNameZH,
			Prefix:             cInfo.Prefix,
			MinPrice:           cand.UpstreamPrice.String(),
			TotalCount:         cand.UpstreamStock,
			LocalCost:          localCost.StringFixed(2),
			LocalPrice:         localPrice.StringFixed(2),
			DeliverabilityRate: cand.DeliverabilityRate,
			ValueScore:         score,
			ProviderIDs:        cand.ProviderIDs,
		})
	}

	sort.Slice(out, func(i, j int) bool {
		// 有库存的排前面，其次按综合性价比分/价格排序
		inStockI := out[i].TotalCount > 0
		inStockJ := out[j].TotalCount > 0
		if inStockI != inStockJ {
			return inStockI
		}
		if out[i].ValueScore != out[j].ValueScore {
			return out[i].ValueScore > out[j].ValueScore
		}
		pi, _ := decimal.NewFromString(out[i].MinPrice)
		pj, _ := decimal.NewFromString(out[j].MinPrice)
		if !pi.Equal(pj) {
			return pi.LessThan(pj)
		}
		return out[i].CountryCode < out[j].CountryCode
	})
	return out, nil
}

// fetchServiceTierCandidates 聚合上游国家列表、实时报价与库存，以及可选的 24h 接码成功率统计。
// 成功率查询属于最佳努力增强：上游不支持或临时超时时自动降级，不影响正常报价获取与同步。
func fetchServiceTierCandidates(ctx context.Context, adapter smsapi.Adapter, serviceCode string) ([]TierCandidate, error) {
	countries, err := adapter.GetCountries(ctx)
	if err != nil {
		return nil, err
	}
	countryMap := make(map[string]smsapi.Country, len(countries))
	for _, c := range countries {
		countryMap[c.ID] = c
	}
	return fetchServiceTierCandidatesWithCountries(ctx, adapter, serviceCode, countryMap)
}

func fetchServiceTierCandidatesWithCountries(ctx context.Context, adapter smsapi.Adapter, serviceCode string, countryMap map[string]smsapi.Country) ([]TierCandidate, error) {

	offers, err := adapter.GetPrices(ctx, serviceCode, "")
	if err != nil {
		return nil, err
	}

	deliverabilityMap := make(map[string]float64)
	if dq, ok := adapter.(smsapi.DeliverabilityQuerier); ok {
		statsCtx, cancel := context.WithTimeout(ctx, 12*time.Second)
		stats, statsErr := dq.GetDeliverability(statsCtx, serviceCode, 24, "")
		cancel()
		if statsErr == nil {
			for _, st := range stats {
				if st.CountryID != "" && st.SuccessRate > 0 {
					deliverabilityMap[st.CountryID] = st.SuccessRate
				}
			}
		}
	}

	type agg struct {
		minPrice    decimal.Decimal
		hasMinPrice bool
		totalCount  int
		providerIDs []string
		seenPIDs    map[string]struct{}
	}
	byCountry := make(map[string]*agg)
	for _, offer := range offers {
		if offer.ServiceCode != "" && !strings.EqualFold(offer.ServiceCode, serviceCode) {
			continue
		}
		priceDec, parseErr := decimal.NewFromString(strings.TrimSpace(offer.Price))
		if parseErr != nil || priceDec.IsNegative() {
			continue
		}
		entry, exists := byCountry[offer.CountryID]
		if !exists {
			entry = &agg{seenPIDs: make(map[string]struct{})}
			byCountry[offer.CountryID] = entry
		}
		if offer.Count > 0 {
			entry.totalCount += offer.Count
		}
		if !entry.hasMinPrice || (offer.Count > 0 && priceDec.LessThan(entry.minPrice)) || (entry.totalCount == 0 && priceDec.LessThan(entry.minPrice)) {
			entry.minPrice = priceDec
			entry.hasMinPrice = true
		}
		if pid := strings.TrimSpace(offer.ProviderID); pid != "" && offer.Count > 0 {
			if _, seen := entry.seenPIDs[pid]; !seen {
				entry.seenPIDs[pid] = struct{}{}
				entry.providerIDs = append(entry.providerIDs, pid)
			}
		}
	}

	candidates := make([]TierCandidate, 0, len(byCountry))
	for countryID, entry := range byCountry {
		if !entry.hasMinPrice {
			continue
		}
		cInfo := countryMap[countryID]
		name := strings.TrimSpace(cInfo.Name)
		if name == "" {
			name = countryID
		}
		nameZH := strings.TrimSpace(cInfo.NameZH)
		if nameZH == "" {
			nameZH = name
		}
		rate, hasRate := deliverabilityMap[countryID]
		candidates = append(candidates, TierCandidate{
			CountryCode:        countryID,
			CountryName:        name,
			CountryNameZH:      nameZH,
			UpstreamPrice:      entry.minPrice,
			UpstreamStock:      entry.totalCount,
			DeliverabilityRate: rate,
			HasDeliverability:  hasRate,
			ProviderIDs:        strings.Join(entry.providerIDs, ","),
		})
	}
	return candidates, nil
}

func (s *ProviderService) openAdapter(provider *smsreceivedomain.Provider) (smsapi.Adapter, error) {
	adapter, err := s.clients.Open(provider)
	if err != nil {
		if errors.Is(err, smsapi.ErrProtocolNotImplemented) {
			return nil, smsreceivecontract.ErrProtocolNotImplemented
		}
		if errors.Is(err, smsapi.ErrUnsupportedProtocol) {
			return nil, smsreceivecontract.ErrProtocolUnsupported
		}
		return nil, err
	}
	return adapter, nil
}

func normalizeProviderStatus(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case constants.SMSProviderStatusDisabled:
		return constants.SMSProviderStatusDisabled
	default:
		return constants.SMSProviderStatusActive
	}
}

func normalizeRoundingMode(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "ceil_int", "ceil_tenth":
		return strings.ToLower(strings.TrimSpace(raw))
	default:
		return "none"
	}
}

func mapUpstreamError(err error) error {
	if err == nil {
		return nil
	}
	switch {
	case errors.Is(err, smsapi.ErrInvalidCredentials):
		return smsreceivecontract.ErrUpstreamCredentials
	case errors.Is(err, smsapi.ErrInsufficientBalance):
		return smsreceivecontract.ErrUpstreamBalanceLow
	case errors.Is(err, smsapi.ErrNoNumbers):
		return smsreceivecontract.ErrNoNumbersAvailable
	case errors.Is(err, smsapi.ErrEarlyCancelDenied):
		return smsreceivecontract.ErrEarlyCancelDenied
	case errors.Is(err, smsapi.ErrCancelRefused):
		return smsreceivecontract.ErrCancelRefused
	case errors.Is(err, smsapi.ErrProtocolNotImplemented):
		return smsreceivecontract.ErrProtocolNotImplemented
	case errors.Is(err, smsapi.ErrUnsupportedProtocol):
		return smsreceivecontract.ErrProtocolUnsupported
	default:
		return smsreceivecontract.ErrUpstreamUnavailable
	}
}
