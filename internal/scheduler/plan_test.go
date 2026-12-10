package scheduler

import (
	"context"
	"maps"
	"testing"

	"github.com/Liyu199808/compu-platform/internal/clock"
	"github.com/Liyu199808/compu-platform/internal/domain"
)

func TestPlanQueueHeadReservationAllowsBackfill(t *testing.T) {
	queued := []domain.Task{
		queuedTask("head", 4, baseTime),
		queuedTask("follower", 1, baseTime.Add(1)),
	}
	free := map[string]int{"node-a": 2, "node-b": 2}
	totals := map[string]int{"node-a": 4, "node-b": 2}

	decisions := PlanQueue(queued, free, totals)
	if len(decisions) != 2 {
		t.Fatalf("决策数 = %d", len(decisions))
	}

	head := decisions[0]
	if head.Node != "" || !head.ProtectedHead {
		t.Fatalf("队头不应被调度：%+v", head)
	}
	if head.BlockReason != BlockReasonCapacity {
		t.Fatalf("队头阻塞原因 = %q", head.BlockReason)
	}
	if head.Shortfall != 2 || head.MaxEligibleFree != 2 {
		t.Fatalf("队头缺口/最大可用错误：%+v", head)
	}
	if len(head.ReservedNodes) != 1 || head.ReservedNodes[0] != "node-a" {
		t.Fatalf("队头预留节点错误：%v", head.ReservedNodes)
	}

	follower := decisions[1]
	if follower.Node != "node-b" {
		t.Fatalf("后队应回填 node-b：%+v", follower)
	}
	if follower.HeadGPUs != 4 {
		t.Fatalf("后队 HeadGPUs = %d", follower.HeadGPUs)
	}
	if follower.Position != 2 {
		t.Fatalf("后队位置 = %d", follower.Position)
	}
}

func TestPlanQueueFollowerBlockedByHeadReservation(t *testing.T) {
	queued := []domain.Task{
		queuedTask("head", 4, baseTime),
		queuedTask("follower", 4, baseTime.Add(1)),
	}
	free := map[string]int{"node-a": 0, "node-b": 2}
	totals := map[string]int{"node-a": 4, "node-b": 2}

	decisions := PlanQueue(queued, free, totals)
	follower := decisions[1]
	if follower.Node != "" {
		t.Fatalf("后队不应被调度：%+v", follower)
	}
	if follower.BlockReason != BlockReasonCapacity {
		t.Fatalf("后队阻塞原因 = %q", follower.BlockReason)
	}
	if follower.Shortfall != 2 || follower.MaxEligibleFree != 2 {
		t.Fatalf("后队缺口/最大可用错误：%+v", follower)
	}
}

func TestPlanQueueFollowerCanUseSmallNode(t *testing.T) {
	queued := []domain.Task{
		queuedTask("head", 4, baseTime),
		queuedTask("follower", 2, baseTime.Add(1)),
	}
	free := map[string]int{"node-a": 0, "node-b": 2}
	totals := map[string]int{"node-a": 4, "node-b": 2}

	decisions := PlanQueue(queued, free, totals)
	if decisions[1].Node != "node-b" {
		t.Fatalf("2 卡后队应使用 node-b：%+v", decisions[1])
	}
}

func TestPlanQueueMatchesRunOnce(t *testing.T) {
	store := newFakeStore(
		map[string]int{"node-a": 4, "node-b": 2},
		queuedTask("a", 4, baseTime),
		queuedTask("b", 1, baseTime.Add(1)),
		queuedTask("c", 2, baseTime.Add(2)),
	)
	ctx := context.Background()

	queued, err := store.ListQueued(ctx)
	if err != nil {
		t.Fatalf("ListQueued 失败：%v", err)
	}
	free, err := store.FreeGPUsByNode(ctx)
	if err != nil {
		t.Fatalf("FreeGPUsByNode 失败：%v", err)
	}
	totals, err := store.NodeTotalGPUs(ctx)
	if err != nil {
		t.Fatalf("NodeTotalGPUs 失败：%v", err)
	}
	decisions := PlanQueue(queued, free, totals)

	planned := make(map[string]struct{})
	for _, decision := range decisions {
		if decision.Node != "" {
			planned[decision.TaskID] = struct{}{}
		}
	}

	sched := New(store, clock.NewFakeClock(baseTime.Add(10)))
	if _, err := sched.RunOnce(ctx); err != nil {
		t.Fatalf("RunOnce 失败：%v", err)
	}
	applied := make(map[string]struct{})
	for _, tr := range store.applied() {
		applied[tr.TaskID] = struct{}{}
	}

	if !maps.Equal(planned, applied) {
		t.Fatalf("计划与实际调度不一致：planned=%v applied=%v", planned, applied)
	}
}
