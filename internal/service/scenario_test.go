package service_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/Liyu199808/compu-platform/internal/clock"
	"github.com/Liyu199808/compu-platform/internal/domain"
	"github.com/Liyu199808/compu-platform/internal/executor"
	"github.com/Liyu199808/compu-platform/internal/scheduler"
	"github.com/Liyu199808/compu-platform/internal/service"
	"github.com/Liyu199808/compu-platform/internal/store"
	"github.com/Liyu199808/compu-platform/internal/testutil"

	"github.com/google/uuid"
)

var taskTestBaseTime = time.Date(2026, 12, 7, 9, 0, 0, 0, time.UTC)

// taskEnv 是 T4 service 测试的完整环境：真实 store + 真实 scheduler + FakeClock。
type taskEnv struct {
	t     *testing.T
	db    *store.DB
	clk   *clock.FakeClock
	sched *scheduler.Scheduler
	svc   *service.TaskService
	ctx   context.Context
}

func newTaskEnv(t *testing.T) *taskEnv {
	t.Helper()

	db := testutil.NewTestStore(t)
	ctx := context.Background()
	if err := db.UpsertNodes(ctx, []domain.Node{
		{Name: "node-a", TotalGPUs: 4},
		{Name: "node-b", TotalGPUs: 2},
	}); err != nil {
		t.Fatalf("写入测试节点失败：%v", err)
	}

	clk := clock.NewFakeClock(taskTestBaseTime)
	sched := scheduler.New(db, clk)
	return &taskEnv{
		t:     t,
		db:    db,
		clk:   clk,
		sched: sched,
		svc:   service.NewTaskService(db, sched, clk),
		ctx:   ctx,
	}
}

func (e *taskEnv) newUser(username string, role domain.Role) *domain.User {
	e.t.Helper()

	now := e.clk.Now()
	user := domain.User{
		ID:           uuid.NewString(),
		Username:     username,
		PasswordHash: "test-hash",
		Role:         role,
		CreatedAt:    now,
	}
	session := domain.Session{
		TokenHash:  "token-" + username,
		UserID:     user.ID,
		CreatedAt:  now,
		ExpiresAt:  now.Add(24 * time.Hour),
		LastSeenAt: now,
	}
	created, err := e.db.CreateUserWithSession(e.ctx, user, session)
	if err != nil {
		e.t.Fatalf("创建测试用户失败：%v", err)
	}
	if !created {
		e.t.Fatalf("测试用户名重复：%s", username)
	}
	return &user
}

// submit 推进 1 秒后提交，保证不同任务的 created_at 可比较（FIFO 确定性）。
func (e *taskEnv) submit(user *domain.User, name string, gpu int, duration *int) (*service.TaskView, error) {
	e.clk.Advance(time.Second)
	return e.svc.Submit(e.ctx, user, service.SubmitInput{
		Name:        name,
		GPUCount:    gpu,
		DurationSec: duration,
	})
}

func (e *taskEnv) mustSubmit(user *domain.User, name string, gpu int) *service.TaskView {
	e.t.Helper()

	view, err := e.submit(user, name, gpu, nil)
	if err != nil {
		e.t.Fatalf("提交任务 %q 失败：%v", name, err)
	}
	return view
}

func (e *taskEnv) seedTask(owner *domain.User, name string, gpu int, status domain.TaskStatus) domain.Task {
	e.t.Helper()

	now := e.clk.Now()
	task := domain.Task{
		ID:        uuid.NewString(),
		OwnerID:   owner.ID,
		Name:      name,
		GPUCount:  gpu,
		Status:    status,
		CreatedAt: now,
	}
	switch status {
	case domain.TaskRunning:
		node := "node-a"
		started := now
		task.NodeName = &node
		task.StartedAt = &started
	case domain.TaskCompleted, domain.TaskCanceled:
		finished := now
		task.FinishedAt = &finished
	}
	e.insertTask(owner, task)
	return task
}

func (e *taskEnv) seedRunningTask(owner *domain.User, name string, gpu int, node string, startedAt time.Time, durationSec *int) domain.Task {
	e.t.Helper()

	task := domain.Task{
		ID:          uuid.NewString(),
		OwnerID:     owner.ID,
		Name:        name,
		GPUCount:    gpu,
		Status:      domain.TaskRunning,
		NodeName:    &node,
		DurationSec: durationSec,
		CreatedAt:   e.clk.Now(),
		StartedAt:   &startedAt,
	}
	e.insertTask(owner, task)
	return task
}

func (e *taskEnv) insertTask(owner *domain.User, task domain.Task) {
	e.t.Helper()

	actorID := owner.ID
	event := domain.TaskEvent{
		TaskID:    task.ID,
		ActorID:   &actorID,
		Type:      "SUBMITTED",
		Detail:    "seed",
		CreatedAt: e.clk.Now(),
	}
	if err := e.db.CreateTask(e.ctx, task, event); err != nil {
		e.t.Fatalf("写入测试任务失败：%v", err)
	}
}

func (e *taskEnv) countEvents(taskID, eventType string) int {
	e.t.Helper()

	events, err := e.db.ListEvents(e.ctx, taskID)
	if err != nil {
		e.t.Fatalf("查询任务事件失败：%v", err)
	}
	count := 0
	for _, item := range events {
		if item.Event.Type == eventType {
			count++
		}
	}
	return count
}

func requireDomainCode(t *testing.T, err error, code string) {
	t.Helper()

	var domainErr *domain.Error
	if !errors.As(err, &domainErr) {
		t.Fatalf("期望 *domain.Error（code=%s），实际为：%v", code, err)
	}
	if domainErr.Code != code {
		t.Fatalf("错误码不匹配：got=%s, want=%s（message=%s）", domainErr.Code, code, domainErr.Message)
	}
}

func requireTaskStatus(t *testing.T, view *service.TaskView, want domain.TaskStatus) {
	t.Helper()

	if view.Task.Status != want {
		t.Fatalf("任务状态不匹配：got=%s, want=%s", view.Task.Status, want)
	}
}

func requireNode(t *testing.T, view *service.TaskView, want string) {
	t.Helper()

	if view.Task.NodeName == nil || *view.Task.NodeName != want {
		t.Fatalf("任务节点不匹配：got=%v, want=%s", view.Task.NodeName, want)
	}
}

// TestRequirementScenario_1：提交 4-GPU 任务，成功分配到 node-a。
func TestRequirementScenario_1(t *testing.T) {
	env := newTaskEnv(t)
	alice := env.newUser("alice", domain.RoleUser)

	view := env.mustSubmit(alice, "train-4gpu", 4)
	requireTaskStatus(t, view, domain.TaskRunning)
	requireNode(t, view, "node-a")
}

// TestRequirementScenario_2：再提交 2-GPU 任务，Best-Fit 分配到 node-b。
func TestRequirementScenario_2(t *testing.T) {
	env := newTaskEnv(t)
	alice := env.newUser("alice", domain.RoleUser)

	first := env.mustSubmit(alice, "train-4gpu", 4)
	second := env.mustSubmit(alice, "train-2gpu", 2)

	requireTaskStatus(t, first, domain.TaskRunning)
	requireNode(t, first, "node-a")
	requireTaskStatus(t, second, domain.TaskRunning)
	requireNode(t, second, "node-b")
}

// TestRequirementScenario_3：资源耗尽后再提交 1-GPU 任务，进入 QUEUED 等待。
func TestRequirementScenario_3(t *testing.T) {
	env := newTaskEnv(t)
	alice := env.newUser("alice", domain.RoleUser)

	env.mustSubmit(alice, "train-4gpu", 4)
	env.mustSubmit(alice, "train-2gpu", 2)
	waiting := env.mustSubmit(alice, "infer-1gpu", 1)

	requireTaskStatus(t, waiting, domain.TaskQueued)
	if waiting.Task.NodeName != nil {
		t.Fatalf("排队任务不应有节点：%v", *waiting.Task.NodeName)
	}
}

// TestRequirementScenario_4：第一个任务完成后释放资源，排队任务自动被调度。
func TestRequirementScenario_4(t *testing.T) {
	env := newTaskEnv(t)
	alice := env.newUser("alice", domain.RoleUser)

	first := env.mustSubmit(alice, "train-4gpu", 4)
	env.mustSubmit(alice, "train-2gpu", 2)
	waiting := env.mustSubmit(alice, "infer-1gpu", 1)
	requireTaskStatus(t, waiting, domain.TaskQueued)

	env.clk.Advance(time.Second)
	completed, err := env.svc.Complete(env.ctx, alice, first.Task.ID)
	if err != nil {
		t.Fatalf("完成任务失败：%v", err)
	}
	requireTaskStatus(t, completed, domain.TaskCompleted)

	latest, err := env.svc.Get(env.ctx, alice, waiting.Task.ID)
	if err != nil {
		t.Fatalf("查询排队任务失败：%v", err)
	}
	requireTaskStatus(t, latest, domain.TaskRunning)
	requireNode(t, latest, "node-a")
}

// TestRequirementScenario_5：重复完成/取消不重复释放资源，事件只写一次。
func TestRequirementScenario_5(t *testing.T) {
	t.Run("重复完成", func(t *testing.T) {
		env := newTaskEnv(t)
		alice := env.newUser("alice", domain.RoleUser)
		task := env.mustSubmit(alice, "train-4gpu", 4)

		env.clk.Advance(time.Second)
		if _, err := env.svc.Complete(env.ctx, alice, task.Task.ID); err != nil {
			t.Fatalf("首次完成失败：%v", err)
		}
		again, err := env.svc.Complete(env.ctx, alice, task.Task.ID)
		if err != nil {
			t.Fatalf("重复完成应幂等，实际报错：%v", err)
		}
		requireTaskStatus(t, again, domain.TaskCompleted)
		if got := env.countEvents(task.Task.ID, "COMPLETED"); got != 1 {
			t.Fatalf("COMPLETED 事件应恰好 1 条，实际 %d", got)
		}
		cluster, err := env.svc.Cluster(env.ctx)
		if err != nil {
			t.Fatalf("查询集群汇总失败：%v", err)
		}
		if cluster.UsedGPUs != 0 {
			t.Fatalf("重复完成后 GPU 占用应归零，实际 %d", cluster.UsedGPUs)
		}
	})

	t.Run("重复取消排队任务", func(t *testing.T) {
		env := newTaskEnv(t)
		alice := env.newUser("alice", domain.RoleUser)
		env.mustSubmit(alice, "train-4gpu", 4)
		env.mustSubmit(alice, "train-2gpu", 2)
		waiting := env.mustSubmit(alice, "infer-1gpu", 1)

		first, err := env.svc.Cancel(env.ctx, alice, waiting.Task.ID)
		if err != nil {
			t.Fatalf("首次取消失败：%v", err)
		}
		requireTaskStatus(t, first, domain.TaskCanceled)
		again, err := env.svc.Cancel(env.ctx, alice, waiting.Task.ID)
		if err != nil {
			t.Fatalf("重复取消应幂等，实际报错：%v", err)
		}
		requireTaskStatus(t, again, domain.TaskCanceled)
		if got := env.countEvents(waiting.Task.ID, "CANCELED"); got != 1 {
			t.Fatalf("CANCELED 事件应恰好 1 条，实际 %d", got)
		}
	})

	t.Run("重复取消运行中任务", func(t *testing.T) {
		env := newTaskEnv(t)
		alice := env.newUser("alice", domain.RoleUser)
		task := env.mustSubmit(alice, "train-4gpu", 4)

		env.clk.Advance(time.Second)
		if _, err := env.svc.Cancel(env.ctx, alice, task.Task.ID); err != nil {
			t.Fatalf("首次取消失败：%v", err)
		}
		again, err := env.svc.Cancel(env.ctx, alice, task.Task.ID)
		if err != nil {
			t.Fatalf("重复取消应幂等，实际报错：%v", err)
		}
		requireTaskStatus(t, again, domain.TaskCanceled)
		if got := env.countEvents(task.Task.ID, "CANCELED"); got != 1 {
			t.Fatalf("CANCELED 事件应恰好 1 条，实际 %d", got)
		}
		cluster, err := env.svc.Cluster(env.ctx)
		if err != nil {
			t.Fatalf("查询集群汇总失败：%v", err)
		}
		if cluster.UsedGPUs != 0 {
			t.Fatalf("取消后 GPU 占用应归零，实际 %d", cluster.UsedGPUs)
		}
	})
}

// TestRequirementScenario_6：非法 GPU、非法名称与不存在任务的合理处理。
func TestRequirementScenario_6(t *testing.T) {
	env := newTaskEnv(t)
	alice := env.newUser("alice", domain.RoleUser)

	if _, err := env.submit(alice, "too-large", 5, nil); err == nil {
		t.Fatal("5 卡请求应失败")
	} else {
		requireDomainCode(t, err, "INVALID_GPU_COUNT")
	}

	if _, err := env.submit(alice, "   ", 1, nil); err == nil {
		t.Fatal("空名称应失败")
	} else {
		requireDomainCode(t, err, "INVALID_NAME")
	}

	zero := 0
	if _, err := env.submit(alice, "bad-duration", 1, &zero); err == nil {
		t.Fatal("duration_sec=0 应失败")
	} else {
		requireDomainCode(t, err, "INVALID_DURATION")
	}

	tooLong := 86401
	if _, err := env.submit(alice, "bad-duration", 1, &tooLong); err == nil {
		t.Fatal("duration_sec=86401 应失败")
	} else {
		requireDomainCode(t, err, "INVALID_DURATION")
	}

	if _, err := env.svc.Get(env.ctx, alice, "missing"); err == nil {
		t.Fatal("不存在的任务应返回 404 语义")
	} else {
		requireDomainCode(t, err, "TASK_NOT_FOUND")
	}
	if _, err := env.svc.Complete(env.ctx, alice, "missing"); err == nil {
		t.Fatal("完成不存在的任务应失败")
	} else {
		requireDomainCode(t, err, "TASK_NOT_FOUND")
	}
	if _, err := env.svc.Cancel(env.ctx, alice, "missing"); err == nil {
		t.Fatal("取消不存在的任务应失败")
	} else {
		requireDomainCode(t, err, "TASK_NOT_FOUND")
	}
}

// TestCompleteSystem 验证 executor 注入的 CompleteFunc 能完成到期任务并重新调度。
func TestCompleteSystem(t *testing.T) {
	env := newTaskEnv(t)
	alice := env.newUser("alice", domain.RoleUser)

	duration := 10
	startedAt := env.clk.Now().Add(-11 * time.Second)
	running := env.seedRunningTask(alice, "due-job", 4, "node-a", startedAt, &duration)
	waiting := env.seedTask(alice, "waiting-job", 1, domain.TaskQueued)

	exec := executor.New(env.db, env.svc.CompleteSystem, env.clk)
	if err := exec.Tick(env.ctx); err != nil {
		t.Fatalf("执行器 Tick 失败：%v", err)
	}

	completed, err := env.svc.Get(env.ctx, alice, running.ID)
	if err != nil {
		t.Fatalf("查询到期任务失败：%v", err)
	}
	requireTaskStatus(t, completed, domain.TaskCompleted)
	if got := env.countEvents(running.ID, "COMPLETED"); got != 1 {
		t.Fatalf("COMPLETED 事件应恰好 1 条，实际 %d", got)
	}

	events, err := env.db.ListEvents(env.ctx, running.ID)
	if err != nil {
		t.Fatalf("查询事件失败：%v", err)
	}
	for _, item := range events {
		if item.Event.Type != "COMPLETED" {
			continue
		}
		if item.Event.ActorID != nil {
			t.Fatalf("系统完成事件 actor_id 应为 nil，实际 %v", *item.Event.ActorID)
		}
		if !strings.Contains(item.Event.Detail, "system") {
			t.Fatalf("系统完成事件 detail 应包含 system，实际 %q", item.Event.Detail)
		}
	}

	scheduled, err := env.svc.Get(env.ctx, alice, waiting.ID)
	if err != nil {
		t.Fatalf("查询排队任务失败：%v", err)
	}
	requireTaskStatus(t, scheduled, domain.TaskRunning)
	requireNode(t, scheduled, "node-b")

	// 重复 Tick 不应产生第二条 COMPLETED 事件。
	if err := exec.Tick(env.ctx); err != nil {
		t.Fatalf("重复 Tick 失败：%v", err)
	}
	if got := env.countEvents(running.ID, "COMPLETED"); got != 1 {
		t.Fatalf("重复 Tick 后 COMPLETED 事件仍应只有 1 条，实际 %d", got)
	}
}
