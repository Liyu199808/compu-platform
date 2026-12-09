// Package notifier 负责任务完成后的通知：站内 SSE 事件与可选邮件。
//
// 通知只由状态转移的 CAS 赢家触发一次（见 service.NotifyHook）；邮件为可选项，
// 未配置 SMTP 时自动跳过，发送失败只记录日志，绝不影响 API 响应。
package notifier

import (
	"context"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/Liyu199808/compu-platform/internal/domain"
	"github.com/Liyu199808/compu-platform/internal/eventhub"
	"github.com/Liyu199808/compu-platform/internal/metrics"
)

// emailTimeout 是单封邮件的发送上限（DESIGN §8.4）。
const emailTimeout = 5 * time.Second

// Notifier 是完成通知契约（TASKS §2.4）。
type Notifier interface {
	TaskCompleted(ctx context.Context, task domain.Task, user domain.User)
}

// EmailSender 是可替换的邮件发送端；SMTPMailer 是生产实现，测试可用假实现。
type EmailSender interface {
	Send(ctx context.Context, to, subject, body string) error
}

// CompositeNotifier 先发站内事件，再异步发邮件。
type CompositeNotifier struct {
	hub     eventhub.Publisher
	email   EmailSender
	logger  *slog.Logger
	metrics *metrics.Metrics
	pool    *EmailPool
}

// CompositeOption 用于可选依赖注入。
type CompositeOption func(*CompositeNotifier)

// WithNotifierMetrics 注入指标采集；nil 时为空操作。
func WithNotifierMetrics(m *metrics.Metrics) CompositeOption {
	return func(n *CompositeNotifier) {
		n.metrics = m
	}
}

// NewCompositeNotifier 构造组合通知器；hub / email 可为 nil。
func NewCompositeNotifier(hub eventhub.Publisher, email EmailSender, logger *slog.Logger, opts ...CompositeOption) *CompositeNotifier {
	if logger == nil {
		logger = slog.Default()
	}
	n := &CompositeNotifier{hub: hub, email: email, logger: logger}
	for _, opt := range opts {
		opt(n)
	}
	if email != nil {
		n.pool = NewEmailPool(email, logger, n.metrics, 0, 0)
	}
	return n
}

// Close 停止邮件 worker 并等待队列排空；应在优雅关闭时调用。
func (n *CompositeNotifier) Close(ctx context.Context) error {
	if n == nil || n.pool == nil {
		return nil
	}
	return n.pool.Close(ctx)
}

// TaskCompleted 发布 task.updated，并在用户开启邮件通知时异步发送一封邮件。
func (n *CompositeNotifier) TaskCompleted(_ context.Context, task domain.Task, user domain.User) {
	if n.hub != nil {
		n.hub.Publish(eventhub.NewTaskUpdatedEvent(task.OwnerID, eventhub.TaskUpdatedFrom(task)))
	}

	if n.email == nil || !user.EmailNotify || user.Email == nil {
		return
	}
	to := strings.TrimSpace(*user.Email)
	if to == "" {
		return
	}

	subject, body := CompletionMessage(task)
	if n.pool == nil {
		return
	}
	n.pool.Enqueue(emailJob{taskID: task.ID, to: to, subject: subject, body: body})
}

// CompletionMessage 生成完成通知邮件的主题与正文。
// 任务带 fail_reason 时按失败通知生成；主题中的任务名会清洗 CR/LF，避免邮件头注入。
func CompletionMessage(task domain.Task) (subject, body string) {
	name := sanitizeHeader(task.Name)

	node := "未分配"
	if task.NodeName != nil && *task.NodeName != "" {
		node = *task.NodeName
	}
	finished := ""
	if task.FinishedAt != nil {
		finished = task.FinishedAt.UTC().Truncate(time.Second).Format(time.RFC3339)
	}

	if task.FailReason != nil {
		subject = "[CompuPlatform] 任务失败：" + name
		body = fmt.Sprintf(
			"任务失败。\n\n名称：%s\nID：%s\nGPU 数量：%d\n节点：%s\n失败原因：%s\n结束时间：%s\n",
			name, task.ID, task.GPUCount, node, *task.FailReason, finished,
		)
		return subject, body
	}

	subject = "[CompuPlatform] 任务已完成：" + name
	body = fmt.Sprintf(
		"任务已完成。\n\n名称：%s\nID：%s\nGPU 数量：%d\n节点：%s\n完成时间：%s\n",
		name, task.ID, task.GPUCount, node, finished,
	)
	return subject, body
}

func sanitizeHeader(value string) string {
	return strings.NewReplacer("\r", " ", "\n", " ").Replace(value)
}
