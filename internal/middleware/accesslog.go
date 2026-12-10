package middleware

import (
	"log/slog"
	"net/netip"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
)

// HTTPObserver 由指标实现接收 HTTP 观测值；为 nil 时不采集。
type HTTPObserver interface {
	HTTPInFlight(delta int)
	ObserveHTTPRequest(method, route string, status int, duration time.Duration)
}

// AccessLog 输出结构化访问日志，并在需要时记录 HTTP 指标。
// rate_limit 的 client_ip 与限流使用同一套可信代理解析。
func AccessLog(logger *slog.Logger, trusted []netip.Prefix, observer HTTPObserver) gin.HandlerFunc {
	if logger == nil {
		logger = slog.Default()
	}
	return func(c *gin.Context) {
		start := time.Now()
		if observer != nil {
			observer.HTTPInFlight(1)
			defer observer.HTTPInFlight(-1)
		}

		c.Next()

		route := c.FullPath()
		switch {
		case route != "":
		case isAPIPath(c.Request.URL.Path):
			route = "unmatched"
		default:
			route = "static"
		}

		status := c.Writer.Status()
		duration := time.Since(start)

		attrs := []any{
			"request_id", RequestIDFrom(c),
			"method", c.Request.Method,
			"route", route,
			"path", c.Request.URL.Path,
			"status", status,
			"latency_ms", duration.Milliseconds(),
			"bytes", max(c.Writer.Size(), 0),
			"client_ip", ClientIP(c.Request, trusted),
		}
		if user, ok := CurrentUser(c); ok {
			attrs = append(attrs, "user_id", user.ID)
		}
		if code := c.GetString(ErrorCodeKey); code != "" {
			attrs = append(attrs, "error_code", code)
		}
		if errors := c.Errors.ByType(gin.ErrorTypeAny); len(errors) > 0 {
			attrs = append(attrs, "error", errors.Last().Error())
		}

		level := slog.LevelInfo
		switch {
		case status >= 500:
			level = slog.LevelError
		case status >= 400:
			level = slog.LevelWarn
		}
		logger.Log(c.Request.Context(), level, "http_request", attrs...)

		if observer != nil {
			observer.ObserveHTTPRequest(c.Request.Method, route, status, duration)
		}
	}
}

// isAPIPath 避免 accesslog 与 router 相互依赖而重复实现。
func isAPIPath(path string) bool {
	return path == "/api" || strings.HasPrefix(path, "/api/")
}
