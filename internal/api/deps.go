// Package api 负责 HTTP 编解码、路由注册与错误映射，不含业务规则。
package api

import (
	"github.com/Liyu199808/compu-platform/internal/clock"
	"github.com/Liyu199808/compu-platform/internal/config"
	"github.com/Liyu199808/compu-platform/internal/eventhub"
	"github.com/Liyu199808/compu-platform/internal/metrics"
	"github.com/Liyu199808/compu-platform/internal/notifier"
	"github.com/Liyu199808/compu-platform/internal/service"
	"github.com/Liyu199808/compu-platform/internal/store"
)

// Deps 是路由层可用的依赖集合。
// TaskService 由 main 构造并在 HTTP 路由与 executor 之间共享，确保
// scheduler 的进程内互斥锁只有一份实例；为 nil 时路由层自行构造（测试兼容）。
//
// T6 额外加入可选的事件总线与通知器：二者为 nil 时行为与 T4 完全一致；
// main 会把同一个 hub 同时交给 SSE 路由与任务完成路径。
type Deps struct {
	Config      *config.Config
	Store       *store.DB
	Clock       clock.Clock
	TaskService *service.TaskService
	Events      *eventhub.Hub
	Notifier    notifier.Notifier
	// Metrics 为 nil 时不采集指标，行为与之前一致。
	Metrics *metrics.Metrics
}
