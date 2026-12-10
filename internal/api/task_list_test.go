package api_test

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"testing"
	"time"

	"github.com/Liyu199808/compu-platform/internal/api"
	"github.com/Liyu199808/compu-platform/internal/clock"
	"github.com/Liyu199808/compu-platform/internal/config"
	"github.com/Liyu199808/compu-platform/internal/domain"
	"github.com/Liyu199808/compu-platform/internal/testutil"
)

type taskListTestEnv struct {
	*authTestEnv
}

func newTaskListTestEnv(t *testing.T) *taskListTestEnv {
	t.Helper()

	db := testutil.NewTestStore(t)
	if err := db.UpsertNodes(context.Background(), []domain.Node{
		{Name: "node-a", TotalGPUs: 4},
		{Name: "node-b", TotalGPUs: 2},
	}); err != nil {
		t.Fatalf("写入测试节点失败：%v", err)
	}

	cfg := &config.Config{
		BcryptCost:      4,
		SessionTTL:      time.Hour,
		AdminInviteCode: "invite",
	}
	clk := clock.NewFakeClock(authTestClockStart)
	srv, client := testutil.NewTestRouter(t, &api.Deps{Config: cfg, Store: db, Clock: clk})
	return &taskListTestEnv{&authTestEnv{t: t, srv: srv, client: client, clk: clk}}
}

func (e *taskListTestEnv) submit(name string, gpu int) map[string]any {
	e.t.Helper()
	resp := e.request(http.MethodPost, "/api/tasks", map[string]any{
		"name":      name,
		"gpu_count": gpu,
	}, nil)
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusCreated {
		body, _ := io.ReadAll(resp.Body)
		e.t.Fatalf("提交任务 %q 失败：status=%d body=%s", name, resp.StatusCode, body)
	}
	var task map[string]any
	if err := json.NewDecoder(resp.Body).Decode(&task); err != nil {
		e.t.Fatalf("解析任务失败：%v", err)
	}
	return task
}

func (e *taskListTestEnv) getJSON(path string, dst any) {
	e.t.Helper()
	resp := e.request(http.MethodGet, path, nil, nil)
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(resp.Body)
		e.t.Fatalf("GET %s 失败：status=%d body=%s", path, resp.StatusCode, body)
	}
	if err := json.NewDecoder(resp.Body).Decode(dst); err != nil {
		e.t.Fatalf("解析 %s 失败：%v", path, err)
	}
}

func TestTaskSnapshotQueueInfoAndSummary(t *testing.T) {
	env := newTaskListTestEnv(t)
	env.register("alice")

	env.submit("run-a", 4)
	env.submit("run-b", 2)
	queued := env.submit("queued-1", 1)
	if queued["status"] != "QUEUED" {
		t.Fatalf("第三个任务应排队：%v", queued["status"])
	}

	var snapshot struct {
		Tasks []struct {
			Name          string `json:"name"`
			Status        string `json:"status"`
			QueuePosition *int   `json:"queue_position"`
			QueueReason   string `json:"queue_reason"`
		} `json:"tasks"`
	}
	env.getJSON("/api/tasks", &snapshot)
	if len(snapshot.Tasks) != 3 {
		t.Fatalf("快照任务数 = %d, want 3", len(snapshot.Tasks))
	}
	var sawQueued bool
	for _, task := range snapshot.Tasks {
		if task.Status != "QUEUED" {
			continue
		}
		sawQueued = true
		if task.QueuePosition == nil || *task.QueuePosition != 1 {
			t.Fatalf("queue_position 错误：%v", task.QueuePosition)
		}
		if task.QueueReason == "" {
			t.Fatal("queue_reason 不应为空")
		}
	}
	if !sawQueued {
		t.Fatal("快照缺少 QUEUED 任务")
	}

	var summary struct {
		Queued  int `json:"queued"`
		Running int `json:"running"`
		Total   int `json:"total"`
	}
	env.getJSON("/api/tasks/summary", &summary)
	if summary.Queued != 1 || summary.Running != 2 || summary.Total != 3 {
		t.Fatalf("summary 错误：%+v", summary)
	}
}

func TestTaskHistorySearchSortAndValidation(t *testing.T) {
	env := newTaskListTestEnv(t)
	env.register("alice")

	env.submit("train-a", 4)
	env.submit("eval-b", 2)
	env.submit("queued-c", 1)

	var page struct {
		Tasks  []map[string]any `json:"tasks"`
		Total  int              `json:"total"`
		Limit  int              `json:"limit"`
		Offset int              `json:"offset"`
	}
	env.getJSON("/api/tasks/history?status=ALL&limit=2&offset=0&sort=gpu_count&order=desc", &page)
	if page.Total != 3 || len(page.Tasks) != 2 || page.Limit != 2 || page.Offset != 0 {
		t.Fatalf("分页结果错误：total=%d len=%d", page.Total, len(page.Tasks))
	}
	if page.Tasks[0]["gpu_count"].(float64) != 4 {
		t.Fatalf("按 GPU 降序排序错误：%+v", page.Tasks[0])
	}

	var search struct {
		Tasks []map[string]any `json:"tasks"`
		Total int              `json:"total"`
	}
	env.getJSON("/api/tasks/history?status=ALL&q=train", &search)
	if search.Total != 1 || search.Tasks[0]["name"] != "train-a" {
		t.Fatalf("搜索错误：%+v", search)
	}

	resp := env.request(http.MethodGet, "/api/tasks/history?status=NOPE", nil, nil)
	authTestRequireError(t, resp, http.StatusBadRequest, "INVALID_QUERY")

	resp = env.request(http.MethodGet, "/api/tasks/history?limit=999", nil, nil)
	authTestRequireError(t, resp, http.StatusBadRequest, "INVALID_QUERY")
}

func TestTaskListAdminScope(t *testing.T) {
	env := newTaskListTestEnv(t)

	env.register("alice")
	env.submit("alice-job", 1)

	// 用邀请码注册管理员。
	resp := env.request(http.MethodPost, "/api/auth/register", map[string]any{
		"username":          "root",
		"password":          "password123",
		"admin_invite_code": "invite",
	}, nil)
	if resp.StatusCode != http.StatusCreated {
		body, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		t.Fatalf("注册管理员失败：status=%d body=%s", resp.StatusCode, body)
	}
	resp.Body.Close()

	var all struct {
		Tasks []map[string]any `json:"tasks"`
	}
	env.getJSON("/api/tasks?scope=all", &all)
	if len(all.Tasks) != 1 || all.Tasks[0]["owner_username"] != "alice" {
		t.Fatalf("管理员全量视图错误：%+v", all.Tasks)
	}

	var mine struct {
		Tasks []map[string]any `json:"tasks"`
	}
	env.getJSON("/api/tasks?scope=mine", &mine)
	if len(mine.Tasks) != 0 {
		t.Fatalf("管理员 mine 视图应为空：%+v", mine.Tasks)
	}
}
