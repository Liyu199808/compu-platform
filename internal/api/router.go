package api

import (
	"log/slog"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"strings"

	"github.com/Liyu199808/compu-platform/internal/middleware"

	"github.com/gin-gonic/gin"
)

// NewRouter 构造 HTTP 路由。
// T0 只暴露 /api/healthz；认证、任务、事件路由由后续任务填充。
func NewRouter(deps *Deps) *gin.Engine {
	r := gin.New()
	logger := slog.Default()

	var (
		trusted  []netip.Prefix
		hsts     bool
		observer middleware.HTTPObserver
	)
	if deps != nil {
		if deps.Config != nil {
			trusted = deps.Config.TrustedProxies
			hsts = deps.Config.CookieSecure
		}
		if deps.Metrics != nil {
			observer = deps.Metrics
		}
	}

	// RequestID 必须最外层；AccessLog 包住 Recovery，panic 被恢复后仍能记录 500。
	r.Use(
		middleware.RequestID(),
		middleware.AccessLog(logger, trusted, observer),
		middleware.Recovery(logger),
		middleware.SecurityHeaders(hsts),
	)

	apiGroup := r.Group("/api")
	// 请求体上限只约束 API；超出时由 middleware.BindJSON 返回 413。
	apiGroup.Use(middleware.BodyLimit(middleware.DefaultMaxBodyBytes))
	apiGroup.GET("/healthz", healthzHandler(deps))

	RegisterAuthRoutes(apiGroup, deps)
	RegisterTaskRoutes(apiGroup, deps)
	RegisterEventRoutes(apiGroup, deps)

	registerStatic(r)
	return r
}

// healthzHandler 返回服务与数据库健康状态。
func healthzHandler(deps *Deps) gin.HandlerFunc {
	return func(c *gin.Context) {
		if deps == nil || deps.Store == nil {
			c.JSON(http.StatusServiceUnavailable, gin.H{"status": "error"})
			return
		}
		if err := deps.Store.Ping(c.Request.Context()); err != nil {
			c.JSON(http.StatusServiceUnavailable, gin.H{"status": "error"})
			return
		}
		c.JSON(http.StatusOK, gin.H{"status": "ok"})
	}
}

// registerStatic 为前端构建产物做占位。
// 注意不能注册根路径的 StaticFS：gin 的 radix tree 会在已有 /api 路由后
// 插入 /*filepath 时报冲突；这里统一用 NoRoute 处理。
func registerStatic(r *gin.Engine) {
	dist := "web/dist"
	index := filepath.Join(dist, "index.html")

	if info, err := os.Stat(dist); err == nil && info.IsDir() {
		assets := filepath.Join(dist, "assets")
		if info, err := os.Stat(assets); err == nil && info.IsDir() {
			r.Static("/assets", assets)
		}
		r.NoRoute(func(c *gin.Context) {
			if isAPIPath(c.Request.URL.Path) {
				notFoundJSON(c)
				return
			}
			c.File(index)
		})
		return
	}

	r.GET("/", func(c *gin.Context) {
		c.String(http.StatusOK, "CompuPlatform")
	})
	r.NoRoute(func(c *gin.Context) {
		if isAPIPath(c.Request.URL.Path) {
			notFoundJSON(c)
			return
		}
		c.String(http.StatusNotFound, "CompuPlatform")
	})
}

// isAPIPath 判断请求是否落在 API 命名空间。
func isAPIPath(path string) bool {
	return path == "/api" || strings.HasPrefix(path, "/api/")
}

// notFoundJSON 返回统一形状的 404；未知路由不属于 DESIGN §7.4 的契约错误码。
func notFoundJSON(c *gin.Context) {
	body := gin.H{
		"code":    "NOT_FOUND",
		"message": "接口不存在",
	}
	if id := middleware.RequestIDFrom(c); id != "" {
		body["request_id"] = id
	}
	c.JSON(http.StatusNotFound, gin.H{"error": body})
}
