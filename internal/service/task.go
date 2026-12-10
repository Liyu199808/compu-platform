package service

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/Liyu199808/compu-platform/internal/clock"
	"github.com/Liyu199808/compu-platform/internal/domain"
	"github.com/Liyu199808/compu-platform/internal/metrics"
	"github.com/Liyu199808/compu-platform/internal/store"

	"github.com/google/uuid"
)

const (
	taskNameMaxRunes = 64
	taskDurationMax  = 86400
)

// TaskStore 是任务服务所需的最小数据访问契约（接口隔离）。
// 注意：service 包已有认证用的 Store 接口，这里必须使用不同名字。
type TaskStore interface {
	CreateTask(ctx context.Context, task domain.Task, event domain.TaskEvent) error
	CreateTaskIdempotent(ctx context.Context, task domain.Task, event domain.TaskEvent, key, requestHash string) (store.IdempotentCreateResult, error)
	GetTask(ctx context.Context, id string) (store.TaskWithOwner, error)
	ListTasksByOwner(ctx context.Context, ownerID string, status *domain.TaskStatus) ([]domain.Task, error)
	ListAllTasks(ctx context.Context, status *domain.TaskStatus) ([]store.TaskWithOwner, error)
	ListEvents(ctx context.Context, taskID string) ([]store.TaskEventWithActor, error)
	ListNodeUsage(ctx context.Context) ([]domain.NodeUsage, error)
	ListRunningTaskNamesByNode(ctx context.Context) (map[string][]string, error)
	ClusterStats(ctx context.Context) (store.ClusterSummary, error)
	MaxNodeGPUs(ctx context.Context) (int, error)
	ApplyTransition(ctx context.Context, tr domain.Transition) (bool, error)
}

// Scheduler 是任务服务依赖的调度入口；*scheduler.Scheduler 满足该接口。
type Scheduler interface {
	RunOnce(ctx context.Context) (int, error)
}

// TaskService 编排任务提交、状态转移、权限判断与查询。
type TaskService struct {
	store   TaskStore
	sched   Scheduler
	clk     clock.Clock
	metrics *metrics.Metrics
}

// TaskServiceOption 用于可选依赖注入。
type TaskServiceOption func(*TaskService)

// WithTaskMetrics 注入指标采集；nil 时全部为空操作。
func WithTaskMetrics(m *metrics.Metrics) TaskServiceOption {
	return func(s *TaskService) {
		s.metrics = m
	}
}

// NewTaskService 构造任务服务；sched 可为 nil（仅查询场景）。
func NewTaskService(store TaskStore, sched Scheduler, clk clock.Clock, opts ...TaskServiceOption) *TaskService {
	if clk == nil {
		clk = clock.NewRealClock()
	}
	svc := &TaskService{store: store, sched: sched, clk: clk}
	for _, opt := range opts {
		opt(svc)
	}
	return svc
}

// SubmitInput 是提交任务的业务输入。
type SubmitInput struct {
	Name        string
	GPUCount    int
	DurationSec *int
}

// TaskView 是任务与其所有者、事件时间线的组合。
type TaskView struct {
	Task          domain.Task
	OwnerUsername string
	Events        []store.TaskEventWithActor
}

// NodeView 是节点视图；RunningTasksVisible 为 true 时（管理员）才下发任务名。
type NodeView struct {
	Name                string
	TotalGPUs           int
	UsedGPUs            int
	FreeGPUs            int
	RunningTaskCnt      int
	RunningTasks        []string
	RunningTasksVisible bool
}

// ClusterView 是集群汇总视图。
type ClusterView struct {
	TotalGPUs int
	UsedGPUs  int
	FreeGPUs  int
	Queued    int
	Running   int
}

type transitionOp int

const (
	opComplete transitionOp = iota
	opCancel
)

type transitionAction int

const (
	actionInvalid transitionAction = iota
	actionIdempotent
	actionTransition
)

// Submit 校验输入、写入 QUEUED 任务与 SUBMITTED 事件，然后尝试调度一次。
// 不带幂等键的旧路径；带键提交走 SubmitWithIdempotency。
func (s *TaskService) Submit(ctx context.Context, owner *domain.User, in SubmitInput) (*TaskView, error) {
	view, _, err := s.SubmitWithIdempotency(ctx, owner, in, "")
	return view, err
}

// SubmitWithIdempotency 是带可选 Idempotency-Key 的提交入口。
// key 为空时保持旧行为；key 非空时按 (owner_id, key) 去重：
//   - 首次：创建任务、触发一次调度，replayed=false；
//   - 重放：返回原任务，不重复调度、不重复发通知，replayed=true；
//   - 同 key 不同请求：ErrIdempotencyKeyReused。
func (s *TaskService) SubmitWithIdempotency(ctx context.Context, owner *domain.User, in SubmitInput, idempotencyKey string) (*TaskView, bool, error) {
	if owner == nil {
		return nil, false, domain.ErrUnauthorized
	}

	name := strings.TrimSpace(in.Name)
	if length := utf8.RuneCountInString(name); length < 1 || length > taskNameMaxRunes {
		return nil, false, domain.ErrInvalidName
	}

	maxGPUs, err := s.store.MaxNodeGPUs(ctx)
	if err != nil {
		return nil, false, fmt.Errorf("查询节点容量失败：%w", err)
	}
	if in.GPUCount < 1 || in.GPUCount > maxGPUs {
		return nil, false, domain.NewError(400, "INVALID_GPU_COUNT",
			fmt.Sprintf("GPU 数量必须在 1 到 %d 之间", maxGPUs))
	}

	if in.DurationSec != nil && (*in.DurationSec < 1 || *in.DurationSec > taskDurationMax) {
		return nil, false, domain.ErrInvalidDuration
	}

	now := s.now()
	actorID := owner.ID
	task := domain.Task{
		ID:          uuid.NewString(),
		OwnerID:     owner.ID,
		Name:        name,
		GPUCount:    in.GPUCount,
		Status:      domain.TaskQueued,
		DurationSec: cloneInt(in.DurationSec),
		CreatedAt:   now,
	}
	event := domain.TaskEvent{
		TaskID:    task.ID,
		ActorID:   &actorID,
		Type:      "SUBMITTED",
		Detail:    "提交任务",
		CreatedAt: now,
	}

	if idempotencyKey == "" {
		if err := s.store.CreateTask(ctx, task, event); err != nil {
			return nil, false, fmt.Errorf("创建任务失败：%w", err)
		}
		s.metrics.TaskSubmitted()
		s.runScheduler(ctx)
		view, err := s.taskView(ctx, task.ID)
		return view, false, err
	}

	res, err := s.store.CreateTaskIdempotent(ctx, task, event, idempotencyKey,
		taskRequestHash(name, in.GPUCount, in.DurationSec))
	if err != nil {
		return nil, false, err
	}
	view, err := s.taskView(ctx, res.TaskID)
	if err != nil {
		return nil, res.Replayed, err
	}
	if !res.Replayed {
		s.metrics.TaskSubmitted()
		s.runScheduler(ctx)
	}
	return view, res.Replayed, nil
}

// taskRequestHash 规范化提交字段，用于识别“同 key 不同请求”。
func taskRequestHash(name string, gpuCount int, duration *int) string {
	durationPart := "-"
	if duration != nil {
		durationPart = strconv.Itoa(*duration)
	}
	sum := sha256.Sum256([]byte("v1|" + name + "|" + strconv.Itoa(gpuCount) + "|" + durationPart))
	return hex.EncodeToString(sum[:])
}

// Complete 由用户或管理员完成 RUNNING 任务；终止态语义见 DESIGN §4.1。
func (s *TaskService) Complete(ctx context.Context, actor *domain.User, taskID string) (*TaskView, error) {
	return s.userTransition(ctx, actor, taskID, opComplete)
}

// Cancel 由用户或管理员取消 QUEUED/RUNNING 任务；终止态语义见 DESIGN §4.1。
func (s *TaskService) Cancel(ctx context.Context, actor *domain.User, taskID string) (*TaskView, error) {
	return s.userTransition(ctx, actor, taskID, opCancel)
}

// CompleteSystem 供 executor 调用：只把 RUNNING 任务原子地转为 COMPLETED。
// 任务不存在或已处于终止态时视为幂等成功；成功后触发一次调度。
func (s *TaskService) CompleteSystem(ctx context.Context, taskID string) error {
	for range 3 {
		current, err := s.store.GetTask(ctx, taskID)
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("读取待完成系统任务失败：%w", err)
		}
		if current.Task.Status != domain.TaskRunning {
			// 已被用户完成/取消，或从未运行：无需任何副作用。
			return nil
		}

		now := s.now()
		applied, err := s.store.ApplyTransition(ctx, domain.Transition{
			TaskID:     taskID,
			From:       domain.TaskRunning,
			To:         domain.TaskCompleted,
			FinishedAt: &now,
			Event: domain.TaskEvent{
				TaskID:    taskID,
				Type:      "COMPLETED",
				Detail:    "system 自动完成",
				CreatedAt: now,
			},
		})
		if err != nil {
			return fmt.Errorf("系统完成任务失败：%w", err)
		}
		if applied {
			s.metrics.TaskCompleted()
			s.runScheduler(ctx)
			return nil
		}
		// CAS 失败说明状态刚被并发改写，重读后按终止态返回。
	}
	return nil
}

// FailSystem 供执行器在真实工作负载失败时调用：只把 RUNNING 任务原子地转为
// COMPLETED 并写入 fail_reason。任务不存在或已处于终止态时视为幂等成功；
// 成功后触发一次调度，释放 GPU（DESIGN §10 第 4 点：Failed → COMPLETED(fail_reason)）。
func (s *TaskService) FailSystem(ctx context.Context, taskID, reason string) error {
	reason = strings.TrimSpace(reason)
	if reason == "" {
		reason = "Unknown"
	}

	for range 3 {
		current, err := s.store.GetTask(ctx, taskID)
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("读取待失败系统任务失败：%w", err)
		}
		if current.Task.Status != domain.TaskRunning {
			// 已被用户完成/取消，或从未运行：无需任何副作用。
			return nil
		}

		now := s.now()
		applied, err := s.store.ApplyTransition(ctx, domain.Transition{
			TaskID:     taskID,
			From:       domain.TaskRunning,
			To:         domain.TaskCompleted,
			FinishedAt: &now,
			FailReason: &reason,
			Event: domain.TaskEvent{
				TaskID:    taskID,
				Type:      "COMPLETED",
				Detail:    "system 失败：" + reason,
				CreatedAt: now,
			},
		})
		if err != nil {
			return fmt.Errorf("系统失败回写任务失败：%w", err)
		}
		if applied {
			s.metrics.TaskFailed()
			s.runScheduler(ctx)
			return nil
		}
		// CAS 失败说明状态刚被并发改写，重读后按终止态返回。
	}
	return nil
}

// Get 返回单个任务与事件时间线；越权按 404 处理。
func (s *TaskService) Get(ctx context.Context, actor *domain.User, taskID string) (*TaskView, error) {
	current, err := s.store.GetTask(ctx, taskID)
	if err != nil {
		return nil, mapTaskError(err)
	}
	if !canAccessTask(actor, current.Task.OwnerID) {
		return nil, domain.ErrTaskNotFound
	}

	events, err := s.store.ListEvents(ctx, taskID)
	if err != nil {
		return nil, fmt.Errorf("查询任务事件失败：%w", err)
	}
	return &TaskView{Task: current.Task, OwnerUsername: current.OwnerUsername, Events: events}, nil
}

// List 返回任务列表：普通用户强制只看自己，管理员看全部并带 owner_username。
func (s *TaskService) List(ctx context.Context, actor *domain.User, status *domain.TaskStatus) ([]TaskView, error) {
	if actor == nil {
		return nil, domain.ErrUnauthorized
	}

	views := make([]TaskView, 0)
	if actor.Role == domain.RoleAdmin {
		records, err := s.store.ListAllTasks(ctx, status)
		if err != nil {
			return nil, fmt.Errorf("查询任务列表失败：%w", err)
		}
		for _, record := range records {
			views = append(views, TaskView{Task: record.Task, OwnerUsername: record.OwnerUsername})
		}
		return views, nil
	}

	tasks, err := s.store.ListTasksByOwner(ctx, actor.ID, status)
	if err != nil {
		return nil, fmt.Errorf("查询任务列表失败：%w", err)
	}
	for _, task := range tasks {
		views = append(views, TaskView{Task: task, OwnerUsername: actor.Username})
	}
	return views, nil
}

// Nodes 返回节点使用情况；普通用户不含任务名，管理员额外返回 RUNNING 任务名。
func (s *TaskService) Nodes(ctx context.Context, actor *domain.User) ([]NodeView, error) {
	if actor == nil {
		return nil, domain.ErrUnauthorized
	}

	usages, err := s.store.ListNodeUsage(ctx)
	if err != nil {
		return nil, fmt.Errorf("查询节点使用情况失败：%w", err)
	}

	runningNames := map[string][]string(nil)
	if actor.Role == domain.RoleAdmin {
		runningNames, err = s.store.ListRunningTaskNamesByNode(ctx)
		if err != nil {
			return nil, fmt.Errorf("查询运行中任务名失败：%w", err)
		}
	}

	views := make([]NodeView, 0, len(usages))
	for _, usage := range usages {
		view := NodeView{
			Name:           usage.Name,
			TotalGPUs:      usage.TotalGPUs,
			UsedGPUs:       usage.UsedGPUs,
			FreeGPUs:       usage.TotalGPUs - usage.UsedGPUs,
			RunningTaskCnt: usage.RunningTaskCnt,
		}
		if actor.Role == domain.RoleAdmin {
			view.RunningTasksVisible = true
			view.RunningTasks = runningNames[usage.Name]
			if view.RunningTasks == nil {
				view.RunningTasks = []string{}
			}
		}
		views = append(views, view)
	}
	return views, nil
}

// Cluster 返回集群汇总。
func (s *TaskService) Cluster(ctx context.Context) (ClusterView, error) {
	stats, err := s.store.ClusterStats(ctx)
	if err != nil {
		return ClusterView{}, fmt.Errorf("查询集群汇总失败：%w", err)
	}
	free := max(stats.TotalGPUs-stats.UsedGPUs, 0)
	return ClusterView{
		TotalGPUs: stats.TotalGPUs,
		UsedGPUs:  stats.UsedGPUs,
		FreeGPUs:  free,
		Queued:    stats.Queued,
		Running:   stats.Running,
	}, nil
}

// userTransition 是用户完成/取消的统一状态机入口。
func (s *TaskService) userTransition(ctx context.Context, actor *domain.User, taskID string, op transitionOp) (*TaskView, error) {
	if actor == nil {
		return nil, domain.ErrUnauthorized
	}

	for range 3 {
		current, err := s.store.GetTask(ctx, taskID)
		if err != nil {
			return nil, mapTaskError(err)
		}
		if !canAccessTask(actor, current.Task.OwnerID) {
			return nil, domain.ErrTaskNotFound
		}

		action, target, eventType := decideTransition(current.Task.Status, op)
		switch action {
		case actionInvalid:
			return nil, domain.ErrInvalidTransition
		case actionIdempotent:
			return &TaskView{Task: current.Task, OwnerUsername: current.OwnerUsername}, nil
		case actionTransition:
			now := s.now()
			actorID := actor.ID
			applied, err := s.store.ApplyTransition(ctx, domain.Transition{
				TaskID:     taskID,
				From:       current.Task.Status,
				To:         target,
				FinishedAt: &now,
				Event: domain.TaskEvent{
					TaskID:    taskID,
					ActorID:   &actorID,
					Type:      eventType,
					Detail:    transitionDetail(op),
					CreatedAt: now,
				},
			})
			if err != nil {
				return nil, fmt.Errorf("任务状态转移失败：%w", err)
			}
			if !applied {
				// 状态被并发改写（例如调度器刚把它变成 RUNNING），重读后重新判定。
				continue
			}

			if op == opComplete {
				s.metrics.TaskCompleted()
			} else {
				s.metrics.TaskCanceled()
			}
			s.runScheduler(ctx)
			return s.taskView(ctx, taskID)
		}
	}
	return nil, domain.ErrInvalidTransition
}

// taskView 回读任务；includeEvents 为 true 时带事件时间线。
func (s *TaskService) taskView(ctx context.Context, taskID string) (*TaskView, error) {
	current, err := s.store.GetTask(ctx, taskID)
	if err != nil {
		return nil, mapTaskError(err)
	}
	return &TaskView{Task: current.Task, OwnerUsername: current.OwnerUsername}, nil
}

func (s *TaskService) runScheduler(ctx context.Context) {
	if s.sched == nil {
		return
	}
	start := time.Now()
	_, err := s.sched.RunOnce(ctx)
	s.metrics.ObserveScheduler(time.Since(start))
	if err != nil {
		// 业务写入已经成功；调度失败不应让客户端误以为提交失败。
		slog.Error("调度器执行失败", "error", err)
	}
}

func (s *TaskService) now() time.Time {
	return s.clk.Now().UTC()
}

func decideTransition(status domain.TaskStatus, op transitionOp) (transitionAction, domain.TaskStatus, string) {
	switch op {
	case opComplete:
		switch status {
		case domain.TaskQueued:
			return actionInvalid, "", ""
		case domain.TaskRunning:
			return actionTransition, domain.TaskCompleted, "COMPLETED"
		case domain.TaskCompleted:
			return actionIdempotent, "", ""
		case domain.TaskCanceled:
			return actionInvalid, "", ""
		}
	case opCancel:
		switch status {
		case domain.TaskQueued, domain.TaskRunning:
			return actionTransition, domain.TaskCanceled, "CANCELED"
		case domain.TaskCompleted:
			return actionInvalid, "", ""
		case domain.TaskCanceled:
			return actionIdempotent, "", ""
		}
	}
	return actionInvalid, "", ""
}

func transitionDetail(op transitionOp) string {
	if op == opComplete {
		return "完成任务"
	}
	return "取消任务"
}

func canAccessTask(actor *domain.User, ownerID string) bool {
	if actor == nil {
		return false
	}
	return actor.Role == domain.RoleAdmin || actor.ID == ownerID
}

func mapTaskError(err error) error {
	if errors.Is(err, sql.ErrNoRows) {
		return domain.ErrTaskNotFound
	}
	return fmt.Errorf("读取任务失败：%w", err)
}

func cloneInt(value *int) *int {
	if value == nil {
		return nil
	}
	cloned := *value
	return &cloned
}
