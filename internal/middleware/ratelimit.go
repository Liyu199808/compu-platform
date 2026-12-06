package middleware

import (
	"math"
	"net"
	"net/http"
	"strconv"
	"sync"
	"time"

	"github.com/Liyu199808/compu-platform/internal/clock"
	"github.com/Liyu199808/compu-platform/internal/domain"

	"github.com/gin-gonic/gin"
)

const authRateLimitMaxBuckets = 4096

type authBucket struct {
	tokens float64
	last   time.Time
}

// RateLimiter 是进程内 per-IP 令牌桶。
type RateLimiter struct {
	mu           sync.Mutex
	buckets      map[string]*authBucket
	limit        float64
	refillPerSec float64
	per          time.Duration
	clk          clock.Clock
}

// NewRateLimiter 创建容量为 limit、周期为 per 的令牌桶。
func NewRateLimiter(limit int, per time.Duration, clk clock.Clock) *RateLimiter {
	if limit < 1 {
		limit = 1
	}
	if per <= 0 {
		per = time.Minute
	}
	if clk == nil {
		clk = clock.NewRealClock()
	}
	return &RateLimiter{
		buckets:      make(map[string]*authBucket),
		limit:        float64(limit),
		refillPerSec: float64(limit) / per.Seconds(),
		per:          per,
		clk:          clk,
	}
}

// Allow 消耗一个令牌；不允许时返回建议的重试等待时间。
func (l *RateLimiter) Allow(key string) (bool, time.Duration) {
	now := l.clk.Now()

	l.mu.Lock()
	defer l.mu.Unlock()

	if len(l.buckets) > authRateLimitMaxBuckets {
		l.cleanupLocked(now)
	}

	bucket, ok := l.buckets[key]
	if !ok {
		bucket = &authBucket{tokens: l.limit, last: now}
		l.buckets[key] = bucket
	}
	if elapsed := now.Sub(bucket.last).Seconds(); elapsed > 0 {
		bucket.tokens = math.Min(l.limit, bucket.tokens+elapsed*l.refillPerSec)
		bucket.last = now
	}
	if bucket.tokens >= 1 {
		bucket.tokens--
		return true, 0
	}

	wait := time.Duration(math.Ceil((1-bucket.tokens)/l.refillPerSec)) * time.Second
	if wait < time.Second {
		wait = time.Second
	}
	return false, wait
}

func (l *RateLimiter) cleanupLocked(now time.Time) {
	for key, bucket := range l.buckets {
		if bucket.tokens >= l.limit && now.Sub(bucket.last) >= l.per {
			delete(l.buckets, key)
		}
	}
}

// RateLimit 把限流器挂成 gin 中间件；超限返回 429 + Retry-After。
func RateLimit(limiter *RateLimiter) gin.HandlerFunc {
	return func(c *gin.Context) {
		allowed, retryAfter := limiter.Allow(authClientIP(c.Request))
		if !allowed {
			seconds := int(math.Ceil(retryAfter.Seconds()))
			if seconds < 1 {
				seconds = 1
			}
			c.Header("Retry-After", strconv.Itoa(seconds))
			WriteError(c, domain.ErrRateLimited)
			return
		}
		c.Next()
	}
}

// authClientIP 只信任 TCP 对端地址；gin 默认信任所有 X-Forwarded-For，不能用于限流。
func authClientIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}
