# 逐文件讲解提纲

这份提纲用于面试前自测：先讲两条完整链路，再按依赖顺序过包。目标是能对着代码说清"为什么这样写、坏了会怎样、哪个测试证明它"，而不是背文件列表。

文中用 `path:Symbol` 指代位置，不使用行号（rebase 后行号会漂移）。

## 1. 使用方法

- **5 分钟路径**：只讲提交、完成、通知三条链路，适合快速过项目。
- **15 分钟路径**：按依赖顺序过后端包，再讲前端数据流、部署与测试。
- 每个包准备三件事：职责一句话、2–4 个关键符号、一个失败模式或不变量的测试。
- 讲解时打开对应测试文件；测试名本身就是行为说明。

## 2. 5 分钟路径

### 2.1 提交任务

```text
web/src/features/dashboard/SubmitTaskForm.tsx:SubmitTaskForm
  → web/src/lib/tasks.ts:createTask
  → web/src/lib/api.ts:request
  → internal/api/routes_task.go:create
  → internal/service/task.go:Submit
  → internal/store/tasks.go:CreateTask
  → internal/scheduler/scheduler.go:RunOnce
  → internal/scheduler/scheduler.go:bestFit
  → internal/store/tasks.go:ApplyTransition
```

讲解点：

- API 只做 JSON 绑定和形状校验；业务校验（名称长度、GPU 上限、时长范围）在 `TaskService.Submit`。
- 提交先落 `QUEUED` + `SUBMITTED` 事件，再同步调度。调度失败只记日志，不把已成功的写入报成失败。
- `RunOnce` 在互斥锁内读队列、读空闲量、CAS 写 `RUNNING`；队头放不下就结束本轮。
- `ApplyTransition` 是唯一状态写入口：`UPDATE ... WHERE id=? AND status=?`，影响 0 行就不写事件。

### 2.2 完成/取消与释放

```text
web/src/features/dashboard/TaskRow.tsx:TaskRow
  → web/src/lib/tasks.ts:completeTask | cancelTask
  → internal/api/routes_task.go:complete | cancel
  → internal/service/task.go:userTransition
  → internal/service/task.go:decideTransition
  → internal/store/tasks.go:ApplyTransition
  → internal/service/task.go:runScheduler
  → internal/service/notify_hook.go:notifyingStore.ApplyTransition
```

讲解点：

- `decideTransition` 是状态矩阵：RUNNING 可完成，QUEUED/RUNNING 可取消；已经是 COMPLETED 再完成、已经是 CANCELED 再取消是幂等成功；COMPLETED 取消或 QUEUED 完成是 `409 INVALID_TRANSITION`。
- 并发完成同一任务时，只有一个 CAS 赢家；输家重读后按幂等返回，不会重复释放 GPU。
- 释放后立即 `RunOnce`，队列头自动补位；因此"完成一个 → 排队任务变运行"是同一次请求内完成的。
- 通知钩子只在 CAS 成功且状态真的变化时触发，避免重复通知。

### 2.3 实时更新与完成提醒

```text
internal/service/notify_hook.go:NotifyHook.onTransition
  → internal/eventhub/hub.go:Hub.Publish
  → internal/api/routes_event.go:sseHandler
  → web/src/lib/events.ts:openEventStream
  → web/src/hooks/useEventStream.ts:useEventStream
  → web/src/hooks/useRealtimeNotifications.ts:useRealtimeNotifications
  → web/src/features/dashboard/useDashboardData.ts:load
  → web/src/hooks/useCompletionAlerts.ts:useCompletionAlerts
```

讲解点：

- SSE 事件只用来"催促重拉快照"，前端不把事件当作状态真相；10 秒轮询是兜底。
- `task.updated` 按 `owner_id` 过滤，管理员收全部；`cluster.updated` 广播给所有登录用户。
- 慢消费者写满 64 个缓冲就断开，避免一个卡住的连接拖住发布方；每 20 秒注释心跳。
- 完成提醒靠快照 diff：上一次不是 COMPLETED、这一次是 COMPLETED，且这条任务没有提醒过。页面活跃时 Toast + 提示音；不可见/失焦时才用系统通知。

## 3. 15 分钟路径：后端

按依赖顺序讲，后面的包会引用前面的包。

### 3.1 `internal/domain` — 冻结契约

| 文件 | 职责 | 关键符号 |
| --- | --- | --- |
| `types.go` | 跨层共享的领域类型；字段与状态是冻结契约 | `User`、`Task`、`TaskStatus`、`TaskEvent`、`Transition`（含 `FailReason`） |
| `errors.go` | 统一业务错误，带 HTTP 状态与稳定错误码 | `Error`、`NewError`、`ErrInvalidTransition`、`ErrTaskNotFound` |

不变量的落点：所有状态变更都通过 `Transition` 描述，`From/To` 必填；`FailReason` 只在失败终态使用。

### 3.2 `internal/config` — 环境变量

| 文件 | 关键符号 | 要点 |
| --- | --- | --- |
| `config.go` | `Load`、`Config`、`SMTPConfig`、`parseNodes` | 端口/时长/bcrypt cost 校验；`GPU_NODES` 解析 `name:count`，拒绝空项、重复名与负数 |

测试：`TestLoadDefaults`、`TestLoadParsesGPUNodes`、`TestLoadRejectsInvalidNodes`、`TestLoadRejectsInvalidValues`。

### 3.3 `internal/clock` — 可注入时间

`clock.Clock` 只有 `Now()`；`FakeClock` 提供 `Advance`/`Set`。调度、执行器、会话过期、限流都用它，测试不 sleep。

### 3.4 `internal/store` — 唯一 SQL 层

| 文件 | 职责 | 关键符号 |
| --- | --- | --- |
| `store.go` | 打开 SQLite、WAL/busy_timeout/foreign_keys、按版本执行迁移、`UpsertNodes` | `DB`、`Open`、`migrate`、`UpsertNodes` |
| `tasks.go` | 任务查询、聚合、CAS 状态转移 | `CreateTask`、`ListQueued`、`FreeGPUsByNode`、`ListDueTasks`、`ListNodeUsage`、`ClusterStats`、`MaxNodeGPUs`、`ApplyTransition` |
| `users.go` | 用户与首个会话的原子创建、资料更新 | `CreateUserWithSession`、`UserByUsername`、`UserByID`、`UpdateUserProfile` |
| `sessions.go` | 会话读写，只按 token 哈希查 | `CreateSession`、`SessionByTokenHash`、`DeleteSession` |
| `migrations/0001_init.sql` | 表、约束与索引 | `tasks` 无分配计数列；`users.username` 大小写不敏感唯一 |

讲解重点：

- **不存 `allocated_gpus`**：空闲量由 `total_gpus - SUM(RUNNING.gpu_count)` 派生，完成/取消只需改状态。
- `ApplyTransition` 在事务里先 CAS 更新，影响 1 行才插入事件；这保证"状态变了但事件没写"不会发生。
- `_txlock=immediate` 与 `busy_timeout` 让写事务在 SQLite 下可控，避免并发写直接报 busy。
- `ListDueTasks` 把时间比较放在 Go 里，避免 SQLite 文本时间格式差异。

测试：`TestOpenAppliesMigrations`、`TestApplyTransitionWritesFailReason`、`TestApplyTransitionKeepsFailReasonWhenNotProvided`、`TestStoreRecoveryPersistsTasksEventsNodesSessions`、`TestUpsertNodesRejectsBelowRunning`。

### 3.5 `internal/scheduler` — FIFO + 队头预留 + Best-Fit

| 符号 | 作用 |
| --- | --- |
| `Store` | 只依赖 `ListQueued`、`FreeGPUsByNode`、`NodeTotalGPUs`、`ApplyTransition` |
| `Scheduler.RunOnce` | 持锁执行一轮；按 `(created_at,id)` 尝试；队头放不下时记录受保护队头，后队只使用总容量小于队头需求的节点 |
| `bestFit` / `bestFitBelowTotal` | 选 `free >= need` 中 free 最小的节点；并列按节点名升序；后者只在非预留节点上选择 |

讲解重点：队头放得下时仍先于后队；队头放不下时，总容量 >= 队头需求的节点保留给它，后队只能使用永远放不下队头的节点（如 2 卡节点借给 4 卡队头）。这样避免队头阻塞，又不会延迟队头；代价是预留节点可能暂时空转。CAS 失败（任务刚被取消）跳过且不扣空闲量。`created_at` 在库里按秒存储，因此同一秒内提交的任务按 `id` 并列排序；正常人工提交间隔通常大于 1 秒。

测试：`TestRunOnceBestFitScenario`、`TestBestFitPicksSmallestSufficientNode`、`TestBestFitTieBreaksByName`、`TestHeadReservationAllowsBackfillOnNonReservedNode`、`TestHeadReservationKeepsCapableNodeFree`、`TestHeadReservationRejectsTaskTooLargeForNonReservedNode`、`TestNoCrossNodeSplit`、`TestRunOnceProcessesInCreatedAtThenIDOrder`、`TestRunOnceSkipsWhenCASFails`。

### 3.6 `internal/executor` — 到期任务

| 符号 | 作用 |
| --- | --- |
| `CompleteFunc` | 由服务层注入，实际完成走 `TaskService.CompleteSystem` |
| `Executor.Tick` | 查询 `ListDueTasks`，逐个调用 `CompleteFunc`；单任务失败不影响其他任务 |
| `Executor.Run` | 启动先 Tick 一次（补完成停机期间到期的任务），之后每秒 Tick |

执行器不直接写库：状态机、权限、通知仍在 service，执行器只负责"到点了"这个触发。

测试：`TestTickCompletesOnlyDueTasks`、`TestTickWaitsUntilDue`、`TestRunCompletesOverdueOnStart`、`TestRestartCompletesDueOnFirstTick`、`TestTickContinuesAfterOneTaskFails`。

### 3.7 `internal/service` — 业务规则

| 文件 | 关键符号 | 要点 |
| --- | --- | --- |
| `task.go` | `TaskService`、`Submit`、`Complete`、`Cancel`、`CompleteSystem`、`FailSystem`、`Get`、`List`、`Nodes`、`Cluster`、`userTransition`、`decideTransition`、`runScheduler` | 状态机、权限、校验、调度触发；越权统一 404 |
| `auth.go` | `AuthService.Register`、`Login`、`Logout`、`Authenticate`、`UpdateProfile`、`newSession`、`hashAuthToken`、`authResolveRole` | bcrypt、32 字节 token、只存哈希、邀请码常数时间比较、登录时序防护 |
| `notify_hook.go` | `NotifyHook`、`WithNotifications`、`notifyingStore.ApplyTransition`、`onTransition` | 用装饰器在 CAS 成功后发 SSE/通知，不改状态机代码 |

讲解重点：

- `userTransition` 最多重试 3 次：CAS 失败说明状态被并发改写，重读后重新判定。
- `CompleteSystem`/`FailSystem` 只处理 RUNNING；任务不存在或已是终态视为幂等成功。
- `runScheduler` 失败只记日志：业务写入已经成功，不能让客户端重试造成重复任务。
- `canAccessTask` 把"不是自己的"映射成 404，避免暴露任务存在性。
- 通知使用 `context.WithoutCancel` + 超时，客户端断开不影响已提交状态的通知。

测试：`TestRequirementScenario_1..6`、`TestTaskStateTransitionMatrix`、`TestIdempotentTransitionMatrix`、`TestConcurrentSubmitNoOversubscribe`、`TestConcurrentCompleteSingleTransition`、`TestConcurrentCancelSingleTransition`、`TestRecoveryServiceRestart`、`TestAuthLoginTimingParity`、`TestSessionTokenStoredHashed`、`TestNotifyHookCompleteExactlyOnceAndCancelSilent`、`TestFailSystemWritesReasonAndReschedules`。

### 3.8 `internal/middleware` — 横切关注点

| 符号 | 作用 |
| --- | --- |
| `RequireAuth`、`CurrentUser`、`RequireAdmin` | 读 `cp_session`，解析用户注入 gin.Context |
| `CSRFGuard` | 非 GET 请求要求 JSON + 同源 Origin（或 `PUBLIC_ORIGIN`）；无 Origin 的 curl 放行 |
| `SetSessionCookie`、`ClearSessionCookie` | `HttpOnly`、`SameSite=Lax`、`Path=/`、可选 `Secure` |
| `RateLimiter`、`RateLimit` | 进程内 per-IP 令牌桶；超限 429 + `Retry-After` |
| `WriteError` | 把 `domain.Error` 映射成统一错误体；未知错误兜底 500 |

测试：`TestAuthCSRFRejectsCrossSiteOrigin`、`TestAuthCSRFRejectsNonJSON`、`TestAuthCSRFAllowsConfiguredPublicOrigin`、`TestRateLimitLogin`、`TestRateLimitLoginRefill`、`TestRateLimitRegister`、`TestRequireAdminForbidsUser`。

### 3.9 `internal/api` — HTTP 边界

| 文件 | 关键符号 | 要点 |
| --- | --- | --- |
| `router.go` | `NewRouter`、`Deps`、`healthzHandler`、`registerStatic` | 路由组、healthz、SPA 静态托管；未知 API 返回 JSON 404 |
| `routes_auth.go` | `RegisterAuthRoutes`、`authHandler` | 注册/登录/登出/me；CSRF 在限流之前 |
| `routes_task.go` | `RegisterTaskRoutes`、`taskHandler`、`toTaskResponse` | 任务/节点/集群；DTO 与权限过滤在这里体现 |
| `routes_event.go` | `RegisterEventRoutes`、`sseHandler`、`encodeSSEEvent` | SSE 头、订阅、心跳、写超时 |
| `deps.go` | `Deps` | 配置、Store、Clock、TaskService、Hub、Notifier 的注入点 |

讲解重点：api 不写业务规则；`TaskService` 由 `cmd/server` 构造并复用，保证调度器互斥锁唯一。

测试：`TestTaskAPIScenario`、`TestTaskAPIIsolationAndAdmin`、`TestTaskAPINodeVisibility`、`TestTaskAPIValidationAndErrors`、`TestEventsFiltersByOwnerAndRole`、`TestEventsReceivesTaskCompletion`、`TestUnknownAPIRouteIsJSON404`。

### 3.10 `internal/eventhub` — SSE 事件总线

`Hub.Subscribe` 在返回前写入订阅表，避免漏掉随后发布的事件；`Publish` 持锁非阻塞投递，缓冲满直接断开慢消费者；`Subscriber.wants` 决定可见性：广播、管理员、或 owner 匹配。

测试：`TestHubFiltersTaskEventsByOwner`、`TestHubBroadcastsClusterEventsToAll`、`TestHubDropsSlowConsumer`、`TestHubZeroEventIsNotBroadcast`、`TestHubCloseAll`、`TestHubConcurrentPublishSubscribeClose`。

### 3.11 `internal/notifier` — 完成通知与邮件

`CompositeNotifier.TaskCompleted` 先发 `task.updated`，再在用户开启邮件且有邮箱时异步发送；邮件失败只记日志。`CompletionMessage` 对任务名做 CR/LF 清洗，防邮件头注入；有 `FailReason` 时生成失败主题。

测试：`TestCompositeNotifierPublishesOnceAndEmails`、`TestCompositeNotifierSkipsEmailWhenDisabled`、`TestCompositeNotifierLogsEmailFailure`、`TestSMTPLogMailerContent`、`TestSMTPMailerSkipsWhenUnconfigured`、`TestCompletionMessageSanitizesHeader`、`TestCompletionMessageForFailedTask`。

### 3.12 `cmd/server` — 装配与启动恢复

`run` 加载配置、打开库、`UpsertNodes`、构造 hub/notifier、`newTaskRuntimeWithNotifier`、启动 HTTP 服务并处理优雅关闭。

`newTaskRuntimeWithNotifier` 的顺序很关键：

1. 用 `WithNotifications` 装饰 Store，让 HTTP 与执行器的写都经过通知钩子；
2. 构造唯一一个 scheduler 和 `TaskService`，HTTP 路由与执行器共享；
3. 启动时先 `RunOnce`，把停机期间积压的 QUEUED 任务调度出去；
4. 再启动 executor，首轮 Tick 补完成停机期间到期的 RUNNING 任务。

测试：`TestTaskRuntimeSchedulesQueuedAndCompletesDueOnStart`。

### 3.13 `internal/testutil`

`NewTestStore` 创建临时库，`NewTestRouter` 启动 httptest 服务并带 cookie jar，断言辅助是 `RequireEqual`/`RequireNoError`/`RequireTrue`。

注意：`LoginAs` 仍是 T0 留下的占位函数，实际测试都走真实 HTTP 注册/登录；它不影响生产代码，但如果继续扩展测试基建应删除或实现。

## 4. 15 分钟路径：前端

### 4.1 启动与认证

| 文件 | 关键符号 | 要点 |
| --- | --- | --- |
| `web/src/main.tsx` | `main` | 挂载 React 根节点 |
| `web/src/App.tsx` | `App` | `initializing` 时显示 splash；有用户显示 `AppShell`，否则显示登录/注册 |
| `web/src/features/auth/AuthProvider.tsx` | `AuthProvider`、`useAuth` | 启动 `GET /api/auth/me` 探测会话；全局 401 处理器回登录页并提示 |
| `web/src/features/auth/AuthScreen.tsx`、`LoginForm.tsx`、`RegisterForm.tsx` | 表单与前端校验 | 错误就近显示；提交期间禁用，避免双击 |
| `web/src/features/app/AppShell.tsx`、`TopBar.tsx` | 应用壳 | 用户名、角色徽章、通知设置、登出 |

### 4.2 仪表盘

| 文件 | 关键符号 | 要点 |
| --- | --- | --- |
| `Dashboard.tsx` | `Dashboard` | 组合 KPI、节点、提交表单、任务表、详情抽屉；挂载实时通知 |
| `useDashboardData.ts` | `useDashboardData` | 并行拉 tasks/nodes/cluster；单 AbortController + runId 防旧响应覆盖；10 秒轮询 |
| `KpiCards.tsx`、`NodeCards.tsx`、`ProgressBar.tsx` | 汇总与节点卡片 | 普通用户不显示任务名；管理员显示 `running_tasks` chips |
| `SubmitTaskForm.tsx` | `SubmitTaskForm` | GPU 上限来自节点最大容量；提交成功后刷新 |
| `TaskTable.tsx`、`TaskRow.tsx` | 表格与操作 | 状态筛选、时间排序、完成/取消按钮、进度条 |
| `TaskDetailDrawer.tsx`、`useTaskDetail.ts` | 详情抽屉 | Esc/遮罩关闭、焦点陷阱、事件时间线 |
| `useNowTick.ts` | `useNowTick` | RUNNING 任务每秒本地刷新时长，不请求后端 |

### 4.3 实时与通知（T7）

| 文件 | 关键符号 | 要点 |
| --- | --- | --- |
| `web/src/lib/events.ts` | `openEventStream`、`parseTaskUpdated`、`parseClusterUpdated` | EventSource 生命周期、事件校验 |
| `web/src/hooks/useEventStream.ts` | `useEventStream` | 连接、重连、断线探测认证失效 |
| `web/src/hooks/useRealtimeNotifications.ts` | `useRealtimeNotifications` | 事件合并 debounce 250ms、最多每秒刷新一次；重连也刷新 |
| `web/src/hooks/useCompletionAlerts.ts` | `useCompletionAlerts` | 快照 diff；活跃页面 Toast + 声音；不可见/失焦时系统通知；每条任务只提醒一次 |
| `web/src/hooks/useNotificationSettings.ts` | `useNotificationSettings` | `useSyncExternalStore` 包装 localStorage 偏好与权限 |
| `web/src/features/notifications/NotificationSettings.tsx` | 顶栏通知面板 | 提示音与系统通知开关；权限请求保留在用户手势内 |
| `web/src/features/notifications/settingsStore.ts`、`storage.ts`、`sound.ts`、`browserNotification.ts` | 偏好、存储、WebAudio、Notification 适配 | 不支持或被拒时静默降级 |

### 4.4 公共层

`web/src/lib/api.ts` 的 `request` 统一解析错误体、触发全局 401；`lib/tasks.ts` 放任务 API 与展示辅助；`lib/validation.ts` 是注册表单的前端校验；`components/` 是 Button/Input/Badge/Toast；`styles/` 是设计 token、全局样式与页面样式。

## 5. 部署、脚本与文档

| 位置 | 要点 |
| --- | --- |
| `deploy/Dockerfile` | 三阶段：pnpm 构建前端 → Go 静态编译 → Alpine 非 root 运行（uid 10001），只复制二进制与 `web/dist` |
| `deploy/docker-compose.yml` | 单服务、命名卷 `compu-data`、healthcheck、`no-new-privileges`、默认只监听 127.0.0.1 |
| `deploy/smoke-test.sh` | 独立 Compose 项目与端口，校验 healthz、SPA、非 root、无 `.env`、`/data` 可写 |
| `scripts/loadtest.sh` | 注册一次，200 并发提交，统计状态码与集群汇总 |
| `.github/workflows/ci.yml` | 后端 build/vet/race test；前端 pnpm install/build，带缓存 |
| `Makefile` | `build`、`run`、`test`、`test-race`、`web-build`、`check` |
| `docs/kubernetes.md` | 任务到 Job、GPU 声明、Pending 排查、informer 回写、与 kube-scheduler 分工、迁移路径 |

## 6. 每个包必须能回答的问题

| 问题 | 应该指到的位置 |
| --- | --- |
| 两个请求同时提交会不会超卖？ | `scheduler.RunOnce` 的 Mutex + `store.ApplyTransition` 的 CAS |
| 重复点完成，GPU 会释放两次吗？ | `service.userTransition` + CAS + 由 RUNNING 聚合派生占用 |
| 为什么不用计数器/Redis/goroutine 调度？ | `docs/ai-usage.md` 的 1–3 个案例 |
| 服务重启后三种状态怎么处理？ | `cmd/server.newTaskRuntimeWithNotifier`、executor 首轮 Tick、sessions 表 |
| 为什么越权返回 404？ | `service.canAccessTask`、`service.Get` |
| Session 为什么存哈希、Cookie 怎么设？ | `service.newSession`、`middleware.SetSessionCookie` |
| CSRF 怎么防？为什么不用双 token？ | `middleware.CSRFGuard` |
| SSE 会不会把别人的任务推给我？ | `eventhub.Subscriber.wants` |
| SSE 丢事件怎么办？ | `useDashboardData` 的 10 秒轮询 + 重连刷新 |
| 通知为什么不会重复？ | `notify_hook.notifyingStore.ApplyTransition` + `useCompletionAlerts` 的快照 diff |
| 加"每用户 GPU 配额"改哪里？ | `service.Submit` 校验 + `store` 聚合查询 + 策略层；不需要改状态机 |

## 7. 保持提纲准确

- 只写符号，不写行号；改代码后重新跑 `grep '^func Test'` 核对测试名。
- 每个包至少保留一个"失败模式"和一个测试；没有测试的行为不要写进提纲。
- 讲解前跑一次 `make check` 与 `go test -race ./...`，确认提纲里的结论仍然成立。
- 文档中的相对路径必须真实存在；链接检查见 README 的验证命令。
