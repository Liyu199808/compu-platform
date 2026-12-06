package middleware_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/Liyu199808/compu-platform/internal/domain"
	"github.com/Liyu199808/compu-platform/internal/middleware"

	"github.com/gin-gonic/gin"
)

type authTestAuthenticator struct {
	user *domain.User
	err  error
}

func (a authTestAuthenticator) Authenticate(ctx context.Context, rawToken string) (*domain.User, error) {
	return a.user, a.err
}

func newAuthTestMiddlewareRouter(authenticator middleware.Authenticator) *gin.Engine {
	gin.SetMode(gin.TestMode)
	router := gin.New()
	router.GET("/private",
		middleware.RequireAuth(authenticator),
		middleware.RequireAdmin(),
		func(c *gin.Context) {
			c.Status(http.StatusOK)
		},
	)
	return router
}

func authTestMiddlewareRequest(router http.Handler, withCookie bool) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodGet, "/private", nil)
	if withCookie {
		req.AddCookie(&http.Cookie{Name: middleware.SessionCookieName, Value: "token"})
	}
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	return rec
}

func authTestRequireErrorCode(t *testing.T, rec *httptest.ResponseRecorder, status int, code string) {
	t.Helper()

	if rec.Code != status {
		t.Fatalf("状态码不符：got=%d want=%d", rec.Code, status)
	}
	var body struct {
		Error struct {
			Code string `json:"code"`
		} `json:"error"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("解析错误体失败：%v", err)
	}
	if body.Error.Code != code {
		t.Fatalf("错误码不符：got=%q want=%q", body.Error.Code, code)
	}
}

func TestRequireAdminForbidsUser(t *testing.T) {
	router := newAuthTestMiddlewareRouter(authTestAuthenticator{
		user: &domain.User{ID: "u1", Username: "alice", Role: domain.RoleUser},
	})
	rec := authTestMiddlewareRequest(router, true)
	authTestRequireErrorCode(t, rec, http.StatusForbidden, "FORBIDDEN")
}

func TestRequireAdminAllowsAdmin(t *testing.T) {
	router := newAuthTestMiddlewareRouter(authTestAuthenticator{
		user: &domain.User{ID: "u1", Username: "admin", Role: domain.RoleAdmin},
	})
	rec := authTestMiddlewareRequest(router, true)
	if rec.Code != http.StatusOK {
		t.Fatalf("管理员应放行，实际状态码为 %d", rec.Code)
	}
}

func TestRequireAuthRejectsMissingCookie(t *testing.T) {
	router := newAuthTestMiddlewareRouter(authTestAuthenticator{
		user: &domain.User{ID: "u1", Username: "alice", Role: domain.RoleUser},
	})
	rec := authTestMiddlewareRequest(router, false)
	authTestRequireErrorCode(t, rec, http.StatusUnauthorized, "UNAUTHORIZED")
}
