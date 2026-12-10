package middleware

import (
	"github.com/gin-gonic/gin"
)

// SecurityHeaders 为所有响应补充基础安全头。
// hsts 为 true（通常由 COOKIE_SECURE 推导）或直连 TLS 时下发 HSTS；
// CSP 暂不启用，避免误伤前端资源加载。
func SecurityHeaders(hsts bool) gin.HandlerFunc {
	return func(c *gin.Context) {
		header := c.Writer.Header()
		header.Set("X-Content-Type-Options", "nosniff")
		header.Set("X-Frame-Options", "DENY")
		header.Set("Referrer-Policy", "no-referrer")
		header.Set("Permissions-Policy", "camera=(), microphone=(), geolocation=()")
		if hsts || c.Request.TLS != nil {
			header.Set("Strict-Transport-Security", "max-age=31536000")
		}
		c.Next()
	}
}
