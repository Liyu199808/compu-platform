package middleware

import (
	"math"
	"net/netip"
	"sort"
	"strconv"
	"sync"
	"time"

	"github.com/Liyu199808/compu-platform/internal/clock"
	"github.com/Liyu199808/compu-platform/internal/domain"

	"github.com/gin-gonic/gin"
)

const (
	authRateLimitMaxBuckets = 4096
	// 超限时腾出约 10% 余量，避免新增一个桶就再次触发清理。
	authRateLimitEvictPercent = 90
)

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
	maxBuckets   int
	lastCleanup  time.Time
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
		maxBuckets:   authRateLimitMaxBuckets,
		lastCleanup:  clk.Now(),
		clk:          clk,
	}
}

// Allow 消耗一个令牌；不允许时返回建议的重试等待时间。
func (l *RateLimiter) Allow(key string) (bool, time.Duration) {
	now := l.clk.Now()

	l.mu.Lock()
	defer l.mu.Unlock()

	l.cleanupIfNeededLocked(now)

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

// cleanupIfNeededLocked 把清理限制为每周期最多一次，并在超硬上限时淘汰最旧桶。
// 空闲满一个周期的桶按令牌桶速率必然已回满，删除它们不改变限流语义。
func (l *RateLimiter) cleanupIfNeededLocked(now time.Time) {
	overCap := len(l.buckets) > l.maxBuckets
	due := now.Sub(l.lastCleanup) >= l.per
	if !overCap && !due {
		return
	}

	for key, bucket := range l.buckets {
		if now.Sub(bucket.last) >= l.per {
			delete(l.buckets, key)
		}
	}

	if len(l.buckets) > l.maxBuckets {
		target := l.maxBuckets * authRateLimitEvictPercent / 100
		if target < 1 {
			target = 1
		}
		l.evictOldestLocked(len(l.buckets) - target)
	}
	l.lastCleanup = now
}

// evictOldestLocked 按最后活跃时间删除最旧的 count 个桶。
func (l *RateLimiter) evictOldestLocked(count int) {
	if count <= 0 {
		return
	}
	type entry struct {
		key  string
		last time.Time
	}
	entries := make([]entry, 0, len(l.buckets))
	for key, bucket := range l.buckets {
		entries = append(entries, entry{key: key, last: bucket.last})
	}
	sort.Slice(entries, func(i, j int) bool {
		if !entries[i].last.Equal(entries[j].last) {
			return entries[i].last.Before(entries[j].last)
		}
		return entries[i].key < entries[j].key
	})
	if count > len(entries) {
		count = len(entries)
	}
	for _, item := range entries[:count] {
		delete(l.buckets, item.key)
	}
}

// Len 返回当前桶数量，供测试与诊断使用。
func (l *RateLimiter) Len() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return len(l.buckets)
}

// RateLimit 把限流器挂成 gin 中间件；超限返回 429 + Retry-After。
// trusted 是允许提供 X-Forwarded-For 的反向代理网段。
func RateLimit(limiter *RateLimiter, trusted []netip.Prefix) gin.HandlerFunc {
	return func(c *gin.Context) {
		allowed, retryAfter := limiter.Allow(ClientIP(c.Request, trusted))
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
