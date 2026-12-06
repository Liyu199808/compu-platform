// Package executor 负责让带时长（duration_sec）的 RUNNING 任务到点自动完成。
// 执行器不直接写库：到点后调用注入的 CompleteFunc（生产实现为
// service.CompleteSystem，由 T4 提供），由 service 走状态机与 CAS。
package executor

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/Liyu199808/compu-platform/internal/clock"
	"github.com/Liyu199808/compu-platform/internal/domain"
)

// defaultInterval 是扫描到期任务的默认周期。
const defaultInterval = time.Second

// CompleteFunc 由服务层注入，负责把任务从 RUNNING 转移到 COMPLETED。
// T2 只定义签名，不实现写库（TASKS T2 实现要点 4）。
type CompleteFunc func(ctx context.Context, taskID string) error

// Store 是执行器依赖的窄接口（TASKS §2.4）。
// 当前实现只调用 ListDueTasks；完成写库由注入的 CompleteFunc 完成，
// ApplyTransition 保留在契约中，供未来执行器直接 CAS 的扩展使用。
type Store interface {
	ListDueTasks(ctx context.Context, now time.Time) ([]domain.Task, error)
	ApplyTransition(ctx context.Context, tr domain.Transition) (bool, error)
}

// Executor 周期扫描到期任务并触发完成。
type Executor struct {
	store    Store
	complete CompleteFunc
	clk      clock.Clock
	interval time.Duration

	stopCh   chan struct{}
	stopOnce sync.Once
}

// Option 用于调整执行器行为；目前只有测试需要修改扫描周期。
type Option func(*Executor)

// WithInterval 设置扫描周期；非正数会被忽略，保持默认 1s。
func WithInterval(d time.Duration) Option {
	return func(e *Executor) {
		if d > 0 {
			e.interval = d
		}
	}
}

// New 构造执行器。
func New(store Store, complete CompleteFunc, clk clock.Clock, opts ...Option) *Executor {
	e := &Executor{
		store:    store,
		complete: complete,
		clk:      clk,
		interval: defaultInterval,
		stopCh:   make(chan struct{}),
	}
	for _, opt := range opts {
		opt(e)
	}
	return e
}

// Tick 执行一轮扫描：查询 now 时刻已到期的 RUNNING 任务，
// 逐个调用 CompleteFunc。单个任务完成失败不会阻塞其他到期任务，
// 错误会聚合返回；完成操作本身是 CAS 幂等的，下一轮可安全重试。
func (e *Executor) Tick(ctx context.Context) error {
	due, err := e.store.ListDueTasks(ctx, e.clk.Now())
	if err != nil {
		return fmt.Errorf("查询到期任务失败：%w", err)
	}

	var errs []error
	for _, task := range due {
		if err := e.complete(ctx, task.ID); err != nil {
			errs = append(errs, fmt.Errorf("任务 %s 自动完成失败：%w", task.ID, err))
		}
	}
	return errors.Join(errs...)
}

// Run 启动周期扫描，直到 ctx 取消或 Stop 被调用。
// 启动时先立即 Tick 一次，使重启后已到期的任务在首轮被补完成（DESIGN §6.4）。
// Tick 的瞬时错误不终止循环：完成路径幂等，下一轮会重试。
func (e *Executor) Run(ctx context.Context) {
	_ = e.Tick(ctx)

	ticker := time.NewTicker(e.interval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-e.stopCh:
			return
		case <-ticker.C:
			_ = e.Tick(ctx)
		}
	}
}

// Stop 停止扫描循环，可重复调用。
func (e *Executor) Stop() {
	e.stopOnce.Do(func() {
		close(e.stopCh)
	})
}
