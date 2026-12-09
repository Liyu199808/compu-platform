package service_test

import (
	"strings"
	"testing"
	"time"

	"github.com/Liyu199808/compu-platform/internal/domain"
	"github.com/Liyu199808/compu-platform/internal/service"
)

func TestSnapshotIncludesActiveAndQueueInfo(t *testing.T) {
	env := newTaskEnv(t)
	alice := env.newUser("alice", domain.RoleUser)

	env.mustSubmit(alice, "run-a", 4)
	env.mustSubmit(alice, "run-b", 2)
	env.mustSubmit(alice, "queued-1", 1)

	views, err := env.svc.Snapshot(env.ctx, alice, "")
	if err != nil {
		t.Fatalf("Snapshot 失败：%v", err)
	}
	if len(views) != 3 {
		t.Fatalf("快照任务数 = %d, want 3", len(views))
	}

	var queued *service.TaskView
	for i := range views {
		if views[i].Task.Status == domain.TaskQueued {
			queued = &views[i]
		}
	}
	if queued == nil {
		t.Fatal("快照应包含 QUEUED 任务")
	}
	if queued.Queue == nil {
		t.Fatal("QUEUED 任务应带排队信息")
	}
	if queued.Queue.Position != 1 {
		t.Fatalf("队位 = %d, want 1", queued.Queue.Position)
	}
	if !strings.Contains(queued.Queue.Reason, "等待空闲 GPU") {
		t.Fatalf("排队原因 = %q", queued.Queue.Reason)
	}
}

func TestSnapshotRecentTerminalUsesFinishedAt(t *testing.T) {
	env := newTaskEnv(t)
	alice := env.newUser("alice", domain.RoleUser)

	oldCreated := env.clk.Now().Add(-72 * time.Hour)
	oldFinished := env.clk.Now().Add(-48 * time.Hour)
	recentFinished := env.clk.Now()

	// 100 条“创建早、完成也早”的任务占满 recent 窗口。
	for i := 0; i < 100; i++ {
		env.insertTask(alice, domain.Task{
			ID:         "old-" + string(rune('a'+i%26)) + string(rune('a'+i/26)),
			OwnerID:    alice.ID,
			Name:       "old",
			GPUCount:   1,
			Status:     domain.TaskCompleted,
			CreatedAt:  oldCreated,
			FinishedAt: &oldFinished,
		})
	}
	// 创建更早、但刚刚完成：按 created_at 排序会被挤出窗口，按 finished_at 则应保留。
	env.insertTask(alice, domain.Task{
		ID:         "older-newer-finish",
		OwnerID:    alice.ID,
		Name:       "older-newer-finish",
		GPUCount:   1,
		Status:     domain.TaskCompleted,
		CreatedAt:  oldCreated.Add(-time.Hour),
		FinishedAt: &recentFinished,
	})

	views, err := env.svc.Snapshot(env.ctx, alice, "")
	if err != nil {
		t.Fatalf("Snapshot 失败：%v", err)
	}
	if len(views) != 100 {
		t.Fatalf("快照条数 = %d, want 100", len(views))
	}
	found := false
	for _, view := range views {
		if view.Task.ID == "older-newer-finish" {
			found = true
			break
		}
	}
	if !found {
		t.Fatal("刚完成的旧任务应进入最近终态窗口")
	}
}

func TestHistoryFiltersSearchAndScope(t *testing.T) {
	env := newTaskEnv(t)
	alice := env.newUser("alice", domain.RoleUser)
	bob := env.newUser("bob", domain.RoleUser)
	admin := env.newUser("root", domain.RoleAdmin)

	env.seedTask(alice, "train-a", 1, domain.TaskCompleted)
	env.seedTask(alice, "eval-b", 1, domain.TaskCompleted)
	env.seedTask(alice, "queued-c", 1, domain.TaskQueued)
	env.seedTask(bob, "bob-job", 1, domain.TaskCompleted)

	page, err := env.svc.History(env.ctx, alice, service.HistoryQuery{
		Filter: "COMPLETED",
		Search: "train",
	})
	if err != nil {
		t.Fatalf("History 失败：%v", err)
	}
	if page.Total != 1 || len(page.Tasks) != 1 {
		t.Fatalf("搜索/过滤结果错误：total=%d len=%d", page.Total, len(page.Tasks))
	}
	if page.Tasks[0].Task.Name != "train-a" {
		t.Fatalf("匹配任务错误：%q", page.Tasks[0].Task.Name)
	}

	aliceAll, err := env.svc.History(env.ctx, alice, service.HistoryQuery{Filter: "ALL", Scope: "all"})
	if err != nil {
		t.Fatalf("普通用户 scope=all 应被强制为 mine：%v", err)
	}
	if aliceAll.Total != 3 {
		t.Fatalf("普通用户只能看到自己的任务：total=%d", aliceAll.Total)
	}

	adminAll, err := env.svc.History(env.ctx, admin, service.HistoryQuery{Filter: "ALL", Scope: "all"})
	if err != nil {
		t.Fatalf("管理员全量查询失败：%v", err)
	}
	if adminAll.Total != 4 {
		t.Fatalf("管理员应看到全部任务：total=%d", adminAll.Total)
	}

	adminOwnerSearch, err := env.svc.History(env.ctx, admin, service.HistoryQuery{
		Filter: "ALL",
		Scope:  "all",
		Search: "bob",
	})
	if err != nil {
		t.Fatalf("管理员按提交人搜索失败：%v", err)
	}
	if adminOwnerSearch.Total != 1 || adminOwnerSearch.Tasks[0].Task.Name != "bob-job" {
		t.Fatalf("按提交人搜索结果错误：%+v", adminOwnerSearch.Tasks)
	}

	adminMine, err := env.svc.History(env.ctx, admin, service.HistoryQuery{Filter: "ALL", Scope: "mine"})
	if err != nil {
		t.Fatalf("管理员 scope=mine 失败：%v", err)
	}
	if adminMine.Total != 0 {
		t.Fatalf("管理员 mine 应为空：total=%d", adminMine.Total)
	}
}

func TestHistoryPaginationAndInvalidQuery(t *testing.T) {
	env := newTaskEnv(t)
	alice := env.newUser("alice", domain.RoleUser)
	for i := 0; i < 5; i++ {
		env.seedTask(alice, "job", 1, domain.TaskCompleted)
	}

	page, err := env.svc.History(env.ctx, alice, service.HistoryQuery{
		Filter: "COMPLETED",
		Limit:  2,
		Offset: 1,
		Sort:   "created_at",
		Order:  "asc",
	})
	if err != nil {
		t.Fatalf("分页查询失败：%v", err)
	}
	if page.Total != 5 || len(page.Tasks) != 2 || page.Limit != 2 || page.Offset != 1 {
		t.Fatalf("分页结果错误：%+v", page)
	}

	cases := []service.HistoryQuery{
		{Filter: "NOPE"},
		{Limit: 201},
		{Limit: -1},
		{Offset: -1},
		{Sort: "password_hash"},
		{Order: "sideways"},
	}
	for _, query := range cases {
		if _, err := env.svc.History(env.ctx, alice, query); err == nil {
			t.Fatalf("非法查询应报错：%+v", query)
		} else {
			requireDomainCode(t, err, "INVALID_QUERY")
		}
	}
}

func TestSummaryCounts(t *testing.T) {
	env := newTaskEnv(t)
	alice := env.newUser("alice", domain.RoleUser)
	bob := env.newUser("bob", domain.RoleUser)

	env.seedTask(alice, "a-queued", 1, domain.TaskQueued)
	env.seedTask(alice, "a-completed", 1, domain.TaskCompleted)
	env.seedTask(alice, "a-canceled", 1, domain.TaskCanceled)
	env.seedTask(bob, "b-running", 1, domain.TaskRunning)

	counts, err := env.svc.Summary(env.ctx, alice, "")
	if err != nil {
		t.Fatalf("Summary 失败：%v", err)
	}
	if counts.Queued != 1 || counts.Completed != 1 || counts.Canceled != 1 || counts.Running != 0 || counts.Total != 3 {
		t.Fatalf("用户汇总错误：%+v", counts)
	}

	admin := env.newUser("root", domain.RoleAdmin)
	all, err := env.svc.Summary(env.ctx, admin, "all")
	if err != nil {
		t.Fatalf("管理员 Summary 失败：%v", err)
	}
	if all.Queued != 1 || all.Running != 1 || all.Completed != 1 || all.Canceled != 1 || all.Total != 4 {
		t.Fatalf("管理员汇总错误：%+v", all)
	}
}

func TestQueueReasonHeadReservation(t *testing.T) {
	env := newTaskEnv(t)
	alice := env.newUser("alice", domain.RoleUser)

	// node-a 总量 4，已用 2（剩 2）；node-b 总量 2，已用 1（剩 1）。
	env.seedRunningTask(alice, "seed-a", 2, "node-a", env.clk.Now(), nil)
	env.seedRunningTask(alice, "seed-b", 1, "node-b", env.clk.Now(), nil)

	env.mustSubmit(alice, "head-4gpu", 4)
	env.mustSubmit(alice, "follower-2gpu", 2)

	views, err := env.svc.Snapshot(env.ctx, alice, "")
	if err != nil {
		t.Fatalf("Snapshot 失败：%v", err)
	}

	byName := make(map[string]*service.TaskView)
	for i := range views {
		byName[views[i].Task.Name] = &views[i]
	}

	head := byName["head-4gpu"]
	if head == nil || head.Queue == nil {
		t.Fatalf("队头缺少排队信息：%+v", head)
	}
	if !strings.Contains(head.Queue.Reason, "等待空闲 GPU") {
		t.Fatalf("队头原因 = %q", head.Queue.Reason)
	}

	follower := byName["follower-2gpu"]
	if follower == nil || follower.Queue == nil {
		t.Fatalf("后队缺少排队信息：%+v", follower)
	}
	if !strings.Contains(follower.Queue.Reason, "等待队头") {
		t.Fatalf("后队原因 = %q", follower.Queue.Reason)
	}
	if len(follower.Queue.ReservedNodes) != 1 || follower.Queue.ReservedNodes[0] != "node-a" {
		t.Fatalf("后队预留节点 = %v", follower.Queue.ReservedNodes)
	}
	if follower.Queue.Shortfall != 1 {
		t.Fatalf("后队缺口 = %d, want 1", follower.Queue.Shortfall)
	}
}
