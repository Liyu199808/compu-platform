package store_test

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/Liyu199808/compu-platform/internal/domain"
	"github.com/Liyu199808/compu-platform/internal/store"

	"github.com/google/uuid"
)

func idempotentTestUser(t *testing.T, db *store.DB, username string) domain.User {
	t.Helper()

	now := time.Now().UTC().Truncate(time.Second)
	user := domain.User{
		ID:           uuid.NewString(),
		Username:     username,
		PasswordHash: "not-a-real-hash",
		Role:         domain.RoleUser,
		CreatedAt:    now,
	}
	sess := domain.Session{
		TokenHash:  uuid.NewString(),
		UserID:     user.ID,
		CreatedAt:  now,
		ExpiresAt:  now.Add(time.Hour),
		LastSeenAt: now,
	}
	created, err := db.CreateUserWithSession(context.Background(), user, sess)
	if err != nil || !created {
		t.Fatalf("创建测试用户失败：created=%v err=%v", created, err)
	}
	return user
}

func idempotentTestTask(user domain.User, name string) (domain.Task, domain.TaskEvent) {
	now := time.Now().UTC().Truncate(time.Second)
	task := domain.Task{
		ID:        uuid.NewString(),
		OwnerID:   user.ID,
		Name:      name,
		GPUCount:  1,
		Status:    domain.TaskQueued,
		CreatedAt: now,
	}
	event := domain.TaskEvent{
		TaskID:    task.ID,
		Type:      "SUBMITTED",
		Detail:    "提交任务",
		CreatedAt: now,
	}
	return task, event
}

func countRows(t *testing.T, db *store.DB, query string, args ...any) int {
	t.Helper()
	var count int
	if err := db.SQLDB().QueryRow(query, args...).Scan(&count); err != nil {
		t.Fatalf("查询计数失败：%v", err)
	}
	return count
}

func TestCreateTaskIdempotentReplaysSameKey(t *testing.T) {
	ctx := context.Background()
	db := openTestDB(t)
	user := idempotentTestUser(t, db, "idem_user")

	first, firstEvent := idempotentTestTask(user, "train")
	res, err := db.CreateTaskIdempotent(ctx, first, firstEvent, "key-1", "hash-a")
	if err != nil {
		t.Fatalf("首次创建失败：%v", err)
	}
	if res.Replayed || res.TaskID != first.ID {
		t.Fatalf("首次创建结果异常：%+v", res)
	}

	second, secondEvent := idempotentTestTask(user, "train")
	res, err = db.CreateTaskIdempotent(ctx, second, secondEvent, "key-1", "hash-a")
	if err != nil {
		t.Fatalf("重放失败：%v", err)
	}
	if !res.Replayed || res.TaskID != first.ID {
		t.Fatalf("重放应返回原任务：%+v", res)
	}
	if got := countRows(t, db, `SELECT COUNT(*) FROM tasks`); got != 1 {
		t.Fatalf("任务数 = %d，期望 1", got)
	}
	if got := countRows(t, db, `SELECT COUNT(*) FROM idempotency_keys`); got != 1 {
		t.Fatalf("幂等键数 = %d，期望 1", got)
	}
}

func TestCreateTaskIdempotentRejectsDifferentHash(t *testing.T) {
	ctx := context.Background()
	db := openTestDB(t)
	user := idempotentTestUser(t, db, "idem_user")

	task, event := idempotentTestTask(user, "train")
	if _, err := db.CreateTaskIdempotent(ctx, task, event, "key-1", "hash-a"); err != nil {
		t.Fatalf("首次创建失败：%v", err)
	}

	other, otherEvent := idempotentTestTask(user, "train")
	_, err := db.CreateTaskIdempotent(ctx, other, otherEvent, "key-1", "hash-b")
	if !errors.Is(err, domain.ErrIdempotencyKeyReused) {
		t.Fatalf("期望 ErrIdempotencyKeyReused，实际 %v", err)
	}
	if got := countRows(t, db, `SELECT COUNT(*) FROM tasks`); got != 1 {
		t.Fatalf("冲突后任务数 = %d，期望 1", got)
	}
}

func TestCreateTaskIdempotentAllowsSameNameDifferentKey(t *testing.T) {
	ctx := context.Background()
	db := openTestDB(t)
	user := idempotentTestUser(t, db, "idem_user")

	first, firstEvent := idempotentTestTask(user, "train")
	if _, err := db.CreateTaskIdempotent(ctx, first, firstEvent, "key-1", "hash-a"); err != nil {
		t.Fatalf("首次创建失败：%v", err)
	}
	second, secondEvent := idempotentTestTask(user, "train")
	res, err := db.CreateTaskIdempotent(ctx, second, secondEvent, "key-2", "hash-a")
	if err != nil {
		t.Fatalf("不同 key 创建失败：%v", err)
	}
	if res.Replayed || res.TaskID != second.ID {
		t.Fatalf("不同 key 应创建新任务：%+v", res)
	}
	if got := countRows(t, db, `SELECT COUNT(*) FROM tasks`); got != 2 {
		t.Fatalf("任务数 = %d，期望 2（同名允许并存）", got)
	}
}

func TestCreateTaskIdempotentConcurrentSameKey(t *testing.T) {
	ctx := context.Background()
	db := openTestDB(t)
	user := idempotentTestUser(t, db, "idem_user")

	const workers = 8
	results := make([]store.IdempotentCreateResult, workers)
	errs := make([]error, workers)
	var wg sync.WaitGroup
	start := make(chan struct{})
	for i := range workers {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			task, event := idempotentTestTask(user, "train")
			<-start
			results[i], errs[i] = db.CreateTaskIdempotent(ctx, task, event, "same-key", "hash-a")
		}(i)
	}
	close(start)
	wg.Wait()

	for i, err := range errs {
		if err != nil {
			t.Fatalf("worker %d 失败：%v", i, err)
		}
	}
	taskID := results[0].TaskID
	for i, res := range results {
		if res.TaskID != taskID {
			t.Fatalf("worker %d 返回了不同任务：%+v", i, res)
		}
	}
	created := 0
	for _, res := range results {
		if !res.Replayed {
			created++
		}
	}
	if created != 1 {
		t.Fatalf("并发同一 key 创建次数 = %d，期望 1", created)
	}
	if got := countRows(t, db, `SELECT COUNT(*) FROM tasks`); got != 1 {
		t.Fatalf("任务数 = %d，期望 1", got)
	}
}
