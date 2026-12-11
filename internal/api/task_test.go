package api_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Liyu199808/compu-platform/internal/api"
	"github.com/Liyu199808/compu-platform/internal/clock"
	"github.com/Liyu199808/compu-platform/internal/config"
	"github.com/Liyu199808/compu-platform/internal/domain"
	"github.com/Liyu199808/compu-platform/internal/store"
	"github.com/Liyu199808/compu-platform/internal/testutil"

	"github.com/google/uuid"
)

const taskTestAdminInvite = "task-test-admin-code"

var taskTestClockStart = time.Date(2026, 12, 7, 10, 0, 0, 0, time.UTC)

type taskTestEnv struct {
	t   *testing.T
	db  *store.DB
	clk *clock.FakeClock
	cfg *config.Config
	srv *httptest.Server
}

// newTaskTestEnv 自建测试环境：先写入节点，再启动真实 router。
// testutil.LoginAs 尚未实现，因此这里的注册/登录全部走真实 HTTP。
func newTaskTestEnv(t *testing.T) *taskTestEnv {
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
		SessionTTL:      24 * time.Hour,
		AdminInviteCode: taskTestAdminInvite,
	}
	clk := clock.NewFakeClock(taskTestClockStart)
	srv, _ := testutil.NewTestRouter(t, &api.Deps{Config: cfg, Store: db, Clock: clk})

	return &taskTestEnv{t: t, db: db, clk: clk, cfg: cfg, srv: srv}
}

func (e *taskTestEnv) newClient() *http.Client {
	e.t.Helper()

	jar, err := cookiejar.New(nil)
	if err != nil {
		e.t.Fatalf("创建 cookie jar 失败：%v", err)
	}
	return &http.Client{Jar: jar, Timeout: 5 * time.Second}
}

// do 发送 JSON 请求；非 GET 自动带 Content-Type（满足 CSRFGuard）。
func (e *taskTestEnv) do(client *http.Client, method, path string, body any) (*http.Response, []byte) {
	e.t.Helper()
	return e.doWithHeaders(client, method, path, body, nil)
}

// doWithHeaders 额外附加请求头（例如 Idempotency-Key）。
func (e *taskTestEnv) doWithHeaders(client *http.Client, method, path string, body any, headers map[string]string) (*http.Response, []byte) {
	e.t.Helper()

	var payload []byte
	if body != nil {
		var err error
		payload, err = json.Marshal(body)
		if err != nil {
			e.t.Fatalf("序列化请求体失败：%v", err)
		}
	}

	req, err := http.NewRequest(method, e.srv.URL+path, bytes.NewReader(payload))
	if err != nil {
		e.t.Fatalf("构造请求失败：%v", err)
	}
	if method != http.MethodGet {
		req.Header.Set("Content-Type", "application/json")
	}
	for key, value := range headers {
		req.Header.Set(key, value)
	}

	resp, err := client.Do(req)
	if err != nil {
		e.t.Fatalf("%s %s 失败：%v", method, path, err)
	}
	data, err := io.ReadAll(resp.Body)
	resp.Body.Close()
	if err != nil {
		e.t.Fatalf("读取响应失败：%v", err)
	}
	return resp, data
}

// register 注册并自动登录（服务端会 Set-Cookie），返回用户 ID。
func (e *taskTestEnv) register(client *http.Client, username, invite string) string {
	e.t.Helper()

	body := map[string]any{
		"username": username,
		"password": "password123",
	}
	if invite != "" {
		body["admin_invite_code"] = invite
	}

	resp, data := e.do(client, http.MethodPost, "/api/auth/register", body)
	if resp.StatusCode != http.StatusCreated {
		e.t.Fatalf("注册 %q 失败：status=%d body=%s", username, resp.StatusCode, data)
	}

	var user struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(data, &user); err != nil {
		e.t.Fatalf("解析注册响应失败：%v", err)
	}
	if user.ID == "" {
		e.t.Fatalf("注册响应缺少用户 ID：%s", data)
	}
	return user.ID
}

// seedTask 直接写库造出指定状态的任务，用于状态矩阵等场景。
func (e *taskTestEnv) seedTask(ownerID, name string, gpu int, status domain.TaskStatus) string {
	e.t.Helper()

	now := e.clk.Now()
	task := domain.Task{
		ID:        uuid.NewString(),
		OwnerID:   ownerID,
		Name:      name,
		GPUCount:  gpu,
		Status:    status,
		CreatedAt: now,
	}
	switch status {
	case domain.TaskRunning:
		node := "node-a"
		started := now
		task.NodeName = &node
		task.StartedAt = &started
	case domain.TaskCompleted, domain.TaskCanceled:
		finished := now
		task.FinishedAt = &finished
	}

	actorID := ownerID
	event := domain.TaskEvent{
		TaskID:    task.ID,
		ActorID:   &actorID,
		Type:      "SUBMITTED",
		Detail:    "seed",
		CreatedAt: now,
	}
	if err := e.db.CreateTask(context.Background(), task, event); err != nil {
		e.t.Fatalf("写入测试任务失败：%v", err)
	}
	return task.ID
}

type taskTestEvent struct {
	ID            int64   `json:"id"`
	ActorID       *string `json:"actor_id"`
	ActorUsername *string `json:"actor_username"`
	Type          string  `json:"type"`
	Detail        string  `json:"detail"`
	CreatedAt     string  `json:"created_at"`
}

type taskTestTask struct {
	ID            string            `json:"id"`
	OwnerID       string            `json:"owner_id"`
	OwnerUsername string            `json:"owner_username"`
	Name          string            `json:"name"`
	GPUCount      int               `json:"gpu_count"`
	Status        domain.TaskStatus `json:"status"`
	NodeName      *string           `json:"node_name"`
	DurationSec   *int              `json:"duration_sec"`
	CreatedAt     string            `json:"created_at"`
	StartedAt     *string           `json:"started_at"`
	FinishedAt    *string           `json:"finished_at"`
	FailReason    *string           `json:"fail_reason"`
	Events        []taskTestEvent   `json:"events"`
}

type taskTestList struct {
	Tasks []taskTestTask `json:"tasks"`
}

type taskTestErrorBody struct {
	Error struct {
		Code    string `json:"code"`
		Message string `json:"message"`
	} `json:"error"`
}

func taskTestDecodeTask(t *testing.T, data []byte) taskTestTask {
	t.Helper()

	var task taskTestTask
	if err := json.Unmarshal(data, &task); err != nil {
		t.Fatalf("解析任务响应失败：%v（body=%s）", err, data)
	}
	return task
}

func taskTestRequireError(t *testing.T, resp *http.Response, data []byte, status int, code string) {
	t.Helper()

	if resp.StatusCode != status {
		t.Fatalf("状态码不匹配：got=%d, want=%d（body=%s）", resp.StatusCode, status, data)
	}
	var body taskTestErrorBody
	if err := json.Unmarshal(data, &body); err != nil {
		t.Fatalf("解析错误体失败：%v（body=%s）", err, data)
	}
	if body.Error.Code != code {
		t.Fatalf("错误码不匹配：got=%q, want=%q（body=%s）", body.Error.Code, code, data)
	}
}

func taskTestFindTask(t *testing.T, tasks []taskTestTask, id string) taskTestTask {
	t.Helper()

	for _, task := range tasks {
		if task.ID == id {
			return task
		}
	}
	t.Fatalf("列表中未找到任务 %s", id)
	return taskTestTask{}
}

// TestTaskAPIScenario 验证核心场景 1–4 的 HTTP 全链路。
func TestTaskAPIScenario(t *testing.T) {
	env := newTaskTestEnv(t)
	client := env.newClient()
	env.register(client, "alice", "")

	resp, data := env.do(client, http.MethodPost, "/api/tasks", map[string]any{
		"name": "train-4gpu", "gpu_count": 4,
	})
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("提交 4 卡任务失败：status=%d body=%s", resp.StatusCode, data)
	}
	first := taskTestDecodeTask(t, data)
	if first.Status != domain.TaskRunning || first.NodeName == nil || *first.NodeName != "node-a" {
		t.Fatalf("4 卡任务应运行在 node-a：%+v", first)
	}

	env.clk.Advance(time.Second)
	resp, data = env.do(client, http.MethodPost, "/api/tasks", map[string]any{
		"name": "train-2gpu", "gpu_count": 2,
	})
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("提交 2 卡任务失败：status=%d body=%s", resp.StatusCode, data)
	}
	second := taskTestDecodeTask(t, data)
	if second.Status != domain.TaskRunning || second.NodeName == nil || *second.NodeName != "node-b" {
		t.Fatalf("2 卡任务应 Best-Fit 到 node-b：%+v", second)
	}

	env.clk.Advance(time.Second)
	resp, data = env.do(client, http.MethodPost, "/api/tasks", map[string]any{
		"name": "infer-1gpu", "gpu_count": 1,
	})
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("提交 1 卡任务失败：status=%d body=%s", resp.StatusCode, data)
	}
	waiting := taskTestDecodeTask(t, data)
	if waiting.Status != domain.TaskQueued {
		t.Fatalf("1 卡任务应排队：%+v", waiting)
	}

	env.clk.Advance(time.Second)
	resp, data = env.do(client, http.MethodPost, "/api/tasks/"+first.ID+"/complete", map[string]any{})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("完成首个任务失败：status=%d body=%s", resp.StatusCode, data)
	}
	if completed := taskTestDecodeTask(t, data); completed.Status != domain.TaskCompleted {
		t.Fatalf("完成任务后状态错误：%+v", completed)
	}

	resp, data = env.do(client, http.MethodGet, "/api/tasks", nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("查询任务列表失败：status=%d body=%s", resp.StatusCode, data)
	}
	var list taskTestList
	if err := json.Unmarshal(data, &list); err != nil {
		t.Fatalf("解析任务列表失败：%v", err)
	}
	if len(list.Tasks) != 3 {
		t.Fatalf("任务列表应有 3 条，实际 %d", len(list.Tasks))
	}
	scheduled := taskTestFindTask(t, list.Tasks, waiting.ID)
	if scheduled.Status != domain.TaskRunning || scheduled.NodeName == nil || *scheduled.NodeName != "node-a" {
		t.Fatalf("排队任务应在首个任务完成后自动运行：%+v", scheduled)
	}

	resp, data = env.do(client, http.MethodGet, "/api/cluster", nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("查询集群汇总失败：status=%d body=%s", resp.StatusCode, data)
	}
	var cluster struct {
		TotalGPUs int `json:"total_gpus"`
		UsedGPUs  int `json:"used_gpus"`
		FreeGPUs  int `json:"free_gpus"`
		Queued    int `json:"queued"`
		Running   int `json:"running"`
	}
	if err := json.Unmarshal(data, &cluster); err != nil {
		t.Fatalf("解析集群汇总失败：%v", err)
	}
	if cluster.TotalGPUs != 6 || cluster.UsedGPUs != 3 || cluster.FreeGPUs != 3 ||
		cluster.Queued != 0 || cluster.Running != 2 {
		t.Fatalf("集群汇总错误：%+v", cluster)
	}
}

// TestTaskAPIStateMatrix 验证 8 种状态×操作的 HTTP 返回码。
func TestTaskAPIStateMatrix(t *testing.T) {
	cases := []struct {
		name       string
		status     domain.TaskStatus
		op         string
		wantStatus int
		wantErr    string
	}{
		{"QUEUED_complete", domain.TaskQueued, "complete", http.StatusConflict, "INVALID_TRANSITION"},
		{"QUEUED_cancel", domain.TaskQueued, "cancel", http.StatusOK, ""},
		{"RUNNING_complete", domain.TaskRunning, "complete", http.StatusOK, ""},
		{"RUNNING_cancel", domain.TaskRunning, "cancel", http.StatusOK, ""},
		{"COMPLETED_complete", domain.TaskCompleted, "complete", http.StatusOK, ""},
		{"COMPLETED_cancel", domain.TaskCompleted, "cancel", http.StatusConflict, "INVALID_TRANSITION"},
		{"CANCELED_complete", domain.TaskCanceled, "complete", http.StatusConflict, "INVALID_TRANSITION"},
		{"CANCELED_cancel", domain.TaskCanceled, "cancel", http.StatusOK, ""},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			env := newTaskTestEnv(t)
			client := env.newClient()
			ownerID := env.register(client, "alice", "")
			taskID := env.seedTask(ownerID, "matrix-job", 1, tc.status)

			resp, data := env.do(client, http.MethodPost, "/api/tasks/"+taskID+"/"+tc.op, map[string]any{})
			if tc.wantErr != "" {
				taskTestRequireError(t, resp, data, tc.wantStatus, tc.wantErr)
				return
			}
			if resp.StatusCode != tc.wantStatus {
				t.Fatalf("状态码不匹配：got=%d, want=%d（body=%s）", resp.StatusCode, tc.wantStatus, data)
			}
			view := taskTestDecodeTask(t, data)
			if tc.op == "complete" {
				if view.Status != domain.TaskCompleted {
					t.Fatalf("完成后状态错误：%+v", view)
				}
			} else if view.Status != domain.TaskCanceled {
				t.Fatalf("取消后状态错误：%+v", view)
			}
		})
	}
}

// TestTaskAPIIsolationAndAdmin 验证跨用户 404、管理员可操作与 owner_username。
func TestTaskAPIIsolationAndAdmin(t *testing.T) {
	env := newTaskTestEnv(t)
	aliceClient := env.newClient()
	bobClient := env.newClient()
	adminClient := env.newClient()

	aliceID := env.register(aliceClient, "alice", "")
	env.register(bobClient, "bob", "")
	env.register(adminClient, "root", taskTestAdminInvite)

	resp, data := env.do(aliceClient, http.MethodPost, "/api/tasks", map[string]any{
		"name": "alice-job", "gpu_count": 4,
	})
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("alice 提交任务失败：status=%d body=%s", resp.StatusCode, data)
	}
	task := taskTestDecodeTask(t, data)
	if task.OwnerID != aliceID {
		t.Fatalf("任务 owner 错误：got=%s, want=%s", task.OwnerID, aliceID)
	}

	resp, data = env.do(bobClient, http.MethodGet, "/api/tasks/"+task.ID, nil)
	taskTestRequireError(t, resp, data, http.StatusNotFound, "TASK_NOT_FOUND")

	resp, data = env.do(bobClient, http.MethodPost, "/api/tasks/"+task.ID+"/complete", map[string]any{})
	taskTestRequireError(t, resp, data, http.StatusNotFound, "TASK_NOT_FOUND")

	resp, data = env.do(bobClient, http.MethodPost, "/api/tasks/"+task.ID+"/cancel", map[string]any{})
	taskTestRequireError(t, resp, data, http.StatusNotFound, "TASK_NOT_FOUND")

	resp, data = env.do(bobClient, http.MethodGet, "/api/tasks", nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("bob 查询任务列表失败：status=%d body=%s", resp.StatusCode, data)
	}
	var bobList taskTestList
	if err := json.Unmarshal(data, &bobList); err != nil {
		t.Fatalf("解析 bob 列表失败：%v", err)
	}
	if len(bobList.Tasks) != 0 {
		t.Fatalf("bob 不应看到他人任务，实际 %d 条", len(bobList.Tasks))
	}

	resp, data = env.do(adminClient, http.MethodGet, "/api/tasks/"+task.ID, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("管理员读取任务失败：status=%d body=%s", resp.StatusCode, data)
	}
	adminView := taskTestDecodeTask(t, data)
	if adminView.OwnerUsername != "alice" {
		t.Fatalf("管理员详情 owner_username 错误：%q", adminView.OwnerUsername)
	}

	resp, data = env.do(adminClient, http.MethodGet, "/api/nodes", nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("管理员查询节点失败：status=%d body=%s", resp.StatusCode, data)
	}
	var adminNodes struct {
		Nodes []struct {
			Name         string    `json:"name"`
			RunningTasks *[]string `json:"running_tasks"`
		} `json:"nodes"`
	}
	if err := json.Unmarshal(data, &adminNodes); err != nil {
		t.Fatalf("解析管理员节点视图失败：%v", err)
	}
	foundAdminName := false
	for _, node := range adminNodes.Nodes {
		if node.RunningTasks == nil {
			continue
		}
		for _, name := range *node.RunningTasks {
			if name == "alice-job" {
				foundAdminName = true
			}
		}
	}
	if !foundAdminName {
		t.Fatalf("管理员节点视图应包含 alice-job：%s", data)
	}

	resp, data = env.do(adminClient, http.MethodPost, "/api/tasks/"+task.ID+"/complete", map[string]any{})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("管理员完成任务失败：status=%d body=%s", resp.StatusCode, data)
	}
	if completed := taskTestDecodeTask(t, data); completed.Status != domain.TaskCompleted {
		t.Fatalf("管理员完成后状态错误：%+v", completed)
	}

	resp, data = env.do(adminClient, http.MethodGet, "/api/tasks", nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("管理员查询任务列表失败：status=%d body=%s", resp.StatusCode, data)
	}
	var adminList taskTestList
	if err := json.Unmarshal(data, &adminList); err != nil {
		t.Fatalf("解析管理员列表失败：%v", err)
	}
	if len(adminList.Tasks) != 1 || adminList.Tasks[0].OwnerUsername != "alice" {
		t.Fatalf("管理员列表 owner_username 错误：%+v", adminList.Tasks)
	}
}

// TestTaskAPINodeVisibility 验证普通用户节点响应不含 running_tasks 键。
func TestTaskAPINodeVisibility(t *testing.T) {
	env := newTaskTestEnv(t)
	aliceClient := env.newClient()
	bobClient := env.newClient()
	env.register(aliceClient, "alice", "")
	env.register(bobClient, "bob", "")

	resp, data := env.do(aliceClient, http.MethodPost, "/api/tasks", map[string]any{
		"name": "alice-job", "gpu_count": 4,
	})
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("提交任务失败：status=%d body=%s", resp.StatusCode, data)
	}

	resp, data = env.do(bobClient, http.MethodGet, "/api/nodes", nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("bob 查询节点失败：status=%d body=%s", resp.StatusCode, data)
	}
	var bobNodes struct {
		Nodes []map[string]json.RawMessage `json:"nodes"`
	}
	if err := json.Unmarshal(data, &bobNodes); err != nil {
		t.Fatalf("解析节点视图失败：%v", err)
	}
	for _, node := range bobNodes.Nodes {
		if _, exists := node["running_tasks"]; exists {
			t.Fatalf("普通用户节点视图不应包含 running_tasks：%s", data)
		}
	}
}

// TestTaskAPIValidationAndErrors 覆盖 400/401/403/404 与 CSRF。
func TestTaskAPIValidationAndErrors(t *testing.T) {
	env := newTaskTestEnv(t)
	client := env.newClient()
	env.register(client, "alice", "")

	resp, data := env.do(client, http.MethodPost, "/api/tasks", map[string]any{
		"name": "too-large", "gpu_count": 5,
	})
	taskTestRequireError(t, resp, data, http.StatusBadRequest, "INVALID_GPU_COUNT")

	resp, data = env.do(client, http.MethodPost, "/api/tasks", map[string]any{
		"name": "   ", "gpu_count": 1,
	})
	taskTestRequireError(t, resp, data, http.StatusBadRequest, "INVALID_NAME")

	resp, data = env.do(client, http.MethodPost, "/api/tasks", map[string]any{
		"name": "bad-duration", "gpu_count": 1, "duration_sec": 0,
	})
	taskTestRequireError(t, resp, data, http.StatusBadRequest, "INVALID_DURATION")

	resp, data = env.do(client, http.MethodGet, "/api/tasks/missing", nil)
	taskTestRequireError(t, resp, data, http.StatusNotFound, "TASK_NOT_FOUND")

	resp, data = env.do(client, http.MethodPost, "/api/tasks/missing/complete", map[string]any{})
	taskTestRequireError(t, resp, data, http.StatusNotFound, "TASK_NOT_FOUND")

	req, err := http.NewRequest(http.MethodPost, env.srv.URL+"/api/tasks", strings.NewReader("{not-json"))
	if err != nil {
		t.Fatalf("构造非法 JSON 请求失败：%v", err)
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err = client.Do(req)
	if err != nil {
		t.Fatalf("发送非法 JSON 请求失败：%v", err)
	}
	data, _ = io.ReadAll(resp.Body)
	resp.Body.Close()
	taskTestRequireError(t, resp, data, http.StatusBadRequest, "INVALID_JSON")

	anonymous := env.newClient()
	resp, data = env.do(anonymous, http.MethodGet, "/api/tasks", nil)
	taskTestRequireError(t, resp, data, http.StatusUnauthorized, "UNAUTHORIZED")

	// 已登录但缺少 Content-Type：CSRFGuard 应拒绝。
	req, err = http.NewRequest(http.MethodPost, env.srv.URL+"/api/tasks", strings.NewReader(`{"name":"x","gpu_count":1}`))
	if err != nil {
		t.Fatalf("构造 CSRF 请求失败：%v", err)
	}
	resp, err = client.Do(req)
	if err != nil {
		t.Fatalf("发送 CSRF 请求失败：%v", err)
	}
	data, _ = io.ReadAll(resp.Body)
	resp.Body.Close()
	taskTestRequireError(t, resp, data, http.StatusForbidden, "INVALID_ORIGIN")

	// 跨站 Origin：同样拒绝。
	req, err = http.NewRequest(http.MethodPost, env.srv.URL+"/api/tasks", strings.NewReader(`{"name":"x","gpu_count":1}`))
	if err != nil {
		t.Fatalf("构造跨站请求失败：%v", err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Origin", "http://evil.example")
	resp, err = client.Do(req)
	if err != nil {
		t.Fatalf("发送跨站请求失败：%v", err)
	}
	data, _ = io.ReadAll(resp.Body)
	resp.Body.Close()
	taskTestRequireError(t, resp, data, http.StatusForbidden, "INVALID_ORIGIN")
}

// TestTaskAPIDetailEvents 验证详情返回 SUBMITTED/SCHEDULED/COMPLETED 时间线。
func TestTaskAPIDetailEvents(t *testing.T) {
	env := newTaskTestEnv(t)
	client := env.newClient()
	env.register(client, "alice", "")

	resp, data := env.do(client, http.MethodPost, "/api/tasks", map[string]any{
		"name": "event-job", "gpu_count": 4,
	})
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("提交任务失败：status=%d body=%s", resp.StatusCode, data)
	}
	task := taskTestDecodeTask(t, data)

	env.clk.Advance(time.Second)
	resp, data = env.do(client, http.MethodPost, "/api/tasks/"+task.ID+"/complete", map[string]any{})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("完成任务失败：status=%d body=%s", resp.StatusCode, data)
	}

	resp, data = env.do(client, http.MethodGet, "/api/tasks/"+task.ID, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("查询详情失败：status=%d body=%s", resp.StatusCode, data)
	}
	detail := taskTestDecodeTask(t, data)
	if detail.OwnerUsername != "alice" {
		t.Fatalf("详情 owner_username 错误：%q", detail.OwnerUsername)
	}

	var types []string
	for _, event := range detail.Events {
		types = append(types, event.Type)
		if _, err := time.Parse(time.RFC3339, event.CreatedAt); err != nil {
			t.Fatalf("事件 created_at 不是 RFC3339：%q", event.CreatedAt)
		}
	}
	want := []string{"SUBMITTED", "SCHEDULED", "COMPLETED"}
	if fmt.Sprint(types) != fmt.Sprint(want) {
		t.Fatalf("事件时间线错误：got=%v, want=%v", types, want)
	}
	if detail.Events[0].ActorUsername == nil || *detail.Events[0].ActorUsername != "alice" {
		t.Fatalf("SUBMITTED 事件 actor 应为 alice：%+v", detail.Events[0])
	}
	if detail.Events[1].ActorID != nil {
		t.Fatalf("SCHEDULED 事件应为系统操作：%+v", detail.Events[1])
	}
	if detail.Events[2].ActorUsername == nil || *detail.Events[2].ActorUsername != "alice" {
		t.Fatalf("COMPLETED 事件 actor 应为 alice：%+v", detail.Events[2])
	}
}

// TestTaskAPISubmitIdempotencyKey 验证提交幂等键的 HTTP 语义。
func TestTaskAPISubmitIdempotencyKey(t *testing.T) {
	env := newTaskTestEnv(t)
	client := env.newClient()
	env.register(client, "idemuser", "")

	body := map[string]any{"name": "same-name", "gpu_count": 1}
	key := map[string]string{"Idempotency-Key": "key-1"}

	resp, data := env.doWithHeaders(client, http.MethodPost, "/api/tasks", body, key)
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("首次提交状态码 = %d，期望 201（body=%s）", resp.StatusCode, data)
	}
	if got := resp.Header.Get("Idempotent-Replay"); got != "" {
		t.Fatalf("首次提交不应带 Idempotent-Replay，实际 %q", got)
	}
	first := taskTestDecodeTask(t, data)

	resp, data = env.doWithHeaders(client, http.MethodPost, "/api/tasks", body, key)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("重放状态码 = %d，期望 200（body=%s）", resp.StatusCode, data)
	}
	if got := resp.Header.Get("Idempotent-Replay"); got != "true" {
		t.Fatalf("重放应带 Idempotent-Replay: true，实际 %q", got)
	}
	replay := taskTestDecodeTask(t, data)
	if replay.ID != first.ID {
		t.Fatalf("重放返回了不同任务：got=%s want=%s", replay.ID, first.ID)
	}

	resp, data = env.do(client, http.MethodGet, "/api/tasks", nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("任务列表状态码 = %d，期望 200（body=%s）", resp.StatusCode, data)
	}
	var list struct {
		Tasks []taskTestTask `json:"tasks"`
	}
	if err := json.Unmarshal(data, &list); err != nil {
		t.Fatalf("解析任务列表失败：%v（body=%s）", err, data)
	}
	if len(list.Tasks) != 1 {
		t.Fatalf("重放后任务数 = %d，期望 1", len(list.Tasks))
	}

	resp, data = env.doWithHeaders(client, http.MethodPost, "/api/tasks",
		map[string]any{"name": "same-name", "gpu_count": 2}, key)
	taskTestRequireError(t, resp, data, http.StatusConflict, "IDEMPOTENCY_KEY_REUSED")

	resp, data = env.doWithHeaders(client, http.MethodPost, "/api/tasks", body,
		map[string]string{"Idempotency-Key": "key-2"})
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("不同 key 状态码 = %d，期望 201（body=%s）", resp.StatusCode, data)
	}
	second := taskTestDecodeTask(t, data)
	if second.ID == first.ID {
		t.Fatalf("不同 key 应创建新任务，实际复用了 %s", first.ID)
	}

	resp, data = env.doWithHeaders(client, http.MethodPost, "/api/tasks", body,
		map[string]string{"Idempotency-Key": "bad key!"})
	taskTestRequireError(t, resp, data, http.StatusBadRequest, "INVALID_IDEMPOTENCY_KEY")
}
