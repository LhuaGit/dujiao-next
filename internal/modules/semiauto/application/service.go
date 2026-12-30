package application

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/dujiao-next/internal/constants"
	"github.com/dujiao-next/internal/logger"
	semiautocontract "github.com/dujiao-next/internal/modules/semiauto/contract"
	semiautodomain "github.com/dujiao-next/internal/modules/semiauto/domain"
	"github.com/dujiao-next/internal/semiautoapi"
	"github.com/dujiao-next/internal/shared/jsonmap"
)

const (
	pollDelayFast            = 8 * time.Second
	pollDelayPayment         = 15 * time.Second
	pollDelayTransientError  = 20 * time.Second
	pollDelaySlowReview      = 30 * time.Second
	maxImmediatePollAttempts = 120
)

// Options 半自动直充应用服务构造参数。
type Options struct {
	Channels  semiautocontract.ChannelStore
	Tasks     semiautocontract.TaskStore
	Orders    semiautocontract.OrderReader
	Lifecycle semiautocontract.OrderLifecyclePort
	Clients   semiautocontract.ClientOpener
	Queue     semiautocontract.PollQueue
}

// Service 编排半自动直充渠道配置、本地订单与上游订单关联、自动提交凭证与状态轮询回写。
type Service struct {
	channels  semiautocontract.ChannelStore
	tasks     semiautocontract.TaskStore
	orders    semiautocontract.OrderReader
	lifecycle semiautocontract.OrderLifecyclePort
	clients   semiautocontract.ClientOpener
	queue     semiautocontract.PollQueue
	taskLocks sync.Map // map[uint]*sync.Mutex，防止并发同步同一任务导致重复提交凭证
}

func NewService(opts Options) *Service {
	return &Service{
		channels:  opts.Channels,
		tasks:     opts.Tasks,
		orders:    opts.Orders,
		lifecycle: opts.Lifecycle,
		clients:   opts.Clients,
		queue:     opts.Queue,
	}
}

func (s *Service) lockTask(taskID uint) func() {
	actual, _ := s.taskLocks.LoadOrStore(taskID, &sync.Mutex{})
	mu := actual.(*sync.Mutex)
	mu.Lock()
	return mu.Unlock
}

// ListChannels 返回所有已注册的半自动直充渠道配置（未落库的内置渠道自动补默认记录）。
func (s *Service) ListChannels() ([]semiautodomain.Channel, error) {
	if err := s.ensureBuiltinChannels(); err != nil {
		return nil, err
	}
	return s.channels.List()
}

// GetChannel 获取指定类型的半自动渠道配置。
func (s *Service) GetChannel(channelType string) (*semiautodomain.Channel, error) {
	normalized := semiautoapi.NormalizeChannelType(channelType)
	if normalized == "" {
		return nil, semiautocontract.ErrChannelNotFound
	}
	if err := s.ensureBuiltinChannels(); err != nil {
		return nil, err
	}
	ch, err := s.channels.GetByType(normalized)
	if err != nil {
		return nil, err
	}
	if ch == nil {
		return nil, semiautocontract.ErrChannelNotFound
	}
	return ch, nil
}

// UpsertChannel 更新半自动渠道配置（BaseURL、加密 Cookie、启用状态及到账自动完结策略）。
func (s *Service) UpsertChannel(channelType string, input semiautocontract.UpsertChannelInput) (*semiautodomain.Channel, error) {
	normalized := semiautoapi.NormalizeChannelType(channelType)
	spec, ok := semiautoapi.ChannelByType(normalized)
	if !ok {
		return nil, semiautocontract.ErrChannelNotFound
	}

	existing, err := s.GetChannel(normalized)
	if err != nil && !errors.Is(err, semiautocontract.ErrChannelNotFound) {
		return nil, err
	}
	if existing == nil {
		existing = buildDefaultChannel(spec)
	}

	name := strings.TrimSpace(input.Name)
	if name == "" {
		name = existing.Name
		if name == "" {
			name = spec.Label
		}
	}

	baseURL := strings.TrimRight(strings.TrimSpace(input.BaseURL), "/")
	if baseURL == "" {
		baseURL = existing.BaseURL
		if baseURL == "" {
			baseURL = spec.DefaultBaseURL
		}
	}
	parsedURL, parseErr := url.Parse(baseURL)
	if parseErr != nil || (parsedURL.Scheme != "https" && parsedURL.Scheme != "http") || parsedURL.Host == "" {
		return nil, semiautocontract.ErrChannelInvalid
	}

	status := strings.ToLower(strings.TrimSpace(input.Status))
	switch status {
	case "":
		status = existing.Status
		if status == "" {
			status = constants.SemiAutoChannelStatusActive
		}
	case constants.SemiAutoChannelStatusActive, constants.SemiAutoChannelStatusDisabled:
	default:
		return nil, semiautocontract.ErrChannelInvalid
	}

	cookieEncrypted := existing.CookieEncrypted
	if input.ClearCookie {
		cookieEncrypted = ""
	} else if input.Cookie != nil && strings.TrimSpace(*input.Cookie) != "" {
		enc, encErr := s.clients.EncryptSecret(*input.Cookie)
		if encErr != nil {
			return nil, encErr
		}
		cookieEncrypted = enc
		// 更新新 Cookie 后清除旧错误提示，方便继续使用
		existing.LastError = ""
	}

	autoDeliver := existing.AutoDeliverOnVerify
	if input.AutoDeliverOnVerify != nil {
		autoDeliver = *input.AutoDeliverOnVerify
	}

	existing.ChannelType = normalized
	existing.Name = name
	existing.BaseURL = baseURL
	existing.CookieEncrypted = cookieEncrypted
	existing.UserAgent = strings.TrimSpace(input.UserAgent)
	existing.Status = status
	existing.AutoDeliverOnVerify = autoDeliver

	if err := s.channels.Upsert(existing); err != nil {
		return nil, err
	}
	return s.channels.GetByType(normalized)
}

// TestChannel 测试指定半自动渠道的登录 Cookie 是否有效，并自动刷新服务端旋转的 Set-Cookie。
func (s *Service) TestChannel(ctx context.Context, channelType string) (*semiautocontract.ChannelTestResult, error) {
	ch, err := s.GetChannel(channelType)
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(ch.CookieEncrypted) == "" {
		return nil, semiautocontract.ErrChannelCookieMissing
	}

	adapter, err := s.clients.Open(ch)
	if err != nil {
		return nil, mapProtocolError(err)
	}

	now := time.Now().UTC()
	pingRes, pingErr := adapter.Ping(ctx)
	if pingErr != nil {
		mapped := mapProtocolError(pingErr)
		_ = s.channels.UpdateFields(ch.ID, map[string]interface{}{
			"last_checked_at": now,
			"last_check_ok":   false,
			"last_error":      pingErr.Error(),
			"updated_at":      now,
		})
		return nil, mapped
	}

	updates := map[string]interface{}{
		"last_checked_at": now,
		"last_check_ok":   true,
		"last_account":    pingRes.Account,
		"last_error":      "",
		"updated_at":      now,
	}
	if pingRes.UpdatedCookie != "" {
		if enc, encErr := s.clients.EncryptSecret(pingRes.UpdatedCookie); encErr == nil {
			updates["cookie_encrypted"] = enc
		}
	}
	_ = s.channels.UpdateFields(ch.ID, updates)

	return &semiautocontract.ChannelTestResult{
		OK:        true,
		Account:   pingRes.Account,
		MemberID:  pingRes.MemberID,
		CheckedAt: now,
	}, nil
}

// GetOrderTasks 返回指定订单（含父订单与全部子订单）绑定的所有半自动履约任务。
func (s *Service) GetOrderTasks(orderID uint) ([]semiautodomain.Task, error) {
	if orderID == 0 {
		return nil, semiautocontract.ErrOrderNotFound
	}
	snap, err := s.orders.GetByID(orderID)
	if err != nil {
		return nil, err
	}
	if snap == nil {
		return nil, semiautocontract.ErrOrderNotFound
	}
	idSet := map[uint]struct{}{snap.ID: {}}
	if snap.ParentID != nil && *snap.ParentID > 0 {
		idSet[*snap.ParentID] = struct{}{}
	}
	for _, child := range snap.Children {
		if child.ID > 0 {
			idSet[child.ID] = struct{}{}
		}
	}
	ids := make([]uint, 0, len(idSet))
	for id := range idSet {
		ids = append(ids, id)
	}
	return s.tasks.ListByOrderIDs(ids)
}

// BindOrderTask 将管理员人工下单的上游订单号/链接绑定到本地半自动订单项，并立即执行首轮状态同步/自动提交 Session。
func (s *Service) BindOrderTask(ctx context.Context, input semiautocontract.BindOrderTaskInput) (*semiautodomain.Task, error) {
	if input.OrderID == 0 {
		return nil, semiautocontract.ErrOrderNotFound
	}
	orderSnap, err := s.orders.GetByID(input.OrderID)
	if err != nil {
		return nil, err
	}
	if orderSnap == nil {
		return nil, semiautocontract.ErrOrderNotFound
	}

	leafOrder, targetItem := locateSemiAutoOrderItem(orderSnap, input.OrderItemID)
	if leafOrder == nil || targetItem == nil {
		return nil, semiautocontract.ErrOrderItemNotEligible
	}
	if leafOrder.Status != constants.OrderStatusPaid && leafOrder.Status != constants.OrderStatusFulfilling {
		return nil, semiautocontract.ErrOrderStatusInvalid
	}
	if leafOrder.Delivered {
		return nil, semiautocontract.ErrOrderStatusInvalid
	}

	channelType := semiautoapi.NormalizeChannelType(targetItem.FulfillmentType)
	if channelType == "" {
		return nil, semiautocontract.ErrOrderItemNotEligible
	}
	ch, err := s.GetChannel(channelType)
	if err != nil {
		return nil, err
	}

	extID, extURL, parseErr := semiautoapi.ParseExternalOrderRef(channelType, ch.BaseURL, input.ExternalOrderRef)
	if parseErr != nil {
		return nil, semiautocontract.ErrExternalOrderRefInvalid
	}

	now := time.Now().UTC()
	initialStatus := constants.SemiAutoTaskStatusProcessing
	if strings.TrimSpace(targetItem.ChatGPTSessionRaw) == "" {
		initialStatus = constants.SemiAutoTaskStatusWaitingCredential
	}

	existing, err := s.tasks.GetByOrderItem(leafOrder.ID, targetItem.ID)
	if err != nil {
		return nil, err
	}

	var taskID uint
	if existing == nil {
		created := &semiautodomain.Task{
			OrderID:          leafOrder.ID,
			ParentOrderID:    leafOrder.ParentID,
			OrderNo:          leafOrder.OrderNo,
			OrderItemID:      targetItem.ID,
			ProductID:        targetItem.ProductID,
			SKUID:            targetItem.SKUID,
			ChannelType:      channelType,
			ExternalOrderID:  extID,
			ExternalOrderURL: extURL,
			Status:           initialStatus,
			AccountEmail:     targetItem.ChatGPTSessionEmail,
			BoundByAdminID:   input.AdminID,
			CreatedAt:        now,
			UpdatedAt:        now,
		}
		if err := s.tasks.Create(created); err != nil {
			return nil, err
		}
		taskID = created.ID
	} else {
		updates := map[string]interface{}{
			"channel_type":       channelType,
			"external_order_id":  extID,
			"external_order_url": extURL,
			"status":             initialStatus,
			"last_error":         "",
			"poll_count":         0,
			"bound_by_admin_id":  input.AdminID,
			"updated_at":         now,
		}
		// 若更换了新的上游订单号，必须重置已提交标记，允许将买家 Session 重新提交到新上游单。
		if existing.ExternalOrderID != extID {
			updates["session_submitted"] = false
			updates["submitted_session_hash"] = ""
			updates["session_submitted_at"] = nil
			updates["upstream_state"] = ""
			updates["upstream_step"] = ""
			updates["can_confirm_upstream"] = false
			updates["upstream_confirmed"] = false
			updates["last_notice"] = ""
			updates["completed_at"] = nil
		}
		if err := s.tasks.UpdateFields(existing.ID, updates); err != nil {
			return nil, err
		}
		taskID = existing.ID
	}

	synced, syncErr := s.SyncTask(ctx, taskID)
	if syncErr != nil {
		// 绑定本身已持久化，即使上游暂时不可用或 Cookie 未配，也返回最新任务记录供后台展示原因。
		latest, _ := s.tasks.GetByID(taskID)
		if latest != nil {
			return latest, nil
		}
		return nil, syncErr
	}
	return synced, nil
}

// OnBuyerCredentialUpdated 在买家于订单详情页提交或更新 ChatGPT Session 后立即唤醒已绑定的上游直充任务。
func (s *Service) OnBuyerCredentialUpdated(orderID, orderItemID uint) {
	if s == nil || orderID == 0 || orderItemID == 0 {
		return
	}
	task, err := s.tasks.GetByOrderItem(orderID, orderItemID)
	if err != nil || task == nil {
		return
	}
	if task.Status == constants.SemiAutoTaskStatusCompleted || task.Status == constants.SemiAutoTaskStatusCanceled {
		return
	}
	now := time.Now().UTC()
	_ = s.tasks.UpdateFields(task.ID, map[string]interface{}{
		"status":       constants.SemiAutoTaskStatusProcessing,
		"last_error":   "",
		"poll_count":   0,
		"next_poll_at": now,
		"updated_at":   now,
	})
	if s.queue != nil {
		if err := s.queue.EnqueuePoll(task.ID, 0); err == nil {
			return
		}
	}
	go func(tid uint) {
		ctx, cancel := context.WithTimeout(context.Background(), 35*time.Second)
		defer cancel()
		_, _ = s.SyncTask(ctx, tid)
	}(task.ID)
}

// SyncTask 执行单次半自动任务推进（查询上游状态、就绪时自动提交买家 Session、完成时自动回写本地交付）。
func (s *Service) SyncTask(ctx context.Context, taskID uint) (*semiautodomain.Task, error) {
	if taskID == 0 {
		return nil, semiautocontract.ErrTaskNotFound
	}
	unlock := s.lockTask(taskID)
	defer unlock()

	task, err := s.tasks.GetByID(taskID)
	if err != nil {
		return nil, err
	}
	if task == nil {
		return nil, semiautocontract.ErrTaskNotFound
	}
	if task.Status == constants.SemiAutoTaskStatusCompleted || task.Status == constants.SemiAutoTaskStatusCanceled {
		return task, nil
	}

	now := time.Now().UTC()
	leafOrder, err := s.orders.GetByID(task.OrderID)
	if err != nil {
		return nil, err
	}
	if leafOrder == nil {
		return task, semiautocontract.ErrOrderNotFound
	}
	if leafOrder.Status == constants.OrderStatusCanceled || leafOrder.Status == constants.OrderStatusRefunded {
		_ = s.tasks.UpdateFields(task.ID, map[string]interface{}{
			"status":       constants.SemiAutoTaskStatusCanceled,
			"next_poll_at": nil,
			"updated_at":   now,
		})
		return s.tasks.GetByID(task.ID)
	}
	if leafOrder.Delivered {
		_ = s.tasks.UpdateFields(task.ID, map[string]interface{}{
			"status":       constants.SemiAutoTaskStatusCompleted,
			"completed_at": now,
			"last_error":   "",
			"next_poll_at": nil,
			"updated_at":   now,
		})
		return s.tasks.GetByID(task.ID)
	}
	if leafOrder.Status != constants.OrderStatusPaid && leafOrder.Status != constants.OrderStatusFulfilling {
		return task, nil
	}

	var itemSnap *semiautocontract.OrderItemSnapshot
	for i := range leafOrder.Items {
		if leafOrder.Items[i].ID == task.OrderItemID {
			itemSnap = &leafOrder.Items[i]
			break
		}
	}
	if itemSnap == nil && len(leafOrder.Items) == 1 {
		itemSnap = &leafOrder.Items[0]
	}

	rawSession := ""
	buyerEmail := ""
	if itemSnap != nil {
		rawSession = strings.TrimSpace(itemSnap.ChatGPTSessionRaw)
		buyerEmail = strings.TrimSpace(itemSnap.ChatGPTSessionEmail)
	}

	ch, err := s.GetChannel(task.ChannelType)
	if err != nil {
		return nil, err
	}
	if ch.Status != constants.SemiAutoChannelStatusActive {
		_ = s.tasks.UpdateFields(task.ID, map[string]interface{}{
			"status":       constants.SemiAutoTaskStatusPausedAuth,
			"last_error":   "半自动直充渠道已停用，请在渠道页面启用后重试",
			"next_poll_at": nil,
			"updated_at":   now,
		})
		return s.tasks.GetByID(task.ID)
	}
	if strings.TrimSpace(ch.CookieEncrypted) == "" {
		nextStatus := constants.SemiAutoTaskStatusPausedAuth
		errMsg := "半自动直充渠道尚未配置上游登录 Cookie"
		if rawSession == "" {
			nextStatus = constants.SemiAutoTaskStatusWaitingCredential
			errMsg = "等待买家提交 Session（且渠道尚未配置登录 Cookie）"
		}
		_ = s.tasks.UpdateFields(task.ID, map[string]interface{}{
			"status":       nextStatus,
			"last_error":   errMsg,
			"next_poll_at": nil,
			"updated_at":   now,
		})
		return s.tasks.GetByID(task.ID)
	}

	adapter, err := s.clients.Open(ch)
	if err != nil {
		_ = s.tasks.UpdateFields(task.ID, map[string]interface{}{
			"status":       constants.SemiAutoTaskStatusPausedAuth,
			"last_error":   err.Error(),
			"next_poll_at": nil,
			"updated_at":   now,
		})
		return s.tasks.GetByID(task.ID)
	}

	upStatus, statusErr := adapter.GetStatus(ctx, task.ExternalOrderID)
	if upStatus != nil && upStatus.UpdatedCookie != "" {
		s.persistRotatedCookie(ch, upStatus.UpdatedCookie, now)
	}
	if statusErr != nil {
		return s.handleUpstreamCallError(task, ch, statusErr, now)
	}

	return s.advanceWithUpstreamStatus(ctx, task, leafOrder, ch, adapter, upStatus, rawSession, buyerEmail, true, now)
}

// ConfirmUpstreamDelivery 手动向上游发送确认到账（对应 xxchunai 的「会员已经到账」确认），并同步完结本地订单。
func (s *Service) ConfirmUpstreamDelivery(ctx context.Context, taskID uint) (*semiautodomain.Task, error) {
	if taskID == 0 {
		return nil, semiautocontract.ErrTaskNotFound
	}
	unlock := s.lockTask(taskID)
	defer unlock()

	task, err := s.tasks.GetByID(taskID)
	if err != nil {
		return nil, err
	}
	if task == nil {
		return nil, semiautocontract.ErrTaskNotFound
	}
	leafOrder, err := s.orders.GetByID(task.OrderID)
	if err != nil {
		return nil, err
	}
	if leafOrder == nil {
		return nil, semiautocontract.ErrOrderNotFound
	}

	ch, err := s.GetChannel(task.ChannelType)
	if err != nil {
		return nil, err
	}
	adapter, err := s.clients.Open(ch)
	if err != nil {
		return nil, mapProtocolError(err)
	}

	now := time.Now().UTC()
	upStatus, confirmErr := adapter.ConfirmDelivery(ctx, task.ExternalOrderID)
	if upStatus != nil && upStatus.UpdatedCookie != "" {
		s.persistRotatedCookie(ch, upStatus.UpdatedCookie, now)
	}
	if confirmErr != nil {
		return nil, mapProtocolError(confirmErr)
	}

	accountEmail := task.AccountEmail
	if upStatus != nil && upStatus.AccountEmail != "" {
		accountEmail = upStatus.AccountEmail
	}
	if !leafOrder.Delivered {
		if err := s.completeLocalDelivery(leafOrder, task.ChannelType, accountEmail, now); err != nil {
			return nil, err
		}
	}

	upstreamState := string(semiautoapi.StateCompleted)
	if upStatus != nil && upStatus.RawState != "" {
		upstreamState = upStatus.RawState
	}
	_ = s.tasks.UpdateFields(task.ID, map[string]interface{}{
		"status":               constants.SemiAutoTaskStatusCompleted,
		"upstream_state":       upstreamState,
		"can_confirm_upstream": false,
		"upstream_confirmed":   true,
		"last_error":           "",
		"next_poll_at":         nil,
		"completed_at":         now,
		"updated_at":           now,
	})
	return s.tasks.GetByID(task.ID)
}

// SweepDueTasks 由定时巡检任务每分钟调用，兜底推进所有到期的在途半自动直充任务。
func (s *Service) SweepDueTasks(ctx context.Context) (int, error) {
	if s == nil || s.tasks == nil {
		return 0, nil
	}
	due, err := s.tasks.ListDueForPoll(time.Now().UTC(), 40)
	if err != nil {
		return 0, err
	}
	processed := 0
	for _, item := range due {
		if ctx.Err() != nil {
			break
		}
		if _, syncErr := s.SyncTask(ctx, item.ID); syncErr != nil {
			logger.Warnw("semiauto_sweep_task_failed", "task_id", item.ID, "order_id", item.OrderID, "error", syncErr)
		}
		processed++
	}
	return processed, nil
}

func (s *Service) advanceWithUpstreamStatus(
	ctx context.Context,
	task *semiautodomain.Task,
	leafOrder *semiautocontract.OrderSnapshot,
	ch *semiautodomain.Channel,
	adapter semiautoapi.Adapter,
	upStatus *semiautoapi.UpstreamStatus,
	rawSession string,
	buyerEmail string,
	allowSubmit bool,
	now time.Time,
) (*semiautodomain.Task, error) {
	accountEmail := firstNonEmpty(upStatus.AccountEmail, buyerEmail, task.AccountEmail)
	pollCount := task.PollCount + 1

	baseUpdates := map[string]interface{}{
		"upstream_state":       upStatus.RawState,
		"upstream_step":        upStatus.Step,
		"account_email":        accountEmail,
		"can_confirm_upstream": upStatus.CanConfirmDelivery,
		"upstream_confirmed":   upStatus.FulfillmentConfirmed,
		"last_notice":          upStatus.NoticeText,
		"last_polled_at":       now,
		"poll_count":           pollCount,
		"updated_at":           now,
	}

	switch upStatus.State {
	case semiautoapi.StateCompleted:
		if err := s.completeLocalDelivery(leafOrder, task.ChannelType, accountEmail, now); err != nil {
			return nil, err
		}
		baseUpdates["status"] = constants.SemiAutoTaskStatusCompleted
		baseUpdates["completed_at"] = now
		baseUpdates["last_error"] = ""
		baseUpdates["next_poll_at"] = nil
		_ = s.tasks.UpdateFields(task.ID, baseUpdates)
		return s.tasks.GetByID(task.ID)

	case semiautoapi.StateVerificationRequired:
		if ch.AutoDeliverOnVerify {
			if err := s.completeLocalDelivery(leafOrder, task.ChannelType, accountEmail, now); err != nil {
				return nil, err
			}
			baseUpdates["status"] = constants.SemiAutoTaskStatusCompleted
			baseUpdates["completed_at"] = now
			baseUpdates["last_error"] = ""
			baseUpdates["next_poll_at"] = nil
			_ = s.tasks.UpdateFields(task.ID, baseUpdates)
			return s.tasks.GetByID(task.ID)
		}
		nextAt := now.Add(pollDelaySlowReview)
		baseUpdates["status"] = constants.SemiAutoTaskStatusProcessing
		baseUpdates["last_error"] = ""
		baseUpdates["next_poll_at"] = nextAt
		_ = s.tasks.UpdateFields(task.ID, baseUpdates)
		s.scheduleNextPoll(task.ID, pollCount, pollDelaySlowReview)
		return s.tasks.GetByID(task.ID)

	case semiautoapi.StateAwaitingPayment, semiautoapi.StateWaitingService:
		nextAt := now.Add(pollDelayPayment)
		baseUpdates["status"] = constants.SemiAutoTaskStatusAwaitingUpstreamPayment
		baseUpdates["last_error"] = ""
		baseUpdates["next_poll_at"] = nextAt
		_ = s.tasks.UpdateFields(task.ID, baseUpdates)
		s.scheduleNextPoll(task.ID, pollCount, pollDelayPayment)
		return s.tasks.GetByID(task.ID)

	case semiautoapi.StateAwaitingCredential:
		if rawSession == "" {
			baseUpdates["status"] = constants.SemiAutoTaskStatusWaitingCredential
			baseUpdates["last_error"] = ""
			baseUpdates["next_poll_at"] = nil
			_ = s.tasks.UpdateFields(task.ID, baseUpdates)
			return s.tasks.GetByID(task.ID)
		}

		credHash := sha256Hex(rawSession)
		// 若相同 Session 已经提交过，但上游退回 awaiting_session 并附带错误或提示，停止重复提交同一凭证，等待买家重交新 Session。
		if task.SessionSubmitted && task.SubmittedSessionHash == credHash && (upStatus.FailureText != "" || upStatus.NoticeText != "") {
			baseUpdates["status"] = constants.SemiAutoTaskStatusFailed
			baseUpdates["last_error"] = firstNonEmpty(upStatus.FailureText, upStatus.NoticeText, "上游退回等待新凭证，请让买家重新获取并提交最新 ChatGPT Session")
			baseUpdates["next_poll_at"] = nil
			_ = s.tasks.UpdateFields(task.ID, baseUpdates)
			return s.tasks.GetByID(task.ID)
		}

		if !allowSubmit {
			delay := resolvePollDelay(upStatus.RetryAfterSeconds, pollDelayFast, 20*time.Second)
			nextAt := now.Add(delay)
			baseUpdates["status"] = constants.SemiAutoTaskStatusProcessing
			baseUpdates["next_poll_at"] = nextAt
			_ = s.tasks.UpdateFields(task.ID, baseUpdates)
			s.scheduleNextPoll(task.ID, pollCount, delay)
			return s.tasks.GetByID(task.ID)
		}

		submitStatus, submitErr := adapter.SubmitCredential(ctx, task.ExternalOrderID, rawSession)
		if submitStatus != nil && submitStatus.UpdatedCookie != "" {
			s.persistRotatedCookie(ch, submitStatus.UpdatedCookie, now)
		}
		if submitErr != nil {
			if errors.Is(submitErr, semiautoapi.ErrUpstreamRejected) {
				baseUpdates["status"] = constants.SemiAutoTaskStatusFailed
				baseUpdates["session_submitted"] = true
				baseUpdates["submitted_session_hash"] = credHash
				baseUpdates["last_error"] = submitErr.Error()
				baseUpdates["next_poll_at"] = nil
				_ = s.tasks.UpdateFields(task.ID, baseUpdates)
				return s.tasks.GetByID(task.ID)
			}
			return s.handleUpstreamCallError(task, ch, submitErr, now)
		}

		_ = s.tasks.UpdateFields(task.ID, map[string]interface{}{
			"session_submitted":      true,
			"submitted_session_hash": credHash,
			"session_submitted_at":   now,
			"last_error":             "",
			"updated_at":             now,
		})
		task.SessionSubmitted = true
		task.SubmittedSessionHash = credHash
		task.SessionSubmittedAt = &now

		if submitStatus != nil {
			return s.advanceWithUpstreamStatus(ctx, task, leafOrder, ch, adapter, submitStatus, rawSession, buyerEmail, false, now)
		}

		nextAt := now.Add(pollDelayFast)
		baseUpdates["status"] = constants.SemiAutoTaskStatusProcessing
		baseUpdates["session_submitted"] = true
		baseUpdates["submitted_session_hash"] = credHash
		baseUpdates["session_submitted_at"] = now
		baseUpdates["last_error"] = ""
		baseUpdates["next_poll_at"] = nextAt
		_ = s.tasks.UpdateFields(task.ID, baseUpdates)
		s.scheduleNextPoll(task.ID, pollCount, pollDelayFast)
		return s.tasks.GetByID(task.ID)

	case semiautoapi.StateProcessing:
		delay := resolvePollDelay(upStatus.RetryAfterSeconds, pollDelayFast, 20*time.Second)
		nextAt := now.Add(delay)
		baseUpdates["status"] = constants.SemiAutoTaskStatusProcessing
		baseUpdates["last_error"] = ""
		baseUpdates["next_poll_at"] = nextAt
		_ = s.tasks.UpdateFields(task.ID, baseUpdates)
		s.scheduleNextPoll(task.ID, pollCount, delay)
		return s.tasks.GetByID(task.ID)

	case semiautoapi.StateReviewRequired:
		nextAt := now.Add(pollDelaySlowReview)
		baseUpdates["status"] = constants.SemiAutoTaskStatusProcessing
		baseUpdates["last_error"] = ""
		baseUpdates["next_poll_at"] = nextAt
		_ = s.tasks.UpdateFields(task.ID, baseUpdates)
		s.scheduleNextPoll(task.ID, pollCount, pollDelaySlowReview)
		return s.tasks.GetByID(task.ID)

	case semiautoapi.StateFailed:
		baseUpdates["status"] = constants.SemiAutoTaskStatusFailed
		baseUpdates["last_error"] = firstNonEmpty(upStatus.FailureText, upStatus.NoticeText, "上游订单直充失败")
		baseUpdates["next_poll_at"] = nil
		_ = s.tasks.UpdateFields(task.ID, baseUpdates)
		return s.tasks.GetByID(task.ID)

	default:
		nextAt := now.Add(pollDelayPayment)
		baseUpdates["status"] = constants.SemiAutoTaskStatusProcessing
		baseUpdates["next_poll_at"] = nextAt
		_ = s.tasks.UpdateFields(task.ID, baseUpdates)
		s.scheduleNextPoll(task.ID, pollCount, pollDelayPayment)
		return s.tasks.GetByID(task.ID)
	}
}

func (s *Service) handleUpstreamCallError(
	task *semiautodomain.Task,
	ch *semiautodomain.Channel,
	callErr error,
	now time.Time,
) (*semiautodomain.Task, error) {
	pollCount := task.PollCount + 1
	switch {
	case errors.Is(callErr, semiautoapi.ErrAuthExpired):
		_ = s.channels.UpdateFields(ch.ID, map[string]interface{}{
			"last_checked_at": now,
			"last_check_ok":   false,
			"last_error":      callErr.Error(),
			"updated_at":      now,
		})
		_ = s.tasks.UpdateFields(task.ID, map[string]interface{}{
			"status":         constants.SemiAutoTaskStatusPausedAuth,
			"last_error":     "上游登录 Cookie 已失效，请更新渠道 Cookie 后点击立即同步",
			"last_polled_at": now,
			"poll_count":     pollCount,
			"next_poll_at":   nil,
			"updated_at":     now,
		})
		return s.tasks.GetByID(task.ID)

	case errors.Is(callErr, semiautoapi.ErrShieldBlocked):
		_ = s.tasks.UpdateFields(task.ID, map[string]interface{}{
			"status":         constants.SemiAutoTaskStatusPausedAuth,
			"last_error":     "上游触发安全防护质询 (403)，已暂停自动轮询，请检查上游登录状态后手动同步",
			"last_polled_at": now,
			"poll_count":     pollCount,
			"next_poll_at":   nil,
			"updated_at":     now,
		})
		return s.tasks.GetByID(task.ID)

	case errors.Is(callErr, semiautoapi.ErrOrderNotFound):
		_ = s.tasks.UpdateFields(task.ID, map[string]interface{}{
			"status":         constants.SemiAutoTaskStatusFailed,
			"last_error":     "上游未找到该订单号，请核对关联的上游订单链接或单号是否正确",
			"last_polled_at": now,
			"poll_count":     pollCount,
			"next_poll_at":   nil,
			"updated_at":     now,
		})
		return s.tasks.GetByID(task.ID)

	default:
		nextAt := now.Add(pollDelayTransientError)
		_ = s.tasks.UpdateFields(task.ID, map[string]interface{}{
			"last_error":     callErr.Error(),
			"last_polled_at": now,
			"poll_count":     pollCount,
			"next_poll_at":   nextAt,
			"updated_at":     now,
		})
		s.scheduleNextPoll(task.ID, pollCount, pollDelayTransientError)
		return s.tasks.GetByID(task.ID)
	}
}

// completeLocalDelivery 回写本地交付记录、同步父订单状态并推送买家完成通知。
// 注意：交付文案严格白标脱敏，绝不包含任何上游平台域名或上游订单号。
func (s *Service) completeLocalDelivery(
	leafOrder *semiautocontract.OrderSnapshot,
	channelType string,
	accountEmail string,
	now time.Time,
) error {
	if s.lifecycle == nil || leafOrder == nil {
		return nil
	}
	payloadText := "ChatGPT 会员已直充到账，请刷新 ChatGPT 页面确认最新套餐状态。"
	deliveryData := jsonmap.JSON{
		"note": payloadText,
	}
	if strings.TrimSpace(accountEmail) != "" {
		payloadText = fmt.Sprintf("ChatGPT 会员已直充到账（账号：%s），请刷新 ChatGPT 页面确认最新套餐状态。", strings.TrimSpace(accountEmail))
		deliveryData["note"] = payloadText
		deliveryData["account_email"] = strings.TrimSpace(accountEmail)
	}

	delivered, err := s.lifecycle.DeliverOrder(leafOrder.ID, semiautocontract.FulfillmentWrite{
		Type:         channelType,
		Payload:      payloadText,
		DeliveryData: deliveryData,
		DeliveredAt:  &now,
	}, now)
	if err != nil {
		return err
	}
	if !delivered {
		return nil
	}

	notifyOrderID := leafOrder.ID
	emailStatus := constants.OrderStatusDelivered
	if leafOrder.ParentID != nil && *leafOrder.ParentID > 0 {
		notifyOrderID = *leafOrder.ParentID
		parentStatus, syncErr := s.lifecycle.SyncParentStatus(*leafOrder.ParentID, now)
		if syncErr != nil {
			logger.Warnw("semiauto_sync_parent_status_failed", "order_id", leafOrder.ID, "parent_id", *leafOrder.ParentID, "error", syncErr)
		} else if parentStatus != "" {
			emailStatus = parentStatus
		}
	}
	if emailStatus != constants.OrderStatusCanceled {
		if emailErr := s.lifecycle.EnqueueStatusEmail(notifyOrderID, emailStatus); emailErr != nil {
			logger.Warnw("semiauto_enqueue_status_email_failed", "order_id", notifyOrderID, "status", emailStatus, "error", emailErr)
		}
	}
	s.lifecycle.NotifyFulfilled(leafOrder.UserID, notifyOrderID, leafOrder.ID)
	return nil
}

func (s *Service) scheduleNextPoll(taskID uint, pollCount int, delay time.Duration) {
	if s.queue == nil || taskID == 0 {
		return
	}
	// 超过即时高频轮询上限后交由每分钟定时巡检继续跟进，避免长尾挂起单消耗过多队列任务。
	if pollCount > maxImmediatePollAttempts {
		return
	}
	if err := s.queue.EnqueuePoll(taskID, delay); err != nil {
		logger.Warnw("semiauto_enqueue_poll_failed", "task_id", taskID, "delay", delay, "error", err)
	}
}

func (s *Service) persistRotatedCookie(ch *semiautodomain.Channel, rotated string, now time.Time) {
	if ch == nil || ch.ID == 0 || strings.TrimSpace(rotated) == "" {
		return
	}
	enc, err := s.clients.EncryptSecret(rotated)
	if err != nil {
		return
	}
	ch.CookieEncrypted = enc
	_ = s.channels.UpdateFields(ch.ID, map[string]interface{}{
		"cookie_encrypted": enc,
		"updated_at":       now,
	})
}

func (s *Service) ensureBuiltinChannels() error {
	for _, spec := range semiautoapi.Channels() {
		existing, err := s.channels.GetByType(spec.ChannelType)
		if err != nil {
			return err
		}
		if existing != nil {
			continue
		}
		seed := buildDefaultChannel(spec)
		if err := s.channels.Upsert(seed); err != nil {
			return err
		}
	}
	return nil
}

func buildDefaultChannel(spec semiautoapi.ChannelSpec) *semiautodomain.Channel {
	return &semiautodomain.Channel{
		ChannelType:         spec.ChannelType,
		Name:                spec.Label,
		BaseURL:             spec.DefaultBaseURL,
		Status:              constants.SemiAutoChannelStatusActive,
		AutoDeliverOnVerify: true,
		CredentialKind:      spec.CredentialKind,
	}
}

func locateSemiAutoOrderItem(
	orderSnap *semiautocontract.OrderSnapshot,
	orderItemID uint,
) (*semiautocontract.OrderSnapshot, *semiautocontract.OrderItemSnapshot) {
	if orderSnap == nil {
		return nil, nil
	}
	candidates := make([]*semiautocontract.OrderSnapshot, 0, 1+len(orderSnap.Children))
	if len(orderSnap.Children) > 0 {
		for i := range orderSnap.Children {
			candidates = append(candidates, &orderSnap.Children[i])
		}
	} else {
		candidates = append(candidates, orderSnap)
	}

	var matchedLeaf *semiautocontract.OrderSnapshot
	var matchedItem *semiautocontract.OrderItemSnapshot
	semiCount := 0

	for _, leaf := range candidates {
		for i := range leaf.Items {
			it := &leaf.Items[i]
			if !constants.IsSemiAutoManualFulfillmentType(it.FulfillmentType) {
				continue
			}
			if orderItemID > 0 {
				if it.ID == orderItemID {
					return leaf, it
				}
				continue
			}
			semiCount++
			matchedLeaf = leaf
			matchedItem = it
		}
	}
	if orderItemID == 0 && semiCount == 1 {
		return matchedLeaf, matchedItem
	}
	return nil, nil
}

func resolvePollDelay(retryAfterSec int, minDelay, maxDelay time.Duration) time.Duration {
	if retryAfterSec <= 0 {
		return minDelay
	}
	d := time.Duration(retryAfterSec) * time.Second
	if d < minDelay {
		return minDelay
	}
	if d > maxDelay {
		return maxDelay
	}
	return d
}

func sha256Hex(raw string) string {
	sum := sha256.Sum256([]byte(strings.TrimSpace(raw)))
	return hex.EncodeToString(sum[:])
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if t := strings.TrimSpace(v); t != "" {
			return t
		}
	}
	return ""
}

func mapProtocolError(err error) error {
	if err == nil {
		return nil
	}
	switch {
	case errors.Is(err, semiautoapi.ErrAuthExpired):
		return fmt.Errorf("%w: %v", semiautocontract.ErrAuthExpired, err)
	case errors.Is(err, semiautoapi.ErrShieldBlocked):
		return fmt.Errorf("%w: %v", semiautocontract.ErrShieldBlocked, err)
	case errors.Is(err, semiautoapi.ErrOrderNotFound):
		return fmt.Errorf("%w: %v", semiautocontract.ErrUpstreamOrderNotFound, err)
	case errors.Is(err, semiautoapi.ErrInvalidOrderRef):
		return semiautocontract.ErrExternalOrderRefInvalid
	case errors.Is(err, semiautoapi.ErrInvalidConfig):
		return semiautocontract.ErrChannelInvalid
	case errors.Is(err, semiautoapi.ErrUpstreamRejected):
		return fmt.Errorf("%w: %v", semiautocontract.ErrUpstreamRejected, err)
	default:
		return fmt.Errorf("%w: %v", semiautocontract.ErrUpstreamUnavailable, err)
	}
}
