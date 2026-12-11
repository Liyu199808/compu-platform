// Command server 启动 CompuPlatform HTTP 服务。
package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/Liyu199808/compu-platform/internal/api"
	"github.com/Liyu199808/compu-platform/internal/clock"
	"github.com/Liyu199808/compu-platform/internal/config"
	"github.com/Liyu199808/compu-platform/internal/eventhub"
	"github.com/Liyu199808/compu-platform/internal/executor"
	"github.com/Liyu199808/compu-platform/internal/logging"
	"github.com/Liyu199808/compu-platform/internal/metrics"
	"github.com/Liyu199808/compu-platform/internal/notifier"
	"github.com/Liyu199808/compu-platform/internal/scheduler"
	"github.com/Liyu199808/compu-platform/internal/service"
	"github.com/Liyu199808/compu-platform/internal/store"
)

func main() {
	if err := run(); err != nil {
		slog.Error("启动失败", "error", err)
		os.Exit(1)
	}
}

func run() error {
	cfg, err := config.Load()
	if err != nil {
		return fmt.Errorf("加载配置失败：%w", err)
	}

	logger := logging.New(cfg.LogFormat)
	slog.SetDefault(logger)

	db, err := store.Open(cfg.DBPath)
	if err != nil {
		return err
	}
	defer func() {
		if err := db.Close(); err != nil {
			slog.Error("关闭数据库失败", "error", err)
		}
	}()

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	if err := db.UpsertNodes(ctx, cfg.Nodes); err != nil {
		cancel()
		return fmt.Errorf("初始化节点配置失败：%w", err)
	}
	cancel()

	clk := clock.NewRealClock()

	// 过期会话清理：启动时先跑一次，之后每小时一次；随优雅关闭停止。
	cleanupCtx, stopCleaner := context.WithCancel(context.Background())
	cleanerDone := make(chan struct{})
	go func() {
		defer close(cleanerDone)
		service.NewSessionCleaner(db, clk).Run(cleanupCtx)
	}()
	defer func() {
		stopCleaner()
		<-cleanerDone
	}()

	m := metrics.New()
	m.RegisterClusterCollector(func(ctx context.Context) (metrics.ClusterStats, error) {
		stats, err := db.ClusterStats(ctx)
		if err != nil {
			return metrics.ClusterStats{}, err
		}
		return metrics.ClusterStats{
			Queued:    stats.Queued,
			Running:   stats.Running,
			UsedGPUs:  stats.UsedGPUs,
			TotalGPUs: stats.TotalGPUs,
		}, nil
	})

	hub := eventhub.NewHub()
	mailer := notifier.NewSMTPMailer(cfg.SMTP, log.Default())
	completionNotifier := notifier.NewCompositeNotifier(hub, mailer, logger, notifier.WithNotifierMetrics(m))
	defer func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := completionNotifier.Close(ctx); err != nil {
			slog.Error("关闭邮件队列失败", "error", err)
		}
	}()

	// 运行时与 SSE 共享同一个 hub：任务创建、调度、完成的事件都会进入同一条总线。
	runtime, err := newTaskRuntimeWithNotifier(db, clk, hub, completionNotifier, m)
	if err != nil {
		return err
	}
	defer runtime.stop()

	router := api.NewRouter(&api.Deps{
		Config:      cfg,
		Store:       db,
		Clock:       clk,
		TaskService: runtime.taskSvc,
		Events:      hub,
		Notifier:    completionNotifier,
		Metrics:     m,
	})

	var metricsSrv *http.Server
	if cfg.MetricsAddr != "" {
		metricsSrv, err = metrics.StartServer(cfg.MetricsAddr, m.Registry(), logger)
		if err != nil {
			return fmt.Errorf("启动指标服务失败：%w", err)
		}
		slog.Info("指标服务已启动", "addr", cfg.MetricsAddr)
		defer func() {
			shutdownCtx, shutdownCancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer shutdownCancel()
			if err := metricsSrv.Shutdown(shutdownCtx); err != nil {
				slog.Error("关闭指标服务失败", "error", err)
			}
		}()
	}

	srv := &http.Server{
		Addr:              fmt.Sprintf(":%d", cfg.Port),
		Handler:           router,
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       15 * time.Second,
		IdleTimeout:       60 * time.Second,
		MaxHeaderBytes:    1 << 20,
		// 不设 WriteTimeout：SSE 是长连接，写超时由 handler 内部逐帧控制。
	}
	// SSE 是长连接；关闭 hub 让 handler 退出，避免优雅关闭超时。
	srv.RegisterOnShutdown(hub.CloseAll)

	shutdownCtx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	errCh := make(chan error, 1)
	go func() {
		slog.Info("CompuPlatform 已启动", "url", fmt.Sprintf("http://localhost:%d", cfg.Port), "db", cfg.DBPath)
		errCh <- srv.ListenAndServe()
	}()

	select {
	case err := <-errCh:
		if errors.Is(err, http.ErrServerClosed) {
			return nil
		}
		return fmt.Errorf("HTTP 服务异常退出：%w", err)
	case <-shutdownCtx.Done():
		slog.Info("收到退出信号，开始优雅关闭")
	}

	ctx, cancel = context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := srv.Shutdown(ctx); err != nil {
		return fmt.Errorf("优雅关闭失败：%w", err)
	}
	return nil
}

// taskRuntime 持有 HTTP 路由与 executor 共享的任务服务。
type taskRuntime struct {
	taskSvc *service.TaskService
	stop    func()
}

// newTaskRuntime 只构造运行时、不注入通知依赖，便于既有测试与独立启动。
func newTaskRuntime(db *store.DB, clk clock.Clock) (*taskRuntime, error) {
	return newTaskRuntimeWithNotifier(db, clk, nil, nil, nil)
}

// newTaskRuntimeWithNotifier 完成 DESIGN §6.4 的启动恢复：
// 先对 QUEUED 调度一次，再启动 executor 补完成停机期间到期的任务。
// scheduler 只构造一次，HTTP 路由通过 Deps.TaskService 复用同一实例，
// 保证进程内调度互斥锁唯一。
//
// 构造 scheduler/service 之前先给 Store 包上通知钩子：HTTP 的 Complete 与
// executor 的 CompleteSystem 都会经过同一个装饰后实例，因此自动完成也会发通知。
func newTaskRuntimeWithNotifier(db *store.DB, clk clock.Clock, hub *eventhub.Hub, n notifier.Notifier, m *metrics.Metrics) (*taskRuntime, error) {
	var taskStore service.NotificationStore = db
	if hub != nil || n != nil {
		hook := service.NewNotifyHook(db, hub, n)
		taskStore = service.WithNotifications(db, hook)
	}

	sched := scheduler.New(taskStore, clk)
	svc := service.NewTaskService(taskStore, sched, clk, service.WithTaskMetrics(m))

	startupCtx, cancelStartup := context.WithTimeout(context.Background(), 10*time.Second)
	scheduled, err := sched.RunOnce(startupCtx)
	cancelStartup()
	if err != nil {
		return nil, fmt.Errorf("启动调度失败：%w", err)
	}
	slog.Info("启动调度完成", "scheduled", scheduled)

	execCtx, stopExecutor := context.WithCancel(context.Background())
	execDone := make(chan struct{})
	// executor 每轮 tick 顺带执行一次调度兜底：提交/完成/取消后的同步调度
	// 可能因客户端断开或瞬时错误失败，这里保证 QUEUED 任务最终会被调度。
	exec := executor.New(db, svc.CompleteSystem, clk, executor.WithScheduler(sched.RunOnce))
	go func() {
		defer close(execDone)
		exec.Run(execCtx)
	}()

	return &taskRuntime{
		taskSvc: svc,
		stop: func() {
			stopExecutor()
			<-execDone
		},
	}, nil
}
