package store_test

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"path/filepath"
	"testing"
	"time"

	"github.com/Liyu199808/compu-platform/internal/domain"
	"github.com/Liyu199808/compu-platform/internal/store"
)

func recoveryTokenHash(raw string) string {
	sum := sha256.Sum256([]byte(raw))
	return hex.EncodeToString(sum[:])
}

func recoveryQueryInt(t *testing.T, db *store.DB, query string, args ...any) int {
	t.Helper()

	var value int
	if err := db.SQLDB().QueryRowContext(context.Background(), query, args...).Scan(&value); err != nil {
		t.Fatalf("SQL 断言失败：%v（query=%s）", err, query)
	}
	return value
}

func recoveryOpenStore(t *testing.T, path string) *store.DB {
	t.Helper()

	db, err := store.Open(path)
	if err != nil {
		t.Fatalf("打开数据库 %s 失败：%v", path, err)
	}
	return db
}

func assertStoreRecoveryInvariants(t *testing.T, db *store.DB) {
	t.Helper()

	used := recoveryQueryInt(t, db, `SELECT COALESCE(SUM(gpu_count),0) FROM tasks WHERE status='RUNNING'`)
	total := recoveryQueryInt(t, db, `SELECT COALESCE(SUM(total_gpus),0) FROM nodes`)
	if used > total {
		t.Fatalf("全局超卖：RUNNING 占用 %d > 总容量 %d", used, total)
	}

	oversoldNodes := recoveryQueryInt(t, db, `
		SELECT COUNT(*) FROM (
			SELECT t.node_name, SUM(t.gpu_count) AS used, n.total_gpus
			FROM tasks t JOIN nodes n ON n.name = t.node_name
			WHERE t.status='RUNNING'
			GROUP BY t.node_name, n.total_gpus
			HAVING used > n.total_gpus
		)`)
	if oversoldNodes != 0 {
		t.Fatalf("存在超卖节点：%d 个", oversoldNodes)
	}

	if n := recoveryQueryInt(t, db,
		`SELECT COUNT(*) FROM tasks WHERE status='RUNNING' AND (node_name IS NULL OR started_at IS NULL)`,
	); n != 0 {
		t.Fatalf("不变量 2 失败：%d 个 RUNNING 任务缺少 node_name/started_at", n)
	}

	if n := recoveryQueryInt(t, db,
		`SELECT COUNT(*) FROM tasks WHERE status NOT IN ('QUEUED','RUNNING','COMPLETED','CANCELED')`,
	); n != 0 {
		t.Fatalf("存在非法状态任务：%d 条", n)
	}
}

// TestStoreRecoveryPersistsTasksEventsNodesSessions 验证关闭并重开数据库后，
// 任务、事件、节点与 session 全部持久化，且重开后仍可继续写入。
func TestStoreRecoveryPersistsTasksEventsNodesSessions(t *testing.T) {
	ctx := context.Background()
	base := time.Date(2026, 12, 7, 9, 0, 0, 0, time.UTC)
	path := filepath.Join(t.TempDir(), "recovery.db")
	rawToken := "store-recovery-token"

	user := domain.User{
		ID:           "user-alice",
		Username:     "alice",
		PasswordHash: "test-hash",
		Role:         domain.RoleUser,
		CreatedAt:    base,
	}
	session := domain.Session{
		TokenHash:  recoveryTokenHash(rawToken),
		UserID:     user.ID,
		CreatedAt:  base,
		ExpiresAt:  base.Add(time.Hour),
		LastSeenAt: base,
	}

	t1Node := "node-a"
	t1Started := base.Add(time.Second)
	t2Node := "node-b"
	t2Started := base.Add(3 * time.Second)
	duration := 60

	// ---- 写入阶段 ----
	db1 := recoveryOpenStore(t, path)
	if err := db1.UpsertNodes(ctx, []domain.Node{
		{Name: "node-a", TotalGPUs: 4},
		{Name: "node-b", TotalGPUs: 2},
	}); err != nil {
		t.Fatalf("写入节点失败：%v", err)
	}
	created, err := db1.CreateUserWithSession(ctx, user, session)
	if err != nil {
		t.Fatalf("创建用户与会话失败：%v", err)
	}
	if !created {
		t.Fatal("创建用户应返回 created=true")
	}

	actorID := user.ID
	t1 := domain.Task{
		ID:        "task-1",
		OwnerID:   user.ID,
		Name:      "persisted-running",
		GPUCount:  2,
		Status:    domain.TaskQueued,
		CreatedAt: base,
	}
	if err := db1.CreateTask(ctx, t1, domain.TaskEvent{
		TaskID: t1.ID, ActorID: &actorID, Type: "SUBMITTED", Detail: "seed", CreatedAt: base,
	}); err != nil {
		t.Fatalf("写入任务 t1 失败：%v", err)
	}
	applied, err := db1.ApplyTransition(ctx, domain.Transition{
		TaskID: t1.ID, From: domain.TaskQueued, To: domain.TaskRunning,
		NodeName: &t1Node, StartedAt: &t1Started,
		Event: domain.TaskEvent{TaskID: t1.ID, Type: "SCHEDULED", Detail: "scheduled", CreatedAt: t1Started},
	})
	if err != nil {
		t.Fatalf("任务 t1 调度转移失败：%v", err)
	}
	if !applied {
		t.Fatal("任务 t1 调度转移应生效")
	}

	t2 := domain.Task{
		ID:          "task-2",
		OwnerID:     user.ID,
		Name:        "persisted-due",
		GPUCount:    1,
		Status:      domain.TaskQueued,
		DurationSec: &duration,
		CreatedAt:   base,
	}
	if err := db1.CreateTask(ctx, t2, domain.TaskEvent{
		TaskID: t2.ID, ActorID: &actorID, Type: "SUBMITTED", Detail: "seed", CreatedAt: base,
	}); err != nil {
		t.Fatalf("写入任务 t2 失败：%v", err)
	}
	applied, err = db1.ApplyTransition(ctx, domain.Transition{
		TaskID: t2.ID, From: domain.TaskQueued, To: domain.TaskRunning,
		NodeName: &t2Node, StartedAt: &t2Started,
		Event: domain.TaskEvent{TaskID: t2.ID, Type: "SCHEDULED", Detail: "scheduled", CreatedAt: t2Started},
	})
	if err != nil {
		t.Fatalf("任务 t2 调度转移失败：%v", err)
	}
	if !applied {
		t.Fatal("任务 t2 调度转移应生效")
	}

	if err := db1.Close(); err != nil {
		t.Fatalf("关闭写入阶段数据库失败：%v", err)
	}

	// ---- 第一次重开：读持久化数据 ----
	db2 := recoveryOpenStore(t, path)

	if got := recoveryQueryInt(t, db2, `SELECT COUNT(*) FROM schema_migrations`); got != 2 {
		t.Fatalf("迁移记录数不匹配：got=%d, want=2", got)
	}
	if got := queryStrings(t, db2, `SELECT name || ':' || total_gpus FROM nodes ORDER BY name`); len(got) != 2 ||
		got[0] != "node-a:4" || got[1] != "node-b:2" {
		t.Fatalf("节点未持久化：%v", got)
	}

	loadedUser, err := db2.UserByID(ctx, user.ID)
	if err != nil {
		t.Fatalf("重开后查询用户失败：%v", err)
	}
	if loadedUser.Username != user.Username || loadedUser.Role != user.Role {
		t.Fatalf("用户未持久化：%+v", loadedUser)
	}

	loadedSession, err := db2.SessionByTokenHash(ctx, session.TokenHash)
	if err != nil {
		t.Fatalf("重开后查询会话失败：%v", err)
	}
	if loadedSession.UserID != user.ID || !loadedSession.ExpiresAt.Equal(session.ExpiresAt) {
		t.Fatalf("会话未持久化：%+v", loadedSession)
	}

	loadedT1, err := db2.GetTask(ctx, t1.ID)
	if err != nil {
		t.Fatalf("重开后查询任务 t1 失败：%v", err)
	}
	if loadedT1.Task.Status != domain.TaskRunning || loadedT1.Task.NodeName == nil ||
		*loadedT1.Task.NodeName != t1Node || loadedT1.Task.StartedAt == nil ||
		!loadedT1.Task.StartedAt.Equal(t1Started) {
		t.Fatalf("任务 t1 未按预期持久化：%+v", loadedT1.Task)
	}
	if loadedT1.Task.Name != t1.Name || loadedT1.Task.GPUCount != t1.GPUCount {
		t.Fatalf("任务 t1 基础字段未持久化：%+v", loadedT1.Task)
	}

	events, err := db2.ListEvents(ctx, t1.ID)
	if err != nil {
		t.Fatalf("重开后查询任务 t1 事件失败：%v", err)
	}
	if len(events) != 2 || events[0].Event.Type != "SUBMITTED" || events[1].Event.Type != "SCHEDULED" {
		t.Fatalf("任务 t1 事件顺序不匹配：%+v", events)
	}
	if events[0].ActorUsername == nil || *events[0].ActorUsername != "alice" {
		t.Fatalf("SUBMITTED 事件操作人不匹配：%+v", events[0])
	}
	if events[1].Event.ActorID != nil {
		t.Fatalf("SCHEDULED 系统事件不应有 actor_id：%+v", events[1])
	}

	stats, err := db2.ClusterStats(ctx)
	if err != nil {
		t.Fatalf("重开后查询集群汇总失败：%v", err)
	}
	if stats.TotalGPUs != 6 || stats.UsedGPUs != 3 || stats.Running != 2 || stats.Queued != 0 {
		t.Fatalf("集群汇总未持久化：%+v", stats)
	}

	free, err := db2.FreeGPUsByNode(ctx)
	if err != nil {
		t.Fatalf("重开后查询节点空闲量失败：%v", err)
	}
	if free["node-a"] != 2 || free["node-b"] != 1 {
		t.Fatalf("节点空闲量不匹配：%v", free)
	}

	due, err := db2.ListDueTasks(ctx, base.Add(64*time.Second))
	if err != nil {
		t.Fatalf("重开后查询到期任务失败：%v", err)
	}
	if len(due) != 1 || due[0].ID != t2.ID {
		t.Fatalf("到期任务不匹配：%+v", due)
	}

	if got := recoveryQueryInt(t, db2, `SELECT COUNT(*) FROM task_events`); got != 4 {
		t.Fatalf("事件总数不匹配：got=%d, want=4", got)
	}
	assertStoreRecoveryInvariants(t, db2)

	// ---- 重开后继续写：完成 t2 ----
	completedAt := base.Add(120 * time.Second)
	applied, err = db2.ApplyTransition(ctx, domain.Transition{
		TaskID: t2.ID, From: domain.TaskRunning, To: domain.TaskCompleted,
		FinishedAt: &completedAt,
		Event:      domain.TaskEvent{TaskID: t2.ID, Type: "COMPLETED", Detail: "done", CreatedAt: completedAt},
	})
	if err != nil {
		t.Fatalf("重开后完成任务 t2 失败：%v", err)
	}
	if !applied {
		t.Fatal("重开后完成任务 t2 应生效")
	}

	if err := db2.Close(); err != nil {
		t.Fatalf("关闭第一次重开数据库失败：%v", err)
	}

	// ---- 第二次重开：确认新写入也持久化 ----
	db3 := recoveryOpenStore(t, path)
	t.Cleanup(func() {
		if err := db3.Close(); err != nil {
			t.Errorf("关闭第二次重开数据库失败：%v", err)
		}
	})

	loadedT2, err := db3.GetTask(ctx, t2.ID)
	if err != nil {
		t.Fatalf("第二次重开后查询任务 t2 失败：%v", err)
	}
	if loadedT2.Task.Status != domain.TaskCompleted || loadedT2.Task.FinishedAt == nil ||
		!loadedT2.Task.FinishedAt.Equal(completedAt) {
		t.Fatalf("任务 t2 完成状态未持久化：%+v", loadedT2.Task)
	}

	t2Events, err := db3.ListEvents(ctx, t2.ID)
	if err != nil {
		t.Fatalf("第二次重开后查询任务 t2 事件失败：%v", err)
	}
	if len(t2Events) != 3 ||
		t2Events[0].Event.Type != "SUBMITTED" ||
		t2Events[1].Event.Type != "SCHEDULED" ||
		t2Events[2].Event.Type != "COMPLETED" {
		t.Fatalf("任务 t2 事件时间线不匹配：%+v", t2Events)
	}

	if _, err := db3.SessionByTokenHash(ctx, session.TokenHash); err != nil {
		t.Fatalf("第二次重开后会话丢失：%v", err)
	}
	assertStoreRecoveryInvariants(t, db3)
}
