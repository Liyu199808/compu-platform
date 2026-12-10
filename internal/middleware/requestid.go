package middleware

import (
	"context"
	"regexp"
	"strings"

	"github.com/google/uuid"

	"github.com/gin-gonic/gin"
)

// RequestIDHeader 是请求/响应共用的追踪 ID 头。
const RequestIDHeader = "X-Request-ID"

// RequestIDKey 是 gin.Context 中 request id 的键。
const RequestIDKey = "middleware.request_id"

var requestIDPattern = regexp.MustCompile(`^[A-Za-z0-9._-]{8,64}$`)

type requestIDContextKey struct{}

// RequestID 为每个请求分配追踪 ID；合法客户端值会被复用，否则重新生成。
func RequestID() gin.HandlerFunc {
	return func(c *gin.Context) {
		id := strings.TrimSpace(c.GetHeader(RequestIDHeader))
		if !requestIDPattern.MatchString(id) {
			id = uuid.NewString()
		}

		c.Set(RequestIDKey, id)
		c.Request = c.Request.WithContext(context.WithValue(c.Request.Context(), requestIDContextKey{}, id))
		c.Header(RequestIDHeader, id)
		c.Next()
	}
}

// RequestIDFrom 从 gin.Context 读取 request id；未挂中间件时返回空串。
func RequestIDFrom(c *gin.Context) string {
	value, ok := c.Get(RequestIDKey)
	if !ok {
		return ""
	}
	id, _ := value.(string)
	return id
}

// RequestIDFromContext 从标准 context 读取 request id。
func RequestIDFromContext(ctx context.Context) string {
	id, _ := ctx.Value(requestIDContextKey{}).(string)
	return id
}
