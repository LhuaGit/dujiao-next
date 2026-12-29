package application

import (
	"context"
	"testing"
	"time"

	"github.com/dujiao-next/internal/constants"
	smsreceivecontract "github.com/dujiao-next/internal/modules/smsreceive/contract"
	smsreceivedomain "github.com/dujiao-next/internal/modules/smsreceive/domain"
	smsreceivegormstore "github.com/dujiao-next/internal/modules/smsreceive/infrastructure/gormstore"
	"github.com/dujiao-next/internal/smsapi"

	"github.com/shopspring/decimal"
)

type stubDeliverabilityAdapter struct {
	stubSMSAdapter
	countries []smsapi.Country
	prices    []smsapi.PriceOffer
	stats     []smsapi.DeliverabilityStat
}

var _ smsapi.DeliverabilityQuerier = (*stubDeliverabilityAdapter)(nil)

func (s *stubDeliverabilityAdapter) GetCountries(context.Context) ([]smsapi.Country, error) {
	return s.countries, nil
}
func (s *stubDeliverabilityAdapter) GetPrices(context.Context, string, string) ([]smsapi.PriceOffer, error) {
	return s.prices, nil
}
func (s *stubDeliverabilityAdapter) GetDeliverability(context.Context, string, int, string) ([]smsapi.DeliverabilityStat, error) {
	return s.stats, nil
}

type stubCatalogSync struct {
	nextID    uint
	skuByCode map[string]uint
	upserts   [][]smsreceivecontract.CatalogSKUUpsert
}

func (s *stubCatalogSync) EnsureProductExists(uint) (string, bool, error) {
	return constants.FulfillmentTypeSMS, true, nil
}

func (s *stubCatalogSync) UpsertProductSKUsForSMS(_ uint, upserts []smsreceivecontract.CatalogSKUUpsert) (map[string]uint, error) {
	if s.skuByCode == nil {
		s.skuByCode = make(map[string]uint)
	}
	copied := make([]smsreceivecontract.CatalogSKUUpsert, len(upserts))
	copy(copied, upserts)
	s.upserts = append(s.upserts, copied)

	out := make(map[string]uint, len(upserts))
	for _, u := range upserts {
		if u.ExistingSKUID > 0 {
			s.skuByCode[u.SKUCode] = u.ExistingSKUID
			out[u.SKUCode] = u.ExistingSKUID
			continue
		}
		if id, exists := s.skuByCode[u.SKUCode]; exists {
			out[u.SKUCode] = id
			continue
		}
		s.nextID++
		s.skuByCode[u.SKUCode] = s.nextID
		out[u.SKUCode] = s.nextID
	}
	return out, nil
}

func TestBindingServiceSyncDynamicTiersAndAutoSyncInterval(t *testing.T) {
	db := openSMSTestDB(t)
	providerStore := smsreceivegormstore.NewProviderStore(db)
	bindingStore := smsreceivegormstore.NewBindingStore(db)
	catalogSync := &stubCatalogSync{nextID: 1000}

	provider := &smsreceivedomain.Provider{
		Name:               "HeroSMS",
		Preset:             smsapi.PresetHeroSMS,
		Protocol:           smsapi.ProtocolSMSActivate,
		BaseURL:            "https://hero-sms.com/stubs/handler_api.php",
		APIKey:             "enc:key",
		Status:             constants.SMSProviderStatusActive,
		ExchangeRate:       decimal.RequireFromString("7.2"),
		PriceMarkupPercent: decimal.RequireFromString("200"),
		PriceRoundingMode:  "ceil_tenth",
	}
	if err := providerStore.Create(provider); err != nil {
		t.Fatalf("create provider: %v", err)
	}

	adapter := &stubDeliverabilityAdapter{
		countries: []smsapi.Country{
			{ID: "65", Name: "Peru", NameZH: "秘鲁"},
			{ID: "54", Name: "Mexico", NameZH: "墨西哥"},
			{ID: "52", Name: "Thailand", NameZH: "泰国"},
		},
		prices: []smsapi.PriceOffer{
			{CountryID: "65", ServiceCode: "dr", Price: "0.13", Count: 8141},
			{CountryID: "54", ServiceCode: "dr", Price: "0.13", Count: 138144},
			{CountryID: "52", ServiceCode: "dr", Price: "0.2275", Count: 71356},
		},
		stats: []smsapi.DeliverabilityStat{
			{CountryID: "52", SuccessRate: 54.25},
			{CountryID: "65", SuccessRate: 45.56},
			{CountryID: "54", SuccessRate: 40.05},
		},
	}

	svc := NewBindingService(providerStore, bindingStore, catalogSync, &stubClientOpener{adapter: adapter})
	now := time.Date(2026, 12, 29, 10, 0, 0, 0, time.UTC)
	svc.now = func() time.Time { return now }

	autoSync := true
	interval := 30
	minSell := decimal.RequireFromString("2.90")
	minMargin := decimal.RequireFromString("50")
	minRate := decimal.RequireFromString("20")
	minStock := 500
	_, err := svc.UpsertProductBinding(UpsertBindingInput{
		ProductID:           5,
		ProviderID:          provider.ID,
		ServiceCode:         "dr",
		PricingMode:         constants.SMSPricingModeDynamicTiers,
		AutoSyncEnabled:     &autoSync,
		SyncIntervalMinutes: &interval,
		MinSellPrice:        &minSell,
		MinMarginPercent:    &minMargin,
		MinSuccessRate:      &minRate,
		MinStock:            &minStock,
		CooldownSeconds:     120,
		TimeoutSeconds:      900,
		MaxSwitches:         3,
	})
	if err != nil {
		t.Fatalf("UpsertProductBinding: %v", err)
	}

	// 首次同步：应产出高性价比(秘鲁 ¥2.90 cap $0.2013) + 高质量(泰国 ¥5.00 cap $0.3472)
	synced, err := svc.SyncDynamicTiers(context.Background(), 5)
	if err != nil {
		t.Fatalf("SyncDynamicTiers: %v", err)
	}
	if len(synced) != 2 {
		t.Fatalf("expected 2 synced tiers, got %d", len(synced))
	}
	if synced[0].TierKey != constants.SMSTierKeyValue || synced[0].SKUCode != "SMS_DR_VALUE" ||
		synced[0].CountryCode != "65" || synced[0].LocalPrice.StringFixed(2) != "2.90" ||
		synced[0].MaxUpstreamPrice.StringFixed(4) != "0.2013" {
		t.Fatalf("unexpected Value tier result: %+v", synced[0])
	}
	if synced[1].TierKey != constants.SMSTierKeyQuality || synced[1].SKUCode != "SMS_DR_QUALITY" ||
		synced[1].CountryCode != "52" || synced[1].LocalPrice.StringFixed(2) != "5.00" ||
		synced[1].MaxUpstreamPrice.StringFixed(4) != "0.3472" {
		t.Fatalf("unexpected Quality tier result: %+v", synced[1])
	}
	firstValueSKUID := synced[0].LocalSKUID
	firstQualitySKUID := synced[1].LocalSKUID

	// 10 分钟后执行定时巡检：未满 30 分钟间隔，应跳过同步
	now = now.Add(10 * time.Minute)
	count, err := svc.SyncAllAutoSyncProducts(context.Background())
	if err != nil || count != 0 {
		t.Fatalf("expected 0 synced before 30m interval, got count=%d err=%v", count, err)
	}

	// 满 31 分钟后执行定时巡检，且泰国涨价到 $0.26：应原地复用相同 LocalSKUID，售价按 200% 加价自动调整
	now = now.Add(21 * time.Minute)
	adapter.prices[2].Price = "0.26" // 0.26 * 7.2 * 3 = 5.616 -> ceil_tenth = 5.70
	count, err = svc.SyncAllAutoSyncProducts(context.Background())
	if err != nil || count != 1 {
		t.Fatalf("expected 1 synced after 30m interval, got count=%d err=%v", count, err)
	}

	lastUpserts := catalogSync.upserts[len(catalogSync.upserts)-1]
	if len(lastUpserts) != 2 {
		t.Fatalf("expected 2 upserts on resync, got %d", len(lastUpserts))
	}
	if lastUpserts[0].ExistingSKUID != firstValueSKUID || lastUpserts[1].ExistingSKUID != firstQualitySKUID {
		t.Fatalf("expected in-place SKU reuse (%d, %d), got (%d, %d)",
			firstValueSKUID, firstQualitySKUID, lastUpserts[0].ExistingSKUID, lastUpserts[1].ExistingSKUID)
	}
	if lastUpserts[1].PriceAmount.StringFixed(2) != "5.70" {
		t.Fatalf("expected Quality tier dynamic repricing to 5.70, got %s", lastUpserts[1].PriceAmount.StringFixed(2))
	}
	if lastUpserts[0].SpecValuesJSON[constants.LocaleZhCN] != "高性价比" || lastUpserts[1].SpecValuesJSON[constants.LocaleZhCN] != "高质量" {
		t.Fatalf("expected country-free tier labels, got %+v / %+v", lastUpserts[0].SpecValuesJSON, lastUpserts[1].SpecValuesJSON)
	}
	savedBinding, err := bindingStore.GetProductBinding(5)
	if err != nil || savedBinding == nil || savedBinding.SwitchCountryThreshold != 2 {
		t.Fatalf("expected default SwitchCountryThreshold=2 on dynamic_tiers binding, got %+v err=%v", savedBinding, err)
	}
	skuBindings, _ := bindingStore.ListSKUBindingsByProduct(5)
	foundBackup := false
	for _, sb := range skuBindings {
		if sb.TierKey == constants.SMSTierKeyValue && len(ParseBackupCountries(sb.BackupCountriesJSON)) > 0 {
			foundBackup = true
		}
	}
	if !foundBackup {
		t.Fatalf("expected persisted BackupCountriesJSON on Value tier SKUBinding, got %+v", skuBindings)
	}
}
