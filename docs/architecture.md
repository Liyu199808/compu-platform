# CompuPlatform 架构与主链路

> 本文回答三个问题：系统怎么分层、一次提交/完成到底走了哪些代码、所谓“CAS”具体是哪条 SQL、在 SQLite 里怎么生效。
> 与 `docs/DESIGN.md`（决策记录）互补：DESIGN 讲“为什么这样设计”，本文讲“代码里在哪里、怎么跑”。

## 0. 一句话架构

从高层看是五层：**表现层**（React SPA）→ **接入层**（HTTP/SSE + 认证/CSRF/限流）→ **应用层**（用例编排）→ **领域层**（状态机 + 调度策略 + 资源不变量）；**基础设施层**（SQLite/CAS、executor、事件总线、通知）作为适配器被应用层通过端口调用。

代码包映射：`internal/api` + `internal/middleware` → 接入层；`internal/service` → 应用层；`internal/domain` + `internal/scheduler` → 领域层；`internal/store` / `internal/executor` / `internal/eventhub` / `internal/notifier` / `internal/clock` / `internal/config` / `internal/logging` / `internal/metrics` → 基础设施层。

---

## 1. 四张架构视图

> 先看“谁在用、分几层、怎么部署”，最后才是代码组件。1.1–1.4 从高到低；1.4 是代码级实现视图，不是高层架构。

### 1.1 系统上下文（Context）

```mermaid
flowchart LR
  U["普通用户"] --> WEB["浏览器<br/>React SPA"]
  A["管理员"] --> WEB
  WEB -->|"HTTP REST + SSE"| SYS["CompuPlatform<br/>GPU 任务调度平台"]
  SYS -->|"任务 / 用户 / 会话"| DB[("SQLite<br/>data/platform.db")]
  SYS -.->|"可选：完成通知邮件"| SMTP["SMTP 服务"]
  SYS -.->|"未来：创建 Job / 监听状态"| K8S["Kubernetes API<br/>（仅设计）"]
  OPS["运维人员"] -->|"healthz · /metrics · 日志"| SYS
```

边界说明：

- 平台负责“准入、排队、分配、状态”；真实 GPU 执行不在当前范围（模拟完成/取消）。
- K8s 是未来扩展，当前只提供设计（`docs/kubernetes.md`）。
- SMTP 可选；不配置时自动降级为站内通知。

### 1.2 逻辑分层（Layered）

读法：**层与层从上到下**；**每层内部的块从左到右**。应用层通过端口调用基础设施，领域层不依赖具体实现。

```mermaid
flowchart TB
  subgraph L1["① 表现层 · Presentation"]
    direction LR
    P1["登录 / 注册"]
    P2["仪表盘 / KPI"]
    P3["任务表 / 详情"]
    P4["节点视图"]
    P5["实时通知"]
    P1 ~~~ P2 ~~~ P3 ~~~ P4 ~~~ P5
  end

  subgraph L2["② 接入层 · Access / Security"]
    direction LR
    A1["HTTP 路由"]
    A2["会话认证"]
    A3["CSRF / Origin"]
    A4["限流 / 体积 / 安全头"]
    A5["SSE 端点"]
    A1 ~~~ A2 ~~~ A3 ~~~ A4 ~~~ A5
  end

  subgraph L3["③ 应用层 · Application"]
    direction LR
    AP1["任务用例<br/>提交 / 完成 / 取消 / 查询"]
    AP2["账户用例<br/>注册 / 登录 / 资料"]
    AP3["通知编排"]
    AP1 ~~~ AP2 ~~~ AP3
  end

  subgraph L4["④ 领域层 · Domain"]
    direction LR
    D1["任务生命周期状态机"]
    D2["资源调度策略<br/>FIFO + 队头预留 + Best-Fit"]
    D3["资源不变量"]
    D4["领域类型与错误"]
    D1 ~~~ D2 ~~~ D3 ~~~ D4
  end

  subgraph L5["⑤ 基础设施层 · Infrastructure"]
    direction LR
    I1["SQLite 持久化 + CAS 事务"]
    I2["executor 时钟驱动"]
    I3["SSE 事件总线"]
    I4["邮件 / 日志 / 指标 / 配置"]
    I1 ~~~ I2 ~~~ I3 ~~~ I4
  end

  %% 层间：从上到下；层内：从左到右
  P2 --> A1
  A1 --> AP1
  AP1 --> D1
  AP1 -->|"端口 / 接口"| I1
  D1 ~~~ I1
```

同一视图的 ASCII 版（适合贴 PPT / 终端阅读）：

```text
┌────────────────────────────────────────────────────────────────────┐
│ ① 表现层 Presentation                                              │
│   React SPA：登录 / 注册 · 仪表盘 · 任务表 · 节点视图 · 实时通知    │
├────────────────────────────────────────────────────────────────────┤
│ ② 接入层 Access / Security                                         │
│   HTTP 路由 · 会话认证 · CSRF/Origin · 限流 · 请求体上限 · 安全头   │
│   SSE 端点（按 owner/admin 过滤，会话失效即断开）                   │
├────────────────────────────────────────────────────────────────────┤
│ ③ 应用层 Application                                               │
│   任务用例：提交 / 完成 / 取消 / 查询 / 分页                        │
│   账户用例：注册 / 登录 / 资料 · 通知编排                           │
├────────────────────────────────────────────────────────────────────┤
│ ④ 领域层 Domain                                                    │
│   任务生命周期状态机 · FIFO + 队头预留 + Best-Fit · 资源不变量      │
│   领域类型与错误（不依赖 HTTP / SQL / 时钟）                        │
├────────────────────────────────────────────────────────────────────┤
│ ⑤ 基础设施层 Infrastructure（端口实现 / 适配器）                    │
│   SQLite 持久化 + CAS 事务 · executor 时钟驱动 · SSE 事件总线       │
│   邮件 / 日志 / 指标 / 配置                                         │
└────────────────────────────────────────────────────────────────────┘
读法：层与层从上到下；每层内部的块从左到右
依赖方向：① → ② → ③ → ④
③ 通过端口调用 ⑤（依赖倒置）；④ 只依赖抽象，不依赖 ⑤ 的具体实现
```

| 层 | 职责 | 代表代码 | 允许依赖 |
|---|---|---|---|
| ① 表现层 | 交互、展示、客户端状态、通知呈现 | `web/src/` | ② |
| ② 接入层 | HTTP/SSE 边界、认证、CSRF、限流、错误映射 | `internal/api/`、`internal/middleware/` | ③ |
| ③ 应用层 | 用例编排、权限、事务后副作用、通知编排 | `internal/service/` | ④、⑤ 的端口 |
| ④ 领域层 | 任务状态机、调度策略、资源不变量、领域类型/错误 | `internal/domain/`、`internal/scheduler/` | 仅 `clock.Clock` 时间抽象 |
| ⑤ 基础设施层 | 持久化、CAS 事务、时钟驱动、事件总线、邮件/日志/指标/配置 | `internal/store/`、`internal/executor/`、`internal/eventhub/`、`internal/notifier/` 等 | ④ 的类型 |

几个容易放错的点：

- **scheduler 属于领域层**：只做“谁上哪个节点”的纯策略，不碰 HTTP 与数据库；时间通过 `clock.Clock` 抽象注入。
- **executor 属于基础设施层**：时间驱动的适配器，在正确的时间调用应用用例（到期完成）和领域策略（reconcile）。
- **store 属于基础设施层**：实现应用层定义的持久化端口；CAS 是持久化适配器里的原子写。
- **eventhub/notifier 是出站适配器**：把领域事件翻译成 SSE/邮件，不反向依赖应用层。

### 1.3 运行时/部署视图

```mermaid
flowchart LR
  subgraph Client["客户端"]
    B["浏览器<br/>React SPA + EventSource"]
  end
  subgraph Container["Docker Compose 单容器"]
    G["Go 服务 :8080<br/>REST API + SSE + 静态页"]
    M["可选 :9090<br/>Prometheus /metrics"]
  end
  DB[("SQLite 文件<br/>/data/platform.db")]
  SMTP["可选 SMTP"]

  B -->|"HTTP / SSE :8080"| G
  G --> DB
  G -.->|"完成通知"| SMTP
  M -.->|"抓取"| G
```

部署边界：

- 一个 Go 进程同时托管 API、SSE 和前端静态页；没有独立前端服务器。
- SQLite 文件在 `/data` 卷上，容器重启不丢；WAL 模式。
- `/metrics` 是独立端口，不复用主 API 鉴权（默认关闭）。

### 1.4 组件与调用关系（实现视图，代码级）

> 这是 1.2 的一个实现切面：展示 Go 进程内各包的实际调用关系，不作为高层架构。

```mermaid
flowchart LR
  subgraph B["浏览器 React SPA"]
    UI["仪表盘 / 任务表 / 节点卡 / 详情抽屉"]
    ES["EventSource /api/events"]
  end

  subgraph GO["Go 单进程（Gin + net/http）"]
    MW["middleware<br/>session / 限流 / Origin + JSON / 安全头"]
    API["api<br/>路由、绑定、校验、错误映射"]
    SVC["service<br/>状态机、权限、事务编排、通知钩子"]
    SCH["scheduler<br/>FIFO + 队头预留 + Best-Fit"]
    EXE["executor<br/>1s tick：到期完成 + 调度 reconcile"]
    STORE["store<br/>唯一 SQL 层<br/>ApplyTransition CAS"]
    HUB["eventhub<br/>按 owner / admin 过滤"]
    NOT["notifier<br/>站内事件 + 可选邮件"]
  end

  DB[("SQLite WAL<br/>data/platform.db")]

  UI -->|"REST + Cookie"| MW
  ES -->|"SSE"| MW
  MW --> API
  API --> SVC
  SVC --> SCH
  SVC --> STORE
  SCH --> STORE
  EXE -->|"CompleteSystem"| SVC
  EXE -->|"RunOnce（reconcile）"| SCH
  SVC --> NOT
  NOT --> HUB
  API -->|"订阅"| HUB
  HUB -->|"task.updated / cluster.updated"| ES
  STORE --> DB
```

| 组件 | 职责 | 位置 |
|---|---|---|
| middleware | 会话认证、登录/注册限流、Origin + Content-Type 校验、请求体上限、安全头 | `internal/middleware/` |
| api | HTTP 编解码、参数形状校验、错误码映射；不含业务规则 | `internal/api/` |
| service | 状态机、权限判断、事务编排、提交后调度、完成后通知 | `internal/service/` |
| store | 唯一接触 SQL 的层；`ApplyTransition` 在事务内做 CAS | `internal/store/` |
| scheduler | FIFO + 队头预留 + Best-Fit；不感知 HTTP 与用户 | `internal/scheduler/` |
| executor | 每秒扫描到期 RUNNING 任务；顺带做一次调度 reconcile | `internal/executor/` |
| eventhub | SSE 订阅管理；按 owner / 管理员过滤 | `internal/eventhub/` |
| notifier | 完成通知：站内 SSE + 可选邮件（有界队列） | `internal/notifier/` |

---

## 2. 模块依赖图

实线是直接调用/依赖；虚线是通过窄接口或注入函数解耦。

```mermaid
flowchart TB
  API["api"] --> MW["middleware"]
  API --> SVC["service"]
  API --> HUB["eventhub"]
  API --> NOT["notifier"]
  SVC --> STORE["store (SQLite)"]
  SVC --> SCH["scheduler"]
  SVC --> NOT
  SVC --> HUB
  NOT --> HUB
  MW --> DOM["domain"]
  SVC --> DOM
  STORE --> DOM
  SCH --> DOM
  EXE["executor"] --> DOM
  SCH -.->|Store 窄接口| STORE
  EXE -.->|CompleteFunc / ReconcileFunc| SVC
  EXE -.->|ReconcileFunc| SCH
```

依赖规则（也是并行开发时避免冲突的边界）：

- `api` 只做编解码与错误映射，不写业务规则。
- `service` 是唯一编排状态机、权限、事务后副作用的地方。
- `store` 是唯一写 SQL 的地方；其他层只能通过接口调用。
- `scheduler` 与 `executor` 不依赖 `api`/`service` 的具体类型：前者只依赖 `Store` 窄接口，后者只依赖注入的函数值。
- `domain` 不依赖任何业务包。

---

## 3. 一次提交：浏览器 → 落库 → 调度

```mermaid
sequenceDiagram
  autonumber
  participant C as 浏览器
  participant H as api.create
  participant S as service.SubmitWithIdempotency
  participant DB as store/SQLite
  participant SCH as scheduler.RunOnce

  C->>H: POST /api/tasks {name, gpu_count, duration_sec?}
  H->>H: CSRF(Origin + JSON) / 会话 / 参数绑定
  H->>S: SubmitWithIdempotency(owner, input, Idempotency-Key?)
  S->>S: 校验 name / gpu_count / duration
  S->>DB: BEGIN IMMEDIATE
  S->>DB: INSERT tasks(status='QUEUED') + task_events('SUBMITTED')
  opt 带 Idempotency-Key
    S->>DB: INSERT idempotency_keys(owner_id, key, request_hash, task_id)
  end
  S->>DB: COMMIT
  S->>SCH: runScheduler(WithoutCancel + 10s timeout)
  SCH->>DB: SELECT QUEUED / 每个节点空闲 GPU / 总容量
  SCH->>SCH: PlanQueue（FIFO + 队头预留 + Best-Fit）
  loop 每个可分配任务
    SCH->>DB: BEGIN IMMEDIATE
    SCH->>DB: UPDATE tasks SET status='RUNNING', node_name=?, started_at=?<br/>WHERE id=? AND status='QUEUED'
    DB-->>SCH: RowsAffected = 1（赢得 CAS）
    SCH->>DB: INSERT task_events('SCHEDULED') + COMMIT
  end
  SCH-->>S: scheduled = N
  S->>DB: SELECT 任务（回读最新状态）
  S-->>H: TaskView
  H-->>C: 201 Created（若被调度，状态已是 RUNNING）
```

要点：

- 任务与 `SUBMITTED` 事件在**同一个事务**里写入。
- 调度与请求生命周期解耦：`runScheduler` 用 `context.WithoutCancel` + 超时，客户端断开不会让任务永远停在 QUEUED。
- 调度失败不影响 201：业务写入已成功；executor 每轮 tick 的 reconcile 会兜底。
- 幂等重放也会补一次调度，避免“首次提交已落库、调度失败，重试却只回读”的窗口。

---

## 4. 一次完成/取消：CAS → 释放 → 重调度

```mermaid
sequenceDiagram
  autonumber
  participant C as 浏览器
  participant H as api.complete / cancel
  participant S as service.userTransition
  participant DB as store.ApplyTransition
  participant N as notify hook
  participant SCH as scheduler.RunOnce

  C->>H: POST /api/tasks/{id}/complete
  H->>S: 权限判断 + decideTransition(current.status, op)
  S->>DB: BEGIN IMMEDIATE
  S->>DB: UPDATE tasks SET status=?, finished_at=?<br/>WHERE id=? AND status='RUNNING'
  alt RowsAffected = 1（本次赢得 CAS）
    DB->>DB: INSERT task_events('COMPLETED')
    DB->>DB: COMMIT
    DB-->>S: applied = true
    S->>N: task.updated（+ 仅 owner 的邮件）
    S->>SCH: runScheduler（释放后的容量重新分配）
    S-->>H: 200 TaskView
  else RowsAffected = 0（被并发改动）
    DB-->>S: applied = false
    S->>DB: SELECT 当前状态
    alt 当前已是 COMPLETED
      S-->>H: 200 幂等（无副作用）
    else 非法转移（如 CANCELED 后再 complete）
      S-->>H: 409 INVALID_TRANSITION
    end
  end
```

资源释放不是显式 `-=`，而是**状态变非 RUNNING 后，空闲量聚合自然减少**：

```sql
-- FreeGPUsByNode：节点空闲量 = 总容量 - 当前 RUNNING 任务占用
SELECT n.name, n.total_gpus - COALESCE(SUM(t.gpu_count), 0)
FROM nodes n
LEFT JOIN tasks t ON t.node_name = n.name AND t.status = 'RUNNING'
GROUP BY n.name, n.total_gpus;
```

因此即使重复完成，也不会“重复释放”；CAS 进一步保证**只有一次状态转移、一次事件、一次通知**。

---

## 5. 状态机

```mermaid
stateDiagram-v2
  [*] --> QUEUED: submit
  QUEUED --> RUNNING: 容量足够（CAS QUEUED→RUNNING）
  QUEUED --> CANCELED: cancel（CAS QUEUED→CANCELED）
  RUNNING --> COMPLETED: complete / duration 到期（CAS RUNNING→COMPLETED）
  RUNNING --> CANCELED: cancel（CAS RUNNING→CANCELED）
  COMPLETED --> [*]
  CANCELED --> [*]

  note right of QUEUED
    complete → 409 INVALID_TRANSITION
    cancel → 200 CANCELED
  end note
  note right of COMPLETED
    complete → 200 幂等（无副作用）
    cancel → 409 INVALID_TRANSITION
  end note
  note right of CANCELED
    complete → 409 INVALID_TRANSITION
    cancel → 200 幂等（无副作用）
  end note
```

对应实现：`service.decideTransition`（`internal/service/task.go`）负责查表判定，真正写入统一走 `store.ApplyTransition`。

---

## 6. CAS 专题（重点）

### 6.1 什么是 CAS

CAS = **Compare-And-Swap / Compare-And-Set**，直译“比较并交换”。在这里不是 CPU 指令，而是**数据库层的乐观并发控制**：

> 只有当数据库里这一行的状态仍然等于我读到的“期望状态”时，才把它改成“目标状态”；否则什么都不做。

实现方式是一条**带条件的 UPDATE**：

```sql
UPDATE tasks
SET status = :to, ...
WHERE id = :id AND status = :from;   -- 关键：把“期望状态”放进 WHERE
```

数据库在写锁内原子地完成“比较 + 更新”。应用层通过 `RowsAffected` 判断自己是否赢下这次转移：

- `RowsAffected = 1` → 比较成功，本次转移生效；
- `RowsAffected = 0` → 状态已被别人改掉，本次不动，交由调用方重新判定（幂等 200 / 非法转移 409）。

### 6.2 代码位置

**唯一实现**：`internal/store/tasks.go` 的 `(*DB).ApplyTransition`（约 `:795`）。

```go
func (s *DB) ApplyTransition(ctx context.Context, tr domain.Transition) (bool, error) {
	tx, err := s.db.BeginTx(ctx, nil)       // DSN 带 _txlock=immediate → BEGIN IMMEDIATE
	...
	result, err := tx.ExecContext(ctx,
		`UPDATE tasks SET
		   status      = ?,
		   node_name   = COALESCE(?, node_name),
		   started_at  = COALESCE(?, started_at),
		   finished_at = COALESCE(?, finished_at),
		   fail_reason = COALESCE(?, fail_reason)
		 WHERE id = ? AND status = ?`,      // ← CAS：id + 期望状态
		string(tr.To),                       // 目标状态
		nullableString(tr.NodeName),
		nullableTime(tr.StartedAt),
		nullableTime(tr.FinishedAt),
		nullableString(tr.FailReason),
		tr.TaskID,
		string(tr.From),                     // 期望状态
	)
	...
	affected, err := result.RowsAffected()
	if affected == 0 {
		return false, nil                    // 输掉 CAS：不写事件
	}
	if err := insertTaskEvent(ctx, tx, event); err != nil { ... }
	if err := tx.Commit(); err != nil { ... }
	return true, nil
}
```

### 6.3 是在 SQLite 里执行的吗？

是。`ApplyTransition` 通过 `database/sql` + `modernc.org/sqlite`（纯 Go 驱动）执行到 `data/platform.db`。关键连接参数在 `internal/store/store.go:59`：

```go
dsn := path + "?_pragma=journal_mode(WAL)&_pragma=busy_timeout(5000)&_pragma=foreign_keys(1)&_txlock=immediate"
```

| 参数 | 作用 |
|---|---|
| `journal_mode(WAL)` | 读写不互相阻塞；崩溃恢复用 WAL |
| `busy_timeout(5000)` | 拿不到写锁时最多等 5 秒，而不是立刻 `SQLITE_BUSY` |
| `_txlock=immediate` | 每个 `BeginTx` 发 `BEGIN IMMEDIATE`，**事务一开始就持有写锁**；事务内的“读-判断-写”不会被其他写事务插队 |
| `foreign_keys(1)` | 打开外键约束（`sessions`/`idempotency_keys` 的级联等） |

所以 CAS 生效的层次是：**Go 应用构造条件 UPDATE → SQLite 在写锁内原子执行 → 返回影响行数**。

### 6.4 CAS 在哪些调用点使用

| 调用点 | 文件/函数 | From → To | 触发者 |
|---|---|---|---|
| 调度 | `internal/scheduler/scheduler.go` `RunOnce`（`:93`） | `QUEUED → RUNNING` | 提交/完成/取消后同步调度；启动、executor reconcile |
| 用户完成 | `internal/service/task.go` `userTransition`（`:732`） | `RUNNING → COMPLETED` | 用户/管理员点“完成” |
| 用户取消 | 同上 | `QUEUED → CANCELED` 或 `RUNNING → CANCELED` | 用户/管理员点“取消” |
| 系统完成 | `internal/service/task.go` `CompleteSystem`（`:298`） | `RUNNING → COMPLETED` | executor 到期自动完成 |
| 系统失败 | `internal/service/task.go` `FailSystem`（`:346`） | `RUNNING → COMPLETED` + `fail_reason` | 未来 K8s 失败回写 |

所有状态变更都只能走 `ApplyTransition`；代码里没有别处直接 `UPDATE tasks SET status=...`。

### 6.5 为什么必须用 CAS（不用“先查再改”）

假设两个请求同时完成同一个 RUNNING 任务：

```text
请求 A: SELECT status = RUNNING
请求 B: SELECT status = RUNNING
请求 A: UPDATE ... SET status='COMPLETED' WHERE id=?     -- 成功
请求 B: UPDATE ... SET status='COMPLETED' WHERE id=?     -- 没有 CAS 时也会“成功”
```

没有 CAS 时，B 会再写一次状态、再写一条 `COMPLETED` 事件，甚至再发一次完成通知。加上 `AND status='RUNNING'` 后：

```text
请求 A: UPDATE ... WHERE id=? AND status='RUNNING'  → RowsAffected=1（赢）
请求 B: UPDATE ... WHERE id=? AND status='RUNNING'  → RowsAffected=0（输）
```

B 读到 0 行后重新读当前状态：已是 COMPLETED → 返回 200 幂等；若是 CANCELED → 409。于是：

- **恰好一次**状态转移；
- **恰好一条**事件；
- **恰好一次**完成通知；
- 非法的“完成后取消 / 取消后完成”被状态机 + CAS 共同挡住。

### 6.6 CAS、进程内 mutex、唯一约束的分工

| 机制 | 作用范围 | 防的是什么 | 代码位置 |
|---|---|---|---|
| 进程内 `sync.Mutex` | 一个进程内所有 `RunOnce` | 两个调度轮次同时读同一份空闲量 → 超卖 | `internal/scheduler/scheduler.go` `Scheduler.mu` |
| DB CAS（条件 UPDATE） | 单条任务状态转移 | 并发完成/取消/调度写同一任务 → 重复事件、非法转移 | `internal/store/tasks.go` `ApplyTransition` |
| 唯一约束 `(owner_id, key)` | 提交幂等键 | 同一逻辑提交重复建任务 | `internal/store/migrations/0002_idempotency_keys.sql` |
| `_txlock=immediate` | 写事务 | 幂等创建/注册的“读-判断-写”被并发插队 | `internal/store/store.go` DSN |

一句话：**mutex 保证“同一时刻只有一个调度者在算容量”，CAS 保证“同一任务的状态只被改一次”**。前者是进程内的，后者是数据库层的——所以多副本时 mutex 会失效，CAS 仍然成立。

### 6.7 防超卖到底靠什么

不是单靠 CAS，而是三层一起：

1. **唯一写入口**：只有 scheduler 把任务写成 RUNNING。
2. **单写者**：`RunOnce` 在进程内 mutex 内完成“读空闲量 + 决策 + 写入”，不存在两个调度轮次同时分配。
3. **CAS**：写入时 `WHERE status='QUEUED'`，保证一个在决策后被并发取消的任务不会被写成 RUNNING。

空闲量本身是派生值（`total - SUM(RUNNING)`），不维护 `allocated_gpus` 计数器，所以完成/取消/异常路径都不会“漏减”或“重复减”。

---

## 7. 幂等提交（另一条原子性路径）

`POST /api/tasks` 可带 `Idempotency-Key`。实现不在 `ApplyTransition`，而是**唯一约束 + immediate 事务**：

```sql
-- 0002_idempotency_keys.sql（省略 REFERENCES ... ON DELETE CASCADE）
CREATE TABLE idempotency_keys (
  owner_id     TEXT NOT NULL,
  key          TEXT NOT NULL,
  request_hash TEXT NOT NULL,
  task_id      TEXT NOT NULL,
  created_at   TEXT NOT NULL,
  PRIMARY KEY (owner_id, key)          -- 同一用户同一 key 只能有一条
);
```

`internal/service/task.go` `CreateTaskIdempotent`（`:246` 调用）在 `_txlock=immediate` 事务内：

1. 删除超过 24h 的 key；
2. 查 `(owner_id, key)`：
   - 存在且 `request_hash` 相同 → 返回原任务（`Replayed=true`）；
   - 存在但 hash 不同 → `409 IDEMPOTENCY_KEY_REUSED`；
3. 不存在 → 同一事务内 `INSERT task + INSERT SUBMITTED event + INSERT key`；
4. 万一并发插入撞唯一约束 → 回滚后按已有记录返回（防御性兜底）。

---

## 8. SSE 与完成通知链路

```mermaid
sequenceDiagram
  autonumber
  participant C as 浏览器 EventSource
  participant H as api.sseHandler
  participant HUB as eventhub
  participant S as service（CAS 成功）
  participant N as notifier
  participant DB as store

  C->>H: GET /api/events（携带 cp_session）
  H->>HUB: SubscribeSession(userID, role, sessionTokenHash)
  H-->>C: ": connected"
  S->>DB: ApplyTransition 提交成功
  S->>N: notify hook（CAS 赢家才触发）
  N->>HUB: Publish task.updated（owner）/ cluster.updated（广播）
  HUB-->>H: 按 owner / admin 过滤
  H-->>C: event: task.updated
  Note over C,H: 每 20s 写 ": ping"；每 30s 复核 session；登出 CloseSession 立即断开
  Note over C: 收到事件后重拉快照；另有 10s 轮询兜底
```

设计要点：**SSE 只是加速器，快照才是真相**。前端收到任何事件都重新拉 `GET /api/tasks` 等快照，不做增量合并；断线/丢事件由 10s 轮询兜底。

---

## 9. 重启恢复流程

```mermaid
flowchart TD
  A["进程启动"] --> B["store.Open：打开 SQLite + 按版本执行迁移"]
  B --> C["UpsertNodes：校验新容量 ≥ 当前 RUNNING 占用"]
  C --> D["启动 RunOnce：调度所有 QUEUED"]
  D --> E["启动 executor：首轮 Tick"]
  E --> F{"started_at + duration_sec ≤ now?"}
  F -->|是| G["CompleteSystem：CAS RUNNING→COMPLETED + 重调度"]
  F -->|否| H["保持 RUNNING"]
  G --> I["之后每 1s tick：到期完成 + 调度 reconcile"]
  H --> I
  D --> J["启动 HTTP / SSE / session cleaner"]
```

恢复语义：

- **RUNNING**：节点、`started_at`、`duration_sec` 已持久化 → 重启后仍是 RUNNING。
- **QUEUED**：启动时 `RunOnce` 调度一次。
- **到期任务**：executor 首轮 tick 用 `started_at + duration_sec` 补完成。
- **session**：`sessions` 表持久化，登录态不丢。
- **幂等键**：同 key 重试返回原任务，不重复创建。

---

## 10. 三条不变量与测试映射

| 不变量 | 机制 | 测试 |
|---|---|---|
| 任意节点 `SUM(RUNNING.gpu_count) ≤ total_gpus` | 唯一写入口 + 单写者 mutex + CAS | `TestConcurrentSubmitNoOversubscribe`、`TestRequirementScenario_1/2/3` |
| RUNNING 必有 `node_name` / `started_at`；非 RUNNING 不占资源 | 调度 CAS 同时写字段；空闲量按状态聚合 | `assertRunningInvariants`、恢复测试 |
| 每次状态变更与 `task_events` 在同一事务 | `ApplyTransition` 内 `UPDATE + INSERT event + COMMIT` | `TestConcurrentCompleteSingleTransition`、`TestIdempotentTransitionMatrix` |

核心场景 1–6 的命名测试在 `internal/service/scenario_test.go`：
`TestRequirementScenario_1` ~ `_6`。

---

## 11. 数据与时间约定

- 所有时间统一存 **UTC RFC3339 字符串**（秒精度），排序按字符串即可。
- `tasks.status` 只有 `QUEUED / RUNNING / COMPLETED / CANCELED` 四态，DB `CHECK` 约束兜底。
- 资源占用不存计数器：`free = total - SUM(RUNNING.gpu_count)`，只有一个真相来源。
- 任务事件 `task_events` 与状态变更同事务写入，`actor_id = NULL` 表示系统（executor）。

---

## 12. 文件地图

| 关注点 | 文件 | 关键符号 |
|---|---|---|
| 状态转移 CAS | `internal/store/tasks.go` | `ApplyTransition` |
| SQLite 连接参数 | `internal/store/store.go` | `Open`、`_txlock=immediate` |
| 调度算法 | `internal/scheduler/scheduler.go`、`plan.go` | `RunOnce`、`PlanQueue`、`bestFit` |
| 任务服务/状态机 | `internal/service/task.go` | `SubmitWithIdempotency`、`userTransition`、`CompleteSystem`、`decideTransition` |
| 到期完成 + 调度兜底 | `internal/executor/executor.go` | `Tick`、`Run`、`WithScheduler` |
| SSE 事件总线 | `internal/eventhub/hub.go` | `SubscribeSession`、`CloseSession`、`Publish` |
| 通知/邮件 | `internal/notifier/` | `CompositeNotifier`、`EmailPool` |
| 认证/CSRF/限流 | `internal/middleware/` | `RequireAuth`、`CSRFGuard`、`RateLimit` |
| HTTP 路由 | `internal/api/` | `router.go`、`routes_task.go`、`routes_event.go` |
| 启动装配 | `cmd/server/main.go` | `newTaskRuntimeWithNotifier` |
