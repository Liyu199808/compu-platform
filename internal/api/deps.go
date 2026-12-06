// Package api 负责 HTTP 编解码、路由注册与错误映射，不含业务规则。
package api

import (
	"github.com/Liyu199808/compu-platform/internal/clock"
	"github.com/Liyu199808/compu-platform/internal/config"
	"github.com/Liyu199808/compu-platform/internal/store"
)

// Deps 是路由层可用的依赖集合。
// T0 只放已确定的依赖；后续任务在自己的 Register*Routes 内构造 service。
// 若 T4/T6 需要跨路由共享 scheduler/eventhub，按 TASKS §0.2 开独立契约 PR 扩展。
type Deps struct {
	Config *config.Config
	Store  *store.DB
	Clock  clock.Clock
}
