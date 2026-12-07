package service_test

import (
	"context"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/Liyu199808/compu-platform/internal/domain"
	"github.com/Liyu199808/compu-platform/internal/service"
	"github.com/Liyu199808/compu-platform/internal/store"
)

// countingTaskStore 统计真正生效的 CAS 转移次数。
// service.Complete/Cancel 对“真实转移”和“幂等无操作”都返回 nil，
// 因此必须从存储层计数才能证明并发下恰好只有一次写入。
// 其余 service.TaskStore 方法由嵌入的 *store.DB 提供。
type countingTaskStore struct {
	*store.DB
	applied atomic.Int64
}

func (c *countingTaskStore) ApplyTransition(ctx context.Context, tr domain.Transition) (bool, error) {
	ok, err := c.DB.ApplyTransition(ctx, tr)
	if ok {
		c.applied.Add(1)
	}
	return ok, err
}

func (c *countingTaskStore) appliedCount() int64 {
	return c.applied.Load()
}

// queryInt 执行单值 SQL 断言；SQLDB 是 store 明确留给测试的入口。
func queryInt(t *testing.T, db *store.DB, query string, args ...any) int {
	t.Helper()

	var value int
	if err := db.SQLDB().QueryRowContext(context.Background(), query, args...).Scan(&value); err != nil {
		t.Fatalf("SQL 断言失败：%v（query=%s）", err, query)
	}
	return value
}

// assertRunningInvariants 覆盖 DESIGN §6.5 的三条不变量（第三条由事件断言在各用例中补充）。
func assertRunningInvariants(t *testing.T, db *store.DB) {
	t.Helper()

	used := queryInt(t, db, `SELECT COALESCE(SUM(gpu_count),0) FROM tasks WHERE status='RUNNING'`)
	total := queryInt(t, db, `SELECT COALESCE(SUM(total_gpus),0) FROM nodes`)
	if used > total {
		t.Fatalf("不变量 1 失败：RUNNING 占用 %d > 总容量 %d", used, total)
	}

	if n := queryInt(t, db,
		`SELECT COUNT(*) FROM tasks WHERE status='RUNNING' AND (node_name IS NULL OR started_at IS NULL)`,
	); n != 0 {
		t.Fatalf("不变量 2 失败：%d 个 RUNNING 任务缺少 node_name/started_at", n)
	}

	if n := queryInt(t, db,
		`SELECT COUNT(*) FROM tasks WHERE status NOT IN ('QUEUED','RUNNING','COMPLETED','CANCELED')`,
	); n != 0 {
		t.Fatalf("存在非法状态任务：%d 条", n)
	}

	rows, err := db.SQLDB().QueryContext(context.Background(),
		`SELECT n.name, n.total_gpus,
		        COALESCE(SUM(CASE WHEN t.status='RUNNING' THEN t.gpu_count ELSE 0 END), 0)
		 FROM nodes n LEFT JOIN tasks t ON t.node_name = n.name
		 GROUP BY n.name, n.total_gpus`)
	if err != nil {
		t.Fatalf("查询节点占用失败：%v", err)
	}
	defer rows.Close()
	for rows.Next() {
		var (
			name     string
			capacity int
			occupied int
		)
		if err := rows.Scan(&name, &capacity, &occupied); err != nil {
			t.Fatalf("读取节点占用失败：%v", err)
		}
		if occupied > capacity {
			t.Fatalf("节点 %s 超卖：%d > %d", name, occupied, capacity)
		}
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("遍历节点占用失败：%v", err)
	}
}

// TestConcurrentSubmitNoOversubscribe 对应 DESIGN §6.2：
// 200 个 goroutine、3 个用户各提交 1-GPU 任务，集群共 6 卡。
func TestConcurrentSubmitNoOversubscribe(t *testing.T) {
	env := newTaskEnv(t)
	// SQLite 是单写者：200 个 Submit 若各占一条连接，会大量卡在 BEGIN IMMEDIATE
	// 上并触发 SQLITE_BUSY。把连接池限制为 1 只是让数据库访问排队；200 个
	// goroutine 的并发提交与调度竞争仍然真实存在，超卖不变量照常验证。
	env.db.SQLDB().SetMaxOpenConns(1)

	users := []*domain.User{
		env.newUser("concurrent_alice", domain.RoleUser),
		env.newUser("concurrent_bob", domain.RoleUser),
		env.newUser("concurrent_carol", domain.RoleUser),
	}

	const taskCount = 200
	var wg sync.WaitGroup
	errCh := make(chan error, taskCount)
	wg.Add(taskCount)
	for i := range taskCount {
		go func() {
			defer wg.Done()
			view, err := env.svc.Submit(env.ctx, users[i%len(users)], service.SubmitInput{
				Name:     fmt.Sprintf("load-%03d", i),
				GPUCount: 1,
			})
			if err != nil {
				errCh <- fmt.Errorf("第 %d 个任务提交失败：%w", i, err)
				return
			}
			if view.Task.Status != domain.TaskQueued && view.Task.Status != domain.TaskRunning {
				errCh <- fmt.Errorf("第 %d 个任务提交后状态异常：%s", i, view.Task.Status)
			}
		}()
	}
	wg.Wait()
	close(errCh)
	for err := range errCh {
		t.Error(err)
	}
	if t.Failed() {
		t.FailNow()
	}

	// Submit 内部的调度错误只记日志；收尾再调度一次，确保最终状态稳定。
	if _, err := env.sched.RunOnce(env.ctx); err != nil {
		t.Fatalf("收尾调度失败：%v", err)
	}

	checks := []struct {
		name  string
		query string
		want  int
	}{
		{"任务总数", `SELECT COUNT(*) FROM tasks`, 200},
		{"RUNNING 数量", `SELECT COUNT(*) FROM tasks WHERE status='RUNNING'`, 6},
		{"QUEUED 数量", `SELECT COUNT(*) FROM tasks WHERE status='QUEUED'`, 194},
		{"RUNNING GPU 总和", `SELECT COALESCE(SUM(gpu_count),0) FROM tasks WHERE status='RUNNING'`, 6},
		{"QUEUED + RUNNING", `SELECT COUNT(*) FROM tasks WHERE status IN ('RUNNING','QUEUED')`, 200},
		{"提交用户数", `SELECT COUNT(DISTINCT owner_id) FROM tasks`, 3},
		{"QUEUED 带节点或开始时间", `SELECT COUNT(*) FROM tasks WHERE status='QUEUED' AND (node_name IS NOT NULL OR started_at IS NOT NULL)`, 0},
		{"RUNNING 缺 SCHEDULED 事件", `SELECT COUNT(*) FROM tasks t WHERE t.status='RUNNING' AND NOT EXISTS (SELECT 1 FROM task_events e WHERE e.task_id=t.id AND e.type='SCHEDULED')`, 0},
		{"SUBMITTED 事件", `SELECT COUNT(*) FROM task_events WHERE type='SUBMITTED'`, 200},
		{"SCHEDULED 事件", `SELECT COUNT(*) FROM task_events WHERE type='SCHEDULED'`, 6},
	}
	for _, check := range checks {
		if got := queryInt(t, env.db, check.query); got != check.want {
			t.Fatalf("%s 不匹配：got=%d, want=%d", check.name, got, check.want)
		}
	}
	assertRunningInvariants(t, env.db)
}

// TestConcurrentCompleteSingleTransition：同一 RUNNING 任务 50 个并发完成，
// 只有一次 CAS 生效，只写一条 COMPLETED 事件，GPU 只释放一次。
func TestConcurrentCompleteSingleTransition(t *testing.T) {
	env := newTaskEnv(t)
	alice := env.newUser("complete_alice", domain.RoleUser)
	task := env.mustSubmit(alice, "complete-race", 4)

	counting := &countingTaskStore{DB: env.db}
	svc := service.NewTaskService(counting, env.sched, env.clk)

	const workers = 50
	var wg sync.WaitGroup
	errCh := make(chan error, workers)
	wg.Add(workers)
	for range workers {
		go func() {
			defer wg.Done()
			if _, err := svc.Complete(env.ctx, alice, task.Task.ID); err != nil {
				errCh <- err
			}
		}()
	}
	wg.Wait()
	close(errCh)
	for err := range errCh {
		t.Errorf("并发完成返回错误：%v", err)
	}

	if got := counting.appliedCount(); got != 1 {
		t.Fatalf("真实状态转移次数不匹配：got=%d, want=1", got)
	}
	if got := env.countEvents(task.Task.ID, "COMPLETED"); got != 1 {
		t.Fatalf("COMPLETED 事件数不匹配：got=%d, want=1", got)
	}

	latest, err := env.svc.Get(env.ctx, alice, task.Task.ID)
	if err != nil {
		t.Fatalf("回读任务失败：%v", err)
	}
	requireTaskStatus(t, latest, domain.TaskCompleted)
	if latest.Task.FinishedAt == nil {
		t.Fatal("完成后 finished_at 应已写入")
	}
	if used := queryInt(t, env.db, `SELECT COALESCE(SUM(gpu_count),0) FROM tasks WHERE status='RUNNING'`); used != 0 {
		t.Fatalf("完成后 GPU 占用不匹配：got=%d, want=0", used)
	}

	cluster, err := env.svc.Cluster(env.ctx)
	if err != nil {
		t.Fatalf("查询集群汇总失败：%v", err)
	}
	if cluster.UsedGPUs != 0 {
		t.Fatalf("集群已用 GPU 不匹配：got=%d, want=0", cluster.UsedGPUs)
	}
	assertRunningInvariants(t, env.db)
}

// TestConcurrentCancelSingleTransition：RUNNING 与 QUEUED 各测一次并发取消。
func TestConcurrentCancelSingleTransition(t *testing.T) {
	t.Run("running", func(t *testing.T) {
		env := newTaskEnv(t)
		alice := env.newUser("cancel_running_alice", domain.RoleUser)
		task := env.mustSubmit(alice, "cancel-running-race", 4)

		counting := &countingTaskStore{DB: env.db}
		svc := service.NewTaskService(counting, env.sched, env.clk)

		const workers = 50
		var wg sync.WaitGroup
		errCh := make(chan error, workers)
		wg.Add(workers)
		for range workers {
			go func() {
				defer wg.Done()
				if _, err := svc.Cancel(env.ctx, alice, task.Task.ID); err != nil {
					errCh <- err
				}
			}()
		}
		wg.Wait()
		close(errCh)
		for err := range errCh {
			t.Errorf("并发取消返回错误：%v", err)
		}

		if got := counting.appliedCount(); got != 1 {
			t.Fatalf("真实状态转移次数不匹配：got=%d, want=1", got)
		}
		if got := env.countEvents(task.Task.ID, "CANCELED"); got != 1 {
			t.Fatalf("CANCELED 事件数不匹配：got=%d, want=1", got)
		}

		latest, err := env.svc.Get(env.ctx, alice, task.Task.ID)
		if err != nil {
			t.Fatalf("回读任务失败：%v", err)
		}
		requireTaskStatus(t, latest, domain.TaskCanceled)
		if latest.Task.FinishedAt == nil {
			t.Fatal("取消后 finished_at 应已写入")
		}
		if used := queryInt(t, env.db, `SELECT COALESCE(SUM(gpu_count),0) FROM tasks WHERE status='RUNNING'`); used != 0 {
			t.Fatalf("取消后 GPU 占用不匹配：got=%d, want=0", used)
		}
		assertRunningInvariants(t, env.db)
	})

	t.Run("queued", func(t *testing.T) {
		env := newTaskEnv(t)
		alice := env.newUser("cancel_queued_alice", domain.RoleUser)
		task := env.seedTask(alice, "cancel-queued-race", 2, domain.TaskQueued)

		counting := &countingTaskStore{DB: env.db}
		svc := service.NewTaskService(counting, env.sched, env.clk)

		const workers = 50
		var wg sync.WaitGroup
		errCh := make(chan error, workers)
		wg.Add(workers)
		for range workers {
			go func() {
				defer wg.Done()
				if _, err := svc.Cancel(env.ctx, alice, task.ID); err != nil {
					errCh <- err
				}
			}()
		}
		wg.Wait()
		close(errCh)
		for err := range errCh {
			t.Errorf("并发取消排队任务返回错误：%v", err)
		}

		if got := counting.appliedCount(); got != 1 {
			t.Fatalf("真实状态转移次数不匹配：got=%d, want=1", got)
		}
		if got := env.countEvents(task.ID, "CANCELED"); got != 1 {
			t.Fatalf("CANCELED 事件数不匹配：got=%d, want=1", got)
		}

		latest, err := env.svc.Get(env.ctx, alice, task.ID)
		if err != nil {
			t.Fatalf("回读任务失败：%v", err)
		}
		requireTaskStatus(t, latest, domain.TaskCanceled)
		if latest.Task.NodeName != nil || latest.Task.StartedAt != nil {
			t.Fatalf("排队任务被取消后不应占用资源：node=%v started=%v", latest.Task.NodeName, latest.Task.StartedAt)
		}
		if used := queryInt(t, env.db, `SELECT COALESCE(SUM(gpu_count),0) FROM tasks WHERE status='RUNNING'`); used != 0 {
			t.Fatalf("取消排队任务后 GPU 占用不匹配：got=%d, want=0", used)
		}
		assertRunningInvariants(t, env.db)
	})
}

// TestIdempotentTransitionMatrix 在 T4 的 8 组合矩阵上追加“同一操作执行两次”：
// 第二次必须无副作用——不新增事件、不二次释放 GPU。
func TestIdempotentTransitionMatrix(t *testing.T) {
	cases := []struct {
		name        string
		status      domain.TaskStatus
		op          string
		wantErrCode string // 两次调用的期望错误码；空串表示成功
		wantStatus  domain.TaskStatus
		eventType   string
		wantEvents  int
	}{
		{"QUEUED_complete_twice", domain.TaskQueued, "complete", "INVALID_TRANSITION", domain.TaskQueued, "COMPLETED", 0},
		{"QUEUED_cancel_twice", domain.TaskQueued, "cancel", "", domain.TaskCanceled, "CANCELED", 1},
		{"RUNNING_complete_twice", domain.TaskRunning, "complete", "", domain.TaskCompleted, "COMPLETED", 1},
		{"RUNNING_cancel_twice", domain.TaskRunning, "cancel", "", domain.TaskCanceled, "CANCELED", 1},
		{"COMPLETED_complete_twice", domain.TaskCompleted, "complete", "", domain.TaskCompleted, "COMPLETED", 0},
		{"COMPLETED_cancel_twice", domain.TaskCompleted, "cancel", "INVALID_TRANSITION", domain.TaskCompleted, "CANCELED", 0},
		{"CANCELED_complete_twice", domain.TaskCanceled, "complete", "INVALID_TRANSITION", domain.TaskCanceled, "COMPLETED", 0},
		{"CANCELED_cancel_twice", domain.TaskCanceled, "cancel", "", domain.TaskCanceled, "CANCELED", 0},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			env := newTaskEnv(t)
			alice := env.newUser("idempotent_alice", domain.RoleUser)
			task := env.seedTask(alice, "idempotent-job", 1, tc.status)

			call := func() error {
				var err error
				if tc.op == "complete" {
					_, err = env.svc.Complete(env.ctx, alice, task.ID)
				} else {
					_, err = env.svc.Cancel(env.ctx, alice, task.ID)
				}
				return err
			}

			for attempt := 1; attempt <= 2; attempt++ {
				err := call()
				if tc.wantErrCode == "" {
					if err != nil {
						t.Fatalf("第 %d 次调用期望成功，实际报错：%v", attempt, err)
					}
				} else {
					if err == nil {
						t.Fatalf("第 %d 次调用期望 409 语义，实际成功", attempt)
					}
					requireDomainCode(t, err, tc.wantErrCode)
				}
			}

			latest, err := env.svc.Get(env.ctx, alice, task.ID)
			if err != nil {
				t.Fatalf("回读任务失败：%v", err)
			}
			requireTaskStatus(t, latest, tc.wantStatus)

			if got := env.countEvents(task.ID, tc.eventType); got != tc.wantEvents {
				t.Fatalf("%s 事件数不匹配：got=%d, want=%d", tc.eventType, got, tc.wantEvents)
			}

			// 重复完成/取消不能二次释放：RUNNING 起始的任务结束后占用必须归零。
			if tc.status == domain.TaskRunning {
				cluster, clusterErr := env.svc.Cluster(env.ctx)
				if clusterErr != nil {
					t.Fatalf("查询集群汇总失败：%v", clusterErr)
				}
				if cluster.UsedGPUs != 0 {
					t.Fatalf("重复操作后 GPU 占用不匹配：got=%d, want=0", cluster.UsedGPUs)
				}
			}
			assertRunningInvariants(t, env.db)
		})
	}
}
