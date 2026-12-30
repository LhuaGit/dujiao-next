package contract

import (
	"time"

	"github.com/dujiao-next/internal/modules/semiauto/domain"
	"github.com/dujiao-next/internal/semiautoapi"
)

// ChannelStore 半自动直充渠道配置仓储端口。
type ChannelStore interface {
	GetByType(channelType string) (*domain.Channel, error)
	List() ([]domain.Channel, error)
	Upsert(channel *domain.Channel) error
	UpdateFields(id uint, updates map[string]interface{}) error
}

// TaskStore 半自动直充关联订单任务仓储端口。
type TaskStore interface {
	GetByID(id uint) (*domain.Task, error)
	GetByOrderItem(orderID, orderItemID uint) (*domain.Task, error)
	ListByOrderIDs(orderIDs []uint) ([]domain.Task, error)
	ListDueForPoll(now time.Time, limit int) ([]domain.Task, error)
	Create(task *domain.Task) error
	UpdateFields(id uint, updates map[string]interface{}) error
}

// ClientOpener 解密渠道 Cookie 并构造协议客户端的端口。
type ClientOpener interface {
	Open(channel *domain.Channel) (semiautoapi.Adapter, error)
	EncryptSecret(plaintext string) (string, error)
}

// OrderReader 读取本地订单与买家已提交凭证的只读端口。
type OrderReader interface {
	GetByID(orderID uint) (*OrderSnapshot, error)
}

// OrderLifecyclePort 将半自动上游充值完成状态回写到本地交付表、父子订单状态与通知队列。
type OrderLifecyclePort interface {
	DeliverOrder(orderID uint, data FulfillmentWrite, now time.Time) (bool, error)
	SyncParentStatus(parentID uint, now time.Time) (string, error)
	EnqueueStatusEmail(orderID uint, status string) error
	NotifyFulfilled(userID, notifyOrderID, leafOrderID uint)
}

// PollQueue 调度半自动任务延迟轮询的队列端口。
type PollQueue interface {
	EnqueuePoll(taskID uint, delay time.Duration) error
}
