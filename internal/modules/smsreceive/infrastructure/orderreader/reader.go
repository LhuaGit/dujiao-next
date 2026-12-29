package orderreader

import (
	"strings"

	ordercontract "github.com/dujiao-next/internal/modules/order/contract"
	orderdomain "github.com/dujiao-next/internal/modules/order/domain"
	reseller "github.com/dujiao-next/internal/modules/reseller/contract"
	smsreceivecontract "github.com/dujiao-next/internal/modules/smsreceive/contract"
)

// Reader 将 ordercontract.Store 适配为 smsreceive 所需的只读订单端口。
type Reader struct {
	store ordercontract.Store
}

var _ smsreceivecontract.OrderReader = (*Reader)(nil)

func New(store ordercontract.Store) *Reader {
	if store == nil {
		panic("smsreceive orderreader: store is nil")
	}
	return &Reader{store: store}
}

func (r *Reader) GetByID(orderID uint) (*smsreceivecontract.OrderSnapshot, error) {
	order, err := r.store.GetByID(orderID)
	if err != nil || order == nil {
		return nil, err
	}
	return mapOrderSnapshot(order), nil
}

func (r *Reader) GetByUserOrderNo(tenant reseller.TenantContext, orderNo string, userID uint) (*smsreceivecontract.OrderSnapshot, error) {
	order, err := r.store.GetByOrderNoAndUserScoped(strings.TrimSpace(orderNo), userID, toTenantScope(tenant))
	if err != nil || order == nil {
		return nil, err
	}
	return mapOrderSnapshot(order), nil
}

func (r *Reader) GetByGuestOrderNo(tenant reseller.TenantContext, orderNo, email, password string) (*smsreceivecontract.OrderSnapshot, error) {
	normalizedEmail := strings.ToLower(strings.TrimSpace(email))
	normalizedPassword := strings.TrimSpace(password)
	order, err := r.store.GetByOrderNoAndGuestScoped(strings.TrimSpace(orderNo), normalizedEmail, normalizedPassword, toTenantScope(tenant))
	if err != nil || order == nil {
		return nil, err
	}
	return mapOrderSnapshot(order), nil
}

func toTenantScope(tenant reseller.TenantContext) ordercontract.TenantScope {
	if tenant.ResellerID != nil && *tenant.ResellerID > 0 {
		return ordercontract.TenantScope{ResellerID: tenant.ResellerID}
	}
	return ordercontract.TenantScope{}
}

func mapOrderSnapshot(order *orderdomain.Order) *smsreceivecontract.OrderSnapshot {
	if order == nil {
		return nil
	}
	snap := &smsreceivecontract.OrderSnapshot{
		ID:         order.ID,
		ParentID:   order.ParentID,
		OrderNo:    order.OrderNo,
		UserID:     order.UserID,
		GuestEmail: order.GuestEmail,
		Status:     order.Status,
		PaidAt:     order.PaidAt,
		Items:      make([]smsreceivecontract.OrderItemSnapshot, 0, len(order.Items)),
		Children:   make([]smsreceivecontract.OrderSnapshot, 0, len(order.Children)),
	}
	for _, item := range order.Items {
		snap.Items = append(snap.Items, smsreceivecontract.OrderItemSnapshot{
			ID:              item.ID,
			ProductID:       item.ProductID,
			SKUID:           item.SKUID,
			Quantity:        item.Quantity,
			FulfillmentType: item.FulfillmentType,
		})
	}
	for i := range order.Children {
		child := mapOrderSnapshot(&order.Children[i])
		if child != nil {
			snap.Children = append(snap.Children, *child)
		}
	}
	return snap
}
