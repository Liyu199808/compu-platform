// Package domain 定义跨层共享的领域类型与错误。
// 该包不依赖其他业务包；其中的类型与字段是 T0 冻结契约，后续任务只读不改。
package domain

import "time"

// Role 表示用户角色。
type Role string

const (
	// RoleUser 是普通用户。
	RoleUser Role = "USER"
	// RoleAdmin 是管理员。
	RoleAdmin Role = "ADMIN"
)

// TaskStatus 表示任务状态。
type TaskStatus string

const (
	// TaskQueued 表示任务在排队等待资源。
	TaskQueued TaskStatus = "QUEUED"
	// TaskRunning 表示任务已分配到节点并在运行。
	TaskRunning TaskStatus = "RUNNING"
	// TaskCompleted 表示任务正常完成。
	TaskCompleted TaskStatus = "COMPLETED"
	// TaskCanceled 表示任务被取消。
	TaskCanceled TaskStatus = "CANCELED"
)

// User 表示平台用户。
type User struct {
	ID           string
	Username     string
	PasswordHash string
	Role         Role
	Email        *string
	EmailNotify  bool
	CreatedAt    time.Time
}

// Session 表示服务端会话；TokenHash 是 token 的 SHA-256 十六进制。
type Session struct {
	TokenHash  string
	UserID     string
	CreatedAt  time.Time
	ExpiresAt  time.Time
	LastSeenAt time.Time
}

// Node 表示一个 GPU 节点配置。
type Node struct {
	Name      string
	TotalGPUs int
}

// NodeUsage 表示节点配置与实时占用。
type NodeUsage struct {
	Node
	UsedGPUs       int
	RunningTaskCnt int
}

// Task 表示一个 GPU 任务。
type Task struct {
	ID          string
	OwnerID     string
	Name        string
	GPUCount    int
	Status      TaskStatus
	NodeName    *string
	DurationSec *int
	CreatedAt   time.Time
	StartedAt   *time.Time
	FinishedAt  *time.Time
	FailReason  *string
}

// TaskEvent 表示任务时间线上的一条事件。
type TaskEvent struct {
	ID        int64
	TaskID    string
	ActorID   *string // nil 表示系统（executor）触发
	Type      string  // SUBMITTED/SCHEDULED/COMPLETED/CANCELED
	Detail    string
	CreatedAt time.Time
}

// Transition 描述一次任务状态转移。
// ApplyTransition 由 T4 在 internal/store/tasks.go 中实现：
// 在事务内按 From 做 CAS 更新，成功时写入 Event；所有状态变更只能走这一原语。
type Transition struct {
	TaskID     string
	From, To   TaskStatus
	NodeName   *string
	StartedAt  *time.Time
	FinishedAt *time.Time
	// FailReason 仅用于失败终态；nil 表示沿用任务原有的 fail_reason。
	FailReason *string
	Event      TaskEvent
}
