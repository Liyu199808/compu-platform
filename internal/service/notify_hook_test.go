package service_test

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/Liyu199808/compu-platform/internal/clock"
	"github.com/Liyu199808/compu-platform/internal/domain"
	"github.com/Liyu199808/compu-platform/internal/eventhub"
	"github.com/Liyu199808/compu-platform/internal/notifier"
	"github.com/Liyu199808/compu-platform/internal/scheduler"
	"github.com/Liyu199808/compu-platform/internal/service"
	"github.com/Liyu199808/compu-platform/internal/store"
	"github.com/Liyu199808/compu-platform/internal/testutil"

	"github.com/google/uuid"
)

type recordingNotifier struct {
	mu    sync.Mutex
	calls []domain.Task
	users []domain.User
}

func (r *recordingNotifier) TaskCompleted(_ context.Context, task domain.Task, user domain.User) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.calls = append(r.calls, task)
	r.users = append(r.users, user)
}

func (r *recordingNotifier) count() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.calls)
}

func (r *recordingNotifier) recordedUsers() []domain.User {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]domain.User(nil), r.users...)
}

// failingUserReader 让 UserByID 失败，用于验证“查用户失败仍要发站内事件”。
type failingUserReader struct {
	*store.DB
}

func (failingUserReader) UserByID(context.Context, string) (domain.User, error) {
	return domain.User{}, errors.New("用户不存在")
}

type notifyEnv struct {
	t    *testing.T
	db   *store.DB
	clk  *clock.FakeClock
	sub  *eventhub.Subscriber
	svc  *service.TaskService
	ctx  context.Context
	user *domain.User
}

type notifyEnvOptions struct {
	notifier notifier.Notifier
	reader   func(*store.DB) service.NotificationReader
}

func newNotifyEnv(t *testing.T, opts notifyEnvOptions) *notifyEnv {
	t.Helper()

	db := testutil.NewTestStore(t)
	ctx := context.Background()
	if err := db.UpsertNodes(ctx, []domain.Node{
		{Name: "node-a", TotalGPUs: 4},
		{Name: "node-b", TotalGPUs: 2},
	}); err != nil {
		t.Fatalf("写入测试节点失败：%v", err)
	}

	reader := service.NotificationReader(db)
	if opts.reader != nil {
		reader = opts.reader(db)
	}

	hub := eventhub.NewHub()
	hook := service.NewNotifyHook(reader, hub, opts.notifier)
	decorated := service.WithNotifications(db, hook)

	// scheduler 与 service 必须共用同一个 FakeClock，避免时间漂移。
	clk := clock.NewFakeClock(taskTestBaseTime)
	sched := scheduler.New(decorated, clk)
	svc := service.NewTaskService(decorated, sched, clk)

	e := &notifyEnv{
		t:   t,
		db:  db,
		clk: clk,
		// 管理员订阅者能看到所有事件，便于统一收集。
		sub: hub.Subscribe("observer", domain.RoleAdmin),
		svc: svc,
		ctx: ctx,
	}
	t.Cleanup(e.sub.Close)
	return e
}

func (e *notifyEnv) newUser(username string) *domain.User {
	e.t.Helper()

	now := e.clk.Now()
	email := username + "@example.com"
	user := &domain.User{
		ID:           uuid.NewString(),
		Username:     username,
		PasswordHash: "test-hash",
		Role:         domain.RoleUser,
		Email:        &email,
		EmailNotify:  true,
		CreatedAt:    now,
	}
	session := domain.Session{
		TokenHash:  "token-" + username,
		UserID:     user.ID,
		CreatedAt:  now,
		ExpiresAt:  now.Add(24 * time.Hour),
		LastSeenAt: now,
	}
	created, err := e.db.CreateUserWithSession(e.ctx, *user, session)
	if err != nil {
		e.t.Fatalf("创建测试用户失败：%v", err)
	}
	if !created {
		e.t.Fatalf("测试用户名重复：%s", username)
	}
	return user
}

func (e *notifyEnv) submit(user *domain.User, name string, gpu int) *service.TaskView {
	e.t.Helper()

	e.clk.Advance(time.Second)
	view, err := e.svc.Submit(e.ctx, user, service.SubmitInput{Name: name, GPUCount: gpu})
	if err != nil {
		e.t.Fatalf("提交任务 %q 失败：%v", name, err)
	}
	return view
}

// drainEvents 取出当前已缓冲的全部事件（Publish 为非阻塞写，测试可安全排空）。
func (e *notifyEnv) drainEvents() []eventhub.Event {
	var out []eventhub.Event
	for {
		select {
		case ev := <-e.sub.Events():
			out = append(out, ev)
		default:
			return out
		}
	}
}

func taskPayloads(events []eventhub.Event) []eventhub.TaskUpdatedPayload {
	var out []eventhub.TaskUpdatedPayload
	for _, ev := range events {
		if ev.Type != eventhub.TypeTaskUpdated {
			continue
		}
		if payload, ok := ev.Payload.(eventhub.TaskUpdatedPayload); ok {
			out = append(out, payload)
		}
	}
	return out
}

func hasClusterEvent(events []eventhub.Event) bool {
	for _, ev := range events {
		if ev.Type == eventhub.TypeClusterUpdated {
			return true
		}
	}
	return false
}

func TestNotifyHookCompleteExactlyOnceAndCancelSilent(t *testing.T) {
	rec := &recordingNotifier{}
	env := newNotifyEnv(t, notifyEnvOptions{notifier: rec})
	env.user = env.newUser("alice")

	view := env.submit(env.user, "job", 1)
	if view.Task.Status != domain.TaskRunning {
		t.Fatalf("任务应已调度为 RUNNING：got=%s", view.Task.Status)
	}

	submitted := env.drainEvents()
	payloads := taskPayloads(submitted)
	var sawQueued, sawRunning bool
	for _, p := range payloads {
		switch p.Status {
		case string(domain.TaskQueued):
			sawQueued = true
		case string(domain.TaskRunning):
			sawRunning = true
		}
	}
	if !sawQueued || !sawRunning {
		t.Fatalf("提交后应发布 QUEUED 与 RUNNING 事件：%+v", payloads)
	}
	if !hasClusterEvent(submitted) {
		t.Fatal("提交后应发布 cluster.updated")
	}

	if _, err := env.svc.Complete(env.ctx, env.user, view.Task.ID); err != nil {
		t.Fatalf("完成任务失败：%v", err)
	}
	if got := rec.count(); got != 1 {
		t.Fatalf("完成通知次数不符：got=%d want=1", got)
	}

	if _, err := env.svc.Complete(env.ctx, env.user, view.Task.ID); err != nil {
		t.Fatalf("重复完成应幂等成功：%v", err)
	}
	if got := rec.count(); got != 1 {
		t.Fatalf("重复完成不应重发通知：got=%d want=1", got)
	}

	second := env.submit(env.user, "job-2", 1)
	if _, err := env.svc.Cancel(env.ctx, env.user, second.Task.ID); err != nil {
		t.Fatalf("取消任务失败：%v", err)
	}
	if got := rec.count(); got != 1 {
		t.Fatalf("取消不应触发完成通知：got=%d want=1", got)
	}

	canceledEvents := env.drainEvents()
	var sawCanceled bool
	for _, p := range taskPayloads(canceledEvents) {
		if p.ID == second.Task.ID && p.Status == string(domain.TaskCanceled) {
			sawCanceled = true
		}
	}
	if !sawCanceled {
		t.Fatal("取消应发布 CANCELED 的 task.updated（只是不发完成通知）")
	}
}

func TestNotifyHookFallsBackWhenUserLookupFails(t *testing.T) {
	rec := &recordingNotifier{}
	env := newNotifyEnv(t, notifyEnvOptions{
		notifier: rec,
		reader:   func(db *store.DB) service.NotificationReader { return failingUserReader{DB: db} },
	})
	env.user = env.newUser("bob")

	view := env.submit(env.user, "job", 1)
	env.drainEvents()

	if _, err := env.svc.Complete(env.ctx, env.user, view.Task.ID); err != nil {
		t.Fatalf("完成任务失败：%v", err)
	}
	if got := rec.count(); got != 0 {
		t.Fatalf("查用户失败时不应调用通知器：got=%d", got)
	}

	var sawCompleted bool
	for _, p := range taskPayloads(env.drainEvents()) {
		if p.ID == view.Task.ID && p.Status == string(domain.TaskCompleted) {
			sawCompleted = true
		}
	}
	if !sawCompleted {
		t.Fatal("查用户失败时应回退为直接发布 COMPLETED 的 task.updated")
	}
}

func TestNotifyHookPublishesCompletedEventWithoutNotifier(t *testing.T) {
	env := newNotifyEnv(t, notifyEnvOptions{})
	env.user = env.newUser("carol")

	view := env.submit(env.user, "job", 1)
	env.drainEvents()

	if _, err := env.svc.Complete(env.ctx, env.user, view.Task.ID); err != nil {
		t.Fatalf("完成任务失败：%v", err)
	}

	var sawCompleted bool
	for _, p := range taskPayloads(env.drainEvents()) {
		if p.ID == view.Task.ID && p.Status == string(domain.TaskCompleted) {
			sawCompleted = true
		}
	}
	if !sawCompleted {
		t.Fatal("未配置通知器时也应发布 COMPLETED 的 task.updated")
	}
}

// TestNotifyHookEmailsOnlyTaskOwner 验证完成通知只使用任务 owner：
// 管理员完成他人任务时，通知器收到的是 owner，而不是管理员。
func TestNotifyHookEmailsOnlyTaskOwner(t *testing.T) {
	recorder := &recordingNotifier{}
	env := newNotifyEnv(t, notifyEnvOptions{notifier: recorder})

	owner := env.newUser("owner")
	view := env.submit(owner, "owner-task", 1)

	// actor 必须存在于 users 表（task_events.actor_id 有外键）；这里复用真实用户并提升角色。
	admin := env.newUser("admin")
	admin.Role = domain.RoleAdmin
	if _, err := env.svc.Complete(env.ctx, admin, view.Task.ID); err != nil {
		t.Fatalf("管理员完成任务失败：%v", err)
	}

	if got := recorder.count(); got != 1 {
		t.Fatalf("通知次数 = %d，期望 1", got)
	}
	users := recorder.recordedUsers()
	if len(users) != 1 || users[0].ID != owner.ID || users[0].Username != owner.Username {
		t.Fatalf("通知应只发给任务 owner，实际 %+v", users)
	}
}
