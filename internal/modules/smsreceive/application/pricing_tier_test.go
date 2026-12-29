package application

import (
	"testing"

	"github.com/dujiao-next/internal/constants"
	smsreceivedomain "github.com/dujiao-next/internal/modules/smsreceive/domain"
	"github.com/dujiao-next/internal/shared/money"

	"github.com/shopspring/decimal"
)

func TestCalculatePriceBreakdownMarkupMarginAndFloor(t *testing.T) {
	t.Run("markup_drives_price_above_margin_floor", func(t *testing.T) {
		// 泰国 $0.2275 × 7.2 = ¥1.638；按 200% 加价（3x）= ¥4.914 -> ceil_tenth = ¥5.00
		// 50% 毛利底线价为 ¥3.276，实际以用户设置的加价比例 200% 为主导。
		bd := CalculatePriceBreakdown(decimal.RequireFromString("0.2275"), PricingPolicy{
			ExchangeRate:     decimal.RequireFromString("7.2"),
			MarkupPercent:    decimal.RequireFromString("200"),
			MinMarginPercent: decimal.RequireFromString("50"),
			MinSellPrice:     decimal.RequireFromString("2.90"),
			RoundingMode:     "ceil_tenth",
		})
		if bd.LocalCost.StringFixed(2) != "1.64" {
			t.Fatalf("unexpected local cost: %s", bd.LocalCost.StringFixed(2))
		}
		if bd.SellPrice.StringFixed(2) != "5.00" {
			t.Fatalf("expected markup-driven sell price 5.00, got %s", bd.SellPrice.StringFixed(2))
		}
		// maxUpstreamPrice = floor_4(5.00 * 0.5 / 7.2) = 0.3472
		if bd.MaxUpstreamPrice.StringFixed(4) != "0.3472" {
			t.Fatalf("expected max upstream price 0.3472, got %s", bd.MaxUpstreamPrice.StringFixed(4))
		}
	})

	t.Run("higher_markup_300_percent_scales_sell_price", func(t *testing.T) {
		// 泰国 $0.2275 × 7.2 = ¥1.638；按 300% 加价（4x）= ¥6.552 -> ceil_tenth = ¥6.60
		bd := CalculatePriceBreakdown(decimal.RequireFromString("0.2275"), PricingPolicy{
			ExchangeRate:     decimal.RequireFromString("7.2"),
			MarkupPercent:    decimal.RequireFromString("300"),
			MinMarginPercent: decimal.RequireFromString("50"),
			MinSellPrice:     decimal.RequireFromString("2.90"),
			RoundingMode:     "ceil_tenth",
		})
		if bd.SellPrice.StringFixed(2) != "6.60" {
			t.Fatalf("expected 300%% markup sell price 6.60, got %s", bd.SellPrice.StringFixed(2))
		}
	})

	t.Run("floor_price_protects_cheap_country", func(t *testing.T) {
		// 秘鲁 $0.13 × 7.2 = ¥0.936；按 200% 加价 = ¥2.808 < 地板价 ¥2.90 -> 最终 ¥2.90
		bd := CalculatePriceBreakdown(decimal.RequireFromString("0.13"), PricingPolicy{
			ExchangeRate:     decimal.RequireFromString("7.2"),
			MarkupPercent:    decimal.RequireFromString("200"),
			MinMarginPercent: decimal.RequireFromString("50"),
			MinSellPrice:     decimal.RequireFromString("2.90"),
			RoundingMode:     "ceil_tenth",
		})
		if bd.SellPrice.StringFixed(2) != "2.90" {
			t.Fatalf("expected floor sell price 2.90, got %s", bd.SellPrice.StringFixed(2))
		}
		// maxUpstreamPrice = floor_4(2.90 * 0.5 / 7.2) = 0.2013
		if bd.MaxUpstreamPrice.StringFixed(4) != "0.2013" {
			t.Fatalf("expected max upstream price 0.2013, got %s", bd.MaxUpstreamPrice.StringFixed(4))
		}
	})

	t.Run("margin_floor_protects_low_markup_config", func(t *testing.T) {
		// 若加价仅设 50%（1.5x），泰国成本 ¥1.638 -> 加价价 ¥2.457，低于 50% 毛利底线价 ¥3.276 -> 取 ¥3.30
		bd := CalculatePriceBreakdown(decimal.RequireFromString("0.2275"), PricingPolicy{
			ExchangeRate:     decimal.RequireFromString("7.2"),
			MarkupPercent:    decimal.RequireFromString("50"),
			MinMarginPercent: decimal.RequireFromString("50"),
			MinSellPrice:     decimal.RequireFromString("2.90"),
			RoundingMode:     "ceil_tenth",
		})
		if bd.SellPrice.StringFixed(2) != "3.30" {
			t.Fatalf("expected margin floor sell price 3.30, got %s", bd.SellPrice.StringFixed(2))
		}
	})

	t.Run("product_binding_markup_override_takes_precedence", func(t *testing.T) {
		override := decimal.RequireFromString("250")
		provider := &smsreceivedomain.Provider{
			ExchangeRate:       decimal.RequireFromString("7.2"),
			PriceMarkupPercent: decimal.RequireFromString("200"),
			PriceRoundingMode:  "ceil_tenth",
		}
		binding := &smsreceivedomain.ProductBinding{
			PriceMarkupPercent: &override,
			MinSellPrice:       money.FromDecimal(decimal.RequireFromString("2.90")),
			MinMarginPercent:   decimal.RequireFromString("50"),
		}
		policy := ResolvePricingPolicy(provider, binding)
		if !policy.MarkupPercent.Equal(override) {
			t.Fatalf("expected binding override 250, got %s", policy.MarkupPercent.String())
		}
		// 留空时继承渠道加价比例
		binding.PriceMarkupPercent = nil
		inherited := ResolvePricingPolicy(provider, binding)
		if !inherited.MarkupPercent.Equal(decimal.RequireFromString("200")) {
			t.Fatalf("expected inherited provider markup 200, got %s", inherited.MarkupPercent.String())
		}
	})
}

func TestResolveEffectiveMaxPrice(t *testing.T) {
	capSKU := decimal.RequireFromString("0.2013")
	if got := ResolveEffectiveMaxPrice("", capSKU); got != "0.2013" {
		t.Fatalf("expected 0.2013, got %q", got)
	}
	if got := ResolveEffectiveMaxPrice("0.35", capSKU); got != "0.2013" {
		t.Fatalf("expected tighter cap 0.2013, got %q", got)
	}
	if got := ResolveEffectiveMaxPrice("0.18", capSKU); got != "0.18" {
		t.Fatalf("expected tighter binding cap 0.18, got %q", got)
	}
	if got := ResolveEffectiveMaxPrice("2.00", decimal.Zero); got != "2.00" {
		t.Fatalf("expected preserved binding format 2.00, got %q", got)
	}
	if got := ResolveEffectiveMaxPrice("", decimal.Zero); got != "" {
		t.Fatalf("expected empty cap, got %q", got)
	}
}

func TestSelectDynamicTiersHeroSMSSnapshot(t *testing.T) {
	candidates := []TierCandidate{
		{CountryCode: "65", CountryName: "Peru", CountryNameZH: "秘鲁", UpstreamPrice: decimal.RequireFromString("0.13"), UpstreamStock: 8141, DeliverabilityRate: 45.56, HasDeliverability: true},
		{CountryCode: "54", CountryName: "Mexico", CountryNameZH: "墨西哥", UpstreamPrice: decimal.RequireFromString("0.13"), UpstreamStock: 138144, DeliverabilityRate: 40.05, HasDeliverability: true},
		{CountryCode: "52", CountryName: "Thailand", CountryNameZH: "泰国", UpstreamPrice: decimal.RequireFromString("0.2275"), UpstreamStock: 71356, DeliverabilityRate: 54.25, HasDeliverability: true},
		{CountryCode: "15", CountryName: "Poland", CountryNameZH: "波兰", UpstreamPrice: decimal.RequireFromString("0.13"), UpstreamStock: 44607, DeliverabilityRate: 27.57, HasDeliverability: true},
		{CountryCode: "172", CountryName: "Denmark", CountryNameZH: "丹麦", UpstreamPrice: decimal.RequireFromString("0.1625"), UpstreamStock: 1718, DeliverabilityRate: 29.26, HasDeliverability: true},
		{CountryCode: "4", CountryName: "Philippines", CountryNameZH: "菲律宾", UpstreamPrice: decimal.RequireFromString("0.12"), UpstreamStock: 90000, DeliverabilityRate: 12.0, HasDeliverability: true}, // 低于 20% 成功率过滤
		{CountryCode: "99", CountryName: "TinyPool", CountryNameZH: "小库存国", UpstreamPrice: decimal.RequireFromString("0.10"), UpstreamStock: 80, DeliverabilityRate: 90.0, HasDeliverability: true},     // 低于 500 库存过滤
	}

	tiers := SelectDynamicTiers(candidates, DynamicTierConfig{
		MinSuccessRate: 20,
		MinStock:       500,
	}, nil)

	if len(tiers) != 2 {
		t.Fatalf("expected 2 tiers, got %d", len(tiers))
	}
	if tiers[0].TierKey != constants.SMSTierKeyValue || tiers[0].Candidate.CountryCode != "65" {
		t.Fatalf("expected Value tier = Peru(65), got %+v", tiers[0])
	}
	if tiers[1].TierKey != constants.SMSTierKeyQuality || tiers[1].Candidate.CountryCode != "52" {
		t.Fatalf("expected Quality tier = Thailand(52), got %+v", tiers[1])
	}
	if tiers[0].SortOrder <= tiers[1].SortOrder {
		t.Fatalf("expected Value tier sort_order (%d) > Quality tier sort_order (%d)", tiers[0].SortOrder, tiers[1].SortOrder)
	}
}

func TestSelectDynamicTiersHysteresis(t *testing.T) {
	// 墨西哥当前是高性价比档位，秘鲁综合分只略高于墨西哥（< 20% 优势），应防抖保持墨西哥不变
	candidates := []TierCandidate{
		{CountryCode: "65", CountryName: "Peru", CountryNameZH: "秘鲁", UpstreamPrice: decimal.RequireFromString("0.13"), UpstreamStock: 8141, DeliverabilityRate: 45.56, HasDeliverability: true},
		{CountryCode: "54", CountryName: "Mexico", CountryNameZH: "墨西哥", UpstreamPrice: decimal.RequireFromString("0.13"), UpstreamStock: 138144, DeliverabilityRate: 40.05, HasDeliverability: true},
		{CountryCode: "52", CountryName: "Thailand", CountryNameZH: "泰国", UpstreamPrice: decimal.RequireFromString("0.2275"), UpstreamStock: 71356, DeliverabilityRate: 54.25, HasDeliverability: true},
	}

	held := SelectDynamicTiers(candidates, DynamicTierConfig{MinSuccessRate: 20, MinStock: 500}, map[string]string{
		constants.SMSTierKeyValue:   "54",
		constants.SMSTierKeyQuality: "52",
	})
	if len(held) != 2 || held[0].Candidate.CountryCode != "54" || held[1].Candidate.CountryCode != "52" {
		t.Fatalf("expected hysteresis to keep Mexico(54) and Thailand(52), got %+v", held)
	}

	// 当墨西哥库存跌破退出线（< 200）时，立即切换至秘鲁(65)
	candidates[1].UpstreamStock = 120
	switched := SelectDynamicTiers(candidates, DynamicTierConfig{MinSuccessRate: 20, MinStock: 500}, map[string]string{
		constants.SMSTierKeyValue:   "54",
		constants.SMSTierKeyQuality: "52",
	})
	if len(switched) != 2 || switched[0].Candidate.CountryCode != "65" {
		t.Fatalf("expected exit-stock breach to switch Value tier to Peru(65), got %+v", switched)
	}
}

func TestSelectDynamicTiersFallbackWithoutDeliverability(t *testing.T) {
	candidates := []TierCandidate{
		{CountryCode: "6", CountryName: "Indonesia", CountryNameZH: "印度尼西亚", UpstreamPrice: decimal.RequireFromString("0.10"), UpstreamStock: 1200},
		{CountryCode: "4", CountryName: "Philippines", CountryNameZH: "菲律宾", UpstreamPrice: decimal.RequireFromString("0.15"), UpstreamStock: 25000},
		{CountryCode: "16", CountryName: "United Kingdom", CountryNameZH: "英国", UpstreamPrice: decimal.RequireFromString("0.30"), UpstreamStock: 8000},
	}
	tiers := SelectDynamicTiers(candidates, DynamicTierConfig{MinSuccessRate: 20, MinStock: 500}, nil)
	if len(tiers) != 2 {
		t.Fatalf("expected 2 fallback tiers, got %d", len(tiers))
	}
	if tiers[0].Candidate.CountryCode != "6" {
		t.Fatalf("expected cheapest in-stock country 6 for Value tier, got %s", tiers[0].Candidate.CountryCode)
	}
	if tiers[1].Candidate.CountryCode != "4" {
		t.Fatalf("expected highest-stock distinct country 4 for Quality tier, got %s", tiers[1].Candidate.CountryCode)
	}
}

func TestBuildTierSpecValuesOmitsCountryName(t *testing.T) {
	valSpec := BuildTierSpecValues(constants.SMSTierKeyValue)
	if valSpec[constants.LocaleZhCN] != "高性价比" || valSpec[constants.LocaleZhTW] != "高性價比" || valSpec[constants.LocaleEnUS] != "Best Value" {
		t.Fatalf("unexpected value tier spec: %+v", valSpec)
	}
	qualSpec := BuildTierSpecValues(constants.SMSTierKeyQuality)
	if qualSpec[constants.LocaleZhCN] != "高质量" || qualSpec[constants.LocaleZhTW] != "高品質" || qualSpec[constants.LocaleEnUS] != "Top Quality" {
		t.Fatalf("unexpected quality tier spec: %+v", qualSpec)
	}
}

func TestBuildTierBackupCountriesRespectsMaxUpstreamPrice(t *testing.T) {
	candidates := []TierCandidate{
		{CountryCode: "65", CountryName: "Peru", CountryNameZH: "秘鲁", UpstreamPrice: decimal.RequireFromString("0.13"), UpstreamStock: 8000, DeliverabilityRate: 45.6, HasDeliverability: true},
		{CountryCode: "54", CountryName: "Mexico", CountryNameZH: "墨西哥", UpstreamPrice: decimal.RequireFromString("0.13"), UpstreamStock: 100000, DeliverabilityRate: 40.0, HasDeliverability: true},
		{CountryCode: "52", CountryName: "Thailand", CountryNameZH: "泰国", UpstreamPrice: decimal.RequireFromString("0.2275"), UpstreamStock: 13000, DeliverabilityRate: 55.1, HasDeliverability: true},
		{CountryCode: "187", CountryName: "USA", CountryNameZH: "美国", UpstreamPrice: decimal.RequireFromString("0.85"), UpstreamStock: 50000, DeliverabilityRate: 70.0, HasDeliverability: true},
	}

	// 高性价比毛利上限 $0.2013：排除主国秘鲁(65)，排除超上限的泰国($0.2275)与美国($0.85)，仅保留墨西哥(54)
	backups := BuildTierBackupCountries(constants.SMSTierKeyValue, "65", candidates, DynamicTierConfig{MinSuccessRate: 20, MinStock: 500}, decimal.RequireFromString("0.2013"), 5)
	if len(backups) != 1 || backups[0].CountryCode != "54" {
		t.Fatalf("expected only Mexico(54) within $0.2013 cap, got %+v", backups)
	}

	// 放宽上限到 $0.2638（300%加价 ¥3.80）：墨西哥(54) 与 泰国(52) 均符合，美国($0.85) 仍被硬过滤
	backups300 := BuildTierBackupCountries(constants.SMSTierKeyValue, "65", candidates, DynamicTierConfig{MinSuccessRate: 20, MinStock: 500}, decimal.RequireFromString("0.2638"), 5)
	if len(backups300) != 2 {
		t.Fatalf("expected 2 backups within $0.2638 cap, got %+v", backups300)
	}
	for _, b := range backups300 {
		if b.CountryCode == "187" || b.CountryCode == "65" {
			t.Fatalf("unexpected country in backup pool: %+v", b)
		}
	}
}

func TestPlanSwitchCountriesThresholdRotation(t *testing.T) {
	peru := BackupCountryCandidate{CountryCode: "65", CountryName: "Peru", CountryNameZH: "秘鲁"}
	backups := []BackupCountryCandidate{
		{CountryCode: "54", CountryName: "Mexico", CountryNameZH: "墨西哥"},
		{CountryCode: "52", CountryName: "Thailand", CountryNameZH: "泰国"},
		{CountryCode: "15", CountryName: "Poland", CountryNameZH: "波兰"},
	}

	// 仅尝试 1 次秘鲁 < 阈值 2：优先留在秘鲁，备用池排后供无号时兜底
	plan1 := PlanSwitchCountries(peru, backups, []string{"65"}, 2)
	if len(plan1) != 4 || plan1[0].CountryCode != "65" || plan1[1].CountryCode != "54" {
		t.Fatalf("expected Peru first before threshold, got %+v", plan1)
	}

	// 连续尝试 2 次秘鲁 >= 阈值 2：立即切换至备用池 #1 墨西哥(54)
	plan2 := PlanSwitchCountries(peru, backups, []string{"65", "65"}, 2)
	if len(plan2) != 4 || plan2[0].CountryCode != "54" || plan2[3].CountryCode != "65" {
		t.Fatalf("expected Mexico first at threshold 2, got %+v", plan2)
	}

	// 墨西哥也连续尝试 2 次后：自动轮转至尝试次数为 0 的泰国(52)
	mexico := backups[0]
	plan3 := PlanSwitchCountries(mexico, []BackupCountryCandidate{peru, backups[1], backups[2]}, []string{"65", "65", "54", "54"}, 2)
	if plan3[0].CountryCode != "52" {
		t.Fatalf("expected Thailand(52) next with 0 attempts, got %+v", plan3)
	}

	// threshold = 0 禁用自动切国
	planDisabled := PlanSwitchCountries(peru, backups, []string{"65", "65"}, 0)
	if len(planDisabled) != 1 || planDisabled[0].CountryCode != "65" {
		t.Fatalf("expected disabled failover to stay on Peru only, got %+v", planDisabled)
	}
}
