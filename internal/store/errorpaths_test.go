package store_test

import (
	"context"
	"testing"
	"time"

	"github.com/Liyu199808/compu-platform/internal/domain"
	"github.com/Liyu199808/compu-platform/internal/store"
	"github.com/Liyu199808/compu-platform/internal/testutil"
)

// TestStoreMethodsOnClosedDB 覆盖各查询/写入方法的数据库错误分支。
func TestStoreMethodsOnClosedDB(t *testing.T) {
	db := testutil.NewTestStore(t)
	if err := db.Close(); err != nil {
		t.Fatalf("关闭数据库失败：%v", err)
	}

	ctx := context.Background()
	now := time.Now().UTC()
	task := domain.Task{
		ID: "t1", OwnerID: "u1", Name: "job", GPUCount: 1,
		Status: domain.TaskQueued, CreatedAt: now,
	}
	event := domain.TaskEvent{TaskID: task.ID, Type: "SUBMITTED", CreatedAt: now}
	transition := domain.Transition{TaskID: task.ID, From: domain.TaskQueued, To: domain.TaskRunning}
	session := domain.Session{
		TokenHash: "h1", UserID: "u1", CreatedAt: now,
		ExpiresAt: now.Add(time.Hour), LastSeenAt: now,
	}
	user := domain.User{
		ID: "u1", Username: "alice", PasswordHash: "h", Role: domain.RoleUser, CreatedAt: now,
	}

	cases := []struct {
		name string
		call func() error
	}{
		{"Ping", func() error { return db.Ping(ctx) }},
		{"CreateTask", func() error { return db.CreateTask(ctx, task, event) }},
		{"CreateTaskIdempotent", func() error {
			_, err := db.CreateTaskIdempotent(ctx, task, event, "key", "hash")
			return err
		}},
		{"GetTask", func() error { _, err := db.GetTask(ctx, task.ID); return err }},
		{"ListTasksByOwner", func() error {
			_, err := db.ListTasksByOwner(ctx, user.ID, nil)
			return err
		}},
		{"ListAllTasks", func() error { _, err := db.ListAllTasks(ctx, nil); return err }},
		{"ListTasksSnapshot", func() error {
			_, err := db.ListTasksSnapshot(ctx, nil, 10)
			return err
		}},
		{"ListTasksPage", func() error {
			_, _, err := db.ListTasksPage(ctx, store.TaskPageQuery{})
			return err
		}},
		{"TaskStatusCounts", func() error { _, err := db.TaskStatusCounts(ctx, nil); return err }},
		{"ListQueued", func() error { _, err := db.ListQueued(ctx); return err }},
		{"FreeGPUsByNode", func() error { _, err := db.FreeGPUsByNode(ctx); return err }},
		{"NodeTotalGPUs", func() error { _, err := db.NodeTotalGPUs(ctx); return err }},
		{"ListDueTasks", func() error { _, err := db.ListDueTasks(ctx, now); return err }},
		{"ListEvents", func() error { _, err := db.ListEvents(ctx, task.ID); return err }},
		{"ListNodeUsage", func() error { _, err := db.ListNodeUsage(ctx); return err }},
		{"ListRunningTaskNamesByNode", func() error {
			_, err := db.ListRunningTaskNamesByNode(ctx)
			return err
		}},
		{"ClusterStats", func() error { _, err := db.ClusterStats(ctx); return err }},
		{"MaxNodeGPUs", func() error { _, err := db.MaxNodeGPUs(ctx); return err }},
		{"ApplyTransition", func() error { _, err := db.ApplyTransition(ctx, transition); return err }},
		{"DeleteExpiredSessions", func() error { _, err := db.DeleteExpiredSessions(ctx, now); return err }},
		{"SessionByTokenHash", func() error { _, err := db.SessionByTokenHash(ctx, "h1"); return err }},
		{"DeleteSession", func() error { return db.DeleteSession(ctx, "h1") }},
		{"CreateSession", func() error { return db.CreateSession(ctx, session) }},
		{"CreateUserWithSession", func() error {
			_, err := db.CreateUserWithSession(ctx, user, session)
			return err
		}},
		{"UserByUsername", func() error { _, err := db.UserByUsername(ctx, user.Username); return err }},
		{"UserByID", func() error { _, err := db.UserByID(ctx, user.ID); return err }},
		{"ListUsers", func() error { _, err := db.ListUsers(ctx); return err }},
		{"UpdateUserProfile", func() error {
			_, err := db.UpdateUserProfile(ctx, user.ID, nil, false)
			return err
		}},
		{"UpsertNodes", func() error {
			return db.UpsertNodes(ctx, []domain.Node{{Name: "node-a", TotalGPUs: 1}})
		}},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if err := tc.call(); err == nil {
				t.Fatalf("%s 在关闭数据库后应返回错误", tc.name)
			}
		})
	}
}
