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
| 3.10 | 队头预留（可在重置后单独做）：提交 4 卡任务占满 node-a，保持 node-b 空闲；提交 3 卡任务（排队），再提交 1 卡任务 | 3 卡任务保持 `排队中`；1 卡任务 `运行中`（`node-b`）；完成 4 卡任务后 3 卡任务自动运行（`node-a`） |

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

## 7. 邮箱通知与管理员用户面板

1. 在 `deploy/.env` 设置 `SMTP_HOST=log`（可选 `SMTP_TLS=auto`），然后 `docker compose up -d --force-recreate app`。
2. 普通用户登录后点顶栏“账户”：填写邮箱、勾选“任务完成时发送邮件”、保存；刷新后设置仍在。
3. 未填邮箱时邮件开关不可用；保存后 `GET /api/auth/me` 能看到自己的 `email` / `email_notify`。
4. 普通用户直接请求 `GET /api/users` → `403 FORBIDDEN`。
5. 管理员点顶栏“管理”：只读表格展示所有用户的用户名、角色、邮箱、邮件开关、注册时间；任务页不出现邮箱列。
6. **owner-only**：管理员完成普通用户的任务，查看日志：

   ```bash
   docker compose logs --tail=100 app | grep '\[mail\]'
   ```

   预期只有 owner 的 `[mail] to=<owner 邮箱>`；管理员不会收到他人任务的邮件。
7. 管理员完成自己的任务，且自己开启了邮件通知 → 才会收到自己的 `[mail]`。
8. `email_notify=false` 或没有邮箱时不出现 `[mail]` 行；完成接口仍正常返回。
9. 邮件失败只记日志，不影响任务与 API 响应；没有重试。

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

## 10. 任务标签页与提交幂等

### 10A. 任务状态标签页

1. 打开仪表盘，任务区默认选中“进行中”（QUEUED + RUNNING）。
2. 标签依次为：进行中、排队中、运行中、已完成、已取消、全部；每个标签带计数。
3. 提交/完成/取消任务或收到 SSE 后，计数与列表自动更新。
4. 当前标签没有任务但其他标签有历史时，显示“切换到「全部」查看历史”的提示。
5. 已完成任务不再淹没主视图；切到“全部”仍能看到完整历史。

### 10B. 提交幂等（Idempotency-Key）

1. 同一 key、同一请求体连续提交两次：

   ```bash
   KEY=manual-$(date +%s)
   curl -s -i -b alice.txt -X POST $BASE/api/tasks \
     -H 'Content-Type: application/json' \
     -H "Idempotency-Key: $KEY" \
     -d '{"name":"idem-demo","gpu_count":1}'
   # 第一次：201
   curl -s -i -b alice.txt -X POST $BASE/api/tasks \
     -H 'Content-Type: application/json' \
     -H "Idempotency-Key: $KEY" \
     -d '{"name":"idem-demo","gpu_count":1}'
   # 第二次：200 + Idempotent-Replay: true，任务 ID 相同
   ```

   任务列表只应出现 1 条 `idem-demo`。
2. 同一 key 改 `gpu_count` → `409 IDEMPOTENCY_KEY_REUSED`。
3. 不同 key、同名同参 → 创建 2 条任务（同名不是幂等键）。
4. 前端：快速双击/连按 Enter 只创建 1 条；断网后重试仍只创建 1 条；修改任意字段后再提交视为新提交。
5. 非法 key（如包含空格）→ `400 INVALID_IDEMPOTENCY_KEY`。

### 10C. 节点展示（阈值 8）

1. **≤ 8 个节点**：主页面继续展示全部节点卡片；管理员卡片内显示运行中任务名 chips。
2. **> 8 个节点**：
   - 主页面显示节点概览：总数、空闲/部分占用/满载计数、GPU 已用/总量。
   - 只展示最多 6 个重点节点（使用率高者优先；满载排最前）。
   - 重点节点卡片不显示管理员任务名 chips。
   - 点击“查看全部 N 个节点”打开弹窗：
     - 表格列：节点、总量、已用、空闲、运行中；管理员额外有“运行任务”。
     - 搜索框按节点名过滤；点击表头排序；超过 20 行分页。
     - 管理员任务名只在弹窗中出现。
3. 构造 >8 节点：在 `deploy/.env` 设置例如
   `GPU_NODES=node-a:4,node-b:2,node-c:4,node-d:2,node-e:4,node-f:2,node-g:4,node-h:2,node-i:1`，
   然后 `docker compose up -d --force-recreate app`。
4. 切回 ≤8 节点配置并重建，确认恢复全量卡片。

## 11. 安全与请求限制

### 11A. 安全响应头

```bash
curl -sS -D - -o /dev/null $BASE/api/healthz | grep -Ei 'x-content-type|x-frame|referrer|permissions|strict-transport'
```

预期：前四个头存在；`COOKIE_SECURE=true` 或直连 TLS 时额外出现 `Strict-Transport-Security`。

### 11B. 请求体上限

```bash
printf '{"username":"a","password":"' > /tmp/big.json
head -c 1048586 /dev/zero | tr '\0' 'x' >> /tmp/big.json
printf '"}' >> /tmp/big.json
curl -sS -o - -w '\nstatus=%{http_code}\n' \
  -H 'Content-Type: application/json' \
  --data-binary @/tmp/big.json \
  $BASE/api/auth/login
```

预期：`status=413`，错误码 `PAYLOAD_TOO_LARGE`；正常大小的登录/提交不受影响。

### 11C. 反向代理下的真实 IP

- 不配置 `TRUSTED_PROXIES`：伪造 `X-Forwarded-For` 不改变限流 key。
- 配置 `TRUSTED_PROXIES=127.0.0.1/32` 并让请求从本机代理发出：不同 `X-Forwarded-For` 应各自获得独立限流桶。
- 直连客户端直接带 `X-Forwarded-For`：必须仍按 TCP 对端地址限流。

### 11D. 过期会话清理

启动时与每小时会删除 `expires_at < now` 的会话；日志出现“已清理过期会话”即表示生效。登录态校验行为不变。

## 12. 可观测性

### 12A. request id

```bash
curl -sS -D - -o /dev/null -H 'X-Request-ID: trace-abc123' $BASE/api/healthz | grep -i x-request-id
curl -sS -H 'X-Request-ID: trace-abc123' $BASE/api/auth/me
```

预期：响应头回显 `trace-abc123`；401 错误体包含 `"request_id":"trace-abc123"`。

### 12B. 结构化日志

- 默认 `LOG_FORMAT=json`，启动日志与访问日志均为 JSON 行。
- 访问日志应能按 `request_id` 串起同一次请求；4xx/5xx 带 `error_code`。
- 设 `LOG_FORMAT=text` 后重启，日志变为可读文本。

### 12C. Prometheus

```bash
# .env: METRICS_ADDR=127.0.0.1:9090（容器内用 :9090）
curl -sS http://127.0.0.1:9090/metrics | grep -E '^cp_'
```

预期：出现 `cp_http_requests_total`、`cp_queue_depth`、`cp_running_tasks`、`cp_gpu_used` 等指标；`METRICS_ADDR` 为空时没有该监听。

## 13. 任务分页、搜索与排队信息

### 13A. 快照 / 汇总 / 历史

```bash
curl -s -b alice.txt "$BASE/api/tasks?scope=mine" | python3 -m json.tool
curl -s -b alice.txt "$BASE/api/tasks/summary?scope=mine"
curl -s -b alice.txt "$BASE/api/tasks/history?status=ALL&limit=2&offset=0&sort=gpu_count&order=desc"
curl -s -b alice.txt "$BASE/api/tasks/history?status=COMPLETED&q=train"
```

预期：快照返回全部进行中 + 最近 100 条终态；summary 的计数与标签页一致；history 返回 `total/limit/offset` 且分页/搜索正确；非法 `status`、`limit` 返回 `400 INVALID_QUERY`。

### 13B. 排队位置与原因

- 占满 `node-a(4)` 与 `node-b(2)` 后，再提交一个 1 卡任务。
- `GET /api/tasks` 中该任务应带 `queue_position`、`queue_reason`、`queue_shortfall`；前端任务行显示“排队中 · 第 1 位”，进度列显示等待原因。
- 构造“队头 4 卡被阻塞、后队 2 卡被预留挡住”的场景时，后队 `queue_reason` 应说明为队头保留的节点。

### 13C. 管理员“我的/全部”

- 管理员在任务表右上角切换“我的任务/全部任务”：
  - 全部：看到所有用户任务与提交人列。
  - 我的：只看到自己的任务；标签计数同步变化。

## 14. UX 细节

### 14A. 取消任务二次确认

- 在任务行点击「取消」：弹出「取消任务」确认框，任务不会立即取消。
- 点击「返回」：任务状态不变。
- 点击「确认取消」：出现“任务已取消” Toast；任务进入「已取消」标签；GPU 释放并触发调度。
- 「完成」保持一键操作，不弹确认。

### 14B. 管理员用户目录搜索

- 管理员打开顶栏“管理”：用户表格上方出现“搜索用户”输入框。
- 按用户名或邮箱输入片段：表格即时过滤，摘要显示“匹配 X / 共 Y 位”。
- 无匹配时显示“没有匹配的用户”。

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
