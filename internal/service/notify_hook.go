package service

import (
	"context"
	"log/slog"
	"runtime/debug"
	"time"

	"github.com/Liyu199808/compu-platform/internal/domain"
	"github.com/Liyu199808/compu-platform/internal/eventhub"
	"github.com/Liyu199808/compu-platform/internal/notifier"
	"github.com/Liyu199808/compu-platform/internal/store"
)

// notifyTimeout 是通知钩子内部读库的上限，避免后台副作用无限挂起。
const notifyTimeout = 5 * time.Second

// UserLookup 是通知所需的最小用户查询契约。
type UserLookup interface {
	UserByID(ctx context.Context, id string) (domain.User, error)
}

// NotificationStore 是 TaskStore 与调度器窄接口的并集。
// 装饰器会同时注入 scheduler 与 TaskService，因此必须包含调度所需的两个方法。
type NotificationStore interface {
	TaskStore
	ListQueued(ctx context.Context) ([]domain.Task, error)
	FreeGPUsByNode(ctx context.Context) (map[string]int, error)
	NodeTotalGPUs(ctx context.Context) (map[string]int, error)
}

// NotificationReader 是通知钩子读取任务、集群与用户的最小契约。
type NotificationReader interface {
	UserLookup
	GetTask(ctx context.Context, id string) (store.TaskWithOwner, error)
	ClusterStats(ctx context.Context) (store.ClusterSummary, error)
}

// NotifyHook 在状态写入成功后发布 SSE 事件并触发完成通知。
//
// 它是「Hooks 接口注入」的落地：不修改 TaskService 的状态机代码，
// 而是在构造 TaskService 时用 WithNotifications 包一层 Store。
type NotifyHook struct {
	reader   NotificationReader
	hub      eventhub.Publisher
	notifier notifier.Notifier
}

// NewNotifyHook 构造通知钩子；hub 与 n 均可为 nil（只做部分通知）。
func NewNotifyHook(reader NotificationReader, hub eventhub.Publisher, n notifier.Notifier) *NotifyHook {
	return &NotifyHook{reader: reader, hub: hub, notifier: n}
}

// WithNotifications 用通知钩子包装 Store：只覆盖 CreateTask 与 ApplyTransition，
// 其余方法透传，TaskService 与 Scheduler 的行为不受影响。
func WithNotifications(inner NotificationStore, hook *NotifyHook) NotificationStore {
	if inner == nil || hook == nil {
		return inner
	}
	return &notifyingStore{NotificationStore: inner, hook: hook}
}

type notifyingStore struct {
	NotificationStore
	hook *NotifyHook
}

var _ NotificationStore = (*notifyingStore)(nil)

func (s *notifyingStore) CreateTask(ctx context.Context, task domain.Task, event domain.TaskEvent) error {
	if err := s.NotificationStore.CreateTask(ctx, task, event); err != nil {
		return err
	}
	s.hook.safe(func() { s.hook.onCreated(ctx, task) })
	return nil
}

// CreateTaskIdempotent 只在真正创建（非重放）时发布创建事件，避免重试造成重复 SSE。
func (s *notifyingStore) CreateTaskIdempotent(ctx context.Context, task domain.Task, event domain.TaskEvent, key, requestHash string) (store.IdempotentCreateResult, error) {
	res, err := s.NotificationStore.CreateTaskIdempotent(ctx, task, event, key, requestHash)
	if err != nil || res.Replayed {
		return res, err
	}
	s.hook.safe(func() { s.hook.onCreated(ctx, task) })
	return res, nil
}

func (s *notifyingStore) ApplyTransition(ctx context.Context, tr domain.Transition) (bool, error) {
	applied, err := s.NotificationStore.ApplyTransition(ctx, tr)
	if err != nil || !applied {
		return applied, err
	}
	if tr.From == tr.To {
		// 防御性检查：同状态 CAS 不应重复通知。
		return true, nil
	}
	s.hook.safe(func() { s.hook.onTransition(ctx, tr) })
	return true, nil
}

// safe 保证通知逻辑绝不会把已提交的状态转移变成错误，也不会让 panic 逃进调度循环。
func (h *NotifyHook) safe(fn func()) {
	defer func() {
		if r := recover(); r != nil {
			slog.Error("通知钩子 panic", "panic", r, "stack", string(debug.Stack()))
		}
	}()
	fn()
}

func (h *NotifyHook) onCreated(ctx context.Context, task domain.Task) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), notifyTimeout)
	defer cancel()

	h.publishTask(task)
	h.publishCluster(ctx)
}

func (h *NotifyHook) onTransition(ctx context.Context, tr domain.Transition) {
	// 状态已提交；客户端断开不应导致通知丢失，因此不复用请求 context 的取消信号。
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), notifyTimeout)
	defer cancel()

	if h.reader == nil {
		return
	}

	withOwner, err := h.reader.GetTask(ctx, tr.TaskID)
	if err != nil {
		slog.Error("读取任务失败，跳过 task.updated", "task_id", tr.TaskID, "error", err)
	} else {
		task := withOwner.Task
		// 状态以本次 CAS 的目标为准，避免提交后又发生一次转移导致事件状态错位。
		task.Status = tr.To
		if tr.NodeName != nil {
			task.NodeName = tr.NodeName
		}
		if tr.StartedAt != nil {
			task.StartedAt = tr.StartedAt
		}
		if tr.FinishedAt != nil {
			task.FinishedAt = tr.FinishedAt
		}
		if tr.FailReason != nil {
			task.FailReason = tr.FailReason
		}
		h.notifyTask(ctx, task)
	}

	h.publishCluster(ctx)
}

func (h *NotifyHook) notifyTask(ctx context.Context, task domain.Task) {
	if task.Status == domain.TaskCompleted && h.notifier != nil {
		user, err := h.reader.UserByID(ctx, task.OwnerID)
		if err == nil {
			// CompositeNotifier 自己负责发布 task.updated 与异步邮件。
			h.notifier.TaskCompleted(ctx, task, user)
			return
		}
		slog.Error("读取任务所有者失败，回退为站内事件", "task_id", task.ID, "error", err)
	}

	h.publishTask(task)
}

func (h *NotifyHook) publishTask(task domain.Task) {
	if h.hub == nil {
		return
	}
	h.hub.Publish(eventhub.NewTaskUpdatedEvent(task.OwnerID, eventhub.TaskUpdatedFrom(task)))
}

func (h *NotifyHook) publishCluster(ctx context.Context) {
	if h.hub == nil || h.reader == nil {
		return
	}
	stats, err := h.reader.ClusterStats(ctx)
	if err != nil {
		slog.Error("读取集群汇总失败，跳过 cluster.updated", "error", err)
		return
	}
	h.hub.Publish(eventhub.NewClusterUpdatedEvent(eventhub.ClusterUpdatedPayload{
		Queued:    stats.Queued,
		Running:   stats.Running,
		UsedGPUs:  stats.UsedGPUs,
		TotalGPUs: stats.TotalGPUs,
	}))
}
