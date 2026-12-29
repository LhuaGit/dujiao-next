package application

import (
	"fmt"
	"strings"
	"time"

	"github.com/dujiao-next/internal/constants"
	smsreceivecontract "github.com/dujiao-next/internal/modules/smsreceive/contract"
	smsreceivedomain "github.com/dujiao-next/internal/modules/smsreceive/domain"
	"github.com/dujiao-next/internal/shared/jsonmap"
	"github.com/dujiao-next/internal/shared/money"

	"github.com/shopspring/decimal"
)

const (
	defaultCooldownSeconds = 120
	defaultTimeoutSeconds  = 900
	defaultMaxSwitches     = 3
)

// UpsertBindingInput 配置商品接码参数。
type UpsertBindingInput struct {
	ProductID       uint
	ProviderID      uint
	ServiceCode     string
	CooldownSeconds int
	TimeoutSeconds  int
	MaxSwitches     int
	MinPrice        string
	MaxPrice        string
}

// SyncCountriesInput 批量将国家同步为商品 SKU（模式 A）。
type SyncCountriesInput struct {
	ProductID uint
	Countries []smsreceivecontract.SyncCountryInput
}

// BindingService 负责商品与接码渠道、SKU 与国家的绑定及下单前校验。
type BindingService struct {
	providers smsreceivecontract.ProviderStore
	bindings  smsreceivecontract.BindingStore
	catalog   smsreceivecontract.CatalogSyncPort
}

var _ smsreceivecontract.PreOrderValidator = (*BindingService)(nil)

func NewBindingService(
	providers smsreceivecontract.ProviderStore,
	bindings smsreceivecontract.BindingStore,
	catalog smsreceivecontract.CatalogSyncPort,
) *BindingService {
	return &BindingService{
		providers: providers,
		bindings:  bindings,
		catalog:   catalog,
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
	if maxSwitches > 10 {
		maxSwitches = 10
	}

	binding := &smsreceivedomain.ProductBinding{
		ProductID:       input.ProductID,
		ProviderID:      input.ProviderID,
		ServiceCode:     strings.TrimSpace(input.ServiceCode),
		CooldownSeconds: cooldown,
		TimeoutSeconds:  timeout,
		MaxSwitches:     maxSwitches,
		MinPrice:        strings.TrimSpace(input.MinPrice),
		MaxPrice:        strings.TrimSpace(input.MaxPrice),
	}
	if err := s.bindings.UpsertProductBinding(binding); err != nil {
		return nil, err
	}
	return s.bindings.GetProductBinding(input.ProductID)
}

// SyncCountrySKUs 按勾选国家批量生成/更新商品 SKU，并建立 SKUBinding 映射（模式 A）。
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
		existingByCountry[strings.TrimSpace(b.CountryCode)] = b
	}

	type preparedCountry struct {
		skuCode       string
		countryCode   string
		countryName   string
		countryNameZH string
		upstreamPrice decimal.Decimal
		upstreamStock int
		localCost     decimal.Decimal
		localPrice    decimal.Decimal
		providerIDs   string
		isActive      bool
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

		localCost := calculateLocalCost(c.UpstreamPrice, provider.ExchangeRate)
		localPrice := calculateLocalSellPrice(c.UpstreamPrice, provider.ExchangeRate, provider.PriceMarkupPercent, provider.PriceRoundingMode)
		if c.PriceOverride != nil && c.PriceOverride.GreaterThan(decimal.Zero) {
			localPrice = c.PriceOverride.Round(2)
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
				constants.LocaleZhTW: countryNameZH,
				constants.LocaleEnUS: countryName,
			},
			PriceAmount:     money.FromDecimal(localPrice),
			CostPriceAmount: money.FromDecimal(localCost),
			StockTotal:      stock,
			IsActive:        isActive,
			SortOrder:       idx + 1,
		})
		prepared = append(prepared, preparedCountry{
			skuCode:       skuCode,
			countryCode:   countryCode,
			countryName:   countryName,
			countryNameZH: countryNameZH,
			upstreamPrice: c.UpstreamPrice,
			upstreamStock: stock,
			localCost:     localCost,
			localPrice:    localPrice,
			providerIDs:   strings.TrimSpace(c.ProviderIDs),
			isActive:      isActive,
		})
	}

	if len(upserts) == 0 {
		return nil, smsreceivecontract.ErrBindingInvalid
	}

	skuIDByCode, err := s.catalog.UpsertProductSKUsForSMS(input.ProductID, upserts)
	if err != nil {
		return nil, err
	}

	now := time.Now()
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
			CountryCode:      item.countryCode,
			CountryName:      item.countryName,
			CountryNameZH:    item.countryNameZH,
			UpstreamPrice:    money.FromDecimal(item.upstreamPrice),
			UpstreamStock:    item.upstreamStock,
			ProviderIDs:      item.providerIDs,
			IsActive:         item.isActive,
			LastSyncedAt:     &now,
		})
		results = append(results, smsreceivecontract.SyncedSKUResult{
			LocalSKUID:    skuID,
			SKUCode:       item.skuCode,
			CountryCode:   item.countryCode,
			CountryName:   item.countryName,
			CountryNameZH: item.countryNameZH,
			LocalPrice:    money.FromDecimal(item.localPrice),
			LocalCost:     money.FromDecimal(item.localCost),
			UpstreamPrice: money.FromDecimal(item.upstreamPrice),
			UpstreamStock: item.upstreamStock,
			ProviderIDs:   item.providerIDs,
			IsActive:      item.isActive,
		})
	}

	if err := s.bindings.UpsertSKUBindings(skuBindings); err != nil {
		return nil, err
	}
	if err := s.bindings.DeactivateMissingSKUBindings(binding.ID, keepLocalSKUIDs); err != nil {
		return nil, err
	}
	return results, nil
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
