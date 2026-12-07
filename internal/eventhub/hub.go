// Package eventhub 提供单进程内的 SSE 事件总线。
//
// 订阅者按用户注册；发布者只关心事件类型、归属人与 payload，可见性由 Hub 统一过滤：
// 管理员接收全部事件，普通用户只接收自己的 task.updated 与广播事件（cluster.updated）。
// 慢消费者不会阻塞发布方：缓冲区写满时直接断开该订阅。
package eventhub

import (
	"sync"

	"github.com/Liyu199808/compu-platform/internal/domain"
)

// 事件类型（DESIGN §7.2）。
const (
	TypeTaskUpdated    = "task.updated"
	TypeClusterUpdated = "cluster.updated"
)

// subscriberBuffer 是每个订阅者的通道容量；写满视为慢消费者并断开。
const subscriberBuffer = 64

// Event 是发布到 SSE 的领域事件。
// OwnerID 非空时只对 owner 与管理员可见；Broadcast 为 true 时对全部登录用户可见。
type Event struct {
	Type      string
	OwnerID   string
	Broadcast bool
	Payload   any
}

// NewTaskUpdatedEvent 构造只对 owner 与管理员可见的任务事件。
func NewTaskUpdatedEvent(ownerID string, payload TaskUpdatedPayload) Event {
	return Event{Type: TypeTaskUpdated, OwnerID: ownerID, Payload: payload}
}

// NewClusterUpdatedEvent 构造对全部登录用户可见的集群汇总事件。
func NewClusterUpdatedEvent(payload ClusterUpdatedPayload) Event {
	return Event{Type: TypeClusterUpdated, Broadcast: true, Payload: payload}
}

// Publisher 是发布事件的最小接口，便于测试替身。
type Publisher interface {
	Publish(ev Event)
}

// Subscriber 是一次 SSE 连接对应的事件订阅。
type Subscriber struct {
	hub    *Hub
	userID string
	role   domain.Role
	events chan Event
}

// Events 返回只读事件通道；通道关闭表示订阅已被断开。
func (s *Subscriber) Events() <-chan Event {
	return s.events
}

// Close 退订；可重复调用。
func (s *Subscriber) Close() {
	s.hub.remove(s)
}

// Hub 是并发安全的事件总线。
type Hub struct {
	mu   sync.Mutex
	subs map[*Subscriber]struct{}
}

// NewHub 构造一个空的事件总线。
func NewHub() *Hub {
	return &Hub{subs: make(map[*Subscriber]struct{})}
}

// Subscribe 注册订阅者并立即返回；返回前已写入订阅表，因此不会漏掉随后发布的事件。
func (h *Hub) Subscribe(userID string, role domain.Role) *Subscriber {
	h.mu.Lock()
	defer h.mu.Unlock()

	sub := &Subscriber{
		hub:    h,
		userID: userID,
		role:   role,
		events: make(chan Event, subscriberBuffer),
	}
	h.subs[sub] = struct{}{}
	return sub
}

// Publish 向所有可见的订阅者非阻塞投递事件。
// 若某订阅者缓冲区已满，说明客户端消费过慢，直接断开它（关闭通道）。
func (h *Hub) Publish(ev Event) {
	h.mu.Lock()
	defer h.mu.Unlock()

	for sub := range h.subs {
		if !sub.wants(ev) {
			continue
		}
		select {
		case sub.events <- ev:
		default:
			delete(h.subs, sub)
			close(sub.events)
		}
	}
}

// CloseAll 断开全部订阅，用于服务优雅关闭时解除 SSE handler 阻塞。
// 之后 Publish 不再产生任何副作用。
func (h *Hub) CloseAll() {
	h.mu.Lock()
	defer h.mu.Unlock()

	for sub := range h.subs {
		delete(h.subs, sub)
		close(sub.events)
	}
}

// remove 在持锁状态下确认订阅仍在表中才删除并关闭通道，避免重复 close。
func (h *Hub) remove(sub *Subscriber) {
	h.mu.Lock()
	defer h.mu.Unlock()

	if _, ok := h.subs[sub]; !ok {
		return
	}
	delete(h.subs, sub)
	close(sub.events)
}

func (s *Subscriber) wants(ev Event) bool {
	if ev.Broadcast || s.role == domain.RoleAdmin {
		return true
	}
	return s.userID != "" && ev.OwnerID == s.userID
}

// TaskUpdatedPayload 是 task.updated 的 JSON 形状（DESIGN §7.2）。
type TaskUpdatedPayload struct {
	ID       string  `json:"id"`
	Name     string  `json:"name"`
	GPUCount int     `json:"gpu_count"`
	Status   string  `json:"status"`
	NodeName *string `json:"node_name"`
	OwnerID  string  `json:"owner_id"`
}

// TaskUpdatedFrom 把领域任务转换为 SSE payload。
func TaskUpdatedFrom(task domain.Task) TaskUpdatedPayload {
	return TaskUpdatedPayload{
		ID:       task.ID,
		Name:     task.Name,
		GPUCount: task.GPUCount,
		Status:   string(task.Status),
		NodeName: task.NodeName,
		OwnerID:  task.OwnerID,
	}
}

// ClusterUpdatedPayload 是 cluster.updated 的 JSON 形状（DESIGN §7.2）。
type ClusterUpdatedPayload struct {
	Queued    int `json:"queued"`
	Running   int `json:"running"`
	UsedGPUs  int `json:"used_gpus"`
	TotalGPUs int `json:"total_gpus"`
}
