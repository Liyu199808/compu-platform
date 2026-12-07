package service_test

import (
	"testing"
	"time"

	"github.com/Liyu199808/compu-platform/internal/service"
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
