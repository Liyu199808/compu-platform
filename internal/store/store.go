// Package store 是唯一接触 SQL 的层。
// T0 只提供打开数据库、迁移、健康检查与节点 upsert；
// 用户、会话、任务查询与 ApplyTransition 由后续任务在各自文件中补充。
package store

import (
	"context"
	"database/sql"
	"embed"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/Liyu199808/compu-platform/internal/domain"

	_ "modernc.org/sqlite"
)

//go:embed migrations/*.sql
var migrationFS embed.FS

// DB 是 store 层的具体实现。
type DB struct {
	db *sql.DB
}

// Store 是跨包共享的最小写契约。
// ApplyTransition 由 T4 在 internal/store/tasks.go 中实现；T0 只声明签名，
// 因此这里不做 var _ Store = (*DB)(nil) 的编译期断言。
type Store interface {
	Ping(ctx context.Context) error
	Close() error
	UpsertNodes(ctx context.Context, nodes []domain.Node) error
	ApplyTransition(ctx context.Context, tr domain.Transition) (bool, error)
}

// Open 打开（必要时创建）数据库，并应用尚未执行的迁移。
func Open(path string) (*DB, error) {
	if strings.TrimSpace(path) == "" {
		return nil, fmt.Errorf("数据库路径不能为空")
	}

	if path != ":memory:" {
		if dir := filepath.Dir(path); dir != "" && dir != "." {
			if err := os.MkdirAll(dir, 0o755); err != nil {
				return nil, fmt.Errorf("创建数据库目录失败：%w", err)
			}
		}
	}

	// modernc.org/sqlite 会解析查询参数并在每个新连接上应用 pragma。
	// 文件路径不加 file: 前缀，避免 URI 转义问题。
	dsn := path + "?_pragma=journal_mode(WAL)&_pragma=busy_timeout(5000)&_pragma=foreign_keys(1)&_txlock=immediate"
	if path == ":memory:" {
		dsn = "file::memory:?_pragma=busy_timeout(5000)&_pragma=foreign_keys(1)&_txlock=immediate"
	}

	sqlDB, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, fmt.Errorf("打开数据库失败：%w", err)
	}
	if path == ":memory:" {
		// 内存库的每个连接都是独立数据库，限制为单连接以免迁移“消失”。
		sqlDB.SetMaxOpenConns(1)
	}

	db := &DB{db: sqlDB}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	if err := db.Ping(ctx); err != nil {
		_ = sqlDB.Close()
		return nil, fmt.Errorf("连接数据库失败：%w", err)
	}
	if err := db.migrate(ctx); err != nil {
		_ = sqlDB.Close()
		return nil, err
	}
	return db, nil
}

// SQLDB 返回底层 *sql.DB，仅供测试做 SQL 断言或诊断使用。
// 业务代码不应绕过 store 层直接写库。
func (s *DB) SQLDB() *sql.DB {
	return s.db
}

// Ping 检查数据库连接是否可用。
func (s *DB) Ping(ctx context.Context) error {
	return s.db.PingContext(ctx)
}

// Close 关闭数据库连接。
func (s *DB) Close() error {
	return s.db.Close()
}

// migrate 按文件名中的数字版本顺序执行未应用的迁移。
func (s *DB) migrate(ctx context.Context) error {
	const bootstrap = `CREATE TABLE IF NOT EXISTS schema_migrations (
  version    INTEGER PRIMARY KEY,
  applied_at TEXT NOT NULL
)`
	if _, err := s.db.ExecContext(ctx, bootstrap); err != nil {
		return fmt.Errorf("初始化 schema_migrations 失败：%w", err)
	}

	paths, err := fs.Glob(migrationFS, "migrations/*.sql")
	if err != nil {
		return fmt.Errorf("枚举迁移文件失败：%w", err)
	}
	if len(paths) == 0 {
		return fmt.Errorf("未找到任何迁移文件")
	}

	type migration struct {
		version int
		path    string
	}
	migrations := make([]migration, 0, len(paths))
	seen := make(map[int]string, len(paths))

	for _, path := range paths {
		name := filepath.Base(path)
		version, err := migrationVersion(name)
		if err != nil {
			return err
		}
		if prev, ok := seen[version]; ok {
			return fmt.Errorf("迁移版本 %d 重复：%s 与 %s", version, prev, name)
		}
		seen[version] = name
		migrations = append(migrations, migration{version: version, path: path})
	}

	sort.Slice(migrations, func(i, j int) bool {
		return migrations[i].version < migrations[j].version
	})

	for _, m := range migrations {
		if err := s.applyMigration(ctx, m.version, m.path); err != nil {
			return err
		}
	}
	return nil
}

var migrationNamePattern = regexp.MustCompile(`^(\d+)_.*\.sql$`)

// migrationVersion 从 "0001_init.sql" 中解析出版本号 1。
func migrationVersion(name string) (int, error) {
	matches := migrationNamePattern.FindStringSubmatch(name)
	if matches == nil {
		return 0, fmt.Errorf("迁移文件名必须形如 0001_name.sql，当前为 %q", name)
	}
	version, err := strconv.Atoi(matches[1])
	if err != nil || version <= 0 {
		return 0, fmt.Errorf("迁移版本号非法：%q", name)
	}
	return version, nil
}

// applyMigration 在单个事务内执行一个迁移文件并记录版本。
func (s *DB) applyMigration(ctx context.Context, version int, path string) error {
	script, err := migrationFS.ReadFile(path)
	if err != nil {
		return fmt.Errorf("读取迁移 %s 失败：%w", path, err)
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("开启迁移事务 %s 失败：%w", path, err)
	}
	defer func() {
		_ = tx.Rollback()
	}()

	// _txlock=immediate 让事务一开始就持有写锁；事务内再查一次版本，
	// 避免并发 Open 重复执行同一迁移。
	var applied int
	if err := tx.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM schema_migrations WHERE version = ?`, version,
	).Scan(&applied); err != nil {
		return fmt.Errorf("查询迁移版本 %d 失败：%w", version, err)
	}
	if applied > 0 {
		return nil
	}

	if _, err := tx.ExecContext(ctx, string(script)); err != nil {
		return fmt.Errorf("执行迁移 %s 失败：%w", path, err)
	}
	if _, err := tx.ExecContext(ctx,
		`INSERT INTO schema_migrations(version, applied_at) VALUES(?, ?)`,
		version, time.Now().UTC().Format(time.RFC3339),
	); err != nil {
		return fmt.Errorf("记录迁移版本 %d 失败：%w", version, err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("提交迁移 %s 失败：%w", path, err)
	}
	return nil
}

// UpsertNodes 在一个事务内校验并写入节点配置。
// 若任一节点新的 total_gpus 小于当前 RUNNING 任务占用，则整体回滚并返回错误，
// 防止服务启动后立即违反“不超额分配”不变量。
// 配置中删除的节点不会被删除，以免破坏历史任务的节点引用。
func (s *DB) UpsertNodes(ctx context.Context, nodes []domain.Node) error {
	if len(nodes) == 0 {
		return nil
	}

	seen := make(map[string]struct{}, len(nodes))
	for _, node := range nodes {
		if strings.TrimSpace(node.Name) == "" {
			return fmt.Errorf("节点名不能为空")
		}
		if node.TotalGPUs < 0 {
			return fmt.Errorf("节点 %q 的 GPU 数量不能为负数，当前为 %d", node.Name, node.TotalGPUs)
		}
		if _, ok := seen[node.Name]; ok {
			return fmt.Errorf("节点名重复：%q", node.Name)
		}
		seen[node.Name] = struct{}{}
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("开启节点事务失败：%w", err)
	}
	defer func() {
		_ = tx.Rollback()
	}()

	for _, node := range nodes {
		var used int
		if err := tx.QueryRowContext(ctx,
			`SELECT COALESCE(SUM(gpu_count), 0) FROM tasks WHERE node_name = ? AND status = 'RUNNING'`,
			node.Name,
		).Scan(&used); err != nil {
			return fmt.Errorf("统计节点 %q 已用 GPU 失败：%w", node.Name, err)
		}
		if used > node.TotalGPUs {
			return fmt.Errorf("节点 %q 的配置容量 %d 小于当前 RUNNING 任务占用 %d，拒绝启动",
				node.Name, node.TotalGPUs, used)
		}
	}

	now := time.Now().UTC().Format(time.RFC3339)
	for _, node := range nodes {
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO nodes(name, total_gpus, created_at) VALUES(?, ?, ?)
			 ON CONFLICT(name) DO UPDATE SET total_gpus = excluded.total_gpus`,
			node.Name, node.TotalGPUs, now,
		); err != nil {
			return fmt.Errorf("写入节点 %q 失败：%w", node.Name, err)
		}
	}

	if err := tx.Commit(); err != nil {
		return fmt.Errorf("提交节点配置失败：%w", err)
	}
	return nil
}
