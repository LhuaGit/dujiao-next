package gormstore

import (
	"errors"
	"strings"
	"time"

	"github.com/dujiao-next/internal/config"
	"github.com/dujiao-next/internal/constants"
	semiautocontract "github.com/dujiao-next/internal/modules/semiauto/contract"
	settingsapp "github.com/dujiao-next/internal/modules/settings/application"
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

// BotOrderNotifier Telegram 交付通知窄接口。
type BotOrderNotifier interface {
	NotifyBotOrderFulfilled(userID, orderID uint)
}

// DownstreamCallbackNotifier 下游回调入队窄接口。
type DownstreamCallbackNotifier interface {
	EnqueueCallback(orderID uint)
}

// OrderLifecycle 负责将半自动直充完成结果回写到 fulfillments 与 orders 表，并保持父子订单及邮件通知一致。
type OrderLifecycle struct {
	db                 *gorm.DB
	queue              StatusEmailQueue
	settings           *settingsapp.Service
	defaultEmailConfig config.EmailConfig
	botNotifier        BotOrderNotifier
	downstreamNotifier DownstreamCallbackNotifier
}

var _ semiautocontract.OrderLifecyclePort = (*OrderLifecycle)(nil)

type semiAutoOrderRecord struct {
	ID         uint                  `gorm:"primarykey"`
	ParentID   *uint                 `gorm:"index"`
	UserID     uint                  `gorm:"index;not null"`
	GuestEmail string                `gorm:"index"`
	Status     string                `gorm:"index;not null"`
	DeletedAt  gorm.DeletedAt        `gorm:"index"`
	Children   []semiAutoOrderRecord `gorm:"foreignKey:ParentID"`
}

func (semiAutoOrderRecord) TableName() string { return "orders" }

type semiAutoUserRecord struct {
	ID        uint `gorm:"primarykey"`
	Email     string
	DeletedAt gorm.DeletedAt `gorm:"index"`
}

func (semiAutoUserRecord) TableName() string { return "users" }

type semiAutoFulfillmentRecord struct {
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

func (semiAutoFulfillmentRecord) TableName() string { return "fulfillments" }

func NewOrderLifecycle(
	db *gorm.DB,
	queueClient StatusEmailQueue,
	settings *settingsapp.Service,
	defaultEmailConfig config.EmailConfig,
	botNotifier BotOrderNotifier,
	downstreamNotifier DownstreamCallbackNotifier,
) *OrderLifecycle {
	return &OrderLifecycle{
		db:                 db,
		queue:              queueClient,
		settings:           settings,
		defaultEmailConfig: defaultEmailConfig,
		botNotifier:        botNotifier,
		downstreamNotifier: downstreamNotifier,
	}
}

// DeliverOrder 在单一写事务内原子创建/更新交付记录并推进子订单状态为 delivered。
// 严格遵守 SQLite 单写锁规则：事务闭包内仅使用 tx，绝不访问全局 DB 或外部服务。
func (l *OrderLifecycle) DeliverOrder(orderID uint, data semiautocontract.FulfillmentWrite, now time.Time) (bool, error) {
	delivered := false
	ftype := strings.TrimSpace(data.Type)
	if ftype == "" {
		ftype = constants.FulfillmentTypeXXChunManual
	}
	err := l.db.Transaction(func(tx *gorm.DB) error {
		var order semiAutoOrderRecord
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

		var existing semiAutoFulfillmentRecord
		err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
			Where("order_id = ?", orderID).
			First(&existing).Error
		if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
			return err
		}
		if errors.Is(err, gorm.ErrRecordNotFound) {
			if err := tx.Create(&semiAutoFulfillmentRecord{
				OrderID:       orderID,
				Type:          ftype,
				Status:        constants.FulfillmentStatusDelivered,
				Payload:       data.Payload,
				LogisticsJSON: data.DeliveryData,
				DeliveredAt:   deliveredAt,
				CreatedAt:     now,
				UpdatedAt:     now,
			}).Error; err != nil {
				return err
			}
		} else if existing.Status != constants.FulfillmentStatusDelivered {
			if err := tx.Model(&semiAutoFulfillmentRecord{}).
				Where("id = ?", existing.ID).
				Updates(map[string]interface{}{
					"type":           ftype,
					"status":         constants.FulfillmentStatusDelivered,
					"payload":        data.Payload,
					"logistics_json": data.DeliveryData,
					"delivered_at":   deliveredAt,
					"updated_at":     now,
				}).Error; err != nil {
				return err
			}
		} else {
			// 已存在 delivered 交付记录，仅确保订单状态一致
			if order.Status == constants.OrderStatusDelivered || order.Status == constants.OrderStatusCompleted {
				return nil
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
	var parent semiAutoOrderRecord
	if err := l.db.Preload("Children").First(&parent, parentID).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return "", nil
		}
		return "", err
	}
	if parent.ParentID != nil || parent.Status == constants.OrderStatusCanceled {
		return parent.Status, nil
	}
	newStatus := calcSemiAutoParentStatus(parent.Children, parent.Status)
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

func (l *OrderLifecycle) NotifyFulfilled(userID, notifyOrderID, leafOrderID uint) {
	if l.botNotifier != nil && userID > 0 && notifyOrderID > 0 {
		go l.botNotifier.NotifyBotOrderFulfilled(userID, notifyOrderID)
	}
	if l.downstreamNotifier != nil && leafOrderID > 0 {
		l.downstreamNotifier.EnqueueCallback(leafOrderID)
	}
}

func (l *OrderLifecycle) resolveReceiverEmail(orderID uint) (string, error) {
	var order semiAutoOrderRecord
	if err := l.db.Select("id", "user_id", "guest_email").First(&order, orderID).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return "", nil
		}
		return "", err
	}
	if order.UserID == 0 {
		return order.GuestEmail, nil
	}
	var user semiAutoUserRecord
	if err := l.db.Select("id", "email").First(&user, order.UserID).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return "", nil
		}
		return "", err
	}
	return user.Email, nil
}

func calcSemiAutoParentStatus(children []semiAutoOrderRecord, fallback string) string {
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
