package store

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Liyu199808/compu-platform/internal/domain"
)

func TestMigrationVersion(t *testing.T) {
	cases := []struct {
		name    string
		want    int
		wantErr bool
	}{
		{"0001_init.sql", 1, false},
		{"0003_task_scale_indexes.sql", 3, false},
		{"abc.sql", 0, true},
		{"0000_zero.sql", 0, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := migrationVersion(tc.name)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("预期报错，实际为 %d", got)
				}
				return
			}
			if err != nil || got != tc.want {
				t.Fatalf("migrationVersion(%q) = %d, %v", tc.name, got, err)
			}
		})
	}
}

func TestEscapeLike(t *testing.T) {
	got := escapeLike(`100%_a\b`)
	want := `100\%\_a\\b`
	if got != want {
		t.Fatalf("escapeLike() = %q, want %q", got, want)
	}
}

func TestTaskPageOrder(t *testing.T) {
	cases := []struct {
		sort     TaskSort
		desc     bool
		contains string
	}{
		{TaskSortCreatedAt, true, "t.created_at DESC"},
		{TaskSortCreatedAt, false, "t.created_at ASC"},
		{TaskSortGPUCount, true, "t.gpu_count DESC"},
		{TaskSortNodeName, false, "COALESCE(t.node_name, '') ASC"},
	}
	for _, tc := range cases {
		got := taskPageOrder(TaskPageQuery{Sort: tc.sort, Descending: tc.desc})
		if !strings.Contains(got, tc.contains) {
			t.Fatalf("taskPageOrder(%s, %v) = %q", tc.sort, tc.desc, got)
		}
	}
}

func TestParseAuthTimeRejectsInvalid(t *testing.T) {
	if _, err := parseAuthTime("not-a-time"); err == nil {
		t.Fatal("非法时间应返回错误")
	}
}

func TestLookupIdempotent(t *testing.T) {
	db, err := Open(filepath.Join(t.TempDir(), "lookup.db"))
	if err != nil {
		t.Fatalf("打开数据库失败：%v", err)
	}
	t.Cleanup(func() { _ = db.Close() })

	ctx := context.Background()
	now := time.Date(2026, 12, 10, 10, 0, 0, 0, time.UTC)
	user := domain.User{
		ID: "u-lookup", Username: "lookup", PasswordHash: "h",
		Role: domain.RoleUser, CreatedAt: now,
	}
	created, err := db.CreateUserWithSession(ctx, user, domain.Session{
		TokenHash: "sess-lookup", UserID: user.ID, CreatedAt: now,
		ExpiresAt: now.Add(time.Hour), LastSeenAt: now,
	})
	if err != nil || !created {
		t.Fatalf("创建用户失败：created=%v err=%v", created, err)
	}

	task := domain.Task{
		ID: "task-lookup", OwnerID: user.ID, Name: "job", GPUCount: 1,
		Status: domain.TaskQueued, CreatedAt: now,
	}
	event := domain.TaskEvent{TaskID: task.ID, Type: "SUBMITTED", CreatedAt: now}
	if _, err := db.CreateTaskIdempotent(ctx, task, event, "key-1", "hash-1"); err != nil {
		t.Fatalf("幂等创建失败：%v", err)
	}

	replay, err := db.lookupIdempotent(ctx, user.ID, "key-1", "hash-1")
	if err != nil {
		t.Fatalf("lookupIdempotent 失败：%v", err)
	}
	if !replay.Replayed || replay.TaskID != task.ID {
		t.Fatalf("重放结果错误：%+v", replay)
	}

	if _, err := db.lookupIdempotent(ctx, user.ID, "key-1", "hash-2"); !errors.Is(err, domain.ErrIdempotencyKeyReused) {
		t.Fatalf("不同 hash 应返回 ErrIdempotencyKeyReused：%v", err)
	}
	if _, err := db.lookupIdempotent(ctx, user.ID, "missing", "hash"); err == nil {
		t.Fatal("不存在的 key 应返回错误")
	}
	if isUniqueIdempotencyViolation(errors.New("generic")) {
		t.Fatal("普通错误不应被识别为唯一约束冲突")
	}
}
