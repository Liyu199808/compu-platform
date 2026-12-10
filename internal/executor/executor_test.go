package executor

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/Liyu199808/compu-platform/internal/clock"
	"github.com/Liyu199808/compu-platform/internal/domain"
)

// baseTime 是测试基准时间，保证断言可复现。
var baseTime = time.Date(2026, 12, 6, 10, 0, 0, 0, time.UTC)

// fakeStore 是包内测试替身：按 started_at + duration_sec 计算到期任务。
type fakeStore struct {
	mu    sync.Mutex
	tasks []domain.Task
	err   error
}

func (f *fakeStore) ListDueTasks(_ context.Context, now time.Time) ([]domain.Task, error) {
	f.mu.Lock()
	defer f.mu.Unlock()

	if f.err != nil {
		return nil, f.err
	}

	var due []domain.Task
	for _, task := range f.tasks {
		if task.Status != domain.TaskRunning || task.DurationSec == nil || task.StartedAt == nil {
			continue
		}
		deadline := task.StartedAt.Add(time.Duration(*task.DurationSec) * time.Second)
		if !deadline.After(now) {
			due = append(due, task)
		}
	}
	return due, nil
}

// ApplyTransition 仅满足 TASKS §2.4 的窄接口契约；
// 当前执行器不直接写库，完成路径由 CompleteFunc 负责。
func (f *fakeStore) ApplyTransition(context.Context, domain.Transition) (bool, error) {
	return false, nil
}

// recorder 记录 CompleteFunc 的调用，并可按任务注入错误。
type recorder struct {
	mu   sync.Mutex
	done []string
	fail map[string]error
}

func (r *recorder) complete(_ context.Context, taskID string) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	r.done = append(r.done, taskID)
	return r.fail[taskID]
}

func (r *recorder) completed() []string {
	r.mu.Lock()
	defer r.mu.Unlock()

	return append([]string(nil), r.done...)
}

func runningTask(id string, startedAt time.Time, durationSec int) domain.Task {
	return domain.Task{
		ID:          id,
		GPUCount:    1,
		Status:      domain.TaskRunning,
		StartedAt:   &startedAt,
		DurationSec: &durationSec,
	}
}

func assertCompleted(t *testing.T, rec *recorder, want ...string) {
	t.Helper()

	got := rec.completed()
	if len(got) != len(want) {
		t.Fatalf("完成调用 = %v，期望 %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("完成调用 = %v，期望 %v", got, want)
		}
	}
}

// TestTickCompletesOnlyDueTasks 验证只完成已到期的任务：
// 已到期、未到期、无时长（只能手动完成）三种任务同时存在时，只触发到期者。
func TestTickCompletesOnlyDueTasks(t *testing.T) {
	notDue := runningTask("not-due", baseTime, 10)
	manual := domain.Task{
		ID:        "manual",
		GPUCount:  1,
		Status:    domain.TaskRunning,
		StartedAt: &baseTime,
	}
	fs := &fakeStore{tasks: []domain.Task{
		runningTask("due", baseTime.Add(-10*time.Second), 5), // 到期于 base-5s
		notDue,
		manual,
	}}
	rec := &recorder{}
	e := New(fs, rec.complete, clock.NewFakeClock(baseTime))

	if err := e.Tick(context.Background()); err != nil {
		t.Fatalf("Tick 返回错误：%v", err)
	}
	assertCompleted(t, rec, "due")
}

// TestTickWaitsUntilDue 验证未到期不触发，到达 started_at+duration 的瞬间才完成。
func TestTickWaitsUntilDue(t *testing.T) {
	fs := &fakeStore{tasks: []domain.Task{
		runningTask("t1", baseTime, 10),
	}}
	rec := &recorder{}
	fake := clock.NewFakeClock(baseTime)
	e := New(fs, rec.complete, fake)

	fake.Advance(9 * time.Second)
	if err := e.Tick(context.Background()); err != nil {
		t.Fatalf("Tick 返回错误：%v", err)
	}
	assertCompleted(t, rec)

	fake.Advance(time.Second) // 恰好 started_at + duration
	if err := e.Tick(context.Background()); err != nil {
		t.Fatalf("Tick 返回错误：%v", err)
	}
	assertCompleted(t, rec, "t1")
}

// TestRestartCompletesDueOnFirstTick 模拟重启：
// 服务中断期间已到期的任务，在新执行器的首轮扫描中被补完成。
func TestRestartCompletesDueOnFirstTick(t *testing.T) {
	fs := &fakeStore{tasks: []domain.Task{
		runningTask("overdue", baseTime.Add(-time.Hour), 10),
	}}
	rec := &recorder{}
	// 重启后新建执行器：没有内存状态，只依据持久化的 started_at 判断。
	e := New(fs, rec.complete, clock.NewFakeClock(baseTime))

	if err := e.Tick(context.Background()); err != nil {
		t.Fatalf("Tick 返回错误：%v", err)
	}
	assertCompleted(t, rec, "overdue")
}

// TestRunCompletesOverdueOnStart 验证 Run 启动时先执行一轮扫描，
// 使重启后的补完成不依赖 1s 定时器。
func TestRunCompletesOverdueOnStart(t *testing.T) {
	fs := &fakeStore{tasks: []domain.Task{
		runningTask("overdue", baseTime.Add(-time.Hour), 10),
	}}
	rec := &recorder{}
	e := New(fs, rec.complete, clock.NewFakeClock(baseTime))

	// 用已取消的 ctx 让 Run 在首轮 Tick 后立即退出，避免 sleep。
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	e.Run(ctx)

	assertCompleted(t, rec, "overdue")
}

// TestTickContinuesAfterOneTaskFails 验证单个任务完成失败
// 不会阻塞同一轮的其它到期任务，且错误会聚合返回。
func TestTickContinuesAfterOneTaskFails(t *testing.T) {
	fs := &fakeStore{tasks: []domain.Task{
		runningTask("a", baseTime.Add(-time.Minute), 1),
		runningTask("b", baseTime.Add(-time.Minute), 1),
	}}
	rec := &recorder{fail: map[string]error{"a": errors.New("完成失败")}}
	e := New(fs, rec.complete, clock.NewFakeClock(baseTime))

	if err := e.Tick(context.Background()); err == nil {
		t.Fatal("期望 Tick 返回聚合错误，实际为 nil")
	}
	assertCompleted(t, rec, "a", "b")
}

// TestTickReturnsStoreError 验证查询到期任务失败时错误向上传播。
func TestTickReturnsStoreError(t *testing.T) {
	fs := &fakeStore{err: errors.New("查询失败")}
	e := New(fs, (&recorder{}).complete, clock.NewFakeClock(baseTime))

	if err := e.Tick(context.Background()); err == nil {
		t.Fatal("期望 Tick 返回错误，实际为 nil")
	}
}

// TestRunStopsOnStop 验证 Stop 能让阻塞中的 Run 退出。
func TestRunStopsOnStop(t *testing.T) {
	e := New(&fakeStore{}, (&recorder{}).complete, clock.NewFakeClock(baseTime))
	e.Stop()

	done := make(chan struct{})
	go func() {
		e.Run(context.Background())
		close(done)
	}()

	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("Run 在 Stop 之后未退出")
	}
}

// TestRunStopsOnContextCancel 验证 ctx 取消能让 Run 退出。
func TestRunStopsOnContextCancel(t *testing.T) {
	e := New(&fakeStore{}, (&recorder{}).complete, clock.NewFakeClock(baseTime))

	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	done := make(chan struct{})
	go func() {
		e.Run(ctx)
		close(done)
	}()

	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("Run 在 ctx 取消之后未退出")
	}
}

// TestTickRunsSchedulerReconcile 验证每轮 tick 都会执行一次调度兜底。
func TestTickRunsSchedulerReconcile(t *testing.T) {
	fs := &fakeStore{}
	rec := &recorder{}
	calls := 0
	e := New(fs, rec.complete, clock.NewFakeClock(baseTime),
		WithScheduler(func(context.Context) (int, error) {
			calls++
			return 0, nil
		}))

	if err := e.Tick(context.Background()); err != nil {
		t.Fatalf("Tick 返回错误：%v", err)
	}
	if calls != 1 {
		t.Fatalf("调度兜底调用次数 = %d，期望 1", calls)
	}
}

// TestTickReconcilesEvenWhenDueQueryFails 验证两个子系统互不拖死：
// 查询到期任务失败时，调度兜底仍要执行。
func TestTickReconcilesEvenWhenDueQueryFails(t *testing.T) {
	fs := &fakeStore{err: errors.New("查询失败")}
	rec := &recorder{}
	calls := 0
	e := New(fs, rec.complete, clock.NewFakeClock(baseTime),
		WithScheduler(func(context.Context) (int, error) {
			calls++
			return 0, nil
		}))

	if err := e.Tick(context.Background()); err == nil {
		t.Fatal("期望 Tick 返回到期查询错误，实际为 nil")
	}
	if calls != 1 {
		t.Fatalf("到期查询失败时仍应执行调度兜底：calls=%d want=1", calls)
	}
}

// TestTickAggregatesSchedulerError 验证调度兜底失败会与完成错误一起返回。
func TestTickAggregatesSchedulerError(t *testing.T) {
	fs := &fakeStore{}
	rec := &recorder{}
	e := New(fs, rec.complete, clock.NewFakeClock(baseTime),
		WithScheduler(func(context.Context) (int, error) {
			return 0, errors.New("调度失败")
		}))

	if err := e.Tick(context.Background()); err == nil {
		t.Fatal("期望 Tick 返回调度错误，实际为 nil")
	}
}
