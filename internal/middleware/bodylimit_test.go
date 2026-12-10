package middleware_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Liyu199808/compu-platform/internal/middleware"

	"github.com/gin-gonic/gin"
)

func newBodyLimitRouter(max int64) *gin.Engine {
	gin.SetMode(gin.TestMode)
	router := gin.New()
	router.Use(middleware.BodyLimit(max))
	router.POST("/json", func(c *gin.Context) {
		var body map[string]any
		if !middleware.BindJSON(c, &body) {
			return
		}
		c.Status(http.StatusOK)
	})
	return router
}

func bodyLimitRequest(router http.Handler, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPost, "/json", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	return rec
}

func TestBodyLimitRejectsOversizedBody(t *testing.T) {
	router := newBodyLimitRouter(32)
	rec := bodyLimitRequest(router, `{"a":"`+strings.Repeat("x", 100)+`"}`)

	if rec.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("状态码错误：got=%d want=413", rec.Code)
	}
	var payload struct {
		Error struct {
			Code string `json:"code"`
		} `json:"error"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
		t.Fatalf("解析错误体失败：%v", err)
	}
	if payload.Error.Code != "PAYLOAD_TOO_LARGE" {
		t.Fatalf("错误码错误：got=%q", payload.Error.Code)
	}
}

func TestBodyLimitAllowsNormalBody(t *testing.T) {
	router := newBodyLimitRouter(32)
	rec := bodyLimitRequest(router, `{"a":1}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("正常请求应通过：got=%d body=%s", rec.Code, rec.Body.String())
	}
}

func TestBodyLimitKeepsInvalidJSONCode(t *testing.T) {
	router := newBodyLimitRouter(32)
	rec := bodyLimitRequest(router, `{`)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("非法 JSON 应返回 400：got=%d", rec.Code)
	}
	var payload struct {
		Error struct {
			Code string `json:"code"`
		} `json:"error"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
		t.Fatalf("解析错误体失败：%v", err)
	}
	if payload.Error.Code != "INVALID_JSON" {
		t.Fatalf("错误码错误：got=%q", payload.Error.Code)
	}
}
