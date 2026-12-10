package notifier

import (
	"context"
	"log/slog"
	"sync"
	"testing"
	"time"
)

type blockingSender struct {
	started chan struct{}
	release chan struct{}

	mu    sync.Mutex
	calls int
}

func newBlockingSender() *blockingSender {
	return &blockingSender{started: make(chan struct{}, 8), release: make(chan struct{})}
}

func (s *blockingSender) Send(ctx context.Context, _, _, _ string) error {
	s.mu.Lock()
	s.calls++
	s.mu.Unlock()

	select {
	case s.started <- struct{}{}:
	default:
	}
	select {
	case <-s.release:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (s *blockingSender) callCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.calls
}

func TestEmailPoolDropsWhenFull(t *testing.T) {
	sender := newBlockingSender()
	pool := NewEmailPool(sender, slog.New(slog.NewTextHandler(testWriter{t}, nil)), nil, 1, 1)

	if !pool.Enqueue(emailJob{taskID: "t1", to: "a@example.com"}) {
		t.Fatal("第一个任务应入队")
	}
	select {
	case <-sender.started:
	case <-time.After(time.Second):
		t.Fatal("等待 worker 开始发送超时")
	}
	if !pool.Enqueue(emailJob{taskID: "t2", to: "b@example.com"}) {
		t.Fatal("第二个任务应进入队列")
	}
	if pool.Enqueue(emailJob{taskID: "t3", to: "c@example.com"}) {
		t.Fatal("队列满时应丢弃")
	}

	close(sender.release)
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if err := pool.Close(ctx); err != nil {
		t.Fatalf("Close 失败：%v", err)
	}
	if got := sender.callCount(); got != 2 {
		t.Fatalf("发送次数 = %d, want 2", got)
	}
}

type countingSender struct {
	mu    sync.Mutex
	calls int
}

func (s *countingSender) Send(context.Context, string, string, string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.calls++
	return nil
}

func (s *countingSender) callCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.calls
}

func TestEmailPoolCloseDrains(t *testing.T) {
	sender := &countingSender{}
	pool := NewEmailPool(sender, nil, nil, 2, 8)
	for i := 0; i < 3; i++ {
		if !pool.Enqueue(emailJob{taskID: "t", to: "a@example.com"}) {
			t.Fatal("任务应入队")
		}
	}

	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if err := pool.Close(ctx); err != nil {
		t.Fatalf("Close 失败：%v", err)
	}
	if got := sender.callCount(); got != 3 {
		t.Fatalf("发送次数 = %d, want 3", got)
	}
}

func TestEmailPoolRejectsAfterClose(t *testing.T) {
	pool := NewEmailPool(&countingSender{}, nil, nil, 1, 1)
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if err := pool.Close(ctx); err != nil {
		t.Fatalf("Close 失败：%v", err)
	}
	if pool.Enqueue(emailJob{to: "a@example.com"}) {
		t.Fatal("关闭后不应再接受任务")
	}
}

// testWriter 把日志输出到测试日志，避免污染标准输出。
type testWriter struct{ t *testing.T }

func (w testWriter) Write(p []byte) (int, error) {
	w.t.Log(string(p))
	return len(p), nil
}
