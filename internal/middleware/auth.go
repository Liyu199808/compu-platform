package middleware

import (
	"context"
	"crypto/sha256"
	"encoding/hex"

	"github.com/Liyu199808/compu-platform/internal/domain"

	"github.com/gin-gonic/gin"
)

// SessionCookieName 是服务端会话 cookie 名。
const SessionCookieName = "cp_session"

// AuthUserKey 是 gin.Context 中当前用户的键。
const AuthUserKey = "middleware.current_user"

// ErrForbidden 是 DESIGN §7.4 之外新增的管理员权限错误码（已与用户确认）。
var ErrForbidden = domain.NewError(403, "FORBIDDEN", "需要管理员权限")

// Authenticator 从原始 token 解析当前用户；*service.AuthService 实现该接口。
type Authenticator interface {
	Authenticate(ctx context.Context, rawToken string) (*domain.User, error)
}

// RequireAuth 读取 cp_session，校验后把用户注入 gin.Context。
func RequireAuth(authenticator Authenticator) gin.HandlerFunc {
	return func(c *gin.Context) {
		rawToken, err := c.Cookie(SessionCookieName)
		if err != nil || rawToken == "" {
			WriteError(c, domain.ErrUnauthorized)
			return
		}

		user, err := authenticator.Authenticate(c.Request.Context(), rawToken)
		if err != nil {
			WriteError(c, err)
			return
		}
		if user == nil {
			WriteError(c, domain.ErrUnauthorized)
			return
		}

		c.Set(AuthUserKey, user)
		c.Next()
	}
}

// CurrentUser 取出 RequireAuth 注入的当前用户。
func CurrentUser(c *gin.Context) (*domain.User, bool) {
	value, ok := c.Get(AuthUserKey)
	if !ok {
		return nil, false
	}
	user, ok := value.(*domain.User)
	if !ok || user == nil {
		return nil, false
	}
	return user, true
}

// SessionTokenHash 返回会话 token 的 SHA-256 十六进制。
// 必须与 service.AuthService 内部的 token 哈希保持一致；
// 用于按会话关闭 SSE（登出/强制下线）而不影响该用户的其他会话。
func SessionTokenHash(rawToken string) string {
	sum := sha256.Sum256([]byte(rawToken))
	return hex.EncodeToString(sum[:])
}

// RequireAdmin 要求当前用户是管理员；需挂在 RequireAuth 之后。
func RequireAdmin() gin.HandlerFunc {
	return func(c *gin.Context) {
		user, ok := CurrentUser(c)
		if !ok || user.Role != domain.RoleAdmin {
			WriteError(c, ErrForbidden)
			return
		}
		c.Next()
	}
}
