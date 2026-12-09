package api_test

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
)

type adminUserTestDTO struct {
	ID          string  `json:"id"`
	Username    string  `json:"username"`
	Role        string  `json:"role"`
	Email       *string `json:"email"`
	EmailNotify bool    `json:"email_notify"`
	CreatedAt   string  `json:"created_at"`
}

type adminUsersTestResponse struct {
	Users []adminUserTestDTO `json:"users"`
}

// TestAdminUsersList 验证管理员只读用户目录：
// 管理员能看到所有人的邮箱；普通用户 403；未登录 401；响应不含 password_hash。
func TestAdminUsersList(t *testing.T) {
	env := newTaskTestEnv(t)
	client := env.newClient()

	resp, data := env.do(client, http.MethodPost, "/api/auth/register", map[string]any{
		"username": "bob",
		"password": "password123",
		"email":    "bob@example.com",
	})
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("注册普通用户失败：status=%d body=%s", resp.StatusCode, data)
	}

	resp, data = env.do(client, http.MethodPost, "/api/auth/register", map[string]any{
		"username":          "bob_admin",
		"password":          "password123",
		"email":             "admin@example.com",
		"admin_invite_code": taskTestAdminInvite,
	})
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("注册管理员失败：status=%d body=%s", resp.StatusCode, data)
	}

	resp, data = env.do(client, http.MethodGet, "/api/users", nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("管理员获取用户列表失败：status=%d body=%s", resp.StatusCode, data)
	}
	if strings.Contains(string(data), "password_hash") {
		t.Fatalf("用户列表不应包含 password_hash：%s", data)
	}

	var body adminUsersTestResponse
	if err := json.Unmarshal(data, &body); err != nil {
		t.Fatalf("解析用户列表失败：%v（body=%s）", err, data)
	}
	if len(body.Users) != 2 {
		t.Fatalf("用户数 = %d，期望 2", len(body.Users))
	}
	byName := make(map[string]adminUserTestDTO, len(body.Users))
	for _, user := range body.Users {
		byName[user.Username] = user
	}
	if got := byName["bob"].Email; got == nil || *got != "bob@example.com" {
		t.Fatalf("bob 邮箱错误：%v", got)
	}
	if got := byName["bob_admin"].Email; got == nil || *got != "admin@example.com" {
		t.Fatalf("管理员邮箱错误：%v", got)
	}
	if byName["bob_admin"].Role != "ADMIN" {
		t.Fatalf("管理员角色错误：%q", byName["bob_admin"].Role)
	}

	// 普通用户（bob）登录后访问 -> 403。
	resp, data = env.do(client, http.MethodPost, "/api/auth/login", map[string]any{
		"username": "bob",
		"password": "password123",
	})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("普通用户登录失败：status=%d body=%s", resp.StatusCode, data)
	}
	resp, data = env.do(client, http.MethodGet, "/api/users", nil)
	taskTestRequireError(t, resp, data, http.StatusForbidden, "FORBIDDEN")

	// 未登录 -> 401（空 cookie jar）。
	resp, data = env.do(env.newClient(), http.MethodGet, "/api/users", nil)
	taskTestRequireError(t, resp, data, http.StatusUnauthorized, "UNAUTHORIZED")
}
