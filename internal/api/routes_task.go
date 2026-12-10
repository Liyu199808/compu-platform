package api

import (
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/Liyu199808/compu-platform/internal/clock"
	"github.com/Liyu199808/compu-platform/internal/config"
	"github.com/Liyu199808/compu-platform/internal/domain"
	"github.com/Liyu199808/compu-platform/internal/middleware"
	"github.com/Liyu199808/compu-platform/internal/scheduler"
	"github.com/Liyu199808/compu-platform/internal/service"

	"github.com/gin-gonic/gin"
)

// RegisterTaskRoutes 注册任务、节点与集群路由。
// T4 只填充本文件，不修改 router.go / deps.go；scheduler 与 task service 在此构造。
func RegisterTaskRoutes(rg *gin.RouterGroup, deps *Deps) {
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

	authSvc := service.NewAuthService(deps.Store, cfg, clk)
	svc := deps.TaskService
	if svc == nil {
		// 未注入时保持旧行为，便于既有测试与独立路由构造。
		// T6：若配置了通知依赖，先装饰 Store，再构造 scheduler/service，
		// 让调度产生的 RUNNING 转移也发布 SSE 事件。
		var taskStore service.NotificationStore = deps.Store
		if deps.Events != nil || deps.Notifier != nil {
			hook := service.NewNotifyHook(deps.Store, deps.Events, deps.Notifier)
			taskStore = service.WithNotifications(deps.Store, hook)
		}
		sched := scheduler.New(taskStore, clk)
		svc = service.NewTaskService(taskStore, sched, clk)
	}

	handler := &taskHandler{svc: svc}
	requireAuth := middleware.RequireAuth(authSvc)
	csrf := middleware.CSRFGuard(cfg.PublicOrigin)

	rg.POST("/tasks", requireAuth, csrf, handler.create)
	rg.GET("/tasks", requireAuth, handler.list)
	rg.GET("/tasks/history", requireAuth, handler.history)
	rg.GET("/tasks/summary", requireAuth, handler.summary)
	rg.GET("/tasks/:id", requireAuth, handler.get)
	rg.POST("/tasks/:id/complete", requireAuth, csrf, handler.complete)
	rg.POST("/tasks/:id/cancel", requireAuth, csrf, handler.cancel)
	rg.GET("/nodes", requireAuth, handler.nodes)
	rg.GET("/cluster", requireAuth, handler.cluster)
}

type taskHandler struct {
	svc *service.TaskService
}

type createTaskRequest struct {
	Name        string `json:"name"`
	GPUCount    int    `json:"gpu_count"`
	DurationSec *int   `json:"duration_sec"`
}

type taskEventResponse struct {
	ID            int64   `json:"id"`
	ActorID       *string `json:"actor_id"`
	ActorUsername *string `json:"actor_username,omitempty"`
	Type          string  `json:"type"`
	Detail        string  `json:"detail"`
	CreatedAt     string  `json:"created_at"`
}

type taskResponse struct {
	ID            string              `json:"id"`
	OwnerID       string              `json:"owner_id"`
	OwnerUsername string              `json:"owner_username,omitempty"`
	Name          string              `json:"name"`
	GPUCount      int                 `json:"gpu_count"`
	Status        domain.TaskStatus   `json:"status"`
	NodeName      *string             `json:"node_name"`
	DurationSec   *int                `json:"duration_sec"`
	CreatedAt     string              `json:"created_at"`
	StartedAt     *string             `json:"started_at"`
	FinishedAt    *string             `json:"finished_at"`
	FailReason    *string             `json:"fail_reason"`
	Events        []taskEventResponse `json:"events,omitempty"`

	QueuePosition      *int     `json:"queue_position,omitempty"`
	QueueReason        *string  `json:"queue_reason,omitempty"`
	QueueReservedNodes []string `json:"queue_reserved_nodes,omitempty"`
	QueueShortfall     *int     `json:"queue_shortfall,omitempty"`
}

type tasksResponse struct {
	Tasks []taskResponse `json:"tasks"`
}

type tasksPageResponse struct {
	Tasks  []taskResponse `json:"tasks"`
	Total  int            `json:"total"`
	Limit  int            `json:"limit"`
	Offset int            `json:"offset"`
}

type taskSummaryResponse struct {
	Queued    int `json:"queued"`
	Running   int `json:"running"`
	Completed int `json:"completed"`
	Canceled  int `json:"canceled"`
	Total     int `json:"total"`
}

type nodeResponse struct {
	Name           string    `json:"name"`
	TotalGPUs      int       `json:"total_gpus"`
	UsedGPUs       int       `json:"used_gpus"`
	FreeGPUs       int       `json:"free_gpus"`
	RunningTaskCnt int       `json:"running_task_cnt"`
	RunningTasks   *[]string `json:"running_tasks,omitempty"`
}

type nodesResponse struct {
	Nodes []nodeResponse `json:"nodes"`
}

type clusterResponse struct {
	TotalGPUs int `json:"total_gpus"`
	UsedGPUs  int `json:"used_gpus"`
	FreeGPUs  int `json:"free_gpus"`
	Queued    int `json:"queued"`
	Running   int `json:"running"`
}

// idempotencyKeyPattern 限制客户端提交的幂等键：1–64 位 URL 安全字符。
var idempotencyKeyPattern = regexp.MustCompile(`^[A-Za-z0-9._~-]{1,64}$`)

// create 处理 POST /api/tasks。
func (h *taskHandler) create(c *gin.Context) {
	user, ok := currentUserOrWrite(c)
	if !ok {
		return
	}

	var req createTaskRequest
	if !middleware.BindJSON(c, &req) {
		return
	}

	key := strings.TrimSpace(c.GetHeader("Idempotency-Key"))
	if key != "" && !idempotencyKeyPattern.MatchString(key) {
		middleware.WriteError(c, domain.ErrInvalidIdempotencyKey)
		return
	}

	view, replayed, err := h.svc.SubmitWithIdempotency(c.Request.Context(), user, service.SubmitInput{
		Name:        req.Name,
		GPUCount:    req.GPUCount,
		DurationSec: req.DurationSec,
	}, key)
	if err != nil {
		middleware.WriteError(c, err)
		return
	}
	if replayed {
		c.Header("Idempotent-Replay", "true")
		c.JSON(http.StatusOK, toTaskResponse(view, false))
		return
	}
	c.JSON(http.StatusCreated, toTaskResponse(view, false))
}

// list 处理 GET /api/tasks，返回 active + 最近终态的快照。
func (h *taskHandler) list(c *gin.Context) {
	user, ok := currentUserOrWrite(c)
	if !ok {
		return
	}

	views, err := h.svc.Snapshot(c.Request.Context(), user, c.Query("scope"))
	if err != nil {
		middleware.WriteError(c, err)
		return
	}

	resp := tasksResponse{Tasks: make([]taskResponse, 0, len(views))}
	for i := range views {
		resp.Tasks = append(resp.Tasks, toTaskResponse(&views[i], false))
	}
	c.JSON(http.StatusOK, resp)
}

// history 处理 GET /api/tasks/history。
func (h *taskHandler) history(c *gin.Context) {
	user, ok := currentUserOrWrite(c)
	if !ok {
		return
	}

	limit, err := intQuery(c, "limit", 0)
	if err != nil {
		middleware.WriteError(c, err)
		return
	}
	offset, err := intQuery(c, "offset", 0)
	if err != nil {
		middleware.WriteError(c, err)
		return
	}

	page, err := h.svc.History(c.Request.Context(), user, service.HistoryQuery{
		Filter: c.DefaultQuery("status", "ALL"),
		Scope:  c.Query("scope"),
		Search: c.Query("q"),
		Limit:  limit,
		Offset: offset,
		Sort:   c.Query("sort"),
		Order:  c.Query("order"),
	})
	if err != nil {
		middleware.WriteError(c, err)
		return
	}

	resp := tasksPageResponse{
		Tasks:  make([]taskResponse, 0, len(page.Tasks)),
		Total:  page.Total,
		Limit:  page.Limit,
		Offset: page.Offset,
	}
	for i := range page.Tasks {
		resp.Tasks = append(resp.Tasks, toTaskResponse(&page.Tasks[i], false))
	}
	c.JSON(http.StatusOK, resp)
}

// summary 处理 GET /api/tasks/summary。
func (h *taskHandler) summary(c *gin.Context) {
	user, ok := currentUserOrWrite(c)
	if !ok {
		return
	}

	counts, err := h.svc.Summary(c.Request.Context(), user, c.Query("scope"))
	if err != nil {
		middleware.WriteError(c, err)
		return
	}
	c.JSON(http.StatusOK, taskSummaryResponse{
		Queued:    counts.Queued,
		Running:   counts.Running,
		Completed: counts.Completed,
		Canceled:  counts.Canceled,
		Total:     counts.Total,
	})
}

func intQuery(c *gin.Context, key string, fallback int) (int, error) {
	raw := strings.TrimSpace(c.Query(key))
	if raw == "" {
		return fallback, nil
	}
	value, err := strconv.Atoi(raw)
	if err != nil {
		return 0, domain.ErrInvalidQuery
	}
	return value, nil
}

// get 处理 GET /api/tasks/:id。
func (h *taskHandler) get(c *gin.Context) {
	user, ok := currentUserOrWrite(c)
	if !ok {
		return
	}

	view, err := h.svc.Get(c.Request.Context(), user, c.Param("id"))
	if err != nil {
		middleware.WriteError(c, err)
		return
	}
	c.JSON(http.StatusOK, toTaskResponse(view, true))
}

// complete 处理 POST /api/tasks/:id/complete。
func (h *taskHandler) complete(c *gin.Context) {
	user, ok := currentUserOrWrite(c)
	if !ok {
		return
	}

	view, err := h.svc.Complete(c.Request.Context(), user, c.Param("id"))
	if err != nil {
		middleware.WriteError(c, err)
		return
	}
	c.JSON(http.StatusOK, toTaskResponse(view, false))
}

// cancel 处理 POST /api/tasks/:id/cancel。
func (h *taskHandler) cancel(c *gin.Context) {
	user, ok := currentUserOrWrite(c)
	if !ok {
		return
	}

	view, err := h.svc.Cancel(c.Request.Context(), user, c.Param("id"))
	if err != nil {
		middleware.WriteError(c, err)
		return
	}
	c.JSON(http.StatusOK, toTaskResponse(view, false))
}

// nodes 处理 GET /api/nodes。
func (h *taskHandler) nodes(c *gin.Context) {
	user, ok := currentUserOrWrite(c)
	if !ok {
		return
	}

	views, err := h.svc.Nodes(c.Request.Context(), user)
	if err != nil {
		middleware.WriteError(c, err)
		return
	}

	resp := nodesResponse{Nodes: make([]nodeResponse, 0, len(views))}
	for _, view := range views {
		item := nodeResponse{
			Name:           view.Name,
			TotalGPUs:      view.TotalGPUs,
			UsedGPUs:       view.UsedGPUs,
			FreeGPUs:       view.FreeGPUs,
			RunningTaskCnt: view.RunningTaskCnt,
		}
		if view.RunningTasksVisible {
			names := view.RunningTasks
			if names == nil {
				names = []string{}
			}
			item.RunningTasks = &names
		}
		resp.Nodes = append(resp.Nodes, item)
	}
	c.JSON(http.StatusOK, resp)
}

// cluster 处理 GET /api/cluster。
func (h *taskHandler) cluster(c *gin.Context) {
	view, err := h.svc.Cluster(c.Request.Context())
	if err != nil {
		middleware.WriteError(c, err)
		return
	}
	c.JSON(http.StatusOK, clusterResponse{
		TotalGPUs: view.TotalGPUs,
		UsedGPUs:  view.UsedGPUs,
		FreeGPUs:  view.FreeGPUs,
		Queued:    view.Queued,
		Running:   view.Running,
	})
}

func currentUserOrWrite(c *gin.Context) (*domain.User, bool) {
	user, ok := middleware.CurrentUser(c)
	if !ok || user == nil {
		middleware.WriteError(c, domain.ErrUnauthorized)
		return nil, false
	}
	return user, true
}

func toTaskResponse(view *service.TaskView, includeEvents bool) taskResponse {
	resp := taskResponse{
		ID:            view.Task.ID,
		OwnerID:       view.Task.OwnerID,
		OwnerUsername: view.OwnerUsername,
		Name:          view.Task.Name,
		GPUCount:      view.Task.GPUCount,
		Status:        view.Task.Status,
		NodeName:      view.Task.NodeName,
		DurationSec:   view.Task.DurationSec,
		CreatedAt:     formatAPITime(view.Task.CreatedAt),
		StartedAt:     formatAPITimePtr(view.Task.StartedAt),
		FinishedAt:    formatAPITimePtr(view.Task.FinishedAt),
		FailReason:    view.Task.FailReason,
	}
	if view.Queue != nil {
		position := view.Queue.Position
		shortfall := view.Queue.Shortfall
		resp.QueuePosition = &position
		resp.QueueShortfall = &shortfall
		if view.Queue.Reason != "" {
			reason := view.Queue.Reason
			resp.QueueReason = &reason
		}
		if len(view.Queue.ReservedNodes) > 0 {
			resp.QueueReservedNodes = view.Queue.ReservedNodes
		}
	}
	if includeEvents {
		events := make([]taskEventResponse, 0, len(view.Events))
		for _, item := range view.Events {
			events = append(events, taskEventResponse{
				ID:            item.Event.ID,
				ActorID:       item.Event.ActorID,
				ActorUsername: item.ActorUsername,
				Type:          item.Event.Type,
				Detail:        item.Event.Detail,
				CreatedAt:     formatAPITime(item.Event.CreatedAt),
			})
		}
		resp.Events = events
	}
	return resp
}

func formatAPITime(value time.Time) string {
	return value.UTC().Truncate(time.Second).Format(time.RFC3339)
}

func formatAPITimePtr(value *time.Time) *string {
	if value == nil {
		return nil
	}
	formatted := formatAPITime(*value)
	return &formatted
}
