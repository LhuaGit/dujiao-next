package application

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/dujiao-next/internal/constants"
	smsreceivecontract "github.com/dujiao-next/internal/modules/smsreceive/contract"
	smsreceivedomain "github.com/dujiao-next/internal/modules/smsreceive/domain"
	"github.com/dujiao-next/internal/shared/jsonmap"
	"github.com/dujiao-next/internal/shared/money"
	"github.com/dujiao-next/internal/smsapi"

	"github.com/shopspring/decimal"
)

const (
	defaultCooldownSeconds = 120
	defaultTimeoutSeconds  = 900
	defaultMaxSwitches     = 6
)

// UpsertBindingInput 配置商品接码与定价策略参数。
type UpsertBindingInput struct {
	ProductID              uint
	ProviderID             uint
	ServiceCode            string
	PricingMode            string
	AutoSyncEnabled        *bool
	SyncIntervalMinutes    *int
	PriceMarkupPercent     *decimal.Decimal // 非 nil 表示商品级加价比例覆盖；nil 表示继承渠道加价比例
	MinSellPrice           *decimal.Decimal
	MinMarginPercent       *decimal.Decimal
	MinSuccessRate         *decimal.Decimal
	MinStock               *int
	CooldownSeconds        int
	TimeoutSeconds         int
	MaxSwitches            int
	SwitchCountryThreshold *int // nil 时动态档位默认 2、手动模式默认 0；0 表示禁用自动切国
	MinPrice               string
	MaxPrice               string
}

// SyncCountriesInput 批量将国家同步为商品 SKU（手动国家模式）。
type SyncCountriesInput struct {
	ProductID uint
	Countries []smsreceivecontract.SyncCountryInput
}

// BindingService 负责商品与接码渠道、SKU 与国家/动态档位的绑定、动态同步及下单前校验。
type BindingService struct {
	providers smsreceivecontract.ProviderStore
	bindings  smsreceivecontract.BindingStore
	catalog   smsreceivecontract.CatalogSyncPort
	clients   smsreceivecontract.ClientOpener
	now       func() time.Time
}

var _ smsreceivecontract.PreOrderValidator = (*BindingService)(nil)

func NewBindingService(
	providers smsreceivecontract.ProviderStore,
	bindings smsreceivecontract.BindingStore,
	catalog smsreceivecontract.CatalogSyncPort,
	clients smsreceivecontract.ClientOpener,
) *BindingService {
	return &BindingService{
		providers: providers,
		bindings:  bindings,
		catalog:   catalog,
		clients:   clients,
		now:       time.Now,
	}
}

func (s *BindingService) GetByProductID(productID uint) (*smsreceivedomain.ProductBinding, error) {
	if productID == 0 {
		return nil, smsreceivecontract.ErrBindingInvalid
	}
	return s.bindings.GetProductBinding(productID)
}

func (s *BindingService) UpsertProductBinding(input UpsertBindingInput) (*smsreceivedomain.ProductBinding, error) {
	if input.ProductID == 0 || input.ProviderID == 0 || strings.TrimSpace(input.ServiceCode) == "" {
		return nil, smsreceivecontract.ErrBindingInvalid
	}
	if s.catalog != nil {
		_, exists, err := s.catalog.EnsureProductExists(input.ProductID)
		if err != nil {
			return nil, err
		}
		if !exists {
			return nil, smsreceivecontract.ErrProductNotFound
		}
	}
	provider, err := s.providers.GetByID(input.ProviderID)
	if err != nil {
		return nil, err
	}
	if provider == nil {
		return nil, smsreceivecontract.ErrProviderNotFound
	}

	pricingMode := normalizePricingMode(input.PricingMode)
	autoSync := false
	if pricingMode == constants.SMSPricingModeDynamicTiers && input.AutoSyncEnabled != nil {
		autoSync = *input.AutoSyncEnabled
	}

	syncInterval := defaultDynamicSyncIntervalMinutes
	if input.SyncIntervalMinutes != nil && *input.SyncIntervalMinutes > 0 {
		syncInterval = normalizeSyncIntervalMinutes(*input.SyncIntervalMinutes)
	}

	var markupOverride *decimal.Decimal
	if input.PriceMarkupPercent != nil && !input.PriceMarkupPercent.IsNegative() {
		v := input.PriceMarkupPercent.Round(4)
		markupOverride = &v
	}

	minSellPrice := decimal.Zero
	if input.MinSellPrice != nil {
		if !input.MinSellPrice.IsNegative() {
			minSellPrice = input.MinSellPrice.Round(2)
		}
	} else if pricingMode == constants.SMSPricingModeDynamicTiers {
		minSellPrice = decimal.NewFromFloat(defaultDynamicMinSellPrice).Round(2)
	}

	minMarginPercent := decimal.Zero
	if input.MinMarginPercent != nil {
		if !input.MinMarginPercent.IsNegative() {
			minMarginPercent = input.MinMarginPercent.Round(2)
			if minMarginPercent.GreaterThan(decMaxMargin) {
				minMarginPercent = decMaxMargin
			}
		}
	} else if pricingMode == constants.SMSPricingModeDynamicTiers {
		minMarginPercent = decimal.NewFromFloat(defaultDynamicMinMarginPercent).Round(2)
	}

	minSuccessRate := decimal.NewFromFloat(defaultDynamicMinSuccessRate).Round(2)
	if input.MinSuccessRate != nil && input.MinSuccessRate.GreaterThan(decimal.Zero) {
		minSuccessRate = input.MinSuccessRate.Round(2)
		if minSuccessRate.GreaterThan(decHundred) {
			minSuccessRate = decHundred
		}
	}

	minStock := defaultDynamicMinStock
	if input.MinStock != nil && *input.MinStock > 0 {
		minStock = *input.MinStock
	}

	cooldown := input.CooldownSeconds
	if cooldown <= 0 {
		cooldown = defaultCooldownSeconds
	}
	timeout := input.TimeoutSeconds
	if timeout < 60 {
		timeout = defaultTimeoutSeconds
	}
	maxSwitches := input.MaxSwitches
	if maxSwitches < 0 {
		maxSwitches = 0
	}
	if maxSwitches > 20 {
		maxSwitches = 20
	}

	switchCountryThreshold := 0
	if input.SwitchCountryThreshold != nil {
		switchCountryThreshold = *input.SwitchCountryThreshold
		if switchCountryThreshold < 0 {
			switchCountryThreshold = 0
		}
		if switchCountryThreshold > 10 {
			switchCountryThreshold = 10
		}
	} else if pricingMode == constants.SMSPricingModeDynamicTiers {
		switchCountryThreshold = defaultSwitchCountryThreshold
	}

	binding := &smsreceivedomain.ProductBinding{
		ProductID:              input.ProductID,
		ProviderID:             input.ProviderID,
		ServiceCode:            strings.TrimSpace(input.ServiceCode),
		PricingMode:            pricingMode,
		AutoSyncEnabled:        autoSync,
		SyncIntervalMinutes:    syncInterval,
		PriceMarkupPercent:     markupOverride,
		MinSellPrice:           money.FromDecimal(minSellPrice),
		MinMarginPercent:       minMarginPercent,
		MinSuccessRate:         minSuccessRate,
		MinStock:               minStock,
		CooldownSeconds:        cooldown,
		TimeoutSeconds:         timeout,
		MaxSwitches:            maxSwitches,
		SwitchCountryThreshold: switchCountryThreshold,
		MinPrice:               strings.TrimSpace(input.MinPrice),
		MaxPrice:               strings.TrimSpace(input.MaxPrice),
	}
	if err := s.bindings.UpsertProductBinding(binding); err != nil {
		return nil, err
	}
	return s.bindings.GetProductBinding(input.ProductID)
}

// SyncCountrySKUs 按勾选国家批量生成/更新商品 SKU，并建立 SKUBinding 映射（手动国家模式）。
func (s *BindingService) SyncCountrySKUs(input SyncCountriesInput) ([]smsreceivecontract.SyncedSKUResult, error) {
	if input.ProductID == 0 || len(input.Countries) == 0 {
		return nil, smsreceivecontract.ErrBindingInvalid
	}
	binding, err := s.bindings.GetProductBinding(input.ProductID)
	if err != nil {
		return nil, err
	}
	if binding == nil {
		return nil, smsreceivecontract.ErrBindingNotFound
	}
	provider, err := s.providers.GetByID(binding.ProviderID)
	if err != nil {
		return nil, err
	}
	if provider == nil {
		return nil, smsreceivecontract.ErrProviderNotFound
	}

	existingSKUBindings, err := s.bindings.ListSKUBindingsByProduct(input.ProductID)
	if err != nil {
		return nil, err
	}
	existingByCountry := make(map[string]smsreceivedomain.SKUBinding, len(existingSKUBindings))
	for _, b := range existingSKUBindings {
		// 仅复用手动模式的历史国家 SKU，避免覆盖动态档位 SKU
		if strings.TrimSpace(b.TierKey) == "" {
			existingByCountry[strings.TrimSpace(b.CountryCode)] = b
		}
	}

	policy := ResolvePricingPolicy(provider, binding)

	type preparedCountry struct {
		skuCode          string
		countryCode      string
		countryName      string
		countryNameZH    string
		upstreamPrice    decimal.Decimal
		upstreamStock    int
		localCost        decimal.Decimal
		localPrice       decimal.Decimal
		maxUpstreamPrice decimal.Decimal
		providerIDs      string
		isActive         bool
	}

	upserts := make([]smsreceivecontract.CatalogSKUUpsert, 0, len(input.Countries))
	prepared := make([]preparedCountry, 0, len(input.Countries))
	seenCountry := make(map[string]struct{}, len(input.Countries))

	for idx, c := range input.Countries {
		countryCode := strings.TrimSpace(c.CountryCode)
		if countryCode == "" {
			continue
		}
		if _, dup := seenCountry[countryCode]; dup {
			continue
		}
		seenCountry[countryCode] = struct{}{}

		countryName := strings.TrimSpace(c.CountryName)
		if countryName == "" {
			countryName = countryCode
		}
		countryNameZH := strings.TrimSpace(c.CountryNameZH)
		if countryNameZH == "" {
			countryNameZH = countryName
		}

		bd := CalculatePriceBreakdown(c.UpstreamPrice, policy)
		localCost := bd.LocalCost
		localPrice := bd.SellPrice
		maxUpstreamPrice := bd.MaxUpstreamPrice
		if c.PriceOverride != nil && c.PriceOverride.GreaterThan(decimal.Zero) {
			localPrice = c.PriceOverride.Round(2)
			maxUpstreamPrice = CalculateMaxUpstreamPrice(localPrice, policy.ExchangeRate, policy.MinMarginPercent)
		}
		if localPrice.LessThanOrEqual(decimal.Zero) {
			localPrice = decimal.NewFromFloat(0.01)
		}

		stock := c.UpstreamStock
		if stock < constants.ManualStockUnlimited {
			stock = 0
		}
		isActive := true
		if c.IsActive != nil {
			isActive = *c.IsActive
		}

		skuCode := fmt.Sprintf("SMS_%s_%s", sanitizeSKUCodePart(binding.ServiceCode), sanitizeSKUCodePart(countryCode))
		existingID := uint(0)
		if prev, ok := existingByCountry[countryCode]; ok {
			existingID = prev.LocalSKUID
		}

		upserts = append(upserts, smsreceivecontract.CatalogSKUUpsert{
			ExistingSKUID: existingID,
			SKUCode:       skuCode,
			SpecValuesJSON: jsonmap.JSON{
				constants.LocaleZhCN: countryNameZH,
				constants.LocaleZhTW: toTraditionalCountryName(countryNameZH),
				constants.LocaleEnUS: countryName,
			},
			PriceAmount:     money.FromDecimal(localPrice),
			CostPriceAmount: money.FromDecimal(localCost),
			StockTotal:      stock,
			IsActive:        isActive,
			SortOrder:       idx + 1,
		})
		prepared = append(prepared, preparedCountry{
			skuCode:          skuCode,
			countryCode:      countryCode,
			countryName:      countryName,
			countryNameZH:    countryNameZH,
			upstreamPrice:    c.UpstreamPrice,
			upstreamStock:    stock,
			localCost:        localCost,
			localPrice:       localPrice,
			maxUpstreamPrice: maxUpstreamPrice,
			providerIDs:      strings.TrimSpace(c.ProviderIDs),
			isActive:         isActive,
		})
	}

	if len(upserts) == 0 {
		return nil, smsreceivecontract.ErrBindingInvalid
	}

	skuIDByCode, err := s.catalog.UpsertProductSKUsForSMS(input.ProductID, upserts)
	if err != nil {
		return nil, err
	}

	now := s.now()
	skuBindings := make([]smsreceivedomain.SKUBinding, 0, len(prepared))
	keepLocalSKUIDs := make([]uint, 0, len(prepared))
	results := make([]smsreceivecontract.SyncedSKUResult, 0, len(prepared))

	for _, item := range prepared {
		skuID := skuIDByCode[item.skuCode]
		if skuID == 0 {
			continue
		}
		keepLocalSKUIDs = append(keepLocalSKUIDs, skuID)
		skuBindings = append(skuBindings, smsreceivedomain.SKUBinding{
			ProductBindingID: binding.ID,
			ProductID:        input.ProductID,
			LocalSKUID:       skuID,
			TierKey:          "",
			CountryCode:      item.countryCode,
			CountryName:      item.countryName,
			CountryNameZH:    item.countryNameZH,
			UpstreamPrice:    money.FromDecimal(item.upstreamPrice),
			UpstreamStock:    item.upstreamStock,
			MaxUpstreamPrice: item.maxUpstreamPrice,
			ProviderIDs:      item.providerIDs,
			IsActive:         item.isActive,
			LastSyncedAt:     &now,
		})
		results = append(results, smsreceivecontract.SyncedSKUResult{
			LocalSKUID:       skuID,
			SKUCode:          item.skuCode,
			CountryCode:      item.countryCode,
			CountryName:      item.countryName,
			CountryNameZH:    item.countryNameZH,
			LocalPrice:       money.FromDecimal(item.localPrice),
			LocalCost:        money.FromDecimal(item.localCost),
			UpstreamPrice:    money.FromDecimal(item.upstreamPrice),
			UpstreamStock:    item.upstreamStock,
			MaxUpstreamPrice: item.maxUpstreamPrice,
			ProviderIDs:      item.providerIDs,
			IsActive:         item.isActive,
		})
	}

	if err := s.bindings.UpsertSKUBindings(skuBindings); err != nil {
		return nil, err
	}
	if err := s.bindings.DeactivateMissingSKUBindings(binding.ID, keepLocalSKUIDs); err != nil {
		return nil, err
	}
	_ = s.bindings.UpdateProductBindingLastSynced(binding.ID, now)
	return results, nil
}

// SyncDynamicTiers 拉取上游实时报价与接码成功率，按通用两档选品与加价/毛利保底算法原地同步
// 「高性价比（value）」与「高质量（quality）」两个固定 SKU，并写入每个 SKU 的上游最高采购价保护上限。
func (s *BindingService) SyncDynamicTiers(ctx context.Context, productID uint) ([]smsreceivecontract.SyncedSKUResult, error) {
	if productID == 0 {
		return nil, smsreceivecontract.ErrBindingInvalid
	}
	if s.clients == nil {
		return nil, smsreceivecontract.ErrUpstreamUnavailable
	}
	binding, err := s.bindings.GetProductBinding(productID)
	if err != nil {
		return nil, err
	}
	if binding == nil {
		return nil, smsreceivecontract.ErrBindingNotFound
	}
	provider, err := s.providers.GetByID(binding.ProviderID)
	if err != nil {
		return nil, err
	}
	if provider == nil {
		return nil, smsreceivecontract.ErrProviderNotFound
	}
	if provider.Status != constants.SMSProviderStatusActive {
		return nil, smsreceivecontract.ErrProviderDisabled
	}

	adapter, err := s.openAdapter(provider)
	if err != nil {
		return nil, err
	}

	// 所有上游 HTTP 请求都在事务之外完成，防止占用 SQLite 写锁或长事务。
	candidates, err := fetchServiceTierCandidates(ctx, adapter, binding.ServiceCode)
	if err != nil {
		return nil, mapUpstreamError(err)
	}

	existingSKUBindings, err := s.bindings.ListSKUBindingsByProduct(productID)
	if err != nil {
		return nil, err
	}
	existingByTier := make(map[string]smsreceivedomain.SKUBinding)
	previousByTier := make(map[string]string)
	for _, b := range existingSKUBindings {
		tk := strings.ToLower(strings.TrimSpace(b.TierKey))
		if tk == "" {
			continue
		}
		existingByTier[tk] = b
		if b.IsActive && strings.TrimSpace(b.CountryCode) != "" {
			previousByTier[tk] = strings.TrimSpace(b.CountryCode)
		}
	}

	minSuccessRateF, _ := binding.MinSuccessRate.Float64()
	tierCfg := DynamicTierConfig{
		MinSuccessRate: minSuccessRateF,
		MinStock:       binding.MinStock,
	}
	selected := SelectDynamicTiers(candidates, tierCfg, previousByTier)
	if len(selected) == 0 {
		// 上游暂时无可用池时不清空现有 SKU，返回无号错误由调用方记录并稍后重试。
		return nil, smsreceivecontract.ErrNoNumbersAvailable
	}

	policy := ResolvePricingPolicy(provider, binding)

	type preparedTier struct {
		tierKey             string
		skuCode             string
		countryCode         string
		countryName         string
		countryNameZH       string
		upstreamPrice       decimal.Decimal
		upstreamStock       int
		deliverabilityRate  decimal.Decimal
		localCost           decimal.Decimal
		localPrice          decimal.Decimal
		maxUpstreamPrice    decimal.Decimal
		backupCountriesJSON string
		providerIDs         string
	}

	upserts := make([]smsreceivecontract.CatalogSKUUpsert, 0, len(selected))
	prepared := make([]preparedTier, 0, len(selected))
	servicePart := sanitizeSKUCodePart(binding.ServiceCode)

	for _, tier := range selected {
		cand := tier.Candidate
		bd := CalculatePriceBreakdown(cand.UpstreamPrice, policy)
		localPrice := bd.SellPrice
		if localPrice.LessThanOrEqual(decimal.Zero) {
			localPrice = decimal.NewFromFloat(0.01)
		}
		maxUpstream := CalculateMaxUpstreamPrice(localPrice, policy.ExchangeRate, policy.MinMarginPercent)
		skuCode := fmt.Sprintf("SMS_%s_%s", servicePart, strings.ToUpper(tier.TierKey))

		existingID := uint(0)
		if prev, ok := existingByTier[tier.TierKey]; ok {
			existingID = prev.LocalSKUID
		}

		// 预计算并持久化满足毛利上限的 Top 5 备用国家池，供用户重试达到阈值或无号时自动容灾切国。
		backups := BuildTierBackupCountries(tier.TierKey, cand.CountryCode, candidates, tierCfg, maxUpstream, defaultMaxBackupCountries)
		backupJSON := EncodeBackupCountries(backups)

		rateDec := decimal.NewFromFloat(cand.DeliverabilityRate).Round(2)
		upserts = append(upserts, smsreceivecontract.CatalogSKUUpsert{
			ExistingSKUID:   existingID,
			SKUCode:         skuCode,
			SpecValuesJSON:  BuildTierSpecValues(tier.TierKey),
			PriceAmount:     money.FromDecimal(localPrice),
			CostPriceAmount: money.FromDecimal(bd.LocalCost),
			StockTotal:      cand.UpstreamStock,
			IsActive:        true,
			SortOrder:       tier.SortOrder,
		})
		prepared = append(prepared, preparedTier{
			tierKey:             tier.TierKey,
			skuCode:             skuCode,
			countryCode:         cand.CountryCode,
			countryName:         cand.CountryName,
			countryNameZH:       cand.CountryNameZH,
			upstreamPrice:       cand.UpstreamPrice,
			upstreamStock:       cand.UpstreamStock,
			deliverabilityRate:  rateDec,
			localCost:           bd.LocalCost,
			localPrice:          localPrice,
			maxUpstreamPrice:    maxUpstream,
			backupCountriesJSON: backupJSON,
			providerIDs:         cand.ProviderIDs,
		})
	}

	skuIDByCode, err := s.catalog.UpsertProductSKUsForSMS(productID, upserts)
	if err != nil {
		return nil, err
	}

	now := s.now()
	skuBindings := make([]smsreceivedomain.SKUBinding, 0, len(prepared))
	keepLocalSKUIDs := make([]uint, 0, len(prepared))
	results := make([]smsreceivecontract.SyncedSKUResult, 0, len(prepared))

	for _, item := range prepared {
		skuID := skuIDByCode[item.skuCode]
		if skuID == 0 {
			continue
		}
		keepLocalSKUIDs = append(keepLocalSKUIDs, skuID)
		skuBindings = append(skuBindings, smsreceivedomain.SKUBinding{
			ProductBindingID:    binding.ID,
			ProductID:           productID,
			LocalSKUID:          skuID,
			TierKey:             item.tierKey,
			CountryCode:         item.countryCode,
			CountryName:         item.countryName,
			CountryNameZH:       item.countryNameZH,
			UpstreamPrice:       money.FromDecimal(item.upstreamPrice),
			UpstreamStock:       item.upstreamStock,
			DeliverabilityRate:  item.deliverabilityRate,
			MaxUpstreamPrice:    item.maxUpstreamPrice,
			BackupCountriesJSON: item.backupCountriesJSON,
			ProviderIDs:         item.providerIDs,
			IsActive:            true,
			LastSyncedAt:        &now,
		})
		results = append(results, smsreceivecontract.SyncedSKUResult{
			LocalSKUID:         skuID,
			SKUCode:            item.skuCode,
			TierKey:            item.tierKey,
			CountryCode:        item.countryCode,
			CountryName:        item.countryName,
			CountryNameZH:      item.countryNameZH,
			LocalPrice:         money.FromDecimal(item.localPrice),
			LocalCost:          money.FromDecimal(item.localCost),
			UpstreamPrice:      money.FromDecimal(item.upstreamPrice),
			UpstreamStock:      item.upstreamStock,
			DeliverabilityRate: item.deliverabilityRate,
			MaxUpstreamPrice:   item.maxUpstreamPrice,
			ProviderIDs:        item.providerIDs,
			IsActive:           true,
		})
	}

	if err := s.bindings.UpsertSKUBindings(skuBindings); err != nil {
		return nil, err
	}
	if err := s.bindings.DeactivateMissingSKUBindings(binding.ID, keepLocalSKUIDs); err != nil {
		return nil, err
	}
	_ = s.bindings.UpdateProductBindingLastSynced(binding.ID, now)
	return results, nil
}

// SyncAllAutoSyncProducts 巡检所有开启自动同步的动态两档商品；仅对到达同步间隔的商品发起上游同步。
func (s *BindingService) SyncAllAutoSyncProducts(ctx context.Context) (int, error) {
	bindings, err := s.bindings.ListAutoSyncProductBindings()
	if err != nil {
		return 0, err
	}
	now := s.now()
	synced := 0
	var errs []error

	for _, b := range bindings {
		if !b.AutoSyncEnabled || b.PricingMode != constants.SMSPricingModeDynamicTiers {
			continue
		}
		if b.Provider != nil && b.Provider.Status != constants.SMSProviderStatusActive {
			continue
		}
		interval := time.Duration(normalizeSyncIntervalMinutes(b.SyncIntervalMinutes)) * time.Minute
		if b.LastSyncedAt != nil && now.Sub(*b.LastSyncedAt) < interval {
			continue
		}

		itemCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
		_, syncErr := s.SyncDynamicTiers(itemCtx, b.ProductID)
		cancel()
		if syncErr != nil {
			errs = append(errs, fmt.Errorf("product %d: %w", b.ProductID, syncErr))
			continue
		}
		synced++
	}
	return synced, errors.Join(errs...)
}

// ValidateSMSOrderItem 下单前校验接码商品 SKU 绑定与数量约束（一单一号）。
func (s *BindingService) ValidateSMSOrderItem(productID uint, skuID uint, quantity int) error {
	if quantity != 1 {
		return smsreceivecontract.ErrSMSQuantityLimitInvalid
	}
	binding, err := s.bindings.GetProductBinding(productID)
	if err != nil {
		return err
	}
	if binding == nil {
		return smsreceivecontract.ErrBindingNotFound
	}
	provider, err := s.providers.GetByID(binding.ProviderID)
	if err != nil {
		return err
	}
	if provider == nil || provider.Status != constants.SMSProviderStatusActive {
		return smsreceivecontract.ErrProviderDisabled
	}
	skuBinding, err := s.bindings.GetSKUBindingByLocalSKU(skuID)
	if err != nil {
		return err
	}
	if skuBinding == nil || !skuBinding.IsActive || skuBinding.ProductID != productID {
		return smsreceivecontract.ErrSKUBindingNotFound
	}
	return nil
}

func (s *BindingService) openAdapter(provider *smsreceivedomain.Provider) (smsapi.Adapter, error) {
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

func normalizePricingMode(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case constants.SMSPricingModeDynamicTiers:
		return constants.SMSPricingModeDynamicTiers
	default:
		return constants.SMSPricingModeManual
	}
}

func normalizeSyncIntervalMinutes(minutes int) int {
	if minutes <= 0 {
		return defaultDynamicSyncIntervalMinutes
	}
	if minutes < 15 {
		return 15
	}
	if minutes > 1440 {
		return 1440
	}
	return minutes
}

func sanitizeSKUCodePart(raw string) string {
	raw = strings.ToUpper(strings.TrimSpace(raw))
	var b strings.Builder
	for i := 0; i < len(raw); i++ {
		ch := raw[i]
		if (ch >= 'A' && ch <= 'Z') || (ch >= '0' && ch <= '9') {
			b.WriteByte(ch)
		}
	}
	if b.Len() == 0 {
		return "X"
	}
	if b.Len() > 20 {
		return b.String()[:20]
	}
	return b.String()
}
