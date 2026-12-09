package store_test

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/Liyu199808/compu-platform/internal/domain"
	"github.com/Liyu199808/compu-platform/internal/store"
)

func openTestDB(t *testing.T) *store.DB {
	t.Helper()

	db, err := store.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatalf("打开测试数据库失败：%v", err)
	}
	t.Cleanup(func() {
		if err := db.Close(); err != nil {
			t.Errorf("关闭测试数据库失败：%v", err)
		}
	})
	return db
}

func queryStrings(t *testing.T, db *store.DB, query string) []string {
	t.Helper()

	rows, err := db.SQLDB().Query(query)
	if err != nil {
		t.Fatalf("查询失败：%v", err)
	}
	defer rows.Close()

	var out []string
	for rows.Next() {
		var v string
		if err := rows.Scan(&v); err != nil {
			t.Fatalf("扫描结果失败：%v", err)
		}
		out = append(out, v)
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("遍历结果失败：%v", err)
	}
	return out
}

func requireContainsAll(t *testing.T, got []string, want ...string) {
	t.Helper()

	set := make(map[string]struct{}, len(got))
	for _, v := range got {
		set[v] = struct{}{}
	}
	for _, v := range want {
		if _, ok := set[v]; !ok {
			t.Fatalf("缺少 %q；实际为 %v", v, got)
		}
	}
}

func TestOpenAppliesMigrations(t *testing.T) {
	db := openTestDB(t)

	requireContainsAll(t,
		queryStrings(t, db, `SELECT name FROM sqlite_master WHERE type = 'table'`),
		"users", "sessions", "nodes", "tasks", "task_events", "idempotency_keys", "schema_migrations",
	)
	requireContainsAll(t,
		queryStrings(t, db, `SELECT name FROM sqlite_master WHERE type = 'index' AND name LIKE 'idx_%'`),
		"idx_sessions_user",
		"idx_sessions_expires",
		"idx_tasks_owner_status_created",
		"idx_tasks_status_created",
		"idx_tasks_created",
		"idx_tasks_owner_created",
		"idx_tasks_terminal_finished",
		"idx_tasks_owner_terminal_finished",
		"idx_task_events_task",
		"idx_idempotency_created",
	)

	var count int
	if err := db.SQLDB().QueryRow(`SELECT COUNT(*) FROM schema_migrations`).Scan(&count); err != nil {
		t.Fatalf("查询迁移记录失败：%v", err)
	}
	if count != 3 {
		t.Fatalf("迁移记录数量错误：got=%d, want=3", count)
	}

	var version int
	if err := db.SQLDB().QueryRow(`SELECT MAX(version) FROM schema_migrations`).Scan(&version); err != nil {
		t.Fatalf("查询迁移版本失败：%v", err)
	}
	if version != 3 {
		t.Fatalf("迁移版本错误：got=%d, want=3", version)
	}
}

func TestOpenIsIdempotent(t *testing.T) {
	path := filepath.Join(t.TempDir(), "test.db")

	db1, err := store.Open(path)
	if err != nil {
		t.Fatalf("首次打开数据库失败：%v", err)
	}
	if err := db1.Close(); err != nil {
		t.Fatalf("关闭数据库失败：%v", err)
	}

	db2, err := store.Open(path)
	if err != nil {
		t.Fatalf("重复打开数据库失败：%v", err)
	}
	defer func() {
		_ = db2.Close()
	}()

	var count int
	if err := db2.SQLDB().QueryRow(`SELECT COUNT(*) FROM schema_migrations`).Scan(&count); err != nil {
		t.Fatalf("查询迁移记录失败：%v", err)
	}
	if count != 3 {
		t.Fatalf("重复迁移产生了多余记录：got=%d, want=3", count)
	}
}

func TestPing(t *testing.T) {
	db := openTestDB(t)
	if err := db.Ping(context.Background()); err != nil {
		t.Fatalf("Ping 失败：%v", err)
	}
}

func TestUpsertNodes(t *testing.T) {
	db := openTestDB(t)
	ctx := context.Background()

	err := db.UpsertNodes(ctx, []domain.Node{
		{Name: "node-a", TotalGPUs: 4},
		{Name: "node-b", TotalGPUs: 2},
	})
	if err != nil {
		t.Fatalf("首次 UpsertNodes 失败：%v", err)
	}

	rows, err := db.SQLDB().Query(`SELECT name, total_gpus, created_at FROM nodes ORDER BY name`)
	if err != nil {
		t.Fatalf("查询节点失败：%v", err)
	}
	defer rows.Close()

	type nodeRow struct {
		name      string
		total     int
		createdAt string
	}
	var got []nodeRow
	for rows.Next() {
		var row nodeRow
		if err := rows.Scan(&row.name, &row.total, &row.createdAt); err != nil {
			t.Fatalf("扫描节点失败：%v", err)
		}
		got = append(got, row)
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("遍历节点失败：%v", err)
	}
	if len(got) != 2 {
		t.Fatalf("节点数量错误：got=%d, want=2", len(got))
	}
	if got[0].name != "node-a" || got[0].total != 4 {
		t.Fatalf("node-a 配置错误：%+v", got[0])
	}
	if got[1].name != "node-b" || got[1].total != 2 {
		t.Fatalf("node-b 配置错误：%+v", got[1])
	}
	for _, row := range got {
		if _, err := time.Parse(time.RFC3339, row.createdAt); err != nil {
			t.Fatalf("节点 %s 的 created_at 不是 RFC3339：%q", row.name, row.createdAt)
		}
	}

	if err := db.UpsertNodes(ctx, []domain.Node{{Name: "node-a", TotalGPUs: 8}}); err != nil {
		t.Fatalf("重复 UpsertNodes 失败：%v", err)
	}

	var totalA, nodeCount int
	if err := db.SQLDB().QueryRow(`SELECT total_gpus FROM nodes WHERE name = 'node-a'`).Scan(&totalA); err != nil {
		t.Fatalf("查询 node-a 失败：%v", err)
	}
	if err := db.SQLDB().QueryRow(`SELECT COUNT(*) FROM nodes`).Scan(&nodeCount); err != nil {
		t.Fatalf("查询节点数量失败：%v", err)
	}
	if totalA != 8 {
		t.Fatalf("node-a 容量未更新：got=%d, want=8", totalA)
	}
	if nodeCount != 2 {
		t.Fatalf("upsert 产生了重复节点：got=%d, want=2", nodeCount)
	}
}

func TestUpsertNodesRejectsBelowRunning(t *testing.T) {
	db := openTestDB(t)
	ctx := context.Background()

	err := db.UpsertNodes(ctx, []domain.Node{
		{Name: "node-a", TotalGPUs: 8},
		{Name: "node-b", TotalGPUs: 2},
	})
	if err != nil {
		t.Fatalf("初始化节点失败：%v", err)
	}

	now := time.Now().UTC().Format(time.RFC3339)
	if _, err := db.SQLDB().Exec(
		`INSERT INTO users(id, username, password_hash, role, email_notify, created_at)
		 VALUES(?, ?, ?, ?, ?, ?)`,
		"u1", "alice", "hash", "USER", 0, now,
	); err != nil {
		t.Fatalf("插入测试用户失败：%v", err)
	}
	if _, err := db.SQLDB().Exec(
		`INSERT INTO tasks(id, owner_id, name, gpu_count, status, node_name, created_at, started_at)
		 VALUES(?, ?, ?, ?, ?, ?, ?, ?)`,
		"t1", "u1", "job", 4, "RUNNING", "node-a", now, now,
	); err != nil {
		t.Fatalf("插入 RUNNING 任务失败：%v", err)
	}

	err = db.UpsertNodes(ctx, []domain.Node{{Name: "node-a", TotalGPUs: 2}})
	if err == nil {
		t.Fatal("容量小于 RUNNING 占用时预期报错，实际成功")
	}

	var total int
	if err := db.SQLDB().QueryRow(`SELECT total_gpus FROM nodes WHERE name = 'node-a'`).Scan(&total); err != nil {
		t.Fatalf("查询 node-a 失败：%v", err)
	}
	if total != 8 {
		t.Fatalf("失败的 upsert 不应修改数据：got=%d, want=8", total)
	}
}
