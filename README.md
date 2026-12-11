# CompuPlatform · GPU 批任务调度平台

浏览器里提交 GPU 任务，平台按 **FIFO + 队头预留 + Best-Fit** 分配节点，实时展示排队、运行、完成状态；任务完成或取消后自动释放 GPU 并继续调度队列。

一个 Docker 容器同时托管 JSON API、SSE 和 React 静态页，打开 `http://localhost:8080` 即可使用，不需要安装客户端。

## 项目介绍

CompuPlatform 是一个简化的 GPU 批任务管理平台：用户通过 Web 页面提交任务（名称 + GPU 数 + 可选运行时长），平台根据节点容量决定任务进入 `RUNNING` 还是 `QUEUED`，并在完成/取消后释放资源、继续调度。

主要能力：

- **任务生命周期**：`QUEUED`、`RUNNING`、`COMPLETED`、`CANCELED` 四种状态；完成/取消幂等，非法转移返回 `409`。
- **调度**：严格 FIFO + 队头预留 + Best-Fit；任务不跨节点拆分；单节点不超额分配。
- **多用户**：`USER` / `ADMIN` 两级；普通用户只能看到和操作自己的任务，越权返回 `404`；管理员可查看全部任务、提交人与节点上的运行中任务名。
- **实时更新**：SSE 推送事件，前端收到后重拉快照；断线或丢事件时由 10 秒轮询兜底。
- **完成提醒**：页面内 Toast + 提示音；页面不可见时可发送浏览器系统通知；可选 SMTP 邮件，只发给任务 owner。
- **提交幂等**：`POST /api/tasks` 支持 `Idempotency-Key`，同一次提交的重试只建一条任务。
- **可观测性**：request id、结构化日志、Prometheus 指标（可选）、健康检查。
- **持久化与恢复**：SQLite（WAL）持久化任务、会话与节点；重启后 `RUNNING` 保留、`QUEUED` 继续调度、到期任务补完成。

### 界面预览

| 登录 / 注册 | 仪表盘（含排队任务） |
| --- | --- |
| ![登录页](docs/screenshots/01-login.png) | ![仪表盘](docs/screenshots/02-dashboard-queue.png) |

| 任务详情抽屉 | 管理员视图 |
| --- | --- |
| ![任务详情](docs/screenshots/03-task-detail.png) | ![管理员视图](docs/screenshots/04-admin-view.png) |

## 架构

从高层看是五层；层与层从上到下，每层内部从左到右。更完整的上下文图、模块依赖、提交/完成时序与 CAS 说明见 [`docs/architecture.md`](docs/architecture.md)。

```text
┌──────────────────────────────────────────────────────────────────┐
│ ① 表现层：React SPA（登录 / 仪表盘 / 任务表 / 节点 / 通知）        │
├──────────────────────────────────────────────────────────────────┤
│ ② 接入层：HTTP 路由 · 会话认证 · CSRF/Origin · 限流 · SSE 端点     │
├──────────────────────────────────────────────────────────────────┤
│ ③ 应用层：任务用例（提交/完成/取消/查询）· 账户用例 · 通知编排     │
├──────────────────────────────────────────────────────────────────┤
│ ④ 领域层：状态机 · FIFO+队头预留+Best-Fit · 资源不变量 · 领域错误  │
├──────────────────────────────────────────────────────────────────┤
│ ⑤ 基础设施层：SQLite+CAS · executor · SSE 总线 · 邮件/日志/指标    │
└──────────────────────────────────────────────────────────────────┘
依赖方向：① → ② → ③ → ④；③ 通过端口调用 ⑤（依赖倒置）
```

| 层 | 职责 | 位置 |
| --- | --- | --- |
| 接入层 | HTTP/SSE 边界、会话认证、CSRF、限流、错误映射 | `internal/api/`、`internal/middleware/` |
| 应用层 | 用例编排、权限判断、事务后副作用、通知编排 | `internal/service/` |
| 领域层 | 任务状态机、调度策略、资源不变量、领域类型与错误 | `internal/domain/`、`internal/scheduler/` |
| 基础设施层 | SQLite 持久化 + CAS、时钟驱动、事件总线、邮件、日志与指标 | `internal/store/`、`internal/executor/`、`internal/eventhub/`、`internal/notifier/` |

两条核心链路：

- **提交**：`POST /api/tasks` → 同一事务写入 `QUEUED` 任务与 `SUBMITTED` 事件 → 同步执行一轮调度 → `QUEUED → RUNNING` 的 CAS。
- **完成**：`POST /api/tasks/{id}/complete` → 状态机判定 → `UPDATE ... WHERE id=? AND status='RUNNING'` → 成功则写事件、立即再调度一轮、发布 SSE/通知。并发重复请求只有一个 CAS 会成功。

## 技术选型

| 维度 | 选择 | 理由 |
| --- | --- | --- |
| 后端 | Go 1.26 + Gin | 单二进制、并发模型清晰，与 Kubernetes 生态同语言 |
| 存储 | SQLite（`modernc.org/sqlite`，纯 Go）+ WAL | 无 CGO、无需额外服务；可持久化并支持重启恢复 |
| 前端 | React 19 + TypeScript + Vite + 手写 CSS | 单页应用，不需要路由库、状态库或 UI 框架 |
| 认证 | 服务端 Session + HttpOnly Cookie + bcrypt | 可服务端强制下线；数据库只存 token 哈希 |
| 调度 | FIFO + 队头预留 + Best-Fit | 行为可预测；队头不被后队延迟，后队可利用永远放不下队头的节点 |
| 并发 | 进程内互斥 + DB 事务 CAS | 单写者消除超额分配，CAS 防止重复完成/取消 |
| 实时 | SSE + 快照重拉 + 10 秒轮询 | 事件只是加速器，快照才是真相 |
| 交付 | Docker Compose 单容器 | 一个地址同时提供 API、SSE 与静态页 |

## 运行方法

### 前置条件

- Docker 24+
- Docker Compose v2（`docker compose version` 可正常输出）

Docker 路径不需要本机安装 Go 或 Node。macOS 上如何启动 Docker Desktop / Colima、以及完整的环境变量与排障说明，见 [`deploy/README.md`](deploy/README.md)。

### 快速开始

```bash
git clone https://github.com/Liyu199808/compu-platform.git && cd compu-platform/deploy
cp .env.example .env     # 首次注册管理员时，编辑 ADMIN_INVITE_CODE。 # 要使用邮件通知功能，也要设置好 SMTP字段
docker compose up --build -d
```

打开 <http://localhost:8080>。首次构建需要拉取基础镜像并编译前后端，通常需要几分钟。

验证服务：

```bash
docker compose ps
curl -s http://localhost:8080/api/healthz
# {"status":"ok"}
```

> 仓库根目录没有 `docker-compose.yml`，Compose 文件在 `deploy/`。如果希望在仓库根目录执行，可用
> `docker compose -f deploy/docker-compose.yml up --build -d`。

### 配置

主要配置在 `deploy/.env`（完整列表见 [`deploy/README.md`](deploy/README.md)）：

| 变量 | 默认 | 说明 |
| --- | --- | --- |
| `HOST_PORT` / `BIND_ADDR` | `8080` / `127.0.0.1` | 宿主机映射端口与监听地址 |
| `DB_PATH` | `/data/platform.db`（容器内） | SQLite 文件路径，挂在 `compu-data` 卷上 |
| `GPU_NODES` | `node-a:4,node-b:2` | 节点配置，格式 `name:gpu_count` |
| `ADMIN_INVITE_CODE` | 空 | 管理员邀请码；为空时注册用户一律为 `USER` |
| `COOKIE_SECURE` | `false` | HTTPS 部署时设为 `true` |
| `PUBLIC_ORIGIN` | 空 | 跨源/反向代理部署时填完整 Origin |
| `TRUSTED_PROXIES` | 空 | 可信代理网段（CIDR），用于按真实客户端 IP 限流 |
| `SMTP_*` | 空 / `587` / `auto` | 可选邮件通知；未配置时自动跳过 |
| `METRICS_ADDR` | 空 | Prometheus 指标独立端口；为空表示关闭 |

管理员邀请码：配置后，注册时填写相同值 → `ADMIN`；填了非空但不匹配的值 → `400 INVALID_INVITE_CODE`；不填 → `USER`。修改 `.env` 后需要 `docker compose up -d --force-recreate app` 才会生效。

### 本地开发

```bash
# 后端（读取仓库根目录 .env）
make run

# 前端（Vite 代理 /api 到 8080）
cd web && pnpm install && VITE_API_PORT=8080 pnpm dev
```

浏览器直连 Vite 时，后端需设置 `PUBLIC_ORIGIN=http://localhost:5173`（与 Vite 端口一致），并用 `localhost` 而不是 `127.0.0.1` 打开页面。详见 [`web/README.md`](web/README.md)。

### 常见问题

| 现象 | 处理 |
| --- | --- |
| `Bind for 127.0.0.1:8080 failed: port is already allocated` | 8080 已被占用。用 `docker ps --filter publish=8080` 找到并停止它，或修改 `deploy/.env` 的 `HOST_PORT`。 |
| `Cannot connect to the Docker daemon` | Docker Desktop / Colima 未启动；启动后重试。 |
| 改了 `.env` 但邀请码/端口没生效 | `restart` 不会重新读取环境变量，需要 `docker compose up -d --force-recreate app`。 |

更多排障见 [`deploy/README.md`](deploy/README.md)。

## 测试方法

```bash
# 后端：构建 + vet + 全量测试
make check

# 并发/状态机改动后额外跑 race
go test -race ./...

# 前端：类型检查 + 生产构建
cd web && pnpm install --frozen-lockfile && pnpm build

# 前端纯函数测试（Vitest）
make web-test

# 前端主链路 E2E（Playwright；首次需 pnpm exec playwright install chromium）
make web-e2e

# 容器冒烟：独立项目与端口，校验 healthz、SPA、非 root、/data 可写
cd deploy && ./smoke-test.sh

# 并发提交压测（需要服务已启动）
BASE_URL=http://localhost:8080 bash scripts/loadtest.sh
```

后端测试使用真实 SQLite 与可注入时钟（`internal/clock`），覆盖调度、状态机、核心场景、并发提交、幂等、重启恢复、认证/CSRF/限流、SSE 过滤与通知、邮件 SMTP、分页/搜索与安全中间件。前端用 Vitest 覆盖纯函数，用 Playwright 跑主链路；完整手工测试清单见 [`docs/manual-test.md`](docs/manual-test.md)。

CI 配置见 [`.github/workflows/ci.yml`](.github/workflows/ci.yml)：后端 `gofmt + vet + staticcheck + govulncheck + test -race + 覆盖率报告`，前端 `pnpm test + pnpm build`，并构建镜像后用 compose 跑冒烟。Playwright 不进 CI，本地 `make web-e2e` 运行。

## API

除注册、登录和健康检查外，所有接口都需要 `cp_session` Cookie。完整契约与错误码见 [`docs/DESIGN.md`](docs/DESIGN.md) §7。

### 认证

| 方法 | 路径 | 说明 |
| --- | --- | --- |
| POST | `/api/auth/register` | `{username,password,email?,admin_invite_code?}` → 201，自动登录 |
| POST | `/api/auth/login` | `{username,password}` → 200 + `Set-Cookie` |
| POST | `/api/auth/logout` | 删除会话并清 Cookie → 204 |
| GET | `/api/auth/me` | 当前用户 `{id,username,role,email,email_notify}` |
| PATCH | `/api/auth/me` | 更新 `email` / `email_notify` |
| GET | `/api/users` | 管理员只读用户目录；普通用户 403 |

### 任务、节点与集群

| 方法 | 路径 | 说明 |
| --- | --- | --- |
| GET | `/api/healthz` | 公开；数据库 ping |
| POST | `/api/tasks` | `{name,gpu_count,duration_sec?}` → 201；可选 `Idempotency-Key`，重放 200 |
| GET | `/api/tasks` | 快照：全部 active + 最近 100 条终态；`?scope=mine\|all`（管理员） |
| GET | `/api/tasks/history` | 历史分页：`status/q/limit/offset/sort/order/scope` |
| GET | `/api/tasks/summary` | 各状态任务数 |
| GET | `/api/tasks/{id}` | 任务 + `events` 时间线；越权返回 404 |
| POST | `/api/tasks/{id}/complete` | 完成 RUNNING 任务；终态幂等 |
| POST | `/api/tasks/{id}/cancel` | 取消 QUEUED/RUNNING 任务；终态幂等 |
| GET | `/api/nodes` | 节点总量/已用/空闲；管理员额外返回 `running_tasks` |
| GET | `/api/cluster` | 总量、已用、空闲、排队数、运行数 |
| GET | `/api/events` | SSE；`task.updated` 按 owner 过滤，`cluster.updated` 广播 |

统一错误体：

```json
{ "error": { "code": "INVALID_GPU_COUNT", "message": "GPU 数量必须在 1 到 4 之间" } }
```

常见错误码：`INVALID_JSON`、`INVALID_NAME`、`INVALID_GPU_COUNT`、`INVALID_DURATION`、`UNAUTHORIZED`、`INVALID_CREDENTIALS`、`FORBIDDEN`、`TASK_NOT_FOUND`、`INVALID_TRANSITION`、`IDEMPOTENCY_KEY_REUSED`、`RATE_LIMITED`、`TOO_MANY_CONNECTIONS`；完整列表见 DESIGN §7.4。

安全相关：

- Cookie 为 `HttpOnly`、`SameSite=Lax`、`Path=/`，默认 7 天绝对有效期；HTTPS 部署设置 `COOKIE_SECURE=true`。
- 写接口要求 `Content-Type: application/json`，并校验同源 `Origin`（跨源部署时配置 `PUBLIC_ORIGIN`）。
- 登录 5 次/分钟/IP，注册 3 次/分钟/IP；超限返回 `429` 与 `Retry-After`。
- SSE 每用户最多 10 条连接；登出会立即断开该会话的 SSE，过期会话在 30 秒内复核断开。
- 他人任务一律返回 `404 TASK_NOT_FOUND`，不暴露任务是否存在。

## 已知限制

| 限制 | 说明 |
| --- | --- |
| 以 Docker 交付为主 | 需要 Docker 24+ 与 Compose v2；本机运行可参考 `Makefile` 的 `make run` 与 `web/README.md` |
| 单进程运行 | 调度互斥锁、SSE hub、限流器都在进程内；多副本方案只做了设计，未实现 |
| 无每用户 GPU 配额 | 单个用户可以占满整个集群 |
| 队头预留可能空转 | 队头放不下时，总容量 >= 队头需求的节点会保留给它，可能暂时空闲；同一秒内提交的任务时间戳相同，并列顺序按任务 ID 决定 |
| 不带幂等键的客户端 | 网络重试仍可能创建重复任务；前端始终发送 `Idempotency-Key` |
| 执行是模拟 | 手动完成或按 `duration_sec` 到点完成，不运行真实负载；真实时长由 K8s Job 状态驱动 |
| 无真实 GPU / K8s 部署 | 集群与节点是配置模拟；K8s 方案见 [`docs/kubernetes.md`](docs/kubernetes.md) |
| 无 Web Push | 页面关闭后不保证收到通知；只提供页面内 Toast、提示音、浏览器系统通知和可选邮件 |
| 邮件 best-effort | 有界 worker/队列，队列满丢弃；发送失败只记日志、不重试，不影响任务与 API 响应 |
| 管理员面板只读 | 管理员可查看所有用户邮箱，但不能改邮箱/角色或重置密码 |
| 无邮箱验证 / 找回密码 / OAuth | 注册即用，邮箱只用于通知 |
| 限流为进程内 | 重启后重置；反向代理后需配置 `TRUSTED_PROXIES` 才能按真实客户端 IP 限流 |

## 目录结构

```text
.
├── cmd/server/          # 进程入口：配置、存储、调度器、执行器、SSE、HTTP 服务装配
├── internal/
│   ├── api/             # Gin 路由、DTO、错误映射
│   ├── service/         # 认证、任务状态机、权限、通知钩子
│   ├── store/           # SQLite、迁移、CAS 事务
│   ├── scheduler/       # FIFO + 队头预留 + Best-Fit
│   ├── executor/        # 到期任务扫描与调度兜底
│   ├── eventhub/        # SSE 事件总线与按 owner 过滤
│   ├── notifier/        # 完成通知与可选 SMTP
│   ├── middleware/      # 认证、Cookie、CSRF、限流
│   ├── domain/          # 领域类型与错误码
│   ├── config/          # 环境变量加载与校验
│   ├── clock/           # 可注入时钟
│   └── testutil/        # 测试用临时库与路由
├── web/                 # React + TypeScript 前端
├── deploy/              # Dockerfile、Compose、冒烟脚本、部署说明
├── docs/                # 设计、架构、K8s、开发任务、AI 说明、手工测试
├── scripts/             # 压测脚本
├── .github/workflows/   # CI
└── Makefile
```

## 文档

| 文档 | 内容 |
| --- | --- |
| [`docs/SUMMARY.md`](docs/SUMMARY.md) | 实现总结：需求覆盖、主方向、技术取舍、验证与遗留事项 |
| [`docs/DESIGN.md`](docs/DESIGN.md) | 设计决策：架构、数据模型、状态机、调度、并发、API、测试策略 |
| [`docs/architecture.md`](docs/architecture.md) | 架构/模块/时序图，以及 CAS（条件 UPDATE）在 SQLite 中的位置与调用点 |
| [`docs/kubernetes.md`](docs/kubernetes.md) | 任务到 K8s Job 的映射、device-plugin、informer 状态回写与迁移路径 |
| [`docs/manual-test.md`](docs/manual-test.md) | 登录、隔离、调度、排队恢复与通知的手工测试清单 |
| [`docs/TASKS.md`](docs/TASKS.md) | 开发任务拆分与并行开发说明 |
| [`docs/ai-usage.md`](docs/ai-usage.md) | AI 协作范围与被否决的方案 |
| [`docs/walkthrough.md`](docs/walkthrough.md) | 逐文件讲解提纲与自测路径 |
| [`deploy/README.md`](deploy/README.md) | 部署、环境变量、数据持久化、备份与排障 |
| [`web/README.md`](web/README.md) | 前端开发与构建说明 |
