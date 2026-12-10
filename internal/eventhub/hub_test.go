package eventhub

import (
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/Liyu199808/compu-platform/internal/domain"
)

func TestHubFiltersTaskEventsByOwner(t *testing.T) {
	hub := NewHub()
	alice := hub.Subscribe("alice", domain.RoleUser)
	bob := hub.Subscribe("bob", domain.RoleUser)
	admin := hub.Subscribe("admin", domain.RoleAdmin)
	t.Cleanup(func() {
		alice.Close()
		bob.Close()
		admin.Close()
	})

	hub.Publish(NewTaskUpdatedEvent("alice", TaskUpdatedPayload{ID: "t1", OwnerID: "alice"}))

	requireEvent(t, alice, TypeTaskUpdated)
	requireEvent(t, admin, TypeTaskUpdated)
	requireNoEvent(t, bob)
}

func TestHubBroadcastsClusterEventsToAll(t *testing.T) {
	hub := NewHub()
	alice := hub.Subscribe("alice", domain.RoleUser)
	bob := hub.Subscribe("bob", domain.RoleUser)
	t.Cleanup(func() {
		alice.Close()
		bob.Close()
	})

	hub.Publish(NewClusterUpdatedEvent(ClusterUpdatedPayload{Queued: 1, Running: 2, UsedGPUs: 3, TotalGPUs: 6}))

	requireEvent(t, alice, TypeClusterUpdated)
	requireEvent(t, bob, TypeClusterUpdated)
}

// 零值 Event 不应被当作广播：只有管理员能收到。
func TestHubZeroEventIsNotBroadcast(t *testing.T) {
	hub := NewHub()
	alice := hub.Subscribe("alice", domain.RoleUser)
	admin := hub.Subscribe("admin", domain.RoleAdmin)
	t.Cleanup(func() {
		alice.Close()
		admin.Close()
	})

	hub.Publish(Event{})

	requireNoEvent(t, alice)
	requireEvent(t, admin, "")
}

func TestHubDropsSlowConsumer(t *testing.T) {
	hub := NewHub()
	sub := hub.Subscribe("alice", domain.RoleUser)
	t.Cleanup(sub.Close)

	// 不读取通道，填满缓冲区后再发一条，订阅应被断开。
	for i := range subscriberBuffer + 1 {
		hub.Publish(NewTaskUpdatedEvent("alice", TaskUpdatedPayload{ID: fmt.Sprintf("t%d", i)}))
	}

	for i := range subscriberBuffer {
		select {
		case <-sub.Events():
		case <-time.After(time.Second):
			t.Fatalf("读取第 %d 条缓冲事件超时", i)
		}
	}

	select {
	case _, ok := <-sub.Events():
		if ok {
			t.Fatal("慢消费者应已被断开，但通道仍可读")
		}
	case <-time.After(time.Second):
		t.Fatal("慢消费者通道未被关闭")
	}
}

func TestHubCloseAll(t *testing.T) {
	hub := NewHub()
	sub := hub.Subscribe("alice", domain.RoleUser)

	hub.CloseAll()
	hub.CloseAll() // 幂等

	select {
	case _, ok := <-sub.Events():
		if ok {
			t.Fatal("CloseAll 后通道应已关闭")
		}
	case <-time.After(time.Second):
		t.Fatal("CloseAll 未关闭订阅通道")
	}

	// 关闭后再发布不应 panic。
	hub.Publish(NewClusterUpdatedEvent(ClusterUpdatedPayload{}))
	sub.Close() // 重复 Close 安全
}

func TestHubConcurrentPublishSubscribeClose(t *testing.T) {
	hub := NewHub()

	var wg sync.WaitGroup
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for range 100 {
				sub := hub.Subscribe("alice", domain.RoleUser)
				hub.Publish(NewTaskUpdatedEvent("alice", TaskUpdatedPayload{ID: "t"}))
				sub.Close()
			}
		}()
	}
	for range 4 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := range 200 {
				hub.Publish(NewClusterUpdatedEvent(ClusterUpdatedPayload{Queued: j}))
			}
		}()
	}
	wg.Wait()
	hub.CloseAll()
}

// TestHubCloseSessionClosesOnlyMatchingStream 验证按会话断开：
// 只关闭同一 sessionKey 的连接，不影响同用户的其他会话。
func TestHubCloseSessionClosesOnlyMatchingStream(t *testing.T) {
	hub := NewHub()
	s1, ok1 := hub.SubscribeSession("alice", domain.RoleUser, "sess-1")
	s2, ok2 := hub.SubscribeSession("alice", domain.RoleUser, "sess-2")
	if !ok1 || !ok2 {
		t.Fatal("同用户的两个会话应都能订阅")
	}
	t.Cleanup(s1.Close)
	t.Cleanup(s2.Close)

	if got := hub.CloseSession("sess-1"); got != 1 {
		t.Fatalf("CloseSession 断开数 = %d，期望 1", got)
	}

	select {
	case _, ok := <-s1.Events():
		if ok {
			t.Fatal("sess-1 的连接应已关闭")
		}
	case <-time.After(time.Second):
		t.Fatal("sess-1 的通道未被关闭")
	}

	hub.Publish(NewClusterUpdatedEvent(ClusterUpdatedPayload{Queued: 1}))
	requireEvent(t, s2, TypeClusterUpdated)
}

// TestHubPerUserConnectionLimit 验证单用户连接上限，以及释放后可以重新订阅。
func TestHubPerUserConnectionLimit(t *testing.T) {
	hub := NewHub()
	subs := make([]*Subscriber, 0, MaxConnectionsPerUser)
	for i := range MaxConnectionsPerUser {
		sub, ok := hub.SubscribeSession("alice", domain.RoleUser, fmt.Sprintf("sess-%d", i))
		if !ok {
			t.Fatalf("第 %d 个连接应被允许", i)
		}
		subs = append(subs, sub)
	}
	t.Cleanup(func() {
		for _, sub := range subs {
			sub.Close()
		}
	})

	if _, ok := hub.SubscribeSession("alice", domain.RoleUser, "overflow"); ok {
		t.Fatal("超过 per-user 上限应拒绝")
	}

	subs[0].Close()
	again, ok := hub.SubscribeSession("alice", domain.RoleUser, "again")
	if !ok {
		t.Fatal("释放一个连接后应允许重新订阅")
	}
	t.Cleanup(again.Close)
}

func requireEvent(t *testing.T, sub *Subscriber, wantType string) {
	t.Helper()
	select {
	case ev, ok := <-sub.Events():
		if !ok {
			t.Fatalf("订阅通道已关闭，未收到 %q", wantType)
		}
		if wantType != "" && ev.Type != wantType {
			t.Fatalf("事件类型不符：got=%q want=%q", ev.Type, wantType)
		}
	case <-time.After(200 * time.Millisecond):
		t.Fatalf("等待事件 %q 超时", wantType)
	}
}

func requireNoEvent(t *testing.T, sub *Subscriber) {
	t.Helper()
	select {
	case ev, ok := <-sub.Events():
		if ok {
			t.Fatalf("不应收到事件，却收到 %q", ev.Type)
		}
	case <-time.After(50 * time.Millisecond):
	}
}
