package service_test

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"path/filepath"
	"testing"
	"time"

	"github.com/Liyu199808/compu-platform/internal/clock"
	"github.com/Liyu199808/compu-platform/internal/config"
	"github.com/Liyu199808/compu-platform/internal/domain"
	"github.com/Liyu199808/compu-platform/internal/executor"
	"github.com/Liyu199808/compu-platform/internal/scheduler"
	"github.com/Liyu199808/compu-platform/internal/service"
	"github.com/Liyu199808/compu-platform/internal/store"

	"github.com/google/uuid"
)

// sha256Hex 生成会话 token 的存储哈希。
// CreateUserWithSession 原样保存 TokenHash，AuthService.Authenticate 才做 SHA-256。
func sha256Hex(raw string) string {
	sum := sha256.Sum256([]byte(raw))
	return hex.EncodeToString(sum[:])
}

func mustOpenStore(t *testing.T, path string) *store.DB {
	t.Helper()

	db, err := store.Open(path)
	if err != nil {
		t.Fatalf("打开数据库 %s 失败：%v", path, err)
	}
	return db
}

// newTaskEnvOn 用指定数据库与 FakeClock 重建 taskEnv，用于模拟重启后的新进程。
func newTaskEnvOn(t *testing.T, db *store.DB, clk *clock.FakeClock) *taskEnv {
	t.Helper()

	sched := scheduler.New(db, clk)
	return &taskEnv{
		t:     t,
		db:    db,
		clk:   clk,
		sched: sched,
		svc:   service.NewTaskService(db, sched, clk),
		ctx:   context.Background(),
	}
}

// newUserWithRawSession 创建用户，并写入一个可用 rawToken 认证的会话。
func (e *taskEnv) newUserWithRawSession(username, rawToken string) *domain.User {
	e.t.Helper()

	now := e.clk.Now()
	user := domain.User{
		ID:           uuid.NewString(),
		Username:     username,
		PasswordHash: "test-hash",
		Role:         domain.RoleUser,
		CreatedAt:    now,
	}
	session := domain.Session{
		TokenHash:  sha256Hex(rawToken),
		UserID:     user.ID,
		CreatedAt:  now,
		ExpiresAt:  now.Add(24 * time.Hour),
		LastSeenAt: now,
	}
	created, err := e.db.CreateUserWithSession(e.ctx, user, session)
	if err != nil {
		e.t.Fatalf("创建带会话的测试用户失败：%v", err)
	}
	if !created {
		e.t.Fatalf("测试用户名重复：%s", username)
	}
	return &user
}

// TestRecoveryServiceRestart 对应 DESIGN §6.4：
// 关闭并重开同一数据库后，RUNNING 保留、QUEUED 被调度、到期任务由首轮 tick 补完成，
// session 仍然有效。
func TestRecoveryServiceRestart(t *testing.T) {
	path := filepath.Join(t.TempDir(), "recovery.db")
	ctx := context.Background()

	base := taskTestBaseTime
	preservedStart := base.Add(-5 * time.Second)
	overdueStart := base.Add(-11 * time.Second)
	overdueDuration := 10
	const rawToken = "recovery-raw-token"

	// ---- 崩溃前 ----
	db1 := mustOpenStore(t, path)
	if err := db1.UpsertNodes(ctx, []domain.Node{
		{Name: "node-a", TotalGPUs: 4},
		{Name: "node-b", TotalGPUs: 2},
	}); err != nil {
		t.Fatalf("写入测试节点失败：%v", err)
	}

	clk1 := clock.NewFakeClock(base)
	env1 := newTaskEnvOn(t, db1, clk1)
	alice := env1.newUserWithRawSession("recovery_alice", rawToken)

	preserved := env1.seedRunningTask(alice, "preserved", 1, "node-b", preservedStart, nil)
	overdue := env1.seedRunningTask(alice, "overdue", 4, "node-a", overdueStart, &overdueDuration)
	waiting := env1.seedTask(alice, "waiting", 4, domain.TaskQueued)

	if err := db1.Close(); err != nil {
		t.Fatalf("关闭崩溃前数据库失败：%v", err)
	}

	// ---- 重启后 ----
	db2 := mustOpenStore(t, path)
	t.Cleanup(func() {
		if err := db2.Close(); err != nil {
			t.Errorf("关闭重启后数据库失败：%v", err)
		}
	})

	clk2 := clock.NewFakeClock(base)
	env2 := newTaskEnvOn(t, db2, clk2)
	exec := executor.New(db2, env2.svc.CompleteSystem, clk2)

	// 首轮调度：node-a 被 overdue 占满、node-b 只剩 1 卡，4 卡的 waiting 仍放不下。
	scheduled, err := env2.sched.RunOnce(ctx)
	if err != nil {
		t.Fatalf("重启后首轮调度失败：%v", err)
	}
	if scheduled != 0 {
		t.Fatalf("重启后首轮调度数量不匹配：got=%d, want=0", scheduled)
	}

	// 首轮 tick 补完成到期任务；CompleteSystem 内部会再调度一次。
	if err := exec.Tick(ctx); err != nil {
		t.Fatalf("重启后首轮 executor tick 失败：%v", err)
	}
	// 再跑一轮，验证补完成与调度都是幂等的。
	if err := exec.Tick(ctx); err != nil {
		t.Fatalf("第二轮 executor tick 失败：%v", err)
	}
	if _, err := env2.sched.RunOnce(ctx); err != nil {
		t.Fatalf("重启后收尾调度失败：%v", err)
	}

	// RUNNING 任务在重启后原样保留。
	preservedView, err := env2.svc.Get(ctx, alice, preserved.ID)
	if err != nil {
		t.Fatalf("读取保留任务失败：%v", err)
	}
	requireTaskStatus(t, preservedView, domain.TaskRunning)
	requireNode(t, preservedView, "node-b")
	if preservedView.Task.StartedAt == nil || !preservedView.Task.StartedAt.Equal(preservedStart) {
		t.Fatalf("RUNNING 任务的 started_at 未保留：got=%v, want=%v", preservedView.Task.StartedAt, preservedStart)
	}
	if preservedView.Task.FinishedAt != nil {
		t.Fatalf("RUNNING 任务不应有 finished_at：%v", preservedView.Task.FinishedAt)
	}

	// 到期任务在首轮 tick 被补完成，且只有一条 COMPLETED 事件。
	overdueView, err := env2.svc.Get(ctx, alice, overdue.ID)
	if err != nil {
		t.Fatalf("读取到期任务失败：%v", err)
	}
	requireTaskStatus(t, overdueView, domain.TaskCompleted)
	if overdueView.Task.FinishedAt == nil {
		t.Fatal("补完成后 finished_at 应已写入")
	}
	if got := env2.countEvents(overdue.ID, "COMPLETED"); got != 1 {
		t.Fatalf("COMPLETED 事件数不匹配：got=%d, want=1", got)
	}

	// QUEUED 任务在资源释放后被调度到 node-a。
	waitingView, err := env2.svc.Get(ctx, alice, waiting.ID)
	if err != nil {
		t.Fatalf("读取排队任务失败：%v", err)
	}
	requireTaskStatus(t, waitingView, domain.TaskRunning)
	requireNode(t, waitingView, "node-a")
	if waitingView.Task.StartedAt == nil || !waitingView.Task.StartedAt.Equal(base) {
		t.Fatalf("排队任务的 started_at 不匹配：got=%v, want=%v", waitingView.Task.StartedAt, base)
	}

	cluster, err := env2.svc.Cluster(ctx)
	if err != nil {
		t.Fatalf("查询集群汇总失败：%v", err)
	}
	if cluster.TotalGPUs != 6 || cluster.UsedGPUs != 5 || cluster.FreeGPUs != 1 ||
		cluster.Queued != 0 || cluster.Running != 2 {
		t.Fatalf("重启后集群汇总不匹配：%+v", cluster)
	}

	if got := queryInt(t, db2, `SELECT COALESCE(SUM(gpu_count),0) FROM tasks WHERE status='RUNNING'`); got != 5 {
		t.Fatalf("RUNNING GPU 总和 不匹配：got=%d, want=5", got)
	}
	if got := queryInt(t, db2, `SELECT COUNT(*) FROM tasks WHERE status='RUNNING'`); got != 2 {
		t.Fatalf("RUNNING 任务数不匹配：got=%d, want=2", got)
	}
	if got := queryInt(t, db2, `SELECT COUNT(*) FROM tasks WHERE status='QUEUED'`); got != 0 {
		t.Fatalf("QUEUED 任务数不匹配：got=%d, want=0", got)
	}
	assertRunningInvariants(t, db2)

	// session 持久化：重启后仍能用原 token 认证。
	authSvc := service.NewAuthService(db2, &config.Config{
		BcryptCost: 4,
		SessionTTL: 168 * time.Hour,
	}, clk2)
	user, err := authSvc.Authenticate(ctx, rawToken)
	if err != nil {
		t.Fatalf("重启后 session 认证失败：%v", err)
	}
	if user.ID != alice.ID {
		t.Fatalf("重启后 session 用户不匹配：got=%s, want=%s", user.ID, alice.ID)
	}
	if _, err := authSvc.Authenticate(ctx, "wrong-token"); err == nil {
		t.Fatal("错误 token 不应通过认证")
	} else {
		requireDomainCode(t, err, "UNAUTHORIZED")
	}
}
