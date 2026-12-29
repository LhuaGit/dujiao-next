package contract

import (
	"time"

	reseller "github.com/dujiao-next/internal/modules/reseller/contract"
	"github.com/dujiao-next/internal/modules/smsreceive/domain"
	"github.com/dujiao-next/internal/smsapi"
)

// ProviderStore 接码渠道仓储端口。
type ProviderStore interface {
	Create(provider *domain.Provider) error
	Update(provider *domain.Provider) error
	Delete(id uint) error
	GetByID(id uint) (*domain.Provider, error)
	List(filter ProviderListFilter) ([]domain.Provider, int64, error)
	UpdateCheckResult(id uint, balance string, ok bool, checkedAt time.Time) error
}

// BindingStore 商品/SKU 国家映射仓储端口。
type BindingStore interface {
	GetProductBinding(productID uint) (*domain.ProductBinding, error)
	ListAutoSyncProductBindings() ([]domain.ProductBinding, error)
	UpsertProductBinding(binding *domain.ProductBinding) error
	UpdateProductBindingLastSynced(id uint, syncedAt time.Time) error
	CountProductBindingsByProvider(providerID uint) (int64, error)
	ListSKUBindingsByProduct(productID uint) ([]domain.SKUBinding, error)
	GetSKUBindingByLocalSKU(localSKUID uint) (*domain.SKUBinding, error)
	UpsertSKUBindings(bindings []domain.SKUBinding) error
	DeactivateMissingSKUBindings(productBindingID uint, keepLocalSKUIDs []uint) error
}

// SessionStore 接码会话及流水仓储端口。
type SessionStore interface {
	Create(session *domain.Session) error
	GetByID(id uint) (*domain.Session, error)
	GetByOrderID(orderID uint) (*domain.Session, error)
	ListByOrderIDs(orderIDs []uint) ([]domain.Session, error)
	List(filter SessionListFilter) ([]domain.Session, int64, error)
	// TransitionStatus 条件原子更新状态（避免并发重复换号/取号/取消）。
	TransitionStatus(id uint, fromStatuses []string, toStatus string, updates map[string]interface{}) (bool, error)
	UpdateFields(id uint, updates map[string]interface{}) error
	CreateAttempt(attempt *domain.Attempt) error
	UpdateActiveAttempt(sessionID uint, handle string, updates map[string]interface{}) error
	ListAttempts(sessionID uint) ([]domain.Attempt, error)
}

// ClientOpener 按渠道配置构造协议适配器的端口。
type ClientOpener interface {
	Open(provider *domain.Provider) (smsapi.Adapter, error)
	EncryptSecret(plaintext string) (string, error)
}

// OrderReader 读取并校验订单归属的端口（复用意图：订单鉴权、租户隔离与游客凭证校验）。
type OrderReader interface {
	GetByID(orderID uint) (*OrderSnapshot, error)
	GetByUserOrderNo(tenant reseller.TenantContext, orderNo string, userID uint) (*OrderSnapshot, error)
	GetByGuestOrderNo(tenant reseller.TenantContext, orderNo, email, password string) (*OrderSnapshot, error)
}

// OrderLifecyclePort 将接码进度回写到订单交付记录与订单状态。
type OrderLifecyclePort interface {
	UpsertPendingFulfillment(orderID uint, data FulfillmentWrite, now time.Time) error
	DeliverSMSOrder(orderID uint, data FulfillmentWrite, now time.Time) (bool, error)
	SyncParentStatus(parentID uint, now time.Time) (string, error)
	EnqueueStatusEmail(orderID uint, status string) error
}

// CatalogSyncPort 负责将勾选的国家批量同步为商品 SKU（模式 A）。
type CatalogSyncPort interface {
	EnsureProductExists(productID uint) (fulfillmentType string, exists bool, err error)
	UpsertProductSKUsForSMS(productID uint, upserts []CatalogSKUUpsert) (skuIDByCode map[string]uint, err error)
}

// OrderPaidHook 支付成功后触发自动取号的窄接口（供 payment 模块依赖，无反向耦合）。
type OrderPaidHook interface {
	EnsureForOrder(orderID uint) error
}

// PreOrderValidator 下单校验阶段检查接码商品 SKU 是否已绑定有效国家。
type PreOrderValidator interface {
	ValidateSMSOrderItem(productID uint, skuID uint, quantity int) error
}
