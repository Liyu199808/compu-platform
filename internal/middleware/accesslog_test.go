package middleware_test

import (
	"bytes"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/Liyu199808/compu-platform/internal/domain"
	"github.com/Liyu199808/compu-platform/internal/middleware"

	"github.com/gin-gonic/gin"
)

func newJSONLogger(w io.Writer) *slog.Logger {
	return slog.New(slog.NewJSONHandler(w, nil))
}

type recordingHTTPObserver struct {
	inFlight []int
	requests []string
}

func (o *recordingHTTPObserver) HTTPInFlight(delta int) {
	o.inFlight = append(o.inFlight, delta)
}

func (o *recordingHTTPObserver) ObserveHTTPRequest(method, route string, status int, duration time.Duration) {
	o.requests = append(o.requests, method+" "+route)
}

func TestAccessLogFieldsAndObserver(t *testing.T) {
	gin.SetMode(gin.TestMode)
	var buf bytes.Buffer
	logger := newJSONLogger(&buf)
	observer := &recordingHTTPObserver{}

	router := gin.New()
	router.Use(middleware.RequestID(), middleware.AccessLog(logger, nil, observer))
	router.GET("/ok", func(c *gin.Context) {
		c.Set(middleware.AuthUserKey, &domain.User{ID: "user-1"})
		c.Status(http.StatusOK)
	})

	req := httptest.NewRequest(http.MethodGet, "/ok", nil)
	req.Header.Set(middleware.RequestIDHeader, "trace-abc123")
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)

	var entry map[string]any
	if err := json.Unmarshal(buf.Bytes(), &entry); err != nil {
		t.Fatalf("解析日志失败：%v raw=%q", err, buf.String())
	}
	checks := map[string]any{
		"request_id": "trace-abc123",
		"method":     "GET",
		"route":      "/ok",
		"status":     float64(200),
		"user_id":    "user-1",
	}
	for key, want := range checks {
		if got := entry[key]; got != want {
			t.Fatalf("日志字段 %s 错误：got=%v want=%v", key, got, want)
		}
	}
	if len(observer.inFlight) != 2 || observer.inFlight[0] != 1 || observer.inFlight[1] != -1 {
		t.Fatalf("in-flight 观测错误：%v", observer.inFlight)
	}
	if len(observer.requests) != 1 || observer.requests[0] != "GET /ok" {
		t.Fatalf("请求观测错误：%v", observer.requests)
	}
}

func TestAccessLogUsesErrorLevelFor500(t *testing.T) {
	gin.SetMode(gin.TestMode)
	var buf bytes.Buffer
	logger := newJSONLogger(&buf)

	router := gin.New()
	router.Use(middleware.RequestID(), middleware.AccessLog(logger, nil, nil))
	router.GET("/fail", func(c *gin.Context) {
		middleware.WriteError(c, domain.ErrInternal)
	})

	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/fail", nil))

	var entry map[string]any
	if err := json.Unmarshal(buf.Bytes(), &entry); err != nil {
		t.Fatalf("解析日志失败：%v raw=%q", err, buf.String())
	}
	if entry["level"] != "ERROR" {
		t.Fatalf("500 应使用 ERROR 级别：%v", entry["level"])
	}
	if entry["error_code"] != "INTERNAL" {
		t.Fatalf("error_code 错误：%v", entry["error_code"])
	}
}
