package api_test

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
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
	"github.com/Liyu199808/compu-platform/internal/eventhub"
	"github.com/Liyu199808/compu-platform/internal/notifier"
	"github.com/Liyu199808/compu-platform/internal/store"
	"github.com/Liyu199808/compu-platform/internal/testutil"
)

type sseTestEnv struct {
	t   *testing.T
	srv *httptest.Server
	db  *store.DB
	hub *eventhub.Hub
}

func newSSETestEnv(t *testing.T) *sseTestEnv {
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
	hub := eventhub.NewHub()
	completionNotifier := notifier.NewCompositeNotifier(hub, nil, slog.New(slog.NewTextHandler(io.Discard, nil)))
	clk := clock.NewFakeClock(taskTestClockStart)

	srv, _ := testutil.NewTestRouter(t, &api.Deps{
		Config:   cfg,
		Store:    db,
		Clock:    clk,
		Events:   hub,
		Notifier: completionNotifier,
	})

	return &sseTestEnv{t: t, srv: srv, db: db, hub: hub}
}

func (e *sseTestEnv) newClient() *http.Client {
	e.t.Helper()

	jar, err := cookiejar.New(nil)
	if err != nil {
		e.t.Fatalf("创建 cookie jar 失败：%v", err)
	}
	return &http.Client{Jar: jar, Timeout: 5 * time.Second}
}

func (e *sseTestEnv) register(client *http.Client, username, invite string) string {
	e.t.Helper()

	body := map[string]any{"username": username, "password": "password123"}
	if invite != "" {
		body["admin_invite_code"] = invite
	}
	data, _ := json.Marshal(body)

	req, err := http.NewRequest(http.MethodPost, e.srv.URL+"/api/auth/register", bytes.NewReader(data))
	if err != nil {
		e.t.Fatalf("构造注册请求失败：%v", err)
	}
	req.Header.Set("Content-Type", "application/json")

	resp, err := client.Do(req)
	if err != nil {
		e.t.Fatalf("注册 %q 失败：%v", username, err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusCreated {
		e.t.Fatalf("注册 %q 失败：status=%d body=%s", username, resp.StatusCode, raw)
	}

	var user struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(raw, &user); err != nil || user.ID == "" {
		e.t.Fatalf("解析注册响应失败：%v body=%s", err, raw)
	}
	return user.ID
}

func (e *sseTestEnv) createTask(client *http.Client, name string, gpu int) string {
	e.t.Helper()

	data, _ := json.Marshal(map[string]any{"name": name, "gpu_count": gpu})
	req, err := http.NewRequest(http.MethodPost, e.srv.URL+"/api/tasks", bytes.NewReader(data))
	if err != nil {
		e.t.Fatalf("构造提交请求失败：%v", err)
	}
	req.Header.Set("Content-Type", "application/json")

	resp, err := client.Do(req)
	if err != nil {
		e.t.Fatalf("提交任务失败：%v", err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusCreated {
		e.t.Fatalf("提交任务失败：status=%d body=%s", resp.StatusCode, raw)
	}

	var task struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(raw, &task); err != nil || task.ID == "" {
		e.t.Fatalf("解析任务响应失败：%v body=%s", err, raw)
	}
	return task.ID
}

func (e *sseTestEnv) completeTask(client *http.Client, taskID string) {
	e.t.Helper()

	req, err := http.NewRequest(http.MethodPost, e.srv.URL+"/api/tasks/"+taskID+"/complete", strings.NewReader("{}"))
	if err != nil {
		e.t.Fatalf("构造完成请求失败：%v", err)
	}
	req.Header.Set("Content-Type", "application/json")

	resp, err := client.Do(req)
	if err != nil {
		e.t.Fatalf("完成任务失败：%v", err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK {
		e.t.Fatalf("完成任务失败：status=%d body=%s", resp.StatusCode, raw)
	}
}

type sseStream struct {
	reader *bufio.Reader
	body   io.ReadCloser
	cancel context.CancelFunc
}

// subscribe 打开 SSE 连接并等待服务端写出 `: connected`，确保 Hub 订阅已建立。
func (e *sseTestEnv) subscribe(client *http.Client) *sseStream {
	e.t.Helper()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, e.srv.URL+"/api/events", nil)
	if err != nil {
		cancel()
		e.t.Fatalf("构造 SSE 请求失败：%v", err)
	}

	// testutil 的 client 有 5s 总超时，会掐断 SSE；这里必须用 Timeout: 0。
	sseClient := &http.Client{Jar: client.Jar, Timeout: 0}
	resp, err := sseClient.Do(req)
	if err != nil {
		cancel()
		e.t.Fatalf("建立 SSE 连接失败：%v", err)
	}
	if resp.StatusCode != http.StatusOK {
		raw, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		cancel()
		e.t.Fatalf("SSE 连接状态码不符：status=%d body=%s", resp.StatusCode, raw)
	}

	stream := &sseStream{reader: bufio.NewReader(resp.Body), body: resp.Body, cancel: cancel}
	e.t.Cleanup(func() {
		cancel()
		_ = resp.Body.Close()
	})
	stream.waitConnected(e.t)
	return stream
}

func (s *sseStream) waitConnected(t *testing.T) {
	t.Helper()

	for {
		line, err := s.reader.ReadString('\n')
		if err != nil {
			t.Fatalf("等待 SSE connected 标记失败：%v", err)
		}
		if strings.TrimSpace(line) == ": connected" {
			// 消费帧尾空行，保证后续读取从事件边界开始；
			// 否则关闭连接的断言会先读到这个空行。
			if _, err := s.reader.ReadString('\n'); err != nil {
				t.Fatalf("消费 connected 帧尾失败：%v", err)
			}
			return
		}
	}
}

// nextEvent 读取下一个命名事件；注释行（心跳）会被忽略。
func (s *sseStream) nextEvent(t *testing.T) (event, data string) {
	t.Helper()

	var evType, evData string
	for {
		line, err := s.reader.ReadString('\n')
		if err != nil {
			t.Fatalf("读取 SSE 事件失败：%v", err)
		}
		line = strings.TrimRight(line, "\r\n")
		switch {
		case line == "":
			if evType != "" || evData != "" {
				return evType, evData
			}
		case strings.HasPrefix(line, ":"):
			// 注释/心跳。
		case strings.HasPrefix(line, "event: "):
			evType = strings.TrimPrefix(line, "event: ")
		case strings.HasPrefix(line, "data: "):
			evData = strings.TrimPrefix(line, "data: ")
		}
	}
}

func (s *sseStream) waitForTaskEvent(t *testing.T, taskID, status string) {
	t.Helper()

	for {
		evType, data := s.nextEvent(t)
		if evType != eventhub.TypeTaskUpdated {
			continue
		}
		var payload struct {
			ID     string `json:"id"`
			Status string `json:"status"`
		}
		if err := json.Unmarshal([]byte(data), &payload); err != nil {
			continue
		}
		if payload.ID == taskID && payload.Status == status {
			return
		}
	}
}

func TestEventsRequiresAuth(t *testing.T) {
	env := newSSETestEnv(t)

	resp, err := (&http.Client{Timeout: 5 * time.Second}).Get(env.srv.URL + "/api/events")
	if err != nil {
		t.Fatalf("请求 SSE 失败：%v", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusUnauthorized {
		raw, _ := io.ReadAll(resp.Body)
		t.Fatalf("未登录应返回 401：status=%d body=%s", resp.StatusCode, raw)
	}
}

func TestEventsFiltersByOwnerAndRole(t *testing.T) {
	env := newSSETestEnv(t)

	aliceClient := env.newClient()
	aliceID := env.register(aliceClient, "alice", "")
	bobClient := env.newClient()
	env.register(bobClient, "bob", "")
	adminClient := env.newClient()
	env.register(adminClient, "admin", taskTestAdminInvite)

	aliceStream := env.subscribe(aliceClient)
	bobStream := env.subscribe(bobClient)
	adminStream := env.subscribe(adminClient)

	env.hub.Publish(eventhub.NewTaskUpdatedEvent(aliceID, eventhub.TaskUpdatedPayload{
		ID: "direct-task", Name: "direct", GPUCount: 1, Status: string(domain.TaskRunning), OwnerID: aliceID,
	}))
	env.hub.Publish(eventhub.NewClusterUpdatedEvent(eventhub.ClusterUpdatedPayload{Queued: 1, Running: 1, UsedGPUs: 1, TotalGPUs: 6}))

	// 普通用户 B 只应收到广播事件。
	if evType, _ := bobStream.nextEvent(t); evType != eventhub.TypeClusterUpdated {
		t.Fatalf("普通用户不应收到他人 task.updated，实际收到 %q", evType)
	}

	// owner A 与管理员都应收到 task.updated，再收到 cluster.updated。
	for name, stream := range map[string]*sseStream{"alice": aliceStream, "admin": adminStream} {
		evType, data := stream.nextEvent(t)
		if evType != eventhub.TypeTaskUpdated {
			t.Fatalf("%s 应先收到 task.updated，实际为 %q", name, evType)
		}
		var payload eventhub.TaskUpdatedPayload
		if err := json.Unmarshal([]byte(data), &payload); err != nil {
			t.Fatalf("%s 的 task.updated payload 解析失败：%v", name, err)
		}
		if payload.ID != "direct-task" || payload.OwnerID != aliceID {
			t.Fatalf("%s 收到的 payload 不符：%+v", name, payload)
		}
		if evType, _ := stream.nextEvent(t); evType != eventhub.TypeClusterUpdated {
			t.Fatalf("%s 应随后收到 cluster.updated，实际为 %q", name, evType)
		}
	}
}

func TestEventsReceivesTaskCompletion(t *testing.T) {
	env := newSSETestEnv(t)

	aliceClient := env.newClient()
	env.register(aliceClient, "alice", "")
	stream := env.subscribe(aliceClient)

	taskID := env.createTask(aliceClient, "train", 1)
	stream.waitForTaskEvent(t, taskID, string(domain.TaskRunning))

	env.completeTask(aliceClient, taskID)
	stream.waitForTaskEvent(t, taskID, string(domain.TaskCompleted))
}

// TestEventsClosedOnLogout 验证服务端强制下线：
// 登出后该 session 的 SSE 必须立即断开，避免“REST 已 401、SSE 仍在推”。
func TestEventsClosedOnLogout(t *testing.T) {
	env := newSSETestEnv(t)

	client := env.newClient()
	env.register(client, "alice", "")
	stream := env.subscribe(client)

	req, err := http.NewRequest(http.MethodPost, env.srv.URL+"/api/auth/logout", strings.NewReader("{}"))
	if err != nil {
		t.Fatalf("构造登出请求失败：%v", err)
	}
	req.Header.Set("Content-Type", "application/json")

	resp, err := client.Do(req)
	if err != nil {
		t.Fatalf("登出失败：%v", err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusNoContent {
		t.Fatalf("登出状态码 = %d，期望 204", resp.StatusCode)
	}

	// handler 返回后连接应关闭；读操作会在超时前得到 EOF/错误。
	done := make(chan error, 1)
	go func() {
		_, readErr := stream.reader.ReadString('\n')
		done <- readErr
	}()

	select {
	case readErr := <-done:
		if readErr == nil {
			t.Fatal("登出后 SSE 应已关闭，但仍在返回数据")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("登出后 SSE 未在 2s 内关闭")
	}
}
