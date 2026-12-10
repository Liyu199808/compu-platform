package middleware

import (
	"errors"

	"github.com/Liyu199808/compu-platform/internal/domain"

	"github.com/gin-gonic/gin"
)

// ErrorCodeKey 是 gin.Context 中最近一次错误码的键，供访问日志使用。
const ErrorCodeKey = "middleware.error_code"

// WriteError 输出统一错误体并终止后续 handler。
// 若请求已挂 RequestID 中间件，错误体会附带 request_id。
func WriteError(c *gin.Context, err error) {
	var domainErr *domain.Error
	if errors.As(err, &domainErr) {
		writeErrorBody(c, domainErr)
		return
	}

	_ = c.Error(err)
	writeErrorBody(c, domain.ErrInternal)
}

func writeErrorBody(c *gin.Context, domainErr *domain.Error) {
	c.Set(ErrorCodeKey, domainErr.Code)

	body := gin.H{
		"code":    domainErr.Code,
		"message": domainErr.Message,
	}
	if id := RequestIDFrom(c); id != "" {
		body["request_id"] = id
	}
	c.AbortWithStatusJSON(domainErr.HTTPStatus, gin.H{"error": body})
}
