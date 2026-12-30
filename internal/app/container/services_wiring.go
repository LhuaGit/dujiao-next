package container

import (
	"fmt"
	"strings"

	"github.com/dujiao-next/internal/constants"
	"github.com/dujiao-next/internal/logger"
	notificationformat "github.com/dujiao-next/internal/modules/notification/application/format"
	notificationcontract "github.com/dujiao-next/internal/modules/notification/contract"
	orderapp "github.com/dujiao-next/internal/modules/order/application"
	orderdomain "github.com/dujiao-next/internal/modules/order/domain"
	settingsmessaging "github.com/dujiao-next/internal/modules/settings/schema/messaging"
	"github.com/dujiao-next/internal/queue"
	"github.com/dujiao-next/internal/shared/jsonmap"
)

// wireServiceDependencies 收口构造后才能建立的双向或延迟依赖。
func (c *Container) wireServiceDependencies() {
	c.UserAuthService.SetMemberLevelService(c.MemberLevelService)
	c.OrderRefundService.SetResellerAccounting(c.ResellerAccountingLedger)
	c.PaymentService.SetMemberLevelService(c.MemberLevelService)
	c.PaymentService.SetProcurementService(c.ProcurementOrderService)
	c.PaymentService.SetDownstreamCallbackService(c.DownstreamCallbackService)
	c.FulfillmentService.SetDownstreamCallbackService(c.DownstreamCallbackService)
	c.OrderService.SetSMSOrderValidator(c.SMSBindingService)
	c.OrderService.SetOrderCreatedNotifier(c.enqueueOrderCreatedNotification)
}

func (c *Container) enqueueOrderCreatedNotification(order *orderdomain.Order) {
	if c == nil || order == nil {
		return
	}
	if c.NotificationService != nil {
		locale := constants.LocaleZhCN
		if c.SettingService != nil {
			if setting, err := c.SettingService.GetNotificationCenterSetting(); err == nil {
				locale = settingsmessaging.NormalizeNotificationLocale(setting.DefaultLocale)
			}
		}

		orderapp.FillOrderItemsFromChildren(order)
		itemsSummary, fulfillmentItemsSummary, counts := notificationformat.BuildOrderItemSummaries(order.Items, locale)

		customerEmail := strings.TrimSpace(order.GuestEmail)
		customerLabel := customerEmail
		customerType := "guest"
		if order.UserID > 0 {
			customerType = "registered"
			if c.UserStore != nil {
				if user, err := c.UserStore.GetByID(order.UserID); err == nil && user != nil {
					email := strings.TrimSpace(user.Email)
					displayName := strings.TrimSpace(user.DisplayName)
					if email != "" {
						customerEmail = email
					}
					switch {
					case displayName != "" && email != "":
						customerLabel = displayName + " <" + email + ">"
					case email != "":
						customerLabel = email
					case displayName != "":
						customerLabel = displayName
					}
				}
			}
			if customerLabel == "" {
				customerLabel = customerEmail
			}
			if customerLabel == "" {
				customerLabel = fmt.Sprintf("user#%d", order.UserID)
			}
		}

		payload := jsonmap.JSON{
			"order_id":                  fmt.Sprintf("%d", order.ID),
			"order_no":                  strings.TrimSpace(order.OrderNo),
			"user_id":                   fmt.Sprintf("%d", order.UserID),
			"guest_email":               strings.TrimSpace(order.GuestEmail),
			"amount":                    order.TotalAmount.String(),
			"currency":                  strings.ToUpper(strings.TrimSpace(order.Currency)),
			"order_status":              strings.TrimSpace(order.Status),
			"customer_email":            customerEmail,
			"customer_label":            customerLabel,
			"customer_type":             customerType,
			"items_summary":             itemsSummary,
			"fulfillment_items_summary": fulfillmentItemsSummary,
			"delivery_summary":          notificationformat.BuildDeliverySummary(locale, counts),
			"item_count":                fmt.Sprintf("%d", counts.Total),
			"auto_item_count":           fmt.Sprintf("%d", counts.Auto),
			"manual_item_count":         fmt.Sprintf("%d", counts.Manual),
			"upstream_item_count":       fmt.Sprintf("%d", counts.Upstream),
		}
		if err := c.NotificationService.Enqueue(notificationcontract.EnqueueInput{
			EventType: constants.NotificationEventOrderCreated,
			BizType:   constants.NotificationBizTypeOrder,
			BizID:     order.ID,
			Data:      payload,
		}); err != nil {
			logger.Warnw("notification_enqueue_order_created_failed",
				"order_id", order.ID,
				"order_no", order.OrderNo,
				"error", err,
			)
		}
	}

	if c.QueueClient != nil && c.QueueClient.Enabled() && order.UserID > 0 && c.ExternalIdentityStore != nil {
		identity, err := c.ExternalIdentityStore.GetByUserProvider(order.UserID, constants.UserOAuthProviderTelegram)
		if err == nil && identity != nil && strings.TrimSpace(identity.ProviderUserID) != "" {
			if enqueueErr := c.QueueClient.EnqueueBotNotify(queue.BotNotifyPayload{
				EventType:      queue.BotNotifyEventOrderCreated,
				OrderID:        order.ID,
				OrderNo:        strings.TrimSpace(order.OrderNo),
				TelegramUserID: strings.TrimSpace(identity.ProviderUserID),
			}); enqueueErr != nil {
				logger.Warnw("order_created_notify_bot_enqueue_failed",
					"order_id", order.ID,
					"order_no", order.OrderNo,
					"user_id", order.UserID,
					"error", enqueueErr,
				)
			}
		}
	}
}
