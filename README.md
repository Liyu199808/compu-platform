# CompuPlatform · GPU 批任务调度平台

浏览器里提交 GPU 任务，平台按**FIFO + 队头预留 + Best-Fit** 分配节点，实时展示排队、运行、完成状态；任务完成或取消后自动释放 GPU 并继续调度队列。

一个 Docker 容器同时托管 JSON API、SSE 和 React 静态页，打开 `http://localhost:8080` 即可使用，不需要安装客户端。

## 快速开始

### 前置条件

- Docker 24+
- Docker Compose v2（`docker compose version` 可正常输出）

Docker 路径不需要本机安装 Go 或 Node。

macOS 上 Docker 守护进程运行在 Linux 虚拟机里，任选一种方式安装/启动：

```bash
# 方式一：Docker Desktop（图形界面）
# 从 https://www.docker.com/products/docker-desktop/ 下载安装并启动

# 方式二：Colima（轻量 Lima 虚拟机，命令行）
brew install colima docker docker-compose
colima start
```

确认 Docker 可用：

```bash
docker info              # 能看到 ServerVersion 才说明守护进程已连通
docker compose version
```

> macOS 宿主机的 `ps` 里看不到 `dockerd` 是正常的：它在 Colima / Docker Desktop 的虚拟机内。
> 如果 `docker info` 报 “Cannot connect to the Docker daemon” 或 `localhost:8080` 突然不通，
> 先 `colima status`，必要时 `colima restart`。

### 三条命令启动

```bash
git clone https://github.com/Liyu199808/compu-platform.git && cd compu-platform/deploy
cp .env.example .env     # 首次注册管理员时，编辑 ADMIN_INVITE_CODE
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

### 常见启动问题

| 现象 | 处理 |
| --- | --- |
| `Bind for 127.0.0.1:8080 failed: port is already allocated` | 8080 已被其他容器/进程占用。用 `docker ps --filter publish=8080` 找到并停止它，或修改 `deploy/.env` 的 `HOST_PORT` 后重新 `docker compose up -d`。 |
| `Cannot connect to the Docker daemon` | Docker Desktop / Colima 未启动。启动 Docker Desktop，或执行 `colima start`；仍连不上时执行 `colima restart`。 |
| 改了 `.env` 但邀请码/端口没生效 | `restart` 不会重新读取环境变量，需要 `docker compose up -d --force-recreate app`。 |

### 管理员邀请码

`deploy/.env` 中的 `ADMIN_INVITE_CODE` 默认是空字符串：

- 配置后：注册时填写相同的值 → `ADMIN`；填了非空但不匹配的值 → `400 INVALID_INVITE_CODE`；不填 → `USER`。
- 未配置时：填任何邀请码都只会注册为 `USER`。
- 修改 `.env` 后需要重建容器才会生效：`docker compose up -d --force-recreate app`（`restart` 不会重新读取环境变量）。

### 默认集群

`GPU_NODES=node-a:4,node-b:2`，共 6 张 GPU。节点配置可在 `.env` 中按 `name:gpu_count` 格式修改。

## 界面

| 登录 / 注册 | 仪表盘（含排队任务） |
| --- | --- |
| ![登录页](docs/screenshots/01-login.png) | ![仪表盘](docs/screenshots/02-dashboard-queue.png) |

| 任务详情抽屉 | 管理员视图 |
| --- | --- |
| ![任务详情](docs/screenshots/03-task-detail.png) | ![管理员视图](docs/screenshots/04-admin-view.png) |

## 5 分钟演示

以下流程直接对应默认集群（`node-a:4`、`node-b:2`），也覆盖了从提交到排队恢复的完整链路。

1. 注册一个管理员（填写邀请码）和一个普通用户。
2. 用普通用户依次提交任务，观察状态变化：

   | 任务 | GPU | 预期结果 | 原因 |
   | --- | ---: | --- | --- |
   | `train-4gpu` | 4 | `RUNNING`，`node-a` | 只有 node-a 放得下 4 卡 |
   | `eval-2gpu` | 2 | `RUNNING`，`node-b` | Best-Fit 选择刚好 2 卡空闲的 node-b |
   | `infer-2gpu` | 2 | `QUEUED` | 两个节点都已占满 |
   | `smoke-1gpu` | 1 | `QUEUED` | 队头 `infer-2gpu` 需要 2 卡；两个节点总容量都 >= 2，保留给队头，1 卡任务不插队 |

3. 点击 `eval-2gpu` 的「完成」：它变为 `COMPLETED`，队列头的 `infer-2gpu` 自动变为 `RUNNING`（`node-b`），`smoke-1gpu` 仍在排队。
4. 打开 `eval-2gpu` 详情抽屉，可以看到 `SUBMITTED → SCHEDULED → COMPLETED` 事件时间线。
5. 重启应用：

   ```bash
   cd deploy
   docker compose restart app
   ```

   刷新页面后会话仍然有效，`RUNNING` 任务保留，`QUEUED` 任务仍在队列中；等 GPU 释放后会继续调度。
6. 点击 `train-4gpu` 的「完成」：`smoke-1gpu` 自动变为 `RUNNING`（`node-a`）。
7. 可选：提交一个带「运行时长」的任务（如 15 秒），执行器会在到点后约 1 秒内自动完成，并释放 GPU。

## 功能

- 任务提交：名称 + GPU 数，可选运行时长（1–86400 秒）。
- 四种状态：`QUEUED`、`RUNNING`、`COMPLETED`、`CANCELED`；完成/取消幂等，非法转移返回 `409`。
- 调度：按 FIFO 顺序尝试；队头放不下时，后队只能使用总容量小于队头需求的节点（队头预留），避免“能跑的小任务被队头卡住”；Best-Fit 选择「放得下且空闲量最小」的节点；任务不跨节点拆分。
- 提交幂等：客户端可为 `POST /api/tasks` 带 `Idempotency-Key`；同一次提交的重试只建一条任务，同名不同 key 仍可创建多条。
- 执行模拟：不填时长 → 手动完成；填了时长 → 执行器到点自动完成，计时从 `started_at` 开始。
- 多用户：`USER` / `ADMIN` 两级；普通用户只能看到和操作自己的任务，越权返回 `404`；管理员可查看全部任务、提交人、节点上的运行中任务名，并通过“管理”按钮只读查看/搜索所有用户邮箱。
- 操作安全：取消任务需要二次确认；完成任务保持一键操作。
- 账户设置：普通用户可以在顶栏“账户”里设置自己的邮箱与邮件通知开关。
- 实时更新：SSE 推送事件，前端重拉快照；断线或丢事件时由 10 秒轮询兜底。
- 完成提醒：页面内 Toast + 提示音；页面不可见或窗口未聚焦时，可发送浏览器系统通知（需授权）；可选 SMTP 邮件，只发给任务创建者本人。
- 任务详情：状态、时间、节点、GPU、失败原因与完整事件时间线。
- 筛选与排序：状态标签页（默认“进行中”）；终态/全部标签服务端分页，支持任务名/提交人搜索与按时间/GPU/节点排序；管理员可切换“我的任务/全部任务”。
- 排队解释：QUEUED 任务显示全局队位、还差几张卡；被队头预留挡住时说明保留的节点。
- 节点展示：≤8 个节点时展示全部卡片；更多时主页面显示概览 + 重点节点，全部节点在弹窗中查看（搜索/排序/分页）。

## 技术栈

| 维度 | 选择 | 为什么 |
| --- | --- | --- |
| 后端 | Go 1.26 + Gin | 单二进制、并发模型清晰，与 Kubernetes 生态同语言 |
| 存储 | SQLite（`modernc.org/sqlite`，纯 Go）+ WAL | 无 CGO、无需额外服务；可持久化并演示重启恢复 |
| 前端 | React 19 + TypeScript + Vite + 手写 CSS | 单页应用，不需要路由库、状态库或 UI 框架 |
| 认证 | 服务端 Session + HttpOnly Cookie + bcrypt | 可服务端强制下线；数据库只存 token 哈希 |
| 调度 | FIFO + 队头预留 + Best-Fit | 行为可预测；队头不被后队延迟，后队可利用永远放不下队头的节点 |
| 并发 | 进程内互斥 + DB 事务 CAS | 单写者消除超额分配，CAS 防止重复完成/取消 |
| 实时 | SSE + 快照重拉 + 10 秒轮询 | 事件只是加速器，快照才是真相 |
| 交付 | Docker Compose 单容器 | 一个地址同时提供 API、SSE 与静态页 |

## 架构

```mermaid
flowchart LR
  B["浏览器<br/>React SPA"] -- "REST + Cookie" --> G["Gin /api"]
  B -- "SSE /api/events" --> G

  subgraph P["Go 单进程"]
    G --> MW["middleware<br/>session / 限流 / Origin + JSON"]
    MW --> API["api<br/>绑定、校验、错误映射"]
    API --> SVC["service<br/>状态机、权限、事务编排"]
    SVC --> SCH["scheduler<br/>FIFO + 队头预留 + Best-Fit"]
    SVC --> ST["store<br/>唯一 SQL 层"]
    SCH --> ST
    EX["executor<br/>1s tick"] --> SVC
    SVC --> HOOK["notify hook<br/>CAS 成功后触发"]
    HOOK --> HUB["eventhub<br/>按 owner 过滤"]
    HOOK --> NOT["notifier<br/>站内事件 + 可选邮件"]
    NOT --> HUB
    ST --> DB[("SQLite WAL")]
  end
```

| 层 | 职责 | 位置 |
| --- | --- | --- |
| middleware | 会话认证、登录/注册限流、Origin 与 `Content-Type` 校验 | `internal/middleware/` |
| api | HTTP 编解码、参数形状校验、错误码映射；不含业务规则 | `internal/api/` |
| service | 状态机、权限判断、事务编排；写成功后触发调度与通知 | `internal/service/` |
| store | 唯一接触 SQL 的层；`ApplyTransition` 事务内 CAS | `internal/store/` |
| scheduler | FIFO + 队头预留 + Best-Fit；不感知 HTTP 与用户 | `internal/scheduler/` |
| executor | 每秒扫描到期任务，调用完成路径 | `internal/executor/` |
| eventhub / notifier | SSE 订阅过滤、完成通知与可选邮件 | `internal/eventhub/`、`internal/notifier/` |

一次提交：浏览器 → `POST /api/tasks` → 事务内写入 `QUEUED` 任务与 `SUBMITTED` 事件 → 同步执行一轮 `RunOnce()` → `QUEUED → RUNNING` 的 CAS。

一次完成：`POST /api/tasks/{id}/complete` → 状态机判定 → `UPDATE ... WHERE id=? AND status='RUNNING'` → 成功则写事件、立即再调度一轮、发布 SSE/通知。并发重复请求只有一个 CAS 会成功，因此 GPU 不会重复释放。

## API 摘要

除注册、登录和健康检查外，所有接口都需要 `cp_session` Cookie。

### 认证

| 方法 | 路径 | 说明 |
| --- | --- | --- |
| POST | `/api/auth/register` | `{username,password,email?,admin_invite_code?}` → 201，自动登录 |
| POST | `/api/auth/login` | `{username,password}` → 200 + `Set-Cookie` |
| POST | `/api/auth/logout` | 删除会话并清 Cookie → 204 |
| GET | `/api/auth/me` | 当前用户 `{id,username,role,email,email_notify}` |
| PATCH | `/api/auth/me` | 更新 `email` / `email_notify` |
| GET | `/api/users` | 管理员只读用户目录（含 `email` / `email_notify`）；普通用户 403 |

### 任务、节点与集群

| 方法 | 路径 | 说明 |
| --- | --- | --- |
| GET | `/api/healthz` | 公开；数据库 ping |
| POST | `/api/tasks` | `{name,gpu_count,duration_sec?}` → 201，随后调度；可选 `Idempotency-Key` 头，重放 200 |
| GET | `/api/tasks` | 普通用户仅自己；管理员全部（含 `owner_username`）；支持 `?status=` |
| GET | `/api/tasks/{id}` | 任务 + `events` 时间线；越权返回 404 |
| POST | `/api/tasks/{id}/complete` | 完成 RUNNING 任务；终态幂等 |
| POST | `/api/tasks/{id}/cancel` | 取消 QUEUED/RUNNING 任务；终态幂等 |
| GET | `/api/nodes` | 节点总量/已用/空闲；管理员额外返回 `running_tasks` |
| GET | `/api/cluster` | 总量、已用、空闲、排队数、运行数 |
| GET | `/api/events` | SSE；`task.updated` 按 owner 过滤，`cluster.updated` 广播 |

### 错误与安全

统一错误体：

```json
{ "error": { "code": "INVALID_GPU_COUNT", "message": "GPU 数量必须在 1 到 4 之间" } }
```

常用错误码：`INVALID_JSON`、`INVALID_NAME`、`INVALID_GPU_COUNT`、`INVALID_DURATION`、`INVALID_INVITE_CODE`、`INVALID_IDEMPOTENCY_KEY`、`UNAUTHORIZED`、`INVALID_CREDENTIALS`、`INVALID_ORIGIN`、`FORBIDDEN`、`TASK_NOT_FOUND`、`USERNAME_TAKEN`、`INVALID_TRANSITION`、`IDEMPOTENCY_KEY_REUSED`、`RATE_LIMITED`。

- Cookie：`cp_session`，`HttpOnly`、`SameSite=Lax`、`Path=/`，绝对有效期默认 7 天。
- 写接口要求 `Content-Type: application/json`，并校验同源 `Origin`（跨源部署时配置 `PUBLIC_ORIGIN`）。
- 登录 5 次/分钟/IP，注册 3 次/分钟/IP；超限返回 `429` 与 `Retry-After`。
- 他人任务一律返回 `404 TASK_NOT_FOUND`，不暴露任务是否存在。

完整契约见 [`docs/DESIGN.md`](docs/DESIGN.md) §7。

## 测试与验收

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

后端测试使用真实 SQLite 与可注入时钟（`internal/clock`），覆盖调度、状态机、场景 1–6、并发提交、幂等、重启恢复、认证/CSRF/限流、SSE 过滤与通知、邮件 SMTP、分页/搜索与安全中间件。前端用 Vitest 覆盖纯函数，用 Playwright 跑一条「注册→提交→自动完成→节点弹窗」主链路；完整手工清单见 [`docs/manual-test.md`](docs/manual-test.md)。

CI 配置见 [`.github/workflows/ci.yml`](.github/workflows/ci.yml)：后端 `gofmt + vet + staticcheck + govulncheck + test -race + 覆盖率报告`，前端 `pnpm test + pnpm build`，并构建镜像后用 compose 跑冒烟。Playwright 不进 CI，本地 `make web-e2e` 运行。

## 已知限制

| 限制 | 说明 |
| --- | --- |
| 以 Docker 交付为主 | 需要 Docker 24+ 与 Compose v2；本机运行可参考 `Makefile` 的 `make run` 与 `web/README.md`，部署细节见 `deploy/README.md` |
| 单进程运行 | 调度互斥锁、SSE hub、限流器都在进程内；多副本方案只做了设计，未实现 |
| 无每用户 GPU 配额 | 单个用户可以占满整个集群 |
| 队头预留可能空转 | 队头放不下时，总容量 >= 队头需求的节点会保留给它，可能暂时空闲；同一秒内提交的任务时间戳相同，并列顺序按任务 ID 决定 |
| 不带幂等键的旧客户端 | 网络重试仍可能创建重复任务；前端始终发送 `Idempotency-Key` |
| 执行是模拟 | 手动完成或按 `duration_sec` 到点完成，不运行真实负载；真实时长由 K8s Job 状态驱动 |
| 无真实 GPU / K8s 部署 | 集群与节点是配置模拟；K8s 方案见 [`docs/kubernetes.md`](docs/kubernetes.md) |
| 无 Web Push | 页面关闭后不保证收到通知；只提供页面内 Toast、提示音、浏览器系统通知和可选邮件 |
| 邮件 best-effort | 有界 worker/队列，队列满丢弃；发送失败只记日志、不重试，不影响任务与 API 响应；账户设置可改邮箱与开关；邮件只发给任务 owner |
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
│   ├── executor/        # 到期任务扫描
│   ├── eventhub/        # SSE 事件总线与按 owner 过滤
│   ├── notifier/        # 完成通知与可选 SMTP
│   ├── middleware/      # 认证、Cookie、CSRF、限流
│   ├── domain/          # 冻结的领域类型与错误码
│   ├── config/          # 环境变量加载与校验
│   ├── clock/           # 可注入时钟
│   └── testutil/        # 测试用临时库与路由
├── web/                 # React + TypeScript 前端
├── deploy/              # Dockerfile、Compose、冒烟脚本、部署说明
├── docs/                # 设计、任务、K8s、AI 说明、讲解提纲、手工验收
├── scripts/             # 压测脚本
├── .github/workflows/   # CI
└── Makefile
```

## 文档

| 文档 | 内容 |
| --- | --- |
| [`docs/DESIGN.md`](docs/DESIGN.md) | 冻结的设计决策：架构、数据模型、状态机、调度、并发、API、测试策略 |
| [`docs/TASKS.md`](docs/TASKS.md) | 任务拆分、文件所有权、完成定义与并行开发手册 |
| [`docs/kubernetes.md`](docs/kubernetes.md) | 任务到 K8s Job 的映射、device-plugin、informer 状态回写与迁移路径 |
| [`docs/ai-usage.md`](docs/ai-usage.md) | AI 协助范围与五个被否决的 AI 方案 |
| [`docs/walkthrough.md`](docs/walkthrough.md) | 逐文件讲解提纲与面试自测路径 |
| [`docs/manual-test.md`](docs/manual-test.md) | 登录、隔离、调度、排队恢复与通知的手工验收清单 |
| [`deploy/README.md`](deploy/README.md) | 部署、环境变量、数据持久化、备份与排障 |
| [`web/README.md`](web/README.md) | 前端开发与构建说明 |
