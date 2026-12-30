package orderreader

import (
	"strings"

	"github.com/dujiao-next/internal/constants"
	ordercontract "github.com/dujiao-next/internal/modules/order/contract"
	orderdomain "github.com/dujiao-next/internal/modules/order/domain"
	semiautocontract "github.com/dujiao-next/internal/modules/semiauto/contract"
)

const (
	sessionKeyRaw   = "chatgpt_session_raw"
	sessionKeyEmail = "chatgpt_account_email"
)

// Reader 将 ordercontract.Store 适配为 semiauto 模块所需的只读订单与买家凭证端口。
type Reader struct {
	store ordercontract.Store
}

var _ semiautocontract.OrderReader = (*Reader)(nil)

func New(store ordercontract.Store) *Reader {
	if store == nil {
		panic("semiauto orderreader: store is nil")
	}
	return &Reader{store: store}
}

func (r *Reader) GetByID(orderID uint) (*semiautocontract.OrderSnapshot, error) {
	if orderID == 0 {
		return nil, nil
	}
	order, err := r.store.GetByID(orderID)
	if err != nil || order == nil {
		return nil, err
	}
	return mapOrderSnapshot(order), nil
}

func mapOrderSnapshot(order *orderdomain.Order) *semiautocontract.OrderSnapshot {
	if order == nil {
		return nil
	}
	delivered := order.Status == constants.OrderStatusDelivered ||
		order.Status == constants.OrderStatusCompleted ||
		(order.Fulfillment != nil && order.Fulfillment.Status == constants.FulfillmentStatusDelivered)

	snap := &semiautocontract.OrderSnapshot{
		ID:         order.ID,
		ParentID:   order.ParentID,
		OrderNo:    order.OrderNo,
		UserID:     order.UserID,
		GuestEmail: order.GuestEmail,
		Status:     order.Status,
		Delivered:  delivered,
		PaidAt:     order.PaidAt,
		Items:      make([]semiautocontract.OrderItemSnapshot, 0, len(order.Items)),
		Children:   make([]semiautocontract.OrderSnapshot, 0, len(order.Children)),
	}
	for _, item := range order.Items {
		rawSession, _ := item.ManualFormSubmissionJSON[sessionKeyRaw].(string)
		accountEmail, _ := item.ManualFormSubmissionJSON[sessionKeyEmail].(string)
		snap.Items = append(snap.Items, semiautocontract.OrderItemSnapshot{
			ID:                  item.ID,
			ProductID:           item.ProductID,
			SKUID:               item.SKUID,
			Quantity:            item.Quantity,
			FulfillmentType:     strings.TrimSpace(item.FulfillmentType),
			ChatGPTSessionRaw:   strings.TrimSpace(rawSession),
			ChatGPTSessionEmail: strings.TrimSpace(accountEmail),
		})
	}
	for i := range order.Children {
		if child := mapOrderSnapshot(&order.Children[i]); child != nil {
			snap.Children = append(snap.Children, *child)
		}
	}
	return snap
}
