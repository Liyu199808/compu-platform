# CompuPlatform 任务拆分与并行开发手册

> 配套文档：`docs/DESIGN.md`（架构与取舍，**所有任务开始前必读**）。
> 本文把实现拆成可独立执行的任务卡。每张卡可以：开一个 git worktree → 开一个新 Claude 会话 → 只读本卡 + DESIGN 对应章节 → 完成 → 提 PR。
> 代码注释中文，标识符英文。

---

## 0. 使用方式

### 0.1 一张任务卡包含什么

| 字段 | 作用 |
|---|---|
| 编号 / 标题 | PR 标题与分支名 |
| 依赖 | 必须先合并的任务 |
| 文件所有权 | **只允许改这些文件**，改别的会制造冲突 |
| 契约 | 可以依赖、但**不允许修改**的类型与接口 |
| 实现要点 | 具体做法，不是设计讨论 |
| 验收 | 必须跑过的命令与预期输出 |
| 测试 | 必须新增的测试用例 |
| 不做 | 明确排除，防止范围膨胀 |

### 0.2 并行铁律

1. **T0 必须最先合并**。它定义所有共享类型、接口、路由骨架、迁移。没有 T0，其他分支无法编译。
2. **同一波次内最多 3 个任务并行**。超过 3 个，集成成本会超过并行收益。
3. **只改自己任务卡列出的文件**。需要改契约（`internal/domain/**`、`internal/store/store.go`、`internal/api/router.go`）时，停下来先提一个独立的 `chore/contract-*` PR。
4. **每个 PR 合并前必须 rebase 到最新 main**，并跑 `go build ./... && go test ./...`。
5. **合并顺序按波次**，不跨波次抢跑。
6. 任务完成后删除 worktree；`main` 始终保持可编译、可启动。

### 0.3 worktree 操作手册

```bash
# 在仓库根目录（CompuPlatform）执行：只建“游离 HEAD 的 worktree”，不建分支
git fetch origin
git worktree add --detach ../compu-wt-auth origin/main
cd ../compu-wt-auth

# 进入新会话后，由 agent 基于最新 origin/main 创建任务分支：
#   git switch -c feat/auth-accounts origin/main
# 还没有远程仓库时（T0 阶段）用本地 main：
#   git worktree add --detach ../compu-wt-auth main

# 每个 worktree 必须用独立的端口和数据库，避免互相踩
export PORT=8081
export DB_PATH=data/dev-auth.db

# 开一个新的 Claude Code 窗口，工作目录设为 ../compu-wt-auth
# 让它只读：docs/DESIGN.md 相关章节 + docs/TASKS.md 的 T1 卡片

# 完成并自测后
git add -A && git commit -m "feat(auth): 注册/登录/session"
git fetch origin && git rebase origin/main
go build ./... && go test ./...
gh pr create --base main --title "feat(auth): 账号与会话" --body "..."
```

前端任务额外注意：每个 worktree 的 `web/node_modules` 是独立的，首次需要 `pnpm install`（或 `npm install`）。开发时 Vite 代理指向自己的 `PORT`。

### 0.4 并行失败模式（提前知道）

| 失败模式 | 表现 | 预防 |
|---|---|---|
| 契约漂移 | 两个分支各自改了接口 | 契约只在 T0 定义；需要改就单独 PR |
| 路由冲突 | 两个 PR 都改 `router.go` | T0 预置空的路由注册函数，各任务只填自己的文件 |
| 数据库互相覆盖 | 本地联调数据丢失 | 每个 worktree 独立 `DB_PATH` 和 `PORT` |
| 重复实现 | 两个分支都写了校验 | 校验归属见任务卡"文件所有权" |
| 后端前端对不上 | 字段名/错误码不一致 | JSON 契约以 DESIGN §7 为准，禁止自行改名 |

---

## 1. 依赖图与波次

```
Wave 0   T0 基础骨架（串行，必须先合并）
           │
Wave 1   ┌─┴──────────┬──────────────┬──────────────┐
         T1 认证后端   T2 调度/执行器   T3 前端骨架     T9a K8s 文档
           │            │              │
Wave 2   ┌─┴─────┬──────┴──────┐      │
         T4 任务API  T8 Docker  T11 CI  │
           │                        │
Wave 3   ┌─┴────────┬───────────────┴──────┐
         T6 SSE/通知  T4b 并发/恢复测试      T5 仪表盘
           │           │                    │
         T7 前端通知 ◀─┴────────────────────┘
           │
Wave 4   ┌─┴───────────────────────────────
         T9b 文档 + T10 集成加固（串行收尾）
```

**日历映射（7 天）**

| 天 | 主任务 | 可并行 |
|---|---|---|
| D1 | T0 | — |
| D2 | T1 | T2、T9a |
| D3 | T4 | T3、T8 |
| D4 | T5 | T6、T4b |
| D5 | T7 | T11、补集成测试 |
| D6 | T9b | 修集成问题 |
| D7 | T10 | — |

> 单人串行时按编号顺序做即可；并行只在你确实能同时开多个会话时启用。

---

## 2. 契约清单（T0 定义，后续任务只读）

### 2.1 领域类型 `internal/domain/types.go`

```go
type Role string
const (
    RoleUser  Role = "USER"
    RoleAdmin Role = "ADMIN"
)

type TaskStatus string
const (
    TaskQueued    TaskStatus = "QUEUED"
    TaskRunning   TaskStatus = "RUNNING"
    TaskCompleted TaskStatus = "COMPLETED"
    TaskCanceled  TaskStatus = "CANCELED"
)

type User struct {
    ID           string
    Username     string
    PasswordHash string
    Role         Role
    Email        *string
    EmailNotify  bool
    CreatedAt    time.Time
}

type Session struct {
    TokenHash  string
    UserID     string
    CreatedAt  time.Time
    ExpiresAt  time.Time
    LastSeenAt time.Time
}

type Node struct {
    Name      string
    TotalGPUs int
}

type NodeUsage struct {
    Node
    UsedGPUs        int
    RunningTaskCnt  int
}

type Task struct {
    ID          string
    OwnerID     string
    Name        string
    GPUCount    int
    Status      TaskStatus
    NodeName    *string
    DurationSec *int
    CreatedAt   time.Time
    StartedAt   *time.Time
    FinishedAt  *time.Time
    FailReason  *string
}

type TaskEvent struct {
    ID        int64
    TaskID    string
    ActorID   *string   // nil = 系统
    Type      string    // SUBMITTED/SCHEDULED/COMPLETED/CANCELED
    Detail    string
    CreatedAt time.Time
}
```

### 2.2 错误 `internal/domain/errors.go`

```go
type Error struct {
    Code       string // INVALID_GPU_COUNT 等
    Message    string
    HTTPStatus int
}
func (e *Error) Error() string
func NewError(status int, code, msg string) *Error
// 预置：ErrUnauthorized / ErrTaskNotFound / ErrInvalidTransition / ErrUsernameTaken ...
```

### 2.3 状态转移（唯一的写入原语）

```go
type Transition struct {
    TaskID     string
    From, To   TaskStatus
    NodeName   *string
    StartedAt  *time.Time
    FinishedAt *time.Time
    FailReason *string // 仅失败终态写入；nil 表示沿用原值
    Event      TaskEvent
}

type Store interface {
    // ... 用户 / 会话 / 节点 / 查询方法
    // ApplyTransition 在一个事务内：
    //   UPDATE tasks SET ... WHERE id=? AND status=From
    //   若影响 1 行，插入 tr.Event，返回 true
    //   若影响 0 行，不写事件，返回 false
    ApplyTransition(ctx context.Context, tr Transition) (bool, error)
}
```

**所有状态变更只能走 `ApplyTransition`**，禁止在别处直接 `UPDATE tasks SET status`。

失败回写只在 `RUNNING → COMPLETED` 且带原因时写 `fail_reason`；成功/取消路径传
`nil`，SQL 用 `COALESCE(?, fail_reason)` 保留原值（契约扩展见对应提交）。

### 2.4 组件各自的窄接口（接口隔离）

```go
// internal/scheduler
type Store interface {
    ListQueued(ctx context.Context) ([]domain.Task, error)
    FreeGPUsByNode(ctx context.Context) (map[string]int, error)
    ApplyTransition(ctx context.Context, tr domain.Transition) (bool, error)
}

// internal/executor
type Store interface {
    ListDueTasks(ctx context.Context, now time.Time) ([]domain.Task, error)
    ApplyTransition(ctx context.Context, tr domain.Transition) (bool, error)
}

// internal/eventhub
type Publisher interface { Publish(ev domain.Event) }
type Event struct {
    Type    string      // task.updated / cluster.updated
    OwnerID string      // 仅 owner 或管理员可见
    Payload any
}

// internal/notifier
type Notifier interface {
    TaskCompleted(ctx context.Context, task domain.Task, user domain.User)
}
```

窄接口让每个组件的测试只依赖几个方法，测试替身可以写在各自包内，不产生跨分支文件冲突。

### 2.5 路由注册骨架 `internal/api/router.go`

T0 预置以下空函数，**各任务只实现自己的文件，不改 router.go**：

```go
func RegisterAuthRoutes(rg *gin.RouterGroup, deps *Deps)    // T1 实现于 routes_auth.go
func RegisterTaskRoutes(rg *gin.RouterGroup, deps *Deps)    // T4 实现于 routes_task.go
func RegisterEventRoutes(rg *gin.RouterGroup, deps *Deps)   // T6 实现于 routes_event.go
```

T0 的 `routes_auth.go` / `routes_task.go` / `routes_event.go` 里是空函数体；对应任务直接替换函数体。

---

## 3. 任务卡

### T0 · 基础骨架与契约（Wave 0，串行）

**依赖**：无
**文件所有权**：`go.mod`、`go.sum`、`cmd/server/main.go`、`internal/config/**`、`internal/clock/**`、`internal/domain/**`、`internal/store/store.go`、`internal/store/migrations/**`、`internal/api/router.go`、`internal/api/routes_*.go`（空实现）、`internal/api/deps.go`、`internal/testutil/**`、`Makefile`、`.env.example`、`.gitignore`

**目标**：让后续所有任务有稳定的类型、接口、数据库表和可启动的 HTTP 骨架。

**实现要点**
1. `go mod init github.com/Liyu199808/compu-platform`，加入 gin、modernc sqlite、uuid、x/crypto。
2. `internal/config`：从环境变量读取 `PORT`(8080)、`DB_PATH`(data/platform.db)、`GPU_NODES`(node-a:4,node-b:2)、`ADMIN_INVITE_CODE`、`COOKIE_SECURE`、`SESSION_TTL`(168h)、`SMTP_*`、`BCRYPT_COST`(12)、`PUBLIC_ORIGIN`。
3. `internal/clock`：`Clock` 接口（`Now()`）+ `RealClock` + `FakeClock`（测试用）。
4. `internal/domain`：§2 的全部类型与错误。
5. `internal/store/migrations/0001_init.sql`：users、sessions、nodes、tasks、task_events、schema_migrations，含索引。
6. `internal/store/store.go`：`Open(path)`（WAL、busy_timeout=5000、foreign_keys=on）、执行迁移、`Close()`、`Ping()`；`UpsertNodes` 与启动容量保护检查。
7. `internal/api/router.go`：`NewRouter(deps)`，挂 `/api/healthz`（公开），调用三个空的 `Register*Routes`，静态目录占位。
8. `cmd/server/main.go`：加载配置 → 打开 DB → 建 router → 优雅关闭（SIGINT/SIGTERM，`http.Server.Shutdown`）。
9. `Makefile`：`run`、`build`、`test`、`test-race`、`web-build`、`check`（= `go build ./...` + `go vet ./...` + `go test ./...`）。`check` 是每个任务合并前的唯一入口。
10. `.env.example` 写明每个变量；`.gitignore` 覆盖 `data/`、`web/node_modules`、`web/dist`、`.env`。
11. **`internal/testutil`（测试基建，后续任务只读不改）**：
    - `NewTestStore(t)`：临时目录建库、自动迁移、`t.Cleanup` 关闭并删除；
    - `NewTestRouter(t, deps)`：返回 `httptest.Server` + 带 cookie jar 的 client；
    - `LoginAs(t, client, username)` 之类的认证辅助（T1 合并后补实现，T0 留函数签名与 TODO）；
    - 统一断言小工具（`RequireEqual` 等，避免引第三方断言库）。

**验收**
```bash
make check   # build + vet + test 全绿
make run
curl -s localhost:8080/api/healthz   # {"status":"ok"}
sqlite3 data/platform.db ".tables"   # users sessions nodes tasks task_events schema_migrations
```

**测试**：迁移在空库执行成功、重复执行幂等；healthz 返回 200；节点 upsert 后容量正确；容量小于已用 RUNNING 时启动失败；`testutil.NewTestStore` 自身可用。

**不做**：不写任何认证/任务/调度逻辑；不建前端。

---

### T1 · 认证后端（Wave 1）

**依赖**：T0
**文件所有权**：`internal/store/users.go`、`internal/store/sessions.go`、`internal/service/auth.go`、`internal/middleware/**`、`internal/api/routes_auth.go`、`internal/api/auth_test.go`、`internal/service/auth_test.go`

**契约**：`domain.User`、`domain.Session`、`domain.Error`、`store.Store`、`*gin.RouterGroup`

**实现要点**
1. 注册：用户名 3–32 `[a-zA-Z0-9_]`、密码 8–72、`email` 可选、`admin_invite_code` 可选。
2. bcrypt（cost 来自配置）；用户名重复 → 409 `USERNAME_TAKEN`。
3. 邀请码：`subtle.ConstantTimeCompare`；未配置 env 时一律 USER；错误统一 `INVALID_INVITE_CODE`。
4. 登录：用户不存在时也执行一次 bcrypt 比对（用固定 dummy hash），防时序探测；失败统一 `INVALID_CREDENTIALS`。
5. session：32 字节随机 token，DB 存 SHA-256；Cookie `cp_session`，HttpOnly、SameSite=Lax、Path=/、`COOKIE_SECURE` 控制 Secure。
6. 中间件：`RequireAuth` 加载 session → user 注入 context；`RequireAdmin`；`CSRFGuard` 校验 Origin 与 `Content-Type: application/json`（仅非 GET）；限流器（登录 5/min、注册 3/min，按 IP）。
7. 路由：`/api/auth/register|login|logout|me`；`PATCH /api/auth/me` 改 email / email_notify。
8. 登出删除 session 并清 cookie；过期 session 视为 401。

**验收**
```bash
go test ./internal/service ./internal/api -run 'Auth|Session|RateLimit' -v
curl -i -X POST localhost:8080/api/auth/register -H 'Content-Type: application/json' \
  -d '{"username":"alice","password":"password123"}'
# 201 + Set-Cookie: cp_session=...
```

**测试**：注册成功/重名/弱密码/非法用户名/错误邀请码/正确邀请码成为 ADMIN；登录成功/失败/时序；Cookie 属性；登出后 401；限流 429；跨站 Origin 403。

**不做**：不做邮箱验证、找回密码、OAuth、用户管理页。

---

### T2 · 调度器与执行器（Wave 1）

**依赖**：T0
**文件所有权**：`internal/scheduler/**`、`internal/executor/**`

**契约**：§2.4 窄接口、`domain.Transition`、`domain.Task`

**实现要点**
1. `Scheduler.RunOnce(ctx)`：互斥锁内——取 QUEUED（created_at,id 升序）→ 队头放不下即停 → Best-Fit（free 最小，tie 按节点名）→ `ApplyTransition(QUEUED→RUNNING)`。
2. 每轮在内存中更新空闲量，避免重复查询；返回本轮调度数量。
3. `Executor`：1s ticker；`ListDueTasks(now)`（`status='RUNNING' AND duration_sec IS NOT NULL AND started_at + duration <= now`）→ 对每个调用注入的 `CompleteFunc`。
4. Executor 不直接写库，而是调用 `service.CompleteSystem`（T4 提供）；T2 只定义 `type CompleteFunc func(ctx, taskID string) error` 并接受注入。
5. 支持 `Stop()` 优雅退出；ticker 在测试中替换为 FakeClock 手动推进。

**验收**
```bash
go test ./internal/scheduler ./internal/executor -race -v
```

**测试**（用包内 fake Store）：
- 4-GPU→node-a、2-GPU→node-b、1-GPU 排队；
- Best-Fit tie-break 确定性；
- 队头阻塞：队头放不下时后续任务不调度；
- 不跨节点；
- executor 到期才完成，未到期不触发；
- 重启后到期任务在首轮被补完成。

**不做**：不碰 HTTP、数据库实现、用户。

---

### T3 · 前端骨架与登录注册（Wave 1）

**依赖**：T0（API 契约以 DESIGN §7 为准）
**文件所有权**：`web/**`（除 `web/src/features/dashboard/**`、`web/src/features/notifications/**`）

**实现要点**
1. Vite + React + TS，`pnpm`；`vite.config.ts` 代理 `/api` 到 `VITE_API_PORT`（默认 8080）。
2. 无路由库：`view = 'login' | 'register' | 'app'`。
3. `lib/api.ts`：统一 `request()`，带 `credentials: 'include'`，解析错误体，401 触发登出回调。
4. `AuthProvider`：启动时 `GET /api/auth/me`；提供 login/register/logout。
5. 登录/注册表单：字段校验、错误 Toast、注册含可选"管理员邀请码"。
6. 手写 CSS 变量与基础组件（Button/Input/Badge/Toast），不引 UI 库。
7. 登录成功后渲染 `<Dashboard />` 占位（由 T5 填充）。

**验收**
```bash
cd web && pnpm install && pnpm build
# 后端 T1 合并后：pnpm dev，注册→刷新仍保持登录→登出
```

**测试**：手工清单写入 `docs/manual-test.md`（T9b 汇总）；构建必须无 TS 错误。

**不做**：不写仪表盘业务、不接 SSE、不做通知。

---

### T4 · 任务服务与 API + 归属隔离（Wave 2）

**依赖**：T1、T2
**文件所有权**：`internal/store/tasks.go`、`internal/service/task.go`、`internal/api/routes_task.go`、`internal/api/task_test.go`、`internal/service/task_test.go`、`internal/service/scenario_test.go`

**契约**：`domain.Task`、`domain.Transition`、`scheduler.Scheduler`、`domain.Error`

**实现要点**
1. store：`CreateTask`、`GetTask`、`ListTasksByOwner`、`ListAllTasks`、`ListQueued`、`FreeGPUsByNode`、`ListDueTasks`、`ListEvents`、`ApplyTransition`（事务 + 事件）。
2. service：
   - `Submit`：校验名称/GPU/时长 → 插入 QUEUED + SUBMITTED 事件 → `sched.RunOnce()` → 返回最新任务。
   - `Complete` / `Cancel`：权限校验（owner 或 ADMIN，越权 404）→ 读状态 → 按 §4 转移表决定 CAS 或幂等/409 → 成功后 `RunOnce()`。
   - `Get` / `List`：普通用户强制 owner 过滤；管理员全量并带 `owner_username`。
   - `Nodes` / `Cluster`：普通用户只返回占用数；管理员额外返回 RUNNING 任务名。
3. API：`POST /api/tasks`、`GET /api/tasks`、`GET /api/tasks/{id}`、`POST /api/tasks/{id}/complete`、`POST /api/tasks/{id}/cancel`、`GET /api/nodes`、`GET /api/cluster`。
4. 错误码严格按 DESIGN §7.4。
5. 所有写路径禁止直接 `UPDATE tasks`，只能走 `ApplyTransition`。

**验收**
```bash
go test ./internal/service ./internal/api -race -v
```

**测试**
- 题目场景 1–6（命名 `TestRequirementScenario_*`）；
- 8 种状态×操作组合的返回码；
- 跨用户读取/操作 404；管理员可操作；
- 普通用户节点视图不含他人任务名；
- 5 卡请求 400；空名称 400；不存在的任务 404。

**不做**：不写 SSE、通知、前端。

---

### T4b · 并发、幂等与恢复测试（Wave 3）

**依赖**：T4
**文件所有权**：`internal/service/concurrency_test.go`、`internal/service/recovery_test.go`、`internal/store/recovery_test.go`、`scripts/loadtest.sh`

**目标**：把"方向 A"变成可执行的证据，而不是文档里的一句话。

**实现要点**
1. **并发提交不超卖**：200 个 goroutine、3 个用户，各提交 1-GPU 任务（集群 6 卡）。结束后用 SQL 断言：
   `SELECT COALESCE(SUM(gpu_count),0) FROM tasks WHERE status='RUNNING'` ≤ 6；
   且 `QUEUED + RUNNING = 200`；无任务卡在中间态。
2. **并发完成只释放一次**：同一 RUNNING 任务，50 个 goroutine 同时调 `Complete`；断言恰好 1 个返回"转移成功"，`task_events` 中 COMPLETED 恰好 1 条，GPU 占用归零。
3. **并发取消同理**：RUNNING 与 QUEUED 各测一次。
4. **重启恢复**：造 1 个 RUNNING、1 个 QUEUED、1 个已过期但未完成的 RUNNING；关闭 store 再重开；启动 `RunOnce()` + executor 首轮 tick；断言状态正确、GPU 不超卖、session 仍有效。
5. **幂等矩阵**：8 种状态×操作组合，返回码符合 §4.1；重复完成后 GPU 只释放一次。
6. `scripts/loadtest.sh`：对运行中的服务发 200 个并发 curl，便于手工演示。

**验收**
```bash
go test ./internal/... -race -run 'Concurrent|Recovery|Idempotent' -v
scripts/loadtest.sh   # 需要服务已启动
```

**不做**：不测多副本（未实现）；不做前端压测；测试暴露的业务 bug 单独开 `fix/*` PR，不混在本任务里。

---

### T5 · 仪表盘前端（Wave 3；T4 契约冻结后可提前开发，联调需 T4 合并）

**依赖**：T3、T4 的 API 契约（DESIGN §7）
**文件所有权**：`web/src/features/dashboard/**`、`web/src/lib/tasks.ts`

**实现要点**
1. KPI 卡：总/已用/空闲/排队。
2. 节点卡片：进度条；管理员显示 RUNNING 任务名，普通用户只显示占用。
3. 提交表单：名称、GPU（1–max）、可选时长；成功后 Toast + 刷新。
4. 任务表格：状态徽章、节点、提交时间、运行中已运行时长（本地 1s tick）、进度条（有 duration 时）。
5. 操作按钮按状态启用；请求期间禁用；错误显示后端 message。
6. 详情抽屉：`GET /api/tasks/{id}` 的字段 + `events` 时间线。
7. 状态筛选、按提交时间排序。
8. 10s 轮询兜底（SSE 由 T7 接管）。

**验收**
```bash
cd web && pnpm build
# 与 T4 联调：提交 4 卡→node-a，2 卡→node-b，1 卡排队；完成首个→排队任务自动运行
```

**不做**：不写 SSE 订阅、不做声音/系统通知。

---

### T6 · SSE 与通知后端（Wave 3）

**依赖**：T4（service 完成钩子）、T1（session）
**文件所有权**：`internal/eventhub/**`、`internal/notifier/**`、`internal/api/routes_event.go`、`internal/service/notify_hook.go`（新增文件，不改 `task.go` 的既有逻辑）

**实现要点**
1. `eventhub`：订阅者表（userID、role、chan）；`Publish` 时按 `OwnerID` 过滤——管理员收全部，普通用户只收自己的；慢消费者丢弃并断开。
2. SSE handler：认证中间件 → `c.Stream` → 20s 心跳 `: ping` → 客户端断开时退订。
3. 通知器：`CompositeNotifier{ hub, email }`；`TaskCompleted` 时先发站内事件，再异步发邮件。
4. 邮件：`net/smtp` 或 `github.com/wneessen/go-mail`（二选一，优先标准库）；`SMTP_HOST=log` 时写日志；5s 超时；失败只记日志。
5. 服务层钩子：在 `Complete` 成功（`ApplyTransition` 返回 true）后调用通知器——**Hooks 接口注入，不改 T4 的状态机代码**。
6. 事件 shape：`task.updated`、`cluster.updated`，字段见 DESIGN §7.2。

**验收**
```bash
curl -N -H "Cookie: cp_session=..." localhost:8080/api/events
# 另一窗口完成任务，SSE 收到 task.updated
go test ./internal/eventhub ./internal/notifier -race
```

**测试**：普通用户收不到他人事件；管理员收到全部；每个完成任务恰好一次通知；取消不通知；重复完成不重发；邮件 log 模式内容正确。

**不做**：不做 Web Push；不做通知持久化。

---

### T7 · 前端实时刷新与通知（Wave 3）

**依赖**：T5、T6
**文件所有权**：`web/src/features/notifications/**`、`web/src/lib/events.ts`、`web/src/hooks/**`

**实现要点**
1. `EventSource('/api/events')`（同源自动带 cookie）；收到事件后重拉快照。
2. 快照 diff：上一轮非 COMPLETED → 本轮 COMPLETED 才提醒，避免重复。
3. 页面可见：Toast + WebAudio 合成提示音；首次任意点击解锁 AudioContext。
4. 页面不可见：`Notification` API；开关存 `localStorage`；权限拒绝时降级为静默。
5. 401（SSE 断开且 me 失败）→ 跳登录。
6. 断开自动重连由 EventSource 负责；10s 轮询保留兜底。

**验收**
```bash
cd web && pnpm build
# 手工：提交 10s 任务 → 切到别的标签页 → 系统通知 + 声音
```

**不做**：不做 Web Push、不做通知中心历史。

---

### T8 · Docker 交付（Wave 2）

**依赖**：T0（可在前端完成后完善）
**文件所有权**：`deploy/**`、`.dockerignore`

**实现要点**
1. 多阶段 Dockerfile：node 构建前端 → Go 构建二进制 → 运行时镜像（非 root 用户、`/data` 卷）。
2. `docker-compose.yml`：端口 8080、`DB_PATH=/data/platform.db`、`GPU_NODES`、`ADMIN_INVITE_CODE` 从 `.env` 读取、healthcheck。
3. 容器内 `SMTP_HOST` 默认不配置；`log` 模式演示。
4. `docs/deploy.md`：启动、停止、重置数据、环境变量表。

**验收**
```bash
docker compose up --build -d
curl -s localhost:8080/api/healthz
docker compose down
```

**不做**：不改应用代码；不在镜像里放 `.env`。

---

### T9a · Kubernetes 设计文档（Wave 1，与代码无关可先行）

**依赖**：无（只读 DESIGN §10）
**文件所有权**：`docs/kubernetes.md`

**内容**：按 DESIGN §10 的 7 点展开，附一段可 `kubectl apply --dry-run=client` 的 Job YAML（4 卡示例），并说明 `platform/task-id` 标签、device-plugin、Pending 排查步骤、informer 状态映射、与 kube-scheduler 的分工、未来 `K8sExecutor` 迁移路径。

**验收**：YAML 能通过 `kubectl apply --dry-run=client -f`（无集群也能校验语法）；文档无占位符。

---

### T9b · README 与说明文档（Wave 4）

**依赖**：T1–T8 完成后
**文件所有权**：`README.md`、`docs/ai-usage.md`、`docs/walkthrough.md`、`docs/manual-test.md`、`docs/screenshots/**`

**内容**
1. README 第一屏：项目是什么、运行形态（浏览器）、Docker 前置条件、三条命令启动、访问地址、管理员邀请码配置。
2. 架构图、技术选型与理由、API 摘要、测试方法、已知限制、7 天完成情况。
3. `ai-usage.md`：按 DESIGN §12 的 5 个具体否决案例展开。
4. `walkthrough.md`：逐文件讲解提纲（面试前自测）。
5. `manual-test.md`：手工验收清单（登录、隔离、调度、通知）。
6. 截图：登录、仪表盘（含排队）、详情抽屉、管理员视图。

**验收**：按 README 从零 clone → `docker compose up` → 完成一次提交/完成/排队恢复；所有链接可点。

---

### T10 · 集成加固与发布（Wave 4，串行）

**依赖**：全部
**文件所有权**：`Makefile`（仅新增 target）、`docs/DESIGN.md`（仅勘误）、tag

**内容**
1. `go test -race ./...`、覆盖率报告。
2. 清洁克隆复现：临时目录 clone → compose up → 跑完整场景。
3. 并发压测脚本：200 并发提交，断言 `used ≤ total`。
4. 重启演示：RUNNING/QUEUED/session 三种状态恢复。
5. 修复集成问题，更新 README 的"已知限制"。
6. 打 tag `v1.0.0`，开最终 PR。

**验收**：清洁环境全流程通过；`git log` 有意义的提交历史；PR 列表完整。

---

### T11 · GitHub Actions（Wave 2，可选但推荐）

**依赖**：T0
**文件所有权**：`.github/workflows/**`

**内容**：两个 job——后端 `go build ./... && go vet ./... && go test -race ./...`；前端 `pnpm install && pnpm build`。缓存 Go modules 与 pnpm store。PR 上必须绿。

**验收**：开一个 PR 能看到两个 check 通过。

---

## 4. 每个任务的统一完成定义（DoD）

一个任务只有同时满足以下条件才算完成：

1. `make check` 通过（`go build ./...` + `go vet ./...` + **全量** `go test ./...`）；涉及前端的任务另加 `pnpm build`。
2. 新增测试覆盖任务卡"测试"一节的用例；**已有测试不允许删除或跳过**。
3. 涉及并发/状态机的任务（T2、T4、T4b、T6）额外跑 `go test -race ./...`。
4. 只修改了"文件所有权"列出的文件（`git diff --stat` 自查）。
5. PR 描述包含：改了什么、怎么验证、风险/未做项。
6. 已 rebase 到最新 `main`，CI 绿。
7. 任务卡中"不做"的内容确实没做。

### 4.1 关于"全量测试"的三个约定

- **全量 ≠ 重写**：测试随 `main` 累积，每个任务只**追加**自己范围的用例，不需要重新写已有测试。
- **只跑自己包的测试是假绿**：并行分支各自绿、合并后一起红，必须每次跑 `go test ./...`。
- **旧测试失败不是删掉它**：先判断是改坏了还是需求变了；确实需要改行为时，在同一 PR 里更新断言并说明原因。
- **覆盖率不做硬门槛**：只要求"新增行为有断言"，重点覆盖并发、幂等、权限、错误码；前端无自动化测试，以手工清单替代。

---

## 5. 新窗口执行模板

### 5.1 基础模板

开新 Claude 会话时，把下面这段作为第一条消息，并按 5.2 的表填空：

```text
在 /Users/Admin/Desktop/code/Compu-platform-code 下工作；主仓库目录 CompuPlatform/ 应始终检出 main，
各任务在与其同级的独立 worktree 目录（../compu-wt-<任务名>）中开发，不要在共享主目录里切任务分支。
如果当前已经在正确的任务 worktree 中，直接继续；否则先把主目录的 main 更新到远端最新：
  cd /Users/Admin/Desktop/code/Compu-platform-code/CompuPlatform
  git switch main
  git fetch origin
  git pull --ff-only origin main
并确认本地 main 与远端一致：git rev-parse main origin/main（两个哈希必须一致，否则停下来排查）。
然后从最新的本地 main 新建独立 worktree 目录并检出任务分支：
  git worktree add -b <分支名> ../compu-wt-<任务名> main
  cd ../compu-wt-<任务名>
若分支已存在且尚未被其他 worktree 检出：
  git worktree add ../compu-wt-<任务名> <分支名>
  cd ../compu-wt-<任务名> && git rebase main
（若分支已在其他 worktree 检出，直接进入那个目录，不要重复创建。）
再用 git branch --show-current 自报分支；如果当前不是游离 HEAD 也不是这个分支，停下来。
先读 docs/DESIGN.md 的 §<相关章节>，再读 docs/TASKS.md 的 <任务编号> 任务卡、§2 契约清单、§4 完成定义。
严格遵守任务卡的文件所有权，不要修改其他文件；不要改动 docs/DESIGN.md 的契约。
完成后运行任务卡"验收"一节的命令，并列出新增的测试。
如果发现契约需要变更，停下来说明原因，不要自行修改接口。
```

### 5.2 每个任务怎么填

`<任务编号>` 填第一列，`<分支名>` 填第三列，`§<相关章节>` 填第四列。**只读列出的章节，不要整份 DESIGN 都读**，避免上下文膨胀。

| 任务 | 任务卡标题 | 分支名 | DESIGN 必读章节 | 一句话提醒 |
|---|---|---|---|---|
| T0 | T0 · 基础骨架与契约 | `main`（直接提交，不进分支） | §0、§0.1、§2.1、§3、§7.4 | 只建骨架，不写业务；契约以 TASKS §2 为准 |
| T1 | T1 · 认证后端 | `feat/auth-accounts` | §2.1、§3.3、§4.3、§7.1、§7.3、§7.4 | 只填 `routes_auth.go`，不改 `router.go` |
| T2 | T2 · 调度器与执行器 | `feat/scheduler-fifo-bestfit` | §4、§5、§6.1、§6.4 | 只依赖窄接口，不碰 HTTP/DB 实现 |
| T3 | T3 · 前端骨架与登录注册 | `feat/web-skeleton` | §7.1、§7.4、§8.1、§8.2 | 只做登录/注册 + 应用壳，不做仪表盘 |
| T4 | T4 · 任务服务与 API | `feat/task-api-isolation` | §3、§4、§5、§7.2、§7.3、§7.5 | 状态变更只能走 `ApplyTransition` |
| T4b | T4b · 并发/幂等/恢复测试 | `test/concurrency-recovery` | §6.2、§6.4、§6.5、§9 | 只加测试；业务 bug 单独开 `fix/*` |
| T5 | T5 · 仪表盘前端 | `feat/web-dashboard` | §7.2、§7.5、§8.1、§8.2、§8.3 | 不接 SSE、不做通知 |
| T6 | T6 · SSE 与通知后端 | `feat/sse-notifications` | §6.1、§7.2、§7.5、§8.4 | 事件按 owner 过滤；只在 CAS 成功后通知 |
| T7 | T7 · 前端实时刷新与通知 | `feat/web-notifications` | §8.2、§8.3、§8.4 | 快照 diff 去重；声音需用户手势解锁 |
| T8 | T8 · Docker 交付 | `feat/docker-delivery` | §0.1、§13 | 不改应用代码；密钥不进镜像 |
| T9a | T9a · Kubernetes 设计文档 | `docs/kubernetes` | §10 | 独立任务，可最先写 |
| T9b | T9b · README 与说明文档 | `docs/readme-ai` | §0、§9、§11、§12、§13 | 全部任务合并后再写 |
| T10 | T10 · 集成加固与发布 | `chore/release-v1.0.0` | §6、§9、§13、§14 | 串行收尾，跑清洁克隆 |
| T11 | T11 · GitHub Actions | `chore/ci` | §9 | 只加 `.github/workflows/**` |

### 5.3 填好的示例

**T1 认证后端**：

```text
你在 CompuPlatform 仓库的 worktree 中工作。
开工前先确认工作区干净；执行 git fetch origin && git switch -c feat/auth-accounts origin/main
（若分支已存在则 git switch feat/auth-accounts && git rebase origin/main），再用 git branch --show-current 自报分支。
先读 docs/DESIGN.md 的 §2.1、§3.3、§4.3、§7.1、§7.3、§7.4，再读 docs/TASKS.md 的 T1 任务卡、§2 契约清单、§4 完成定义。
严格遵守任务卡的文件所有权，不要修改其他文件；不要改动 docs/DESIGN.md 的契约。
完成后运行任务卡"验收"一节的命令，并列出新增的测试。
如果发现契约需要变更，停下来说明原因，不要自行修改接口。
```

**T6 SSE 与通知后端**：

```text
你在 CompuPlatform 仓库的 worktree 中工作。
开工前先确认工作区干净；执行 git fetch origin && git switch -c feat/sse-notifications origin/main
（若分支已存在则 git switch feat/sse-notifications && git rebase origin/main），再用 git branch --show-current 自报分支。
先读 docs/DESIGN.md 的 §6.1、§7.2、§7.5、§8.4，再读 docs/TASKS.md 的 T6 任务卡、§2 契约清单、§4 完成定义。
严格遵守任务卡的文件所有权，不要修改其他文件；不要改动 docs/DESIGN.md 的契约。
完成后运行任务卡"验收"一节的命令，并列出新增的测试。
如果发现契约需要变更，停下来说明原因，不要自行修改接口。
```

**T4b 并发/恢复测试**（只加测试，最容易越界）：

```text
你在 CompuPlatform 仓库的 worktree 中工作。
开工前先确认工作区干净；执行 git fetch origin && git switch -c test/concurrency-recovery origin/main
（若分支已存在则 git switch test/concurrency-recovery && git rebase origin/main），再用 git branch --show-current 自报分支。
先读 docs/DESIGN.md 的 §6.2、§6.4、§6.5、§9，再读 docs/TASKS.md 的 T4b 任务卡、§4 完成定义。
本任务只新增测试文件，不修改任何业务代码；发现 bug 先在报告里列出，不要顺手修。
完成后运行 go test ./internal/... -race -run 'Concurrent|Recovery|Idempotent' -v，并列出新增用例。
```

---

## 6. 任务与验收总表

| 编号 | 任务 | 波次 | 依赖 | 主要交付 | 关键测试 |
|---|---|---|---|---|---|
| T0 | 基础骨架与契约 | 0 | — | 可启动 + 全表 | 迁移/healthz |
| T1 | 认证后端 | 1 | T0 | 注册/登录/session | 认证/限流/CSRF |
| T2 | 调度器与执行器 | 1 | T0 | RunOnce/定时完成 | 场景/阻塞/tie-break |
| T3 | 前端骨架 | 1 | T0 | 登录注册页 | 构建 |
| T4 | 任务 API + 隔离 | 2 | T1,T2 | 全部任务接口 | 场景 1–6/越权 |
| T4b | 并发/幂等/恢复测试 | 3 | T4 | 测试证据 | 200 并发/race |
| T5 | 仪表盘 | 3 | T3,T4 | 主界面 | 手工联调 |
| T6 | SSE/通知后端 | 3 | T4,T1 | 实时推送/邮件 | 过滤/幂等 |
| T7 | 前端通知 | 3 | T5,T6 | 声音/系统通知 | 手工 |
| T8 | Docker | 2 | T0 | compose 启动 | 容器验收 |
| T9a | K8s 文档 | 1 | — | 设计 + YAML | dry-run |
| T9b | README/文档 | 4 | 全部 | 交付文档 | 清洁复现 |
| T10 | 集成加固 | 4 | 全部 | tag v1.0.0 | race/压测 |
| T11 | CI | 2 | T0 | Actions | PR 绿 |
