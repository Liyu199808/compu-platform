package notifier

import (
	"context"
	"log/slog"
	"sync"

	"github.com/Liyu199808/compu-platform/internal/metrics"
)

const (
	defaultEmailWorkers   = 4
	defaultEmailQueueSize = 256
)

type emailJob struct {
	taskID  string
	to      string
	subject string
	body    string
}

// EmailPool 是有界队列 + 固定 worker 的邮件发送器。
// Enqueue 不阻塞；队列满时丢弃并记日志，保证完成路径不被邮件拖慢。
type EmailPool struct {
	sender  EmailSender
	logger  *slog.Logger
	metrics *metrics.Metrics
	jobs    chan emailJob

	mu     sync.RWMutex
	closed bool
	wg     sync.WaitGroup
}

// NewEmailPool 启动固定数量 worker；workers/queueSize 非正数时使用默认值。
func NewEmailPool(sender EmailSender, logger *slog.Logger, m *metrics.Metrics, workers, queueSize int) *EmailPool {
	if workers <= 0 {
		workers = defaultEmailWorkers
	}
	if queueSize <= 0 {
		queueSize = defaultEmailQueueSize
	}
	if logger == nil {
		logger = slog.Default()
	}

	pool := &EmailPool{
		sender:  sender,
		logger:  logger,
		metrics: m,
		jobs:    make(chan emailJob, queueSize),
	}
	pool.wg.Add(workers)
	for i := 0; i < workers; i++ {
		go func() {
			defer pool.wg.Done()
			for job := range pool.jobs {
				pool.deliver(job)
			}
		}()
	}
	return pool
}

// Enqueue 非阻塞入队；返回 false 表示队列已满或已关闭。
func (p *EmailPool) Enqueue(job emailJob) bool {
	p.mu.RLock()
	defer p.mu.RUnlock()
	if p.closed {
		return false
	}

	select {
	case p.jobs <- job:
		p.metrics.EmailEnqueued()
		return true
	default:
		p.metrics.EmailDropped()
		p.logger.Warn("邮件队列已满，丢弃通知", "to", job.to, "task_id", job.taskID)
		return false
	}
}

// Close 停止接收新任务，等待队列排空；ctx 超时后返回错误。
func (p *EmailPool) Close(ctx context.Context) error {
	p.mu.Lock()
	if !p.closed {
		p.closed = true
		close(p.jobs)
	}
	p.mu.Unlock()

	done := make(chan struct{})
	go func() {
		p.wg.Wait()
		close(done)
	}()
	select {
	case <-done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (p *EmailPool) deliver(job emailJob) {
	// 邮件发送不能复用请求 context：HTTP handler 返回后它必然已被取消。
	ctx, cancel := context.WithTimeout(context.Background(), emailTimeout)
	defer cancel()

	if err := p.sender.Send(ctx, job.to, job.subject, job.body); err != nil {
		p.metrics.EmailSent("failure")
		p.logger.Error("发送完成通知邮件失败", "to", job.to, "task_id", job.taskID, "error", err)
		return
	}
	p.metrics.EmailSent("success")
}
