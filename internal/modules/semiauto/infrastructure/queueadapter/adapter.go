package queueadapter

import (
	"context"
	"sync"
	"time"

	semiautocontract "github.com/dujiao-next/internal/modules/semiauto/contract"
)

// Client 队列客户端最小接口（由 *queue.Client 实现）。
type Client interface {
	Enabled() bool
	EnqueueSemiAutoPoll(taskID uint, delay time.Duration) error
}

// Adapter 将 Asynq 队列适配为 semiautocontract.PollQueue；当 Redis 队列未启用时自动回退为进程内去重定时器。
type Adapter struct {
	client   Client
	mu       sync.Mutex
	runner   func(ctx context.Context, taskID uint) error
	timers   map[uint]*time.Timer
	stopping bool
}

var _ semiautocontract.PollQueue = (*Adapter)(nil)

func New(client Client) *Adapter {
	return &Adapter{
		client: client,
		timers: make(map[uint]*time.Timer),
	}
}

// SetFallbackRunner 注入无 Redis 场景下的进程内轮询回调。
func (a *Adapter) SetFallbackRunner(fn func(ctx context.Context, taskID uint) error) {
	if a == nil {
		return
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	a.runner = fn
}

func (a *Adapter) EnqueuePoll(taskID uint, delay time.Duration) error {
	if a == nil || taskID == 0 {
		return nil
	}
	if delay < 0 {
		delay = 0
	}
	if a.client != nil && a.client.Enabled() {
		return a.client.EnqueueSemiAutoPoll(taskID, delay)
	}

	a.mu.Lock()
	defer a.mu.Unlock()
	if a.stopping || a.runner == nil {
		return nil
	}
	if existing, ok := a.timers[taskID]; ok {
		existing.Stop()
	}
	runner := a.runner
	a.timers[taskID] = time.AfterFunc(delay, func() {
		a.mu.Lock()
		delete(a.timers, taskID)
		stopped := a.stopping
		a.mu.Unlock()
		if stopped {
			return
		}
		ctx, cancel := context.WithTimeout(context.Background(), 40*time.Second)
		defer cancel()
		_ = runner(ctx, taskID)
	})
	return nil
}

func (a *Adapter) Stop() {
	if a == nil {
		return
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	a.stopping = true
	for id, t := range a.timers {
		t.Stop()
		delete(a.timers, id)
	}
}
