package scheduler

import (
	"context"
	"errors"
	"maps"
	"sync"
	"testing"
	"time"

	"github.com/Liyu199808/compu-platform/internal/clock"
	"github.com/Liyu199808/compu-platform/internal/domain"
)

// baseTime 是测试基准时间，保证断言可复现。
var baseTime = time.Date(2026, 12, 6, 10, 0, 0, 0, time.UTC)

// fakeStore 是包内测试替身：节点总量固定，空闲量由 RUNNING 任务实时派生，
// 与真实 store “不维护 allocated_gpus 计数器”的语义一致。
type fakeStore struct {
	mu           sync.Mutex
	nodes        map[string]int
	tasks        []domain.Task
	transitions  []domain.Transition
	applyErr     error
	forceCASFail bool
}

func newFakeStore(nodes map[string]int, tasks ...domain.Task) *fakeStore {
	return &fakeStore{nodes: nodes, tasks: tasks}
}

func (f *fakeStore) ListQueued(context.Context) ([]domain.Task, error) {
	f.mu.Lock()
	defer f.mu.Unlock()

	var queued []domain.Task
	for _, task := range f.tasks {
		if task.Status == domain.TaskQueued {
			queued = append(queued, task)
		}
	}
	return queued, nil
}

func (f *fakeStore) FreeGPUsByNode(context.Context) (map[string]int, error) {
	f.mu.Lock()
	defer f.mu.Unlock()

	free := make(map[string]int, len(f.nodes))
	maps.Copy(free, f.nodes)
	for _, task := range f.tasks {
		if task.Status == domain.TaskRunning && task.NodeName != nil {
			free[*task.NodeName] -= task.GPUCount
		}
	}
	return free, nil
}

func (f *fakeStore) ApplyTransition(_ context.Context, tr domain.Transition) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()

	if f.applyErr != nil {
		return false, f.applyErr
	}
	if f.forceCASFail {
		return false, nil
	}

	for i := range f.tasks {
		if f.tasks[i].ID != tr.TaskID {
			continue
		}
		if f.tasks[i].Status != tr.From {
			return false, nil
		}
		f.tasks[i].Status = tr.To
		f.tasks[i].NodeName = tr.NodeName
		f.tasks[i].StartedAt = tr.StartedAt
		f.tasks[i].FinishedAt = tr.FinishedAt
		f.transitions = append(f.transitions, tr)
		return true, nil
	}
	return false, nil
}

// taskByID 返回任务快照，便于断言最终状态。
func (f *fakeStore) taskByID(id string) (domain.Task, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()

	for _, task := range f.tasks {
		if task.ID == id {
			return task, true
		}
	}
	return domain.Task{}, false
}

// applied 返回已成功写入的状态转移副本。
func (f *fakeStore) applied() []domain.Transition {
	f.mu.Lock()
	defer f.mu.Unlock()

	return append([]domain.Transition(nil), f.transitions...)
}

func queuedTask(id string, gpus int, createdAt time.Time) domain.Task {
	return domain.Task{
		ID:        id,
		GPUCount:  gpus,
		Status:    domain.TaskQueued,
		CreatedAt: createdAt,
	}
}

// TestRunOnceBestFitScenario 覆盖任务卡首条用例：
// 4 卡任务落到 node-a、2 卡任务落到 node-b，1 卡任务因资源不足继续排队。
func TestRunOnceBestFitScenario(t *testing.T) {
	fs := newFakeStore(
		map[string]int{"node-a": 4, "node-b": 2},
		queuedTask("t1", 4, baseTime),
		queuedTask("t2", 2, baseTime.Add(time.Second)),
		queuedTask("t3", 1, baseTime.Add(2*time.Second)),
	)
	now := baseTime.Add(time.Minute)
	s := New(fs, clock.NewFakeClock(now))

	got, err := s.RunOnce(context.Background())
	if err != nil {
		t.Fatalf("RunOnce 返回错误：%v", err)
	}
	if got != 2 {
		t.Fatalf("本轮调度数量 = %d，期望 2", got)
	}

	assertScheduled := func(id, node string) {
		t.Helper()
		task, ok := fs.taskByID(id)
		if !ok {
			t.Fatalf("任务 %s 不存在", id)
		}
		if task.Status != domain.TaskRunning {
			t.Fatalf("任务 %s 状态 = %s，期望 RUNNING", id, task.Status)
		}
		if task.NodeName == nil || *task.NodeName != node {
			t.Fatalf("任务 %s 节点 = %v，期望 %s", id, task.NodeName, node)
		}
		if task.StartedAt == nil || !task.StartedAt.Equal(now) {
			t.Fatalf("任务 %s started_at = %v，期望 %v", id, task.StartedAt, now)
		}
	}
	assertScheduled("t1", "node-a")
	assertScheduled("t2", "node-b")

	t3, ok := fs.taskByID("t3")
	if !ok {
		t.Fatal("任务 t3 不存在")
	}
	if t3.Status != domain.TaskQueued || t3.NodeName != nil {
		t.Fatalf("任务 t3 应继续排队，实际 status=%s node=%v", t3.Status, t3.NodeName)
	}

	transitions := fs.applied()
	if len(transitions) != 2 {
		t.Fatalf("状态转移数量 = %d，期望 2", len(transitions))
	}
	for i, wantID := range []string{"t1", "t2"} {
		tr := transitions[i]
		if tr.TaskID != wantID {
			t.Fatalf("第 %d 条转移任务 = %s，期望 %s", i, tr.TaskID, wantID)
		}
		if tr.From != domain.TaskQueued || tr.To != domain.TaskRunning {
			t.Fatalf("任务 %s 转移 %s→%s，期望 QUEUED→RUNNING", tr.TaskID, tr.From, tr.To)
		}
		if tr.NodeName == nil {
			t.Fatalf("任务 %s 的转移缺少 node_name", tr.TaskID)
		}
		if tr.Event.TaskID != tr.TaskID || tr.Event.Type != "SCHEDULED" {
			t.Fatalf("任务 %s 的事件不合法：%+v", tr.TaskID, tr.Event)
		}
		if !tr.Event.CreatedAt.Equal(now) {
			t.Fatalf("任务 %s 事件时间 = %v，期望 %v", tr.TaskID, tr.Event.CreatedAt, now)
		}
	}

	free, err := fs.FreeGPUsByNode(context.Background())
	if err != nil {
		t.Fatalf("查询空闲量失败：%v", err)
	}
	if free["node-a"] != 0 || free["node-b"] != 0 {
		t.Fatalf("调度后空闲量 = %v，期望两节点都为 0", free)
	}
}

// TestBestFitPicksSmallestSufficientNode 验证 Best-Fit：
// 2 卡任务在 node-a(4 空闲) 与 node-b(2 空闲) 之间应选择 node-b。
func TestBestFitPicksSmallestSufficientNode(t *testing.T) {
	fs := newFakeStore(
		map[string]int{"node-a": 4, "node-b": 2},
		queuedTask("t1", 2, baseTime),
	)
	s := New(fs, clock.NewFakeClock(baseTime))

	got, err := s.RunOnce(context.Background())
	if err != nil {
		t.Fatalf("RunOnce 返回错误：%v", err)
	}
	if got != 1 {
		t.Fatalf("本轮调度数量 = %d，期望 1", got)
	}

	task, _ := fs.taskByID("t1")
	if task.NodeName == nil || *task.NodeName != "node-b" {
		t.Fatalf("任务落到 %v，期望 node-b（Best-Fit 选空闲量最小）", task.NodeName)
	}
}

// TestBestFitTieBreaksByName 验证空闲量并列时按节点名升序，
// 并重复多轮确认结果不受 map 遍历顺序影响。
func TestBestFitTieBreaksByName(t *testing.T) {
	for round := range 50 {
		fs := newFakeStore(
			map[string]int{"node-b": 2, "node-a": 2, "node-c": 3},
			queuedTask("t1", 2, baseTime),
		)
		s := New(fs, clock.NewFakeClock(baseTime))

		if _, err := s.RunOnce(context.Background()); err != nil {
			t.Fatalf("第 %d 轮 RunOnce 返回错误：%v", round, err)
		}

		task, _ := fs.taskByID("t1")
		if task.NodeName == nil || *task.NodeName != "node-a" {
			t.Fatalf("第 %d 轮任务落到 %v，期望 node-a（并列按名称升序）", round, task.NodeName)
		}
	}
}

// TestHeadOfLineBlocking 验证严格 FIFO：队头放不下时，
// 后面本可以放下的任务也不得调度。
func TestHeadOfLineBlocking(t *testing.T) {
	fs := newFakeStore(
		map[string]int{"node-a": 2, "node-b": 2},
		queuedTask("head", 4, baseTime),
		queuedTask("next", 1, baseTime.Add(time.Second)),
	)
	s := New(fs, clock.NewFakeClock(baseTime))

	got, err := s.RunOnce(context.Background())
	if err != nil {
		t.Fatalf("RunOnce 返回错误：%v", err)
	}
	if got != 0 {
		t.Fatalf("本轮调度数量 = %d，期望 0（队头阻塞）", got)
	}
	if len(fs.applied()) != 0 {
		t.Fatalf("队头阻塞时不应产生状态转移，实际有 %d 条", len(fs.applied()))
	}
	for _, id := range []string{"head", "next"} {
		task, _ := fs.taskByID(id)
		if task.Status != domain.TaskQueued {
			t.Fatalf("任务 %s 状态 = %s，期望继续 QUEUED", id, task.Status)
		}
	}
}

// TestNoCrossNodeSplit 验证任务不能跨节点拆分：
// 两个节点各 2 卡空闲，3 卡任务仍然无法运行。
func TestNoCrossNodeSplit(t *testing.T) {
	fs := newFakeStore(
		map[string]int{"node-a": 2, "node-b": 2},
		queuedTask("t1", 3, baseTime),
	)
	s := New(fs, clock.NewFakeClock(baseTime))

	got, err := s.RunOnce(context.Background())
	if err != nil {
		t.Fatalf("RunOnce 返回错误：%v", err)
	}
	if got != 0 {
		t.Fatalf("本轮调度数量 = %d，期望 0（不跨节点拆分）", got)
	}
	task, _ := fs.taskByID("t1")
	if task.Status != domain.TaskQueued || task.NodeName != nil {
		t.Fatalf("任务应继续排队，实际 status=%s node=%v", task.Status, task.NodeName)
	}
}

// TestRunOnceProcessesInCreatedAtThenIDOrder 验证队列顺序：
// 先按 created_at 升序，同一时刻再按 id 升序。
func TestRunOnceProcessesInCreatedAtThenIDOrder(t *testing.T) {
	fs := newFakeStore(
		map[string]int{"node-a": 8},
		queuedTask("zz", 2, baseTime.Add(time.Second)),
		queuedTask("m", 2, baseTime),
		queuedTask("a", 2, baseTime),
		queuedTask("z", 2, baseTime),
	)
	s := New(fs, clock.NewFakeClock(baseTime))

	got, err := s.RunOnce(context.Background())
	if err != nil {
		t.Fatalf("RunOnce 返回错误：%v", err)
	}
	if got != 4 {
		t.Fatalf("本轮调度数量 = %d，期望 4", got)
	}

	transitions := fs.applied()
	want := []string{"a", "m", "z", "zz"}
	if len(transitions) != len(want) {
		t.Fatalf("状态转移数量 = %d，期望 %d", len(transitions), len(want))
	}
	for i, wantID := range want {
		if transitions[i].TaskID != wantID {
			t.Fatalf("第 %d 条转移任务 = %s，期望 %s", i, transitions[i].TaskID, wantID)
		}
	}
}

// TestRunOnceSkipsWhenCASFails 验证 CAS 失败（状态已被并发修改）时
// 不占用空闲量，也不计入本轮调度数量。
func TestRunOnceSkipsWhenCASFails(t *testing.T) {
	fs := newFakeStore(
		map[string]int{"node-a": 4},
		queuedTask("t1", 1, baseTime),
	)
	fs.forceCASFail = true
	s := New(fs, clock.NewFakeClock(baseTime))

	got, err := s.RunOnce(context.Background())
	if err != nil {
		t.Fatalf("RunOnce 返回错误：%v", err)
	}
	if got != 0 {
		t.Fatalf("CAS 失败时调度数量 = %d，期望 0", got)
	}
	task, _ := fs.taskByID("t1")
	if task.Status != domain.TaskQueued {
		t.Fatalf("任务状态 = %s，期望仍为 QUEUED", task.Status)
	}
}

// TestRunOnceReturnsStoreError 验证底层写入错误会向上传播。
func TestRunOnceReturnsStoreError(t *testing.T) {
	fs := newFakeStore(
		map[string]int{"node-a": 4},
		queuedTask("t1", 1, baseTime),
	)
	fs.applyErr = errors.New("写入失败")
	s := New(fs, clock.NewFakeClock(baseTime))

	if _, err := s.RunOnce(context.Background()); err == nil {
		t.Fatal("期望 RunOnce 返回错误，实际为 nil")
	}
}
