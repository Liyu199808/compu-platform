package service_test

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/Liyu199808/compu-platform/internal/clock"
	"github.com/Liyu199808/compu-platform/internal/service"
)

type fakeSessionStore struct {
	mu      sync.Mutex
	calls   int
	deleted int64
	now     time.Time
	err     error
}

func (s *fakeSessionStore) DeleteExpiredSessions(_ context.Context, now time.Time) (int64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.calls++
	s.now = now
	return s.deleted, s.err
}

func (s *fakeSessionStore) callCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.calls
}

func (s *fakeSessionStore) lastNow() time.Time {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.now
}

func TestSessionCleanerCleanupOnce(t *testing.T) {
	base := time.Date(2026, 12, 9, 10, 0, 0, 0, time.UTC)
	store := &fakeSessionStore{deleted: 3}
	clk := clock.NewFakeClock(base)

	cleaner := service.NewSessionCleaner(store, clk)
	deleted, err := cleaner.CleanupOnce(context.Background())
	if err != nil {
		t.Fatalf("清理失败：%v", err)
	}
	if deleted != 3 {
		t.Fatalf("删除行数错误：got=%d want=3", deleted)
	}
	if got := store.lastNow(); !got.Equal(base) {
		t.Fatalf("应使用注入时钟：got=%s want=%s", got, base)
	}
}

func TestSessionCleanerCleanupOnceError(t *testing.T) {
	store := &fakeSessionStore{err: errors.New("boom")}
	cleaner := service.NewSessionCleaner(store, clock.NewFakeClock(time.Now()))

	if _, err := cleaner.CleanupOnce(context.Background()); err == nil {
		t.Fatal("存储错误应向上返回")
	}
}

func TestSessionCleanerRunRepeatsUntilCanceled(t *testing.T) {
	store := &fakeSessionStore{}
	cleaner := service.NewSessionCleaner(
		store,
		clock.NewFakeClock(time.Now()),
		service.WithSessionCleanupInterval(5*time.Millisecond),
	)

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		cleaner.Run(ctx)
	}()

	deadline := time.Now().Add(time.Second)
	for store.callCount() < 2 {
		if time.Now().After(deadline) {
			cancel()
			<-done
			t.Fatalf("清理器未按周期执行：calls=%d", store.callCount())
		}
		time.Sleep(5 * time.Millisecond)
	}

	cancel()
	<-done
}
