// Package testutil 提供测试基建：临时库、测试 Router、认证辅助与断言工具。
// 后续任务只读不改；LoginAs 的实现在 T1 合并后补齐。
package testutil

import (
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	"github.com/Liyu199808/compu-platform/internal/api"
	"github.com/Liyu199808/compu-platform/internal/store"
)

// NewTestStore 在临时目录创建并迁移一个独立 SQLite 库。
// t.TempDir 在测试结束后自动删除目录；Cleanup 注册在 TempDir 之后，
// 因此 LIFO 顺序会先关闭数据库，再删除目录。
func NewTestStore(t *testing.T) *store.DB {
	t.Helper()

	path := filepath.Join(t.TempDir(), "test.db")
	db, err := store.Open(path)
	if err != nil {
		t.Fatalf("创建测试数据库失败：%v", err)
	}
	t.Cleanup(func() {
		if err := db.Close(); err != nil {
			t.Errorf("关闭测试数据库失败：%v", err)
		}
	})
	return db
}

// NewTestRouter 启动一个测试 HTTP 服务，并返回带 cookie jar 的客户端。
func NewTestRouter(t *testing.T, deps *api.Deps) (*httptest.Server, *http.Client) {
	t.Helper()

	srv := httptest.NewServer(api.NewRouter(deps))
	t.Cleanup(srv.Close)

	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatalf("创建 cookie jar 失败：%v", err)
	}
	client := &http.Client{
		Jar:     jar,
		Timeout: 5 * time.Second,
	}
	return srv, client
}

// LoginAs 在测试中注册并登录指定用户。
// TODO(T1)：T1 合并后按 DESIGN §7.1 实现注册/登录请求。
// T0 只保留签名，调用即失败，避免误以为已经有认证能力。
func LoginAs(t *testing.T, client *http.Client, baseURL, username, password string) {
	t.Helper()
	_, _, _, _ = client, baseURL, username, password
	t.Fatalf("LoginAs 尚未实现：T1 合并后补实现")
}

// RequireEqual 断言两个值相等。
func RequireEqual[T comparable](t *testing.T, got, want T) {
	t.Helper()
	if got != want {
		t.Fatalf("值不相等：got=%v, want=%v", got, want)
	}
}

// RequireNoError 断言 err 为 nil。
func RequireNoError(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatalf("预期无错误，实际为：%v", err)
	}
}

// RequireTrue 断言条件为真，失败时输出格式化信息。
func RequireTrue(t *testing.T, ok bool, format string, args ...any) {
	t.Helper()
	if !ok {
		t.Fatalf(format, args...)
	}
}
