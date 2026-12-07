package service_test

import (
	"strings"
	"testing"

	"github.com/Liyu199808/compu-platform/internal/domain"
)

func TestFailSystemWritesReasonAndReschedules(t *testing.T) {
	env := newTaskEnv(t)
	alice := env.newUser("alice", domain.RoleUser)

	running := env.seedRunningTask(alice, "failed-job", 4, "node-a", env.clk.Now(), nil)
	waiting := env.seedTask(alice, "waiting-job", 1, domain.TaskQueued)

	if err := env.svc.FailSystem(env.ctx, running.ID, "OOMKilled"); err != nil {
		t.Fatalf("FailSystem 失败：%v", err)
	}

	view, err := env.svc.Get(env.ctx, alice, running.ID)
	if err != nil {
		t.Fatalf("查询失败任务失败：%v", err)
	}
	requireTaskStatus(t, view, domain.TaskCompleted)
	if view.Task.FailReason == nil || *view.Task.FailReason != "OOMKilled" {
		t.Fatalf("fail_reason 不匹配：got=%v, want=OOMKilled", view.Task.FailReason)
	}
	if view.Task.FinishedAt == nil {
		t.Fatal("失败任务应有 finished_at")
	}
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
			t.Fatalf("系统失败事件 actor_id 应为 nil，实际 %v", *item.Event.ActorID)
		}
		if !strings.Contains(item.Event.Detail, "system") || !strings.Contains(item.Event.Detail, "OOMKilled") {
			t.Fatalf("失败事件 detail 应包含 system 与原因，实际 %q", item.Event.Detail)
		}
	}

	// 失败的 4 卡任务释放 node-a 后，排队的 1 卡任务应被重新调度。
	next, err := env.svc.Get(env.ctx, alice, waiting.ID)
	if err != nil {
		t.Fatalf("查询排队任务失败：%v", err)
	}
	requireTaskStatus(t, next, domain.TaskRunning)
}

func TestFailSystemIdempotent(t *testing.T) {
	env := newTaskEnv(t)
	alice := env.newUser("alice", domain.RoleUser)
	running := env.seedRunningTask(alice, "failed-job", 1, "node-a", env.clk.Now(), nil)

	if err := env.svc.FailSystem(env.ctx, running.ID, "OOMKilled"); err != nil {
		t.Fatalf("首次 FailSystem 失败：%v", err)
	}
	if err := env.svc.FailSystem(env.ctx, running.ID, "Other"); err != nil {
		t.Fatalf("重复 FailSystem 应幂等成功：%v", err)
	}

	view, err := env.svc.Get(env.ctx, alice, running.ID)
	if err != nil {
		t.Fatalf("查询失败任务失败：%v", err)
	}
	requireTaskStatus(t, view, domain.TaskCompleted)
	if view.Task.FailReason == nil || *view.Task.FailReason != "OOMKilled" {
		t.Fatalf("重复失败不应覆盖首次原因：got=%v, want=OOMKilled", view.Task.FailReason)
	}
	if got := env.countEvents(running.ID, "COMPLETED"); got != 1 {
		t.Fatalf("COMPLETED 事件应恰好 1 条，实际 %d", got)
	}
}

func TestFailSystemIgnoresNonRunning(t *testing.T) {
	env := newTaskEnv(t)
	alice := env.newUser("alice", domain.RoleUser)
	queued := env.seedTask(alice, "queued-job", 1, domain.TaskQueued)

	if err := env.svc.FailSystem(env.ctx, queued.ID, "OOMKilled"); err != nil {
		t.Fatalf("对 QUEUED 任务调用应幂等成功：%v", err)
	}

	view, err := env.svc.Get(env.ctx, alice, queued.ID)
	if err != nil {
		t.Fatalf("查询任务失败：%v", err)
	}
	requireTaskStatus(t, view, domain.TaskQueued)
	if view.Task.FailReason != nil {
		t.Fatalf("QUEUED 任务不应写入 fail_reason：got=%v", *view.Task.FailReason)
	}
	if got := env.countEvents(queued.ID, "COMPLETED"); got != 0 {
		t.Fatalf("QUEUED 任务不应产生 COMPLETED 事件，实际 %d", got)
	}
}

func TestFailSystemDefaultsEmptyReason(t *testing.T) {
	env := newTaskEnv(t)
	alice := env.newUser("alice", domain.RoleUser)
	running := env.seedRunningTask(alice, "failed-job", 1, "node-a", env.clk.Now(), nil)

	if err := env.svc.FailSystem(env.ctx, running.ID, "   "); err != nil {
		t.Fatalf("FailSystem 失败：%v", err)
	}

	view, err := env.svc.Get(env.ctx, alice, running.ID)
	if err != nil {
		t.Fatalf("查询失败任务失败：%v", err)
	}
	if view.Task.FailReason == nil || *view.Task.FailReason != "Unknown" {
		t.Fatalf("空原因应归一为 Unknown：got=%v", view.Task.FailReason)
	}
}

// TestCompleteSystemLeavesFailReasonNil 防止成功路径误写失败原因（COALESCE 保留 NULL）。
func TestCompleteSystemLeavesFailReasonNil(t *testing.T) {
	env := newTaskEnv(t)
	alice := env.newUser("alice", domain.RoleUser)
	running := env.seedRunningTask(alice, "done-job", 1, "node-a", env.clk.Now(), nil)

	if err := env.svc.CompleteSystem(env.ctx, running.ID); err != nil {
		t.Fatalf("CompleteSystem 失败：%v", err)
	}

	view, err := env.svc.Get(env.ctx, alice, running.ID)
	if err != nil {
		t.Fatalf("查询任务失败：%v", err)
	}
	requireTaskStatus(t, view, domain.TaskCompleted)
	if view.Task.FailReason != nil {
		t.Fatalf("成功完成不应写 fail_reason：got=%v", *view.Task.FailReason)
	}
}

// TestNotifyHookPassesFailReasonToNotifier 验证通知钩子把 fail_reason 带给通知器，
// 邮件/站内通知才能区分成功与失败。
func TestNotifyHookPassesFailReasonToNotifier(t *testing.T) {
	rec := &recordingNotifier{}
	env := newNotifyEnv(t, notifyEnvOptions{notifier: rec})
	user := env.newUser("bob")

	view := env.submit(user, "fail-job", 1)
	if view.Task.Status != domain.TaskRunning {
		t.Fatalf("任务应已调度为 RUNNING：got=%s", view.Task.Status)
	}

	if err := env.svc.FailSystem(env.ctx, view.Task.ID, "OOMKilled"); err != nil {
		t.Fatalf("FailSystem 失败：%v", err)
	}

	if got := rec.count(); got != 1 {
		t.Fatalf("失败通知次数不符：got=%d want=1", got)
	}
	notified := rec.calls[0]
	if notified.Status != domain.TaskCompleted {
		t.Fatalf("通知任务状态不匹配：got=%s", notified.Status)
	}
	if notified.FailReason == nil || *notified.FailReason != "OOMKilled" {
		t.Fatalf("通知应携带 fail_reason：got=%v", notified.FailReason)
	}
}
