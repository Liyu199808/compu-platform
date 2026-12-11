package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"time"

	"github.com/Liyu199808/compu-platform/internal/clock"
	"github.com/Liyu199808/compu-platform/internal/config"
	"github.com/Liyu199808/compu-platform/internal/domain"
	"github.com/Liyu199808/compu-platform/internal/eventhub"
	"github.com/Liyu199808/compu-platform/internal/metrics"
	"github.com/Liyu199808/compu-platform/internal/middleware"
	"github.com/Liyu199808/compu-platform/internal/service"

	"github.com/gin-gonic/gin"
)

const (
	// sseHeartbeatInterval 是注释心跳间隔（DESIGN §7.2）。
	sseHeartbeatInterval = 20 * time.Second
	// sseWriteTimeout 防止慢客户端永久阻塞 handler goroutine。
	sseWriteTimeout = 5 * time.Second
	// sseSessionRecheckInterval 定期复核会话；覆盖 session 过期或服务端直接删除。
	// 登出则由 auth handler 的 CloseSession 立即断开。
	sseSessionRecheckInterval = 30 * time.Second
	// sseSessionRecheckTimeout 是单次会话复核读库的上限。
	sseSessionRecheckTimeout = 5 * time.Second
)

// RegisterEventRoutes 注册 SSE 事件路由（T6）。
// 认证中间件保证只有已登录用户能订阅；GET 不需要 CSRF。
func RegisterEventRoutes(rg *gin.RouterGroup, deps *Deps) {
	if deps == nil || deps.Store == nil {
		return
	}

	cfg := deps.Config
	if cfg == nil {
		cfg = &config.Config{}
	}
	clk := deps.Clock
	if clk == nil {
		clk = clock.NewRealClock()
	}

	authSvc := service.NewAuthService(deps.Store, cfg, clk)

	// 测试或未注入共享 hub 时退化为进程内 hub，保证路由始终可注册。
	hub := deps.Events
	if hub == nil {
		hub = eventhub.NewHub()
	}

	rg.GET("/events", middleware.RequireAuth(authSvc), sseHandler(hub, deps.Metrics, authSvc))
}

func sseHandler(hub *eventhub.Hub, m *metrics.Metrics, auth middleware.Authenticator) gin.HandlerFunc {
	return func(c *gin.Context) {
		user, ok := middleware.CurrentUser(c)
		if !ok || user == nil {
			middleware.WriteError(c, domain.ErrUnauthorized)
			return
		}

		// 按会话建立订阅：登出时可按 token 哈希立即断开；
		// 同时执行 per-user 连接上限，避免单个账号耗尽 goroutine/fd。
		rawToken, _ := c.Cookie(middleware.SessionCookieName)
		sub, ok := hub.SubscribeSession(user.ID, user.Role, middleware.SessionTokenHash(rawToken))
		if !ok {
			middleware.WriteError(c, domain.ErrTooManyConnections)
			return
		}
		defer sub.Close()

		m.SSEConnection(1)
		defer m.SSEConnection(-1)

		c.Header("Content-Type", "text/event-stream")
		c.Header("Cache-Control", "no-cache")
		c.Header("Connection", "keep-alive")
		c.Header("X-Accel-Buffering", "no")
		c.Status(http.StatusOK)

		// 订阅已建立；先写一条注释，客户端/测试可据此确认可以开始触发事件。
		if err := writeSSE(c.Writer, []byte(": connected\n\n")); err != nil {
			return
		}

		ticker := time.NewTicker(sseHeartbeatInterval)
		defer ticker.Stop()

		// 定期复核会话，覆盖“过期或被服务端直接删除”的静默失效。
		authTicker := time.NewTicker(sseSessionRecheckInterval)
		defer authTicker.Stop()

		for {
			select {
			case <-c.Request.Context().Done():
				return
			case <-authTicker.C:
				if !sseSessionStillValid(c, auth, rawToken) {
					return
				}
			case ev, ok := <-sub.Events():
				if !ok {
					// hub 断开（慢消费者或服务关闭）。
					return
				}
				frame, err := encodeSSEEvent(ev)
				if err != nil {
					slog.Error("序列化 SSE 事件失败", "event_type", ev.Type, "error", err)
					continue
				}
				if err := writeSSE(c.Writer, frame); err != nil {
					return
				}
			case <-ticker.C:
				if err := writeSSE(c.Writer, []byte(": ping\n\n")); err != nil {
					return
				}
			}
		}
	}
}

// sseSessionStillValid 复核 token；只有确认“未授权”才断开，
// 瞬时数据库错误时保持连接，下一轮再试。
func sseSessionStillValid(c *gin.Context, auth middleware.Authenticator, rawToken string) bool {
	if auth == nil {
		return true
	}

	ctx, cancel := context.WithTimeout(context.WithoutCancel(c.Request.Context()), sseSessionRecheckTimeout)
	defer cancel()

	if _, err := auth.Authenticate(ctx, rawToken); err != nil {
		if errors.Is(err, domain.ErrUnauthorized) {
			return false
		}
		slog.Warn("SSE 会话复核失败，保持连接", "error", err)
	}
	return true
}

// encodeSSEEvent 生成命名事件帧；json.Marshal 输出单行，避免 data 被换行截断。
func encodeSSEEvent(ev eventhub.Event) ([]byte, error) {
	payload, err := json.Marshal(ev.Payload)
	if err != nil {
		return nil, err
	}
	return fmt.Appendf(nil, "event: %s\ndata: %s\n\n", ev.Type, payload), nil
}

func writeSSE(w gin.ResponseWriter, frame []byte) error {
	// 写超时避免慢客户端把 handler goroutine 永久挂住；不支持时忽略。
	_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(sseWriteTimeout))
	if _, err := w.Write(frame); err != nil {
		return err
	}
	w.Flush()
	return nil
}
