package gormstore

import (
	"errors"
	"strings"
	"time"

	"github.com/dujiao-next/internal/config"
	"github.com/dujiao-next/internal/constants"
	settingsapp "github.com/dujiao-next/internal/modules/settings/application"
	smsreceivecontract "github.com/dujiao-next/internal/modules/smsreceive/contract"
	"github.com/dujiao-next/internal/queue"
	"github.com/dujiao-next/internal/shared/jsonmap"
	"github.com/dujiao-next/internal/telegramidentity"

	"github.com/hibiken/asynq"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// StatusEmailQueue 订单状态邮件队列窄接口。
type StatusEmailQueue interface {
	EnqueueOrderStatusEmail(payload queue.OrderStatusEmailPayload, opts ...asynq.Option) error
}

// OrderLifecycle 负责把接码状态回写到 fulfillments 表与 orders 状态，并保持父子订单一致。
type OrderLifecycle struct {
	db                 *gorm.DB
	queue              StatusEmailQueue
	settings           *settingsapp.Service
	defaultEmailConfig config.EmailConfig
}

var _ smsreceivecontract.OrderLifecyclePort = (*OrderLifecycle)(nil)

type smsOrderRecord struct {
	ID         uint             `gorm:"primarykey"`
	ParentID   *uint            `gorm:"index"`
	UserID     uint             `gorm:"index;not null"`
	GuestEmail string           `gorm:"index"`
	Status     string           `gorm:"index;not null"`
	DeletedAt  gorm.DeletedAt   `gorm:"index"`
	Children   []smsOrderRecord `gorm:"foreignKey:ParentID"`
}

func (smsOrderRecord) TableName() string { return "orders" }

type smsUserRecord struct {
	ID        uint `gorm:"primarykey"`
	Email     string
	DeletedAt gorm.DeletedAt `gorm:"index"`
}

func (smsUserRecord) TableName() string { return "users" }

type smsFulfillmentRecord struct {
	ID            uint           `gorm:"primarykey"`
	OrderID       uint           `gorm:"uniqueIndex;not null"`
	Type          string         `gorm:"not null"`
	Status        string         `gorm:"not null"`
	Payload       string         `gorm:"type:text"`
	LogisticsJSON jsonmap.JSON   `gorm:"type:json"`
	DeliveredAt   *time.Time     `gorm:"index"`
	CreatedAt     time.Time      `gorm:"index"`
	UpdatedAt     time.Time      `gorm:"index"`
	DeletedAt     gorm.DeletedAt `gorm:"index"`
}

func (smsFulfillmentRecord) TableName() string { return "fulfillments" }

func NewOrderLifecycle(
	db *gorm.DB,
	queueClient StatusEmailQueue,
	settings *settingsapp.Service,
	defaultEmailConfig config.EmailConfig,
) *OrderLifecycle {
	return &OrderLifecycle{
		db:                 db,
		queue:              queueClient,
		settings:           settings,
		defaultEmailConfig: defaultEmailConfig,
	}
}

func (l *OrderLifecycle) UpsertPendingFulfillment(orderID uint, data smsreceivecontract.FulfillmentWrite, now time.Time) error {
	return l.db.Transaction(func(tx *gorm.DB) error {
		var order smsOrderRecord
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).First(&order, orderID).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return nil
			}
			return err
		}
		if order.Status == constants.OrderStatusRefunded || order.Status == constants.OrderStatusCanceled {
			return nil
		}
		var existing smsFulfillmentRecord
		err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
			Where("order_id = ?", orderID).
			First(&existing).Error
		if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
			return err
		}
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return tx.Create(&smsFulfillmentRecord{
				OrderID:       orderID,
				Type:          constants.FulfillmentTypeSMS,
				Status:        constants.FulfillmentStatusPending,
				Payload:       data.Payload,
				LogisticsJSON: data.DeliveryData,
				CreatedAt:     now,
				UpdatedAt:     now,
			}).Error
		}
		if existing.Status == constants.FulfillmentStatusDelivered {
			return nil
		}
		return tx.Model(&smsFulfillmentRecord{}).
			Where("id = ?", existing.ID).
			Updates(map[string]interface{}{
				"type":           constants.FulfillmentTypeSMS,
				"payload":        data.Payload,
				"logistics_json": data.DeliveryData,
				"updated_at":     now,
			}).Error
	})
}

func (l *OrderLifecycle) DeliverSMSOrder(orderID uint, data smsreceivecontract.FulfillmentWrite, now time.Time) (bool, error) {
	delivered := false
	err := l.db.Transaction(func(tx *gorm.DB) error {
		var order smsOrderRecord
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).First(&order, orderID).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return nil
			}
			return err
		}
		if order.Status == constants.OrderStatusRefunded || order.Status == constants.OrderStatusCanceled {
			return nil
		}

		deliveredAt := data.DeliveredAt
		if deliveredAt == nil {
			deliveredAt = &now
		}

		var existing smsFulfillmentRecord
		err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
			Where("order_id = ?", orderID).
			First(&existing).Error
		if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
			return err
		}
		if errors.Is(err, gorm.ErrRecordNotFound) {
			if err := tx.Create(&smsFulfillmentRecord{
				OrderID:       orderID,
				Type:          constants.FulfillmentTypeSMS,
				Status:        constants.FulfillmentStatusDelivered,
				Payload:       data.Payload,
				LogisticsJSON: data.DeliveryData,
				DeliveredAt:   deliveredAt,
				CreatedAt:     now,
				UpdatedAt:     now,
			}).Error; err != nil {
				return err
			}
		} else {
			if err := tx.Model(&smsFulfillmentRecord{}).
				Where("id = ?", existing.ID).
				Updates(map[string]interface{}{
					"type":           constants.FulfillmentTypeSMS,
					"status":         constants.FulfillmentStatusDelivered,
					"payload":        data.Payload,
					"logistics_json": data.DeliveryData,
					"delivered_at":   deliveredAt,
					"updated_at":     now,
				}).Error; err != nil {
				return err
			}
		}

		delivered = true
		return tx.Table(order.TableName()).Where("id = ?", orderID).Updates(map[string]interface{}{
			"status":     constants.OrderStatusDelivered,
			"updated_at": now,
		}).Error
	})
	return delivered, err
}

func (l *OrderLifecycle) SyncParentStatus(parentID uint, now time.Time) (string, error) {
	if parentID == 0 {
		return "", nil
	}
	var parent smsOrderRecord
	if err := l.db.Preload("Children").First(&parent, parentID).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return "", nil
		}
		return "", err
	}
	if parent.ParentID != nil || parent.Status == constants.OrderStatusCanceled {
		return parent.Status, nil
	}
	newStatus := calcSMSParentStatus(parent.Children, parent.Status)
	if newStatus == "" || newStatus == parent.Status {
		return parent.Status, nil
	}
	if err := l.db.Table(parent.TableName()).
		Where("id = ? AND deleted_at IS NULL", parent.ID).
		Updates(map[string]interface{}{"status": newStatus, "updated_at": now}).Error; err != nil {
		return "", err
	}
	return newStatus, nil
}

func (l *OrderLifecycle) EnqueueStatusEmail(orderID uint, status string) error {
	if l.queue == nil || orderID == 0 {
		return nil
	}
	if l.settings != nil {
		smtpSetting, err := l.settings.GetSMTPSetting(l.defaultEmailConfig)
		if err != nil || !smtpSetting.Enabled || !smtpSetting.OrderNotificationEnabled {
			return nil
		}
	}
	receiverEmail, err := l.resolveReceiverEmail(orderID)
	if err != nil {
		return err
	}
	receiverEmail = strings.TrimSpace(receiverEmail)
	if receiverEmail == "" || telegramidentity.IsPlaceholderEmail(receiverEmail) {
		return nil
	}
	return l.queue.EnqueueOrderStatusEmail(queue.OrderStatusEmailPayload{
		OrderID: orderID,
		Status:  status,
	})
}

func (l *OrderLifecycle) resolveReceiverEmail(orderID uint) (string, error) {
	var order smsOrderRecord
	if err := l.db.Select("id", "user_id", "guest_email").First(&order, orderID).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return "", nil
		}
		return "", err
	}
	if order.UserID == 0 {
		return order.GuestEmail, nil
	}
	var user smsUserRecord
	if err := l.db.Select("id", "email").First(&user, order.UserID).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return "", nil
		}
		return "", err
	}
	return user.Email, nil
}

func calcSMSParentStatus(children []smsOrderRecord, fallback string) string {
	if len(children) == 0 {
		return fallback
	}
	allDelivered := true
	anyDelivered := false
	allCompleted := true
	for _, child := range children {
		switch child.Status {
		case constants.OrderStatusCompleted:
			anyDelivered = true
		case constants.OrderStatusDelivered:
			anyDelivered = true
			allCompleted = false
		default:
			allDelivered = false
			allCompleted = false
		}
	}
	if allCompleted {
		return constants.OrderStatusCompleted
	}
	if allDelivered {
		return constants.OrderStatusDelivered
	}
	if anyDelivered {
		return constants.OrderStatusPartiallyDelivered
	}
	return constants.OrderStatusFulfilling
}
