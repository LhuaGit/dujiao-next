package application

import "github.com/shopspring/decimal"

var (
	decHundred  = decimal.NewFromInt(100)
	decPointOne = decimal.NewFromFloat(0.1)
)

// calculateLocalCost 上游价格 × 汇率 = 本地成本价。
func calculateLocalCost(upstreamPrice, exchangeRate decimal.Decimal) decimal.Decimal {
	if exchangeRate.LessThanOrEqual(decimal.Zero) {
		exchangeRate = decimal.NewFromInt(1)
	}
	cost := upstreamPrice.Mul(exchangeRate)
	if cost.IsNegative() {
		return decimal.Zero
	}
	return cost.Round(2)
}

// calculateLocalSellPrice 先按汇率换算，再叠加加价百分比与取整规则得到本地售价。
func calculateLocalSellPrice(upstreamPrice, exchangeRate, markupPercent decimal.Decimal, roundingMode string) decimal.Decimal {
	if exchangeRate.LessThanOrEqual(decimal.Zero) {
		exchangeRate = decimal.NewFromInt(1)
	}
	converted := upstreamPrice.Mul(exchangeRate)
	if converted.IsNegative() {
		return decimal.Zero
	}
	result := converted
	if !markupPercent.IsZero() {
		multiplier := decimal.NewFromInt(1).Add(markupPercent.Div(decHundred))
		result = converted.Mul(multiplier)
	}
	if result.IsNegative() {
		return decimal.Zero
	}
	switch roundingMode {
	case "ceil_int":
		if result.Equal(result.Floor()) {
			return result.Round(2)
		}
		return result.Ceil().Round(2)
	case "ceil_tenth":
		scaled := result.Div(decPointOne)
		if scaled.Equal(scaled.Floor()) {
			return result.Round(2)
		}
		return scaled.Ceil().Mul(decPointOne).Round(2)
	default:
		return result.Round(2)
	}
}
