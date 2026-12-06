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
