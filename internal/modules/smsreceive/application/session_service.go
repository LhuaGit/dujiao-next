package application

import (
	"context"
	"errors"
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/dujiao-next/internal/constants"
	"github.com/dujiao-next/internal/logger"
	reseller "github.com/dujiao-next/internal/modules/reseller/contract"
	smsreceivecontract "github.com/dujiao-next/internal/modules/smsreceive/contract"
	smsreceivedomain "github.com/dujiao-next/internal/modules/smsreceive/domain"
	"github.com/dujiao-next/internal/shared/jsonmap"
	"github.com/dujiao-next/internal/shared/money"
	"github.com/dujiao-next/internal/smsapi"

	"github.com/shopspring/decimal"
)

const minPollInterval = 2 * time.Second

// SessionService 编排自动接码全生命周期：支付取号、轮询查码、保守换号、失效/取消标记。
// 严格原则：
// 1. 所有上游 HTTP 请求都在数据库事务之外执行（杜绝 SQLite 死锁）。
// 2. 换号采用保守策略：冷却时间未满禁止换号；换号前先查码，再必须取消旧号成功才能购新号。
// 3. 失效或取消仅标记 NeedsManualRefund=true，不自动退回钱包余额，由后台人工处理退款。
type SessionService struct {
	providers smsreceivecontract.ProviderStore
	bindings  smsreceivecontract.BindingStore
	sessions  smsreceivecontract.SessionStore
	orders    smsreceivecontract.OrderReader
	lifecycle smsreceivecontract.OrderLifecyclePort
	clients   smsreceivecontract.ClientOpener
	nowFn     func() time.Time
}

var _ smsreceivecontract.OrderPaidHook = (*SessionService)(nil)

func NewSessionService(
	providers smsreceivecontract.ProviderStore,
	bindings smsreceivecontract.BindingStore,
	sessions smsreceivecontract.SessionStore,
	orders smsreceivecontract.OrderReader,
	lifecycle smsreceivecontract.OrderLifecyclePort,
	clients smsreceivecontract.ClientOpener,
) *SessionService {
	return &SessionService{
		providers: providers,
		bindings:  bindings,
		sessions:  sessions,
		orders:    orders,
		lifecycle: lifecycle,
		clients:   clients,
		nowFn:     time.Now,
	}
}

func (s *SessionService) now() time.Time {
	if s.nowFn != nil {
		return s.nowFn()
	}
	return time.Now()
}

// EnsureForOrder 订单支付成功后触发：为订单内所有 sms 类型的子订单（或单订单）幂等创建接码会话并立即取号。
func (s *SessionService) EnsureForOrder(orderID uint) error {
	if orderID == 0 || s.orders == nil {
		return nil
	}
	order, err := s.orders.GetByID(orderID)
	if err != nil {
		return err
	}
	if order == nil {
		return smsreceivecontract.ErrOrderNotFound
	}
	if !isOrderPaidStatus(order.Status) {
		return nil
	}
	return s.ensureForOrderSnapshot(context.Background(), order)
}

func (s *SessionService) ensureForOrderSnapshot(ctx context.Context, order *smsreceivecontract.OrderSnapshot) error {
	if order == nil {
		return nil
	}
	targets := collectSMSOrderTargets(order)
	if len(targets) == 0 {
		return nil
	}
	var errs []error
	for i := range targets {
		target := &targets[i]
		if err := s.ensureSingleOrderSession(ctx, target); err != nil {
			logger.Warnw("sms_receive_ensure_order_failed",
				"order_id", target.ID,
				"order_no", target.OrderNo,
				"error", err,
			)
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

func (s *SessionService) ensureSingleOrderSession(ctx context.Context, order *smsreceivecontract.OrderSnapshot) error {
	existing, err := s.sessions.GetByOrderID(order.ID)
	if err != nil {
		return err
	}
	if existing != nil {
		// 若会话卡在 pending（例如建会话后尚未完成初始取号），利用原子状态抢占安全兜底，但不自动重试已失败的会话。
		if existing.Status == constants.SMSSessionStatusPending {
			binding, _ := s.bindings.GetProductBinding(existing.ProductID)
			skuBinding, _ := s.bindings.GetSKUBindingByLocalSKU(existing.SKUID)
			_, acqErr := s.acquireNumberWithFrom(ctx, existing, binding, skuBinding, []string{constants.SMSSessionStatusPending})
			return acqErr
		}
		return nil
	}
	smsItem := firstSMSItem(order.Items)
	if smsItem == nil {
		return nil
	}
	binding, err := s.bindings.GetProductBinding(smsItem.ProductID)
	if err != nil {
		return err
	}
	if binding == nil {
		return smsreceivecontract.ErrBindingNotFound
	}
	skuBinding, err := s.bindings.GetSKUBindingByLocalSKU(smsItem.SKUID)
	if err != nil {
		return err
	}
	if skuBinding == nil {
		return smsreceivecontract.ErrSKUBindingNotFound
	}

	now := s.now()
	session := &smsreceivedomain.Session{
		OrderID:         order.ID,
		OrderNo:         order.OrderNo,
		ProductID:       smsItem.ProductID,
		SKUID:           smsItem.SKUID,
		ProviderID:      binding.ProviderID,
		ServiceCode:     binding.ServiceCode,
		CountryCode:     skuBinding.CountryCode,
		CountryName:     skuBinding.CountryName,
		CountryNameZH:   skuBinding.CountryNameZH,
		Status:          constants.SMSSessionStatusPending,
		MaxSwitches:     binding.MaxSwitches,
		CooldownSeconds: binding.CooldownSeconds,
		TimeoutSeconds:  binding.TimeoutSeconds,
		CreatedAt:       now,
		UpdatedAt:       now,
	}
	if err := s.sessions.Create(session); err != nil {
		// 并发重复创建时直接读取已创建记录
		if reload, loadErr := s.sessions.GetByOrderID(order.ID); loadErr == nil && reload != nil {
			return nil
		}
		return err
	}

	_, err = s.acquireNumberWithFrom(ctx, session, binding, skuBinding, []string{constants.SMSSessionStatusPending})
	return err
}

func (s *SessionService) acquireNumberWithFrom(
	ctx context.Context,
	session *smsreceivedomain.Session,
	binding *smsreceivedomain.ProductBinding,
	skuBinding *smsreceivedomain.SKUBinding,
	allowedFrom []string,
) (*smsreceivedomain.Session, error) {
	// 原子抢占 allowedFrom -> switching，避免并发重复向上游买号。
	claimed, err := s.sessions.TransitionStatus(
		session.ID,
		allowedFrom,
		constants.SMSSessionStatusSwitching,
		map[string]interface{}{"last_error": ""},
	)
	if err != nil {
		return nil, err
	}
	if !claimed {
		return s.sessions.GetByID(session.ID)
	}

	provider, err := s.providers.GetByID(session.ProviderID)
	if err != nil || provider == nil || provider.Status != constants.SMSProviderStatusActive {
		errMsg := "sms provider unavailable"
		if err != nil {
			errMsg = err.Error()
		}
		_ = s.markAcquireFailed(session.ID, errMsg)
		return s.sessions.GetByID(session.ID)
	}
	adapter, err := s.clients.Open(provider)
	if err != nil {
		_ = s.markAcquireFailed(session.ID, err.Error())
		return s.sessions.GetByID(session.ID)
	}

	minPrice := ""
	bindingMaxPrice := ""
	switchThreshold := 0
	if binding != nil {
		minPrice = binding.MinPrice
		bindingMaxPrice = binding.MaxPrice
		switchThreshold = binding.SwitchCountryThreshold
	}
	providerIDs := ""
	skuMaxUpstream := decimal.Zero
	var backups []BackupCountryCandidate
	if skuBinding != nil {
		providerIDs = skuBinding.ProviderIDs
		skuMaxUpstream = skuBinding.MaxUpstreamPrice
		if switchThreshold > 0 {
			backups = ParseBackupCountries(skuBinding.BackupCountriesJSON)
		}
	}
	maxPrice := ResolveEffectiveMaxPrice(bindingMaxPrice, skuMaxUpstream)

	primaryTarget := BackupCountryCandidate{
		CountryCode:   session.CountryCode,
		CountryName:   session.CountryName,
		CountryNameZH: session.CountryNameZH,
		ProviderIDs:   providerIDs,
	}
	tryList := []BackupCountryCandidate{primaryTarget}
	for _, b := range backups {
		if b.CountryCode != "" && b.CountryCode != primaryTarget.CountryCode {
			tryList = append(tryList, b)
		}
	}

	act, chosenTarget, err := acquireWithFailover(ctx, adapter, session.ServiceCode, minPrice, maxPrice, tryList)
	if err != nil {
		_ = s.markAcquireFailed(session.ID, err.Error())
		return s.sessions.GetByID(session.ID)
	}

	now := s.now()
	expiresAt := now.Add(time.Duration(normalizeTimeout(session.TimeoutSeconds)) * time.Second)
	cost := parseMoneyString(act.Price)

	attempts, _ := s.sessions.ListAttempts(session.ID)
	seq := len(attempts) + 1
	_ = s.sessions.CreateAttempt(&smsreceivedomain.Attempt{
		SessionID:     session.ID,
		Sequence:      seq,
		RemoteHandle:  act.Handle,
		PhoneNumber:   act.Phone,
		CountryCode:   chosenTarget.CountryCode,
		UpstreamPrice: cost,
		Status:        constants.SMSAttemptStatusActive,
		AcquiredAt:    now,
		CreatedAt:     now,
		UpdatedAt:     now,
	})

	if _, err := s.sessions.TransitionStatus(
		session.ID,
		[]string{constants.SMSSessionStatusSwitching},
		constants.SMSSessionStatusWaitingCode,
		map[string]interface{}{
			"country_code":        chosenTarget.CountryCode,
			"country_name":        chosenTarget.CountryName,
			"country_name_zh":     chosenTarget.CountryNameZH,
			"current_handle":      act.Handle,
			"current_phone":       act.Phone,
			"upstream_cost":       cost,
			"needs_manual_refund": false,
			"last_error":          "",
			"acquired_at":         &now,
			"expires_at":          &expiresAt,
			"updated_at":          now,
		},
	); err != nil {
		return nil, err
	}

	updated, err := s.sessions.GetByID(session.ID)
	if err != nil {
		return nil, err
	}
	s.syncPendingFulfillment(updated, now)
	return updated, nil
}

// acquireWithFailover 按排好序的国家队列依次取号（单次最多尝试 3 个不重复国家）：
// 仅在收到 ErrNoNumbers（该国暂时无号）时平滑容灾至下一个备用国家；余额不足/鉴权失败等致命错误立即返回。
func acquireWithFailover(
	ctx context.Context,
	adapter smsapi.Adapter,
	serviceCode string,
	minPrice string,
	maxPrice string,
	tryList []BackupCountryCandidate,
) (*smsapi.Activation, BackupCountryCandidate, error) {
	const maxCountryAttempts = 3
	limit := len(tryList)
	if limit > maxCountryAttempts {
		limit = maxCountryAttempts
	}
	var lastErr error
	var lastTarget BackupCountryCandidate
	for i := 0; i < limit; i++ {
		target := tryList[i]
		lastTarget = target
		callCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
		act, err := adapter.AcquireNumber(callCtx, smsapi.AcquireRequest{
			ServiceCode: serviceCode,
			CountryID:   target.CountryCode,
			MinPrice:    minPrice,
			MaxPrice:    maxPrice,
			ProviderIDs: target.ProviderIDs,
		})
		cancel()
		if err == nil && act != nil {
			return act, target, nil
		}
		lastErr = err
		if !errors.Is(err, smsapi.ErrNoNumbers) {
			break
		}
	}
	if lastErr == nil {
		lastErr = smsapi.ErrNoNumbers
	}
	return nil, lastTarget, lastErr
}

func (s *SessionService) markAcquireFailed(sessionID uint, errMsg string) error {
	now := s.now()
	_, err := s.sessions.TransitionStatus(
		sessionID,
		[]string{constants.SMSSessionStatusSwitching},
		constants.SMSSessionStatusFailed,
		map[string]interface{}{
			"needs_manual_refund": true,
			"last_error":          truncateText(errMsg, 500),
			"updated_at":          now,
		},
	)
	return err
}

// GetOrderSessionsForUser 获取会员订单下的全部接码会话视图（已支付且尚未建会话时会惰性触发取号）。
func (s *SessionService) GetOrderSessionsForUser(ctx context.Context, tenant reseller.TenantContext, orderNo string, userID uint) ([]smsreceivecontract.SessionView, error) {
	order, err := s.orders.GetByUserOrderNo(tenant, strings.TrimSpace(orderNo), userID)
	if err != nil {
		return nil, err
	}
	if order == nil {
		return nil, smsreceivecontract.ErrOrderNotFound
	}
	return s.loadOrderSessionViews(ctx, order)
}

// GetOrderSessionsForGuest 获取游客订单下的全部接码会话视图。
func (s *SessionService) GetOrderSessionsForGuest(ctx context.Context, tenant reseller.TenantContext, orderNo, email, password string) ([]smsreceivecontract.SessionView, error) {
	order, err := s.orders.GetByGuestOrderNo(tenant, strings.TrimSpace(orderNo), email, password)
	if err != nil {
		return nil, err
	}
	if order == nil {
		return nil, smsreceivecontract.ErrOrderNotFound
	}
	return s.loadOrderSessionViews(ctx, order)
}

func (s *SessionService) loadOrderSessionViews(ctx context.Context, order *smsreceivecontract.OrderSnapshot) ([]smsreceivecontract.SessionView, error) {
	targets := collectSMSOrderTargets(order)
	if len(targets) == 0 {
		return []smsreceivecontract.SessionView{}, nil
	}
	if isOrderPaidStatus(order.Status) {
		_ = s.ensureForOrderSnapshot(ctx, order)
	}
	orderIDs := make([]uint, 0, len(targets))
	for _, t := range targets {
		orderIDs = append(orderIDs, t.ID)
	}
	sessions, err := s.sessions.ListByOrderIDs(orderIDs)
	if err != nil {
		return nil, err
	}
	now := s.now()
	views := make([]smsreceivecontract.SessionView, 0, len(sessions))
	for i := range sessions {
		sess := &sessions[i]
		if sess.Status == constants.SMSSessionStatusWaitingCode && isSessionExpired(sess, now) {
			if expired, expErr := s.expireSession(ctx, sess); expErr == nil && expired != nil {
				sess = expired
			}
		}
		views = append(views, s.ToSessionView(sess, now))
	}
	return views, nil
}

// PollSessionForUser 会员轮询验证码。
func (s *SessionService) PollSessionForUser(ctx context.Context, tenant reseller.TenantContext, orderNo string, userID uint, sessionID uint) (*smsreceivecontract.SessionView, error) {
	order, err := s.orders.GetByUserOrderNo(tenant, strings.TrimSpace(orderNo), userID)
	if err != nil {
		return nil, err
	}
	if order == nil {
		return nil, smsreceivecontract.ErrOrderNotFound
	}
	if !isOrderPaidStatus(order.Status) {
		return nil, smsreceivecontract.ErrSessionNotActive
	}
	sess, err := s.resolveOrderOwnedSession(order, sessionID)
	if err != nil {
		return nil, err
	}
	updated, err := s.pollSessionInternal(ctx, sess)
	if err != nil {
		return nil, err
	}
	view := s.ToSessionView(updated, s.now())
	return &view, nil
}

// PollSessionForGuest 游客轮询验证码。
func (s *SessionService) PollSessionForGuest(ctx context.Context, tenant reseller.TenantContext, orderNo, email, password string, sessionID uint) (*smsreceivecontract.SessionView, error) {
	order, err := s.orders.GetByGuestOrderNo(tenant, strings.TrimSpace(orderNo), email, password)
	if err != nil {
		return nil, err
	}
	if order == nil {
		return nil, smsreceivecontract.ErrOrderNotFound
	}
	if !isOrderPaidStatus(order.Status) {
		return nil, smsreceivecontract.ErrSessionNotActive
	}
	sess, err := s.resolveOrderOwnedSession(order, sessionID)
	if err != nil {
		return nil, err
	}
	updated, err := s.pollSessionInternal(ctx, sess)
	if err != nil {
		return nil, err
	}
	view := s.ToSessionView(updated, s.now())
	return &view, nil
}

// AdminPollSession 后台手动查询一次验证码。
func (s *SessionService) AdminPollSession(ctx context.Context, sessionID uint) (*smsreceivedomain.Session, error) {
	sess, err := s.sessions.GetByID(sessionID)
	if err != nil {
		return nil, err
	}
	if sess == nil {
		return nil, smsreceivecontract.ErrSessionNotFound
	}
	return s.pollSessionInternal(ctx, sess)
}

func (s *SessionService) pollSessionInternal(ctx context.Context, sess *smsreceivedomain.Session) (*smsreceivedomain.Session, error) {
	if sess == nil {
		return nil, smsreceivecontract.ErrSessionNotFound
	}
	now := s.now()
	if sess.Status != constants.SMSSessionStatusWaitingCode {
		return sess, nil
	}
	if isSessionExpired(sess, now) {
		return s.expireSession(ctx, sess)
	}
	// 节流：距离上次轮询不足 minPollInterval 直接返回当前状态，保护上游限流
	if sess.LastPolledAt != nil && now.Sub(*sess.LastPolledAt) < minPollInterval {
		return sess, nil
	}

	adapter, err := s.openProviderAdapter(sess.ProviderID)
	if err != nil {
		return nil, err
	}

	callCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	statusRes, err := adapter.GetStatus(callCtx, sess.CurrentHandle)
	if err != nil {
		_ = s.sessions.UpdateFields(sess.ID, map[string]interface{}{
			"last_polled_at": &now,
			"last_error":     truncateText(err.Error(), 500),
		})
		return nil, mapUpstreamError(err)
	}

	switch statusRes.State {
	case smsapi.StatusOK, smsapi.StatusWaitRetry:
		code := strings.TrimSpace(statusRes.Code)
		if code != "" {
			// Poll 只允许从 waiting_code 流转到 completed，绝不抢占正在执行 switch/cancel 的会话。
			return s.finalizeWithCode(ctx, adapter, sess, code, statusRes.RawText, []string{constants.SMSSessionStatusWaitingCode})
		}
		_ = s.sessions.UpdateFields(sess.ID, map[string]interface{}{
			"last_polled_at": &now,
			"last_error":     "",
		})
		return s.sessions.GetByID(sess.ID)
	case smsapi.StatusCanceled:
		return s.markExternallyCanceled(sess, now)
	default:
		_ = s.sessions.UpdateFields(sess.ID, map[string]interface{}{
			"last_polled_at": &now,
			"last_error":     "",
		})
		return s.sessions.GetByID(sess.ID)
	}
}

func (s *SessionService) finalizeWithCode(
	ctx context.Context,
	adapter smsapi.Adapter,
	sess *smsreceivedomain.Session,
	code string,
	rawText string,
	allowedFrom []string,
) (*smsreceivedomain.Session, error) {
	now := s.now()
	if strings.TrimSpace(rawText) == "" {
		rawText = code
	}

	// 原子更新会话状态为 completed，防止并发 poll / switch 竞争。
	ok, err := s.sessions.TransitionStatus(
		sess.ID,
		allowedFrom,
		constants.SMSSessionStatusCompleted,
		map[string]interface{}{
			"code":                code,
			"raw_text":            rawText,
			"needs_manual_refund": false,
			"last_error":          "",
			"last_polled_at":      &now,
			"completed_at":        &now,
		},
	)
	if err != nil {
		return nil, err
	}
	if !ok {
		return s.sessions.GetByID(sess.ID)
	}

	_ = s.sessions.UpdateActiveAttempt(sess.ID, sess.CurrentHandle, map[string]interface{}{
		"status":    constants.SMSAttemptStatusCompleted,
		"code":      code,
		"raw_text":  rawText,
		"closed_at": &now,
	})

	// 通知上游完成激活（最佳努力，不影响已收到的验证码交付）
	if adapter != nil && strings.TrimSpace(sess.CurrentHandle) != "" {
		completeCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
		_ = adapter.Complete(completeCtx, sess.CurrentHandle)
		cancel()
	}

	updated, err := s.sessions.GetByID(sess.ID)
	if err != nil {
		return nil, err
	}
	s.deliverOrderWithCode(updated, now)
	return updated, nil
}

// SwitchNumberForUser 会员保守换号。
func (s *SessionService) SwitchNumberForUser(ctx context.Context, tenant reseller.TenantContext, orderNo string, userID uint, sessionID uint) (*smsreceivecontract.SessionView, error) {
	order, err := s.orders.GetByUserOrderNo(tenant, strings.TrimSpace(orderNo), userID)
	if err != nil {
		return nil, err
	}
	if order == nil {
		return nil, smsreceivecontract.ErrOrderNotFound
	}
	if !isOrderPaidStatus(order.Status) {
		return nil, smsreceivecontract.ErrSessionNotActive
	}
	sess, err := s.resolveOrderOwnedSession(order, sessionID)
	if err != nil {
		return nil, err
	}
	updated, err := s.switchNumberInternal(ctx, sess)
	if err != nil {
		return nil, err
	}
	view := s.ToSessionView(updated, s.now())
	return &view, nil
}

// SwitchNumberForGuest 游客保守换号。
func (s *SessionService) SwitchNumberForGuest(ctx context.Context, tenant reseller.TenantContext, orderNo, email, password string, sessionID uint) (*smsreceivecontract.SessionView, error) {
	order, err := s.orders.GetByGuestOrderNo(tenant, strings.TrimSpace(orderNo), email, password)
	if err != nil {
		return nil, err
	}
	if order == nil {
		return nil, smsreceivecontract.ErrOrderNotFound
	}
	if !isOrderPaidStatus(order.Status) {
		return nil, smsreceivecontract.ErrSessionNotActive
	}
	sess, err := s.resolveOrderOwnedSession(order, sessionID)
	if err != nil {
		return nil, err
	}
	updated, err := s.switchNumberInternal(ctx, sess)
	if err != nil {
		return nil, err
	}
	view := s.ToSessionView(updated, s.now())
	return &view, nil
}

// switchNumberInternal 保守换号核心状态机：
// 1. 校验未收码、未超次数、已过冷却期；
// 2. 原子置为 switching 防止双击并发；
// 3. 换号前先查一次上游 GetStatus——如果刚好收到验证码，立即交付验证码而不换号；
// 4. 必须先调用上游 Cancel 并返回成功（ACCESS_CANCEL）；若返回 EARLY_CANCEL_DENIED 或失败，恢复 waiting_code 绝不买新号；
// 5. 仅在旧号确认取消成功后，才购买同国家新号。
func (s *SessionService) switchNumberInternal(ctx context.Context, sess *smsreceivedomain.Session) (*smsreceivedomain.Session, error) {
	if sess == nil {
		return nil, smsreceivecontract.ErrSessionNotFound
	}
	if sess.Status == constants.SMSSessionStatusCompleted {
		return nil, smsreceivecontract.ErrCodeAlreadyReceived
	}
	if sess.Status == constants.SMSSessionStatusSwitching {
		return nil, smsreceivecontract.ErrSessionSwitching
	}
	if sess.Status != constants.SMSSessionStatusWaitingCode {
		return nil, smsreceivecontract.ErrSessionNotActive
	}
	now := s.now()
	if isSessionExpired(sess, now) {
		_, _ = s.expireSession(ctx, sess)
		return nil, smsreceivecontract.ErrSessionNotActive
	}
	if sess.SwitchCount >= sess.MaxSwitches {
		return nil, smsreceivecontract.ErrSwitchLimitExceeded
	}
	if cooldownRemainingSeconds(sess, now) > 0 {
		return nil, smsreceivecontract.ErrCooldownNotElapsed
	}

	claimed, err := s.sessions.TransitionStatus(
		sess.ID,
		[]string{constants.SMSSessionStatusWaitingCode},
		constants.SMSSessionStatusSwitching,
		map[string]interface{}{"last_error": ""},
	)
	if err != nil {
		return nil, err
	}
	if !claimed {
		return nil, smsreceivecontract.ErrSessionSwitching
	}

	revertToWaiting := func(reason string) {
		_, _ = s.sessions.TransitionStatus(
			sess.ID,
			[]string{constants.SMSSessionStatusSwitching},
			constants.SMSSessionStatusWaitingCode,
			map[string]interface{}{"last_error": truncateText(reason, 500)},
		)
	}

	adapter, err := s.openProviderAdapter(sess.ProviderID)
	if err != nil {
		revertToWaiting(err.Error())
		return nil, err
	}

	// Step A: 先查码，避免旧号刚好出码而被白取消。
	checkCtx, cancelCheck := context.WithTimeout(ctx, 15*time.Second)
	statusRes, statusErr := adapter.GetStatus(checkCtx, sess.CurrentHandle)
	cancelCheck()
	if statusErr == nil && statusRes != nil &&
		(statusRes.State == smsapi.StatusOK || statusRes.State == smsapi.StatusWaitRetry) &&
		strings.TrimSpace(statusRes.Code) != "" {
		return s.finalizeWithCode(ctx, adapter, sess, strings.TrimSpace(statusRes.Code), statusRes.RawText, []string{constants.SMSSessionStatusSwitching})
	}

	// Step B: 保守策略核心——必须先取消旧号成功才能购新号。
	cancelCtx, cancelCancel := context.WithTimeout(ctx, 15*time.Second)
	cancelErr := adapter.Cancel(cancelCtx, sess.CurrentHandle)
	cancelCancel()
	if cancelErr != nil {
		mapped := mapUpstreamError(cancelErr)
		revertToWaiting(cancelErr.Error())
		return nil, mapped
	}

	// 旧号已确认被上游释放，记录旧流水已取消。
	closedAt := s.now()
	_ = s.sessions.UpdateActiveAttempt(sess.ID, sess.CurrentHandle, map[string]interface{}{
		"status":    constants.SMSAttemptStatusCanceled,
		"closed_at": &closedAt,
	})

	// Step C: 购买新号（达到同国失败阈值自动切换高成功率备用国家，同时严格执行毛利保护上限）。
	binding, _ := s.bindings.GetProductBinding(sess.ProductID)
	skuBinding, _ := s.bindings.GetSKUBindingByLocalSKU(sess.SKUID)

	minPrice := ""
	bindingMaxPrice := ""
	switchThreshold := 0
	if binding != nil {
		minPrice = binding.MinPrice
		bindingMaxPrice = binding.MaxPrice
		switchThreshold = binding.SwitchCountryThreshold
	}
	currentProviderIDs := ""
	skuMaxUpstream := decimal.Zero
	var backups []BackupCountryCandidate
	if skuBinding != nil {
		if strings.TrimSpace(skuBinding.CountryCode) == strings.TrimSpace(sess.CountryCode) {
			currentProviderIDs = skuBinding.ProviderIDs
		}
		skuMaxUpstream = skuBinding.MaxUpstreamPrice
		if switchThreshold > 0 {
			// 把当前 SKU 主国家与预计算备用国家共同纳入候选池，确保切出后也能按轮次均衡轮转
			if strings.TrimSpace(skuBinding.CountryCode) != "" && strings.TrimSpace(skuBinding.CountryCode) != strings.TrimSpace(sess.CountryCode) {
				backups = append(backups, BackupCountryCandidate{
					CountryCode:   skuBinding.CountryCode,
					CountryName:   skuBinding.CountryName,
					CountryNameZH: skuBinding.CountryNameZH,
					ProviderIDs:   skuBinding.ProviderIDs,
				})
			}
			backups = append(backups, ParseBackupCountries(skuBinding.BackupCountriesJSON)...)
		}
	}
	effectiveMaxPrice := ResolveEffectiveMaxPrice(bindingMaxPrice, skuMaxUpstream)

	attempts, _ := s.sessions.ListAttempts(sess.ID)
	attemptCodes := make([]string, 0, len(attempts))
	for _, att := range attempts {
		attemptCodes = append(attemptCodes, att.CountryCode)
	}
	currentTarget := BackupCountryCandidate{
		CountryCode:   sess.CountryCode,
		CountryName:   sess.CountryName,
		CountryNameZH: sess.CountryNameZH,
		ProviderIDs:   currentProviderIDs,
	}
	tryList := PlanSwitchCountries(currentTarget, backups, attemptCodes, switchThreshold)

	act, chosenTarget, acqErr := acquireWithFailover(ctx, adapter, sess.ServiceCode, minPrice, effectiveMaxPrice, tryList)
	if acqErr != nil {
		// 旧号已经退掉，但新号购买失败（如暂时无号）：标记失效待人工处理退款，避免白扣费。
		_, _ = s.sessions.TransitionStatus(
			sess.ID,
			[]string{constants.SMSSessionStatusSwitching},
			constants.SMSSessionStatusFailed,
			map[string]interface{}{
				"current_handle":      "",
				"needs_manual_refund": true,
				"last_error":          truncateText(acqErr.Error(), 500),
			},
		)
		return nil, mapUpstreamError(acqErr)
	}

	acqNow := s.now()
	expiresAt := acqNow.Add(time.Duration(normalizeTimeout(sess.TimeoutSeconds)) * time.Second)
	cost := parseMoneyString(act.Price)

	seq := len(attempts) + 1
	_ = s.sessions.CreateAttempt(&smsreceivedomain.Attempt{
		SessionID:     sess.ID,
		Sequence:      seq,
		RemoteHandle:  act.Handle,
		PhoneNumber:   act.Phone,
		CountryCode:   chosenTarget.CountryCode,
		UpstreamPrice: cost,
		Status:        constants.SMSAttemptStatusActive,
		AcquiredAt:    acqNow,
		CreatedAt:     acqNow,
		UpdatedAt:     acqNow,
	})

	if _, err := s.sessions.TransitionStatus(
		sess.ID,
		[]string{constants.SMSSessionStatusSwitching},
		constants.SMSSessionStatusWaitingCode,
		map[string]interface{}{
			"country_code":        chosenTarget.CountryCode,
			"country_name":        chosenTarget.CountryName,
			"country_name_zh":     chosenTarget.CountryNameZH,
			"current_handle":      act.Handle,
			"current_phone":       act.Phone,
			"upstream_cost":       cost,
			"switch_count":        sess.SwitchCount + 1,
			"needs_manual_refund": false,
			"last_error":          "",
			"acquired_at":         &acqNow,
			"last_polled_at":      nil,
			"expires_at":          &expiresAt,
			"updated_at":          acqNow,
		},
	); err != nil {
		return nil, err
	}

	updated, err := s.sessions.GetByID(sess.ID)
	if err != nil {
		return nil, err
	}
	s.syncPendingFulfillment(updated, acqNow)
	return updated, nil
}

// CancelSessionForUser 会员取消当前未收码会话（满冷却期 + 上游取消成功，仅标记待人工退款）。
func (s *SessionService) CancelSessionForUser(ctx context.Context, tenant reseller.TenantContext, orderNo string, userID uint, sessionID uint) (*smsreceivecontract.SessionView, error) {
	order, err := s.orders.GetByUserOrderNo(tenant, strings.TrimSpace(orderNo), userID)
	if err != nil {
		return nil, err
	}
	if order == nil {
		return nil, smsreceivecontract.ErrOrderNotFound
	}
	if !isOrderPaidStatus(order.Status) {
		return nil, smsreceivecontract.ErrSessionNotActive
	}
	sess, err := s.resolveOrderOwnedSession(order, sessionID)
	if err != nil {
		return nil, err
	}
	updated, err := s.cancelSessionInternal(ctx, sess, true)
	if err != nil {
		return nil, err
	}
	view := s.ToSessionView(updated, s.now())
	return &view, nil
}

// CancelSessionForGuest 游客取消当前未收码会话。
func (s *SessionService) CancelSessionForGuest(ctx context.Context, tenant reseller.TenantContext, orderNo, email, password string, sessionID uint) (*smsreceivecontract.SessionView, error) {
	order, err := s.orders.GetByGuestOrderNo(tenant, strings.TrimSpace(orderNo), email, password)
	if err != nil {
		return nil, err
	}
	if order == nil {
		return nil, smsreceivecontract.ErrOrderNotFound
	}
	if !isOrderPaidStatus(order.Status) {
		return nil, smsreceivecontract.ErrSessionNotActive
	}
	sess, err := s.resolveOrderOwnedSession(order, sessionID)
	if err != nil {
		return nil, err
	}
	updated, err := s.cancelSessionInternal(ctx, sess, true)
	if err != nil {
		return nil, err
	}
	view := s.ToSessionView(updated, s.now())
	return &view, nil
}

// AdminCancelSession 后台取消接码会话（依然校验上游取消结果，仅标记待人工退款）。
func (s *SessionService) AdminCancelSession(ctx context.Context, sessionID uint) (*smsreceivedomain.Session, error) {
	sess, err := s.sessions.GetByID(sessionID)
	if err != nil {
		return nil, err
	}
	if sess == nil {
		return nil, smsreceivecontract.ErrSessionNotFound
	}
	return s.cancelSessionInternal(ctx, sess, false)
}

func (s *SessionService) cancelSessionInternal(ctx context.Context, sess *smsreceivedomain.Session, enforceCooldown bool) (*smsreceivedomain.Session, error) {
	if sess == nil {
		return nil, smsreceivecontract.ErrSessionNotFound
	}
	if sess.Status == constants.SMSSessionStatusCompleted {
		return nil, smsreceivecontract.ErrCodeAlreadyReceived
	}
	if sess.Status == constants.SMSSessionStatusSwitching {
		return nil, smsreceivecontract.ErrSessionSwitching
	}
	if sess.Status != constants.SMSSessionStatusWaitingCode {
		return nil, smsreceivecontract.ErrSessionNotActive
	}
	now := s.now()
	if enforceCooldown && cooldownRemainingSeconds(sess, now) > 0 {
		return nil, smsreceivecontract.ErrCooldownNotElapsed
	}

	claimed, err := s.sessions.TransitionStatus(
		sess.ID,
		[]string{constants.SMSSessionStatusWaitingCode},
		constants.SMSSessionStatusSwitching,
		map[string]interface{}{"last_error": ""},
	)
	if err != nil {
		return nil, err
	}
	if !claimed {
		return nil, smsreceivecontract.ErrSessionSwitching
	}
	revertToWaiting := func(reason string) {
		_, _ = s.sessions.TransitionStatus(
			sess.ID,
			[]string{constants.SMSSessionStatusSwitching},
			constants.SMSSessionStatusWaitingCode,
			map[string]interface{}{"last_error": truncateText(reason, 500)},
		)
	}

	adapter, err := s.openProviderAdapter(sess.ProviderID)
	if err != nil {
		revertToWaiting(err.Error())
		return nil, err
	}

	// 取消前先查码，若刚好出码则直接交付
	checkCtx, cancelCheck := context.WithTimeout(ctx, 15*time.Second)
	statusRes, statusErr := adapter.GetStatus(checkCtx, sess.CurrentHandle)
	cancelCheck()
	if statusErr == nil && statusRes != nil &&
		(statusRes.State == smsapi.StatusOK || statusRes.State == smsapi.StatusWaitRetry) &&
		strings.TrimSpace(statusRes.Code) != "" {
		return s.finalizeWithCode(ctx, adapter, sess, strings.TrimSpace(statusRes.Code), statusRes.RawText, []string{constants.SMSSessionStatusSwitching})
	}

	cancelCtx, cancelCancel := context.WithTimeout(ctx, 15*time.Second)
	cancelErr := adapter.Cancel(cancelCtx, sess.CurrentHandle)
	cancelCancel()
	if cancelErr != nil {
		revertToWaiting(cancelErr.Error())
		return nil, mapUpstreamError(cancelErr)
	}

	closedAt := s.now()
	_ = s.sessions.UpdateActiveAttempt(sess.ID, sess.CurrentHandle, map[string]interface{}{
		"status":    constants.SMSAttemptStatusCanceled,
		"closed_at": &closedAt,
	})
	// 仅标记失效与待人工退款，不自动退回钱包
	if _, err := s.sessions.TransitionStatus(
		sess.ID,
		[]string{constants.SMSSessionStatusSwitching},
		constants.SMSSessionStatusCanceled,
		map[string]interface{}{
			"needs_manual_refund": true,
			"last_error":          "",
			"updated_at":          closedAt,
		},
	); err != nil {
		return nil, err
	}
	return s.sessions.GetByID(sess.ID)
}

// AdminRetryAcquire 后台对取号失败或待取号的会话重新发起取号。
func (s *SessionService) AdminRetryAcquire(ctx context.Context, sessionID uint) (*smsreceivedomain.Session, error) {
	sess, err := s.sessions.GetByID(sessionID)
	if err != nil {
		return nil, err
	}
	if sess == nil {
		return nil, smsreceivecontract.ErrSessionNotFound
	}
	if sess.Status != constants.SMSSessionStatusFailed && sess.Status != constants.SMSSessionStatusPending {
		return nil, smsreceivecontract.ErrSessionNotActive
	}
	binding, _ := s.bindings.GetProductBinding(sess.ProductID)
	skuBinding, _ := s.bindings.GetSKUBindingByLocalSKU(sess.SKUID)
	return s.acquireNumberWithFrom(ctx, sess, binding, skuBinding, []string{constants.SMSSessionStatusPending, constants.SMSSessionStatusFailed})
}

func (s *SessionService) AdminListSessions(filter smsreceivecontract.SessionListFilter) ([]smsreceivedomain.Session, int64, error) {
	return s.sessions.List(filter)
}

func (s *SessionService) AdminGetSession(sessionID uint) (*smsreceivedomain.Session, error) {
	sess, err := s.sessions.GetByID(sessionID)
	if err != nil {
		return nil, err
	}
	if sess == nil {
		return nil, smsreceivecontract.ErrSessionNotFound
	}
	return sess, nil
}

func (s *SessionService) expireSession(ctx context.Context, sess *smsreceivedomain.Session) (*smsreceivedomain.Session, error) {
	now := s.now()
	// 先原子抢占 waiting_code -> expired，确保并发场景下仅单个协程通知上游释放号码。
	ok, err := s.sessions.TransitionStatus(
		sess.ID,
		[]string{constants.SMSSessionStatusWaitingCode},
		constants.SMSSessionStatusExpired,
		map[string]interface{}{
			"needs_manual_refund": true,
			"updated_at":          now,
		},
	)
	if err != nil {
		return nil, err
	}
	if ok {
		_ = s.sessions.UpdateActiveAttempt(sess.ID, sess.CurrentHandle, map[string]interface{}{
			"status":    constants.SMSAttemptStatusExpired,
			"closed_at": &now,
		})
		// 最佳努力通知上游释放过期号
		if strings.TrimSpace(sess.CurrentHandle) != "" {
			if adapter, openErr := s.openProviderAdapter(sess.ProviderID); openErr == nil {
				cancelCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
				_ = adapter.Cancel(cancelCtx, sess.CurrentHandle)
				cancel()
			}
		}
	}
	return s.sessions.GetByID(sess.ID)
}

func (s *SessionService) markExternallyCanceled(sess *smsreceivedomain.Session, now time.Time) (*smsreceivedomain.Session, error) {
	ok, err := s.sessions.TransitionStatus(
		sess.ID,
		[]string{constants.SMSSessionStatusWaitingCode},
		constants.SMSSessionStatusCanceled,
		map[string]interface{}{
			"needs_manual_refund": true,
			"last_polled_at":      &now,
			"updated_at":          now,
		},
	)
	if err != nil {
		return nil, err
	}
	if ok {
		_ = s.sessions.UpdateActiveAttempt(sess.ID, sess.CurrentHandle, map[string]interface{}{
			"status":    constants.SMSAttemptStatusCanceled,
			"closed_at": &now,
		})
	}
	return s.sessions.GetByID(sess.ID)
}

func (s *SessionService) syncPendingFulfillment(sess *smsreceivedomain.Session, now time.Time) {
	if s.lifecycle == nil || sess == nil {
		return
	}
	countryLabel := sess.CountryNameZH
	if countryLabel == "" {
		countryLabel = sess.CountryName
	}
	payload := fmt.Sprintf("Phone: %s", sess.CurrentPhone)
	_ = s.lifecycle.UpsertPendingFulfillment(sess.OrderID, smsreceivecontract.FulfillmentWrite{
		Status:  constants.FulfillmentStatusPending,
		Payload: payload,
		DeliveryData: jsonmap.JSON{
			"phone":        sess.CurrentPhone,
			"country_code": sess.CountryCode,
			"country":      countryLabel,
			"service_code": sess.ServiceCode,
			"sms_status":   sess.Status,
		},
	}, now)
}

func (s *SessionService) deliverOrderWithCode(sess *smsreceivedomain.Session, now time.Time) {
	if s.lifecycle == nil || sess == nil {
		return
	}
	countryLabel := sess.CountryNameZH
	if countryLabel == "" {
		countryLabel = sess.CountryName
	}
	payload := fmt.Sprintf("Phone: %s\nCode: %s", sess.CurrentPhone, sess.Code)
	if raw := strings.TrimSpace(sess.RawText); raw != "" && raw != sess.Code {
		payload += "\nSMS: " + raw
	}
	delivered, err := s.lifecycle.DeliverSMSOrder(sess.OrderID, smsreceivecontract.FulfillmentWrite{
		Status:  constants.FulfillmentStatusDelivered,
		Payload: payload,
		DeliveryData: jsonmap.JSON{
			"phone":        sess.CurrentPhone,
			"code":         sess.Code,
			"raw_text":     sess.RawText,
			"country_code": sess.CountryCode,
			"country":      countryLabel,
			"service_code": sess.ServiceCode,
			"sms_status":   sess.Status,
		},
		DeliveredAt: &now,
	}, now)
	if err != nil {
		logger.Warnw("sms_receive_deliver_order_failed", "session_id", sess.ID, "order_id", sess.OrderID, "error", err)
		return
	}
	if !delivered {
		return
	}

	order, orderErr := s.orders.GetByID(sess.OrderID)
	if orderErr != nil || order == nil {
		return
	}
	if order.ParentID != nil && *order.ParentID > 0 {
		parentStatus, syncErr := s.lifecycle.SyncParentStatus(*order.ParentID, now)
		if syncErr == nil && parentStatus != constants.OrderStatusCanceled {
			if parentStatus == "" {
				parentStatus = constants.OrderStatusDelivered
			}
			_ = s.lifecycle.EnqueueStatusEmail(*order.ParentID, parentStatus)
		}
		return
	}
	_ = s.lifecycle.EnqueueStatusEmail(sess.OrderID, constants.OrderStatusDelivered)
}

func (s *SessionService) openProviderAdapter(providerID uint) (smsapi.Adapter, error) {
	provider, err := s.providers.GetByID(providerID)
	if err != nil {
		return nil, err
	}
	if provider == nil {
		return nil, smsreceivecontract.ErrProviderNotFound
	}
	if provider.Status != constants.SMSProviderStatusActive {
		return nil, smsreceivecontract.ErrProviderDisabled
	}
	adapter, err := s.clients.Open(provider)
	if err != nil {
		return nil, mapUpstreamError(err)
	}
	return adapter, nil
}

func (s *SessionService) resolveOrderOwnedSession(order *smsreceivecontract.OrderSnapshot, sessionID uint) (*smsreceivedomain.Session, error) {
	sess, err := s.sessions.GetByID(sessionID)
	if err != nil {
		return nil, err
	}
	if sess == nil {
		return nil, smsreceivecontract.ErrSessionNotFound
	}
	if !orderOwnsID(order, sess.OrderID) {
		return nil, smsreceivecontract.ErrSessionNotFound
	}
	return sess, nil
}

// ToSessionView 将内部 Session 转换为前台买家安全视图。
func (s *SessionService) ToSessionView(sess *smsreceivedomain.Session, now time.Time) smsreceivecontract.SessionView {
	remainingSwitches := sess.MaxSwitches - sess.SwitchCount
	if remainingSwitches < 0 {
		remainingSwitches = 0
	}
	cooldownRem := cooldownRemainingSeconds(sess, now)
	var switchAvailableAt *time.Time
	if sess.AcquiredAt != nil && sess.CooldownSeconds > 0 {
		t := sess.AcquiredAt.Add(time.Duration(sess.CooldownSeconds) * time.Second)
		switchAvailableAt = &t
	}
	expireRem := 0
	if sess.ExpiresAt != nil && sess.Status == constants.SMSSessionStatusWaitingCode {
		diff := sess.ExpiresAt.Sub(now)
		if diff > 0 {
			expireRem = int(math.Ceil(diff.Seconds()))
		}
	}
	canSwitch := sess.Status == constants.SMSSessionStatusWaitingCode &&
		remainingSwitches > 0 &&
		cooldownRem == 0 &&
		!isSessionExpired(sess, now)
	canCancel := sess.Status == constants.SMSSessionStatusWaitingCode &&
		cooldownRem == 0 &&
		!isSessionExpired(sess, now)

	return smsreceivecontract.SessionView{
		ID:                     sess.ID,
		OrderNo:                sess.OrderNo,
		ServiceCode:            sess.ServiceCode,
		CountryCode:            sess.CountryCode,
		CountryName:            sess.CountryName,
		CountryNameZH:          sess.CountryNameZH,
		Status:                 sess.Status,
		PhoneNumber:            sess.CurrentPhone,
		Code:                   sess.Code,
		RawText:                sess.RawText,
		SwitchCount:            sess.SwitchCount,
		MaxSwitches:            sess.MaxSwitches,
		RemainingSwitches:      remainingSwitches,
		CooldownSeconds:        sess.CooldownSeconds,
		SwitchAvailableAt:      switchAvailableAt,
		CooldownRemainingSec:   cooldownRem,
		CanSwitch:              canSwitch,
		CanCancel:              canCancel,
		NeedsManualRefund:      sess.NeedsManualRefund,
		LastError:              sanitizeBuyerLastError(sess.LastError),
		AcquiredAt:             sess.AcquiredAt,
		ExpiresAt:              sess.ExpiresAt,
		RemainingExpireSeconds: expireRem,
		CompletedAt:            sess.CompletedAt,
	}
}

// sanitizeBuyerLastError 防止把上游网关 URL、内网地址或原始错误堆栈透传给前台买家。
func sanitizeBuyerLastError(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return ""
	}
	lower := strings.ToLower(trimmed)
	switch {
	case strings.Contains(lower, "early_cancel") || strings.Contains(lower, "early cancel"):
		return "early_cancel_denied"
	case strings.Contains(lower, "no_numbers") || strings.Contains(lower, "no sms numbers") || strings.Contains(lower, "no_number"):
		return "no_numbers_available"
	case strings.Contains(lower, "balance"):
		return "upstream_temporarily_unavailable"
	case strings.Contains(lower, "cancel"):
		return "cancel_refused"
	case strings.Contains(lower, "http://") || strings.Contains(lower, "https://") || strings.Contains(lower, "api_key") || strings.Contains(lower, "dial tcp") || strings.Contains(lower, "127.0.0.1"):
		return "upstream_temporarily_unavailable"
	default:
		return "upstream_temporarily_unavailable"
	}
}

func cooldownRemainingSeconds(sess *smsreceivedomain.Session, now time.Time) int {
	if sess == nil || sess.AcquiredAt == nil || sess.CooldownSeconds <= 0 {
		return 0
	}
	unlockAt := sess.AcquiredAt.Add(time.Duration(sess.CooldownSeconds) * time.Second)
	if !now.Before(unlockAt) {
		return 0
	}
	return int(math.Ceil(unlockAt.Sub(now).Seconds()))
}

func isSessionExpired(sess *smsreceivedomain.Session, now time.Time) bool {
	if sess == nil || sess.ExpiresAt == nil {
		return false
	}
	return !now.Before(*sess.ExpiresAt)
}

func normalizeTimeout(sec int) int {
	if sec < 60 {
		return defaultTimeoutSeconds
	}
	return sec
}

func isOrderPaidStatus(status string) bool {
	switch strings.TrimSpace(status) {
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

func collectSMSOrderTargets(order *smsreceivecontract.OrderSnapshot) []smsreceivecontract.OrderSnapshot {
	if order == nil {
		return nil
	}
	if len(order.Children) > 0 {
		targets := make([]smsreceivecontract.OrderSnapshot, 0, len(order.Children))
		for _, child := range order.Children {
			if firstSMSItem(child.Items) != nil {
				targets = append(targets, child)
			}
		}
		return targets
	}
	if firstSMSItem(order.Items) != nil {
		return []smsreceivecontract.OrderSnapshot{*order}
	}
	return nil
}

func firstSMSItem(items []smsreceivecontract.OrderItemSnapshot) *smsreceivecontract.OrderItemSnapshot {
	for i := range items {
		if strings.TrimSpace(items[i].FulfillmentType) == constants.FulfillmentTypeSMS {
			return &items[i]
		}
	}
	return nil
}

func orderOwnsID(order *smsreceivecontract.OrderSnapshot, targetID uint) bool {
	if order == nil || targetID == 0 {
		return false
	}
	if order.ID == targetID {
		return true
	}
	for i := range order.Children {
		if order.Children[i].ID == targetID {
			return true
		}
	}
	return false
}

func parseMoneyString(raw string) money.Amount {
	d, err := decimal.NewFromString(strings.TrimSpace(raw))
	if err != nil {
		return money.FromDecimal(decimal.Zero)
	}
	return money.FromDecimal(d)
}

func truncateText(raw string, maxLen int) string {
	trimmed := strings.TrimSpace(raw)
	if len(trimmed) > maxLen {
		return trimmed[:maxLen]
	}
	return trimmed
}
