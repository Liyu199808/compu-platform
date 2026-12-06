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

	router := api.NewRouter(&api.Deps{
		Config: cfg,
		Store:  db,
		Clock:  clock.NewRealClock(),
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
