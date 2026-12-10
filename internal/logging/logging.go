// Package logging 构造服务端结构化日志器。
package logging

import (
	"log/slog"
	"os"
)

// New 按 format 构造 slog.Logger：json（默认）或 text。
func New(format string) *slog.Logger {
	opts := &slog.HandlerOptions{Level: slog.LevelInfo}
	if format == "text" {
		return slog.New(slog.NewTextHandler(os.Stdout, opts))
	}
	return slog.New(slog.NewJSONHandler(os.Stdout, opts))
}
