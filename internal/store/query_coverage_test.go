package store_test

import (
	"context"
	"testing"
	"time"

	"github.com/Liyu199808/compu-platform/internal/domain"
	"github.com/Liyu199808/compu-platform/internal/store"
	"github.com/Liyu199808/compu-platform/internal/testutil"
)

func seedListUser(t *testing.T, db *store.DB) domain.User {
	t.Helper()
	now := time.Date(2026, 12, 10, 10, 0, 0, 0, time.UTC)
	user := domain.User{
		ID: "list-user", Username: "list_user", PasswordHash: "h",
		Role: domain.RoleUser, CreatedAt: now,
	}
	created, err := db.CreateUserWithSession(context.Background(), user, domain.Session{
		TokenHash: "list-session", UserID: user.ID, CreatedAt: now,
		ExpiresAt: now.Add(time.Hour), LastSeenAt: now,
	})
	if err != nil || !created {
		t.Fatalf("创建用户失败：created=%v err=%v", created, err)
	}
	return user
}

func seedListTasks(t *testing.T, db *store.DB, owner domain.User) {
	t.Helper()
	ctx := context.Background()
	if err := db.UpsertNodes(ctx, []domain.Node{
		{Name: "node-a", TotalGPUs: 8},
		{Name: "node-b", TotalGPUs: 8},
	}); err != nil {
		t.Fatalf("写入节点失败：%v", err)
	}
	base := time.Date(2026, 12, 10, 9, 0, 0, 0, time.UTC)

	cases := []struct {
		id      string
		name    string
		gpu     int
		node    *string
		created time.Time
	}{
		{"task-percent", "train-100%", 2, nil, base},
		{"task-x", "train-100x", 4, ptr("node-a"), base.Add(time.Minute)},
		{"task-underscore", "eval_a", 1, ptr("node-b"), base.Add(2 * time.Minute)},
	}
	for _, tc := range cases {
		task := domain.Task{
			ID: tc.id, OwnerID: owner.ID, Name: tc.name, GPUCount: tc.gpu,
			Status: domain.TaskCompleted, NodeName: tc.node, CreatedAt: tc.created,
		}
		finished := tc.created.Add(30 * time.Second)
		task.FinishedAt = &finished
		event := domain.TaskEvent{TaskID: task.ID, Type: "SUBMITTED", CreatedAt: tc.created}
		if err := db.CreateTask(ctx, task, event); err != nil {
			t.Fatalf("写入任务失败：%v", err)
		}
	}
}

func ptr[T any](value T) *T { return &value }

func TestListTasksPageSearchAndSort(t *testing.T) {
	db := testutil.NewTestStore(t)
	user := seedListUser(t, db)
	seedListTasks(t, db, user)
	owner := user.ID

	search, _, err := db.ListTasksPage(context.Background(), store.TaskPageQuery{
		OwnerID: &owner, Search: "100%", Limit: 10,
	})
	if err != nil {
		t.Fatalf("搜索失败：%v", err)
	}
	if len(search) != 1 || search[0].Task.Name != "train-100%" {
		t.Fatalf("LIKE 转义错误：%+v", search)
	}

	underscore, _, err := db.ListTasksPage(context.Background(), store.TaskPageQuery{
		OwnerID: &owner, Search: "eval_", Limit: 10,
	})
	if err != nil {
		t.Fatalf("搜索失败：%v", err)
	}
	if len(underscore) != 1 || underscore[0].Task.Name != "eval_a" {
		t.Fatalf("下划线转义错误：%+v", underscore)
	}

	gpuDesc, total, err := db.ListTasksPage(context.Background(), store.TaskPageQuery{
		OwnerID: &owner, Limit: 3, Sort: store.TaskSortGPUCount, Descending: true,
	})
	if err != nil || total != 3 {
		t.Fatalf("GPU 排序失败：total=%d err=%v", total, err)
	}
	if gpuDesc[0].Task.GPUCount != 4 || gpuDesc[2].Task.GPUCount != 1 {
		t.Fatalf("GPU 降序错误：%+v", gpuDesc)
	}

	nodeAsc, _, err := db.ListTasksPage(context.Background(), store.TaskPageQuery{
		OwnerID: &owner, Limit: 3, Sort: store.TaskSortNodeName, Descending: false,
	})
	if err != nil {
		t.Fatalf("节点排序失败：%v", err)
	}
	if nodeAsc[0].Task.NodeName != nil {
		t.Fatalf("节点升序应把 NULL 排在最前：%+v", nodeAsc[0].Task.NodeName)
	}

	page, total, err := db.ListTasksPage(context.Background(), store.TaskPageQuery{
		OwnerID: &owner, Limit: 2, Offset: 1,
	})
	if err != nil || total != 3 || len(page) != 2 {
		t.Fatalf("分页错误：len=%d total=%d err=%v", len(page), total, err)
	}
}

func TestListTasksSnapshotOwnerFilter(t *testing.T) {
	db := testutil.NewTestStore(t)
	user := seedListUser(t, db)
	seedListTasks(t, db, user)
	owner := user.ID

	tasks, err := db.ListTasksSnapshot(context.Background(), &owner, 2)
	if err != nil {
		t.Fatalf("快照失败：%v", err)
	}
	if len(tasks) != 2 {
		t.Fatalf("最近终态窗口应限制为 2：got=%d", len(tasks))
	}
}

func TestUpsertNodesValidation(t *testing.T) {
	db := testutil.NewTestStore(t)
	ctx := context.Background()

	cases := []struct {
		name  string
		nodes []domain.Node
	}{
		{"空名称", []domain.Node{{Name: " ", TotalGPUs: 1}}},
		{"负容量", []domain.Node{{Name: "node-a", TotalGPUs: -1}}},
		{"重名", []domain.Node{{Name: "node-a", TotalGPUs: 1}, {Name: "node-a", TotalGPUs: 2}}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if err := db.UpsertNodes(ctx, tc.nodes); err == nil {
				t.Fatalf("非法节点配置应报错：%+v", tc.nodes)
			}
		})
	}

	if err := db.UpsertNodes(ctx, []domain.Node{{Name: "node-a", TotalGPUs: 4}}); err != nil {
		t.Fatalf("初始化节点失败：%v", err)
	}

	user := seedListUser(t, db)
	running := domain.Task{
		ID: "running", OwnerID: user.ID, Name: "run", GPUCount: 4,
		Status: domain.TaskRunning, CreatedAt: time.Now().UTC(),
	}
	node := "node-a"
	running.NodeName = &node
	if err := db.CreateTask(ctx, running, domain.TaskEvent{TaskID: running.ID, Type: "SUBMITTED"}); err != nil {
		t.Fatalf("写入 RUNNING 任务失败：%v", err)
	}
	if err := db.UpsertNodes(ctx, []domain.Node{{Name: "node-a", TotalGPUs: 2}}); err == nil {
		t.Fatal("容量小于已用 GPU 时应拒绝")
	}
}
