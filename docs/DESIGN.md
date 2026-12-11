# CompuPlatform 设计文档（v2 · 已冻结）

> 本文是开发前的决策记录，**已冻结**；代码严格按此实现。
> 文档语言：中文；**代码注释：中文**；标识符：英文。
> 冻结日期：2026-12-06。

---

## 0. 结论先行

| 维度 | 选择 | 一句话理由 |
|---|---|---|
| 运行形态 | **浏览器 Web 应用**，`docker compose up` 后访问 `http://localhost:8080` | 不是桌面 App、不是 CLI；一个容器同时托管 API、SSE 和前端静态页 |
| 后端语言 | Go 1.26 | 与 K8s 生态同语言，并发模型能讲清楚，单二进制 |
| HTTP 框架 | **Gin** | 路由组、JSON 绑定、中间件写法统一；用户选定 |
| 数据库 | SQLite（`modernc.org/sqlite`，纯 Go、无 CGO）+ WAL | 可持久化、可演示重启恢复、无需额外安装 |
| 认证 | 服务端 Session + HttpOnly Cookie + bcrypt | 可服务端强制下线；token 只存哈希，DB 泄露也无法冒用 |
| 调度 | FIFO + 队头预留 + Best-Fit 节点选择 | 行为可预测；队头不被后队延迟，避免队头阻塞 |
| 并发模型 | API 并发 + 调度器串行（进程内互斥）+ DB 事务 CAS | 单写者消除超额分配；CAS 消除重复释放 |
| 前端 | React + TypeScript + Vite，手写 CSS | 单页应用，不需要路由库/状态库/UI 库 |
| 实时更新 | SSE（按用户过滤）+ 前端重拉快照 + 10s 兜底轮询 | 事件只是加速器，快照才是真相 |
| 通知 | 站内弹窗 + 声音 + 浏览器通知 + 可选邮件 | 邮件未配置时自动降级，演示不依赖网络 |
| 执行模拟 | 手动完成 / 定时自动完成**双模式** | 计时从 `started_at` 开始，排队不计入 |
| 多用户 | 完整账号隔离，`USER` / `ADMIN` 两级 | 管理员邀请码在注册时校验 |
| 交付 | Docker Compose 单容器 | 用户选定；风险见 §13 |
| 深入方向 | 选做 A：并发与一致性 | 与必做第 5/6 条同源 |

**直接依赖（后端）**：`gin-gonic/gin`、`modernc.org/sqlite`、`google/uuid`、`golang.org/x/crypto`。
**直接依赖（前端）**：react、react-dom、typescript、vite。无路由库、无状态库、无 UI 库、无 CSS 框架。

---

## 0.1 运行形态

```
docker compose up -d
        │
        ▼
┌─────────────────────────────┐
│ 容器：Go + Gin :8080        │
│  ├─ /api/*       JSON API   │
│  ├─ /api/events  SSE        │
│  └─ /*           React 静态页│
└─────────────────────────────┘
        │
        ▼
浏览器打开 http://localhost:8080
```

- 唯一入口是浏览器链接；不需要安装客户端，也不提供 CLI 作为主要使用方式。
- 前端构建产物由 Go 服务托管，用户不需要再起 Vite。
- README 第一屏必须写清：前置条件（Docker 24+）、启动命令、访问地址、默认管理员邀请码的配置方式。

---

## 1. 需求映射矩阵

### 1.1 核心需求

| 需求 | 实现位置 | 验证方式 |
|---|---|---|
| 提交任务（名称 + GPU 数） | `POST /api/tasks` | `TestSubmitValidation` |
| 任务不跨节点拆分 | 调度器只在"单节点空闲 ≥ 需求"时分配 | `TestNoCrossNodeSplit` |
| 不允许超额分配 | 空闲量由 RUNNING 任务实时聚合 + 调度串行化 | `TestConcurrentSubmitNoOversubscribe` |
| 资源足→RUNNING；不足→QUEUED | 调度器 `RunOnce()` | `TestScenarioThreeTasks` |
| 完成/取消释放资源并重调度 | CAS 状态转移 + 事务提交后立即 `RunOnce()` | `TestReleaseThenReschedule` |
| 查询任务状态 / GPU 使用 | `GET /api/tasks`、`GET /api/nodes` | 接口测试 |
| 四种状态 | 状态机见 §4 | `TestStateMachine` |
| Web 页面五项功能 | 单页仪表盘 | 手工验收清单 |
| 真实 API 交互 | 无任何前端 mock 数据 | 代码审查 |
| 场景 1–6 | 命名为 `TestRequirementScenario_*` | `go test` |
| 重复完成/取消不重复释放 | CAS + 资源量派生 | `TestIdempotentTerminalOps` |
| 非法输入 / 不存在的任务 | 统一错误码 §7.3 | `TestInvalidInput`、`TestTaskNotFound` |
| K8s 设计说明 + YAML | `docs/kubernetes.md` | 文档评审 |
| Git 分支 + PR + README | 8 个 PR，见 §11 | 仓库链接 |
| AI 使用说明 | `docs/ai-usage.md` | 文档评审 |
| 选做 A | §6 + 并发/恢复测试 | 测试报告 |

### 1.2 超出核心需求的主动纳入

| 能力 | 理由 | 成本控制 |
|---|---|---|
| 账号注册/登录/隔离 | 用户要求；平台真实形态 | 范围卡死：无配额、无邮箱验证、无 OAuth |
| 完成通知 | 用户要求；复用已有 SSE | 邮件可选、默认降级 |
| 定时自动完成 | 让演示有"看着跑完"的效果 | 复用同一条 CAS 完成路径 |
| 任务详情抽屉、状态筛选 | 标准档 UI | 落后时按 §13 降级 |

---

## 1.1 任务语义：平台执行任务，而不是把 GPU 租给用户

### 两种模型

| 维度 | 批任务（Job 模型） | 资源租赁（Dev/长租模型） |
|---|---|---|
| 资源归属 | 平台持有，任务结束**自动**回收 | 用户持有，租期到或主动释放 |
| 完成判定 | 进程退出，有明确信号 | 没有"完成"，只有空闲/超时 |
| 调度对象 | 排队中的任务 | 资源申请单 |
| 时长控制 | `max_runtime` + 超时终止 | TTL + 心跳 + 空闲检测 + 抢占 |
| K8s 映射 | Job / CronJob | Pod / Deployment + TTL Controller |
| 典型场景 | 训练、批量推理、CI | Jupyter、调试、常驻服务 |

### 本项目选批任务，理由

1. 需求要求"任务**完成**或取消后释放资源"，状态含 `COMPLETED` —— 只有平台掌握生命周期才有"完成"事件；租赁模型里叫"退还"。
2. "每个任务只能运行在一台节点上"是**工作负载放置约束**，不是 GPU 份额租约。
3. 有排队，调度器才有意义；租赁模式下资源长期被占，问题退化为准入控制。
4. K8s 章节要求"任务转换为 Pod 或 **Job**"，Job 正是 run-to-completion 抽象。

### 关于"使用时长不可控"

这是**租赁模型**的固有缺陷。真实平台做长租必须有三重兜底：TTL、心跳/空闲检测、抢占。批任务模型只需 `max_runtime`（K8s `activeDeadlineSeconds`）。

本项目的 `duration_sec` 就是这一机制的模拟：不填 → 手动完成（模拟任务自行退出）；填了 → 执行器到点回收。

**已知边界**：玩具版本用"手动完成"模拟退出信号，时长仍不可控；真实接入 K8s 后由 Job 状态驱动。真实平台通常三种形态并存（长租 + 批任务 + 常驻），本项目只做批任务，交互式租赁作为 `task.kind` 扩展点。

---

## 2. 系统架构

```
┌──────────────────────────────────────────────────────────────────┐
│                        浏览器（React SPA）                         │
│  登录/注册 │ 提交表单 │ 任务表 │ 节点卡 │ 详情抽屉 │ 通知（弹窗/声音）│
└──────────────┬───────────────────────────────────┬───────────────┘
               │ REST + Cookie                     │ SSE /api/events
┌──────────────▼───────────────────────────────────▼───────────────┐
│                         Go + Gin 单进程                            │
│                                                                   │
│  ┌──────────────┐   ┌──────────────┐   ┌──────────────────────┐   │
│  │ 中间件        │──▶│  api 层      │──▶│  service 层          │   │
│  │ 认证/限流/CSRF│   │ 绑定/校验/错误│   │ 状态机/权限/事务编排  │   │
│  └──────────────┘   └──────────────┘   └───────┬──────────────┘   │
│                                                 │                 │
│  ┌──────────────┐   ┌──────────────┐   ┌────────▼─────────────┐   │
│  │  event hub   │◀──│  notifier    │◀──│  scheduler           │   │
│  │ 按用户过滤SSE │   │ 站内/邮件适配 │   │ 串行 FIFO + Best-Fit │   │
│  └──────────────┘   └──────────────┘   └────────┬─────────────┘   │
│                                                 │                 │
│  ┌──────────────┐                               │                 │
│  │  executor    │ 1s tick 扫到期任务 ────────────┘                 │
│  │ 可替换接口    │──▶ service.Complete(system)                     │
│  └──────────────┘                                                 │
│                                                                   │
│  ┌──────────────────────────────────────────────────────────┐     │
│  │  store 层：唯一接触 SQL；事务、CAS、owner 过滤             │     │
│  └──────────────────────────┬───────────────────────────────┘     │
└─────────────────────────────┼─────────────────────────────────────┘
                              │
                     ┌────────▼────────┐
                     │ SQLite (WAL)    │ data/platform.db
                     └─────────────────┘
```

### 2.1 分层职责

- **middleware**：认证（加载 session → user）、登录/注册限流、Origin/Content-Type 校验。不碰业务。
- **api**：HTTP 编解码、参数形状校验、错误码映射。**不含业务规则**。
- **service**：状态机、权限判断、事务编排、提交后触发调度、完成后触发通知。
- **store**：唯一接触 SQL 的层；所有任务查询强制 owner 过滤（管理员除外）。
- **scheduler**：只决定"谁上哪个节点"，不感知 HTTP 和用户。
- **executor**：`Executor` 接口；当前 `SimulatedExecutor`，未来 `K8sExecutor`。
- **event hub**：SSE 订阅管理，按用户过滤事件。
- **notifier**：`Notifier` 接口；站内（SSE）+ 邮件适配器。

### 2.2 为什么调度器是"同步调用 + 互斥"

- 独立 event loop 会引入"提交返回时还没调度"的时序问题。
- 提交/完成/取消在事务提交后同步调用 `RunOnce()`，由一把 `sync.Mutex` 保护，返回时状态已确定 → **接口可测试、可预测**。
- 相比 channel 事件循环少一层异步、少一类竞态；本项目规模性能绰绰有余。
- 多副本局限与方案见 §6.3。

### 2.3 认证与调度解耦

scheduler 只认任务、节点和 GPU 数，**不认用户**；权限判断全部在 service/api 层完成。这样：
- 调度逻辑可以脱离账号系统单独测试。
- 未来加配额/公平调度时，才在 scheduler 引入 owner 维度，属于明确的扩展点。

---

## 3. 数据模型

```sql
CREATE TABLE users (
  id            TEXT PRIMARY KEY,              -- UUIDv4
  username      TEXT NOT NULL UNIQUE COLLATE NOCASE,
  password_hash TEXT NOT NULL,                 -- bcrypt
  role          TEXT NOT NULL CHECK (role IN ('USER','ADMIN')),
  email         TEXT,                          -- 可空，不验证
  email_notify  INTEGER NOT NULL DEFAULT 0,    -- 0/1
  created_at    TEXT NOT NULL
);

CREATE TABLE sessions (
  token_hash   TEXT PRIMARY KEY,               -- SHA-256(token) 十六进制
  user_id      TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  created_at   TEXT NOT NULL,
  expires_at   TEXT NOT NULL,
  last_seen_at TEXT NOT NULL
);
CREATE INDEX idx_sessions_user ON sessions(user_id);
CREATE INDEX idx_sessions_expires ON sessions(expires_at);

CREATE TABLE nodes (
  name       TEXT PRIMARY KEY,                 -- node-a / node-b
  total_gpus INTEGER NOT NULL CHECK (total_gpus >= 0),
  created_at TEXT NOT NULL
);

CREATE TABLE tasks (
  id           TEXT PRIMARY KEY,               -- UUIDv4
  owner_id     TEXT NOT NULL REFERENCES users(id),
  name         TEXT NOT NULL,
  gpu_count    INTEGER NOT NULL CHECK (gpu_count > 0),
  status       TEXT NOT NULL CHECK (status IN ('QUEUED','RUNNING','COMPLETED','CANCELED')),
  node_name    TEXT REFERENCES nodes(name),
  duration_sec INTEGER,                        -- NULL = 只能手动完成
  created_at   TEXT NOT NULL,
  started_at   TEXT,
  finished_at  TEXT,
  fail_reason  TEXT
);
CREATE INDEX idx_tasks_owner_status_created ON tasks(owner_id, status, created_at, id);
CREATE INDEX idx_tasks_status_created ON tasks(status, created_at, id);
-- 0003：历史分页与“最近终态”快照
CREATE INDEX idx_tasks_created ON tasks(created_at DESC, id DESC);
CREATE INDEX idx_tasks_owner_created ON tasks(owner_id, created_at DESC, id DESC);
CREATE INDEX idx_tasks_terminal_finished
  ON tasks(COALESCE(finished_at, created_at) DESC, id DESC)
  WHERE status IN ('COMPLETED','CANCELED');
CREATE INDEX idx_tasks_owner_terminal_finished
  ON tasks(owner_id, COALESCE(finished_at, created_at) DESC, id DESC)
  WHERE status IN ('COMPLETED','CANCELED');
-- 不建 (node_name,status)：50 万行实测会让运行任务名查询从 30ms 变 70ms，
-- 节点聚合只快约 10%；planner 已能用现有 status 索引/自动索引。

CREATE TABLE task_events (
  id         INTEGER PRIMARY KEY AUTOINCREMENT,
  task_id    TEXT NOT NULL REFERENCES tasks(id),
  actor_id   TEXT REFERENCES users(id),        -- NULL = 系统（executor）
  type       TEXT NOT NULL,                    -- SUBMITTED/SCHEDULED/COMPLETED/CANCELED
  detail     TEXT,
  created_at TEXT NOT NULL
);
CREATE INDEX idx_task_events_task ON task_events(task_id, id);

CREATE TABLE schema_migrations (
  version    INTEGER PRIMARY KEY,
  applied_at TEXT NOT NULL
);
```

### 3.1 关键决策：**不维护 `allocated_gpus` 计数器**

节点使用量 = `SELECT COALESCE(SUM(gpu_count),0) FROM tasks WHERE node_name=? AND status='RUNNING'`。

- 计数器需要在分配、完成、取消、异常四条路径手工维护，漏一处就永久泄漏。
- 派生值只有一个真相来源，**重复完成/取消在数据层就不可能重复释放**。
- 代价是多一次聚合查询；节点数 ≤ 几十、任务数 ≤ 万级，SQLite 上可忽略。

### 3.2 时间

统一存 UTC RFC3339 字符串，前端本地化显示。排序按字符串即可保证正确。

### 3.3 认证数据

- `password_hash`：bcrypt（默认 cost 12，测试用 4，通过配置注入）。
- session token：32 字节 `crypto/rand`，HTTP 只下发原文；DB 只存 SHA-256 哈希。
- 会话过期：默认 7 天绝对过期，不做滑动续期（简单、可预测、可讲解）。
- 服务重启：session 表持久化，登录态不丢——这也是演示"重启恢复"的一部分。

### 3.4 节点配置与迁移

- 节点通过环境变量 `GPU_NODES=node-a:4,node-b:2` 配置，启动时 upsert 到 `nodes`。
- **保护性检查**：若某节点新的 `total_gpus` 小于当前 RUNNING 任务占用，拒绝启动并打印明确错误，防止启动即违反不变量。
- 迁移：`internal/store/migrations/*.sql` 内嵌，按 `schema_migrations` 顺序执行。

### 3.5 提交幂等键

- `idempotency_keys(owner_id, key, request_hash, task_id, created_at)`，主键 `(owner_id, key)`。
- 与任务创建同事务写入；同 key 同 `request_hash` 返回原任务，同 key 不同 hash 返回 409。
- TTL 24 小时，创建时懒清理；key 由客户端为“一次逻辑提交”生成，重试复用。

---

## 4. 状态机

```
           submit                capacity ok
  (none) ─────────▶ QUEUED ─────────────────▶ RUNNING
                     │                          │    │
                     │ cancel                   │    │ complete / cancel
                     ▼                          ▼    ▼
                  CANCELED ◀──────────────── COMPLETED / CANCELED
```

### 4.1 转移表

| 当前状态 | complete | cancel |
|---|---|---|
| QUEUED | **409** `INVALID_TRANSITION` | 200 → CANCELED（不涉及释放） |
| RUNNING | 200 → COMPLETED，释放资源 | 200 → CANCELED，释放资源 |
| COMPLETED | **200 幂等**，无副作用 | **409** `INVALID_TRANSITION` |
| CANCELED | **409** `INVALID_TRANSITION` | **200 幂等**，无副作用 |

### 4.2 原子转移（防重复释放的核心）

```sql
UPDATE tasks SET status=?, finished_at=?, fail_reason=COALESCE(?, fail_reason)
WHERE id=? AND status='RUNNING';
```

- `RowsAffected = 1`：本次真的完成了转移，才写事件、才触发调度、才发通知。
- `RowsAffected = 0`：状态已被并发改掉。读回当前状态，按转移表返回 200（幂等）或 409。
- `fail_reason` 只在真实工作负载失败（`RUNNING → COMPLETED` 且带原因）时写入；
  成功/取消传 `NULL`，`COALESCE` 保证不清空已有值。
- 释放不是显式操作，而是"状态变为非 RUNNING 后聚合值自然减少" → **两条完成请求同时到达也只有一条 UPDATE 成功**。

### 4.3 操作人与权限

- 普通用户只能操作 `owner_id = 自己` 的任务；越权访问返回 **404**（不暴露任务是否存在）。
- 管理员可操作全部任务，事件 `actor_id` 记录操作人。
- executor 自动完成时 `actor_id = NULL`，事件 detail 标注 `system`。

---

## 5. 调度算法

### 5.1 规则

1. 取所有 `QUEUED`，按 `(created_at, id)` 升序。
2. 依次处理；**队头放不下时不再结束本轮**，而是把它记为“受保护队头”。
3. 队头放得下时，候选节点 = `free_gpus(node) >= task.gpu_count`。
4. 队头放不下时，后队候选节点 = **总容量小于队头需求的节点**（这些节点永远放不下队头，回填不会延迟它）；总容量 >= 队头需求的节点本轮保留给队头。
5. Best-Fit：选 `free_gpus` 最小的候选；并列按节点名升序，保证确定性。
6. 分配：`UPDATE tasks SET status='RUNNING', node_name=?, started_at=? WHERE id=? AND status='QUEUED'`。
7. 每分配一个，更新本轮内存视图中的空闲量；事务结束前统一落库。
8. 重复直到遍历完队列；受保护队头在容量释放后由下一轮调度。

复杂度 `O(Q × N)`。

### 5.2 为什么是 Best-Fit

- 场景 2：2-GPU 任务在 node-a(4 空闲) 与 node-b(2 空闲) 之间，Best-Fit 精确落到 node-b，保留 node-a 的大块资源。
- First-Fit/Worst-Fit 会先占 node-a，使后续 4-GPU 任务无处可放，碎片率上升。
- 代价：倾向填满节点，可能限制未来大任务——在文档中承认。

### 5.3 为什么允许跳过队头 + 队头预留

- 严格 FIFO 的已知代价是队头阻塞：队头是 4-GPU 任务时，后面能放下的小任务也必须等，造成 GPU 空闲。
- 现在的规则：队头放不下时，后队只能使用**总容量小于队头需求**的节点（这些节点永远放不下队头），因此回填不会延迟队头。
- 队头放得下时仍按 FIFO 先于后队分配；保留顺序的确定性。
- 代价：总容量 >= 队头需求的节点会被预留，可能暂时空转；大任务仍可能因真实容量不足等待，但不会被后队占用预留节点。
- **不做抢占式 MLFQ/时间片**：GPU 批任务不可中断，抢占意味着杀任务或丢进度，超出当前语义。

### 5.4 扩展点（不做，只写文档）

- 优先级：排序键改为 `priority DESC, created_at ASC`。
- aging / HRRN：等待越久提升优先级；当前只做队头预留，不做优先级。
- 每用户配额：在候选节点筛选前加入 owner 维度，配合 `users` 表配额字段。

---

## 6. 并发与一致性（选做 A）

### 6.1 单进程内如何保证不超额分配

```
handler ──▶ service ──▶ tx(写任务状态) ──▶ commit ──▶ sched.RunOnce() [Mutex]
```

- 调度决策与分配写入在同一把互斥锁内，同一进程不可能并发调度。
- 空闲量在锁内从 RUNNING 任务聚合，不存在"读到过期空闲量"的窗口。
- 并发提交 1000 个任务也不会出现 `used > total`。

### 6.2 证明方式

- `TestConcurrentSubmitNoOversubscribe`：200 个 goroutine、多个用户，各提交 1-GPU 任务（集群共 6 卡），断言 RUNNING 的 GPU 总和 ≤ 6，且 QUEUED + RUNNING = 200。
- `go test -race ./...` 全绿。

### 6.3 多副本会怎样 / 怎么做（**只设计不实现**）

- 问题：两个进程各持一把**进程内** mutex，互不感知 → 可能同时认为同一节点有空闲。
- 方案一：`scheduler_leases` 表，副本用 CAS 抢租约并续约，只有持租约者执行 `RunOnce()`。
- 方案二：换 Postgres，`BEGIN; SELECT ... FOR UPDATE SKIP LOCKED;` 把"取队头 + 选节点 + 写入"放进可串行化事务。
- 方案三：K8s `coordination.k8s.io/v1 Lease` 做 leader election。
- 无论哪种，**状态转移的 CAS 不变**，所以重复释放依然不可能；多副本真正要解决的是**容量判断的串行化**。

### 6.4 重启恢复

- `RUNNING`：节点、`started_at`、`duration_sec` 已持久化 → 重启后仍是 RUNNING。
- `QUEUED`：启动时调用一次 `RunOnce()`。
- 自动完成：executor 用 `started_at + duration_sec` 判断到期，重启后第一次 tick 补完成（最多延迟 1s）。
- session：持久化，登录态不丢。
- 提交幂等：客户端可为 `POST /api/tasks` 带 `Idempotency-Key`；服务端用 `idempotency_keys(owner_id, key)` 唯一约束去重。同 key 重试返回原任务，不重复创建；同 key 不同请求返回 409。
- 明确损失：崩溃瞬间的 HTTP 请求失败，客户端需重试；写操作是事务 + CAS，重试安全；不带幂等键的旧客户端仍可能在网络重试时创建重复任务。

### 6.5 三条不变量（测试用 SQL 断言）

1. 对任意节点：`SUM(RUNNING.gpu_count) ≤ total_gpus`。
2. RUNNING 任务必有 `node_name` 与 `started_at`；非 RUNNING 不占资源。
3. 每次状态变更与对应 `task_events` 写入在同一事务内。

---

## 7. API 契约

统一前缀 `/api`；除注册/登录/healthz 外都需要 session cookie。

### 7.1 认证

| 方法 | 路径 | 说明 |
|---|---|---|
| POST | `/api/auth/register` | `{username,password,email?,admin_invite_code?}` → 201，自动登录 |
| POST | `/api/auth/login` | `{username,password}` → 200 + Set-Cookie |
| POST | `/api/auth/logout` | 删除 session，清 cookie → 204 |
| GET | `/api/auth/me` | 当前用户 `{id,username,role,email,email_notify}` |
| PATCH | `/api/auth/me` | `{email?,email_notify?}` → 200 |

注册规则：
- `username` 3–32 字符，`[a-zA-Z0-9_]`，唯一（大小写不敏感）。
- `password` 8–72 字节（bcrypt 上限）。
- `email` 可空；填了做基本格式校验，**不发送验证邮件**。
- `admin_invite_code` 与 `ADMIN_INVITE_CODE` 用 `subtle.ConstantTimeCompare` 比较；未配置该环境变量时任何注册都只能是 `USER`。

Session：
- Cookie 名 `cp_session`，`HttpOnly`、`SameSite=Lax`、`Path=/`、`Max-Age=7d`；`COOKIE_SECURE=true` 时加 `Secure`。
- 服务端只存 token 的 SHA-256。
- 注销/过期：401 `UNAUTHORIZED`，前端跳登录页。

CSRF：
- `SameSite=Lax` + 所有写接口校验 `Origin`（允许同源或配置的 `PUBLIC_ORIGIN`）+ 要求 `Content-Type: application/json`。
- 不实现双重 CSRF token（已评估，收益低）。

限流（内存令牌桶，单进程）：
- 登录：5 次/分钟/IP；注册：3 次/分钟/IP；超限 429 + `Retry-After`。

### 7.2 业务接口

| 方法 | 路径 | 说明 |
|---|---|---|
| GET | `/api/healthz` | 公开；DB ping |
| GET | `/api/nodes` | 节点列表；普通用户只见占用数，管理员额外见 `running_tasks` 名称 |
| GET | `/api/cluster` | 汇总：总量/已用/空闲/排队数/运行数 |
| POST | `/api/tasks` | `{name, gpu_count, duration_sec?}` → 201；可选 `Idempotency-Key` 头，重放返回 200 |
| GET | `/api/tasks` | 快照：全部 QUEUED/RUNNING + 最近 100 条终态；`?scope=mine\|all`（管理员） |
| GET | `/api/tasks/history` | 历史分页：`status/q/limit/offset/sort/order/scope` → `{tasks,total,limit,offset}` |
| GET | `/api/tasks/summary` | 各状态任务数：`{queued,running,completed,canceled,total}`；支持 `scope` |
| GET | `/api/tasks/{id}` | 单个任务 + `events` 时间线；越权 404 |
| POST | `/api/tasks/{id}/complete` | 幂等语义见 §4 |
| POST | `/api/tasks/{id}/cancel` | 幂等语义见 §4 |
| GET | `/api/users` | 管理员只读用户目录（含 `email` / `email_notify`）；普通用户 403 |
| GET | `/api/events` | SSE，需登录；事件按 owner 过滤 |

SSE 事件：
- `task.updated`：`{id,name,gpu_count,status,node_name,owner_id}`，仅发给 owner 与管理员。
- `cluster.updated`：`{queued,running,used_gpus,total_gpus}`，发给全部登录用户。
- 心跳：每 20s 发送注释行 `: ping`。

### 7.3 校验规则

- `name`：trim 后 1–64 字符。
- `gpu_count`：整数，`1 ≤ gpu_count ≤ max(total_gpus)`，否则 400 `INVALID_GPU_COUNT`（超过最大单节点容量永远无法调度，应尽早拒绝）。
- `duration_sec`：可选，`1 ≤ d ≤ 86400`。
- 不存在的任务 / 他人任务：404 `TASK_NOT_FOUND`。

### 7.4 错误码

| HTTP | code | 场景 |
|---|---|---|
| 400 | `INVALID_JSON` | 请求体不是合法 JSON |
| 400 | `INVALID_NAME` / `INVALID_GPU_COUNT` / `INVALID_DURATION` / `INVALID_EMAIL` | 字段校验失败 |
| 400 | `INVALID_INVITE_CODE` | 管理员邀请码错误 |
| 400 | `INVALID_IDEMPOTENCY_KEY` | `Idempotency-Key` 格式非法（1–64 位 URL 安全字符） |
| 401 | `UNAUTHORIZED` | 未登录 / session 过期 |
| 401 | `INVALID_CREDENTIALS` | 用户名或密码错误（不区分哪个错） |
| 403 | `INVALID_ORIGIN` | Origin/Content-Type 校验失败 |
| 403 | `FORBIDDEN` | 需要管理员权限 |
| 404 | `TASK_NOT_FOUND` | 不存在或无权访问 |
| 409 | `USERNAME_TAKEN` | 用户名重复 |
| 409 | `INVALID_TRANSITION` | 非法状态转移 |
| 409 | `IDEMPOTENCY_KEY_REUSED` | 同一幂等键对应了不同的请求 |
| 413 | `PAYLOAD_TOO_LARGE` | 请求体超过 1 MiB |
| 429 | `RATE_LIMITED` | 触发限流 |
| 500 | `INTERNAL` | 兜底；日志记录 request id |

错误体统一：

```json
{ "error": { "code": "INVALID_GPU_COUNT", "message": "GPU 数量必须在 1 到 4 之间" } }
```

请求体上限 1 MiB；服务端设置 `ReadHeaderTimeout`、`ReadTimeout` 与 `IdleTimeout`，不设 `WriteTimeout`（SSE 长连接由 handler 逐帧控制）。
所有响应附带 `X-Content-Type-Options: nosniff`、`X-Frame-Options: DENY`、`Referrer-Policy: no-referrer` 与 `Permissions-Policy`；`COOKIE_SECURE=true` 或直连 TLS 时附带 HSTS。
限流默认只信任 TCP 对端地址；配置 `TRUSTED_PROXIES` 后，仅来自受信网段的请求才解析 `X-Forwarded-For` 的最右未受信地址。

### 7.5 权限与可见性

| 资源 | 普通用户 | 管理员 |
|---|---|---|
| 自己的任务 | 查看/提交/完成/取消 | 同左 |
| 他人任务 | 404 | 查看/完成/取消 |
| 节点卡片 | 总量/已用/空闲（无任务名） | 额外显示 RUNNING 任务名 |
| 集群汇总 | 可见 | 可见 |
| 自己的邮箱 | 查看 / 修改 | 查看 / 修改 |
| 所有人的邮箱 | 不可见 | 通过 `GET /api/users` 只读查看 |
| SSE | 仅自己任务 + 集群汇总 | 全部任务 |

---

## 8. 前端设计

### 8.1 页面

未登录：登录 / 注册切换（注册表单含可选的"管理员邀请码"）。

登录后单页仪表盘：
1. **顶栏**：用户名、角色徽章、账户设置、登出；声音/浏览器通知开关；管理员额外有“管理”按钮。
2. **KPI**：总 GPU / 已用 / 空闲 / 排队数。
3. **节点卡片**：≤8 个节点时全部展示；更多时主页面显示“概览 + 最多 6 个重点节点”，全部节点在弹窗表格中查看（搜索/排序/分页）；管理员任务名只在弹窗/详情中出现。
4. **提交表单**：名称、GPU 数、可选运行时长（秒）。
5. **任务表格**：名称、GPU、状态徽章、节点、提交时间、运行时长、操作按钮；状态标签页（默认“进行中”）、按时间排序。
6. **详情抽屉**：完整字段 + `task_events` 时间线（谁在何时做了什么）。
7. **账户设置弹窗**：查看/修改自己的邮箱，开启邮件通知。
8. **管理员用户目录（只读）**：用户名、角色、邮箱、邮件开关、注册时间；不展示在任务页。

无路由库：`view = 'login' | 'register' | 'app'` 条件渲染。

### 8.2 数据流

- 首次加载 `GET /api/auth/me`；401 → 登录页。
- 并行拉 `/api/tasks`（快照）、`/api/tasks/summary`、`/api/nodes`、`/api/cluster`。
- 终态/全部标签按需请求 `/api/tasks/history`；进行中类标签在快照上做客户端过滤与排序。
- 快照包含全部 active + 最近 100 条终态（按 `finished_at` 选取），保证完成提醒的 diff 不丢。
- 管理员可切换“我的任务/全部任务”；普通用户始终只看自己。
- QUEUED 任务附带 `queue_position/queue_reason/queue_reserved_nodes/queue_shortfall`，由调度器同一套 `PlanQueue` 计算。
- 订阅 `EventSource('/api/events')`（同源自动带 cookie）；收到事件后**重新拉快照**，不做增量合并。
- 每 10s 轮询兜底，处理 SSE 断线/丢事件。
- 操作按钮请求期间禁用；失败 Toast 显示后端 `message`；401 统一跳登录。

### 8.3 执行过程的展示

- RUNNING 行显示"已运行 12s"：前端本地每秒 tick，不请求后端。
- 有 `duration_sec` 时显示进度条 = `(now - started_at) / duration_sec`，到 100% 后等待 SSE 事件切状态。

### 8.4 完成通知

触发链路：状态转移成功（CAS `RowsAffected=1`）→ 写事件 → 通知器 → SSE `task.updated` → 前端。

前端表现：
- 页面**可见**：弹出完成提示 + 播放提示音（WebAudio 合成，首次用户手势解锁 AudioContext）。
- 页面**不可见**：`Notification` API 发系统通知（需用户点开关并授权）。
- 前端用"上一次快照里非 COMPLETED → 本次 COMPLETED"的 diff 判断，避免重复刷新导致重复提醒。
- 声音/浏览器通知开关存 `localStorage`。

邮件（可选）：
- 用户在“账户设置”里填邮箱并开启 `email_notify`；普通用户只能看到自己的邮箱。
- 管理员通过顶栏“管理”按钮只读查看所有人的邮箱（`GET /api/users`），不展示在任务页。
- **只通知任务 owner**：管理员完成他人任务时，邮件发给 owner；管理员不会收到他人任务的完成邮件。
- SMTP 配置齐全才发送；未配置自动跳过；`SMTP_HOST=log` 时把邮件写入服务端日志（测试用）。
- `SMTP_TLS` 支持 `auto|starttls|implicit|none`；真实服务商通常 587 STARTTLS 或 465 隐式 TLS。
- 异步发送：固定 worker（默认 4）+ 有界队列（默认 256）；队列满直接丢弃并记日志，单封超时 5s，失败只记日志，**不影响 API 响应**。
- 关闭时先停止接收新任务，再在 5s 内排空队列；重启不补发历史邮件。

### 8.5 可观测性

- **request id**：每个响应带 `X-Request-ID`；客户端传入的合法值（8–64 位 URL 安全字符）会复用，否则服务端生成。错误体附带 `request_id`。
- **结构化日志**：默认 JSON，`LOG_FORMAT=text` 可切。访问日志字段：`request_id/method/route/path/status/latency_ms/bytes/user_id/client_ip/error_code`；`route` 使用路由模板，避免高基数。
- **Prometheus**：`METRICS_ADDR` 为空时关闭；开启后独立端口提供 `/metrics`，不复用主 API 鉴权。
  - HTTP：`cp_http_requests_total`、`cp_http_request_duration_seconds`、`cp_http_in_flight`
  - 任务：`cp_tasks_submitted_total`、`cp_tasks_completed_total`、`cp_tasks_canceled_total`、`cp_tasks_failed_total`
  - 资源：`cp_queue_depth`、`cp_running_tasks`、`cp_gpu_used`、`cp_gpu_total`（抓取时读库）
  - 调度/通知：`cp_scheduler_duration_seconds`、`cp_email_enqueued_total`、`cp_email_sent_total{result}`、`cp_email_dropped_total`、`cp_sse_connections`
- 指标不包含 task id、user id 等高基数 label；SSE 只计请求数，不计入延迟直方图。
- **最多一次**（不重试），文档写明；幂等依赖 CAS，重复完成不会发第二封。

---

## 9. 测试策略

全部 Go 标准 `testing`，不引入第三方断言库。

| 层级 | 测试文件 | 覆盖 |
|---|---|---|
| 单元 | `internal/scheduler/scheduler_test.go` | Best-Fit、tie-break、不跨节点、队头预留回填 |
| 单元 | `internal/service/statemachine_test.go` | 8 种状态×操作组合 |
| 集成 | `internal/service/scenario_test.go` | 核心场景 1–6 逐条命名 |
| 集成 | `internal/api/auth_test.go` | 注册/登录/登出、重名、弱密码、邀请码、Cookie 属性、限流 |
| 集成 | `internal/api/isolation_test.go` | 跨用户 404、管理员全量、节点任务名可见性 |
| 并发 | `internal/service/concurrency_test.go` | 200 并发多用户提交不超卖；并发完成只释放一次 |
| 幂等 | 同上 | 重复完成/取消返回码与 GPU 占用 |
| 恢复 | `internal/service/recovery_test.go` | 重开 DB：RUNNING 保留、QUEUED 被调度、到期任务补完成、session 保留 |
| 通知 | `internal/service/notifier_test.go` | 每个完成任务恰好一次通知；取消不通知；重复完成不重发 |
| 邮件 | `internal/notifier/smtp_test.go`、`pool_test.go` | fake SMTP（明文/STARTTLS/隐式 TLS/认证失败/超时）；队列满丢弃与关闭排空 |
| 存储 | `internal/store/*_test.go` | 迁移/索引、查询计划、分页/搜索/排序、错误与非法数据分支 |
| 中间件 | `internal/middleware/*_test.go` | request id、访问日志、安全头、请求体上限、可信代理、限流有界化 |
| 执行器 | `internal/executor/executor_test.go` | FakeClock 驱动，不 sleep |
| 时钟 | `internal/clock` | `Clock` 接口 + `FakeClock` |
| 前端纯函数 | `web/src/lib/*.test.ts` | Vitest：过滤/排序/搜索/进度/校验/节点汇总 |
| 前端 E2E | `web/e2e/main-flow.spec.ts` | Playwright：注册→提交→自动完成→节点弹窗 |
| 手工 | `docs/manual-test.md` | 全链路验收清单 |

- bcrypt 测试成本通过 `BCRYPT_COST=4` 注入。
- 覆盖率目标：`store`、`scheduler`、`service` ≥ 85%；跨包去重口径当前为 store 85.0% / service 86.0% / scheduler 96.7% / notifier 87.6%。CI 只报告、不阻断。
- **`go test -race ./...` 必须通过。**
- CI 还执行 `gofmt -l`、staticcheck、govulncheck、Docker 构建与 compose 冒烟；终端 E2E 本地执行，不进 PR 门禁。
- 测试基建：`internal/testutil` 提供临时库、测试 Router、登录辅助，后续任务只读不改。
- **任务完成定义**：`make check`（build + vet + 全量 test）通过，且本任务新增用例齐全；只跑自己包的测试视为假绿。测试随 `main` 累积，不重写；旧测试因行为变更失败时，在同一 PR 更新并说明原因。详见 `docs/TASKS.md` §4。

---

## 10. Kubernetes 设计（写入 `docs/kubernetes.md`）

1. **任务 → Job**：run-to-completion 用 `batch/v1 Job`；常驻服务才用 Deployment；每个 GPU 任务一个 Pod，不跨 Pod 拆分。
2. **GPU 声明**：`resources.limits["nvidia.com/gpu"] = N`（扩展资源只写 limits）；依赖 NVIDIA device-plugin；不支持小数卡（MIG/时间片另说）。
3. **Pending 排查**：`kubectl describe pod` 看 Events（GPU 不足、device-plugin 未就绪、taint/toleration、affinity、ResourceQuota、镜像拉取、PVC），再 `kubectl describe node` 看 Allocatable/Allocated。
4. **真实状态**：client-go informer list-watch Job/Pod；Pending→调度中、Running→RUNNING、Succeeded→COMPLETED、Failed→COMPLETED(fail_reason)；用 label `platform/task-id`、`platform/user-id` 关联。
5. **分工**：本平台调度器负责**准入与排队**（配额、优先级、整节点装箱）；kube-scheduler 负责**节点绑定**。生产可用 Volcano/Kueue 承担前者。
6. **多用户映射（扩展）**：每用户一个 Namespace + `ResourceQuota`，可作为配额方案的落点。
7. **迁移路径**：`Executor` 接口不变，新增 `K8sExecutor.Start()` 创建 Job、`Stop()` 删除 Job；状态回写由 informer 驱动。失败回写复用与 `CompleteSystem` 同构的 `FailSystem`，通过 `Transition.FailReason` 写入原因（§4.2）。

附一段可 `kubectl apply --dry-run=client` 的 Job YAML（4 卡任务示例）。

---

## 11. Git 流程

- 仓库：`github.com/Liyu199808/compu-platform`（公开）。
- 主分支 `main`；每个里程碑一个 feature 分支 + PR；PR 描述含"改了什么/怎么验证/风险"。
- Conventional Commits（`feat:`, `fix:`, `test:`, `docs:`, `chore:`）。
- 提交署名：`Co-Authored-By: Claude Code`（与 AI 使用说明一致）。

| # | 分支 | 内容 |
|---|---|---|
| 1 | `feat/project-skeleton` | 目录、配置、迁移、healthz、Gin 骨架 |
| 2 | `feat/auth-accounts` | 注册/登录/session/邀请码/限流 + 测试 |
| 3 | `feat/task-api-isolation` | 任务 API、校验、owner 隔离 + 测试 |
| 4 | `feat/scheduler-fifo-bestfit` | 调度器、状态机、场景 1–6 + 测试 |
| 5 | `feat/concurrency-idempotency` | 并发/幂等/恢复 + race |
| 6 | `feat/web-ui` | 登录、仪表盘、详情抽屉、筛选 |
| 7 | `feat/sse-notifications` | SSE 过滤、通知、邮件适配、Docker |
| 8 | `docs/k8s-readme-ai` | K8s 文档、README、AI 说明、截图 |

最后打 tag `v1.0.0`。

---

## 12. AI 使用说明（`docs/ai-usage.md` 提纲）

1. **工具**：Claude Code（需求拆解、方案对比、代码、测试、文档）。
2. **协助范围**：架构方案对比、Go/React 代码、测试用例、K8s 文档初稿、本设计文档。
3. **发现并否决的 AI 方案**（要写具体例子）：
   - 建议用 `nodes.allocated_gpus` 计数器 → 完成/取消两条路径都要减，崩溃或重复请求会泄漏/负数 → 改为从 RUNNING 任务聚合派生。
   - 建议 Redis + 分布式锁 → 当前需求明确不要求，单进程下是纯负担 → 进程内互斥 + 文档说明多副本方案。
   - 建议调度器用独立 goroutine + channel → 提交响应与调度完成有时序差，测试不稳定 → 同步 `RunOnce()` + Mutex。
   - 建议 JWT 存 localStorage → XSS 可窃取、登出无法立即生效 → 服务端 session + HttpOnly Cookie。
   - 建议做 Web Push → 需 VAPID/SW/HTTPS，投入大且页面关闭本就不保证送达 → 只做浏览器通知 + 可选邮件。
   - 建议严格 FIFO → 队头阻塞会让能跑的小任务空等 → FIFO + 队头预留 + Best-Fit。
   - 建议只做单用户最小闭环 → 与真实平台形态不符 → 邮件通知、管理员全量任务管理、取消/查看等纳入范围。
4. **正确性保障**：每条断言对应测试；`go test -race`；手工复现场景 1–6；逐文件讲解记录（`docs/walkthrough.md`）。

---

## 13. 风险与明确不做

| 项 | 状态 | 说明 |
|---|---|---|
| 只提供 Docker 启动 | **风险** | 没有 Docker 时无法运行；README 顶部标注前置条件 |
| 7 天无缓冲 | **风险** | 落后时降级：邮件 → 详情抽屉 → 浏览器通知 |
| 无每用户 GPU 配额 | 不做 | 一个用户可占满集群；文档写明扩展点（§5.4、§10.6） |
| 无邮箱验证/找回密码/OAuth | 不做 | 注册即用；邮箱仅用于通知 |
| 无 Web Push | 不做 | 页面关闭后不保证收到 |
| 邮件最多一次、无重试 | 已知限制 | 失败只记日志，不影响任务 |
| 多副本真实运行 | 不做 | 仅设计说明 §6.3 |
| 真实 GPU / K8s 部署 | 不做 | 当前需求不要求；提供设计 + YAML |
| 提交幂等键 | 已实现 | `Idempotency-Key` + `(owner_id, key)` 唯一约束；不带 key 的旧客户端仍可能重复 |
| 管理员用户目录 | 已实现，只读 | 管理员可看所有人的邮箱；不做改邮箱/改角色/重置密码 |
| 前端自动化测试 | 不做 | 以手工验收清单替代 |
| 手动机型时长不可控 | 模拟器局限 | 真实系统由 Job 状态 + `max_runtime` 驱动 |
| 详情抽屉/筛选/截图 | 标准档 | 落后时优先降级 |

---

## 14. 七天计划与每日验收

> 详细任务卡、依赖图、文件所有权、worktree 并行手册见 **`docs/TASKS.md`**；本节只保留日历视图。

| 天 | 交付（任务编号见 TASKS.md） | 你必须能回答的问题 |
|---|---|---|
| D1 | T0 骨架、配置、迁移、healthz、Gin 路由 | 表结构为什么这么设计？为什么用 Gin？ |
| D2 | T1 认证；并行 T2 调度器/执行器、T9a K8s 文档 | 为什么 session 不存原文？CSRF 怎么防？ |
| D3 | T4 任务 API + 隔离；并行 T3 前端骨架、T8 Docker | 为什么越权返回 404 而不是 403？ |
| D4 | T5 仪表盘；并行 T6 SSE/通知、T4b 并发测试 | 为什么 Best-Fit？两条完成请求同时到达会怎样？ |
| D5 | T7 前端通知；并行 T11 CI、补集成测试 | 前端状态从哪来？SSE 丢事件怎么办？ |
| D6 | T9b README/AI/截图 + 集成修复 | 通知为什么不会重复发？重启后状态怎么恢复？ |
| D7 | T10 集成加固、清洁复现、tag v1.0.0 | 现场加"优先级调度"改哪几个文件？ |

每天结束留 30–60 分钟：逐文件讲核心代码，用 §15 自测，答不上来的当天补。

---

## 15. 关键设计问答

1. 为什么用 Gin？如果不用框架会怎么写？
2. 为什么不用 Redis / 消息队列 / 分布式锁？
3. 两个请求同时提交，会不会超卖？靠什么保证？
4. 为什么资源占用是"算出来"的，而不是存一个计数器？
5. 重复点完成，GPU 会不会被释放两次？
6. 为什么 FIFO 不回填？吞吐损失多大？怎么改？
7. 服务重启后，RUNNING / QUEUED / session 分别怎么处理？
8. SQLite 能扛住并发写吗？WAL 和 busy_timeout 起什么作用？
9. 多副本部署时，你的方案哪里会坏？怎么修？
10. 为什么调度器是同步调用而不是独立 goroutine？
11. SSE 丢事件怎么办？为什么前端还要轮询？
12. 为什么 session 存哈希？Cookie 为什么要 HttpOnly / SameSite？
13. CSRF 是怎么防的？为什么不用双重 token？
14. 为什么越权访问返回 404？管理员越权怎么处理？
15. bcrypt 的 cost 怎么选？登录时为什么要做时序防护？
16. 邀请码怎么比较？为什么不能有默认值？
17. SSE 怎么保证不把别人的任务推给我？
18. 通知为什么不会重复发？邮件失败了怎么办？
19. 这套模拟调度和 kube-scheduler 是什么关系？
20. 现在要加"每用户 GPU 配额"，改哪几个文件？

---

## 16. 冻结决策清单

| # | 决策 | 结论 |
|---|---|---|
| 1 | 技术栈 | Go + Gin 后端，React + TS 前端 |
| 2 | 存储 | SQLite（纯 Go 驱动）+ WAL |
| 3 | 调度 | FIFO + 队头预留 + Best-Fit |
| 4 | 执行模拟 | 手动 + 定时双模式，从 `started_at` 计时 |
| 5 | 实时 | SSE + 快照重拉 + 10s 轮询 |
| 6 | 交付 | 仅 Docker Compose，浏览器访问 |
| 7 | 深入方向 | A：并发与一致性 |
| 8 | 状态操作语义 | 终态幂等 + 非法转移 409 |
| 9 | 多用户 | 完整账号隔离，USER/ADMIN，邀请码 |
| 10 | 通知 | 站内 + 声音 + 浏览器通知 + 可选邮件 |
| 11 | 会话 | 服务端 session + HttpOnly Cookie + Origin 校验 |
| 12 | 功能范围 | 标准档（必做 + 详情 + 筛选 + 截图） |
| 13 | 代码注释 | 中文 |
| 14 | 文档语言 | 中文 |
| 15 | 降级顺序 | 邮件 → 详情抽屉 → 浏览器通知 |
| 16 | 提交幂等 | `Idempotency-Key` + `(owner_id, key)` 唯一约束 |
| 17 | 管理员用户目录 | 只读查看所有用户邮箱，不做编辑 |
