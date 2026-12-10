package service_test

import (
	"context"
	"testing"
	"time"

	"github.com/Liyu199808/compu-platform/internal/domain"
	"github.com/Liyu199808/compu-platform/internal/service"
	"github.com/Liyu199808/compu-platform/internal/store"
)

// TestSubmitWithIdempotencyReplay 验证重放返回原任务、不重复建任务/写事件。
func TestSubmitWithIdempotencyReplay(t *testing.T) {
	env := newNotifyEnv(t, notifyEnvOptions{})
	user := env.newUser("idem_owner")

	env.clk.Advance(time.Second)
	first, replayed, err := env.svc.SubmitWithIdempotency(env.ctx, user, service.SubmitInput{
		Name: "train", GPUCount: 1,
	}, "key-1")
	if err != nil {
		t.Fatalf("首次幂等提交失败：%v", err)
	}
	if replayed || first.Task.ID == "" {
		t.Fatalf("首次提交结果异常：replayed=%v view=%+v", replayed, first)
	}

	env.clk.Advance(time.Second)
	second, replayed, err := env.svc.SubmitWithIdempotency(env.ctx, user, service.SubmitInput{
		Name: "train", GPUCount: 1,
	}, "key-1")
	if err != nil {
		t.Fatalf("重放失败：%v", err)
	}
	if !replayed {
		t.Fatal("第二次提交应为重放")
	}
	if second.Task.ID != first.Task.ID {
		t.Fatalf("重放返回了不同任务：got=%s want=%s", second.Task.ID, first.Task.ID)
	}

	tasks, err := env.db.ListTasksByOwner(env.ctx, user.ID, nil)
	if err != nil {
		t.Fatalf("查询任务失败：%v", err)
	}
	if len(tasks) != 1 {
		t.Fatalf("任务数 = %d，期望 1", len(tasks))
	}
	events, err := env.db.ListEvents(env.ctx, first.Task.ID)
	if err != nil {
		t.Fatalf("查询事件失败：%v", err)
	}
	submitted := 0
	for _, event := range events {
		if event.Event.Type == "SUBMITTED" {
			submitted++
		}
	}
	if submitted != 1 {
		t.Fatalf("SUBMITTED 事件数 = %d，期望 1（重放不应再写提交事件）", submitted)
	}
}

// TestSubmitWithIdempotencySameNameDifferentKey 验证同名但不同 key 会创建两个任务。
func TestSubmitWithIdempotencySameNameDifferentKey(t *testing.T) {
	env := newNotifyEnv(t, notifyEnvOptions{})
	user := env.newUser("idem_owner")

	env.clk.Advance(time.Second)
	first, _, err := env.svc.SubmitWithIdempotency(env.ctx, user, service.SubmitInput{
		Name: "same", GPUCount: 1,
	}, "key-1")
	if err != nil {
		t.Fatalf("首次提交失败：%v", err)
	}

	env.clk.Advance(time.Second)
	second, replayed, err := env.svc.SubmitWithIdempotency(env.ctx, user, service.SubmitInput{
		Name: "same", GPUCount: 1,
	}, "key-2")
	if err != nil {
		t.Fatalf("第二次提交失败：%v", err)
	}
	if replayed || second.Task.ID == first.Task.ID {
		t.Fatalf("不同 key 应创建新任务：replayed=%v first=%s second=%s", replayed, first.Task.ID, second.Task.ID)
	}

	tasks, err := env.db.ListTasksByOwner(env.ctx, user.ID, nil)
	if err != nil {
		t.Fatalf("查询任务失败：%v", err)
	}
	if len(tasks) != 2 {
		t.Fatalf("任务数 = %d，期望 2", len(tasks))
	}
}

// countingScheduler 记录调度次数，并保存调度时上下文的错误状态。
type countingScheduler struct {
	calls  int
	ctxErr error
}

func (s *countingScheduler) RunOnce(ctx context.Context) (int, error) {
	s.calls++
	s.ctxErr = ctx.Err()
	return 0, nil
}

// cancelAfterCreateStore 在任务真正落库后取消请求上下文，
// 模拟“已提交、尚未调度”时客户端断开。
type cancelAfterCreateStore struct {
	*store.DB
	cancel context.CancelFunc
}

func (s *cancelAfterCreateStore) CreateTaskIdempotent(ctx context.Context, task domain.Task, event domain.TaskEvent, key, requestHash string) (store.IdempotentCreateResult, error) {
	res, err := s.DB.CreateTaskIdempotent(ctx, task, event, key, requestHash)
	if s.cancel != nil {
		s.cancel()
	}
	return res, err
}

// TestSubmitWithIdempotencySchedulesOnReplay 防回归：
// 首次提交可能已落库但调度失败，客户端的幂等重试必须补一次调度。
func TestSubmitWithIdempotencySchedulesOnReplay(t *testing.T) {
	env := newTaskEnv(t)
	user := env.newUser("idem_replay_sched", domain.RoleUser)

	sched := &countingScheduler{}
	svc := service.NewTaskService(env.db, sched, env.clk)
	input := service.SubmitInput{Name: "replay-sched", GPUCount: 1}

	if _, replayed, err := svc.SubmitWithIdempotency(env.ctx, user, input, "rk"); err != nil || replayed {
		t.Fatalf("首次提交异常：replayed=%v err=%v", replayed, err)
	}
	if sched.calls != 1 {
		t.Fatalf("首次提交应调度一次：got=%d", sched.calls)
	}

	if _, replayed, err := svc.SubmitWithIdempotency(env.ctx, user, input, "rk"); err != nil || !replayed {
		t.Fatalf("重放异常：replayed=%v err=%v", replayed, err)
	}
	if sched.calls != 2 {
		t.Fatalf("重放也应补一次调度（修复前会跳过）：got=%d want=2", sched.calls)
	}
}

// TestSubmitSchedulesWithDetachedContext 防回归：
// 请求上下文在任务提交后被取消，调度仍必须执行，且使用不随请求取消的上下文。
func TestSubmitSchedulesWithDetachedContext(t *testing.T) {
	env := newTaskEnv(t)
	user := env.newUser("idem_detach", domain.RoleUser)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	sched := &countingScheduler{}
	st := &cancelAfterCreateStore{DB: env.db, cancel: cancel}
	svc := service.NewTaskService(st, sched, env.clk)

	// 提交后的 taskView 会因 ctx 取消而失败，这里只关心调度是否发生。
	_, _, _ = svc.SubmitWithIdempotency(ctx, user, service.SubmitInput{Name: "detach", GPUCount: 1}, "dk")

	if sched.calls != 1 {
		t.Fatalf("提交后应调度一次（修复前因请求 ctx 取消而跳过）：got=%d", sched.calls)
	}
	if sched.ctxErr != nil {
		t.Fatalf("调度上下文不应随请求取消：err=%v", sched.ctxErr)
	}
}
