package middleware

import (
	"errors"

	"github.com/Liyu199808/compu-platform/internal/domain"

	"github.com/gin-gonic/gin"
)

// WriteError 输出统一错误体并终止后续 handler。
func WriteError(c *gin.Context, err error) {
	var domainErr *domain.Error
	if errors.As(err, &domainErr) {
		c.AbortWithStatusJSON(domainErr.HTTPStatus, gin.H{
			"error": gin.H{
				"code":    domainErr.Code,
				"message": domainErr.Message,
			},
		})
		return
	}

	_ = c.Error(err)
	c.AbortWithStatusJSON(domain.ErrInternal.HTTPStatus, gin.H{
		"error": gin.H{
			"code":    domain.ErrInternal.Code,
			"message": domain.ErrInternal.Message,
		},
	})
}
