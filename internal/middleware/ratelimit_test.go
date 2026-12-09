package middleware_test

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/Liyu199808/compu-platform/internal/clock"
	"github.com/Liyu199808/compu-platform/internal/middleware"

	"github.com/gin-gonic/gin"
)

func TestRateLimiterBoundsBucketCount(t *testing.T) {
	clk := clock.NewFakeClock(time.Date(2026, 12, 9, 10, 0, 0, 0, time.UTC))
	limiter := middleware.NewRateLimiter(5, time.Minute, clk)

	for i := 0; i < 6000; i++ {
		allowed, _ := limiter.Allow(fmt.Sprintf("198.51.100.%d", i))
		if !allowed {
			t.Fatalf("新 IP 的首次请求应放行：i=%d", i)
		}
	}

	if got := limiter.Len(); got > 4096 {
		t.Fatalf("桶数量应有上界：got=%d", got)
	}
}

func TestRateLimiterDropsIdleBuckets(t *testing.T) {
	clk := clock.NewFakeClock(time.Date(2026, 12, 9, 10, 0, 0, 0, time.UTC))
	limiter := middleware.NewRateLimiter(5, time.Minute, clk)

	if allowed, _ := limiter.Allow("203.0.113.1"); !allowed {
		t.Fatal("首次请求应放行")
	}
	clk.Advance(61 * time.Second)
	if allowed, _ := limiter.Allow("203.0.113.2"); !allowed {
		t.Fatal("新 IP 首次请求应放行")
	}

	if got := limiter.Len(); got != 1 {
		t.Fatalf("空闲满周期的桶应被删除：got=%d want=1", got)
	}
}

func newRateLimitRouter(t *testing.T, trusted []string) *gin.Engine {
	t.Helper()
	gin.SetMode(gin.TestMode)
	clk := clock.NewFakeClock(time.Date(2026, 12, 9, 10, 0, 0, 0, time.UTC))
	router := gin.New()
	router.Use(middleware.RateLimit(
		middleware.NewRateLimiter(1, time.Minute, clk),
		mustPrefixes(t, trusted...),
	))
	router.GET("/", func(c *gin.Context) {
		c.Status(http.StatusOK)
	})
	return router
}

func rateLimitRequest(router http.Handler, remote, forwarded string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.RemoteAddr = remote
	if forwarded != "" {
		req.Header.Set("X-Forwarded-For", forwarded)
	}
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	return rec
}

func TestRateLimitUsesForwardedForBehindTrustedProxy(t *testing.T) {
	router := newRateLimitRouter(t, []string{"127.0.0.1/32"})

	if rec := rateLimitRequest(router, "127.0.0.1:1234", "203.0.113.1"); rec.Code != http.StatusOK {
		t.Fatalf("第一个客户端应放行：got=%d", rec.Code)
	}
	if rec := rateLimitRequest(router, "127.0.0.1:1234", "203.0.113.2"); rec.Code != http.StatusOK {
		t.Fatalf("不同客户端应独立限流：got=%d", rec.Code)
	}
	if rec := rateLimitRequest(router, "127.0.0.1:1234", "203.0.113.1"); rec.Code != http.StatusTooManyRequests {
		t.Fatalf("同一客户端第二次请求应被限流：got=%d", rec.Code)
	}
}

func TestRateLimitIgnoresForwardedForFromUntrustedPeer(t *testing.T) {
	router := newRateLimitRouter(t, []string{"127.0.0.1/32"})

	if rec := rateLimitRequest(router, "198.51.100.1:1234", "203.0.113.1"); rec.Code != http.StatusOK {
		t.Fatalf("第一个请求应放行：got=%d", rec.Code)
	}
	if rec := rateLimitRequest(router, "198.51.100.1:1234", "203.0.113.2"); rec.Code != http.StatusTooManyRequests {
		t.Fatalf("非受信对端伪造 XFF 不应获得新桶：got=%d", rec.Code)
	}
}
