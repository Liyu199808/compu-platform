package api_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Liyu199808/compu-platform/internal/api"
	"github.com/Liyu199808/compu-platform/internal/clock"
	"github.com/Liyu199808/compu-platform/internal/config"
	"github.com/Liyu199808/compu-platform/internal/testutil"
)

var authTestClockStart = time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)

type authTestEnv struct {
	t      *testing.T
	srv    *httptest.Server
	client *http.Client
	clk    *clock.FakeClock
}

func newAuthTestEnv(t *testing.T, mutate func(*config.Config)) *authTestEnv {
	t.Helper()

	db := testutil.NewTestStore(t)
	cfg := &config.Config{BcryptCost: 4, SessionTTL: time.Hour}
	if mutate != nil {
		mutate(cfg)
	}
	clk := clock.NewFakeClock(authTestClockStart)
	srv, client := testutil.NewTestRouter(t, &api.Deps{Config: cfg, Store: db, Clock: clk})
	return &authTestEnv{t: t, srv: srv, client: client, clk: clk}
}

// request 发送 JSON 请求；非 GET 默认带 Content-Type，可通过 headers 覆盖。
func (e *authTestEnv) request(method, path string, body any, headers map[string]string) *http.Response {
	e.t.Helper()

	var payload []byte
	if body != nil {
		var err error
		payload, err = json.Marshal(body)
		if err != nil {
			e.t.Fatalf("序列化请求体失败：%v", err)
		}
	}

	req, err := http.NewRequest(method, e.srv.URL+path, bytes.NewReader(payload))
	if err != nil {
		e.t.Fatalf("构造请求失败：%v", err)
	}
	if method != http.MethodGet {
		req.Header.Set("Content-Type", "application/json")
	}
	for key, value := range headers {
		req.Header.Set(key, value)
	}

	resp, err := e.client.Do(req)
	if err != nil {
		e.t.Fatalf("%s %s 失败：%v", method, path, err)
	}
	return resp
}

func (e *authTestEnv) register(username string) authTestUser {
	e.t.Helper()

	resp := e.request(http.MethodPost, "/api/auth/register", map[string]any{
		"username": username,
		"password": "password123",
	}, nil)
	if resp.StatusCode != http.StatusCreated {
		body, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		e.t.Fatalf("注册 %q 失败：status=%d body=%s", username, resp.StatusCode, body)
	}
	return authTestDecodeUser(e.t, resp)
}

type authTestErrorBody struct {
	Error struct {
		Code    string `json:"code"`
		Message string `json:"message"`
	} `json:"error"`
}

func authTestRequireError(t *testing.T, resp *http.Response, status int, code string) {
	t.Helper()
	defer resp.Body.Close()

	if resp.StatusCode != status {
		body, _ := io.ReadAll(resp.Body)
		t.Fatalf("状态码不符：got=%d want=%d body=%s", resp.StatusCode, status, body)
	}

	var body authTestErrorBody
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		t.Fatalf("解析错误体失败：%v", err)
	}
	if body.Error.Code != code {
		t.Fatalf("错误码不符：got=%q want=%q", body.Error.Code, code)
	}
}

type authTestUser struct {
	ID          string  `json:"id"`
	Username    string  `json:"username"`
	Role        string  `json:"role"`
	Email       *string `json:"email"`
	EmailNotify bool    `json:"email_notify"`
}

func authTestDecodeUser(t *testing.T, resp *http.Response) authTestUser {
	t.Helper()
	defer resp.Body.Close()

	var user authTestUser
	if err := json.NewDecoder(resp.Body).Decode(&user); err != nil {
		t.Fatalf("解析用户响应失败：%v", err)
	}
	return user
}

func authTestCookie(resp *http.Response, name string) *http.Cookie {
	for _, cookie := range resp.Cookies() {
		if cookie.Name == name {
			return cookie
		}
	}
	return nil
}

func TestAuthRegisterSuccessHTTP(t *testing.T) {
	env := newAuthTestEnv(t, nil)
	resp := env.request(http.MethodPost, "/api/auth/register", map[string]any{
		"username": "alice",
		"password": "password123",
	}, nil)
	if resp.StatusCode != http.StatusCreated {
		body, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		t.Fatalf("注册状态码错误：got=%d body=%s", resp.StatusCode, body)
	}
	if cookie := authTestCookie(resp, "cp_session"); cookie == nil || cookie.Value == "" {
		resp.Body.Close()
		t.Fatal("注册应下发 cp_session cookie")
	}
	user := authTestDecodeUser(t, resp)
	if user.Username != "alice" || user.Role != "USER" || user.Email != nil || user.EmailNotify {
		t.Fatalf("注册响应用户不符：%+v", user)
	}

	// 自动登录：带 cookie 访问 /me。
	me := env.request(http.MethodGet, "/api/auth/me", nil, nil)
	if me.StatusCode != http.StatusOK {
		me.Body.Close()
		t.Fatalf("/me 状态码错误：got=%d", me.StatusCode)
	}
	meUser := authTestDecodeUser(t, me)
	if meUser.ID != user.ID {
		t.Fatalf("/me 用户不符：got=%s want=%s", meUser.ID, user.ID)
	}
}

func TestAuthCookieAttributes(t *testing.T) {
	env := newAuthTestEnv(t, nil)
	resp := env.request(http.MethodPost, "/api/auth/register", map[string]any{
		"username": "alice",
		"password": "password123",
	}, nil)
	defer resp.Body.Close()

	cookie := authTestCookie(resp, "cp_session")
	if cookie == nil {
		t.Fatal("缺少 cp_session cookie")
	}
	if !cookie.HttpOnly {
		t.Fatal("cookie 必须是 HttpOnly")
	}
	if cookie.SameSite != http.SameSiteLaxMode {
		t.Fatalf("cookie SameSite 应为 Lax，实际为 %v", cookie.SameSite)
	}
	if cookie.Path != "/" {
		t.Fatalf("cookie Path 应为 /，实际为 %q", cookie.Path)
	}
	if cookie.MaxAge != 3600 {
		t.Fatalf("cookie Max-Age 应为 3600，实际为 %d", cookie.MaxAge)
	}
	if cookie.Secure {
		t.Fatal("未开启 COOKIE_SECURE 时 cookie 不应带 Secure")
	}
}

func TestAuthCookieSecureAttribute(t *testing.T) {
	env := newAuthTestEnv(t, func(cfg *config.Config) {
		cfg.CookieSecure = true
	})
	resp := env.request(http.MethodPost, "/api/auth/register", map[string]any{
		"username": "alice",
		"password": "password123",
	}, nil)
	defer resp.Body.Close()

	cookie := authTestCookie(resp, "cp_session")
	if cookie == nil {
		t.Fatal("缺少 cp_session cookie")
	}
	if !cookie.Secure {
		t.Fatal("COOKIE_SECURE=true 时 cookie 必须带 Secure")
	}
}

func TestAuthRegisterDuplicateHTTP(t *testing.T) {
	env := newAuthTestEnv(t, nil)
	env.register("Alice")

	resp := env.request(http.MethodPost, "/api/auth/register", map[string]any{
		"username": "alice",
		"password": "password123",
	}, nil)
	authTestRequireError(t, resp, http.StatusConflict, "USERNAME_TAKEN")
}

func TestAuthRegisterWeakPasswordHTTP(t *testing.T) {
	env := newAuthTestEnv(t, nil)
	resp := env.request(http.MethodPost, "/api/auth/register", map[string]any{
		"username": "alice",
		"password": "short12",
	}, nil)
	authTestRequireError(t, resp, http.StatusBadRequest, "INVALID_PASSWORD")
}

func TestAuthRegisterInvalidUsernameHTTP(t *testing.T) {
	env := newAuthTestEnv(t, nil)
	resp := env.request(http.MethodPost, "/api/auth/register", map[string]any{
		"username": "ab",
		"password": "password123",
	}, nil)
	authTestRequireError(t, resp, http.StatusBadRequest, "INVALID_NAME")
}

func TestAuthRegisterInvalidEmailHTTP(t *testing.T) {
	env := newAuthTestEnv(t, nil)
	resp := env.request(http.MethodPost, "/api/auth/register", map[string]any{
		"username": "alice",
		"password": "password123",
		"email":    "not-an-email",
	}, nil)
	authTestRequireError(t, resp, http.StatusBadRequest, "INVALID_EMAIL")
}

func TestAuthRegisterWrongInviteCodeHTTP(t *testing.T) {
	env := newAuthTestEnv(t, func(cfg *config.Config) {
		cfg.AdminInviteCode = "correct-code"
	})
	resp := env.request(http.MethodPost, "/api/auth/register", map[string]any{
		"username":          "alice",
		"password":          "password123",
		"admin_invite_code": "wrong-code",
	}, nil)
	authTestRequireError(t, resp, http.StatusBadRequest, "INVALID_INVITE_CODE")
}

func TestAuthRegisterValidInviteCodeAdminHTTP(t *testing.T) {
	env := newAuthTestEnv(t, func(cfg *config.Config) {
		cfg.AdminInviteCode = "correct-code"
	})
	resp := env.request(http.MethodPost, "/api/auth/register", map[string]any{
		"username":          "alice",
		"password":          "password123",
		"admin_invite_code": "correct-code",
	}, nil)
	if resp.StatusCode != http.StatusCreated {
		body, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		t.Fatalf("注册状态码错误：got=%d body=%s", resp.StatusCode, body)
	}
	user := authTestDecodeUser(t, resp)
	if user.Role != "ADMIN" {
		t.Fatalf("正确邀请码应创建 ADMIN，实际为 %s", user.Role)
	}
}

func TestAuthLoginSuccessHTTP(t *testing.T) {
	env := newAuthTestEnv(t, nil)
	env.register("alice")

	resp := env.request(http.MethodPost, "/api/auth/login", map[string]any{
		"username": "alice",
		"password": "password123",
	}, nil)
	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		t.Fatalf("登录状态码错误：got=%d body=%s", resp.StatusCode, body)
	}
	if cookie := authTestCookie(resp, "cp_session"); cookie == nil || cookie.Value == "" {
		resp.Body.Close()
		t.Fatal("登录应下发 cp_session cookie")
	}
	user := authTestDecodeUser(t, resp)
	if user.Username != "alice" {
		t.Fatalf("登录用户不符：%+v", user)
	}
}

func TestAuthLoginWrongCredentialsHTTP(t *testing.T) {
	env := newAuthTestEnv(t, nil)
	env.register("alice")

	resp := env.request(http.MethodPost, "/api/auth/login", map[string]any{
		"username": "alice",
		"password": "wrong-password",
	}, nil)
	authTestRequireError(t, resp, http.StatusUnauthorized, "INVALID_CREDENTIALS")

	resp = env.request(http.MethodPost, "/api/auth/login", map[string]any{
		"username": "nobody",
		"password": "password123",
	}, nil)
	authTestRequireError(t, resp, http.StatusUnauthorized, "INVALID_CREDENTIALS")
}

func TestAuthLogoutClearsCookie(t *testing.T) {
	env := newAuthTestEnv(t, nil)
	env.register("alice")

	me := env.request(http.MethodGet, "/api/auth/me", nil, nil)
	if me.StatusCode != http.StatusOK {
		me.Body.Close()
		t.Fatalf("/me 状态码错误：got=%d", me.StatusCode)
	}
	me.Body.Close()

	resp := env.request(http.MethodPost, "/api/auth/logout", nil, nil)
	if resp.StatusCode != http.StatusNoContent {
		body, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		t.Fatalf("登出状态码错误：got=%d body=%s", resp.StatusCode, body)
	}
	if cookie := authTestCookie(resp, "cp_session"); cookie == nil || cookie.Value != "" {
		resp.Body.Close()
		t.Fatal("登出应下发空的 cp_session 以清除 cookie")
	}
	resp.Body.Close()

	after := env.request(http.MethodGet, "/api/auth/me", nil, nil)
	authTestRequireError(t, after, http.StatusUnauthorized, "UNAUTHORIZED")
}

func TestAuthLogoutWithoutSession(t *testing.T) {
	env := newAuthTestEnv(t, nil)
	resp := env.request(http.MethodPost, "/api/auth/logout", nil, nil)
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusNoContent {
		t.Fatalf("未登录登出应幂等返回 204，实际为 %d", resp.StatusCode)
	}
}

func TestAuthMeUnauthorized(t *testing.T) {
	env := newAuthTestEnv(t, nil)
	resp := env.request(http.MethodGet, "/api/auth/me", nil, nil)
	authTestRequireError(t, resp, http.StatusUnauthorized, "UNAUTHORIZED")
}

func TestAuthMePatchEmail(t *testing.T) {
	env := newAuthTestEnv(t, nil)
	env.register("alice")

	resp := env.request(http.MethodPatch, "/api/auth/me", map[string]any{
		"email": "alice@example.com",
	}, nil)
	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		t.Fatalf("PATCH /me 状态码错误：got=%d body=%s", resp.StatusCode, body)
	}
	user := authTestDecodeUser(t, resp)
	if user.Email == nil || *user.Email != "alice@example.com" {
		t.Fatalf("邮箱未更新：%+v", user)
	}

	bad := env.request(http.MethodPatch, "/api/auth/me", map[string]any{
		"email": "nope",
	}, nil)
	authTestRequireError(t, bad, http.StatusBadRequest, "INVALID_EMAIL")
}

func TestAuthMePatchClearEmail(t *testing.T) {
	env := newAuthTestEnv(t, nil)
	resp := env.request(http.MethodPost, "/api/auth/register", map[string]any{
		"username": "alice",
		"password": "password123",
		"email":    "alice@example.com",
	}, nil)
	if resp.StatusCode != http.StatusCreated {
		body, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		t.Fatalf("注册状态码错误：got=%d body=%s", resp.StatusCode, body)
	}
	resp.Body.Close()

	cleared := env.request(http.MethodPatch, "/api/auth/me", map[string]any{
		"email": nil,
	}, nil)
	user := authTestDecodeUser(t, cleared)
	if user.Email != nil {
		t.Fatalf("email=null 应清除邮箱，实际为 %q", *user.Email)
	}
}

func TestAuthMePatchEmailNotify(t *testing.T) {
	env := newAuthTestEnv(t, nil)
	env.register("alice")

	resp := env.request(http.MethodPatch, "/api/auth/me", map[string]any{
		"email_notify": true,
	}, nil)
	user := authTestDecodeUser(t, resp)
	if !user.EmailNotify {
		t.Fatal("email_notify 应为 true")
	}

	unchanged := env.request(http.MethodPatch, "/api/auth/me", map[string]any{}, nil)
	user = authTestDecodeUser(t, unchanged)
	if !user.EmailNotify {
		t.Fatal("空 patch 不应改变 email_notify")
	}
}

func TestSessionExpiryHTTP(t *testing.T) {
	env := newAuthTestEnv(t, nil)
	env.register("alice")

	env.clk.Advance(time.Hour)
	resp := env.request(http.MethodGet, "/api/auth/me", nil, nil)
	authTestRequireError(t, resp, http.StatusUnauthorized, "UNAUTHORIZED")
}

func TestRateLimitLogin(t *testing.T) {
	env := newAuthTestEnv(t, nil)
	env.register("alice")

	for i := 0; i < 5; i++ {
		resp := env.request(http.MethodPost, "/api/auth/login", map[string]any{
			"username": "alice",
			"password": "wrong-password",
		}, nil)
		if resp.StatusCode != http.StatusUnauthorized {
			resp.Body.Close()
			t.Fatalf("第 %d 次登录应返回 401，实际为 %d", i+1, resp.StatusCode)
		}
		resp.Body.Close()
	}

	resp := env.request(http.MethodPost, "/api/auth/login", map[string]any{
		"username": "alice",
		"password": "wrong-password",
	}, nil)
	if resp.Header.Get("Retry-After") == "" {
		resp.Body.Close()
		t.Fatal("限流响应必须带 Retry-After")
	}
	authTestRequireError(t, resp, http.StatusTooManyRequests, "RATE_LIMITED")
}

func TestRateLimitLoginRefill(t *testing.T) {
	env := newAuthTestEnv(t, nil)
	env.register("alice")

	body := map[string]any{"username": "alice", "password": "wrong-password"}
	for i := 0; i < 6; i++ {
		resp := env.request(http.MethodPost, "/api/auth/login", body, nil)
		resp.Body.Close()
	}

	env.clk.Advance(time.Minute)
	resp := env.request(http.MethodPost, "/api/auth/login", body, nil)
	authTestRequireError(t, resp, http.StatusUnauthorized, "INVALID_CREDENTIALS")
}

func TestRateLimitRegister(t *testing.T) {
	env := newAuthTestEnv(t, nil)

	for i := 0; i < 3; i++ {
		resp := env.request(http.MethodPost, "/api/auth/register", map[string]any{
			"username": fmt.Sprintf("user%d", i),
			"password": "password123",
		}, nil)
		if resp.StatusCode != http.StatusCreated {
			resp.Body.Close()
			t.Fatalf("第 %d 次注册应返回 201，实际为 %d", i+1, resp.StatusCode)
		}
		resp.Body.Close()
	}

	resp := env.request(http.MethodPost, "/api/auth/register", map[string]any{
		"username": "user3",
		"password": "password123",
	}, nil)
	if resp.Header.Get("Retry-After") == "" {
		resp.Body.Close()
		t.Fatal("限流响应必须带 Retry-After")
	}
	authTestRequireError(t, resp, http.StatusTooManyRequests, "RATE_LIMITED")
}

func TestAuthCSRFRejectsCrossSiteOrigin(t *testing.T) {
	env := newAuthTestEnv(t, nil)
	resp := env.request(http.MethodPost, "/api/auth/register", map[string]any{
		"username": "alice",
		"password": "password123",
	}, map[string]string{"Origin": "https://evil.example"})
	authTestRequireError(t, resp, http.StatusForbidden, "INVALID_ORIGIN")
}

func TestAuthCSRFRejectsNonJSON(t *testing.T) {
	env := newAuthTestEnv(t, nil)
	resp := env.request(http.MethodPost, "/api/auth/register", map[string]any{
		"username": "alice",
		"password": "password123",
	}, map[string]string{"Content-Type": "text/plain"})
	authTestRequireError(t, resp, http.StatusForbidden, "INVALID_ORIGIN")
}

func TestAuthCSRFAllowsConfiguredPublicOrigin(t *testing.T) {
	env := newAuthTestEnv(t, func(cfg *config.Config) {
		cfg.PublicOrigin = "https://app.example.com"
	})
	resp := env.request(http.MethodPost, "/api/auth/register", map[string]any{
		"username": "alice",
		"password": "password123",
	}, map[string]string{"Origin": "https://app.example.com"})
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("配置的 PUBLIC_ORIGIN 应放行，实际状态码为 %d", resp.StatusCode)
	}
}

func TestAuthCSRFAllowsMissingOrigin(t *testing.T) {
	env := newAuthTestEnv(t, nil)
	resp := env.request(http.MethodPost, "/api/auth/register", map[string]any{
		"username": "alice",
		"password": "password123",
	}, nil)
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("缺失 Origin 应放行（curl 场景），实际状态码为 %d", resp.StatusCode)
	}
}

func TestAuthInvalidJSON(t *testing.T) {
	env := newAuthTestEnv(t, nil)
	req, err := http.NewRequest(http.MethodPost, env.srv.URL+"/api/auth/register", strings.NewReader("{"))
	if err != nil {
		t.Fatalf("构造请求失败：%v", err)
	}
	req.Header.Set("Content-Type", "application/json")

	resp, err := env.client.Do(req)
	if err != nil {
		t.Fatalf("请求失败：%v", err)
	}
	authTestRequireError(t, resp, http.StatusBadRequest, "INVALID_JSON")
}
