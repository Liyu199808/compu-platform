package middleware

import (
	"errors"
	"net/http"

	"github.com/Liyu199808/compu-platform/internal/domain"

	"github.com/gin-gonic/gin"
)

// DefaultMaxBodyBytes 是 API 请求体的默认上限（1 MiB）。
// 当前所有 JSON 接口的合法载荷都远小于该值。
const DefaultMaxBodyBytes int64 = 1 << 20

// BodyLimit 用 http.MaxBytesReader 包住请求体；超限由 BindJSON 映射为 413。
func BodyLimit(max int64) gin.HandlerFunc {
	if max <= 0 {
		max = DefaultMaxBodyBytes
	}
	return func(c *gin.Context) {
		if c.Request.Body != nil {
			c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, max)
		}
		c.Next()
	}
}

// BindJSON 解析 JSON 请求体，并把“超限”与“格式错误”映射为不同错误码。
// 返回 false 时响应已经写出，调用方应立即 return。
func BindJSON(c *gin.Context, dst any) bool {
	if err := c.ShouldBindJSON(dst); err != nil {
		var maxBytesErr *http.MaxBytesError
		if errors.As(err, &maxBytesErr) {
			WriteError(c, domain.ErrPayloadTooLarge)
			return false
		}
		WriteError(c, domain.ErrInvalidJSON)
		return false
	}
	return true
}
