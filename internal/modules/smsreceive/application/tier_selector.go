package application

import (
	"encoding/json"
	"math"
	"sort"
	"strings"

	"github.com/dujiao-next/internal/constants"
	"github.com/dujiao-next/internal/shared/jsonmap"

	"github.com/shopspring/decimal"
)

const (
	defaultDynamicMinSuccessRate      = 20.0
	defaultDynamicMinStock            = 500
	defaultDynamicSyncIntervalMinutes = 30
	defaultDynamicMinSellPrice        = 2.90
	defaultDynamicMinMarginPercent    = 50.0
	defaultSwitchCountryThreshold     = 2
	defaultMaxBackupCountries         = 5

	defaultQualityPriceCeilingRatio   = 3.0
	defaultQualityPriceCeilingAbs     = 0.60
	defaultScoreSwitchAdvantage       = 1.20 // 新候选综合分需高出当前持有国家至少 20% 才触发切换（防抖）
	defaultQualityRateSwitchAdvantage = 5.0  // 高质量档位新候选成功率需高出至少 5 个百分点才触发切换（防抖）

	tierSortOrderValue   = 200
	tierSortOrderQuality = 100
)

// TierCandidate 表示参与动态选品排序的单个上游国家候选。
type TierCandidate struct {
	CountryCode        string
	CountryName        string
	CountryNameZH      string
	UpstreamPrice      decimal.Decimal
	UpstreamStock      int
	DeliverabilityRate float64 // 0~100 百分比
	HasDeliverability  bool
	ProviderIDs        string
}

// DynamicTierConfig 定义通用两档动态选品算法参数。
// 适用于任意接码上游渠道和任意业务服务码（如 OpenAI、Telegram、Google 等）。
type DynamicTierConfig struct {
	MinSuccessRate             float64 // 准入最低成功率（%），默认 20
	MinStock                   int     // 准入最低库存，默认 500
	QualityMinSuccessRate      float64 // 高质量档位优先成功率门槛（%），默认 max(MinSuccessRate*2, 40)
	QualityPriceCeilingRatio   float64 // 高质量档位相对高性价比档位的价格倍数软上限，默认 3.0
	QualityPriceCeilingAbs     float64 // 高质量档位绝对价格软上限（上游币种），默认 0.60
	ScoreSwitchAdvantage       float64 // 高性价比档位防抖切换阈值倍数，默认 1.20
	QualityRateSwitchAdvantage float64 // 高质量档位防抖切换阈值（百分点），默认 5.0
}

// SelectedTier 表示选品算法输出的一个目标档位。
type SelectedTier struct {
	TierKey    string
	Candidate  TierCandidate
	ValueScore float64
	SortOrder  int
}

func normalizeDynamicTierConfig(cfg DynamicTierConfig) DynamicTierConfig {
	if cfg.MinSuccessRate <= 0 {
		cfg.MinSuccessRate = defaultDynamicMinSuccessRate
	}
	if cfg.MinStock <= 0 {
		cfg.MinStock = defaultDynamicMinStock
	}
	if cfg.QualityMinSuccessRate <= 0 {
		cfg.QualityMinSuccessRate = math.Max(cfg.MinSuccessRate*2, 40.0)
	}
	if cfg.QualityPriceCeilingRatio <= 0 {
		cfg.QualityPriceCeilingRatio = defaultQualityPriceCeilingRatio
	}
	if cfg.QualityPriceCeilingAbs <= 0 {
		cfg.QualityPriceCeilingAbs = defaultQualityPriceCeilingAbs
	}
	if cfg.ScoreSwitchAdvantage < 1.0 {
		cfg.ScoreSwitchAdvantage = defaultScoreSwitchAdvantage
	}
	if cfg.QualityRateSwitchAdvantage <= 0 {
		cfg.QualityRateSwitchAdvantage = defaultQualityRateSwitchAdvantage
	}
	return cfg
}

// ComputeValueScore 计算单国家的通用性价比综合得分：
//
//	Score = ((successRate / 100)^1.5 / upstreamPrice) * (1 + 0.1 * clamp(log10(stock / stockRef), 0, 2))
//
// 成功率取 1.5 次幂避免极低价但低成功率的劣质池子霸榜；库存采用对数温和加权，避免单一大池垄断。
func ComputeValueScore(deliverabilityRate float64, upstreamPrice float64, stock int, stockRef int) float64 {
	if deliverabilityRate <= 0 || upstreamPrice <= 0 || stock <= 0 {
		return 0
	}
	if stockRef <= 0 {
		stockRef = defaultDynamicMinStock
	}
	rateRatio := deliverabilityRate / 100.0
	if rateRatio > 1.0 {
		rateRatio = 1.0
	}
	stockBonus := 1.0
	if stock > stockRef {
		logVal := math.Log10(float64(stock) / float64(stockRef))
		if logVal > 2.0 {
			logVal = 2.0
		}
		if logVal > 0 {
			stockBonus = 1.0 + 0.1*logVal
		}
	}
	score := (math.Pow(rateRatio, 1.5) / upstreamPrice) * stockBonus
	return math.Round(score*100) / 100
}

// SelectDynamicTiers 从上游实时国家池中选出最多 2 个面向买家的动态档位：
//   - Tier 1 (`value` / 高性价比): 综合性价比得分最高（成功率^1.5 / 成本 × 库存温和加权）
//   - Tier 2 (`quality` / 高质量): 与 Tier 1 国家不重复，在合理价格区间内成功率最高
//
// 特性：
//   - 防抖滞回（Hysteresis）：当前持有的档位国家只要未跌破退出阈值且未被显著超越，保持原国家原地更新价格与库存；
//   - 渐进降级：当冷门服务满足严格门槛的国家不足 2 个时，自动分档放宽库存与成功率阈值；
//   - 无成功率兼容：若上游不支持成功率统计接口，自动回落到「低价高库存（高性价比）+ 最高库存池（高质量）」。
func SelectDynamicTiers(candidates []TierCandidate, cfg DynamicTierConfig, previousByTier map[string]string) []SelectedTier {
	c := normalizeDynamicTierConfig(cfg)

	type scoredItem struct {
		cand  TierCandidate
		price float64
		score float64
	}

	valid := make([]scoredItem, 0, len(candidates))
	hasDeliverability := false
	for _, raw := range candidates {
		code := strings.TrimSpace(raw.CountryCode)
		if code == "" || raw.UpstreamStock <= 0 || raw.UpstreamPrice.LessThanOrEqual(decimal.Zero) {
			continue
		}
		priceF, _ := raw.UpstreamPrice.Float64()
		if priceF <= 0 {
			continue
		}
		raw.CountryCode = code
		if raw.HasDeliverability && raw.DeliverabilityRate > 0 {
			hasDeliverability = true
		}
		score := 0.0
		if raw.HasDeliverability && raw.DeliverabilityRate > 0 {
			score = ComputeValueScore(raw.DeliverabilityRate, priceF, raw.UpstreamStock, c.MinStock)
		}
		valid = append(valid, scoredItem{
			cand:  raw,
			price: priceF,
			score: score,
		})
	}
	if len(valid) == 0 {
		return nil
	}

	byCode := make(map[string]scoredItem, len(valid))
	for _, item := range valid {
		byCode[item.cand.CountryCode] = item
	}

	exitStock := int(math.Round(float64(c.MinStock) * 0.4))
	if exitStock < 50 {
		exitStock = 50
	}
	exitRate := math.Max(c.MinSuccessRate*0.75, 10.0)

	// 按梯度筛选候选池，保证热门服务严格过滤、冷门服务平滑降级。
	pickPool := func() []scoredItem {
		if hasDeliverability {
			levels := []struct {
				minStock int
				minRate  float64
			}{
				{minStock: c.MinStock, minRate: c.MinSuccessRate},
				{minStock: maxInt(c.MinStock/5, 50), minRate: c.MinSuccessRate * 0.75},
				{minStock: 10, minRate: 0.01},
				{minStock: 1, minRate: 0},
			}
			var bestPartial []scoredItem
			for _, lv := range levels {
				pool := make([]scoredItem, 0, len(valid))
				for _, item := range valid {
					if item.cand.UpstreamStock < lv.minStock {
						continue
					}
					if lv.minRate > 0 && (!item.cand.HasDeliverability || item.cand.DeliverabilityRate < lv.minRate) {
						continue
					}
					pool = append(pool, item)
				}
				if len(pool) >= 2 {
					return pool
				}
				if len(pool) > len(bestPartial) {
					bestPartial = pool
				}
			}
			return bestPartial
		}

		// 无成功率维度：优先从高库存池筛选，不足时回落到全部有库存国家。
		levels := []int{c.MinStock, maxInt(c.MinStock/5, 50), 10, 1}
		var bestPartial []scoredItem
		for _, minS := range levels {
			pool := make([]scoredItem, 0, len(valid))
			for _, item := range valid {
				if item.cand.UpstreamStock >= minS {
					pool = append(pool, item)
				}
			}
			if len(pool) >= 2 {
				return pool
			}
			if len(pool) > len(bestPartial) {
				bestPartial = pool
			}
		}
		return bestPartial
	}

	pool := pickPool()
	if len(pool) == 0 {
		return nil
	}

	// -------- Tier 1: 高性价比 (value) --------
	valueSorted := make([]scoredItem, len(pool))
	copy(valueSorted, pool)
	sort.Slice(valueSorted, func(i, j int) bool {
		if hasDeliverability {
			if valueSorted[i].score != valueSorted[j].score {
				return valueSorted[i].score > valueSorted[j].score
			}
			if valueSorted[i].cand.DeliverabilityRate != valueSorted[j].cand.DeliverabilityRate {
				return valueSorted[i].cand.DeliverabilityRate > valueSorted[j].cand.DeliverabilityRate
			}
		}
		if valueSorted[i].price != valueSorted[j].price {
			return valueSorted[i].price < valueSorted[j].price
		}
		if valueSorted[i].cand.UpstreamStock != valueSorted[j].cand.UpstreamStock {
			return valueSorted[i].cand.UpstreamStock > valueSorted[j].cand.UpstreamStock
		}
		return valueSorted[i].cand.CountryCode < valueSorted[j].cand.CountryCode
	})

	chosenValue := valueSorted[0]
	if prevCode := strings.TrimSpace(previousByTier[constants.SMSTierKeyValue]); prevCode != "" && prevCode != chosenValue.cand.CountryCode {
		if prev, ok := byCode[prevCode]; ok && prev.cand.UpstreamStock >= exitStock {
			if hasDeliverability {
				if prev.cand.HasDeliverability && prev.cand.DeliverabilityRate >= exitRate &&
					chosenValue.score < prev.score*c.ScoreSwitchAdvantage {
					chosenValue = prev
				}
			} else if prev.price <= chosenValue.price*1.15 {
				chosenValue = prev
			}
		}
	}

	results := []SelectedTier{
		{
			TierKey:    constants.SMSTierKeyValue,
			Candidate:  chosenValue.cand,
			ValueScore: chosenValue.score,
			SortOrder:  tierSortOrderValue,
		},
	}

	// -------- Tier 2: 高质量 (quality) --------
	remaining := make([]scoredItem, 0, len(pool))
	for _, item := range pool {
		if item.cand.CountryCode == chosenValue.cand.CountryCode {
			continue
		}
		remaining = append(remaining, item)
	}
	if len(remaining) == 0 {
		// 仅一个国家可用时，回退至所有有效候选池寻找不重复的第二国家
		for _, item := range valid {
			if item.cand.CountryCode != chosenValue.cand.CountryCode {
				remaining = append(remaining, item)
			}
		}
	}
	if len(remaining) == 0 {
		return results
	}

	var chosenQuality scoredItem
	if hasDeliverability {
		priceCeiling := math.Max(chosenValue.price*c.QualityPriceCeilingRatio, c.QualityPriceCeilingAbs)
		qualityPool := make([]scoredItem, 0, len(remaining))
		for _, item := range remaining {
			if item.price <= priceCeiling && item.cand.DeliverabilityRate >= c.QualityMinSuccessRate {
				qualityPool = append(qualityPool, item)
			}
		}
		if len(qualityPool) == 0 {
			for _, item := range remaining {
				if item.price <= priceCeiling {
					qualityPool = append(qualityPool, item)
				}
			}
		}
		if len(qualityPool) == 0 {
			qualityPool = remaining
		}

		sort.Slice(qualityPool, func(i, j int) bool {
			if qualityPool[i].cand.DeliverabilityRate != qualityPool[j].cand.DeliverabilityRate {
				return qualityPool[i].cand.DeliverabilityRate > qualityPool[j].cand.DeliverabilityRate
			}
			if qualityPool[i].price != qualityPool[j].price {
				return qualityPool[i].price < qualityPool[j].price
			}
			if qualityPool[i].cand.UpstreamStock != qualityPool[j].cand.UpstreamStock {
				return qualityPool[i].cand.UpstreamStock > qualityPool[j].cand.UpstreamStock
			}
			return qualityPool[i].cand.CountryCode < qualityPool[j].cand.CountryCode
		})
		chosenQuality = qualityPool[0]

		if prevCode := strings.TrimSpace(previousByTier[constants.SMSTierKeyQuality]); prevCode != "" &&
			prevCode != chosenValue.cand.CountryCode && prevCode != chosenQuality.cand.CountryCode {
			if prev, ok := byCode[prevCode]; ok {
				qualityExitRate := math.Max(exitRate, c.QualityMinSuccessRate*0.75)
				if prev.cand.UpstreamStock >= exitStock &&
					prev.cand.HasDeliverability &&
					prev.cand.DeliverabilityRate >= qualityExitRate &&
					prev.price <= priceCeiling &&
					chosenQuality.cand.DeliverabilityRate < prev.cand.DeliverabilityRate+c.QualityRateSwitchAdvantage {
					chosenQuality = prev
				}
			}
		}
	} else {
		// 无成功率统计时，高质量档位优先选取库存最充裕的独立池（高流动性代理高质量）
		sort.Slice(remaining, func(i, j int) bool {
			if remaining[i].cand.UpstreamStock != remaining[j].cand.UpstreamStock {
				return remaining[i].cand.UpstreamStock > remaining[j].cand.UpstreamStock
			}
			if remaining[i].price != remaining[j].price {
				return remaining[i].price < remaining[j].price
			}
			return remaining[i].cand.CountryCode < remaining[j].cand.CountryCode
		})
		chosenQuality = remaining[0]
		if prevCode := strings.TrimSpace(previousByTier[constants.SMSTierKeyQuality]); prevCode != "" &&
			prevCode != chosenValue.cand.CountryCode && prevCode != chosenQuality.cand.CountryCode {
			if prev, ok := byCode[prevCode]; ok && prev.cand.UpstreamStock >= exitStock &&
				float64(chosenQuality.cand.UpstreamStock) < float64(prev.cand.UpstreamStock)*1.3 {
				chosenQuality = prev
			}
		}
	}

	results = append(results, SelectedTier{
		TierKey:    constants.SMSTierKeyQuality,
		Candidate:  chosenQuality.cand,
		ValueScore: chosenQuality.score,
		SortOrder:  tierSortOrderQuality,
	})
	return results
}

// BackupCountryCandidate 表示单个档位下预排好序且满足毛利上限的备用国家，供重试达到阈值或临时无号时自动故障切换。
type BackupCountryCandidate struct {
	CountryCode        string  `json:"country_code"`
	CountryName        string  `json:"country_name"`
	CountryNameZH      string  `json:"country_name_zh"`
	UpstreamPrice      string  `json:"upstream_price,omitempty"`
	DeliverabilityRate float64 `json:"deliverability_rate,omitempty"`
	ProviderIDs        string  `json:"provider_ids,omitempty"`
}

// BuildTierBackupCountries 为指定档位预计算最多 maxBackups 个备用国家：
// 1. 排除主国家；
// 2. 严格满足 maxUpstreamPrice（确保自动切国后依然不跌破毛利率底线）；
// 3. 优先保留满足退出库存与成功率门槛的活跃池，并按该档位目标排序（value 按性价比分、quality 按成功率）。
func BuildTierBackupCountries(
	tierKey string,
	primaryCountryCode string,
	candidates []TierCandidate,
	cfg DynamicTierConfig,
	maxUpstreamPrice decimal.Decimal,
	maxBackups int,
) []BackupCountryCandidate {
	if maxBackups <= 0 {
		maxBackups = defaultMaxBackupCountries
	}
	c := normalizeDynamicTierConfig(cfg)
	exitStock := maxInt(int(math.Round(float64(c.MinStock)*0.4)), 50)
	exitRate := math.Max(c.MinSuccessRate*0.75, 10.0)
	primary := strings.TrimSpace(primaryCountryCode)

	type ranked struct {
		cand  TierCandidate
		price float64
		score float64
	}

	hasDeliverability := false
	for _, raw := range candidates {
		if raw.HasDeliverability && raw.DeliverabilityRate > 0 {
			hasDeliverability = true
			break
		}
	}

	collect := func(minStock int, minRate float64) []ranked {
		var out []ranked
		for _, raw := range candidates {
			code := strings.TrimSpace(raw.CountryCode)
			if code == "" || code == primary || raw.UpstreamStock < minStock || raw.UpstreamPrice.LessThanOrEqual(decimal.Zero) {
				continue
			}
			// 硬毛利上限保护：任何超过该档位采购价上限的国家绝不进入备用池
			if maxUpstreamPrice.GreaterThan(decimal.Zero) && raw.UpstreamPrice.GreaterThan(maxUpstreamPrice) {
				continue
			}
			if minRate > 0 && (!raw.HasDeliverability || raw.DeliverabilityRate < minRate) {
				continue
			}
			priceF, _ := raw.UpstreamPrice.Float64()
			if priceF <= 0 {
				continue
			}
			raw.CountryCode = code
			score := 0.0
			if raw.HasDeliverability && raw.DeliverabilityRate > 0 {
				score = ComputeValueScore(raw.DeliverabilityRate, priceF, raw.UpstreamStock, c.MinStock)
			}
			out = append(out, ranked{cand: raw, price: priceF, score: score})
		}
		return out
	}

	var pool []ranked
	if hasDeliverability {
		pool = collect(exitStock, exitRate)
		if len(pool) < 2 {
			pool = collect(10, 0.01)
		}
		if len(pool) == 0 {
			pool = collect(1, 0)
		}
	} else {
		pool = collect(exitStock, 0)
		if len(pool) < 2 {
			pool = collect(1, 0)
		}
	}
	if len(pool) == 0 {
		return nil
	}

	sort.Slice(pool, func(i, j int) bool {
		if tierKey == constants.SMSTierKeyQuality && hasDeliverability {
			if pool[i].cand.DeliverabilityRate != pool[j].cand.DeliverabilityRate {
				return pool[i].cand.DeliverabilityRate > pool[j].cand.DeliverabilityRate
			}
			if pool[i].price != pool[j].price {
				return pool[i].price < pool[j].price
			}
		} else if hasDeliverability {
			if pool[i].score != pool[j].score {
				return pool[i].score > pool[j].score
			}
			if pool[i].cand.DeliverabilityRate != pool[j].cand.DeliverabilityRate {
				return pool[i].cand.DeliverabilityRate > pool[j].cand.DeliverabilityRate
			}
		} else if tierKey == constants.SMSTierKeyQuality {
			if pool[i].cand.UpstreamStock != pool[j].cand.UpstreamStock {
				return pool[i].cand.UpstreamStock > pool[j].cand.UpstreamStock
			}
		}
		if pool[i].price != pool[j].price {
			return pool[i].price < pool[j].price
		}
		if pool[i].cand.UpstreamStock != pool[j].cand.UpstreamStock {
			return pool[i].cand.UpstreamStock > pool[j].cand.UpstreamStock
		}
		return pool[i].cand.CountryCode < pool[j].cand.CountryCode
	})

	if len(pool) > maxBackups {
		pool = pool[:maxBackups]
	}
	res := make([]BackupCountryCandidate, 0, len(pool))
	for _, item := range pool {
		res = append(res, BackupCountryCandidate{
			CountryCode:        item.cand.CountryCode,
			CountryName:        item.cand.CountryName,
			CountryNameZH:      item.cand.CountryNameZH,
			UpstreamPrice:      item.cand.UpstreamPrice.String(),
			DeliverabilityRate: item.cand.DeliverabilityRate,
			ProviderIDs:        item.cand.ProviderIDs,
		})
	}
	return res
}

func EncodeBackupCountries(list []BackupCountryCandidate) string {
	if len(list) == 0 {
		return ""
	}
	raw, err := json.Marshal(list)
	if err != nil {
		return ""
	}
	return string(raw)
}

func ParseBackupCountries(raw string) []BackupCountryCandidate {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" || !strings.HasPrefix(trimmed, "[") {
		return nil
	}
	var out []BackupCountryCandidate
	if err := json.Unmarshal([]byte(trimmed), &out); err != nil {
		return nil
	}
	valid := make([]BackupCountryCandidate, 0, len(out))
	for _, item := range out {
		item.CountryCode = strings.TrimSpace(item.CountryCode)
		if item.CountryCode == "" {
			continue
		}
		valid = append(valid, item)
	}
	return valid
}

// PlanSwitchCountries 根据历史尝试流水与同国失败阈值，生成本次换号要依次尝试的国家队列：
//   - threshold <= 0 或无备用池：仅返回当前国家（保持手动选国模式语义）；
//   - 当前国家尾部连续尝试次数 < threshold：优先继续在当前国家换号，若返回无号再无缝兜底备用国家；
//   - 当前国家尾部连续尝试次数 >= threshold：优先切换至历史尝试次数最少的备用高成功率国家，当前国家排在最后兜底。
func PlanSwitchCountries(
	current BackupCountryCandidate,
	backups []BackupCountryCandidate,
	attemptCountryCodes []string,
	threshold int,
) []BackupCountryCandidate {
	current.CountryCode = strings.TrimSpace(current.CountryCode)
	if current.CountryCode == "" {
		return nil
	}
	if threshold <= 0 || len(backups) == 0 {
		return []BackupCountryCandidate{current}
	}

	// 去重构建备用国家列表（不含当前国家）
	seen := map[string]struct{}{current.CountryCode: {}}
	uniqBackups := make([]BackupCountryCandidate, 0, len(backups))
	for _, b := range backups {
		code := strings.TrimSpace(b.CountryCode)
		if code == "" {
			continue
		}
		if _, dup := seen[code]; dup {
			continue
		}
		seen[code] = struct{}{}
		b.CountryCode = code
		uniqBackups = append(uniqBackups, b)
	}
	if len(uniqBackups) == 0 {
		return []BackupCountryCandidate{current}
	}

	attemptsByCountry := make(map[string]int)
	for _, code := range attemptCountryCodes {
		c := strings.TrimSpace(code)
		if c != "" {
			attemptsByCountry[c]++
		}
	}
	consecutiveCurrent := 0
	for i := len(attemptCountryCodes) - 1; i >= 0; i-- {
		if strings.TrimSpace(attemptCountryCodes[i]) == current.CountryCode {
			consecutiveCurrent++
		} else {
			break
		}
	}
	// 若尚未落盘历史流水，至少当前持有一条未出码记录
	if consecutiveCurrent == 0 && len(attemptCountryCodes) == 0 {
		consecutiveCurrent = 1
	}

	// 备用池按「历史尝试次数升序，保持原有质量/性价比排名」稳定排序
	orderedBackups := make([]BackupCountryCandidate, len(uniqBackups))
	copy(orderedBackups, uniqBackups)
	sort.SliceStable(orderedBackups, func(i, j int) bool {
		return attemptsByCountry[orderedBackups[i].CountryCode] < attemptsByCountry[orderedBackups[j].CountryCode]
	})

	plan := make([]BackupCountryCandidate, 0, 1+len(orderedBackups))
	if consecutiveCurrent >= threshold {
		plan = append(plan, orderedBackups...)
		plan = append(plan, current)
	} else {
		plan = append(plan, current)
		plan = append(plan, orderedBackups...)
	}
	return plan
}

// BuildTierSpecValues 生成三语友好的前台档位名称（不直接展示具体国家，内部动态优选与容灾切国）。
func BuildTierSpecValues(tierKey string) jsonmap.JSON {
	switch tierKey {
	case constants.SMSTierKeyQuality:
		return jsonmap.JSON{
			constants.LocaleZhCN: "高质量",
			constants.LocaleZhTW: "高品質",
			constants.LocaleEnUS: "Top Quality",
		}
	default:
		return jsonmap.JSON{
			constants.LocaleZhCN: "高性价比",
			constants.LocaleZhTW: "高性價比",
			constants.LocaleEnUS: "Best Value",
		}
	}
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}

var countryZhTWMap = map[string]string{
	"秘鲁":    "秘魯",
	"泰国":    "泰國",
	"波兰":    "波蘭",
	"菲律宾":   "菲律賓",
	"印度尼西亚": "印度尼西亞",
	"马来西亚":  "馬來西亞",
	"英国":    "英國",
	"美国":    "美國",
	"法国":    "法國",
	"德国":    "德國",
	"荷兰":    "荷蘭",
	"丹麦":    "丹麥",
	"瑞典":    "瑞典",
	"澳大利亚":  "澳洲",
	"韩国":    "韓國",
	"台湾":    "台灣",
	"乌克兰":   "烏克蘭",
	"哥伦比亚":  "哥倫比亞",
	"肯尼亚":   "肯亞",
	"尼日利亚":  "奈及利亞",
	"意大利":   "義大利",
	"爱尔兰":   "愛爾蘭",
	"罗马尼亚":  "羅馬尼亞",
	"希腊":    "希臘",
	"芬兰":    "芬蘭",
	"奥地利":   "奧地利",
	"比利时":   "比利時",
	"沙特阿拉伯": "沙烏地阿拉伯",
	"阿联酋":   "阿聯酋",
	"哈萨克斯坦": "哈薩克",
	"柬埔寨":   "柬埔寨",
	"孟加拉国":  "孟加拉國",
	"巴基斯坦":  "巴基斯坦",
	"塞尔维亚":  "塞爾維亞",
	"拉脱维亚":  "拉脫維亞",
	"爱沙尼亚":  "愛沙尼亞",
	"立陶宛":   "立陶宛",
	"斯洛伐克":  "斯洛伐克",
	"克罗地亚":  "克羅埃西亞",
	"保加利亚":  "保加利亞",
	"葡萄牙":   "葡萄牙",
	"西班牙":   "西班牙",
	"新西兰":   "紐西蘭",
	"老挝":    "寮國",
	"缅甸":    "緬甸",
	"蒙古":    "蒙古",
}

func toTraditionalCountryName(zhCN string) string {
	if mapped, ok := countryZhTWMap[strings.TrimSpace(zhCN)]; ok {
		return mapped
	}
	return zhCN
}
