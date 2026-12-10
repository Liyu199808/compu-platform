// Package metrics 定义 Prometheus 指标与独立监听入口。
// 指标 label 只使用有界取值（方法/路由模板/状态码），不包含 task/user 等高基数维度。
package metrics

import (
	"context"
	"net"
	"net/http"
	"strconv"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promhttp"
)

const namespace = "cp"

// ClusterStats 是抓取时读取的集群快照；由调用方注入查询函数。
type ClusterStats struct {
	Queued    int
	Running   int
	UsedGPUs  int
	TotalGPUs int
}

// Metrics 持有独立 Registry 与全部指标。
type Metrics struct {
	registry *prometheus.Registry

	httpRequests *prometheus.CounterVec
	httpDuration *prometheus.HistogramVec
	httpInFlight prometheus.Gauge

	tasksSubmitted prometheus.Counter
	tasksCompleted prometheus.Counter
	tasksCanceled  prometheus.Counter
	tasksFailed    prometheus.Counter

	schedulerDuration prometheus.Histogram

	emailEnqueued prometheus.Counter
	emailSent     *prometheus.CounterVec
	emailDropped  prometheus.Counter

	sseConnections prometheus.Gauge
}

// New 构造指标集并注册到独立 Registry。
func New() *Metrics {
	m := &Metrics{
		registry: prometheus.NewRegistry(),
		httpRequests: prometheus.NewCounterVec(prometheus.CounterOpts{
			Namespace: namespace,
			Name:      "http_requests_total",
			Help:      "HTTP 请求总数。",
		}, []string{"method", "route", "status"}),
		httpDuration: prometheus.NewHistogramVec(prometheus.HistogramOpts{
			Namespace: namespace,
			Name:      "http_request_duration_seconds",
			Help:      "HTTP 请求耗时（SSE 不计入）。",
			Buckets:   prometheus.DefBuckets,
		}, []string{"method", "route"}),
		httpInFlight: prometheus.NewGauge(prometheus.GaugeOpts{
			Namespace: namespace,
			Name:      "http_in_flight",
			Help:      "当前处理中的 HTTP 请求数。",
		}),
		tasksSubmitted: prometheus.NewCounter(prometheus.CounterOpts{
			Namespace: namespace,
			Name:      "tasks_submitted_total",
			Help:      "成功提交的任务数。",
		}),
		tasksCompleted: prometheus.NewCounter(prometheus.CounterOpts{
			Namespace: namespace,
			Name:      "tasks_completed_total",
			Help:      "成功完成的任务数。",
		}),
		tasksCanceled: prometheus.NewCounter(prometheus.CounterOpts{
			Namespace: namespace,
			Name:      "tasks_canceled_total",
			Help:      "取消的任务数。",
		}),
		tasksFailed: prometheus.NewCounter(prometheus.CounterOpts{
			Namespace: namespace,
			Name:      "tasks_failed_total",
			Help:      "以失败原因结束的任务数。",
		}),
		schedulerDuration: prometheus.NewHistogram(prometheus.HistogramOpts{
			Namespace: namespace,
			Name:      "scheduler_duration_seconds",
			Help:      "单轮调度耗时。",
			Buckets:   prometheus.DefBuckets,
		}),
		emailEnqueued: prometheus.NewCounter(prometheus.CounterOpts{
			Namespace: namespace,
			Name:      "email_enqueued_total",
			Help:      "进入发送队列的邮件数。",
		}),
		emailSent: prometheus.NewCounterVec(prometheus.CounterOpts{
			Namespace: namespace,
			Name:      "email_sent_total",
			Help:      "邮件发送结果计数。",
		}, []string{"result"}),
		emailDropped: prometheus.NewCounter(prometheus.CounterOpts{
			Namespace: namespace,
			Name:      "email_dropped_total",
			Help:      "因队列满或未配置而丢弃的邮件数。",
		}),
		sseConnections: prometheus.NewGauge(prometheus.GaugeOpts{
			Namespace: namespace,
			Name:      "sse_connections",
			Help:      "当前 SSE 连接数。",
		}),
	}

	m.registry.MustRegister(
		m.httpRequests,
		m.httpDuration,
		m.httpInFlight,
		m.tasksSubmitted,
		m.tasksCompleted,
		m.tasksCanceled,
		m.tasksFailed,
		m.schedulerDuration,
		m.emailEnqueued,
		m.emailSent,
		m.emailDropped,
		m.sseConnections,
	)
	return m
}

// Registry 返回指标注册表，供 promhttp 使用。
func (m *Metrics) Registry() *prometheus.Registry {
	if m == nil {
		return nil
	}
	return m.registry
}

// HTTPInFlight 调整当前处理中的 HTTP 请求数。
func (m *Metrics) HTTPInFlight(delta int) {
	if m != nil {
		m.httpInFlight.Add(float64(delta))
	}
}

// ObserveHTTPRequest 记录一次 HTTP 请求；SSE 只计请求数，不计耗时。
func (m *Metrics) ObserveHTTPRequest(method, route string, status int, duration time.Duration) {
	if m == nil {
		return
	}
	m.httpRequests.WithLabelValues(method, route, strconv.Itoa(status)).Inc()
	if route != "/api/events" {
		m.httpDuration.WithLabelValues(method, route).Observe(duration.Seconds())
	}
}

// TaskSubmitted 记录一次成功提交。
func (m *Metrics) TaskSubmitted() {
	if m != nil {
		m.tasksSubmitted.Inc()
	}
}

// TaskCompleted 记录一次成功完成。
func (m *Metrics) TaskCompleted() {
	if m != nil {
		m.tasksCompleted.Inc()
	}
}

// TaskCanceled 记录一次取消。
func (m *Metrics) TaskCanceled() {
	if m != nil {
		m.tasksCanceled.Inc()
	}
}

// TaskFailed 记录一次失败完成（带 fail_reason）。
func (m *Metrics) TaskFailed() {
	if m != nil {
		m.tasksFailed.Inc()
	}
}

// ObserveScheduler 记录一轮调度耗时。
func (m *Metrics) ObserveScheduler(duration time.Duration) {
	if m != nil {
		m.schedulerDuration.Observe(duration.Seconds())
	}
}

// EmailEnqueued 记录一封进入队列的邮件。
func (m *Metrics) EmailEnqueued() {
	if m != nil {
		m.emailEnqueued.Inc()
	}
}

// EmailSent 记录一次发送结果（success / failure）。
func (m *Metrics) EmailSent(result string) {
	if m != nil {
		m.emailSent.WithLabelValues(result).Inc()
	}
}

// EmailDropped 记录一封被丢弃的邮件。
func (m *Metrics) EmailDropped() {
	if m != nil {
		m.emailDropped.Inc()
	}
}

// SSEConnection 调整当前 SSE 连接数。
func (m *Metrics) SSEConnection(delta int) {
	if m != nil {
		m.sseConnections.Add(float64(delta))
	}
}

// RegisterClusterCollector 注册抓取时读取的队列/运行/GPU 指标。
func (m *Metrics) RegisterClusterCollector(gather func(context.Context) (ClusterStats, error)) {
	if m == nil || gather == nil {
		return
	}
	m.registry.MustRegister(&clusterCollector{
		queue:    prometheus.NewDesc(namespace+"_queue_depth", "当前排队任务数。", nil, nil),
		running:  prometheus.NewDesc(namespace+"_running_tasks", "当前运行中任务数。", nil, nil),
		gpuUsed:  prometheus.NewDesc(namespace+"_gpu_used", "当前占用的 GPU 数。", nil, nil),
		gpuTotal: prometheus.NewDesc(namespace+"_gpu_total", "集群 GPU 总量。", nil, nil),
		gather:   gather,
	})
}

type clusterCollector struct {
	queue    *prometheus.Desc
	running  *prometheus.Desc
	gpuUsed  *prometheus.Desc
	gpuTotal *prometheus.Desc
	gather   func(context.Context) (ClusterStats, error)
}

func (c *clusterCollector) Describe(ch chan<- *prometheus.Desc) {
	ch <- c.queue
	ch <- c.running
	ch <- c.gpuUsed
	ch <- c.gpuTotal
}

func (c *clusterCollector) Collect(ch chan<- prometheus.Metric) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	stats, err := c.gather(ctx)
	if err != nil {
		return
	}
	ch <- prometheus.MustNewConstMetric(c.queue, prometheus.GaugeValue, float64(stats.Queued))
	ch <- prometheus.MustNewConstMetric(c.running, prometheus.GaugeValue, float64(stats.Running))
	ch <- prometheus.MustNewConstMetric(c.gpuUsed, prometheus.GaugeValue, float64(stats.UsedGPUs))
	ch <- prometheus.MustNewConstMetric(c.gpuTotal, prometheus.GaugeValue, float64(stats.TotalGPUs))
}

// StartServer 在 addr 上启动独立的 /metrics 监听；绑定失败会同步返回错误。
func StartServer(addr string, registry *prometheus.Registry, logger interface {
	Error(msg string, args ...any)
}) (*http.Server, error) {
	mux := http.NewServeMux()
	mux.Handle("/metrics", promhttp.HandlerFor(registry, promhttp.HandlerOpts{}))

	listener, err := net.Listen("tcp", addr)
	if err != nil {
		return nil, err
	}

	srv := &http.Server{
		Handler:           mux,
		ReadHeaderTimeout: 5 * time.Second,
		IdleTimeout:       60 * time.Second,
	}
	go func() {
		if err := srv.Serve(listener); err != nil && err != http.ErrServerClosed && logger != nil {
			logger.Error("metrics server stopped", "error", err)
		}
	}()
	return srv, nil
}
