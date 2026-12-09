package service

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"github.com/Liyu199808/compu-platform/internal/clock"
)

const (
	sessionCleanupInterval = time.Hour
	sessionCleanupTimeout  = 5 * time.Second
)

// SessionCleanerStore 是会话清理所需的最小数据访问契约。
type SessionCleanerStore interface {
	DeleteExpiredSessions(ctx context.Context, now time.Time) (int64, error)
}

// SessionCleaner 周期性删除已过期会话；登录态校验仍由 Authenticate 负责。
type SessionCleaner struct {
	store    SessionCleanerStore
	clk      clock.Clock
	interval time.Duration
}

// SessionCleanerOption 用于测试调整清理周期。
type SessionCleanerOption func(*SessionCleaner)

// WithSessionCleanupInterval 设置清理周期；非正数忽略。
func WithSessionCleanupInterval(d time.Duration) SessionCleanerOption {
	return func(c *SessionCleaner) {
		if d > 0 {
			c.interval = d
		}
	}
}

// NewSessionCleaner 构造会话清理器。
func NewSessionCleaner(store SessionCleanerStore, clk clock.Clock, opts ...SessionCleanerOption) *SessionCleaner {
	if clk == nil {
		clk = clock.NewRealClock()
	}
	cleaner := &SessionCleaner{
		store:    store,
		clk:      clk,
		interval: sessionCleanupInterval,
	}
	for _, opt := range opts {
		opt(cleaner)
	}
	return cleaner
}

// CleanupOnce 删除当前时刻之前的过期会话，返回删除行数。
func (c *SessionCleaner) CleanupOnce(ctx context.Context) (int64, error) {
	if c.store == nil {
		return 0, fmt.Errorf("会话清理器未配置存储")
	}
	ctx, cancel := context.WithTimeout(ctx, sessionCleanupTimeout)
	defer cancel()
	return c.store.DeleteExpiredSessions(ctx, c.clk.Now().UTC())
}

// Run 先立即清理一次，之后按周期执行，直到 ctx 取消。
func (c *SessionCleaner) Run(ctx context.Context) {
	c.cleanupAndLog(ctx)

	ticker := time.NewTicker(c.interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			c.cleanupAndLog(ctx)
		}
	}
}

func (c *SessionCleaner) cleanupAndLog(ctx context.Context) {
	deleted, err := c.CleanupOnce(ctx)
	if err != nil {
		if ctx.Err() == nil {
			slog.Error("清理过期会话失败", "error", err)
		}
		return
	}
	if deleted > 0 {
		slog.Info("已清理过期会话", "deleted", deleted)
	}
}
