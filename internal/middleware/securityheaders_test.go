package middleware_test

import (
	"crypto/tls"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/Liyu199808/compu-platform/internal/middleware"

	"github.com/gin-gonic/gin"
)

func newSecurityHeadersRouter(hsts bool) *gin.Engine {
	gin.SetMode(gin.TestMode)
	router := gin.New()
	router.Use(middleware.SecurityHeaders(hsts))
	router.GET("/", func(c *gin.Context) {
		c.Status(http.StatusOK)
	})
	return router
}

func TestSecurityHeaders(t *testing.T) {
	router := newSecurityHeadersRouter(false)
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)

	want := map[string]string{
		"X-Content-Type-Options": "nosniff",
		"X-Frame-Options":        "DENY",
		"Referrer-Policy":        "no-referrer",
		"Permissions-Policy":     "camera=(), microphone=(), geolocation=()",
	}
	for name, value := range want {
		if got := rec.Header().Get(name); got != value {
			t.Fatalf("%s 错误：got=%q want=%q", name, got, value)
		}
	}
	if got := rec.Header().Get("Strict-Transport-Security"); got != "" {
		t.Fatalf("未声明 HTTPS 时不应下发 HSTS：%q", got)
	}
}

func TestSecurityHeadersHSTSWhenConfigured(t *testing.T) {
	router := newSecurityHeadersRouter(true)
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)

	if got := rec.Header().Get("Strict-Transport-Security"); got == "" {
		t.Fatal("声明 HTTPS 后应下发 HSTS")
	}
}

func TestSecurityHeadersHSTSOnDirectTLS(t *testing.T) {
	router := newSecurityHeadersRouter(false)
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.TLS = &tls.ConnectionState{}
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)

	if got := rec.Header().Get("Strict-Transport-Security"); got == "" {
		t.Fatal("直连 TLS 时应下发 HSTS")
	}
}
