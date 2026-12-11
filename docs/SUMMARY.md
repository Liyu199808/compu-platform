# CompuPlatform 实现总结

> 本文回答“做了什么、重点做了什么、为什么这样选、怎么证明”。设计决策见 [`DESIGN.md`](DESIGN.md)，架构与链路见 [`architecture.md`](architecture.md)，运行与测试命令见 [`README.md`](../README.md)。

## 1. 总体结论

- **核心功能完整**：GPU 任务提交、调度、排队、完成/取消、资源释放、状态查询、Web 页面、重复操作幂等、重启恢复。
- **主深入方向：A · 并发与一致性**。实现了单进程内的不超卖、幂等转移、重启恢复，并对多副本给出了可落地的设计。
- **同时覆盖 B / C / D 的关键能力**：
  - B 调度算法：FIFO + 队头预留 + Best-Fit，明确处理了队头阻塞与资源碎片。
  - C 云原生与基础设施：Docker Compose 交付、健康检查、Prometheus 指标、结构化日志、CI。
  - D 平台产品与体验：SSE 实时刷新、排队原因/队位、筛选/排序/详情、完成通知、取消二次确认。
- **并不是四个方向都深入**：真实 K8s/GPU 部署、多副本运行、每用户配额等未实现，边界见第 7 节。

## 2. 需求覆盖

### 2.1 GPU 任务管理与调度

| 需求 | 实现 | 证据 |
|---|---|---|
| 提交任务（名称 + GPU 数） | `POST /api/tasks`，service 校验名称/GPU/时长 | `TestTaskAPIScenario`、`TestTaskAPIValidationAndErrors` |
| 每任务只跑一台节点 | 调度器只选 `free >= gpu_count` 的单节点 | `TestNoCrossNodeSplit` |
| 不允许超额分配 | 唯一 RUNNING 写入口 + 调度 mutex + 空闲量派生 | `TestConcurrentSubmitNoOversubscribe` |
| 资源足 → RUNNING，不足 → QUEUED | `scheduler.RunOnce` + `PlanQueue` | `TestRequirementScenario_1/2/3` |
| 完成/取消释放并重调度 | CAS 转移 + 提交后 `runScheduler` | `TestRequirementScenario_4`、`TestConcurrentCompleteSingleTransition` |
| 查询任务状态与 GPU 使用 | `GET /api/tasks`、`/api/nodes`、`/api/cluster` | API 测试 + 前端仪表盘 |
| 四种状态 | `QUEUED` / `RUNNING` / `COMPLETED` / `CANCELED` | `TestTaskStateTransitionMatrix` |
| 模拟执行 | 手动完成 + 按 `duration_sec` 到点自动完成 | `internal/executor`、`TestCompleteSystem` |
| 调度算法可解释 | FIFO + 队头预留 + Best-Fit，含取舍 | `DESIGN.md §5` |

### 2.2 前后端完整链路

| 功能 | 实现 |
|---|---|
| 任务提交 | `web/src/features/dashboard/SubmitTaskForm.tsx` |
| 任务列表与状态 | `TaskTable.tsx`、`StatusBadge.tsx` |
| 节点资源使用 | `NodeCards.tsx`、`KpiCards.tsx`、节点弹窗表格 |
| 完成/取消操作 | `Dashboard.tsx` + 取消二次确认 |
| 异常提示 | 表单校验 + `ApiError` 文案 + Toast；资源不足显示排队原因/队位 |
| 真实 API 交互 | `web/src/lib/api.ts`、`tasks.ts`；无前端 mock 数据 |
| 前端验证 | Vitest 纯函数测试 + Playwright 主链路 E2E |

### 2.3 正确性与工程质量

- 核心场景 1–6：`internal/service/scenario_test.go` 的 `TestRequirementScenario_1` ~ `_6`。
- 并发：200 并发提交不超卖；并发完成/取消只有一次 CAS 生效；`-race` 通过。
- 幂等：重复完成/取消、重复提交（`Idempotency-Key`）、重复迁移。
- 恢复：`TestRecoveryServiceRestart`、`TestStoreRecoveryPersistsTasksEventsNodesSessions`。
- 规模：当前仓库 **223 个 Go 测试函数、15 个包**；前端 2 个 Vitest 文件、2 个 Playwright 用例。
- 工具链：`gofmt`、`go vet`、`staticcheck`、`govulncheck`、`go test -race`、覆盖率报告。

### 2.4 Kubernetes 设计

`docs/kubernetes.md` 逐条覆盖：

1. 任务 → `batch/v1 Job`，为什么不是 Deployment/裸 Pod：§1
2. GPU 声明：`resources.limits["nvidia.com/gpu"]`，只写 limits，依赖 device-plugin：§2
3. Pending 排查：`describe pod` Events → Node 容量 → 集群事件：§3
4. 真实状态：client-go informer list-watch Job/Pod，映射四态并 CAS 回写：§4
5. 平台调度器 vs kube-scheduler 的分工，必须 `nodeSelector` 钉节点：§5
6. 4 卡 Job YAML 与 `kubectl apply --dry-run` 校验：§8

### 2.5 Git 与工程交付

- Git 仓库、功能分支、PR 记录：`main` 上可见多个 `Merge pull request #...`。
- README：项目介绍、架构、技术选型、运行、测试、API、限制、目录、文档。
- 一键运行：`deploy/docker-compose.yml` + `deploy/Dockerfile`；`deploy/smoke-test.sh` 冒烟。
- CI：后端 `gofmt + vet + staticcheck + govulncheck + test -race + coverage`，前端 `test + build`，Docker 构建与 compose 冒烟。

### 2.6 AI 使用说明

`docs/ai-usage.md` 记录了 7 条被否决或修正的 AI 方案：

1. `allocated_gpus` 计数器 → 改为从 RUNNING 聚合派生。
2. Redis + 分布式锁 → 单进程不需要，避免额外运维与故障模式。
3. 调度器独立 goroutine + channel → 改为同步 `RunOnce` + Mutex。
4. JWT 存 localStorage → 改为服务端 session + HttpOnly Cookie。
5. Web Push → 改为页面内/浏览器通知 + 可选邮件。
6. 严格 FIFO → 队头阻塞 → FIFO + 队头预留 + Best-Fit。
7. 单用户最小闭环 → 纳入邮件通知、管理员全量任务管理、取消/查看等。

## 3. 主方向 A：并发与一致性

### 3.1 不超卖

- **唯一写入口**：只有 scheduler 把任务写成 RUNNING。
- **单写者**：`RunOnce` 在进程内 `sync.Mutex` 内完成“读空闲量 + 决策 + 写入”。
- **派生空闲量**：`free = total - SUM(RUNNING.gpu_count)`，不维护计数器，完成/取消/异常路径不会漏减或重复减。
- **CAS**：`UPDATE ... WHERE id=? AND status=?`，防止并发完成/取消/调度写同一任务。
- 证据：`TestConcurrentSubmitNoOversubscribe`（200 并发、6 卡集群）、`TestConcurrentCompleteSingleTransition`、`TestConcurrentCancelSingleTransition`、`go test -race ./...`。

### 3.2 幂等

- 状态转移：只有 CAS `RowsAffected=1` 的请求写事件、发通知、触发调度；输家重新读状态，返回 200 幂等或 409。
- 提交：`Idempotency-Key` + `(owner_id, key)` 唯一约束；同 key 同请求重放，不同请求 409。
- 证据：`TestIdempotentTransitionMatrix`、`TestCreateTaskIdempotentReplaysSameKey`、`TestCreateTaskIdempotentRejectsDifferentHash`、`TestTaskAPISubmitIdempotencyKey`。

### 3.3 重启恢复

- **RUNNING**：节点、`started_at`、`duration_sec` 持久化，重启后保留。
- **QUEUED**：启动时 `RunOnce` 调度一次。
- **到期任务**：executor 首轮 tick 用 `started_at + duration_sec` 补完成。
- **session**：`sessions` 表持久化，登录态不丢。
- 证据：`TestRecoveryServiceRestart`、`TestStoreRecoveryPersistsTasksEventsNodesSessions`。

### 3.4 多副本设计（只设计，不实现）

- 问题：两个进程各持一把进程内 mutex，互不感知，可能同时认为同一节点有空闲。
- 方案：`scheduler_leases` CAS 抢租约并续约；或 Postgres `SELECT ... FOR UPDATE SKIP LOCKED`；或 K8s `coordination.k8s.io/v1 Lease` 选主。
- 不变的部分：状态转移 CAS 不变，重复释放依然不可能；需要串行化的是“容量判断”。
- 位置：`DESIGN.md §6.3`。

### 3.5 交付前自审修复（PR #25）

自审时复现了一个活性问题：客户端在提交后断开，任务已落库但同步调度因 `context canceled` 跳过；系统没有周期兜底，任务会长期停在 `QUEUED`。修复：

- 调度用 `context.WithoutCancel` + 10s 超时，与请求生命周期解耦；
- executor 每轮 tick 增加调度 reconcile，tick 错误 30s 限频记录；
- 幂等重放也触发调度；
- SSE 登出立即断开、30s 会话复核、每用户 10 条连接上限。

这一步体现的是：**并发正确性之外，还要保证“提交后的副作用”不依赖请求生命周期**。

## 4. 其他方向覆盖

### 4.1 B · 调度算法与资源效率

- **严格 FIFO 的队头阻塞**：队头是 4 卡任务时，后面 2 卡任务即使能在 `node-b` 运行也要等。
- **FIFO + 队头预留**：队头放不下时，后队只能使用“总容量小于队头需求”的节点——这些节点永远放不下队头，回填不会延迟它。
- **Best-Fit**：选“放得下且空闲量最小”的节点，保留大块空闲给大任务；并列按节点名升序，保证确定性。
- **取舍**：队头预留可能让节点暂时空转；没有做优先级/aging；复杂度 `O(Q×N)`，队列上万时需要分批/异步。
- 证据：`TestRunOnceBestFitScenario`、`TestBestFitPicksSmallestSufficientNode`、`TestBestFitTieBreaksByName`、`TestPlanQueueHeadReservationAllowsBackfill`、`TestPlanQueueFollowerCanUseSmallNode`、`TestPlanQueueMatchesRunOnce`。

### 4.2 C · 云原生与基础设施

- **Docker**：多阶段 Dockerfile，前端构建 + Go 静态编译 + Alpine 运行时；非 root、`/data` 卷、健康检查。
- **Compose**：单容器交付，`docker compose up -d` 即可访问。
- **健康检查**：`GET /api/healthz` 做 DB ping。
- **监控指标**：`METRICS_ADDR` 开启独立 `/metrics`；HTTP、任务、队列、GPU、邮件、SSE 指标。
- **日志**：JSON/文本结构化日志、request id、访问日志、错误码。
- **CI**：gofmt/vet/staticcheck/govulncheck/race/coverage + 前端构建 + Docker 冒烟。
- **未做**：真实 K8s 部署与 Controller（只提供 `docs/kubernetes.md` 的迁移设计）。

### 4.3 D · 平台产品与用户体验

- **实时更新**：SSE 推送 + 快照重拉 + 10 秒轮询兜底。
- **排队解释**：全局队位、还差几张卡、被队头预留的节点。
- **任务查看**：状态标签页、分页/搜索/排序、详情抽屉、事件时间线。
- **完成提醒**：Toast + 提示音 + 浏览器系统通知 + 可选 SMTP 邮件（只发给 owner）。
- **操作安全**：取消二次确认；终态幂等；越权 404。
- **多用户**：普通用户只看自己；管理员可看全部任务、提交人、节点运行中任务名，并只读查看用户目录。

## 5. 技术选型与取舍

| 决策 | 选择 | 理由 | 代价 / 边界 |
|---|---|---|---|
| 后端 | Go 1.26 + Gin | 单二进制、并发模型清晰、与 K8s 生态同语言 | 需要自己写中间件与错误映射 |
| 存储 | SQLite（modernc，纯 Go）+ WAL | 无 CGO、无需额外服务；持久化、支持重启恢复 | 单写者；高并发写需要排队；大规模换 Postgres |
| 缓存/锁 | 不用 Redis | 单进程；进程内 mutex + DB CAS 已足够；避免额外运维与锁故障模式 | 多副本需要租约/行锁/选主，见 §3.4 |
| 资源占用 | 派生值，不存计数器 | 单一真相来源；完成/取消/异常路径不会漏减/重复减 | 每轮调度多一次聚合查询 |
| 调度执行 | 同步 `RunOnce` + Mutex | 返回时状态确定；测试稳定；无异步时序差 | 提交请求包含一轮调度 |
| 认证 | 服务端 session + HttpOnly Cookie | 可服务端强制下线；DB 只存 token 哈希 | 需要 session 表与清理任务 |
| 实时 | SSE + 快照 + 10s 轮询 | 实现简单；事件只是加速器，快照是真相 | 页面关闭不保证送达；没有 Web Push |
| 调度策略 | FIFO + 队头预留 + Best-Fit | 可预测；避免队头阻塞；保留大块空闲 | 队头预留可能空转；O(Q×N)；无优先级 |
| 交付 | Docker Compose 单容器 | 一个地址同时提供 API、SSE、静态页 | 单进程；多副本只设计 |
| 邮件 | best-effort，有界队列 | 不阻塞任务/API；失败只记日志 | 队列满丢弃；不重试 |

### 5.1 为什么不用 Redis

- 当前是单进程单容器，调度互斥、SSE hub、限流器都在进程内；
- Redis 会引入额外组件、网络分区、锁过期/续租失败等新故障模式；
- 真正需要分布式协调时，优先考虑 DB 租约/行锁或 K8s Lease，而不是把单机问题复杂化。

### 5.2 为什么用 SQLite

- 纯 Go 驱动、无 CGO，Docker 构建简单；
- WAL 支持读写并发，`busy_timeout` + `_txlock=immediate` 让写事务可预期；
- 数据在 `/data` 卷上，重启恢复、session 持久化都能直接演示；
- 局限是单写者，超过单机规模应换 Postgres；这一点在 `DESIGN.md` 与 `kubernetes.md` 中都写明了。

## 6. 验证与交付物

```bash
make check                 # build + vet + 全量 test
go test -race ./...        # 并发/状态机改动后
cd web && pnpm build       # 前端类型检查 + 生产构建
make web-test              # Vitest
make web-e2e               # Playwright（本地）
cd deploy && ./smoke-test.sh
BASE_URL=http://localhost:8080 bash scripts/loadtest.sh
```

- 后端：真实 SQLite + 可注入时钟；覆盖调度、状态机、核心场景、并发、幂等、恢复、认证/CSRF/限流、SSE、邮件、分页/搜索。
- 前端：Vitest 纯函数 + Playwright 主链路。
- 手工清单：`docs/manual-test.md`。
- 文档：`README.md`、`DESIGN.md`、`architecture.md`、`kubernetes.md`、`ai-usage.md`、`TASKS.md`、`walkthrough.md`。

## 7. 明确不做 / 已知限制

| 项 | 说明 |
|---|---|
| 多副本运行 | 只设计（租约 / 行锁 / 选主），未实现 |
| 真实 K8s / GPU | 只提供 Job 映射、informer 回写与 YAML；未实际部署 |
| 每用户 GPU 配额 | 不做；单个用户可以占满集群 |
| 优先级 / aging / GPU 型号 | 不做；只保留扩展点 |
| 队头预留空转 | 总容量 >= 队头需求的节点可能暂时空闲 |
| 调度复杂度 | O(Q×N)；队列上万需要分批/异步 |
| 邮件 | best-effort，队列满丢弃，失败不重试 |
| Web Push | 不做；页面关闭不保证通知 |
| 前端单测范围 | 只覆盖纯函数；交互靠 E2E + 手工清单 |

## 8. 遗留事项与下一步

- **govulncheck**：main 的 push CI 当前在 govulncheck 阶段失败，原因是 Go 1.26.11 的 `net/http` 与 `golang.org/x/net@v0.60.0` 的新披露漏洞；升级到 Go 1.26.12 / `x/net@v0.64.0` 即可。
- 多副本：实现 `scheduler_leases` 或 Postgres 行锁，把 `RunOnce` 串行化到数据库。
- K8s：实现 `K8sExecutor`，用 informer 驱动状态回写。
- 调度：优先级、aging、每用户配额、分批调度。
- 产品：可选的 Web Push（如果确实需要页面关闭后的通知）。
