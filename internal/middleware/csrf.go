package middleware

import (
	"mime"
	"net/http"
	"net/url"
	"strings"

	"github.com/Liyu199808/compu-platform/internal/domain"

	"github.com/gin-gonic/gin"
)

// CSRFGuard 对所有非 GET/HEAD/OPTIONS 请求校验 Origin 与 Content-Type。
// Origin 缺失时放行（非浏览器客户端 / 验收 curl）；存在时必须是同源或 PUBLIC_ORIGIN。
func CSRFGuard(publicOrigin string) gin.HandlerFunc {
	return func(c *gin.Context) {
		switch c.Request.Method {
		case http.MethodGet, http.MethodHead, http.MethodOptions:
			c.Next()
			return
		}

		if !authOriginAllowed(c.GetHeader("Origin"), publicOrigin, c.Request) {
			WriteError(c, domain.ErrInvalidOrigin)
			return
		}

		mediaType, _, err := mime.ParseMediaType(c.GetHeader("Content-Type"))
		if err != nil || !strings.EqualFold(mediaType, "application/json") {
			WriteError(c, domain.ErrInvalidOrigin)
			return
		}

		c.Next()
	}
}

func authOriginAllowed(origin, publicOrigin string, r *http.Request) bool {
	if origin == "" {
		return true
	}
	if origin == "null" {
		return false
	}
	if publicOrigin != "" &&
		strings.TrimSuffix(origin, "/") == strings.TrimSuffix(publicOrigin, "/") {
		return true
	}

	parsed, err := url.Parse(origin)
	if err != nil {
		return false
	}
	scheme := "http"
	if r.TLS != nil {
		scheme = "https"
	}
	return strings.EqualFold(parsed.Scheme, scheme) && strings.EqualFold(parsed.Host, r.Host)
}
