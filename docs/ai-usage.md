# AI 使用说明

本项目使用 Claude Code 辅助需求拆解、方案对比、代码、测试与文档。本文记录 AI 在哪些环节发挥作用、哪些建议被否决，以及每条实现如何被验证。

## 1. 工具与边界

- **工具**：Claude Code（命令行 Agent），配合人工评审与本地运行验证。
- **工作方式**：先冻结设计（`docs/DESIGN.md`），再按任务卡（`docs/TASKS.md`）拆成有文件所有权边界的任务；AI 在每个任务内产出代码、测试和文档，人工检查接口、行为与测试结果。
- **代码约定**：标识符英文，注释与文档中文；提交署名遵循 `docs/DESIGN.md` §11。
- **不被接受的产出**：没有测试或设计依据的行为改动；绕过冻结契约的接口修改；用"AI 说可以"代替验证的结论。

## 2. 协助范围

| 环节 | AI 的作用 | 人工把关 |
| --- | --- | --- |
| 架构与方案对比 | 列出候选方案、失败模式与取舍 | 选择并冻结，写入 `docs/DESIGN.md` |
| 后端代码 | Gin 路由、状态机、调度器、执行器、存储、SSE、通知 | 逐文件讲解、review 契约与并发路径 |
| 前端代码 | React 组件、数据流、SSE 接入、通知设置 | 手工验收、可访问性与交互检查 |
| 测试 | 场景、并发、幂等、恢复、认证、SSE、通知 | 跑全量测试与 `-race`，检查断言是否真的覆盖行为 |
| 文档 | 设计文档、K8s 设计、README、讲解提纲、验收清单 | 对照代码核对事实，删除无法验证的陈述 |

## 3. 七个被否决或修正的 AI 方案

### 3.1 用 `nodes.allocated_gpus` 计数器记录占用

**AI 建议**：在 `nodes` 表加 `allocated_gpus`，调度时加、完成/取消时减，查询空闲量直接读这一列。

**否决理由**：占用是一个**派生量**，但计数器把它变成了需要人工维护的状态。完成、取消、重复完成、重复取消、进程在转移中途崩溃，任何一条路径漏减都会泄漏；重复减则会变成负数。更糟的是，计数器和真实 RUNNING 任务可能长期不一致，排障时无法判断哪个是真相。

**实际做法**：不存计数器。空闲量由 RUNNING 任务实时聚合：

```sql
SELECT n.name, n.total_gpus - COALESCE(SUM(t.gpu_count), 0)
FROM nodes n
LEFT JOIN tasks t ON t.node_name = n.name AND t.status = 'RUNNING'
GROUP BY n.name, n.total_gpus;
```

完成/取消只需要把状态从 `RUNNING` 改成终态，聚合一变，GPU 自然释放，不存在"减两次"或"忘记减"。

**代码证据**：`internal/store/tasks.go` 的 `FreeGPUsByNode`、`ListNodeUsage`、`ClusterStats`；`internal/store/migrations/0001_init.sql` 中没有分配计数字段。

**测试证据**：`TestConcurrentSubmitNoOversubscribe`、`TestIdempotentTransitionMatrix`、`TestRequirementScenario_5`、`TestStoreRecoveryPersistsTasksEventsNodesSessions`。

**代价**：每轮调度多一次聚合查询。当前集群规模下可以忽略；真实大规模场景可加物化视图或定期对账，但不能把派生量当唯一真相。

### 3.2 Redis + 分布式锁

**AI 建议**：用 Redis 保存调度锁和资源占用，避免多进程同时调度导致超卖。

**否决理由**：当前需求与部署形态都是单进程（Docker Compose 单容器）。引入 Redis 会增加一个必须运维的组件，并在网络分区、锁过期、续租失败时引入新的故障模式；它解决的是当前不存在的问题。

**实际做法**：进程内 `sync.Mutex` 保证同一时刻只有一轮 `RunOnce` 在决策；数据库 `ApplyTransition` 再用 `UPDATE ... WHERE id=? AND status=?` 做 CAS，防止并发完成/取消重复释放。多副本方案只在 `docs/DESIGN.md` §6.3 中设计，不实现。

**代码证据**：`internal/scheduler/scheduler.go` 的 `Scheduler.mu`、`RunOnce`；`internal/store/tasks.go` 的 `ApplyTransition`。

**测试证据**：`TestConcurrentSubmitNoOversubscribe`、`TestConcurrentCompleteSingleTransition`、`TestConcurrentCancelSingleTransition`，以及 `go test -race ./...`。

**边界**：多副本同时调度会各自读到相同空闲量，需要把调度串行化到数据库或引入外部协调者；当前明确不做。

### 3.3 调度器用独立 goroutine + channel

**AI 建议**：提交任务后把任务 ID 丢进 channel，由后台 goroutine 异步调度，HTTP 响应更快。

**否决理由**：异步之后，"提交成功"与"任务是否已调度"出现时序差，API 返回的任务状态不稳定；测试要么等待轮询、要么注入同步点，容易变成偶发失败。对这样的小规模集群，提交延迟不是瓶颈。

**实际做法**：业务写入提交后同步调用 `RunOnce()`。调度器内部用 Mutex 串行化，HTTP 请求、执行器、完成/取消都走同一条路径。调度失败只记日志，不让已经成功的业务写入被误报为失败。

**代码证据**：`internal/service/task.go` 的 `Submit`、`userTransition`、`runScheduler`；`internal/scheduler/scheduler.go` 的 `RunOnce`。

**测试证据**：`TestRequirementScenario_1` 至 `TestRequirementScenario_6`、`TestTaskAPIScenario`、`TestRunOnceBestFitScenario`。

**代价**：提交请求包含一轮调度。当前数据量下耗时可以忽略，换来的是确定的状态与稳定的测试。

### 3.4 JWT 存 localStorage

**AI 建议**：登录后签发 JWT，前端存在 `localStorage`，每个请求带 `Authorization` 头。

**否决理由**：`localStorage` 对 XSS 完全可读，一次脚本注入就能带走长期凭证；JWT 无状态，服务端无法在登出或封禁时立即失效。这两点都与"服务端 session 可强制下线"的目标冲突。

**实际做法**：登录生成 32 字节随机 token，只把 SHA-256 哈希写入 `sessions` 表；原始 token 通过 `cp_session` Cookie 下发，属性为 `HttpOnly`、`SameSite=Lax`、`Path=/`，HTTPS 下再加 `Secure`。登出删除服务端会话，请求校验时只查哈希。

**代码证据**：`internal/service/auth.go` 的 `newSession`、`hashAuthToken`、`Authenticate`；`internal/middleware/cookie.go` 的 `SetSessionCookie`；`internal/middleware/auth.go` 的 `RequireAuth`；`internal/store/sessions.go`。

**测试证据**：`TestSessionTokenStoredHashed`、`TestAuthCookieAttributes`、`TestAuthCookieSecureAttribute`、`TestAuthLogoutClearsCookie`、`TestSessionExpiryAbsolute`、`TestSessionExpiryHTTP`。

**边界**：会话是绝对有效期（默认 7 天），没有滑动续期；跨域部署需要配置 `PUBLIC_ORIGIN`，并开启 `COOKIE_SECURE`。

### 3.5 做 Web Push

**AI 建议**：用 Service Worker + VAPID 做 Web Push，页面关闭也能收到完成通知。

**否决理由**：需要 HTTPS、Service Worker 生命周期、VAPID 密钥管理与订阅存储；投入大，而且浏览器和操作系统仍可能延迟、合并或丢弃通知，"页面关闭也能送达"本来就不是可靠保证。当前需求只要求完成通知， degrade gracefully 比堆协议更合适。

**实际做法**：前端对快照做 diff，只在任务从非 `COMPLETED` 变为 `COMPLETED` 时提醒一次：

- 页面可见且窗口聚焦：Toast + 提示音；
- 页面不可见或窗口失焦且用户开启系统通知：浏览器 Notification；
- 可选：服务端通过 SMTP 发邮件。

没有 Service Worker，也没有 Web Push 代码。

**代码证据**：`web/src/hooks/useCompletionAlerts.ts`、`web/src/features/notifications/browserNotification.ts`、`web/src/features/notifications/sound.ts`、`web/src/features/notifications/NotificationSettings.tsx`；`internal/notifier/notifier.go`、`internal/notifier/smtp.go`。

**测试证据**：`TestNotifyHookCompleteExactlyOnceAndCancelSilent`、`TestCompositeNotifierPublishesOnceAndEmails`、`TestCompletionMessageSanitizesHeader`、`TestCompletionMessageForFailedTask`。

**边界**：页面关闭时不保证收到提醒；邮件最多一次、失败不重试；用户在顶栏“账户”里设置邮箱与开关，管理员可只读查看所有人邮箱；邮件只发给任务 owner。

### 3.6 严格 FIFO 调度（队头放不下就整轮停止）

**AI 建议**：严格 FIFO——只允许队头任务被调度；队头放不下时，后面即使有能放下的小任务也不分配，等队头先跑。

**否决理由**：严格 FIFO 会出现**队头阻塞**。以默认集群 `node-a:4`、`node-b:2` 为例：队头是 4 卡任务，`node-a` 只剩 2 卡、`node-b` 空闲 2 卡；队头放不下，后面一个 2 卡任务本来可以在 `node-b` 运行，却被迫一起等待。GPU 空转、吞吐下降，小任务被大任务长期挡住。反过来，如果允许后队无条件回填，又会让队头大任务被源源不断的小任务插队而饿死。

**实际做法**：FIFO + **队头预留** + **Best-Fit**：

1. 仍按 `(created_at, id)` 的 FIFO 顺序尝试；
2. 队头放不下时，把它记为“受保护队头”；后队只能使用**总容量小于队头需求**的节点——这些节点永远放不下队头，回填不会延迟它；
3. 队头放得下时，仍先于后队分配；
4. 候选节点中用 Best-Fit 选“放得下且空闲量最小”的节点，并列按节点名升序，保留大块空闲给大任务。

这样既避免“队头阻塞导致 GPU 空转”，也不让后队小任务抢占队头需要的节点。

**代码证据**：`internal/scheduler/plan.go` 的 `PlanQueue`、`bestFitBelowTotal`、`nodesWithTotalAtLeast`；`internal/scheduler/scheduler.go` 的 `RunOnce`、`bestFit`。

**测试证据**：`TestPlanQueueHeadReservationAllowsBackfill`、`TestPlanQueueFollowerBlockedByHeadReservation`、`TestPlanQueueFollowerCanUseSmallNode`、`TestPlanQueueMatchesRunOnce`、`TestNoCrossNodeSplit`、`TestRequirementScenario_2`、`TestRequirementScenario_3`、`TestRequirementScenario_4`。

**代价**：总容量 >= 队头需求的节点会被预留，可能暂时空转——用一点利用率换“队头不被后队延迟”的确定性。优先级/aging 没有实现，作为扩展点保留。

### 3.7 只做单用户最小闭环（不做邮件、管理员全量任务管理、取消/查看等）

**AI 初始建议**：先把范围压到单用户最小闭环——任务提交、排队、完成、节点展示；邮件通知、管理员对全量任务的管理、任务取消与详情查看等放到后续。

**否决理由**：这会把平台做成“单人 demo”，与真实智算平台的使用形态不符。多用户隔离、管理员查看/完成/取消他人任务、任务取消与详情时间线、完成通知都是核心使用路径；而且它们会直接影响数据模型与权限边界，越晚加成本越高。

**实际做法**：设计阶段就纳入这些能力，同时用明确边界控制成本：

- **多用户**：`USER` / `ADMIN` 两级；普通用户只能看/操作自己的任务，越权返回 404；管理员可查看全部任务、提交人与节点上的运行中任务名。
- **任务操作**：完成、取消（取消需二次确认）；终态幂等，非法转移返回 409。
- **任务查看**：列表、状态筛选、分页/搜索/排序、详情抽屉与 `task_events` 时间线。
- **通知**：站内 Toast + 提示音 + 浏览器系统通知；可选 SMTP 邮件，只发给任务 owner。
- **管理员用户目录**：只读查看所有用户邮箱与通知开关，不做改邮箱/改角色/重置密码。
- **明确不做**：每用户 GPU 配额、邮箱验证、找回密码、OAuth、Web Push。

**代码证据**：`internal/service/auth.go`、`internal/service/task.go`（权限与状态机）、`internal/api/routes_auth.go`、`internal/api/routes_task.go`、`web/src/features/admin/AdminUsersDialog.tsx`、`web/src/features/dashboard/TaskDetailDrawer.tsx`、`internal/notifier/`。

**测试证据**：`TestTaskPermissionIsolation`、`TestTaskAPIIsolationAndAdmin`、`TestTaskAPIStateMatrix`、`TestTaskAPIDetailEvents`、`TestAdminUsersList`、`TestEventsFiltersByOwnerAndRole`、`TestNotifyHookCompleteExactlyOnceAndCancelSilent`、`TestNotifyHookEmailsOnlyTaskOwner`。

**代价**：管理员可以操作他人任务，权限面变大；因此用 `RequireAdmin`、越权 404、事件记录 `actor_id`、管理员用户目录只读来收敛。邮件只发给 owner，管理员不会收到他人任务的完成邮件。

## 4. AI 产出的验证流程

1. **先冻结契约**：领域类型、错误码、状态转移原语和路由骨架在 T0 固定，后续任务只读；需要扩展时单独开任务（例如 `Transition.FailReason`），不在业务任务里顺手改接口。
2. **每个任务有窄接口**：scheduler、executor、eventhub、notifier 各自依赖最小接口，测试替身不跨包，减少并行开发冲突。
3. **行为必须有断言**：新增行为至少一个测试；并发、幂等、权限、错误码是重点。
4. **全量而非单包**：每个任务都跑 `make check`（build + vet + 全量 test）；涉及并发/状态机再跑 `go test -race ./...`。
5. **场景与手工验收**：核心场景 1–6 有命名测试；前端交互与通知按 `docs/manual-test.md` 手工验证。
6. **事实核对**：文档中的端口、状态码、限制与测试名都回到代码或实际运行结果核对；无法验证的说法删掉。

## 5. 复核清单

- [x] 每条被否决的方案都有具体的失败模式，而不是"感觉不好"。
- [x] 每条"实际做法"都能在代码里找到对应符号。
- [x] 每条"测试证据"的测试名真实存在，且断言覆盖描述的行为。
- [x] 文档没有声称未实现的能力（Web Push、真实 K8s 部署、每用户配额、发布 tag）。
- [x] 并发相关结论有 `-race` 与并发测试支撑。
- [x] 手工验收清单可以在干净的 Docker 环境复现。
