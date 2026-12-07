// Command server 启动 CompuPlatform HTTP 服务。
package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/Liyu199808/compu-platform/internal/api"
	"github.com/Liyu199808/compu-platform/internal/clock"
	"github.com/Liyu199808/compu-platform/internal/config"
	"github.com/Liyu199808/compu-platform/internal/executor"
	"github.com/Liyu199808/compu-platform/internal/scheduler"
	"github.com/Liyu199808/compu-platform/internal/service"
	"github.com/Liyu199808/compu-platform/internal/store"
)

func main() {
	if err := run(); err != nil {
		log.Fatalf("启动失败：%v", err)
	}
}

func run() error {
	cfg, err := config.Load()
	if err != nil {
		return fmt.Errorf("加载配置失败：%w", err)
	}

	db, err := store.Open(cfg.DBPath)
	if err != nil {
		return err
	}
	defer func() {
		if err := db.Close(); err != nil {
			log.Printf("关闭数据库失败：%v", err)
		}
	}()

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	if err := db.UpsertNodes(ctx, cfg.Nodes); err != nil {
		cancel()
		return fmt.Errorf("初始化节点配置失败：%w", err)
	}
	cancel()

	clk := clock.NewRealClock()
	runtime, err := newTaskRuntime(db, clk)
	if err != nil {
		return err
	}
	defer runtime.stop()

	router := api.NewRouter(&api.Deps{
		Config:      cfg,
		Store:       db,
		Clock:       clk,
		TaskService: runtime.taskSvc,
	})

	srv := &http.Server{
		Addr:              fmt.Sprintf(":%d", cfg.Port),
		Handler:           router,
		ReadHeaderTimeout: 5 * time.Second,
	}

	shutdownCtx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	errCh := make(chan error, 1)
	go func() {
		log.Printf("CompuPlatform 已启动，监听 http://localhost:%d（数据库：%s）", cfg.Port, cfg.DBPath)
		errCh <- srv.ListenAndServe()
	}()

	select {
	case err := <-errCh:
		if errors.Is(err, http.ErrServerClosed) {
			return nil
		}
		return fmt.Errorf("HTTP 服务异常退出：%w", err)
	case <-shutdownCtx.Done():
		log.Printf("收到退出信号，开始优雅关闭")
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

// newTaskRuntime 完成 DESIGN §6.4 的启动恢复：
// 先对 QUEUED 调度一次，再启动 executor 补完成停机期间到期的任务。
// scheduler 只构造一次，HTTP 路由通过 Deps.TaskService 复用同一实例，
// 保证进程内调度互斥锁唯一。
func newTaskRuntime(db *store.DB, clk clock.Clock) (*taskRuntime, error) {
	sched := scheduler.New(db, clk)
	svc := service.NewTaskService(db, sched, clk)

	startupCtx, cancelStartup := context.WithTimeout(context.Background(), 10*time.Second)
	scheduled, err := sched.RunOnce(startupCtx)
	cancelStartup()
	if err != nil {
		return nil, fmt.Errorf("启动调度失败：%w", err)
	}
	log.Printf("启动调度完成：本轮调度 %d 个任务", scheduled)

	execCtx, stopExecutor := context.WithCancel(context.Background())
	execDone := make(chan struct{})
	exec := executor.New(db, svc.CompleteSystem, clk)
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
