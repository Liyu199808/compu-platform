package middleware

import (
	"log/slog"
	"runtime/debug"

	"github.com/Liyu199808/compu-platform/internal/domain"

	"github.com/gin-gonic/gin"
)

// Recovery 捕获 handler panic，输出结构化日志并返回统一 500。
func Recovery(logger *slog.Logger) gin.HandlerFunc {
	if logger == nil {
		logger = slog.Default()
	}
	return func(c *gin.Context) {
		defer func() {
			if recovered := recover(); recovered != nil {
				logger.Error("handler panic",
					"panic", recovered,
					"stack", string(debug.Stack()),
					"request_id", RequestIDFrom(c),
					"method", c.Request.Method,
					"path", c.Request.URL.Path,
				)
				if c.Writer.Written() {
					c.Abort()
					return
				}
				WriteError(c, domain.ErrInternal)
			}
		}()
		c.Next()
	}
}
