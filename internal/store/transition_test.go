package store_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/Liyu199808/compu-platform/internal/domain"
	"github.com/Liyu199808/compu-platform/internal/store"
)

var transitionBaseTime = time.Date(2026, 12, 7, 9, 0, 0, 0, time.UTC)

func seedTransitionUser(t *testing.T, db *store.DB) domain.User {
	t.Helper()

	ctx := context.Background()
	if err := db.UpsertNodes(ctx, []domain.Node{{Name: "node-a", TotalGPUs: 4}}); err != nil {
		t.Fatalf("写入测试节点失败：%v", err)
	}
	user := domain.User{
		ID:           "transition-user",
		Username:     "transition-alice",
		PasswordHash: "test-hash",
		Role:         domain.RoleUser,
		CreatedAt:    transitionBaseTime,
	}
	session := domain.Session{
		TokenHash:  "transition-token",
		UserID:     user.ID,
		CreatedAt:  transitionBaseTime,
		ExpiresAt:  transitionBaseTime.Add(time.Hour),
		LastSeenAt: transitionBaseTime,
	}
	created, err := db.CreateUserWithSession(ctx, user, session)
	if err != nil {
		t.Fatalf("创建测试用户失败：%v", err)
	}
	if !created {
		t.Fatal("创建测试用户应返回 created=true")
	}
	return user
}

func seedTransitionTask(t *testing.T, db *store.DB, ownerID, id string, status domain.TaskStatus, failReason *string) {
	t.Helper()

	ctx := context.Background()
	task := domain.Task{
		ID:         id,
		OwnerID:    ownerID,
		Name:       "job-" + id,
		GPUCount:   2,
		Status:     status,
		FailReason: failReason,
		CreatedAt:  transitionBaseTime,
	}
	if err := db.CreateTask(ctx, task, domain.TaskEvent{
		TaskID:    id,
		Type:      "SUBMITTED",
		Detail:    "seed",
		CreatedAt: transitionBaseTime,
	}); err != nil {
		t.Fatalf("写入测试任务失败：%v", err)
	}
}

// TestApplyTransitionWritesFailReason 验证失败回写把 fail_reason 与事件写入同一事务。
func TestApplyTransitionWritesFailReason(t *testing.T) {
	db := openTestDB(t)
	ctx := context.Background()
	owner := seedTransitionUser(t, db)
	const taskID = "task-write-reason"
	seedTransitionTask(t, db, owner.ID, taskID, domain.TaskQueued, nil)

	node := "node-a"
	started := transitionBaseTime.Add(time.Second)
	applied, err := db.ApplyTransition(ctx, domain.Transition{
		TaskID:    taskID,
		From:      domain.TaskQueued,
		To:        domain.TaskRunning,
		NodeName:  &node,
		StartedAt: &started,
		Event: domain.TaskEvent{
			Type: "SCHEDULED", Detail: "scheduled", CreatedAt: started,
		},
	})
	if err != nil {
		t.Fatalf("调度转移失败：%v", err)
	}
	if !applied {
		t.Fatal("调度转移应生效")
	}

	reason := "OOMKilled"
	finished := transitionBaseTime.Add(2 * time.Second)
	applied, err = db.ApplyTransition(ctx, domain.Transition{
		TaskID:     taskID,
		From:       domain.TaskRunning,
		To:         domain.TaskCompleted,
		FinishedAt: &finished,
		FailReason: &reason,
		Event: domain.TaskEvent{
			Type: "COMPLETED", Detail: "system 失败：OOMKilled", CreatedAt: finished,
		},
	})
	if err != nil {
		t.Fatalf("失败回写转移失败：%v", err)
	}
	if !applied {
		t.Fatal("失败回写转移应生效")
	}

	got, err := db.GetTask(ctx, taskID)
	if err != nil {
		t.Fatalf("查询任务失败：%v", err)
	}
	if got.Task.Status != domain.TaskCompleted {
		t.Fatalf("任务状态不匹配：got=%s, want=%s", got.Task.Status, domain.TaskCompleted)
	}
	if got.Task.FailReason == nil || *got.Task.FailReason != reason {
		t.Fatalf("fail_reason 不匹配：got=%v, want=%s", got.Task.FailReason, reason)
	}

	events, err := db.ListEvents(ctx, taskID)
	if err != nil {
		t.Fatalf("查询任务事件失败：%v", err)
	}
	var completed int
	for _, item := range events {
		if item.Event.Type != "COMPLETED" {
			continue
		}
		completed++
		if item.Event.ActorID != nil {
			t.Fatalf("系统失败事件 actor_id 应为 nil，实际 %v", *item.Event.ActorID)
		}
		if !strings.Contains(item.Event.Detail, reason) {
			t.Fatalf("失败事件 detail 应包含原因 %q，实际 %q", reason, item.Event.Detail)
		}
	}
	if completed != 1 {
		t.Fatalf("COMPLETED 事件应恰好 1 条，实际 %d", completed)
	}
}

// TestApplyTransitionKeepsFailReasonWhenNotProvided 验证 nil 不改写已有 fail_reason，
// 且 CAS 失败时既不写原因也不写事件。
func TestApplyTransitionKeepsFailReasonWhenNotProvided(t *testing.T) {
	db := openTestDB(t)
	ctx := context.Background()
	owner := seedTransitionUser(t, db)
	const taskID = "task-keep-reason"
	preset := "preset"
	seedTransitionTask(t, db, owner.ID, taskID, domain.TaskQueued, &preset)

	node := "node-a"
	started := transitionBaseTime.Add(time.Second)
	applied, err := db.ApplyTransition(ctx, domain.Transition{
		TaskID:    taskID,
		From:      domain.TaskQueued,
		To:        domain.TaskRunning,
		NodeName:  &node,
		StartedAt: &started,
		Event: domain.TaskEvent{
			Type: "SCHEDULED", Detail: "scheduled", CreatedAt: started,
		},
	})
	if err != nil {
		t.Fatalf("调度转移失败：%v", err)
	}
	if !applied {
		t.Fatal("调度转移应生效")
	}

	got, err := db.GetTask(ctx, taskID)
	if err != nil {
		t.Fatalf("查询任务失败：%v", err)
	}
	if got.Task.FailReason == nil || *got.Task.FailReason != preset {
		t.Fatalf("nil FailReason 不应清空原值：got=%v, want=%s", got.Task.FailReason, preset)
	}

	other := "Other"
	finished := transitionBaseTime.Add(2 * time.Second)
	applied, err = db.ApplyTransition(ctx, domain.Transition{
		TaskID:     taskID,
		From:       domain.TaskQueued, // 当前已是 RUNNING，CAS 必然失败
		To:         domain.TaskCompleted,
		FinishedAt: &finished,
		FailReason: &other,
		Event: domain.TaskEvent{
			Type: "COMPLETED", Detail: "should not be written", CreatedAt: finished,
		},
	})
	if err != nil {
		t.Fatalf("CAS 失败转移返回错误：%v", err)
	}
	if applied {
		t.Fatal("错误 From 的转移不应生效")
	}

	got, err = db.GetTask(ctx, taskID)
	if err != nil {
		t.Fatalf("查询任务失败：%v", err)
	}
	if got.Task.Status != domain.TaskRunning {
		t.Fatalf("CAS 失败不应改变状态：got=%s", got.Task.Status)
	}
	if got.Task.FailReason == nil || *got.Task.FailReason != preset {
		t.Fatalf("CAS 失败不应改写 fail_reason：got=%v, want=%s", got.Task.FailReason, preset)
	}

	events, err := db.ListEvents(ctx, taskID)
	if err != nil {
		t.Fatalf("查询任务事件失败：%v", err)
	}
	if len(events) != 2 {
		t.Fatalf("事件数不匹配（SUBMITTED + SCHEDULED）：got=%d, want=2", len(events))
	}
}
