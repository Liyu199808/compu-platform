package service_test

import (
	"strings"
	"testing"

	"github.com/Liyu199808/compu-platform/internal/domain"
	"github.com/Liyu199808/compu-platform/internal/service"
)

// TestTaskStateTransitionMatrix 覆盖 4 种状态 × complete/cancel 共 8 种组合。
func TestTaskStateTransitionMatrix(t *testing.T) {
	cases := []struct {
		name         string
		status       domain.TaskStatus
		op           string
		wantErrCode  string
		wantStatus   domain.TaskStatus
		wantEventCnt int
	}{
		{"QUEUED_complete", domain.TaskQueued, "complete", "INVALID_TRANSITION", domain.TaskQueued, 0},
		{"QUEUED_cancel", domain.TaskQueued, "cancel", "", domain.TaskCanceled, 1},
		{"RUNNING_complete", domain.TaskRunning, "complete", "", domain.TaskCompleted, 1},
		{"RUNNING_cancel", domain.TaskRunning, "cancel", "", domain.TaskCanceled, 1},
		{"COMPLETED_complete", domain.TaskCompleted, "complete", "", domain.TaskCompleted, 0},
		{"COMPLETED_cancel", domain.TaskCompleted, "cancel", "INVALID_TRANSITION", domain.TaskCompleted, 0},
		{"CANCELED_complete", domain.TaskCanceled, "complete", "INVALID_TRANSITION", domain.TaskCanceled, 0},
		{"CANCELED_cancel", domain.TaskCanceled, "cancel", "", domain.TaskCanceled, 0},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			env := newTaskEnv(t)
			alice := env.newUser("alice", domain.RoleUser)
			task := env.seedTask(alice, "matrix-job", 1, tc.status)

			var (
				view *service.TaskView
				err  error
			)
			if tc.op == "complete" {
				view, err = env.svc.Complete(env.ctx, alice, task.ID)
			} else {
				view, err = env.svc.Cancel(env.ctx, alice, task.ID)
			}

			if tc.wantErrCode == "" {
				if err != nil {
					t.Fatalf("期望成功，实际报错：%v", err)
				}
				requireTaskStatus(t, view, tc.wantStatus)
			} else {
				if err == nil {
					t.Fatal("期望返回 409 语义，实际成功")
				}
				requireDomainCode(t, err, tc.wantErrCode)
			}

			latest, getErr := env.svc.Get(env.ctx, alice, task.ID)
			if getErr != nil {
				t.Fatalf("回读任务失败：%v", getErr)
			}
			requireTaskStatus(t, latest, tc.wantStatus)

			eventType := "COMPLETED"
			if tc.op == "cancel" {
				eventType = "CANCELED"
			}
			if got := env.countEvents(task.ID, eventType); got != tc.wantEventCnt {
				t.Fatalf("%s 事件数不匹配：got=%d, want=%d", eventType, got, tc.wantEventCnt)
			}
		})
	}
}

// TestTaskPermissionIsolation 验证普通用户越权 404、管理员可操作并看到 owner_username。
func TestTaskPermissionIsolation(t *testing.T) {
	env := newTaskEnv(t)
	alice := env.newUser("alice", domain.RoleUser)
	bob := env.newUser("bob", domain.RoleUser)
	admin := env.newUser("root", domain.RoleAdmin)

	task := env.mustSubmit(alice, "alice-job", 4)

	if _, err := env.svc.Get(env.ctx, bob, task.Task.ID); err == nil {
		t.Fatal("跨用户读取应返回 404 语义")
	} else {
		requireDomainCode(t, err, "TASK_NOT_FOUND")
	}
	if _, err := env.svc.Complete(env.ctx, bob, task.Task.ID); err == nil {
		t.Fatal("跨用户完成应返回 404 语义")
	} else {
		requireDomainCode(t, err, "TASK_NOT_FOUND")
	}
	if _, err := env.svc.Cancel(env.ctx, bob, task.Task.ID); err == nil {
		t.Fatal("跨用户取消应返回 404 语义")
	} else {
		requireDomainCode(t, err, "TASK_NOT_FOUND")
	}

	bobList, err := env.svc.List(env.ctx, bob, nil)
	if err != nil {
		t.Fatalf("查询 bob 任务失败：%v", err)
	}
	if len(bobList) != 0 {
		t.Fatalf("bob 不应看到他人任务，实际 %d 条", len(bobList))
	}

	adminView, err := env.svc.Get(env.ctx, admin, task.Task.ID)
	if err != nil {
		t.Fatalf("管理员读取任务失败：%v", err)
	}
	if adminView.OwnerUsername != "alice" {
		t.Fatalf("管理员视图 owner_username 错误：got=%q", adminView.OwnerUsername)
	}

	completed, err := env.svc.Complete(env.ctx, admin, task.Task.ID)
	if err != nil {
		t.Fatalf("管理员完成任务失败：%v", err)
	}
	requireTaskStatus(t, completed, domain.TaskCompleted)

	adminList, err := env.svc.List(env.ctx, admin, nil)
	if err != nil {
		t.Fatalf("管理员查询任务失败：%v", err)
	}
	if len(adminList) != 1 {
		t.Fatalf("管理员应看到全部 1 条任务，实际 %d 条", len(adminList))
	}
	if adminList[0].OwnerUsername != "alice" {
		t.Fatalf("管理员列表 owner_username 错误：got=%q", adminList[0].OwnerUsername)
	}
}

// TestTaskNodeVisibility 验证普通用户节点视图不含任务名，管理员可见。
func TestTaskNodeVisibility(t *testing.T) {
	env := newTaskEnv(t)
	alice := env.newUser("alice", domain.RoleUser)
	bob := env.newUser("bob", domain.RoleUser)
	admin := env.newUser("root", domain.RoleAdmin)

	env.mustSubmit(alice, "alice-secret", 4)

	bobNodes, err := env.svc.Nodes(env.ctx, bob)
	if err != nil {
		t.Fatalf("查询普通用户节点视图失败：%v", err)
	}
	nodeA := findNode(t, bobNodes, "node-a")
	if nodeA.RunningTasksVisible {
		t.Fatal("普通用户不应看到 running_tasks")
	}
	if nodeA.RunningTasks != nil {
		t.Fatalf("普通用户不应有任务名，实际 %v", nodeA.RunningTasks)
	}
	if nodeA.UsedGPUs != 4 || nodeA.FreeGPUs != 0 || nodeA.RunningTaskCnt != 1 {
		t.Fatalf("节点占用视图错误：%+v", nodeA)
	}

	adminNodes, err := env.svc.Nodes(env.ctx, admin)
	if err != nil {
		t.Fatalf("查询管理员节点视图失败：%v", err)
	}
	adminNodeA := findNode(t, adminNodes, "node-a")
	if !adminNodeA.RunningTasksVisible {
		t.Fatal("管理员应看到 running_tasks")
	}
	if len(adminNodeA.RunningTasks) != 1 || adminNodeA.RunningTasks[0] != "alice-secret" {
		t.Fatalf("管理员节点任务名错误：%v", adminNodeA.RunningTasks)
	}
	adminNodeB := findNode(t, adminNodes, "node-b")
	if adminNodeB.RunningTasks == nil || len(adminNodeB.RunningTasks) != 0 {
		t.Fatalf("管理员空节点任务名应为空切片，实际 %v", adminNodeB.RunningTasks)
	}
}

// TestTaskSubmitValidation 覆盖名称 trim/长度、GPU 与时长边界。
func TestTaskSubmitValidation(t *testing.T) {
	env := newTaskEnv(t)
	alice := env.newUser("alice", domain.RoleUser)

	trimmed, err := env.submit(alice, "  spaced name  ", 1, nil)
	if err != nil {
		t.Fatalf("带空格名称提交失败：%v", err)
	}
	if trimmed.Task.Name != "spaced name" {
		t.Fatalf("名称未 trim：got=%q", trimmed.Task.Name)
	}

	maxName := strings.Repeat("中", 64)
	if _, err := env.submit(alice, maxName, 1, nil); err != nil {
		t.Fatalf("64 字符名称应合法：%v", err)
	}

	tooLongName := strings.Repeat("中", 65)
	if _, err := env.submit(alice, tooLongName, 1, nil); err == nil {
		t.Fatal("65 字符名称应失败")
	} else {
		requireDomainCode(t, err, "INVALID_NAME")
	}

	if _, err := env.submit(alice, "zero-gpu", 0, nil); err == nil {
		t.Fatal("0 卡请求应失败")
	} else {
		requireDomainCode(t, err, "INVALID_GPU_COUNT")
	}

	maxDuration := 86400
	if _, err := env.submit(alice, "max-duration", 1, &maxDuration); err != nil {
		t.Fatalf("86400 秒时长应合法：%v", err)
	}
}

func TestTaskListAndClusterSummary(t *testing.T) {
	env := newTaskEnv(t)
	alice := env.newUser("alice", domain.RoleUser)
	bob := env.newUser("bob", domain.RoleUser)
	admin := env.newUser("root", domain.RoleAdmin)

	env.mustSubmit(alice, "alice-1", 1)
	env.mustSubmit(bob, "bob-1", 1)
	env.mustSubmit(alice, "alice-2", 1)

	aliceList, err := env.svc.List(env.ctx, alice, nil)
	if err != nil {
		t.Fatalf("查询 alice 列表失败：%v", err)
	}
	if len(aliceList) != 2 {
		t.Fatalf("alice 应看到 2 条任务，实际 %d", len(aliceList))
	}
	for _, item := range aliceList {
		if item.Task.OwnerID != alice.ID {
			t.Fatalf("alice 列表混入他人任务：%s", item.Task.OwnerID)
		}
	}

	bobList, err := env.svc.List(env.ctx, bob, nil)
	if err != nil {
		t.Fatalf("查询 bob 列表失败：%v", err)
	}
	if len(bobList) != 1 {
		t.Fatalf("bob 应看到 1 条任务，实际 %d", len(bobList))
	}

	adminList, err := env.svc.List(env.ctx, admin, nil)
	if err != nil {
		t.Fatalf("查询管理员列表失败：%v", err)
	}
	if len(adminList) != 3 {
		t.Fatalf("管理员应看到 3 条任务，实际 %d", len(adminList))
	}
	for _, item := range adminList {
		if item.OwnerUsername == "" {
			t.Fatalf("管理员列表缺少 owner_username：%+v", item.Task)
		}
	}

	queuedStatus := domain.TaskQueued
	queuedList, err := env.svc.List(env.ctx, admin, &queuedStatus)
	if err != nil {
		t.Fatalf("按状态过滤失败：%v", err)
	}
	if len(queuedList) != 0 {
		t.Fatalf("不应有排队任务，实际 %d", len(queuedList))
	}

	unknownStatus := domain.TaskStatus("UNKNOWN")
	unknownList, err := env.svc.List(env.ctx, admin, &unknownStatus)
	if err != nil {
		t.Fatalf("未知状态过滤不应报错：%v", err)
	}
	if len(unknownList) != 0 {
		t.Fatalf("未知状态应返回空列表，实际 %d", len(unknownList))
	}

	cluster, err := env.svc.Cluster(env.ctx)
	if err != nil {
		t.Fatalf("查询集群汇总失败：%v", err)
	}
	if cluster.TotalGPUs != 6 || cluster.UsedGPUs != 3 || cluster.FreeGPUs != 3 ||
		cluster.Queued != 0 || cluster.Running != 3 {
		t.Fatalf("集群汇总错误：%+v", cluster)
	}
}

func findNode(t *testing.T, nodes []service.NodeView, name string) service.NodeView {
	t.Helper()

	for _, node := range nodes {
		if node.Name == name {
			return node
		}
	}
	t.Fatalf("未找到节点 %q", name)
	return service.NodeView{}
}
