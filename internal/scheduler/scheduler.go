// Package scheduler 实现严格 FIFO + Best-Fit 的任务调度。
// 调度器只认任务、节点与 GPU 数，不感知 HTTP 与用户（DESIGN §2.3）。
package scheduler

import (
	"context"
	"fmt"
	"sort"
	"sync"

	"github.com/Liyu199808/compu-platform/internal/clock"
	"github.com/Liyu199808/compu-platform/internal/domain"
)

// Store 是调度器依赖的窄接口（TASKS §2.4）：
// 只读排队任务、节点空闲量与总容量，写入统一走 ApplyTransition 的 CAS 原语。
type Store interface {
	ListQueued(ctx context.Context) ([]domain.Task, error)
	FreeGPUsByNode(ctx context.Context) (map[string]int, error)
	NodeTotalGPUs(ctx context.Context) (map[string]int, error)
	ApplyTransition(ctx context.Context, tr domain.Transition) (bool, error)
}

// Scheduler 串行执行调度：同一进程内同一时刻只有一次 RunOnce 在决策。
// 决策与写入都在同一把互斥锁内完成，因此不存在“读到过期空闲量”的窗口。
type Scheduler struct {
	store Store
	clk   clock.Clock
	mu    sync.Mutex
}

// New 构造调度器。clk 用于填充 started_at 与事件时间。
func New(store Store, clk clock.Clock) *Scheduler {
	return &Scheduler{store: store, clk: clk}
}

// RunOnce 执行一轮调度，返回本轮成功分配的任务数。
// 规则（DESIGN §5.1）：
//   - 按 (created_at, id) 升序尝试；
//   - 队头放不下时不再结束本轮，而是把它记为“受保护队头”，
//     后续任务只能使用总容量小于队头需求的节点（这些节点永远放不下队头，
//     借给后队不会延迟队头）；
//   - 队头可放时仍先于后队分配；候选节点为 free_gpus >= gpu_count；
//   - Best-Fit 选空闲量最小者，并列按节点名升序。
func (s *Scheduler) RunOnce(ctx context.Context) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	queued, err := s.store.ListQueued(ctx)
	if err != nil {
		return 0, fmt.Errorf("查询排队任务失败：%w", err)
	}
	if len(queued) == 0 {
		return 0, nil
	}

	free, err := s.store.FreeGPUsByNode(ctx)
	if err != nil {
		return 0, fmt.Errorf("查询节点空闲 GPU 失败：%w", err)
	}

	totals, err := s.store.NodeTotalGPUs(ctx)
	if err != nil {
		return 0, fmt.Errorf("查询节点总容量失败：%w", err)
	}

	// store 已按 (created_at, id) 排序；这里再排一次，
	// 保证严格 FIFO 不依赖 store 的实现细节。
	sort.SliceStable(queued, func(i, j int) bool {
		if !queued[i].CreatedAt.Equal(queued[j].CreatedAt) {
			return queued[i].CreatedAt.Before(queued[j].CreatedAt)
		}
		return queued[i].ID < queued[j].ID
	})

	now := s.clk.Now()
	scheduled := 0
	var protected *domain.Task
	for _, task := range queued {
		var (
			node string
			ok   bool
		)
		if protected == nil {
			node, ok = bestFit(free, task.GPUCount)
		} else {
			// 队头预留：后队只能用总容量小于队头需求的节点，
			// 这些节点永远放不下队头，因此不会延迟它。
			node, ok = bestFitBelowTotal(free, totals, task.GPUCount, protected.GPUCount)
		}
		if !ok {
			if protected == nil {
				head := task
				protected = &head
			}
			continue
		}

		nodeName := node
		startedAt := now
		tr := domain.Transition{
			TaskID:    task.ID,
			From:      domain.TaskQueued,
			To:        domain.TaskRunning,
			NodeName:  &nodeName,
			StartedAt: &startedAt,
			Event: domain.TaskEvent{
				TaskID:    task.ID,
				Type:      "SCHEDULED",
				Detail:    fmt.Sprintf("系统调度到节点 %s", node),
				CreatedAt: now,
			},
		}

		applied, err := s.store.ApplyTransition(ctx, tr)
		if err != nil {
			return scheduled, fmt.Errorf("任务 %s 调度写入失败：%w", task.ID, err)
		}
		if !applied {
			// CAS 失败说明该任务状态已被并发修改（例如刚被取消）。
			// 它已不在队列中，跳过且不占用空闲量，继续处理后续任务。
			continue
		}

		// 本轮在内存中扣减空闲量，避免每个任务都重新聚合查询。
		free[node] -= task.GPUCount
		scheduled++
	}
	return scheduled, nil
}

// bestFit 返回 free_gpus 最小且放得下的节点；并列按节点名升序，保证确定性。
func bestFit(free map[string]int, need int) (string, bool) {
	return bestFitBelowTotal(free, nil, need, 0)
}

// bestFitBelowTotal 只在总容量严格小于 maxTotal 的节点上做 Best-Fit。
// maxTotal <= 0 表示不限制（即普通 Best-Fit）。
func bestFitBelowTotal(free, totals map[string]int, need, maxTotal int) (string, bool) {
	best := ""
	bestFree := 0
	for name, f := range free {
		if maxTotal > 0 && totals[name] >= maxTotal {
			continue
		}
		if f < need {
			continue
		}
		if best == "" || f < bestFree || (f == bestFree && name < best) {
			best, bestFree = name, f
		}
	}
	return best, best != ""
}
