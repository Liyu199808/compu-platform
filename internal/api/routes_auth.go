package api

import (
	"encoding/json"
	"net/http"
	"time"

	"github.com/Liyu199808/compu-platform/internal/clock"
	"github.com/Liyu199808/compu-platform/internal/config"
	"github.com/Liyu199808/compu-platform/internal/domain"
	"github.com/Liyu199808/compu-platform/internal/eventhub"
	"github.com/Liyu199808/compu-platform/internal/middleware"
	"github.com/Liyu199808/compu-platform/internal/service"

	"github.com/gin-gonic/gin"
)

// RegisterAuthRoutes 注册认证路由。
// T1 只填充本文件，不修改 router.go；中间件按路由挂载。
func RegisterAuthRoutes(rg *gin.RouterGroup, deps *Deps) {
	if deps == nil || deps.Store == nil {
		return
	}

	cfg := deps.Config
	if cfg == nil {
		cfg = &config.Config{}
	}
	clk := deps.Clock
	if clk == nil {
		clk = clock.NewRealClock()
	}

	svc := service.NewAuthService(deps.Store, cfg, clk)
	handler := &authHandler{svc: svc, cfg: cfg, events: deps.Events}
	csrf := middleware.CSRFGuard(cfg.PublicOrigin)
	requireAuth := middleware.RequireAuth(svc)

	auth := rg.Group("/auth")
	// CSRF 在限流之前：跨站请求不消耗配额。
	auth.POST("/register", csrf, middleware.RateLimit(middleware.NewRateLimiter(3, time.Minute, clk), cfg.TrustedProxies), handler.register)
	auth.POST("/login", csrf, middleware.RateLimit(middleware.NewRateLimiter(5, time.Minute, clk), cfg.TrustedProxies), handler.login)
	auth.POST("/logout", csrf, handler.logout)
	auth.GET("/me", requireAuth, handler.me)
	auth.PATCH("/me", csrf, requireAuth, handler.updateMe)

	// 管理员只读用户目录：用于查看所有人的邮箱；普通用户 403。
	rg.GET("/users", requireAuth, middleware.RequireAdmin(), handler.listUsers)
}

type authHandler struct {
	svc    *service.AuthService
	cfg    *config.Config
	events *eventhub.Hub
}

type authRegisterRequest struct {
	Username        string  `json:"username"`
	Password        string  `json:"password"`
	Email           *string `json:"email"`
	AdminInviteCode string  `json:"admin_invite_code"`
}

type authLoginRequest struct {
	Username string `json:"username"`
	Password string `json:"password"`
}

// authOptionalEmail 区分字段缺失（保持不变）、null/空串（清除）与字符串（设置）。
type authOptionalEmail struct {
	Set   bool
	Value *string
}

func (o *authOptionalEmail) UnmarshalJSON(data []byte) error {
	o.Set = true
	if string(data) == "null" {
		o.Value = nil
		return nil
	}
	var value string
	if err := json.Unmarshal(data, &value); err != nil {
		return err
	}
	o.Value = &value
	return nil
}

type authUpdateMeRequest struct {
	Email       authOptionalEmail `json:"email"`
	EmailNotify *bool             `json:"email_notify"`
}

type authUserResponse struct {
	ID          string      `json:"id"`
	Username    string      `json:"username"`
	Role        domain.Role `json:"role"`
	Email       *string     `json:"email"`
	EmailNotify bool        `json:"email_notify"`
}

func authUserDTO(user *domain.User) authUserResponse {
	return authUserResponse{
		ID:          user.ID,
		Username:    user.Username,
		Role:        user.Role,
		Email:       user.Email,
		EmailNotify: user.EmailNotify,
	}
}

type adminUserResponse struct {
	ID          string      `json:"id"`
	Username    string      `json:"username"`
	Role        domain.Role `json:"role"`
	Email       *string     `json:"email"`
	EmailNotify bool        `json:"email_notify"`
	CreatedAt   string      `json:"created_at"`
}

type adminUsersResponse struct {
	Users []adminUserResponse `json:"users"`
}

// listUsers 返回全部用户，仅管理员可访问；不包含 password_hash。
func (h *authHandler) listUsers(c *gin.Context) {
	users, err := h.svc.ListUsers(c.Request.Context())
	if err != nil {
		middleware.WriteError(c, err)
		return
	}

	resp := adminUsersResponse{Users: make([]adminUserResponse, 0, len(users))}
	for _, user := range users {
		resp.Users = append(resp.Users, adminUserResponse{
			ID:          user.ID,
			Username:    user.Username,
			Role:        user.Role,
			Email:       user.Email,
			EmailNotify: user.EmailNotify,
			CreatedAt:   formatAPITime(user.CreatedAt),
		})
	}
	c.JSON(http.StatusOK, resp)
}

func (h *authHandler) register(c *gin.Context) {
	var req authRegisterRequest
	if !middleware.BindJSON(c, &req) {
		return
	}

	result, err := h.svc.Register(c.Request.Context(), service.RegisterInput{
		Username:        req.Username,
		Password:        req.Password,
		Email:           req.Email,
		AdminInviteCode: req.AdminInviteCode,
	})
	if err != nil {
		middleware.WriteError(c, err)
		return
	}

	middleware.SetSessionCookie(c, result.Token, h.svc.SessionTTL(), h.cfg.CookieSecure)
	c.JSON(http.StatusCreated, authUserDTO(result.User))
}

func (h *authHandler) login(c *gin.Context) {
	var req authLoginRequest
	if !middleware.BindJSON(c, &req) {
		return
	}

	result, err := h.svc.Login(c.Request.Context(), req.Username, req.Password)
	if err != nil {
		middleware.WriteError(c, err)
		return
	}

	middleware.SetSessionCookie(c, result.Token, h.svc.SessionTTL(), h.cfg.CookieSecure)
	c.JSON(http.StatusOK, authUserDTO(result.User))
}

func (h *authHandler) logout(c *gin.Context) {
	rawToken, _ := c.Cookie(middleware.SessionCookieName)
	err := h.svc.Logout(c.Request.Context(), rawToken)

	// 服务端强制下线：立即断开该 session 已建立的 SSE 连接，
	// 不影响同一用户在其他设备/会话上的连接。
	if h.events != nil && rawToken != "" {
		h.events.CloseSession(middleware.SessionTokenHash(rawToken))
	}

	middleware.ClearSessionCookie(c, h.cfg.CookieSecure)
	if err != nil {
		middleware.WriteError(c, err)
		return
	}
	c.Status(http.StatusNoContent)
}

func (h *authHandler) me(c *gin.Context) {
	user, ok := middleware.CurrentUser(c)
	if !ok {
		middleware.WriteError(c, domain.ErrUnauthorized)
		return
	}
	c.JSON(http.StatusOK, authUserDTO(user))
}

func (h *authHandler) updateMe(c *gin.Context) {
	user, ok := middleware.CurrentUser(c)
	if !ok {
		middleware.WriteError(c, domain.ErrUnauthorized)
		return
	}

	var req authUpdateMeRequest
	if !middleware.BindJSON(c, &req) {
		return
	}

	updated, err := h.svc.UpdateProfile(c.Request.Context(), user.ID, service.ProfilePatch{
		EmailSet:    req.Email.Set,
		Email:       req.Email.Value,
		EmailNotify: req.EmailNotify,
	})
	if err != nil {
		middleware.WriteError(c, err)
		return
	}
	c.JSON(http.StatusOK, authUserDTO(updated))
}
