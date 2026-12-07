package main

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/Liyu199808/compu-platform/internal/clock"
	"github.com/Liyu199808/compu-platform/internal/domain"
	"github.com/Liyu199808/compu-platform/internal/store"
)

// TestTaskRuntimeSchedulesQueuedAndCompletesDueOnStart 防回归：
// 启动时必须对 QUEUED 调度一次，并启动 executor 补完成停机期间到期的任务。
func TestTaskRuntimeSchedulesQueuedAndCompletesDueOnStart(t *testing.T) {
	ctx := context.Background()
	base := time.Date(2026, 12, 7, 9, 0, 0, 0, time.UTC)

	db, err := store.Open(filepath.Join(t.TempDir(), "runtime.db"))
	if err != nil {
		t.Fatalf("打开测试数据库失败：%v", err)
	}
	t.Cleanup(func() {
		if err := db.Close(); err != nil {
			t.Errorf("关闭测试数据库失败：%v", err)
		}
	})

	if err := db.UpsertNodes(ctx, []domain.Node{
		{Name: "node-a", TotalGPUs: 4},
		{Name: "node-b", TotalGPUs: 2},
	}); err != nil {
		t.Fatalf("写入测试节点失败：%v", err)
	}

	user := domain.User{
		ID:           "runtime-user",
		Username:     "runtime_alice",
		PasswordHash: "test-hash",
		Role:         domain.RoleUser,
		CreatedAt:    base,
	}
	created, err := db.CreateUserWithSession(ctx, user, domain.Session{
		TokenHash:  "unused-session-hash",
		UserID:     user.ID,
		CreatedAt:  base,
		ExpiresAt:  base.Add(time.Hour),
		LastSeenAt: base,
	})
	if err != nil {
		t.Fatalf("创建测试用户失败：%v", err)
	}
	if !created {
		t.Fatal("创建测试用户应返回 created=true")
	}

	submitted := func(taskID string) domain.TaskEvent {
		return domain.TaskEvent{
			TaskID: taskID, ActorID: &user.ID, Type: "SUBMITTED", Detail: "seed", CreatedAt: base,
		}
	}

	queued := domain.Task{
		ID: "queued-on-start", OwnerID: user.ID, Name: "queued", GPUCount: 1,
		Status: domain.TaskQueued, CreatedAt: base,
	}
	if err := db.CreateTask(ctx, queued, submitted(queued.ID)); err != nil {
		t.Fatalf("写入 QUEUED 任务失败：%v", err)
	}

	duration := 1
	due := domain.Task{
		ID: "due-on-start", OwnerID: user.ID, Name: "due", GPUCount: 1,
		Status: domain.TaskQueued, DurationSec: &duration, CreatedAt: base,
	}
	if err := db.CreateTask(ctx, due, submitted(due.ID)); err != nil {
		t.Fatalf("写入到期任务失败：%v", err)
	}
	dueNode := "node-b"
	dueStarted := base.Add(-time.Hour)
	applied, err := db.ApplyTransition(ctx, domain.Transition{
		TaskID: due.ID, From: domain.TaskQueued, To: domain.TaskRunning,
		NodeName: &dueNode, StartedAt: &dueStarted,
		Event: domain.TaskEvent{
			TaskID: due.ID, Type: "SCHEDULED", Detail: "seed", CreatedAt: dueStarted,
		},
	})
	if err != nil {
		t.Fatalf("写入到期 RUNNING 任务失败：%v", err)
	}
	if !applied {
		t.Fatal("到期任务的状态转移应生效")
	}

	clk := clock.NewFakeClock(base)
	runtime, err := newTaskRuntime(db, clk)
	if err != nil {
		t.Fatalf("构造运行时失败：%v", err)
	}
	defer runtime.stop()

	// 启动 RunOnce 在 newTaskRuntime 返回前同步完成。
	queuedLoaded, err := db.GetTask(ctx, queued.ID)
	if err != nil {
		t.Fatalf("读取 QUEUED 任务失败：%v", err)
	}
	if queuedLoaded.Task.Status != domain.TaskRunning {
		t.Fatalf("启动后 QUEUED 应被调度为 RUNNING：got=%s", queuedLoaded.Task.Status)
	}

	// executor.Run 的首轮 Tick 异步补完成到期任务。
	deadline := time.Now().Add(3 * time.Second)
	for {
		dueLoaded, err := db.GetTask(ctx, due.ID)
		if err != nil {
			t.Fatalf("读取到期任务失败：%v", err)
		}
		if dueLoaded.Task.Status == domain.TaskCompleted {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("到期任务未被 executor 补完成：status=%s", dueLoaded.Task.Status)
		}
		time.Sleep(20 * time.Millisecond)
	}

	events, err := db.ListEvents(ctx, due.ID)
	if err != nil {
		t.Fatalf("读取到期任务事件失败：%v", err)
	}
	completedEvents := 0
	for _, item := range events {
		if item.Event.Type == "COMPLETED" {
			completedEvents++
		}
	}
	if completedEvents != 1 {
		t.Fatalf("COMPLETED 事件数不匹配：got=%d, want=1", completedEvents)
	}
}
