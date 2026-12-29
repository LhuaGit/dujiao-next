# 自动接码通用动态两档选品、定价与容灾切国算法说明

本文档说明自动接码模块（`internal/modules/smsreceive`）的**通用动态两档选品、加价主导定价、毛利底线保护、重试自动切国容灾与定时自动同步机制**。整套算法与具体上游平台或业务服务码完全解耦，可复用于任意接码渠道与任意业务服务（如 `dr` / `tg` / `wa` / `go` 等）。

---

## 1. 核心代码位置

| 职责 | 文件路径 |
| --- | --- |
| 上游可选成功率查询接口与 HeroSMS REST v1 适配 | `internal/smsapi/adapter.go`、`internal/smsapi/sms_activate.go` |
| 通用定价策略与上游采购上限反推 | `internal/modules/smsreceive/application/pricing.go` |
| 通用两档动态选品、防抖滞回、备用池预排序与切国规划 | `internal/modules/smsreceive/application/tier_selector.go` |
| 动态档位原地同步与周期巡检服务 | `internal/modules/smsreceive/application/binding_service.go` |
| 取号/换号阶段自动切国容灾与 `maxPrice` 毛利保护 | `internal/modules/smsreceive/application/session_service.go` |
| 周期调度任务注册与消费 | `internal/queue/tasks.go`、`internal/app/jobs/service.go`、`internal/app/jobs/consumer/consumer_upstream.go` |
| 后台管理接口与 RBAC 策略 | `internal/modules/smsreceive/transport/http/admin_handler.go`、`internal/modules/smsreceive/transport/http/routes.go`、`internal/authz/bootstrap.go` |
| 后台配置界面 | `frontend/admin/src/views/admin/components/SmsProductBindingModal.vue` |
| 前台订单接码面板（自动切国提示与查码/换号交互） | `frontend/user/src/components/order/SmsReceivePanel.vue` |
| 单元测试 | `internal/modules/smsreceive/application/pricing_tier_test.go`、`binding_service_test.go`、`session_service_test.go` |

---

## 2. 上游数据采集与协议降级

每次动态同步或后台拉取报价时，系统在**数据库事务之外**拉取上游实时数据（避免占用 SQLite 写锁）：

1. **国家目录**：`Adapter.GetCountries`
2. **服务实时报价与库存**：`Adapter.GetPrices(serviceCode, "")`
3. **24h 接码成功率（可选增强）**：若适配器实现 `smsapi.DeliverabilityQuerier`，调用 `GetDeliverability(serviceCode, 24, "")`
   - 对 HeroSMS 协议端点，自动派生 `GET https://<host>/api/v1/stats/deliverability?services[]=<svc>&interval=24&successCount=medium`，使用 `Authorization: ApiKey <api_key>` 鉴权。
   - 若冷门服务在 `medium` 样本档位返回空列表，自动放宽至 `low` 档位重试一次。
   - 若上游不支持该 REST 端点（HTTP `404` / `405` / `501` 或非 JSON 响应），平滑返回空集，选品引擎自动回落到「价格 + 库存」维度，不影响正常同步。

---

## 3. 通用两档动态选品算法（`SelectDynamicTiers`）

为避免前台堆砌数十个国家 SKU 增加用户决策成本、同时支持后台按 30 分钟动态切换国家，前台仅展示 **2 个不含具体国家名的纯档位 SKU**：

- **档位 1 — 高性价比（`value` / `SMS_<SVC>_VALUE`，`sort_order = 200`）**：综合性价比最优，作为商品默认推荐档位（三语：`高性价比` / `高性價比` / `Best Value`）。
- **档位 2 — 高质量（`quality` / `SMS_<SVC>_QUALITY`，`sort_order = 100`）**：与档位 1 国家不重复，在合理价格区间内锁定 24h 接码成功率最高的独立国家池（三语：`高质量` / `高品質` / `Top Quality`）。

> 具体分配到的国家与国际区号在买家付款后于**订单详情页**展示，便于内部定时轮换及换号自动切国时前台零感知、不困惑。

### 3.1 梯度候选池准入（热门严选、冷门降级）

设配置准入门槛为最低成功率 $R_{\min}$（默认 `20%`）和最低库存 $S_{\min}$（默认 `500`）：

- **存在成功率数据时**，按以下 4 级梯度寻找候选池，取首个候选数 $\ge 2$ 的级别：
  1. 严格门槛：$s \ge S_{\min}$ 且 $r \ge R_{\min}$
  2. 放宽一档：$s \ge \max(\lfloor S_{\min}/5 \rfloor, 50)$ 且 $r \ge 0.75 \cdot R_{\min}$
  3. 最低样本：$s \ge 10$ 且 $r > 0$
  4. 兜底可用：$s \ge 1$ 且 $p > 0$
- **无成功率数据时**，按库存梯度 $S_{\min} \to \max(\lfloor S_{\min}/5 \rfloor, 50) \to 10 \to 1$ 筛选。
- **空池保护**：若上游暂时返回 0 个可用国家，本次同步直接返回 `ErrNoNumbersAvailable`，**不会清空或停用已有有效 SKU**。

### 3.2 性价比综合评分公式（`ComputeValueScore`）

对候选池中每个国家（24h 成功率 $r \in (0, 100]$、上游最低价 $p > 0$、实时库存 $s > 0$、基准库存 $s_{\text{ref}} = S_{\min}$）：

$$\text{StockBonus} = 1 + 0.1 \times \text{clamp}\!\left(\log_{10}\!\frac{s}{s_{\text{ref}}},\; 0,\; 2\right)$$

$$\text{ValueScore} = \frac{(r / 100)^{1.5}}{p} \times \text{StockBonus}$$

设计考量：
- 成功率采用 $1.5$ 次幂权重，抑制“极低价但成功率很差”的劣质号池靠低价霸榜；
- 库存采用对数温和加权（上限 $+20\%$），避免单一大库存池无限压制其他高成功率国家；
- 同分时依次按 `DeliverabilityRate DESC → UpstreamPrice ASC → UpstreamStock DESC → CountryCode ASC` 确定性排序。

### 3.3 高质量档位筛选规则

在排除高性价比档位已选国家后，计算合理价格软上限：

$$p_{\text{ceil}} = \max(p_{\text{value}} \times 3.0,\; 0.60)$$

优先在 $p \le p_{\text{ceil}}$ 且 $r \ge \max(2 R_{\min}, 40\%)$ 的子池中按成功率降序选取（若子池为空，依次放宽成功率下限、放宽价格软上限），避免选出“价格贵数倍但成功率仅高 1%”的离群国家。

无成功率数据时：高性价比档位取有库存最低价国家，高质量档位取剩余国家中库存最充裕（高流动性代理高质量）的国家。

### 3.4 防抖滞回机制（Hysteresis）与原地更新

为防止相邻同步周期因 1% 波动频繁切换主国家：

- **退出底线**：
  - 退出库存线：$S_{\text{exit}} = \max(\text{round}(0.4 \cdot S_{\min}), 50)$（默认 `500 → 200`）
  - 退出成功率线：$R_{\text{exit}} = \max(0.75 \cdot R_{\min}, 10\%)$（默认 `20% → 15%`）
- **高性价比档位保持条件**：当前持有国家仍在池中、$s \ge S_{\text{exit}}$、$r \ge R_{\text{exit}}$，且新榜首综合分低于当前持有国家的 **1.20 倍**（未领先 20% 以上）→ 保持原主国家，仅原地刷新售价、库存、备用池与采购上限。
- **高质量档位保持条件**：当前持有国家与档位 1 不冲突、$s \ge S_{\text{exit}}$、$r \ge \max(R_{\text{exit}}, 0.75 \cdot R_{\text{qualityMin}})$、$p \le p_{\text{ceil}}$，且新榜首成功率未高出当前持有国家 **+5 个百分点** → 保持原主国家。
- **原地 SKU 复用与历史订单隔离**：
  - 同步始终按 `tier_key`（`value` / `quality`）及固定 `sku_code`（`SMS_<SVC>_VALUE` / `SMS_<SVC>_QUALITY`）原地更新同一个 `product_skus.id`，不破坏用户购物车与链接；
  - 买家支付后创建的 `sms_sessions` 独立维护会话状态，不因商品周期同步而被重置。

---

## 4. 加价主导 + 毛利底线 + 地板价定价模型（`PricingPolicy`）

### 4.1 加价比例优先级

- **商品级覆盖优先**：若商品绑定配置了 `price_markup_percent`（非空且 $\ge 0$），按商品级加价比例计算；
- **默认继承渠道**：若商品级留空（`null`），自动继承所属接码渠道的 `price_markup_percent`（例如 `200%` 表示 3× 成本，`300%` 表示 4× 成本）。

### 4.2 售价计算公式（`CalculatePriceBreakdown`）

记上游价格为 $p$，渠道汇率为 $E$，有效加价百分比为 $M$（%），保底毛利率为 $G \in [0, 95]$（%），地板价为 $F$：

1. 本地原始成本：$\text{rawCost} = p \times E$
2. **加价目标价（主驱动）**：
   $$P_{\text{markup}} = \text{rawCost} \times \left(1 + \frac{M}{100}\right)$$
3. **毛利保底价（安全底线）**：当 $G > 0$ 时，
   $$P_{\text{margin}} = \frac{\text{rawCost}}{1 - G / 100}$$
4. **最终售价**：
   $$P_{\text{sell}} = \text{Round}\!\left(\max\!\left(P_{\text{markup}},\; P_{\text{margin}},\; F\right)\right)$$

支持三种取整模式（继承自渠道 `price_rounding_mode`）：
- `none`：保留两位小数四舍五入；
- `ceil_tenth`：向上取整到角（`0.10`）；
- `ceil_int`：向上取整到元（`1.00`）。

### 4.3 典型场景演算示例（汇率 `7.2`，`ceil_tenth`，地板价 `¥2.90`，保底毛利 `50%`）

| 场景 | 上游价 | 本地成本 | 加价比例 | 加价目标价 | 50%毛利底价 | 地板价 | **最终售价** | 主导因子 | 预计毛利率 |
| --- | ---: | ---: | ---: | ---: | ---: | ---: | ---: | --- | ---: |
| 秘鲁（300% 加价） | \$0.1300 | ¥0.94 | 300% | ¥3.744 | ¥1.872 | ¥2.90 | **¥3.80** | 加价比例 | 75.4% |
| 泰国（300% 加价） | \$0.2275 | ¥1.64 | 300% | ¥6.552 | ¥3.276 | ¥2.90 | **¥6.60** | 加价比例 | 75.2% |
| 秘鲁（200% 加价） | \$0.1300 | ¥0.94 | 200% | ¥2.808 | ¥1.872 | ¥2.90 | **¥2.90** | 地板价兜底 | 67.7% |
| 泰国（50% 低加价） | \$0.2275 | ¥1.64 | 50% | ¥2.457 | ¥3.276 | ¥2.90 | **¥3.30** | 50%毛利底线 | 50.4% |

---

## 5. 运行时毛利硬保护与重试自动切国容灾

### 5.1 上游采购价保护上限（`MaxUpstreamPrice`）

为防止两次同步之间上游价格暴涨导致亏本，每次同步按最终售价反推该 SKU 允许的上游最高采购价（保留 4 位小数**向下截断** `Truncate(4)`）：

$$\text{MaxUpstreamPrice} = \left\lfloor \frac{P_{\text{sell}} \times (1 - G / 100)}{E} \right\rfloor_{4}$$

示例（汇率 `7.2`，保底毛利 `50%`）：
- 售价 `¥2.90` → `MaxUpstreamPrice = $0.2013`
- 售价 `¥3.80` → `MaxUpstreamPrice = $0.2638`
- 售价 `¥6.60` → `MaxUpstreamPrice = $0.4583`

### 5.2 毛利安全备用国家池预计算（`BuildTierBackupCountries`）

前台不向买家开放任意手动切国（避免低价档套利高价国家），而是在每次同步时为每个动态档位预计算最多 **5 个备用国家**存入 `sms_sku_bindings.backup_countries_json`：
1. 排除当前主国家；
2. **硬毛利过滤**：仅保留 `upstream_price <= MaxUpstreamPrice` 的国家，确保任意备用国家成交都不跌破毛利率底线；
3. 按档位目标排序（`value` 按综合性价比分、`quality` 按 24h 成功率）。

### 5.3 达到阈值自动切国与无号即时容灾（`PlanSwitchCountries` + `acquireWithFailover`）

单笔订单默认支持 **6 次换号**（共 7 个号码，保守策略：冷却满 120s 且必须上游取消旧号成功才购新号），默认**同国失败切国阈值 `switch_country_threshold = 2`**（可在后台配置，`0` 表示关闭自动切国）：

- **同一国家尾部连续尝试次数 `< threshold`**：优先继续留在当前国家换号（排除单张 SIM 卡偶发问题）；若当前国家恰好返回 `ErrNoNumbers`（临时无号），本次请求内自动无缝回退到备用池下一个国家（单次最多尝试 3 个国家）。
- **同一国家尾部连续尝试次数 `>= threshold`**：自动切换至备用池中**历史尝试次数最少**的高优先级国家，同步更新 `sms_sessions` 的国家信息并在前台弹出「已自动为您切换至某备用通道」提示。
- **典型 6 次换号轮转路径（`threshold = 2`）**：
  - 第 1、2 号：主国家 A（如秘鲁）
  - 第 3、4 号：达到阈值 2 → 自动切备用国 B（如墨西哥）
  - 第 5、6 号：达到阈值 2 → 自动切备用国 C（如泰国 / 波兰）
  - 第 7 号：达到阈值 2 → 自动切备用国 D
- **全程防亏本**：无论是首次取号、同国换号还是自动切国，均通过 `ResolveEffectiveMaxPrice(binding.MaxPrice, skuBinding.MaxUpstreamPrice)` 取更严上限传给上游 `getNumberV2`。

---

## 6. 定时自动同步与后台配置

### 6.1 周期调度机制

- 队列任务：`sms:sync_catalog`（`constants.TaskSMSCatalogSync`）
- 调度频率：`asynq.Scheduler` 每 **5 分钟** 轻量巡检一次（`internal/app/jobs/service.go`）；
- 执行条件：仅筛选 `pricing_mode = 'dynamic_tiers' AND auto_sync_enabled = true` 的商品绑定，检查 `now - last_synced_at >= sync_interval_minutes`（默认 **30 分钟**，允许范围 `15 ~ 1440` 分钟），未到间隔直接跳过，不发任何上游 HTTP 请求；
- 容错隔离：单个商品同步失败只记录告警日志，不影响其他接码商品同步，且不破坏原 SKU。

### 6.2 后台配置字段与 API

- 保存绑定与策略：`PUT /api/v1/admin/sms/products/:product_id/binding`
  - `pricing_mode`：`dynamic_tiers`（动态两档）或 `manual`（手动国家 SKU）
  - `auto_sync_enabled`：是否开启定时自动同步（布尔）
  - `sync_interval_minutes`：同步间隔分钟数（默认 `30`，范围 `15–1440`）
  - `price_markup_percent`：可选商品级加价比例覆盖（`null`/留空继承渠道加价比例）
  - `min_sell_price`：地板价（动态模式默认 `2.90`）
  - `min_margin_percent`：最低保底毛利率 %（动态模式默认 `50`，范围 `0–95`）
  - `min_success_rate`：准入最低 24h 成功率 %（默认 `20`）
  - `min_stock`：准入最低号池库存（默认 `500`）
  - `max_switches`：单笔最大换号次数（默认 `6`，范围 `0–20`）
  - `switch_country_threshold`：同国连续失败自动切国阈值（动态模式默认 `2`，`0` 表示禁用，范围 `0–10`）
- 立即执行动态两档同步：`POST /api/v1/admin/sms/products/:product_id/sync-tiers`
- 权限归属：Casbin RBAC 已配置至内置 `integration` 角色（及超级管理员）。
