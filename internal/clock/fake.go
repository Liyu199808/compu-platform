package clock

import (
	"sync"
	"time"
)

// FakeClock 是可手动推进的测试时钟，供后续任务的定时/到期测试使用。
type FakeClock struct {
	mu  sync.Mutex
	now time.Time
}

// NewFakeClock 创建一个从 t 开始的假时钟。
func NewFakeClock(t time.Time) *FakeClock {
	return &FakeClock{now: t}
}

// Now 返回当前假时间。
func (c *FakeClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

// Advance 将假时间向前推进 d。
func (c *FakeClock) Advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = c.now.Add(d)
}

// Set 将假时间设置为 t。
func (c *FakeClock) Set(t time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = t
}
