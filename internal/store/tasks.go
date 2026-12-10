package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/Liyu199808/compu-platform/internal/domain"

	"modernc.org/sqlite"
)

// idempotencyKeyTTL 是提交幂等键的保留时间；过期后同一 key 视为新提交。
const idempotencyKeyTTL = 24 * time.Hour

// TaskWithOwner 是任务与其所有者用户名的组合，管理员列表与详情使用。
type TaskWithOwner struct {
	Task          domain.Task
	OwnerUsername string
}

// TaskEventWithActor 是事件与操作人用户名的组合；系统事件 ActorUsername 为 nil。
type TaskEventWithActor struct {
	Event         domain.TaskEvent
	ActorUsername *string
}

// ClusterSummary 是集群汇总视图。
type ClusterSummary struct {
	TotalGPUs int
	UsedGPUs  int
	Queued    int
	Running   int
}

// 编译期确认 *DB 满足跨包共享的 Store 契约（ApplyTransition 在本文件实现）。
var _ Store = (*DB)(nil)

const taskColumns = `id, owner_id, name, gpu_count, status, node_name, duration_sec, created_at, started_at, finished_at, fail_reason`

const taskColumnsQualified = `t.id, t.owner_id, t.name, t.gpu_count, t.status, t.node_name, t.duration_sec, t.created_at, t.started_at, t.finished_at, t.fail_reason`

// taskScanner 同时由 *sql.Row 与 *sql.Rows 满足。
type taskScanner interface {
	Scan(dest ...any) error
}

// taskExecer 同时由 *sql.DB 与 *sql.Tx 满足，供事件写入复用。
type taskExecer interface {
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
}

// scanTask 读取一行任务列；extra 用于在任务列之后追加 JOIN 出来的列。
func scanTask(sc taskScanner, extra ...any) (domain.Task, error) {
	var (
		task                              domain.Task
		status                            string
		nodeName                          sql.NullString
		durationSec                       sql.NullInt64
		createdAt                         string
		startedAt, finishedAt, failReason sql.NullString
	)

	dest := []any{
		&task.ID,
		&task.OwnerID,
		&task.Name,
		&task.GPUCount,
		&status,
		&nodeName,
		&durationSec,
		&createdAt,
		&startedAt,
		&finishedAt,
		&failReason,
	}
	dest = append(dest, extra...)

	if err := sc.Scan(dest...); err != nil {
		return domain.Task{}, err
	}

	task.Status = domain.TaskStatus(status)
	if nodeName.Valid {
		value := nodeName.String
		task.NodeName = &value
	}
	if durationSec.Valid {
		value := int(durationSec.Int64)
		task.DurationSec = &value
	}

	created, err := parseAuthTime(createdAt)
	if err != nil {
		return domain.Task{}, fmt.Errorf("解析任务 created_at 失败：%w", err)
	}
	task.CreatedAt = created

	if startedAt.Valid {
		value, err := parseAuthTime(startedAt.String)
		if err != nil {
			return domain.Task{}, fmt.Errorf("解析任务 started_at 失败：%w", err)
		}
		task.StartedAt = &value
	}
	if finishedAt.Valid {
		value, err := parseAuthTime(finishedAt.String)
		if err != nil {
			return domain.Task{}, fmt.Errorf("解析任务 finished_at 失败：%w", err)
		}
		task.FinishedAt = &value
	}
	if failReason.Valid {
		value := failReason.String
		task.FailReason = &value
	}

	return task, nil
}

// CreateTask 在同一个事务内插入任务与 SUBMITTED 事件。
func (s *DB) CreateTask(ctx context.Context, task domain.Task, event domain.TaskEvent) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("开启创建任务事务失败：%w", err)
	}
	defer func() {
		_ = tx.Rollback()
	}()

	if err := insertTask(ctx, tx, task); err != nil {
		return fmt.Errorf("插入任务失败：%w", err)
	}

	if event.TaskID == "" {
		event.TaskID = task.ID
	}
	if err := insertTaskEvent(ctx, tx, event); err != nil {
		return fmt.Errorf("写入任务提交事件失败：%w", err)
	}

	if err := tx.Commit(); err != nil {
		return fmt.Errorf("提交创建任务事务失败：%w", err)
	}
	return nil
}

// IdempotentCreateResult 是幂等创建的结果；Replayed=true 表示命中已有 key。
type IdempotentCreateResult struct {
	TaskID   string
	Replayed bool
}

// CreateTaskIdempotent 在 (owner_id, key) 唯一约束下创建任务。
// 同 key + 同 requestHash → 返回原任务（Replayed=true）；
// 同 key + 不同 requestHash → domain.ErrIdempotencyKeyReused。
// DSN 的 _txlock=immediate 让事务从 BEGIN 起持有写锁，SELECT 与写入之间
// 不会被其他写事务插入；过期 key 在事务内懒清理。
func (s *DB) CreateTaskIdempotent(ctx context.Context, task domain.Task, event domain.TaskEvent, key, requestHash string) (IdempotentCreateResult, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return IdempotentCreateResult{}, fmt.Errorf("开启幂等创建事务失败：%w", err)
	}
	defer func() {
		_ = tx.Rollback()
	}()

	// 用任务创建时间做基准，测试可用 FakeClock 控制。
	cutoff := formatAuthTime(task.CreatedAt.Add(-idempotencyKeyTTL))
	if _, err := tx.ExecContext(ctx,
		`DELETE FROM idempotency_keys WHERE created_at < ?`, cutoff,
	); err != nil {
		return IdempotentCreateResult{}, fmt.Errorf("清理过期幂等键失败：%w", err)
	}

	var existingHash, existingTaskID string
	err = tx.QueryRowContext(ctx,
		`SELECT request_hash, task_id FROM idempotency_keys WHERE owner_id = ? AND key = ?`,
		task.OwnerID, key,
	).Scan(&existingHash, &existingTaskID)
	switch {
	case err == nil:
		if existingHash != requestHash {
			return IdempotentCreateResult{}, domain.ErrIdempotencyKeyReused
		}
		return IdempotentCreateResult{TaskID: existingTaskID, Replayed: true}, nil
	case !errors.Is(err, sql.ErrNoRows):
		return IdempotentCreateResult{}, fmt.Errorf("查询幂等键失败：%w", err)
	}

	if err := insertTask(ctx, tx, task); err != nil {
		return IdempotentCreateResult{}, fmt.Errorf("插入任务失败：%w", err)
	}
	if event.TaskID == "" {
		event.TaskID = task.ID
	}
	if err := insertTaskEvent(ctx, tx, event); err != nil {
		return IdempotentCreateResult{}, fmt.Errorf("写入任务提交事件失败：%w", err)
	}
	if _, err := tx.ExecContext(ctx,
		`INSERT INTO idempotency_keys(owner_id, key, request_hash, task_id, created_at)
		 VALUES(?, ?, ?, ?, ?)`,
		task.OwnerID, key, requestHash, task.ID, formatAuthTime(task.CreatedAt),
	); err != nil {
		if isUniqueIdempotencyViolation(err) {
			// 防御性兜底：immediate 写锁下不应发生；回滚后按已有记录处理。
			_ = tx.Rollback()
			return s.lookupIdempotent(ctx, task.OwnerID, key, requestHash)
		}
		return IdempotentCreateResult{}, fmt.Errorf("写入幂等键失败：%w", err)
	}
	if err := tx.Commit(); err != nil {
		return IdempotentCreateResult{}, fmt.Errorf("提交幂等创建事务失败：%w", err)
	}
	return IdempotentCreateResult{TaskID: task.ID}, nil
}

func (s *DB) lookupIdempotent(ctx context.Context, ownerID, key, requestHash string) (IdempotentCreateResult, error) {
	var hash, taskID string
	err := s.db.QueryRowContext(ctx,
		`SELECT request_hash, task_id FROM idempotency_keys WHERE owner_id = ? AND key = ?`,
		ownerID, key,
	).Scan(&hash, &taskID)
	if errors.Is(err, sql.ErrNoRows) {
		return IdempotentCreateResult{}, fmt.Errorf("幂等键冲突但记录不存在")
	}
	if err != nil {
		return IdempotentCreateResult{}, fmt.Errorf("读取幂等键失败：%w", err)
	}
	if hash != requestHash {
		return IdempotentCreateResult{}, domain.ErrIdempotencyKeyReused
	}
	return IdempotentCreateResult{TaskID: taskID, Replayed: true}, nil
}

func isUniqueIdempotencyViolation(err error) bool {
	var sqliteErr *sqlite.Error
	if !errors.As(err, &sqliteErr) {
		return false
	}
	return sqliteErr.Code() == sqliteConstraintUnique &&
		strings.Contains(sqliteErr.Error(), "idempotency_keys")
}

// GetTask 按主键查询任务并带出所有者用户名；未找到时返回 sql.ErrNoRows。
func (s *DB) GetTask(ctx context.Context, id string) (TaskWithOwner, error) {
	row := s.db.QueryRowContext(ctx,
		`SELECT `+taskColumnsQualified+`, u.username
		 FROM tasks t JOIN users u ON u.id = t.owner_id
		 WHERE t.id = ?`,
		id,
	)

	var ownerUsername string
	task, err := scanTask(row, &ownerUsername)
	if err != nil {
		return TaskWithOwner{}, err
	}
	return TaskWithOwner{Task: task, OwnerUsername: ownerUsername}, nil
}

// ListTasksByOwner 返回某用户的任务；status 非 nil 时按状态过滤。
// 列表按提交时间倒序，最近提交的在前。
func (s *DB) ListTasksByOwner(ctx context.Context, ownerID string, status *domain.TaskStatus) ([]domain.Task, error) {
	query := `SELECT ` + taskColumns + ` FROM tasks WHERE owner_id = ?`
	args := []any{ownerID}
	if status != nil {
		query += ` AND status = ?`
		args = append(args, string(*status))
	}
	query += ` ORDER BY created_at DESC, id DESC`

	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("查询用户任务失败：%w", err)
	}
	defer rows.Close()

	tasks := make([]domain.Task, 0)
	for rows.Next() {
		task, err := scanTask(rows)
		if err != nil {
			return nil, fmt.Errorf("读取用户任务失败：%w", err)
		}
		tasks = append(tasks, task)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("遍历用户任务失败：%w", err)
	}
	return tasks, nil
}

// ListAllTasks 返回全部任务（管理员视图），并带出 owner_username。
func (s *DB) ListAllTasks(ctx context.Context, status *domain.TaskStatus) ([]TaskWithOwner, error) {
	query := `SELECT ` + taskColumnsQualified + `, u.username
		FROM tasks t JOIN users u ON u.id = t.owner_id`
	args := make([]any, 0, 1)
	if status != nil {
		query += ` WHERE t.status = ?`
		args = append(args, string(*status))
	}
	query += ` ORDER BY t.created_at DESC, t.id DESC`

	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("查询全部任务失败：%w", err)
	}
	defer rows.Close()

	tasks := make([]TaskWithOwner, 0)
	for rows.Next() {
		var ownerUsername string
		task, err := scanTask(rows, &ownerUsername)
		if err != nil {
			return nil, fmt.Errorf("读取全部任务失败：%w", err)
		}
		tasks = append(tasks, TaskWithOwner{Task: task, OwnerUsername: ownerUsername})
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("遍历全部任务失败：%w", err)
	}
	return tasks, nil
}

// TaskSort 是历史列表允许的排序字段白名单。
type TaskSort string

const (
	TaskSortCreatedAt TaskSort = "created_at"
	TaskSortGPUCount  TaskSort = "gpu_count"
	TaskSortNodeName  TaskSort = "node_name"
)

// TaskPageQuery 是历史任务分页查询。
type TaskPageQuery struct {
	OwnerID     *string
	Statuses    []domain.TaskStatus
	Search      string
	SearchOwner bool
	Limit       int
	Offset      int
	Sort        TaskSort
	Descending  bool
}

// ListTasksSnapshot 返回快照：全部 QUEUED/RUNNING + 最近 recent 条终态任务。
// 终态按 COALESCE(finished_at, created_at) 选取，保证刚完成的旧任务仍进入快照，
// 前端“上次非 COMPLETED → 本次 COMPLETED”的提醒不会因 created_at 太旧而漏掉。
func (s *DB) ListTasksSnapshot(ctx context.Context, ownerID *string, recent int) ([]TaskWithOwner, error) {
	if recent <= 0 {
		recent = 100
	}

	activeWhere := ` WHERE t.status IN ('QUEUED','RUNNING')`
	activeArgs := make([]any, 0, 1)
	if ownerID != nil {
		activeWhere += ` AND t.owner_id = ?`
		activeArgs = append(activeArgs, *ownerID)
	}

	active, err := s.listTasksWithOwner(ctx,
		`SELECT `+taskColumnsQualified+`, u.username
		 FROM tasks t JOIN users u ON u.id = t.owner_id`+activeWhere+
			` ORDER BY t.created_at DESC, t.id DESC`,
		activeArgs...,
	)
	if err != nil {
		return nil, fmt.Errorf("查询进行中任务失败：%w", err)
	}

	terminalWhere := ` WHERE t.status IN ('COMPLETED','CANCELED')`
	terminalArgs := make([]any, 0, 2)
	if ownerID != nil {
		terminalWhere += ` AND t.owner_id = ?`
		terminalArgs = append(terminalArgs, *ownerID)
	}
	terminalArgs = append(terminalArgs, recent)

	terminal, err := s.listTasksWithOwner(ctx,
		`SELECT `+taskColumnsQualified+`, u.username
		 FROM tasks t JOIN users u ON u.id = t.owner_id`+terminalWhere+
			` ORDER BY COALESCE(t.finished_at, t.created_at) DESC, t.id DESC LIMIT ?`,
		terminalArgs...,
	)
	if err != nil {
		return nil, fmt.Errorf("查询最近完成/取消任务失败：%w", err)
	}

	tasks := append(active, terminal...)
	sort.SliceStable(tasks, func(i, j int) bool {
		if !tasks[i].Task.CreatedAt.Equal(tasks[j].Task.CreatedAt) {
			return tasks[i].Task.CreatedAt.After(tasks[j].Task.CreatedAt)
		}
		return tasks[i].Task.ID > tasks[j].Task.ID
	})
	return tasks, nil
}

// ListTasksPage 返回历史任务分页与总数。
func (s *DB) ListTasksPage(ctx context.Context, query TaskPageQuery) ([]TaskWithOwner, int, error) {
	if query.Limit <= 0 {
		query.Limit = 50
	}
	if query.Offset < 0 {
		query.Offset = 0
	}

	where, args := taskPageWhere(query)

	var total int
	if err := s.db.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM tasks t JOIN users u ON u.id = t.owner_id`+where,
		args...,
	).Scan(&total); err != nil {
		return nil, 0, fmt.Errorf("统计历史任务失败：%w", err)
	}

	rows, err := s.db.QueryContext(ctx,
		`SELECT `+taskColumnsQualified+`, u.username
		 FROM tasks t JOIN users u ON u.id = t.owner_id`+where+
			` ORDER BY `+taskPageOrder(query)+` LIMIT ? OFFSET ?`,
		append(args, query.Limit, query.Offset)...,
	)
	if err != nil {
		return nil, 0, fmt.Errorf("查询历史任务失败：%w", err)
	}
	defer rows.Close()

	tasks := make([]TaskWithOwner, 0, query.Limit)
	for rows.Next() {
		var ownerUsername string
		task, err := scanTask(rows, &ownerUsername)
		if err != nil {
			return nil, 0, fmt.Errorf("读取历史任务失败：%w", err)
		}
		tasks = append(tasks, TaskWithOwner{Task: task, OwnerUsername: ownerUsername})
	}
	if err := rows.Err(); err != nil {
		return nil, 0, fmt.Errorf("遍历历史任务失败：%w", err)
	}
	return tasks, total, nil
}

// TaskStatusCounts 返回各状态任务数；ownerID 为 nil 时统计全量。
func (s *DB) TaskStatusCounts(ctx context.Context, ownerID *string) (map[domain.TaskStatus]int, error) {
	query := `SELECT status, COUNT(*) FROM tasks`
	args := make([]any, 0, 1)
	if ownerID != nil {
		query += ` WHERE owner_id = ?`
		args = append(args, *ownerID)
	}
	query += ` GROUP BY status`

	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("统计任务状态失败：%w", err)
	}
	defer rows.Close()

	counts := make(map[domain.TaskStatus]int)
	for rows.Next() {
		var status string
		var count int
		if err := rows.Scan(&status, &count); err != nil {
			return nil, fmt.Errorf("读取任务状态统计失败：%w", err)
		}
		counts[domain.TaskStatus(status)] = count
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("遍历任务状态统计失败：%w", err)
	}
	return counts, nil
}

func (s *DB) listTasksWithOwner(ctx context.Context, query string, args ...any) ([]TaskWithOwner, error) {
	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	tasks := make([]TaskWithOwner, 0)
	for rows.Next() {
		var ownerUsername string
		task, err := scanTask(rows, &ownerUsername)
		if err != nil {
			return nil, err
		}
		tasks = append(tasks, TaskWithOwner{Task: task, OwnerUsername: ownerUsername})
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return tasks, nil
}

func taskPageWhere(query TaskPageQuery) (string, []any) {
	clauses := make([]string, 0, 3)
	args := make([]any, 0, 4)

	if query.OwnerID != nil {
		clauses = append(clauses, "t.owner_id = ?")
		args = append(args, *query.OwnerID)
	}
	if len(query.Statuses) > 0 {
		placeholders := make([]string, 0, len(query.Statuses))
		for _, status := range query.Statuses {
			placeholders = append(placeholders, "?")
			args = append(args, string(status))
		}
		clauses = append(clauses, "t.status IN ("+strings.Join(placeholders, ", ")+")")
	}
	if query.Search != "" {
		pattern := "%" + escapeLike(query.Search) + "%"
		if query.SearchOwner {
			clauses = append(clauses, `(t.name LIKE ? ESCAPE '\' OR u.username LIKE ? ESCAPE '\')`)
			args = append(args, pattern, pattern)
		} else {
			clauses = append(clauses, `t.name LIKE ? ESCAPE '\'`)
			args = append(args, pattern)
		}
	}
	if len(clauses) == 0 {
		return "", args
	}
	return " WHERE " + strings.Join(clauses, " AND "), args
}

func taskPageOrder(query TaskPageQuery) string {
	direction := "DESC"
	if !query.Descending {
		direction = "ASC"
	}
	switch query.Sort {
	case TaskSortGPUCount:
		return "t.gpu_count " + direction + ", t.created_at DESC, t.id DESC"
	case TaskSortNodeName:
		return "COALESCE(t.node_name, '') " + direction + ", t.created_at DESC, t.id DESC"
	default:
		return "t.created_at " + direction + ", t.id " + direction
	}
}

func escapeLike(value string) string {
	return strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(value)
}

// ListQueued 返回所有排队任务，按 (created_at, id) 升序，供调度器使用。
func (s *DB) ListQueued(ctx context.Context) ([]domain.Task, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT `+taskColumns+` FROM tasks WHERE status = 'QUEUED'
		 ORDER BY created_at ASC, id ASC`)
	if err != nil {
		return nil, fmt.Errorf("查询排队任务失败：%w", err)
	}
	defer rows.Close()

	tasks := make([]domain.Task, 0)
	for rows.Next() {
		task, err := scanTask(rows)
		if err != nil {
			return nil, fmt.Errorf("读取排队任务失败：%w", err)
		}
		tasks = append(tasks, task)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("遍历排队任务失败：%w", err)
	}
	return tasks, nil
}

// FreeGPUsByNode 返回每个节点的空闲 GPU 数；占用由 RUNNING 任务实时聚合派生。
func (s *DB) FreeGPUsByNode(ctx context.Context) (map[string]int, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT n.name, n.total_gpus - COALESCE(SUM(t.gpu_count), 0)
		 FROM nodes n
		 LEFT JOIN tasks t ON t.node_name = n.name AND t.status = 'RUNNING'
		 GROUP BY n.name, n.total_gpus
		 ORDER BY n.name`)
	if err != nil {
		return nil, fmt.Errorf("查询节点空闲 GPU 失败：%w", err)
	}
	defer rows.Close()

	free := make(map[string]int)
	for rows.Next() {
		var name string
		var count int
		if err := rows.Scan(&name, &count); err != nil {
			return nil, fmt.Errorf("读取节点空闲 GPU 失败：%w", err)
		}
		free[name] = count
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("遍历节点空闲 GPU 失败：%w", err)
	}
	return free, nil
}

// NodeTotalGPUs 返回每个节点的总 GPU 容量；用于调度器的队头预留判断。
func (s *DB) NodeTotalGPUs(ctx context.Context) (map[string]int, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT name, total_gpus FROM nodes ORDER BY name`)
	if err != nil {
		return nil, fmt.Errorf("查询节点总容量失败：%w", err)
	}
	defer rows.Close()

	totals := make(map[string]int)
	for rows.Next() {
		var name string
		var count int
		if err := rows.Scan(&name, &count); err != nil {
			return nil, fmt.Errorf("读取节点总容量失败：%w", err)
		}
		totals[name] = count
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("遍历节点总容量失败：%w", err)
	}
	return totals, nil
}

// ListDueTasks 返回 now 时刻已到期的 RUNNING 任务。
// 到期判断在 Go 内完成，避免依赖 SQLite 日期函数对时间文本的解析差异。
func (s *DB) ListDueTasks(ctx context.Context, now time.Time) ([]domain.Task, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT `+taskColumns+` FROM tasks
		 WHERE status = 'RUNNING' AND duration_sec IS NOT NULL AND duration_sec > 0
		   AND started_at IS NOT NULL
		 ORDER BY started_at ASC, id ASC`)
	if err != nil {
		return nil, fmt.Errorf("查询到期任务失败：%w", err)
	}
	defer rows.Close()

	due := make([]domain.Task, 0)
	for rows.Next() {
		task, err := scanTask(rows)
		if err != nil {
			return nil, fmt.Errorf("读取到期任务失败：%w", err)
		}
		if task.StartedAt == nil || task.DurationSec == nil {
			continue
		}
		deadline := task.StartedAt.Add(time.Duration(*task.DurationSec) * time.Second)
		if !deadline.After(now) {
			due = append(due, task)
		}
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("遍历到期任务失败：%w", err)
	}
	return due, nil
}

// ListEvents 返回任务时间线，带出操作人用户名；按事件 id 升序。
func (s *DB) ListEvents(ctx context.Context, taskID string) ([]TaskEventWithActor, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT e.id, e.task_id, e.actor_id, e.type, e.detail, e.created_at, u.username
		 FROM task_events e
		 LEFT JOIN users u ON u.id = e.actor_id
		 WHERE e.task_id = ?
		 ORDER BY e.id ASC`,
		taskID,
	)
	if err != nil {
		return nil, fmt.Errorf("查询任务事件失败：%w", err)
	}
	defer rows.Close()

	events := make([]TaskEventWithActor, 0)
	for rows.Next() {
		var (
			event         domain.TaskEvent
			actorID       sql.NullString
			detail        sql.NullString
			createdAt     string
			actorUsername sql.NullString
		)
		if err := rows.Scan(&event.ID, &event.TaskID, &actorID, &event.Type, &detail, &createdAt, &actorUsername); err != nil {
			return nil, fmt.Errorf("读取任务事件失败：%w", err)
		}

		if actorID.Valid {
			value := actorID.String
			event.ActorID = &value
		}
		event.Detail = detail.String
		parsed, err := parseAuthTime(createdAt)
		if err != nil {
			return nil, fmt.Errorf("解析任务事件 created_at 失败：%w", err)
		}
		event.CreatedAt = parsed
		if actorUsername.Valid {
			value := actorUsername.String
			events = append(events, TaskEventWithActor{Event: event, ActorUsername: &value})
			continue
		}
		events = append(events, TaskEventWithActor{Event: event})
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("遍历任务事件失败：%w", err)
	}
	return events, nil
}

// ListNodeUsage 返回每个节点的总量与实时占用。
func (s *DB) ListNodeUsage(ctx context.Context) ([]domain.NodeUsage, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT n.name, n.total_gpus,
		        COALESCE(SUM(t.gpu_count), 0),
		        COUNT(t.id)
		 FROM nodes n
		 LEFT JOIN tasks t ON t.node_name = n.name AND t.status = 'RUNNING'
		 GROUP BY n.name, n.total_gpus
		 ORDER BY n.name`)
	if err != nil {
		return nil, fmt.Errorf("查询节点使用情况失败：%w", err)
	}
	defer rows.Close()

	usages := make([]domain.NodeUsage, 0)
	for rows.Next() {
		var usage domain.NodeUsage
		if err := rows.Scan(&usage.Name, &usage.TotalGPUs, &usage.UsedGPUs, &usage.RunningTaskCnt); err != nil {
			return nil, fmt.Errorf("读取节点使用情况失败：%w", err)
		}
		usages = append(usages, usage)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("遍历节点使用情况失败：%w", err)
	}
	return usages, nil
}

// ListRunningTaskNamesByNode 返回每个节点上 RUNNING 任务名，供管理员节点视图使用。
func (s *DB) ListRunningTaskNamesByNode(ctx context.Context) (map[string][]string, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT node_name, name FROM tasks
		 WHERE status = 'RUNNING' AND node_name IS NOT NULL
		 ORDER BY node_name, created_at, id`)
	if err != nil {
		return nil, fmt.Errorf("查询运行中任务名失败：%w", err)
	}
	defer rows.Close()

	names := make(map[string][]string)
	for rows.Next() {
		var node, name string
		if err := rows.Scan(&node, &name); err != nil {
			return nil, fmt.Errorf("读取运行中任务名失败：%w", err)
		}
		names[node] = append(names[node], name)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("遍历运行中任务名失败：%w", err)
	}
	return names, nil
}

// ClusterStats 汇总集群总量、已用 GPU、排队数与运行数。
func (s *DB) ClusterStats(ctx context.Context) (ClusterSummary, error) {
	var stats ClusterSummary
	err := s.db.QueryRowContext(ctx,
		`SELECT
		   COALESCE((SELECT SUM(total_gpus) FROM nodes), 0),
		   COALESCE((SELECT SUM(gpu_count) FROM tasks WHERE status = 'RUNNING'), 0),
		   (SELECT COUNT(*) FROM tasks WHERE status = 'QUEUED'),
		   (SELECT COUNT(*) FROM tasks WHERE status = 'RUNNING')`,
	).Scan(&stats.TotalGPUs, &stats.UsedGPUs, &stats.Queued, &stats.Running)
	if err != nil {
		return ClusterSummary{}, fmt.Errorf("查询集群汇总失败：%w", err)
	}
	return stats, nil
}

// MaxNodeGPUs 返回所有节点中最大的单节点 GPU 容量，供提交校验使用。
func (s *DB) MaxNodeGPUs(ctx context.Context) (int, error) {
	var maxGPUs int
	if err := s.db.QueryRowContext(ctx,
		`SELECT COALESCE(MAX(total_gpus), 0) FROM nodes`,
	).Scan(&maxGPUs); err != nil {
		return 0, fmt.Errorf("查询节点最大 GPU 数失败：%w", err)
	}
	return maxGPUs, nil
}

// ApplyTransition 是唯一的状态写入原语：
// 在事务内按 From 做 CAS 更新，成功（影响 1 行）时写事件；否则不写事件并返回 false。
func (s *DB) ApplyTransition(ctx context.Context, tr domain.Transition) (bool, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return false, fmt.Errorf("开启状态转移事务失败：%w", err)
	}
	defer func() {
		_ = tx.Rollback()
	}()

	result, err := tx.ExecContext(ctx,
		`UPDATE tasks SET
		   status      = ?,
		   node_name   = COALESCE(?, node_name),
		   started_at  = COALESCE(?, started_at),
		   finished_at = COALESCE(?, finished_at),
		   fail_reason = COALESCE(?, fail_reason)
		 WHERE id = ? AND status = ?`,
		string(tr.To),
		nullableString(tr.NodeName),
		nullableTime(tr.StartedAt),
		nullableTime(tr.FinishedAt),
		nullableString(tr.FailReason),
		tr.TaskID,
		string(tr.From),
	)
	if err != nil {
		return false, fmt.Errorf("更新任务状态失败：%w", err)
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return false, fmt.Errorf("读取状态转移影响行数失败：%w", err)
	}
	if affected == 0 {
		// 状态已被并发改掉：不写事件，交由调用方按当前状态决定幂等或冲突。
		return false, nil
	}

	event := tr.Event
	if event.TaskID == "" {
		event.TaskID = tr.TaskID
	}
	if err := insertTaskEvent(ctx, tx, event); err != nil {
		return false, fmt.Errorf("写入状态转移事件失败：%w", err)
	}

	if err := tx.Commit(); err != nil {
		return false, fmt.Errorf("提交状态转移事务失败：%w", err)
	}
	return true, nil
}

// insertTaskEvent 写入一条任务事件；时间零值时使用当前 UTC。
func insertTask(ctx context.Context, ex taskExecer, task domain.Task) error {
	_, err := ex.ExecContext(ctx,
		`INSERT INTO tasks(id, owner_id, name, gpu_count, status, node_name, duration_sec,
		                   created_at, started_at, finished_at, fail_reason)
		 VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		task.ID,
		task.OwnerID,
		task.Name,
		task.GPUCount,
		string(task.Status),
		nullableString(task.NodeName),
		nullableInt(task.DurationSec),
		formatAuthTime(task.CreatedAt),
		nullableTime(task.StartedAt),
		nullableTime(task.FinishedAt),
		nullableString(task.FailReason),
	)
	return err
}

func insertTaskEvent(ctx context.Context, ex taskExecer, event domain.TaskEvent) error {
	createdAt := event.CreatedAt
	if createdAt.IsZero() {
		createdAt = time.Now().UTC()
	}
	_, err := ex.ExecContext(ctx,
		`INSERT INTO task_events(task_id, actor_id, type, detail, created_at)
		 VALUES(?, ?, ?, ?, ?)`,
		event.TaskID,
		nullableString(event.ActorID),
		event.Type,
		event.Detail,
		formatAuthTime(createdAt),
	)
	return err
}

// nullableString 把可空字符串转成驱动可写入的值。
func nullableString(value *string) any {
	if value == nil {
		return nil
	}
	return *value
}

// nullableInt 把可空整数转成驱动可写入的值。
func nullableInt(value *int) any {
	if value == nil {
		return nil
	}
	return *value
}

// nullableTime 把可空时间格式化为 UTC RFC3339 文本。
func nullableTime(value *time.Time) any {
	if value == nil {
		return nil
	}
	return formatAuthTime(*value)
}
