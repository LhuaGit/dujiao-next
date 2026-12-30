package application

import (
	"encoding/base64"
	"encoding/json"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	productdomain "github.com/dujiao-next/internal/modules/catalog/product/domain"
	orderdomain "github.com/dujiao-next/internal/modules/order/domain"

	"github.com/dujiao-next/internal/constants"
	ordercontract "github.com/dujiao-next/internal/modules/order/contract"
	resellercontract "github.com/dujiao-next/internal/modules/reseller/contract"
	"github.com/dujiao-next/internal/shared/jsonmap"
	"github.com/dujiao-next/internal/shared/money"

	"github.com/shopspring/decimal"
)

// BuildLocalRefundRecordsForOrder 构建订单关联的本地退款记录列表。
// 仅返回本地 order_refund_records 数据，不透传更上游退款记录。
func (s *OrderService) BuildLocalRefundRecordsForOrder(order *orderdomain.Order) ([]jsonmap.JSON, error) {
	recordsJSON := make([]jsonmap.JSON, 0)
	if order == nil || s.orderStore == nil {
		return recordsJSON, nil
	}

	idSet := make(map[uint]struct{}, 4)
	idSet[order.ID] = struct{}{}
	if order.ParentID != nil && *order.ParentID > 0 {
		idSet[*order.ParentID] = struct{}{}
	}
	for i := range order.Children {
		if order.Children[i].ID > 0 {
			idSet[order.Children[i].ID] = struct{}{}
		}
	}

	orderIDs := make([]uint, 0, len(idSet))
	for id := range idSet {
		orderIDs = append(orderIDs, id)
	}

	records, err := s.orderStore.ListRefundRecordsByOrderIDs(orderIDs)
	if err != nil {
		return nil, err
	}
	if len(records) == 0 {
		return recordsJSON, nil
	}

	sort.SliceStable(records, func(i, j int) bool {
		if records[i].CreatedAt.Equal(records[j].CreatedAt) {
			return records[i].ID < records[j].ID
		}
		return records[i].CreatedAt.Before(records[j].CreatedAt)
	})

	recordsJSON = make([]jsonmap.JSON, 0, len(records))
	for idx, record := range records {
		recordsJSON = append(recordsJSON, jsonmap.JSON{
			// 不暴露内部退款主键，统一返回列表序号。
			"id":          idx + 1,
			"user_id":     record.UserID,
			"guest_email": record.GuestEmail,
			"order_id":    record.OrderID,
			"type":        record.Type,
			"amount":      record.Amount,
			"currency":    record.Currency,
			"remark":      record.Remark,
			"created_at":  record.CreatedAt,
			"updated_at":  record.UpdatedAt,
		})
	}
	return recordsJSON, nil
}

// ensureOrderCanceledIfExpired 读取时懒同步过期订单状态
func (s *OrderService) ensureOrderCanceledIfExpired(order *orderdomain.Order) error {
	if order == nil {
		return nil
	}
	if order.Status != constants.OrderStatusPendingPayment {
		return nil
	}
	if order.ExpiresAt == nil {
		return nil
	}
	if order.ExpiresAt.After(time.Now()) {
		return nil
	}
	if err := s.cancelOrderWithChildren(order, true); err != nil {
		return err
	}
	return nil
}

// ensureOrdersCanceledIfExpired 批量懒同步过期订单状态
func (s *OrderService) ensureOrdersCanceledIfExpired(orders []orderdomain.Order) error {
	if len(orders) == 0 {
		return nil
	}
	for i := range orders {
		if err := s.ensureOrderCanceledIfExpired(&orders[i]); err != nil {
			return err
		}
	}
	return nil
}

// expectedRefundStatus 根据订单总额与已退款金额计算应处于的退款状态。
func expectedRefundStatus(order *orderdomain.Order) string {
	if order == nil {
		return ""
	}
	if strings.ToLower(strings.TrimSpace(order.Status)) == constants.OrderStatusCanceled {
		return ""
	}
	if order.PaidAt == nil {
		return ""
	}
	total := order.TotalAmount.Decimal.Round(2)
	if total.LessThanOrEqual(decimal.Zero) {
		return ""
	}
	refunded := order.RefundedAmount.Decimal.Round(2)
	if refunded.LessThanOrEqual(decimal.Zero) {
		return ""
	}
	if refunded.GreaterThanOrEqual(total) {
		return constants.OrderStatusRefunded
	}
	return constants.OrderStatusPartiallyRefunded
}

// resolvedParentStatus 计算父订单当前应同步的状态（优先退款状态）。
func resolvedParentStatus(order *orderdomain.Order) string {
	if order == nil {
		return ""
	}
	if refundStatus := expectedRefundStatus(order); refundStatus != "" {
		return refundStatus
	}
	return CalcParentStatus(order.Children, order.Status)
}

// ensureSingleOrderRefundStatusSynced 懒同步单条订单退款状态到最新值。
func (s *OrderService) ensureSingleOrderRefundStatusSynced(order *orderdomain.Order, now time.Time) (bool, error) {
	target := expectedRefundStatus(order)
	if target == "" || strings.EqualFold(strings.TrimSpace(order.Status), target) {
		return false, nil
	}
	if err := s.orderStore.UpdateStatus(order.ID, target, map[string]interface{}{
		"updated_at": now,
	}); err != nil {
		return false, err
	}
	order.Status = target
	order.UpdatedAt = now
	return true, nil
}

// ensureOrderRefundStatusSynced 读取时懒同步退款相关状态
func (s *OrderService) ensureOrderRefundStatusSynced(order *orderdomain.Order) error {
	if order == nil {
		return nil
	}

	now := time.Now()
	orderChanged, err := s.ensureSingleOrderRefundStatusSynced(order, now)
	if err != nil {
		return err
	}

	for i := range order.Children {
		changed, childErr := s.ensureSingleOrderRefundStatusSynced(&order.Children[i], now)
		if childErr != nil {
			return childErr
		}
		if changed {
			orderChanged = true
		}
	}

	if len(order.Children) > 0 {
		parentStatus := resolvedParentStatus(order)
		if !strings.EqualFold(strings.TrimSpace(order.Status), parentStatus) {
			if err := s.orderStore.UpdateStatus(order.ID, parentStatus, map[string]interface{}{
				"updated_at": now,
			}); err != nil {
				return err
			}
			order.Status = parentStatus
			order.UpdatedAt = now
		}
		return nil
	}

	if order.ParentID != nil && orderChanged {
		if _, err := SyncParentStatus(s.orderStore, *order.ParentID, now); err != nil {
			return err
		}
	}
	return nil
}

// ensureOrdersRefundStatusSynced 批量懒同步退款相关状态
func (s *OrderService) ensureOrdersRefundStatusSynced(orders []orderdomain.Order) error {
	if len(orders) == 0 {
		return nil
	}
	for i := range orders {
		if err := s.ensureOrderRefundStatusSynced(&orders[i]); err != nil {
			return err
		}
	}
	return nil
}

// GetOrderByUser 获取订单详情
func (s *OrderService) GetOrderByUser(orderID uint, userID uint) (*orderdomain.Order, error) {
	order, err := s.orderStore.GetByIDAndUser(orderID, userID)
	if err != nil {
		return nil, ErrOrderFetchFailed
	}
	if order == nil {
		return nil, ErrOrderNotFound
	}
	if err := s.ensureOrderCanceledIfExpired(order); err != nil {
		return nil, ErrOrderUpdateFailed
	}
	if err := s.ensureOrderRefundStatusSynced(order); err != nil {
		return nil, ErrOrderUpdateFailed
	}
	FillOrderItemsFromChildren(order)
	return order, nil
}

// GetOrderByUserForTenant 获取当前租户上下文中的用户订单详情。
func (s *OrderService) GetOrderByUserForTenant(tenant resellercontract.TenantContext, orderID uint, userID uint) (*orderdomain.Order, error) {
	order, err := s.orderStore.GetByIDAndUserScoped(orderID, userID, orderScopeFromTenant(tenant))
	if err != nil {
		return nil, ErrOrderFetchFailed
	}
	if order == nil {
		return nil, ErrOrderNotFound
	}
	if err := s.ensureOrderCanceledIfExpired(order); err != nil {
		return nil, ErrOrderUpdateFailed
	}
	if err := s.ensureOrderRefundStatusSynced(order); err != nil {
		return nil, ErrOrderUpdateFailed
	}
	FillOrderItemsFromChildren(order)
	return order, nil
}

// GetOrderByUserOrderNo 按订单号获取用户订单详情
func (s *OrderService) GetOrderByUserOrderNo(orderNo string, userID uint) (*orderdomain.Order, error) {
	orderNo = strings.TrimSpace(orderNo)
	if orderNo == "" {
		return nil, ErrOrderNotFound
	}
	order, err := s.orderStore.GetByOrderNoAndUser(orderNo, userID)
	if err != nil {
		return nil, ErrOrderFetchFailed
	}
	if order == nil {
		return nil, ErrOrderNotFound
	}
	if err := s.ensureOrderCanceledIfExpired(order); err != nil {
		return nil, ErrOrderUpdateFailed
	}
	if err := s.ensureOrderRefundStatusSynced(order); err != nil {
		return nil, ErrOrderUpdateFailed
	}
	FillOrderItemsFromChildren(order)
	return order, nil
}

// GetOrderByUserOrderNoForTenant 按订单号获取当前租户上下文中的用户订单详情。
func (s *OrderService) GetOrderByUserOrderNoForTenant(tenant resellercontract.TenantContext, orderNo string, userID uint) (*orderdomain.Order, error) {
	orderNo = strings.TrimSpace(orderNo)
	if orderNo == "" {
		return nil, ErrOrderNotFound
	}
	order, err := s.orderStore.GetByOrderNoAndUserScoped(orderNo, userID, orderScopeFromTenant(tenant))
	if err != nil {
		return nil, ErrOrderFetchFailed
	}
	if order == nil {
		return nil, ErrOrderNotFound
	}
	if err := s.ensureOrderCanceledIfExpired(order); err != nil {
		return nil, ErrOrderUpdateFailed
	}
	if err := s.ensureOrderRefundStatusSynced(order); err != nil {
		return nil, ErrOrderUpdateFailed
	}
	FillOrderItemsFromChildren(order)
	return order, nil
}

// GetAnyOrderByUserOrderNoForTenant 支持父订单或子订单号获取当前租户上下文中的用户订单。
func (s *OrderService) GetAnyOrderByUserOrderNoForTenant(tenant resellercontract.TenantContext, orderNo string, userID uint) (*orderdomain.Order, error) {
	orderNo = strings.TrimSpace(orderNo)
	if orderNo == "" {
		return nil, ErrOrderNotFound
	}
	order, err := s.orderStore.GetAnyByOrderNoAndUserScoped(orderNo, userID, orderScopeFromTenant(tenant))
	if err != nil {
		return nil, ErrOrderFetchFailed
	}
	if order == nil {
		return nil, ErrOrderNotFound
	}
	if err := s.ensureOrderCanceledIfExpired(order); err != nil {
		return nil, ErrOrderUpdateFailed
	}
	if err := s.ensureOrderRefundStatusSynced(order); err != nil {
		return nil, ErrOrderUpdateFailed
	}
	FillOrderItemsFromChildren(order)
	return order, nil
}

// GetOrderByGuest 获取游客订单详情
func (s *OrderService) GetOrderByGuest(orderID uint, email, password string) (*orderdomain.Order, error) {
	email = strings.ToLower(strings.TrimSpace(email))
	order, err := s.orderStore.GetByIDAndGuest(orderID, email, password)
	if err != nil {
		return nil, ErrOrderFetchFailed
	}
	if order == nil {
		return nil, ErrGuestOrderNotFound
	}
	if err := s.ensureOrderCanceledIfExpired(order); err != nil {
		return nil, ErrOrderUpdateFailed
	}
	if err := s.ensureOrderRefundStatusSynced(order); err != nil {
		return nil, ErrOrderUpdateFailed
	}
	FillOrderItemsFromChildren(order)
	return order, nil
}

// GetOrderByGuestForTenant 获取当前租户上下文中的游客订单详情。
func (s *OrderService) GetOrderByGuestForTenant(tenant resellercontract.TenantContext, orderID uint, email, password string) (*orderdomain.Order, error) {
	email = strings.ToLower(strings.TrimSpace(email))
	order, err := s.orderStore.GetByIDAndGuestScoped(orderID, email, password, orderScopeFromTenant(tenant))
	if err != nil {
		return nil, ErrOrderFetchFailed
	}
	if order == nil {
		return nil, ErrGuestOrderNotFound
	}
	if err := s.ensureOrderCanceledIfExpired(order); err != nil {
		return nil, ErrOrderUpdateFailed
	}
	if err := s.ensureOrderRefundStatusSynced(order); err != nil {
		return nil, ErrOrderUpdateFailed
	}
	FillOrderItemsFromChildren(order)
	return order, nil
}

// GetOrderByGuestOrderNo 获取游客订单详情（按订单号）
func (s *OrderService) GetOrderByGuestOrderNo(orderNo, email, password string) (*orderdomain.Order, error) {
	email = strings.ToLower(strings.TrimSpace(email))
	order, err := s.orderStore.GetByOrderNoAndGuest(orderNo, email, password)
	if err != nil {
		return nil, ErrOrderFetchFailed
	}
	if order == nil {
		return nil, ErrGuestOrderNotFound
	}
	if err := s.ensureOrderCanceledIfExpired(order); err != nil {
		return nil, ErrOrderUpdateFailed
	}
	if err := s.ensureOrderRefundStatusSynced(order); err != nil {
		return nil, ErrOrderUpdateFailed
	}
	FillOrderItemsFromChildren(order)
	return order, nil
}

// GetOrderByGuestOrderNoForTenant 获取当前租户上下文中的游客订单详情（按订单号）。
func (s *OrderService) GetOrderByGuestOrderNoForTenant(tenant resellercontract.TenantContext, orderNo, email, password string) (*orderdomain.Order, error) {
	email = strings.ToLower(strings.TrimSpace(email))
	order, err := s.orderStore.GetByOrderNoAndGuestScoped(orderNo, email, password, orderScopeFromTenant(tenant))
	if err != nil {
		return nil, ErrOrderFetchFailed
	}
	if order == nil {
		return nil, ErrGuestOrderNotFound
	}
	if err := s.ensureOrderCanceledIfExpired(order); err != nil {
		return nil, ErrOrderUpdateFailed
	}
	if err := s.ensureOrderRefundStatusSynced(order); err != nil {
		return nil, ErrOrderUpdateFailed
	}
	FillOrderItemsFromChildren(order)
	return order, nil
}

// GetAnyOrderByGuestOrderNoForTenant 支持父订单或子订单号获取当前租户上下文中的游客订单。
func (s *OrderService) GetAnyOrderByGuestOrderNoForTenant(tenant resellercontract.TenantContext, orderNo, email, password string) (*orderdomain.Order, error) {
	email = strings.ToLower(strings.TrimSpace(email))
	order, err := s.orderStore.GetAnyByOrderNoAndGuestScoped(orderNo, email, password, orderScopeFromTenant(tenant))
	if err != nil {
		return nil, ErrOrderFetchFailed
	}
	if order == nil {
		return nil, ErrGuestOrderNotFound
	}
	if err := s.ensureOrderCanceledIfExpired(order); err != nil {
		return nil, ErrOrderUpdateFailed
	}
	if err := s.ensureOrderRefundStatusSynced(order); err != nil {
		return nil, ErrOrderUpdateFailed
	}
	FillOrderItemsFromChildren(order)
	return order, nil
}

// ListOrdersByUser 获取订单列表
func (s *OrderService) ListOrdersByUser(filter ordercontract.ListFilter) ([]orderdomain.Order, int64, error) {
	if filter.UserID == 0 {
		return nil, 0, ErrOrderFetchFailed
	}
	orders, total, err := s.orderStore.ListByUser(filter)
	if err != nil {
		return nil, 0, ErrOrderFetchFailed
	}
	if err := s.ensureOrdersCanceledIfExpired(orders); err != nil {
		return nil, 0, ErrOrderUpdateFailed
	}
	if err := s.ensureOrdersRefundStatusSynced(orders); err != nil {
		return nil, 0, ErrOrderUpdateFailed
	}
	FillOrdersItemsFromChildren(orders)
	return orders, total, nil
}

// ListOrdersByUserForTenant 获取当前租户上下文中的用户订单列表。
func (s *OrderService) ListOrdersByUserForTenant(tenant resellercontract.TenantContext, filter ordercontract.ListFilter) ([]orderdomain.Order, int64, error) {
	if filter.UserID == 0 {
		return nil, 0, ErrOrderFetchFailed
	}
	orders, total, err := s.orderStore.ListByUserScoped(filter, orderScopeFromTenant(tenant))
	if err != nil {
		return nil, 0, ErrOrderFetchFailed
	}
	if err := s.ensureOrdersCanceledIfExpired(orders); err != nil {
		return nil, 0, ErrOrderUpdateFailed
	}
	if err := s.ensureOrdersRefundStatusSynced(orders); err != nil {
		return nil, 0, ErrOrderUpdateFailed
	}
	FillOrdersItemsFromChildren(orders)
	return orders, total, nil
}

// StatsOrdersByUser 按状态聚合用户订单数量（基于全量数据，仅复用关键词筛选）
func (s *OrderService) StatsOrdersByUser(filter ordercontract.ListFilter) (map[string]int64, error) {
	if filter.UserID == 0 {
		return nil, ErrOrderFetchFailed
	}
	stats, err := s.orderStore.StatsByUser(filter)
	if err != nil {
		return nil, ErrOrderFetchFailed
	}
	return stats, nil
}

// StatsOrdersByUserForTenant 按状态聚合当前租户上下文中的用户订单数量。
func (s *OrderService) StatsOrdersByUserForTenant(tenant resellercontract.TenantContext, filter ordercontract.ListFilter) (map[string]int64, error) {
	if filter.UserID == 0 {
		return nil, ErrOrderFetchFailed
	}
	stats, err := s.orderStore.StatsByUserScoped(filter, orderScopeFromTenant(tenant))
	if err != nil {
		return nil, ErrOrderFetchFailed
	}
	return stats, nil
}

// ListOrdersByGuest 获取游客订单列表
func (s *OrderService) ListOrdersByGuest(email, password string, page, pageSize int) ([]orderdomain.Order, int64, error) {
	email = strings.ToLower(strings.TrimSpace(email))
	orders, total, err := s.orderStore.ListByGuest(email, password, page, pageSize)
	if err != nil {
		return nil, 0, ErrOrderFetchFailed
	}
	if err := s.ensureOrdersCanceledIfExpired(orders); err != nil {
		return nil, 0, ErrOrderUpdateFailed
	}
	if err := s.ensureOrdersRefundStatusSynced(orders); err != nil {
		return nil, 0, ErrOrderUpdateFailed
	}
	FillOrdersItemsFromChildren(orders)
	return orders, total, nil
}

// ListOrdersByGuestForTenant 获取当前租户上下文中的游客订单列表。
func (s *OrderService) ListOrdersByGuestForTenant(tenant resellercontract.TenantContext, email, password string, page, pageSize int) ([]orderdomain.Order, int64, error) {
	email = strings.ToLower(strings.TrimSpace(email))
	orders, total, err := s.orderStore.ListByGuestScoped(email, password, page, pageSize, orderScopeFromTenant(tenant))
	if err != nil {
		return nil, 0, ErrOrderFetchFailed
	}
	if err := s.ensureOrdersCanceledIfExpired(orders); err != nil {
		return nil, 0, ErrOrderUpdateFailed
	}
	if err := s.ensureOrdersRefundStatusSynced(orders); err != nil {
		return nil, 0, ErrOrderUpdateFailed
	}
	FillOrdersItemsFromChildren(orders)
	return orders, total, nil
}

func orderScopeFromTenant(tenant resellercontract.TenantContext) ordercontract.TenantScope {
	if isResellerOrderContext(tenant) && tenant.ResellerID != nil {
		return ordercontract.TenantScope{ResellerID: tenant.ResellerID}
	}
	return ordercontract.TenantScope{}
}

// ListOrdersForAdmin 管理端订单列表
func (s *OrderService) ListOrdersForAdmin(filter ordercontract.ListFilter) ([]orderdomain.Order, int64, error) {
	orders, total, err := s.orderStore.ListAdmin(filter)
	if err != nil {
		return nil, 0, ErrOrderFetchFailed
	}
	if err := s.ensureOrdersCanceledIfExpired(orders); err != nil {
		return nil, 0, ErrOrderUpdateFailed
	}
	if err := s.ensureOrdersRefundStatusSynced(orders); err != nil {
		return nil, 0, ErrOrderUpdateFailed
	}
	FillOrdersItemsFromChildren(orders)
	return orders, total, nil
}

// GetOrderForAdmin 管理端订单详情
func (s *OrderService) GetOrderForAdmin(orderID uint) (*orderdomain.Order, error) {
	if orderID == 0 {
		return nil, ErrOrderNotFound
	}
	order, err := s.orderStore.GetByID(orderID)
	if err != nil {
		return nil, ErrOrderFetchFailed
	}
	if order == nil {
		return nil, ErrOrderNotFound
	}
	if err := s.ensureOrderCanceledIfExpired(order); err != nil {
		return nil, ErrOrderUpdateFailed
	}
	if err := s.ensureOrderRefundStatusSynced(order); err != nil {
		return nil, ErrOrderUpdateFailed
	}
	FillOrderItemsFromChildren(order)
	return order, nil
}

const (
	ChatGPTSessionMaxBytes             = 65536
	ChatGPTSessionKeyRaw               = "chatgpt_session_raw"
	ChatGPTSessionKeyEmail             = "chatgpt_account_email"
	ChatGPTSessionKeyPlanType          = "chatgpt_plan_type"
	ChatGPTSessionKeyAccountID         = "chatgpt_account_id"
	ChatGPTSessionKeyExpiresAt         = "chatgpt_session_expires_at"
	ChatGPTSessionKeySubscriptionUntil = "chatgpt_subscription_active_until"
	ChatGPTSessionKeySubmittedAt       = "chatgpt_session_submitted_at"
)

// ParsedChatGPTSession 表示从 chatgpt.com/api/auth/session 解析出的安全摘要与原始凭证。
type ParsedChatGPTSession struct {
	Email             string
	PlanType          string
	AccountID         string
	UserID            string
	SubscriptionUntil string
	ExpiresAt         string
	RawJSON           string
}

// ParseChatGPTSessionJSON 解析并校验用户粘贴的 chatgpt.com/api/auth/session JSON。
func ParseChatGPTSessionJSON(raw string, now time.Time) (*ParsedChatGPTSession, error) {
	cleaned := strings.TrimSpace(strings.TrimPrefix(raw, "\uFEFF"))
	if cleaned == "" || len(cleaned) > ChatGPTSessionMaxBytes {
		return nil, ErrChatGPTSessionInvalid
	}

	var doc map[string]interface{}
	if err := json.Unmarshal([]byte(cleaned), &doc); err != nil || doc == nil {
		return nil, ErrChatGPTSessionInvalid
	}

	accessToken := firstNonEmptyString(doc["accessToken"], doc["access_token"])
	jwtClaims, jwtOK := decodeJWTPayload(accessToken)
	if !jwtOK {
		return nil, ErrChatGPTSessionInvalid
	}

	userObj, _ := doc["user"].(map[string]interface{})
	accountObj, _ := doc["account"].(map[string]interface{})
	authClaim, _ := jwtClaims["https://api.openai.com/auth"].(map[string]interface{})
	profileClaim, _ := jwtClaims["https://api.openai.com/profile"].(map[string]interface{})

	email := firstNonEmptyString(
		mapField(userObj, "email"),
		mapField(profileClaim, "email"),
		jwtClaims["email"],
	)
	userID := firstNonEmptyString(
		mapField(userObj, "id"),
		mapField(authClaim, "chatgpt_user_id"),
		mapField(authClaim, "user_id"),
		jwtClaims["sub"],
	)
	accountID := firstNonEmptyString(
		mapField(accountObj, "id"),
		mapField(authClaim, "chatgpt_account_id"),
		mapField(doc, "accountId"),
		mapField(doc, "account_id"),
	)
	if email == "" && userID == "" && accountID == "" {
		return nil, ErrChatGPTSessionInvalid
	}

	planType := normalizeChatGPTPlanType(firstNonEmptyString(
		mapField(accountObj, "planType"),
		mapField(accountObj, "plan_type"),
		mapField(authClaim, "chatgpt_plan_type"),
		doc["planType"],
		doc["plan_type"],
		jwtClaims["chatgpt_plan_type"],
	))
	if planType == "" {
		if authClaim != nil {
			planType = "free"
		} else {
			planType = "unknown"
		}
	}

	subUntil := firstNonEmptyString(
		mapField(authClaim, "chatgpt_subscription_active_until"),
		mapField(accountObj, "subscriptionActiveUntil"),
	)

	expiresStr := firstNonEmptyString(doc["expires"], doc["expired"])
	var expiresTime *time.Time
	if expiresStr != "" {
		if parsed, err := time.Parse(time.RFC3339, expiresStr); err == nil {
			expiresTime = &parsed
			expiresStr = parsed.UTC().Format(time.RFC3339)
		}
	}
	if expUnix, ok := parseNumericTimestamp(jwtClaims["exp"]); ok && expUnix > 0 {
		jwtExp := time.Unix(expUnix, 0).UTC()
		if expiresTime == nil {
			expiresTime = &jwtExp
			expiresStr = jwtExp.Format(time.RFC3339)
		} else if jwtExp.Before(*expiresTime) {
			expiresTime = &jwtExp
		}
	}
	if expiresTime != nil && !now.IsZero() && expiresTime.Before(now) {
		return nil, ErrChatGPTSessionExpired
	}

	return &ParsedChatGPTSession{
		Email:             email,
		PlanType:          planType,
		AccountID:         accountID,
		UserID:            userID,
		SubscriptionUntil: subUntil,
		ExpiresAt:         expiresStr,
		RawJSON:           cleaned,
	}, nil
}

// IsChatGPTSeriesProduct 判断商品是否属于 ChatGPT 系列类目。
func IsChatGPTSeriesProduct(product *productdomain.Product) bool {
	if product == nil {
		return false
	}
	slug := strings.ToLower(strings.TrimSpace(product.Category.Slug))
	if strings.Contains(slug, "chatgpt") || strings.Contains(slug, "gpt") {
		return true
	}
	for _, rawVal := range product.Category.NameJSON {
		name := strings.ToLower(strings.TrimSpace(stringifyAny(rawVal)))
		if strings.Contains(name, "chatgpt") || strings.Contains(name, "gpt") {
			return true
		}
	}
	return false
}

// ResolveChatGPTSessionEligibleProductIDs 返回订单中支持支付后提交 ChatGPT Session 的商品 ID 集合
// （包括所有半自动直充渠道商品，以及属于 ChatGPT 系列类目的人工发货商品）。
func (s *OrderService) ResolveChatGPTSessionEligibleProductIDs(order *orderdomain.Order) map[uint]bool {
	result := make(map[uint]bool)
	if order == nil || s == nil {
		return result
	}
	seen := make(map[uint]struct{})
	collect := func(items []orderdomain.OrderItem) {
		for _, item := range items {
			if item.ProductID == 0 {
				continue
			}
			if constants.IsSemiAutoManualFulfillmentType(item.FulfillmentType) {
				result[item.ProductID] = true
				continue
			}
			if item.FulfillmentType != constants.FulfillmentTypeManual || s.productRepo == nil {
				continue
			}
			if _, ok := seen[item.ProductID]; ok {
				continue
			}
			seen[item.ProductID] = struct{}{}
			product, err := s.productRepo.GetByID(strconv.FormatUint(uint64(item.ProductID), 10))
			if err != nil || product == nil {
				continue
			}
			if IsChatGPTSeriesProduct(product) {
				result[item.ProductID] = true
			}
		}
	}
	collect(order.Items)
	for i := range order.Children {
		collect(order.Children[i].Items)
	}
	return result
}

// SubmitChatGPTSessionForUser 会员在订单详情提交 ChatGPT Session，保存后台并进入人工排队中（fulfilling）。
func (s *OrderService) SubmitChatGPTSessionForUser(
	tenant resellercontract.TenantContext,
	orderNo string,
	userID uint,
	childOrderNo string,
	itemIndex int,
	rawSession string,
) (*orderdomain.Order, error) {
	order, err := s.GetOrderByUserOrderNoForTenant(tenant, strings.TrimSpace(orderNo), userID)
	if err != nil {
		return nil, err
	}
	return s.submitChatGPTSession(order, childOrderNo, itemIndex, rawSession)
}

// SubmitChatGPTSessionForGuest 游客在订单详情提交 ChatGPT Session，保存后台并进入人工排队中（fulfilling）。
func (s *OrderService) SubmitChatGPTSessionForGuest(
	tenant resellercontract.TenantContext,
	orderNo string,
	email string,
	password string,
	childOrderNo string,
	itemIndex int,
	rawSession string,
) (*orderdomain.Order, error) {
	order, err := s.GetOrderByGuestOrderNoForTenant(tenant, strings.TrimSpace(orderNo), email, password)
	if err != nil {
		return nil, err
	}
	return s.submitChatGPTSession(order, childOrderNo, itemIndex, rawSession)
}

func (s *OrderService) submitChatGPTSession(
	order *orderdomain.Order,
	childOrderNo string,
	itemIndex int,
	rawSession string,
) (*orderdomain.Order, error) {
	if order == nil {
		return nil, ErrOrderNotFound
	}
	now := time.Now().UTC()
	parsed, err := ParseChatGPTSessionJSON(rawSession, now)
	if err != nil {
		return nil, err
	}

	// 事务外先读取商品与分类，遵守 SQLite 单写连接约束（禁止事务内查全局 DB）。
	eligible := s.ResolveChatGPTSessionEligibleProductIDs(order)
	targetOrder, targetItem := locateChatGPTSessionTarget(order, eligible, strings.TrimSpace(childOrderNo), itemIndex)
	if targetOrder == nil || targetItem == nil {
		return nil, ErrChatGPTSessionNotEligible
	}
	if !canAcceptChatGPTSession(targetOrder) {
		return nil, ErrChatGPTSessionOrderLocked
	}

	updatedSubmission := mergeChatGPTSessionSubmission(targetItem.ManualFormSubmissionJSON, parsed, now)
	updatedSchema := ensureChatGPTSessionSchemaSnapshot(targetItem.ManualFormSchemaSnapshotJSON)

	err = s.orderStore.WithinTransaction(func(tx ordercontract.Transaction) error {
		locked, lockErr := tx.Orders().GetByIDForUpdate(targetOrder.ID)
		if lockErr != nil {
			return lockErr
		}
		if locked == nil {
			return ErrOrderNotFound
		}
		if locked.Status != constants.OrderStatusPaid && locked.Status != constants.OrderStatusFulfilling {
			return ErrChatGPTSessionOrderLocked
		}
		if existingFulfillment, found, fErr := tx.Fulfillments().FindByOrderIDForUpdate(locked.ID); fErr != nil {
			return fErr
		} else if found && existingFulfillment != nil && existingFulfillment.Status == constants.FulfillmentStatusDelivered {
			return ErrChatGPTSessionOrderLocked
		}

		if err := tx.Orders().UpdateOrderItemManualSubmission(targetItem.ID, updatedSchema, updatedSubmission, now); err != nil {
			return err
		}

		if locked.Status == constants.OrderStatusPaid {
			if err := tx.Orders().UpdateFields(locked.ID, map[string]interface{}{
				"status":     constants.OrderStatusFulfilling,
				"updated_at": now,
			}); err != nil {
				return err
			}
		}

		if locked.ParentID != nil && *locked.ParentID > 0 {
			parent, pErr := tx.Orders().GetByIDForUpdateWithChildren(*locked.ParentID)
			if pErr != nil {
				return pErr
			}
			if parent != nil {
				for i := range parent.Children {
					if parent.Children[i].ID == locked.ID && parent.Children[i].Status == constants.OrderStatusPaid {
						parent.Children[i].Status = constants.OrderStatusFulfilling
					}
				}
				nextParentStatus := CalcParentStatus(parent.Children, parent.Status)
				if nextParentStatus != "" && nextParentStatus != parent.Status {
					if err := tx.Orders().UpdateFields(parent.ID, map[string]interface{}{
						"status":     nextParentStatus,
						"updated_at": now,
					}); err != nil {
						return err
					}
				}
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}

	if s.semiAutoNotifier != nil {
		s.semiAutoNotifier(targetOrder.ID, targetItem.ID)
	}

	reloaded, err := s.orderStore.GetByID(order.ID)
	if err != nil {
		return nil, ErrOrderFetchFailed
	}
	if reloaded == nil {
		return nil, ErrOrderNotFound
	}
	return reloaded, nil
}

func canAcceptChatGPTSession(order *orderdomain.Order) bool {
	if order == nil {
		return false
	}
	if order.Status != constants.OrderStatusPaid && order.Status != constants.OrderStatusFulfilling {
		return false
	}
	if order.Fulfillment != nil && order.Fulfillment.Status == constants.FulfillmentStatusDelivered {
		return false
	}
	return true
}

func locateChatGPTSessionTarget(
	order *orderdomain.Order,
	eligible map[uint]bool,
	childOrderNo string,
	itemIndex int,
) (*orderdomain.Order, *orderdomain.OrderItem) {
	if order == nil || len(eligible) == 0 {
		return nil, nil
	}
	searchOrders := make([]*orderdomain.Order, 0, 1+len(order.Children))
	if len(order.Children) > 0 {
		for i := range order.Children {
			searchOrders = append(searchOrders, &order.Children[i])
		}
	} else {
		searchOrders = append(searchOrders, order)
	}

	isEligibleItem := func(it *orderdomain.OrderItem) bool {
		if it == nil {
			return false
		}
		if constants.IsSemiAutoManualFulfillmentType(it.FulfillmentType) {
			return true
		}
		return it.FulfillmentType == constants.FulfillmentTypeManual && eligible[it.ProductID]
	}

	for _, candidateOrder := range searchOrders {
		if childOrderNo != "" && !strings.EqualFold(strings.TrimSpace(candidateOrder.OrderNo), childOrderNo) {
			continue
		}
		if itemIndex >= 0 {
			if itemIndex < len(candidateOrder.Items) {
				it := &candidateOrder.Items[itemIndex]
				if isEligibleItem(it) {
					return candidateOrder, it
				}
			}
			continue
		}
		for i := range candidateOrder.Items {
			it := &candidateOrder.Items[i]
			if isEligibleItem(it) {
				return candidateOrder, it
			}
		}
	}
	return nil, nil
}

func mergeChatGPTSessionSubmission(existing jsonmap.JSON, parsed *ParsedChatGPTSession, now time.Time) jsonmap.JSON {
	out := jsonmap.JSON{}
	for k, v := range existing {
		out[k] = v
	}
	out[ChatGPTSessionKeyEmail] = parsed.Email
	out[ChatGPTSessionKeyPlanType] = parsed.PlanType
	if parsed.AccountID != "" {
		out[ChatGPTSessionKeyAccountID] = parsed.AccountID
	} else {
		delete(out, ChatGPTSessionKeyAccountID)
	}
	if parsed.ExpiresAt != "" {
		out[ChatGPTSessionKeyExpiresAt] = parsed.ExpiresAt
	} else {
		delete(out, ChatGPTSessionKeyExpiresAt)
	}
	if parsed.SubscriptionUntil != "" {
		out[ChatGPTSessionKeySubscriptionUntil] = parsed.SubscriptionUntil
	} else {
		delete(out, ChatGPTSessionKeySubscriptionUntil)
	}
	out[ChatGPTSessionKeySubmittedAt] = now.Format(time.RFC3339)
	out[ChatGPTSessionKeyRaw] = parsed.RawJSON
	return out
}

func ensureChatGPTSessionSchemaSnapshot(existing jsonmap.JSON) jsonmap.JSON {
	out := jsonmap.JSON{}
	for k, v := range existing {
		out[k] = v
	}
	rawFields, _ := out["fields"].([]interface{})
	seen := make(map[string]struct{}, len(rawFields))
	fields := make([]interface{}, 0, len(rawFields)+6)
	for _, f := range rawFields {
		fields = append(fields, f)
		if fm, ok := f.(map[string]interface{}); ok {
			if key := strings.TrimSpace(stringifyAny(fm["key"])); key != "" {
				seen[key] = struct{}{}
			}
		}
	}
	extra := []struct {
		key  string
		zhCN string
		zhTW string
		enUS string
	}{
		{ChatGPTSessionKeyEmail, "ChatGPT 账号邮箱", "ChatGPT 帳號信箱", "ChatGPT Account Email"},
		{ChatGPTSessionKeyPlanType, "提交时账号套餐", "提交時帳號方案", "Account Plan at Submission"},
		{ChatGPTSessionKeyAccountID, "ChatGPT Account ID", "ChatGPT Account ID", "ChatGPT Account ID"},
		{ChatGPTSessionKeySubscriptionUntil, "原订阅到期时间", "原訂閱到期時間", "Existing Subscription Until"},
		{ChatGPTSessionKeyExpiresAt, "Session 过期时间", "Session 過期時間", "Session Expires At"},
		{ChatGPTSessionKeySubmittedAt, "Session 提交时间", "Session 提交時間", "Session Submitted At"},
		{ChatGPTSessionKeyRaw, "ChatGPT Session JSON", "ChatGPT Session JSON", "ChatGPT Session JSON"},
	}
	for _, def := range extra {
		if _, exists := seen[def.key]; exists {
			continue
		}
		fields = append(fields, map[string]interface{}{
			"key":  def.key,
			"type": "text",
			"label": map[string]interface{}{
				"zh-CN": def.zhCN,
				"zh-TW": def.zhTW,
				"en-US": def.enUS,
			},
		})
	}
	out["fields"] = fields
	return out
}

func decodeJWTPayload(token string) (map[string]interface{}, bool) {
	trimmed := strings.TrimSpace(token)
	parts := strings.Split(trimmed, ".")
	if len(parts) != 3 || parts[0] == "" || parts[1] == "" || parts[2] == "" {
		return nil, false
	}
	payloadBytes, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		// 兼容带 '=' padding 的实现
		payloadBytes, err = base64.URLEncoding.DecodeString(parts[1])
		if err != nil {
			return nil, false
		}
	}
	var claims map[string]interface{}
	if err := json.Unmarshal(payloadBytes, &claims); err != nil || claims == nil {
		return nil, false
	}
	return claims, true
}

func normalizeChatGPTPlanType(raw string) string {
	val := strings.ToLower(strings.TrimSpace(raw))
	if val == "" {
		return ""
	}
	switch val {
	case "free", "go", "plus", "pro", "team", "enterprise", "edu":
		return val
	default:
		if strings.HasPrefix(val, "chatgpt") {
			trimmed := strings.TrimSpace(strings.TrimPrefix(val, "chatgpt"))
			trimmed = strings.TrimLeft(trimmed, "_- ")
			if trimmed != "" {
				return trimmed
			}
		}
		return val
	}
}

func mapField(m map[string]interface{}, key string) interface{} {
	if m == nil {
		return nil
	}
	return m[key]
}

func firstNonEmptyString(values ...interface{}) string {
	for _, v := range values {
		s := strings.TrimSpace(stringifyAny(v))
		if s != "" {
			return s
		}
	}
	return ""
}

func stringifyAny(raw interface{}) string {
	switch v := raw.(type) {
	case nil:
		return ""
	case string:
		return v
	case float64:
		return strconv.FormatFloat(v, 'f', -1, 64)
	case int:
		return strconv.Itoa(v)
	case int64:
		return strconv.FormatInt(v, 10)
	default:
		return ""
	}
}

func parseNumericTimestamp(raw interface{}) (int64, bool) {
	switch v := raw.(type) {
	case float64:
		return int64(v), true
	case int64:
		return v, true
	case int:
		return int64(v), true
	case string:
		if n, err := strconv.ParseInt(strings.TrimSpace(v), 10, 64); err == nil {
			return n, true
		}
	}
	return 0, false
}

// SubmitOrderInvoiceInput 买家/游客提交开票申请输入。
type SubmitOrderInvoiceInput struct {
	InvoiceType string
	Title       string
	TaxNo       string
	Email       string
	Remark      string
}

// AdminUpdateOrderInvoiceInput 管理端处理开票申请输入。
type AdminUpdateOrderInvoiceInput struct {
	Status     string
	InvoiceNo  string
	InvoiceURL string
	AdminNote  string
}

func isOrderPaidForInvoice(order *orderdomain.Order) bool {
	if order == nil || order.PaidAt == nil {
		return false
	}
	switch strings.TrimSpace(order.Status) {
	case constants.OrderStatusPaid,
		constants.OrderStatusFulfilling,
		constants.OrderStatusPartiallyDelivered,
		constants.OrderStatusDelivered,
		constants.OrderStatusCompleted:
		return true
	default:
		return false
	}
}

func collectOrderItemsForInvoice(order *orderdomain.Order) []orderdomain.OrderItem {
	if order == nil {
		return nil
	}
	if len(order.Children) > 0 {
		out := make([]orderdomain.OrderItem, 0, len(order.Children))
		for i := range order.Children {
			out = append(out, order.Children[i].Items...)
		}
		if len(out) > 0 {
			return out
		}
	}
	return order.Items
}

// ResolveInvoiceEligibility 判断订单是否支持开票及适用的最高开票费率（%）。
// 注意：本方法会访问商品仓储（全局只读池），必须在开启 SQLite 写事务前调用。
func (s *OrderService) ResolveInvoiceEligibility(order *orderdomain.Order) (bool, money.Amount) {
	if order == nil {
		return false, money.FromDecimal(decimal.Zero)
	}
	items := collectOrderItemsForInvoice(order)
	eligible := false
	maxRate := decimal.Zero
	for _, item := range items {
		if item.InvoiceSupported {
			eligible = true
			if item.InvoiceFeeRate.Decimal.GreaterThan(maxRate) {
				maxRate = item.InvoiceFeeRate.Decimal
			}
		}
	}
	if eligible {
		return true, money.FromDecimal(maxRate.Round(2))
	}

	// 兼容存量订单（下单时未快照或商品后置开启开票）：回查商品当前配置。
	if s == nil || s.productRepo == nil || len(items) == 0 {
		return false, money.FromDecimal(decimal.Zero)
	}
	seen := make(map[uint]struct{}, len(items))
	for _, item := range items {
		if item.ProductID == 0 {
			continue
		}
		if _, ok := seen[item.ProductID]; ok {
			continue
		}
		seen[item.ProductID] = struct{}{}
		product, err := s.productRepo.GetByID(strconv.FormatUint(uint64(item.ProductID), 10))
		if err != nil || product == nil {
			continue
		}
		if product.InvoiceSupported {
			eligible = true
			if product.InvoiceFeeRate.Decimal.GreaterThan(maxRate) {
				maxRate = product.InvoiceFeeRate.Decimal
			}
		}
	}
	return eligible, money.FromDecimal(maxRate.Round(2))
}

// GetOrderInvoiceRequest 查询订单的开票申请记录。
func (s *OrderService) GetOrderInvoiceRequest(orderID uint) (*orderdomain.OrderInvoiceRequest, error) {
	if s == nil || s.orderStore == nil || orderID == 0 {
		return nil, nil
	}
	return s.orderStore.GetInvoiceRequestByOrderID(orderID)
}

// ListOrderInvoiceRequestsByOrderIDs 批量查询订单开票申请记录。
func (s *OrderService) ListOrderInvoiceRequestsByOrderIDs(orderIDs []uint) ([]orderdomain.OrderInvoiceRequest, error) {
	if s == nil || s.orderStore == nil || len(orderIDs) == 0 {
		return []orderdomain.OrderInvoiceRequest{}, nil
	}
	return s.orderStore.ListInvoiceRequestsByOrderIDs(orderIDs)
}

// SubmitInvoiceRequestForUser 登录用户在已支付订单中提交或修改开票申请。
func (s *OrderService) SubmitInvoiceRequestForUser(
	tenant resellercontract.TenantContext,
	orderNo string,
	userID uint,
	input SubmitOrderInvoiceInput,
) (*orderdomain.Order, *orderdomain.OrderInvoiceRequest, error) {
	order, err := s.GetOrderByUserOrderNoForTenant(tenant, orderNo, userID)
	if err != nil {
		return nil, nil, err
	}
	return s.submitInvoiceRequest(order, input)
}

// SubmitInvoiceRequestForGuest 游客在已支付订单中提交或修改开票申请。
func (s *OrderService) SubmitInvoiceRequestForGuest(
	tenant resellercontract.TenantContext,
	orderNo, email, password string,
	input SubmitOrderInvoiceInput,
) (*orderdomain.Order, *orderdomain.OrderInvoiceRequest, error) {
	order, err := s.GetOrderByGuestOrderNoForTenant(tenant, orderNo, email, password)
	if err != nil {
		return nil, nil, err
	}
	return s.submitInvoiceRequest(order, input)
}

func (s *OrderService) submitInvoiceRequest(
	order *orderdomain.Order,
	input SubmitOrderInvoiceInput,
) (*orderdomain.Order, *orderdomain.OrderInvoiceRequest, error) {
	if order == nil {
		return nil, nil, ErrOrderNotFound
	}
	if !isOrderPaidForInvoice(order) {
		return nil, nil, ErrOrderInvoiceOrderUnpaid
	}

	// 事务外先解析开票资格与费率、用户邮箱，遵守 SQLite 单写连接约束。
	eligible, feeRate := s.ResolveInvoiceEligibility(order)
	if !eligible {
		return nil, nil, ErrOrderInvoiceNotEligible
	}

	invoiceType := strings.ToLower(strings.TrimSpace(input.InvoiceType))
	if invoiceType == "" {
		invoiceType = constants.InvoiceTypeEnterprise
	}
	if invoiceType != constants.InvoiceTypeEnterprise && invoiceType != constants.InvoiceTypePersonal {
		return nil, nil, ErrOrderInvoiceTypeInvalid
	}

	title := strings.TrimSpace(input.Title)
	if title == "" || utf8.RuneCountInString(title) > 200 {
		return nil, nil, ErrOrderInvoiceTitleRequired
	}

	taxNo := strings.ToUpper(strings.TrimSpace(input.TaxNo))
	if invoiceType == constants.InvoiceTypeEnterprise {
		if len(taxNo) < 6 || len(taxNo) > 64 {
			return nil, nil, ErrOrderInvoiceTaxNoRequired
		}
	} else if len(taxNo) > 64 {
		return nil, nil, ErrOrderInvoiceTaxNoRequired
	}

	email := strings.TrimSpace(input.Email)
	if email == "" {
		if order.UserID > 0 && s.userRepo != nil {
			if user, err := s.userRepo.GetByID(order.UserID); err == nil && user != nil {
				email = strings.TrimSpace(user.Email)
			}
		}
		if email == "" {
			email = strings.TrimSpace(order.GuestEmail)
		}
	}
	if len(email) > 160 {
		email = email[:160]
	}

	remark := strings.TrimSpace(input.Remark)
	if utf8.RuneCountInString(remark) > 500 {
		runes := []rune(remark)
		remark = string(runes[:500])
	}

	orderAmount := order.TotalAmount.Decimal.Round(2)
	if orderAmount.LessThan(decimal.Zero) {
		orderAmount = decimal.Zero
	}
	feeAmount := orderAmount.Mul(feeRate.Decimal).Div(decimal.NewFromInt(100)).Round(2)
	currency := strings.ToUpper(strings.TrimSpace(order.Currency))
	if currency == "" {
		currency = constants.SiteCurrencyDefault
	}

	now := time.Now().UTC()
	req := &orderdomain.OrderInvoiceRequest{
		OrderID:     order.ID,
		OrderNo:     strings.TrimSpace(order.OrderNo),
		UserID:      order.UserID,
		InvoiceType: invoiceType,
		Title:       title,
		TaxNo:       taxNo,
		Email:       email,
		Remark:      remark,
		FeeRate:     feeRate,
		OrderAmount: money.FromDecimal(orderAmount),
		FeeAmount:   money.FromDecimal(feeAmount),
		Currency:    currency,
		Status:      constants.InvoiceStatusPending,
		AdminNote:   "",
		CreatedAt:   now,
		UpdatedAt:   now,
	}

	if err := s.orderStore.WithinTransaction(func(tx ordercontract.Transaction) error {
		locked, err := tx.Orders().GetByIDForUpdate(order.ID)
		if err != nil {
			return err
		}
		if locked == nil {
			return ErrOrderNotFound
		}
		if !isOrderPaidForInvoice(locked) {
			return ErrOrderInvoiceOrderUnpaid
		}
		existing, err := tx.Orders().GetInvoiceRequestByOrderID(locked.ID)
		if err != nil {
			return err
		}
		if existing != nil && existing.Status == constants.InvoiceStatusIssued {
			return ErrOrderInvoiceLocked
		}
		return tx.Orders().UpsertInvoiceRequest(req)
	}); err != nil {
		return nil, nil, err
	}

	saved, err := s.orderStore.GetInvoiceRequestByOrderID(order.ID)
	if err != nil {
		return nil, nil, ErrOrderFetchFailed
	}
	return order, saved, nil
}

// UpdateInvoiceRequestForAdmin 管理端审核/标记已开票/驳回开票申请。
func (s *OrderService) UpdateInvoiceRequestForAdmin(
	orderID uint,
	adminID uint,
	input AdminUpdateOrderInvoiceInput,
) (*orderdomain.OrderInvoiceRequest, error) {
	if orderID == 0 {
		return nil, ErrOrderNotFound
	}
	status := strings.ToLower(strings.TrimSpace(input.Status))
	switch status {
	case constants.InvoiceStatusPending, constants.InvoiceStatusIssued, constants.InvoiceStatusRejected:
	default:
		return nil, ErrOrderInvoiceStatusInvalid
	}

	invoiceNo := strings.TrimSpace(input.InvoiceNo)
	if len(invoiceNo) > 128 {
		invoiceNo = invoiceNo[:128]
	}
	invoiceURL := strings.TrimSpace(input.InvoiceURL)
	if len(invoiceURL) > 500 {
		invoiceURL = invoiceURL[:500]
	}
	adminNote := strings.TrimSpace(input.AdminNote)
	if utf8.RuneCountInString(adminNote) > 500 {
		adminNote = string([]rune(adminNote)[:500])
	}

	now := time.Now().UTC()
	var updated *orderdomain.OrderInvoiceRequest
	if err := s.orderStore.WithinTransaction(func(tx ordercontract.Transaction) error {
		existing, err := tx.Orders().GetInvoiceRequestByOrderID(orderID)
		if err != nil {
			return err
		}
		if existing == nil {
			return ErrOrderInvoiceNotFound
		}
		existing.Status = status
		existing.InvoiceNo = invoiceNo
		existing.InvoiceURL = invoiceURL
		existing.AdminNote = adminNote
		existing.ProcessedBy = adminID
		if status == constants.InvoiceStatusPending {
			existing.ProcessedAt = nil
		} else {
			existing.ProcessedAt = &now
		}
		existing.UpdatedAt = now
		if err := tx.Orders().UpdateInvoiceRequest(existing); err != nil {
			return err
		}
		updated = existing
		return nil
	}); err != nil {
		return nil, err
	}
	return updated, nil
}
