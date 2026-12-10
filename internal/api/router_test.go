package api_test

import (
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/Liyu199808/compu-platform/internal/api"
	"github.com/Liyu199808/compu-platform/internal/clock"
	"github.com/Liyu199808/compu-platform/internal/config"
	"github.com/Liyu199808/compu-platform/internal/testutil"
)

func newDeps(t *testing.T) *api.Deps {
	t.Helper()
	return &api.Deps{
		Config: &config.Config{},
		Store:  testutil.NewTestStore(t),
		Clock:  clock.NewRealClock(),
	}
}

func get(t *testing.T, client *http.Client, url string) (int, string) {
	t.Helper()

	resp, err := client.Get(url)
	if err != nil {
		t.Fatalf("GET %s 失败：%v", url, err)
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("读取响应失败：%v", err)
	}
	return resp.StatusCode, string(body)
}

func TestHealthzOK(t *testing.T) {
	deps := newDeps(t)
	srv, client := testutil.NewTestRouter(t, deps)

	status, body := get(t, client, srv.URL+"/api/healthz")
	if status != http.StatusOK {
		t.Fatalf("状态码错误：got=%d, want=200", status)
	}
	if body != `{"status":"ok"}` {
		t.Fatalf("响应体错误：got=%q", body)
	}
}

func TestHealthzDBError(t *testing.T) {
	deps := newDeps(t)
	if err := deps.Store.Close(); err != nil {
		t.Fatalf("关闭测试数据库失败：%v", err)
	}

	srv, client := testutil.NewTestRouter(t, deps)
	status, body := get(t, client, srv.URL+"/api/healthz")
	if status != http.StatusServiceUnavailable {
		t.Fatalf("状态码错误：got=%d, want=503", status)
	}
	if body != `{"status":"error"}` {
		t.Fatalf("响应体错误：got=%q", body)
	}
}

func TestUnknownAPIRouteIsJSON404(t *testing.T) {
	deps := newDeps(t)
	srv, client := testutil.NewTestRouter(t, deps)

	status, body := get(t, client, srv.URL+"/api/does-not-exist")
	if status != http.StatusNotFound {
		t.Fatalf("状态码错误：got=%d, want=404", status)
	}
	if !strings.Contains(body, `"code":"NOT_FOUND"`) {
		t.Fatalf("响应体不是统一 404：%q", body)
	}
}

func TestRequestIDHeaderAndErrorBody(t *testing.T) {
	deps := newDeps(t)
	srv, client := testutil.NewTestRouter(t, deps)

	req, err := http.NewRequest(http.MethodGet, srv.URL+"/api/does-not-exist", nil)
	if err != nil {
		t.Fatalf("构造请求失败：%v", err)
	}
	req.Header.Set("X-Request-ID", "trace-abc123")
	resp, err := client.Do(req)
	if err != nil {
		t.Fatalf("请求失败：%v", err)
	}
	raw, err := io.ReadAll(resp.Body)
	resp.Body.Close()
	if err != nil {
		t.Fatalf("读取响应失败：%v", err)
	}
	if got := resp.Header.Get("X-Request-ID"); got != "trace-abc123" {
		t.Fatalf("响应头 request id 错误：%q", got)
	}
	if !strings.Contains(string(raw), `"request_id":"trace-abc123"`) {
		t.Fatalf("404 错误体缺少 request_id：%q", raw)
	}

	req, err = http.NewRequest(http.MethodGet, srv.URL+"/api/auth/me", nil)
	if err != nil {
		t.Fatalf("构造请求失败：%v", err)
	}
	req.Header.Set("X-Request-ID", "trace-abc123")
	resp, err = client.Do(req)
	if err != nil {
		t.Fatalf("请求失败：%v", err)
	}
	raw, err = io.ReadAll(resp.Body)
	resp.Body.Close()
	if err != nil {
		t.Fatalf("读取响应失败：%v", err)
	}
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("未登录应返回 401：got=%d", resp.StatusCode)
	}
	if !strings.Contains(string(raw), `"request_id":"trace-abc123"`) {
		t.Fatalf("401 错误体缺少 request_id：%q", raw)
	}
}

func TestRequestBodyLimit(t *testing.T) {
	deps := newDeps(t)
	srv, client := testutil.NewTestRouter(t, deps)

	body := `{"username":"alice","password":"` + strings.Repeat("x", 1<<20) + `"}`
	req, err := http.NewRequest(http.MethodPost, srv.URL+"/api/auth/login", strings.NewReader(body))
	if err != nil {
		t.Fatalf("构造请求失败：%v", err)
	}
	req.Header.Set("Content-Type", "application/json")

	resp, err := client.Do(req)
	if err != nil {
		t.Fatalf("请求失败：%v", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusRequestEntityTooLarge {
		t.Fatalf("超大请求体应返回 413：got=%d", resp.StatusCode)
	}
	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("读取响应失败：%v", err)
	}
	if !strings.Contains(string(raw), `"code":"PAYLOAD_TOO_LARGE"`) {
		t.Fatalf("错误码不符：%q", raw)
	}
}
