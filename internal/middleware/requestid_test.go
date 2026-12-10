package middleware_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/Liyu199808/compu-platform/internal/domain"
	"github.com/Liyu199808/compu-platform/internal/middleware"

	"github.com/gin-gonic/gin"
)

func newRequestIDRouter() *gin.Engine {
	gin.SetMode(gin.TestMode)
	router := gin.New()
	router.Use(middleware.RequestID())
	router.GET("/ok", func(c *gin.Context) {
		id := middleware.RequestIDFrom(c)
		ctxID := middleware.RequestIDFromContext(c.Request.Context())
		if id != ctxID {
			c.String(http.StatusInternalServerError, "context mismatch")
			return
		}
		c.String(http.StatusOK, id)
	})
	router.GET("/fail", func(c *gin.Context) {
		middleware.WriteError(c, domain.ErrInternal)
	})
	return router
}

func TestRequestIDEchoesValidClientID(t *testing.T) {
	router := newRequestIDRouter()
	req := httptest.NewRequest(http.MethodGet, "/ok", nil)
	req.Header.Set(middleware.RequestIDHeader, "trace-abc123")
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)

	if got := rec.Header().Get(middleware.RequestIDHeader); got != "trace-abc123" {
		t.Fatalf("响应头 request id 错误：%q", got)
	}
	if got := rec.Body.String(); got != "trace-abc123" {
		t.Fatalf("context 中的 request id 错误：%q", got)
	}
}

func TestRequestIDReplacesInvalidClientID(t *testing.T) {
	router := newRequestIDRouter()
	req := httptest.NewRequest(http.MethodGet, "/ok", nil)
	req.Header.Set(middleware.RequestIDHeader, "bad id")
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)

	got := rec.Header().Get(middleware.RequestIDHeader)
	if got == "" || got == "bad id" {
		t.Fatalf("非法 request id 应被替换：%q", got)
	}
	if rec.Body.String() != got {
		t.Fatalf("context 中的 request id 与响应头不一致：%q vs %q", rec.Body.String(), got)
	}
}

func TestWriteErrorIncludesRequestID(t *testing.T) {
	router := newRequestIDRouter()
	req := httptest.NewRequest(http.MethodGet, "/fail", nil)
	req.Header.Set(middleware.RequestIDHeader, "trace-abc123")
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)

	var payload struct {
		Error struct {
			Code      string `json:"code"`
			RequestID string `json:"request_id"`
		} `json:"error"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
		t.Fatalf("解析错误体失败：%v", err)
	}
	if payload.Error.Code != "INTERNAL" {
		t.Fatalf("错误码错误：%q", payload.Error.Code)
	}
	if payload.Error.RequestID != "trace-abc123" {
		t.Fatalf("错误体 request_id 错误：%q", payload.Error.RequestID)
	}
}
