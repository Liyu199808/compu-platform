// Package clock 提供可注入的时钟抽象，便于测试中控制时间。
package clock

import "time"

// Clock 是时间来源抽象。
type Clock interface {
	Now() time.Time
}

// RealClock 使用系统时间。
type RealClock struct{}

// NewRealClock 返回系统时钟。
func NewRealClock() Clock {
	return RealClock{}
}

// Now 返回当前系统时间。
func (RealClock) Now() time.Time {
	return time.Now()
}
