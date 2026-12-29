package application

import (
	"strings"

	smsreceivedomain "github.com/dujiao-next/internal/modules/smsreceive/domain"

	"github.com/shopspring/decimal"
)

var (
	decOne       = decimal.NewFromInt(1)
	decHundred   = decimal.NewFromInt(100)
	decPointOne  = decimal.NewFromFloat(0.1)
	decMaxMargin = decimal.NewFromInt(95)
)

// PricingPolicy 定义通用的接码售价计算与毛利底线保护策略：
//  1. 优先按配置的加价比例（MarkupPercent）定价：markupPrice = rawCost * (1 + markupPercent / 100)；
//  2. 毛利率底线（MinMarginPercent）作为安全下限：marginFloorPrice = rawCost / (1 - minMarginPercent / 100)；
//  3. 地板价（MinSellPrice）兜底最低售价：sellPrice = round(max(markupPrice, marginFloorPrice, minSellPrice))；
//  4. 取号/换号时按最终售价反推上游采购价上限：maxUpstreamPrice = floor_4(sellPrice * (1 - minMarginPercent / 100) / exchangeRate)，
//     防止两次同步之间上游涨价跌破毛利底线。
type PricingPolicy struct {
	ExchangeRate     decimal.Decimal
	MarkupPercent    decimal.Decimal
	MinMarginPercent decimal.Decimal
	MinSellPrice     decimal.Decimal
	RoundingMode     string
}

// PriceBreakdown 表示单次定价计算的完整拆解结果。
type PriceBreakdown struct {
	LocalCost        decimal.Decimal // 换算本地成本（2 位小数）
	MarkupPrice      decimal.Decimal // 按加价比例算出的理论售价（未取整）
	MarginFloorPrice decimal.Decimal // 按毛利率底线算出的保底售价（未取整）
	SellPrice        decimal.Decimal // 最终取整后的本地售价（2 位小数）
	MaxUpstreamPrice decimal.Decimal // 取号/换号阶段传给上游的最高采购价保护上限（4 位小数，0 表示不限）
	GrossMarginRate  decimal.Decimal // 实际预计毛利率百分比（0~100）
}

// ResolvePricingPolicy 从渠道配置与商品绑定配置组装有效定价策略。
// 若商品绑定配置了商品级加价比例，优先使用商品级配置；否则继承渠道配置的加价比例。
func ResolvePricingPolicy(provider *smsreceivedomain.Provider, binding *smsreceivedomain.ProductBinding) PricingPolicy {
	policy := PricingPolicy{
		ExchangeRate: decOne,
		RoundingMode: "none",
	}
	if provider != nil {
		if provider.ExchangeRate.GreaterThan(decimal.Zero) {
			policy.ExchangeRate = provider.ExchangeRate
		}
		if !provider.PriceMarkupPercent.IsNegative() {
			policy.MarkupPercent = provider.PriceMarkupPercent
		}
		policy.RoundingMode = provider.PriceRoundingMode
	}
	if binding != nil {
		if binding.PriceMarkupPercent != nil && !binding.PriceMarkupPercent.IsNegative() {
			policy.MarkupPercent = *binding.PriceMarkupPercent
		}
		if binding.MinSellPrice.Decimal.GreaterThan(decimal.Zero) {
			policy.MinSellPrice = binding.MinSellPrice.Decimal
		}
		if binding.MinMarginPercent.GreaterThan(decimal.Zero) {
			policy.MinMarginPercent = binding.MinMarginPercent
		}
	}
	return normalizePricingPolicy(policy)
}

func normalizePricingPolicy(policy PricingPolicy) PricingPolicy {
	if policy.ExchangeRate.LessThanOrEqual(decimal.Zero) {
		policy.ExchangeRate = decOne
	}
	if policy.MarkupPercent.IsNegative() {
		policy.MarkupPercent = decimal.Zero
	}
	if policy.MinMarginPercent.IsNegative() {
		policy.MinMarginPercent = decimal.Zero
	}
	if policy.MinMarginPercent.GreaterThan(decMaxMargin) {
		policy.MinMarginPercent = decMaxMargin
	}
	if policy.MinSellPrice.IsNegative() {
		policy.MinSellPrice = decimal.Zero
	}
	return policy
}

// CalculatePriceBreakdown 按通用定价策略计算本地成本、加价售价、保底售价、最终售价与上游采购价保护上限。
func CalculatePriceBreakdown(upstreamPrice decimal.Decimal, policy PricingPolicy) PriceBreakdown {
	p := normalizePricingPolicy(policy)
	if upstreamPrice.IsNegative() {
		upstreamPrice = decimal.Zero
	}
	rawCost := upstreamPrice.Mul(p.ExchangeRate)
	if rawCost.IsNegative() {
		rawCost = decimal.Zero
	}
	localCost := rawCost.Round(2)

	// 1. 按加价百分比计算目标售价（核心定价驱动）
	markupPrice := rawCost
	if !p.MarkupPercent.IsZero() {
		multiplier := decOne.Add(p.MarkupPercent.Div(decHundred))
		markupPrice = rawCost.Mul(multiplier)
	}

	// 2. 按毛利率下限计算安全底价
	marginFloorPrice := decimal.Zero
	if p.MinMarginPercent.GreaterThan(decimal.Zero) && rawCost.GreaterThan(decimal.Zero) {
		costRatio := decOne.Sub(p.MinMarginPercent.Div(decHundred))
		if costRatio.GreaterThan(decimal.Zero) {
			marginFloorPrice = rawCost.Div(costRatio)
		}
	}

	// 3. 取 max(加价售价, 毛利底价, 地板价) 并按取整规则收口
	target := markupPrice
	if marginFloorPrice.GreaterThan(target) {
		target = marginFloorPrice
	}
	if p.MinSellPrice.GreaterThan(target) {
		target = p.MinSellPrice
	}
	sellPrice := applyPriceRounding(target, p.RoundingMode)

	// 4. 反推上游采购价保护上限（4 位小数向下取整，保证绝不跌破毛利率底线）
	maxUpstreamPrice := CalculateMaxUpstreamPrice(sellPrice, p.ExchangeRate, p.MinMarginPercent)

	grossMarginRate := decimal.Zero
	if sellPrice.GreaterThan(decimal.Zero) {
		grossMarginRate = sellPrice.Sub(rawCost).Div(sellPrice).Mul(decHundred).Round(2)
	}

	return PriceBreakdown{
		LocalCost:        localCost,
		MarkupPrice:      markupPrice,
		MarginFloorPrice: marginFloorPrice,
		SellPrice:        sellPrice,
		MaxUpstreamPrice: maxUpstreamPrice,
		GrossMarginRate:  grossMarginRate,
	}
}

// CalculateMaxUpstreamPrice 根据最终本地售价、汇率与最低毛利率反推允许的上游最高采购价（向下取整到 4 位小数）。
func CalculateMaxUpstreamPrice(localSellPrice, exchangeRate, minMarginPercent decimal.Decimal) decimal.Decimal {
	if localSellPrice.LessThanOrEqual(decimal.Zero) || minMarginPercent.LessThanOrEqual(decimal.Zero) {
		return decimal.Zero
	}
	if exchangeRate.LessThanOrEqual(decimal.Zero) {
		exchangeRate = decOne
	}
	if minMarginPercent.GreaterThan(decMaxMargin) {
		minMarginPercent = decMaxMargin
	}
	costRatio := decOne.Sub(minMarginPercent.Div(decHundred))
	maxLocalCost := localSellPrice.Mul(costRatio)
	maxUpstream := maxLocalCost.Div(exchangeRate)
	if maxUpstream.LessThanOrEqual(decimal.Zero) {
		return decimal.Zero
	}
	return maxUpstream.Truncate(4)
}

// ResolveEffectiveMaxPrice 合并商品绑定配置的全局 MaxPrice 与 SKU 毛利保护上限 MaxUpstreamPrice，
// 两者均有效时取更严格（更小）的上限，确保取号和换号阶段都不突破毛利底线。
func ResolveEffectiveMaxPrice(bindingMaxPrice string, skuMaxUpstream decimal.Decimal) string {
	rawBinding := strings.TrimSpace(bindingMaxPrice)
	var bindingDec decimal.Decimal
	hasBinding := false
	if rawBinding != "" {
		if parsed, err := decimal.NewFromString(rawBinding); err == nil && parsed.GreaterThan(decimal.Zero) {
			bindingDec = parsed
			hasBinding = true
		}
	}
	hasSKU := skuMaxUpstream.GreaterThan(decimal.Zero)

	switch {
	case hasBinding && hasSKU:
		if skuMaxUpstream.LessThan(bindingDec) {
			return skuMaxUpstream.Truncate(4).String()
		}
		return rawBinding
	case hasSKU:
		return skuMaxUpstream.Truncate(4).String()
	case hasBinding:
		return rawBinding
	default:
		return ""
	}
}

func applyPriceRounding(amount decimal.Decimal, roundingMode string) decimal.Decimal {
	if amount.IsNegative() {
		return decimal.Zero
	}
	switch roundingMode {
	case "ceil_int":
		if amount.Equal(amount.Floor()) {
			return amount.Round(2)
		}
		return amount.Ceil().Round(2)
	case "ceil_tenth":
		scaled := amount.Div(decPointOne)
		if scaled.Equal(scaled.Floor()) {
			return amount.Round(2)
		}
		return scaled.Ceil().Mul(decPointOne).Round(2)
	default:
		return amount.Round(2)
	}
}

// calculateLocalCost 上游价格 × 汇率 = 本地成本价。
func calculateLocalCost(upstreamPrice, exchangeRate decimal.Decimal) decimal.Decimal {
	if exchangeRate.LessThanOrEqual(decimal.Zero) {
		exchangeRate = decOne
	}
	cost := upstreamPrice.Mul(exchangeRate)
	if cost.IsNegative() {
		return decimal.Zero
	}
	return cost.Round(2)
}

// calculateLocalSellPrice 先按汇率换算，再叠加加价百分比与取整规则得到本地售价。
func calculateLocalSellPrice(upstreamPrice, exchangeRate, markupPercent decimal.Decimal, roundingMode string) decimal.Decimal {
	return CalculatePriceBreakdown(upstreamPrice, PricingPolicy{
		ExchangeRate:  exchangeRate,
		MarkupPercent: markupPercent,
		RoundingMode:  roundingMode,
	}).SellPrice
}
