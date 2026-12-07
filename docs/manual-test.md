# 手工验收清单

前端没有自动化测试（`docs/TASKS.md` §4.1），以本清单替代。验收环境是 README 的 Docker Compose 形态：`http://localhost:8080`，默认节点 `node-a:4` + `node-b:2`。

按顺序执行；标有「重启重置」的步骤依赖重启服务清空进程内限流器。

## 0. 环境、账号与重置

```bash
cd deploy
cp .env.example .env
# 编辑 .env：ADMIN_INVITE_CODE=demo-invite
docker compose up --build -d
curl -s http://localhost:8080/api/healthz
# {"status":"ok"}
```

- 账号：`admin_demo`（注册时填 `demo-invite`）、`alice`、`bob`。三个账号刚好用完注册限流（3 次/分钟/IP）。
- 用三个独立的浏览器窗口或隐身窗口，避免 Cookie 相互覆盖。
- **限流提示**：注册 3 次/分钟/IP、登录 5 次/分钟/IP，每次尝试（包括失败）都计数。第 1 节的校验用例会快速消耗配额；建议每完成 2–3 个用例就等 60 秒，或 `docker compose restart app` 重置进程内桶（用户、任务与会话仍保留）。
- 重置数据：`docker compose down -v` 会删除命名卷；`docker compose down` 只停容器、保留数据。

## 1. 启动、登录与认证

| # | 步骤 | 预期 |
| --- | --- | --- |
| 1.1 | 打开 `http://localhost:8080` | 登录/注册卡片，不出现应用壳 |
| 1.2 | 注册 `admin_demo`，填写 `demo-invite` | 自动登录；顶栏徽章为「管理员」 |
| 1.3 | 注册 `alice`、`bob`，不填邀请码 | 顶栏徽章为「普通用户」 |
| 1.4 | 注册一个已存在的用户名（大小写不同也算） | 用户名输入框下方显示「用户名已被占用」 |
| 1.5 | 配置了邀请码时填一个非空但不匹配的值 | 邀请码输入框下方显示「管理员邀请码错误」；不填则注册为普通用户 |
| 1.6 | 用户名 `ab`、`a-b`、33 字符；密码 7 字节；邮箱 `not-an-email` | 内联错误，不发请求；邮箱留空可通过 |
| 1.7 | 用错误密码登录 | 密码框下方显示「用户名或密码错误」，不出现会话过期 Toast |
| 1.8 | 登录后刷新页面 | 仍保持登录（启动时 `GET /api/auth/me`） |
| 1.9 | 登出后刷新 | 回到登录页，未登录 |
| 1.10 | 在 DevTools 删除 `cp_session` Cookie，再点一次业务操作 | 回到登录页并提示「登录已过期，请重新登录」 |
| 1.11 | 同一分钟内第 4 次注册 | `429 RATE_LIMITED`，UI 显示可重试信息 |
| 1.12 | 同一分钟内第 6 次登录 | `429`，`Retry-After` 有值 |
| 1.13 | 用 curl 带 `Origin: http://evil.example` 发 JSON POST；以及用 `text/plain` 发 POST | 均为 `403 INVALID_ORIGIN` |

## 2. 提交与输入校验

| # | 步骤 | 预期 |
| --- | --- | --- |
| 2.1 | 任务名留空；输入 65 个字符 | 内联「请输入任务名称」/「任务名称需为 1–64 个字符」 |
| 2.2 | GPU 填 `0`、`5`（默认最大单节点 4）、`abc` | 内联「GPU 数量必须在 1 到 4 之间」/「GPU 数量需为整数」 |
| 2.3 | 运行时长填 `0`、`86401`、`1.5` | 内联「运行时长需在 1–86400 秒之间」/「运行时长需为整数秒」 |
| 2.4 | 双击提交按钮或连按 Enter | 只创建一个任务；请求期间按钮 loading、输入禁用 |
| 2.5 | 提交 `smoke-1gpu`，GPU=1，时长留空 | 创建成功；时长列显示「未设置（需手动完成）」 |

## 3. 调度场景 1–6

按顺序在 `alice` 的窗口执行；每条之间间隔至少 1 秒（同一秒内提交的任务时间戳相同，FIFO 并列顺序按任务 ID 决定）。

| # | 步骤 | 预期 |
| --- | --- | --- |
| 3.1 | 提交 `train-4gpu`，GPU=4 | `运行中`，节点 `node-a` |
| 3.2 | 提交 `eval-2gpu`，GPU=2 | `运行中`，节点 `node-b`（Best-Fit 精确匹配） |
| 3.3 | 提交 `infer-2gpu`，GPU=2 | `排队中`，节点为空 |
| 3.4 | 完成 `train-4gpu` | 它变为 `已完成`；`infer-2gpu` 自动变为 `运行中`（`node-a`） |
| 3.5 | 用 curl 再次完成 `train-4gpu` | HTTP 200，任务仍是 `已完成`；详情里只有一个「完成」事件；集群已用 GPU 不再变化 |
| 3.6 | 用 curl 再次取消一个已取消的任务 | HTTP 200 幂等；只有一个「取消」事件 |
| 3.7 | 对 `排队中` 的任务点完成 | `409 INVALID_TRANSITION`，UI 提示当前状态不允许该操作 |
| 3.8 | 用 curl 取消一个 `已完成` 的任务 | `409 INVALID_TRANSITION` |
| 3.9 | 提交 GPU=5、名称为空、时长 `0`、随便一个不存在的任务 ID | `400 INVALID_GPU_COUNT` / `400 INVALID_NAME` / `400 INVALID_DURATION` / `404 TASK_NOT_FOUND` |
| 3.10 | 队头阻塞：先占满两个节点，再排队一个 3 卡任务，然后提交一个 1 卡任务 | 两个都保持 `排队中`；1 卡任务不能插到 3 卡任务前面 |

## 4. 多用户隔离与管理员视图

| # | 步骤 | 预期 |
| --- | --- | --- |
| 4.1 | `alice` 提交任务；`bob` 打开仪表盘 | Bob 的任务表看不到 Alice 的任务 |
| 4.2 | Bob 用 Alice 的任务 ID 请求 `GET /api/tasks/{id}` | `404 TASK_NOT_FOUND` |
| 4.3 | Bob 尝试完成/取消 Alice 的任务 | `404 TASK_NOT_FOUND` |
| 4.4 | Bob 查看节点卡片 | 只有总量/已用/空闲/运行数，没有任务名 |
| 4.5 | 管理员登录 | 任务表多出「提交人」列；所有用户的任务可见 |
| 4.6 | 管理员完成 Alice 的任务 | 允许；详情时间线的操作人是管理员 |
| 4.7 | 管理员查看节点卡片 | 显示运行中任务名 chips |
| 4.8 | SSE 隔离：Bob 保持页面打开，Alice 提交并完成任务 | Bob 的集群数字会更新，但不会出现 Alice 的 `task.updated` 提醒；管理员能看到 |
| 4.9 | `GET /api/nodes`：普通用户 vs 管理员 | 普通用户响应没有 `running_tasks`；管理员有 |

## 5. 排队恢复、重启与持久化

### 5A. 重启后排队任务仍在

1. 占满集群：`4 卡` 任务在 `node-a`，`2 卡` 任务在 `node-b`。
2. 提交 `wait-1gpu`（1 卡，无时长）→ `排队中`。
3. `cd deploy && docker compose restart app`，等 healthz 恢复。
4. 刷新页面：仍保持登录；`wait-1gpu` 仍是 `排队中`。
5. 完成 4 卡任务：`wait-1gpu` 自动变为 `运行中`（`node-a`）。

### 5B. 定时任务跨重启补完成

1. 提交 `timed-1gpu`（1 卡，时长 30 秒）→ `运行中`。
2. 提交 `fill-3gpu`（3 卡，无时长）→ `运行中`（`node-a` 占满）。
3. 提交 `other-2gpu`（2 卡）→ `运行中`（`node-b`）。
4. 提交 `wait-1gpu`（1 卡）→ `排队中`。
5. 重启应用并刷新：会话保留，两个 `运行中` 任务保留，`wait-1gpu` 仍排队。
6. 等 `timed-1gpu` 到期：约 1 秒内自动 `已完成`；`wait-1gpu` 自动 `运行中`（`node-a`）。
7. 打开 `timed-1gpu` 详情：恰好一个「完成」事件，操作人显示「系统」。
8. `docker compose down` 后 `docker compose up -d`（不加 `-v`）：数据仍在；`down -v` 会清空。

## 6. 实时通知

| # | 步骤 | 预期 |
| --- | --- | --- |
| 6.1 | 点击页面一次解锁音频；页面可见且聚焦时，让另一个用户/curl 完成你的任务 | 一次成功 Toast + 一次提示音；轮询/刷新不会重复提醒 |
| 6.2 | 打开顶栏「通知」 | 「提示音」默认开；浏览器支持时显示「系统通知」开关 |
| 6.3 | 开启系统通知并允许权限；切到别的标签页或让窗口失焦，再完成任务 | 收到一条系统通知（固定 tag，一批完成只保留一条）；点击回到页面 |
| 6.4 | 拒绝系统通知权限 | 开关保持关闭，提示去站点设置重新允许；页面内提醒仍可用 |
| 6.5 | 完成提醒后刷新页面 | 首次快照只建立基线，不补发历史完成的提醒 |
| 6.6 | 切换提示音/系统通知后刷新 | 偏好从 `localStorage` 恢复 |
| 6.7 | 页面打开时重启应用，等 SSE 重连 | 快照自动刷新；没有重复提醒；10 秒轮询能覆盖错过的事件 |
| 6.8 | 在有空闲 GPU 时提交一个 10 秒任务并停留在页面 | 到点后自动完成，页面内收到一次完成提醒 |
| 6.9 | 手动点「完成」按钮 | 显示一次「任务已完成」Toast；不会因为随后的快照刷新再提醒一次 |

## 7. 可选邮件通知

没有前端邮件设置页，`email_notify` 通过接口修改。

1. 在 `deploy/.env` 设置 `SMTP_HOST=log`，然后 `docker compose up -d --force-recreate app`。
2. 注册或更新一个带邮箱的用户，并开启邮件通知（若触发注册限流，等 60 秒或重启应用）：

   ```bash
   curl -s -c cookies.txt -X POST http://localhost:8080/api/auth/register \
     -H 'Content-Type: application/json' \
     -d '{"username":"mail_user","password":"password123","email":"mail_user@example.com"}'

   curl -s -b cookies.txt -X PATCH http://localhost:8080/api/auth/me \
     -H 'Content-Type: application/json' \
     -d '{"email_notify":true}'
   ```

3. 提交并完成一个任务，查看日志：

   ```bash
   docker compose logs --tail=100 app | grep '\[mail\]'
   ```

   预期出现 `[mail] to=mail_user@example.com subject=[CompuPlatform] 任务已完成：<任务名>`。

4. `email_notify=false` 或没有邮箱时不应出现 `[mail]` 行；完成接口仍正常返回。
5. 邮件失败只记日志，不影响任务与 API 响应；没有重试。

## 8. 构建、静态资源与容器

- `make check` 通过（build + vet + 全量 test）。
- `cd web && pnpm install --frozen-lockfile && pnpm build` 通过。
- `cd deploy && ./smoke-test.sh` 通过：独立项目/端口、healthz、SPA、uid 10001、无 `/app/.env`、`/data` 可写。
- 生产形态下 `http://localhost:8080/` 返回 SPA，`/assets/*` 无 404。
- 容器重启后数据仍在；`down -v` 后才清空。

## 9. 重置

```bash
cd deploy
docker compose down -v      # 删除容器与命名卷，用户/任务/会话全部清空
docker compose up --build -d
```

## 附录：curl 辅助命令

`cookies.txt` 是当前用户自己的 cookie jar；不要用它测试越权，越权需要两个不同的 jar。

```bash
BASE=http://localhost:8080

# 注册（自动登录，保存 cookie）
curl -s -c alice.txt -X POST $BASE/api/auth/register \
  -H 'Content-Type: application/json' \
  -d '{"username":"alice","password":"password123"}'

# 登录
curl -s -c bob.txt -X POST $BASE/api/auth/login \
  -H 'Content-Type: application/json' \
  -d '{"username":"bob","password":"password123"}'

# 提交任务
curl -s -b alice.txt -X POST $BASE/api/tasks \
  -H 'Content-Type: application/json' \
  -d '{"name":"curl-task","gpu_count":2}'

# 完成两次（第二次验证幂等）
curl -s -b alice.txt -X POST $BASE/api/tasks/<TASK_ID>/complete
curl -s -b alice.txt -X POST $BASE/api/tasks/<TASK_ID>/complete

# 取消一个已完成任务（预期 409）
curl -s -b alice.txt -X POST $BASE/api/tasks/<TASK_ID>/cancel

# 越权读取（用 bob 的 cookie 读 alice 的任务，预期 404）
curl -s -b bob.txt $BASE/api/tasks/<TASK_ID>

# 恶意 Origin（预期 403）
curl -s -b alice.txt -X POST $BASE/api/tasks \
  -H 'Content-Type: application/json' \
  -H 'Origin: http://evil.example' \
  -d '{"name":"csrf","gpu_count":1}'

# SSE（保持连接，另开终端触发事件）
curl -N -b alice.txt $BASE/api/events
```

注意：curl 不带 `Origin` 时 CSRF 中间件放行，这是为命令行验收保留的；浏览器写请求一定带 `Origin`，必须同源或匹配 `PUBLIC_ORIGIN`。
