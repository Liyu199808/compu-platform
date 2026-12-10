package scheduler

import (
	"maps"
	"sort"

	"github.com/Liyu199808/compu-platform/internal/domain"
)

// BlockReason 说明排队任务本轮为什么没有被分配。
type BlockReason string

const (
	BlockReasonNone            BlockReason = ""
	BlockReasonCapacity        BlockReason = "CAPACITY"
	BlockReasonHeadReservation BlockReason = "HEAD_RESERVATION"
)

// Decision 是本轮对一个排队任务的决策，既供 RunOnce 执行，也供 API 解释排队原因。
type Decision struct {
	TaskID          string
	Position        int // FIFO 位置，1-based
	Node            string
	ProtectedHead   bool
	HeadGPUs        int // 受保护的队头需求；队头自己即自身需求
	MaxEligibleFree int
	Shortfall       int
	BlockReason     BlockReason
	ReservedNodes   []string
}

// PlanQueue 用与 RunOnce 相同的规则计算每个排队任务的去向。
// 它不写库；free 会被复制后模拟扣减，调用方状态不受影响。
func PlanQueue(queued []domain.Task, free, totals map[string]int) []Decision {
	ordered := append([]domain.Task(nil), queued...)
	sort.SliceStable(ordered, func(i, j int) bool {
		if !ordered[i].CreatedAt.Equal(ordered[j].CreatedAt) {
			return ordered[i].CreatedAt.Before(ordered[j].CreatedAt)
		}
		return ordered[i].ID < ordered[j].ID
	})

	remaining := maps.Clone(free)
	decisions := make([]Decision, 0, len(ordered))
	var protected *domain.Task

	for index, task := range ordered {
		decision := Decision{
			TaskID:   task.ID,
			Position: index + 1,
			HeadGPUs: task.GPUCount,
		}

		var (
			node string
			ok   bool
		)
		if protected == nil {
			node, ok = bestFit(remaining, task.GPUCount)
			decision.MaxEligibleFree = maxFree(remaining, nil, 0)
		} else {
			node, ok = bestFitBelowTotal(remaining, totals, task.GPUCount, protected.GPUCount)
			decision.MaxEligibleFree = maxFree(remaining, totals, protected.GPUCount)
			decision.HeadGPUs = protected.GPUCount
		}

		if ok {
			decision.Node = node
			remaining[node] -= task.GPUCount
			decisions = append(decisions, decision)
			continue
		}

		if protected == nil {
			head := task
			protected = &head
			decision.ProtectedHead = true
			decision.BlockReason = BlockReasonCapacity
			decision.ReservedNodes = nodesWithTotalAtLeast(totals, task.GPUCount)
		} else {
			decision.ReservedNodes = nodesWithTotalAtLeast(totals, protected.GPUCount)
			if maxFree(remaining, nil, 0) < task.GPUCount {
				decision.BlockReason = BlockReasonCapacity
			} else {
				decision.BlockReason = BlockReasonHeadReservation
			}
		}

		if decision.MaxEligibleFree < task.GPUCount {
			decision.Shortfall = task.GPUCount - decision.MaxEligibleFree
		}
		decisions = append(decisions, decision)
	}
	return decisions
}

// maxFree 返回空闲量最大值；maxTotal > 0 时只考虑总容量严格小于 maxTotal 的节点。
func maxFree(free, totals map[string]int, maxTotal int) int {
	best := 0
	found := false
	for name, value := range free {
		if maxTotal > 0 && totals[name] >= maxTotal {
			continue
		}
		if !found || value > best {
			best = value
			found = true
		}
	}
	return best
}

// nodesWithTotalAtLeast 返回总容量 >= need 的节点名，按名称升序。
func nodesWithTotalAtLeast(totals map[string]int, need int) []string {
	nodes := make([]string, 0)
	for name, total := range totals {
		if total >= need {
			nodes = append(nodes, name)
		}
	}
	sort.Strings(nodes)
	return nodes
}
