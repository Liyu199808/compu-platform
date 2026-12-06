package testutil_test

import (
	"context"
	"io"
	"net/http"
	"testing"

	"github.com/Liyu199808/compu-platform/internal/api"
	"github.com/Liyu199808/compu-platform/internal/clock"
	"github.com/Liyu199808/compu-platform/internal/config"
	"github.com/Liyu199808/compu-platform/internal/domain"
	"github.com/Liyu199808/compu-platform/internal/testutil"
)

func TestNewTestStoreUsable(t *testing.T) {
	db := testutil.NewTestStore(t)

	if err := db.Ping(context.Background()); err != nil {
		t.Fatalf("测试库 Ping 失败：%v", err)
	}

	var one int
	if err := db.SQLDB().QueryRow(`SELECT 1`).Scan(&one); err != nil {
		t.Fatalf("测试库查询失败：%v", err)
	}
	testutil.RequireEqual(t, one, 1)

	err := db.UpsertNodes(context.Background(), []domain.Node{{Name: "node-a", TotalGPUs: 1}})
	testutil.RequireNoError(t, err)
}

func TestNewTestRouterHealthz(t *testing.T) {
	db := testutil.NewTestStore(t)
	deps := &api.Deps{
		Config: &config.Config{},
		Store:  db,
		Clock:  clock.NewRealClock(),
	}

	srv, client := testutil.NewTestRouter(t, deps)
	resp, err := client.Get(srv.URL + "/api/healthz")
	if err != nil {
		t.Fatalf("健康检查请求失败：%v", err)
	}
	defer resp.Body.Close()

	testutil.RequireEqual(t, resp.StatusCode, http.StatusOK)
	body, err := io.ReadAll(resp.Body)
	testutil.RequireNoError(t, err)
	testutil.RequireEqual(t, string(body), `{"status":"ok"}`)
}
